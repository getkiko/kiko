package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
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

// buildRuntime makes doc, the document's configuration, the one the core
// runs, with the saved fragments, and checks it with the core. A fragment
// never fails it: when the check fails with fragments and passes without
// them, each fragment joins as it was put if the check passes so, else
// refusing its connections, else not at all. forced sets the modes of
// fragments by name. Caller holds configMu.
func (s *server) buildRuntime(ctx context.Context, doc map[string]any, forced map[string]namedFragment) (runtimeBuild, error) {
	fragments, err := s.loadFragments()
	if err != nil {
		return runtimeBuild{}, &buildError{http.StatusInternalServerError, err}
	}
	for i, f := range fragments {
		if force, ok := forced[f.name]; ok {
			fragments[i].mode, fragments[i].reason = force.mode, force.reason
		}
	}
	build, err := s.tryRuntime(ctx, doc, fragments)
	var failed *buildError
	if err == nil || !errors.As(err, &failed) || failed.status != http.StatusUnprocessableEntity || len(fragments) == 0 {
		return build, err
	}
	reason := strings.TrimSpace(err.Error())
	// The document alone: when it fails too, the failure is its own.
	trial := make([]namedFragment, len(fragments))
	for i, f := range fragments {
		trial[i] = f
		trial[i].mode, trial[i].reason = fragmentLeftOut, "The core's check refused it"
	}
	if _, alone := s.tryRuntime(ctx, doc, trial); alone != nil {
		return build, err
	}
	for i, f := range fragments {
		if f.mode == fragmentLeftOut {
			trial[i] = f
			continue
		}
		if f.mode == fragmentWhole {
			trial[i].mode, trial[i].reason = fragmentWhole, ""
			if _, err := s.tryRuntime(ctx, doc, trial); err == nil {
				continue
			}
		}
		trial[i].mode, trial[i].reason = fragmentRefusing, f.reason
		if f.mode == fragmentWhole {
			trial[i].reason = "The core's check refused it: " + reason
		}
		if _, err := s.tryRuntime(ctx, doc, trial); err != nil {
			trial[i].mode, trial[i].reason = fragmentLeftOut, "The core's check refused it: "+reason
		}
	}
	return s.tryRuntime(ctx, doc, trial)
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
	checkCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
	out, err := s.coreCheckCommand(checkCtx, candidate).CombinedOutput()
	cancel()
	if err != nil {
		if errors.Is(checkCtx.Err(), context.DeadlineExceeded) {
			return runtimeBuild{}, &buildError{http.StatusGatewayTimeout, errors.New("Configuration check timed out (15 s)")}
		}
		message := strings.TrimSpace(string(out))
		if message == "" {
			message = err.Error()
		}
		return runtimeBuild{}, &buildError{http.StatusUnprocessableEntity, errors.New(message)}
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

// busyFragments are the fragments whose inbounds cannot listen as a
// stopped core starts with doc: a port the document's inbounds take, or
// one another process holds.
func busyFragments(doc map[string]any, fragments []namedFragment) map[string]namedFragment {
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
			listen, _ := in["listen"].(string)
			if listen == "" {
				listen = "0.0.0.0"
			}
			reason := ""
			if document[port] {
				reason = fmt.Sprintf("Port %d is the configuration's own", port)
			} else if listener, err := net.Listen("tcp", net.JoinHostPort(listen, strconv.Itoa(port))); err != nil {
				reason = fmt.Sprintf("Port %d is in use", port)
			} else {
				_ = listener.Close()
			}
			if reason != "" {
				busy[f.name] = namedFragment{name: f.name, mode: fragmentLeftOut, reason: reason}
				break
			}
		}
	}
	return busy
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
	build, err := s.buildRuntime(ctx, doc, busyFragments(doc, fragments))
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
