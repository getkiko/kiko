package main

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
)

// runtimeBuild is a configuration the core's check passed: the runtime
// configuration, the check's output and the fragments' statuses.
type runtimeBuild struct {
	runtime, output []byte
	fragments       []fragmentStatus
}

// buildError is a configuration that could not be built or failed the
// core's check, with the HTTP status to answer.
type buildError struct {
	status int
	err    error
}

func (e *buildError) Error() string { return e.err.Error() }
func (e *buildError) Unwrap() error { return e.err }

// fragmentSearchTimeout bounds the search for the fragments a failing
// check is due to, well within an apply's wait for configMu.
const fragmentSearchTimeout = 15 * time.Second

// buildRuntime makes doc, the document's configuration, the one the core
// runs, with the saved fragments, and checks it with the core. A fragment
// never fails it: one whose inbounds cannot listen is left out (busy), and
// when the check fails with fragments and passes without them, each
// fragment joins as it was put if the check passes so, else refusing its
// connections, else not at all, each with the error of its own try.
// forced sets the modes of fragments by name. Caller holds configMu.
func (s *server) buildRuntime(ctx context.Context, doc map[string]any, forced map[string]namedFragment) (runtimeBuild, error) {
	fragments, err := s.loadFragments()
	if err != nil {
		return runtimeBuild{}, &buildError{http.StatusInternalServerError, err}
	}
	// A failure may be mended by a file the configuration names: each
	// build checks failures again.
	s.checks.dropFailures()
	busy := busyFragments(doc, fragments, s.heldPorts())
	for i, f := range fragments {
		if force, ok := busy[f.name]; ok {
			fragments[i].mode, fragments[i].reason = force.mode, force.reason
		}
		if force, ok := forced[f.name]; ok {
			fragments[i].mode, fragments[i].reason = force.mode, force.reason
		}
	}
	build, err := s.tryRuntime(ctx, doc, fragments)
	var failed *buildError
	if err == nil || !errors.As(err, &failed) || failed.status != http.StatusUnprocessableEntity || len(fragments) == 0 {
		return build, err
	}
	search, cancel := context.WithTimeout(ctx, fragmentSearchTimeout)
	defer cancel()
	// The document alone: when it fails too, the failure is its own.
	trial := make([]namedFragment, len(fragments))
	for i, f := range fragments {
		trial[i] = f
		trial[i].mode, trial[i].reason = fragmentLeftOut, "Left out while the core's check was failing"
	}
	if _, alone := s.tryRuntime(search, doc, trial); alone != nil {
		return build, err
	}
	refused := func(err error) string { return "The core's check refused it: " + strings.TrimSpace(err.Error()) }
	for i, f := range fragments {
		if f.mode == fragmentLeftOut {
			trial[i] = f
			continue
		}
		var tryErr error
		if f.mode == fragmentWhole {
			trial[i].mode, trial[i].reason = fragmentWhole, ""
			if _, tryErr = s.tryRuntime(search, doc, trial); tryErr == nil {
				continue
			}
		}
		trial[i].mode, trial[i].reason = fragmentRefusing, f.reason
		if tryErr != nil {
			trial[i].reason = refused(tryErr)
		}
		if _, err := s.tryRuntime(search, doc, trial); err != nil {
			trial[i].mode, trial[i].reason = fragmentLeftOut, refused(err)
		}
	}
	return s.tryRuntime(ctx, doc, trial)
}

// heldPorts are the ports the running core's configuration listens on:
// its fragments' inbounds hold them already.
func (s *server) heldPorts() map[int]bool {
	s.mu.Lock()
	running := s.cmd != nil || s.helperPID > 0
	s.mu.Unlock()
	held := map[int]bool{}
	if !running {
		return held
	}
	data, err := os.ReadFile(filepath.Join(s.dataDir, "runtime", "config.json"))
	if err != nil {
		return held
	}
	var config struct {
		Inbounds []map[string]any `json:"inbounds"`
	}
	_ = json.Unmarshal(data, &config)
	for _, in := range config.Inbounds {
		if port := listenPort(in); port > 0 {
			held[port] = true
		}
	}
	return held
}

// checkCache keeps the core's verdicts on configurations by their
// contents, so that searching for a failing fragment checks each
// configuration once.
type checkCache struct {
	mu      sync.Mutex
	results map[[32]byte]checkResult
}

type checkResult struct {
	output []byte
	err    error
}

func (c *checkCache) get(key [32]byte) (checkResult, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	result, ok := c.results[key]
	return result, ok
}

func (c *checkCache) dropFailures() {
	c.mu.Lock()
	defer c.mu.Unlock()
	for key, result := range c.results {
		if result.err != nil {
			delete(c.results, key)
		}
	}
}

func (c *checkCache) put(key [32]byte, result checkResult) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.results == nil || len(c.results) >= 128 {
		c.results = map[[32]byte]checkResult{}
	}
	c.results[key] = result
}

// tryRuntime builds the runtime configuration of doc with fragments and
// checks it with the core.
func (s *server) tryRuntime(ctx context.Context, doc map[string]any, fragments []namedFragment) (runtimeBuild, error) {
	// Each try merges into a copy: the merge changes what it is given.
	encoded, err := json.Marshal(doc)
	if err != nil {
		return runtimeBuild{}, &buildError{http.StatusInternalServerError, err}
	}
	var config map[string]any
	_ = json.Unmarshal(encoded, &config)
	fresh := make([]namedFragment, len(fragments))
	for i, f := range fragments {
		data, _ := json.Marshal(f.fragment)
		body, _ := decodeFragment(data)
		fresh[i] = namedFragment{name: f.name, fragment: body, mode: f.mode, reason: f.reason}
	}
	runtime, statuses, err := s.injectRuntimeWith(config, fresh)
	var refused *configError
	if errors.As(err, &refused) {
		return runtimeBuild{}, &buildError{http.StatusUnprocessableEntity, err}
	}
	if err != nil {
		return runtimeBuild{}, &buildError{http.StatusInternalServerError, err}
	}
	candidate := filepath.Join(s.dataDir, "runtime", "candidate.json")
	if err := atomicWrite(candidate, runtime, 0o600); err != nil {
		return runtimeBuild{}, &buildError{http.StatusInternalServerError, err}
	}
	// The verdict depends on the configuration and the core alone; files
	// it names (rule sets, scripts) are the document's, whose apply
	// checks them again.
	key := sha256.Sum256(append([]byte(s.singBox+"\x00"), runtime...))
	result, cached := s.checks.get(key)
	if !cached {
		checkCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
		out, err := s.coreCheckCommand(checkCtx, candidate).CombinedOutput()
		ended := checkCtx.Err() != nil
		cancel()
		if err != nil && ended {
			return runtimeBuild{}, &buildError{http.StatusGatewayTimeout, errors.New("Configuration check timed out (15 s)")}
		}
		if err != nil {
			message := strings.TrimSpace(string(out))
			if message == "" {
				message = err.Error()
			}
			err = errors.New(message)
		}
		result = checkResult{output: out, err: err}
		if len(fragments) > 0 {
			s.checks.put(key, result)
		}
	}
	out := result.output
	if result.err != nil {
		return runtimeBuild{}, &buildError{http.StatusUnprocessableEntity, result.err}
	}
	if err := validateOutboundReferences(candidate); err != nil {
		return runtimeBuild{}, &buildError{http.StatusUnprocessableEntity, err}
	}
	return runtimeBuild{runtime: runtime, output: out, fragments: statuses}, nil
}

// fragmentOfTag is the name of the fragment a tag is of.
func fragmentOfTag(tag string) (string, bool) {
	rest, ok := strings.CutPrefix(tag, fragmentTagPrefix)
	if !ok {
		return "", false
	}
	name, _, ok := strings.Cut(rest, ".")
	return name, ok
}

// listenPort is an inbound's listen_port, 0 for none.
func listenPort(inbound map[string]any) int {
	port, _ := inbound["listen_port"].(float64)
	return int(port)
}

// busyFragments are the fragments whose inbounds cannot listen with doc:
// a port the document's inbounds take, or one another process holds. The
// running core holds held already (its fragments' ports), which are not
// probed.
func busyFragments(doc map[string]any, fragments []namedFragment, held map[int]bool) map[string]namedFragment {
	document := map[int]bool{}
	for _, in := range configObjects(doc["inbounds"]) {
		if port := listenPort(in); port > 0 {
			document[port] = true
		}
	}
	busy := map[string]namedFragment{}
	for _, f := range fragments {
		for _, in := range f.Inbounds {
			port := listenPort(in)
			if port <= 0 {
				continue
			}
			reason := ""
			if document[port] {
				reason = fmt.Sprintf("Port %d is the configuration's own", port)
			} else if held[port] {
				continue
			} else if err := probeListen(in, port); err != nil {
				reason = fmt.Sprintf("Port %d cannot be listened on: %s", port, err.Error())
			}
			if reason != "" {
				busy[f.name] = namedFragment{name: f.name, mode: fragmentLeftOut, reason: reason}
				break
			}
		}
	}
	return busy
}

// udpInbounds are the inbound types that listen on UDP; udpOnly those
// that listen on nothing else.
var udpInbounds, udpOnly = []string{"direct", "shadowsocks", "hysteria", "hysteria2", "tuic", "naive"}, []string{"hysteria", "hysteria2", "tuic"}

// probeListen tries the listeners an inbound opens on port: TCP and, for
// the types that take UDP, UDP (an inbound's network limits them); on an
// unspecified address both address families, the second counting only
// when its port is taken.
func probeListen(inbound map[string]any, port int) error {
	kind, _ := inbound["type"].(string)
	network, _ := inbound["network"].(string)
	tcp := network != "udp" && !slices.Contains(udpOnly, kind)
	udp := network != "tcp" && slices.Contains(udpInbounds, kind)
	listen, _ := inbound["listen"].(string)
	hosts := []string{listen}
	if listen == "" || listen == "0.0.0.0" || listen == "::" {
		hosts = []string{"0.0.0.0", "::"}
	}
	for i, host := range hosts {
		address := net.JoinHostPort(host, strconv.Itoa(port))
		var errs []error
		if tcp {
			listener, err := net.Listen("tcp", address)
			if err == nil {
				_ = listener.Close()
			}
			errs = append(errs, err)
		}
		if udp {
			conn, err := net.ListenPacket("udp", address)
			if err == nil {
				_ = conn.Close()
			}
			errs = append(errs, err)
		}
		for _, err := range errs {
			if err != nil && (i == 0 || addressInUse(err)) {
				return err
			}
		}
	}
	return nil
}

// addressInUse reports a listen error for a port another socket holds.
func addressInUse(err error) bool {
	message := err.Error()
	return errors.Is(err, syscall.EADDRINUSE) || strings.Contains(message, "address already in use") ||
		strings.Contains(message, "Only one usage of each socket address")
}

// prepareFragmentsForStart makes the runtime configuration one the core
// can start with its fragments: before a start of a stopped core, a
// fragment whose inbounds cannot listen is left out, and one the core's
// check refuses is reduced, so that the document still runs. Caller holds
// configMu.
func (s *server) prepareFragmentsForStart(ctx context.Context) {
	runtimePath := filepath.Join(s.dataDir, "runtime", "config.json")
	current, err := os.ReadFile(runtimePath)
	if err != nil {
		return
	}
	fragments, err := s.loadFragments()
	if err != nil || len(fragments) == 0 {
		return
	}
	doc, ok, err := s.appliedDocument()
	if err != nil || !ok {
		return
	}
	renameBurrowEntries(doc)
	build, err := s.buildRuntime(ctx, doc, nil)
	if err != nil {
		// The document's own failure: the start reports it.
		return
	}
	if string(build.runtime) != string(current) {
		if err := atomicWrite(runtimePath, build.runtime, 0o600); err != nil {
			s.logs.add(fmt.Sprintf("[kiko] Failed to save the configuration: %s", err.Error()))
			return
		}
		s.noteRuntimeRules(build.runtime)
	}
	s.setFragmentStatus(build.fragments)
}
