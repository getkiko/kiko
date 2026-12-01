package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"time"

	"github.com/sagernet/sing-box/daemon"
	"google.golang.org/protobuf/types/known/emptypb"
)

// The fragments' API (fragments.go):
//
//	GET    /api/v1/fragments         {"fragments": [fragmentStatus, …]}
//	GET    /api/v1/fragments/{name}  the fragment as it was put
//	PUT    /api/v1/fragments/{name}  saves the fragment and runs it
//	DELETE /api/v1/fragments/{name}  removes the fragment and stops it
//
// PUT and DELETE answer fragmentResult once the core runs the change (or
// would at its next start), or an error, leaving the fragments as they
// were: 400 for a body that is no fragment, 422 for a fragment refused
// (its tags, its rules, a tag it names the applied configuration lacks, the
// core's check), 409 for a core too old to change inbounds live or an
// apply in progress, 500 for a failed apply. The fragments' statuses
// change with every configuration the core runs, and are sent as the
// "fragments" event ({"fragments": [fragmentStatus, …]}).

// errFragmentsUnsupported answers a change of fragments a running core
// cannot take without a restart.
var errFragmentsUnsupported = errors.New("This core cannot add or remove inbounds without stopping; update kiko-core")

// errRuntimeUnsaved is a change the core runs whose configuration file
// could not be saved.
var errRuntimeUnsaved = errors.New("Core applied the new configuration, but saving the configuration file failed")

// fragmentResult answers a change of fragments.
type fragmentResult struct {
	// Applied reports that the core runs the change; false while the core
	// is stopped or no configuration was applied yet: it runs the change
	// when it starts.
	Applied bool `json:"applied"`
	// Live reports a change the core took without a restart; Restarted
	// one it needed its services restarted for (a reload).
	Live      bool `json:"live,omitempty"`
	Restarted bool `json:"restarted,omitempty"`
	// Deleted reports whether DELETE found the fragment.
	Deleted *bool        `json:"deleted,omitempty"`
	Runtime runtimeState `json:"runtime"`
}

func (s *server) registerFragmentRoutes(m *routeMux) {
	m.get("GET /api/v1/fragments", s.listFragments)
	m.get("GET /api/v1/fragments/{name}", s.getFragment)
	m.handle("PUT /api/v1/fragments/{name}", routeWrite, "Change fragment", s.putFragment)
	m.handle("DELETE /api/v1/fragments/{name}", routeWrite, "Delete fragment", s.deleteFragment)
}

// fragmentStatuses are the statuses of the configuration the core last
// took (setFragmentStatus).
type fragmentStatuses struct {
	mu   sync.Mutex
	last []fragmentStatus
}

// setFragmentStatus keeps the fragments' statuses of the configuration
// the core runs now, telling clients when they changed.
func (s *server) setFragmentStatus(statuses []fragmentStatus) {
	if statuses == nil {
		statuses = []fragmentStatus{}
	}
	s.fragmentStatus.mu.Lock()
	changed := !reflect.DeepEqual(s.fragmentStatus.last, statuses)
	s.fragmentStatus.last = statuses
	s.fragmentStatus.mu.Unlock()
	if changed {
		s.emit("fragments", map[string]any{"fragments": s.fragmentStatusList()})
	}
}

// fragmentStatusList is the status of each saved fragment: as the
// configuration the core runs has it, "pending" for one it does not
// know yet.
func (s *server) fragmentStatusList() []fragmentStatus {
	fragments, _ := s.loadFragments()
	s.fragmentStatus.mu.Lock()
	defer s.fragmentStatus.mu.Unlock()
	out := make([]fragmentStatus, 0, len(fragments))
	for _, f := range fragments {
		status := fragmentStatus{Name: f.name, State: "pending"}
		for _, known := range s.fragmentStatus.last {
			if known.Name == f.name {
				status = known
			}
		}
		out = append(out, status)
	}
	return out
}

func (s *server) listFragments(w http.ResponseWriter, _ *http.Request) {
	if _, err := s.loadFragments(); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"fragments": s.fragmentStatusList()})
}

func (s *server) getFragment(w http.ResponseWriter, r *http.Request) {
	name := r.PathValue("name")
	if !fragmentNamePattern.MatchString(name) {
		writeJSON(w, http.StatusNotFound, map[string]any{"error": "Fragment not found"})
		return
	}
	data, err := os.ReadFile(s.fragmentPath(name))
	if errors.Is(err, os.ErrNotExist) {
		writeJSON(w, http.StatusNotFound, map[string]any{"error": "Fragment not found"})
		return
	}
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	_, _ = w.Write(data)
}

func (s *server) putFragment(w http.ResponseWriter, r *http.Request) {
	name := r.PathValue("name")
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 4<<20))
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
		return
	}
	f, err := decodeFragment(body)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
		return
	}
	_, refs, err := validateFragment(name, f)
	if err != nil {
		writeJSON(w, http.StatusUnprocessableEntity, map[string]any{"error": err.Error()})
		return
	}
	if !s.lockConfig(r.Context(), 30*time.Second) {
		writeJSON(w, http.StatusConflict, map[string]any{"error": "The configuration is being applied; try again later"})
		return
	}
	defer s.configMu.Unlock()
	saved, err := s.loadFragments()
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
		return
	}
	// No two inbounds listen on one port.
	taken := map[int]string{}
	for _, other := range saved {
		if other.name != name {
			for _, in := range other.Inbounds {
				if port := listenPort(in); port > 0 {
					taken[port] = "Fragment " + other.name
				}
			}
		}
	}
	doc, ok, err := s.appliedDocument()
	if ok {
		for _, in := range configObjects(doc["inbounds"]) {
			if port := listenPort(in); port > 0 {
				taken[port] = "The configuration"
			}
		}
	}
	for _, in := range f.Inbounds {
		if owner, busy := taken[listenPort(in)]; busy && listenPort(in) > 0 {
			writeJSON(w, http.StatusUnprocessableEntity, map[string]any{"error": fmt.Sprintf("%s already listens on port %d", owner, listenPort(in))})
			return
		}
	}
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
		return
	} else if ok {
		tags, err := scanDocument(doc)
		if err != nil {
			writeJSON(w, http.StatusUnprocessableEntity, map[string]any{"error": err.Error()})
			return
		}
		if missing := tags.missing(refs); len(missing) > 0 {
			writeJSON(w, http.StatusUnprocessableEntity, map[string]any{"error": fmt.Sprintf("The applied configuration has no %s", strings.Join(missing, ", "))})
			return
		}
	}
	canonical, _ := json.MarshalIndent(f, "", "  ")
	s.changeFragment(w, r, name, append(canonical, '\n'), nil)
}

func (s *server) deleteFragment(w http.ResponseWriter, r *http.Request) {
	name := r.PathValue("name")
	if !fragmentNamePattern.MatchString(name) {
		writeJSON(w, http.StatusNotFound, map[string]any{"error": "Fragment not found"})
		return
	}
	if !s.lockConfig(r.Context(), 30*time.Second) {
		writeJSON(w, http.StatusConflict, map[string]any{"error": "The configuration is being applied; try again later"})
		return
	}
	defer s.configMu.Unlock()
	_, err := os.Stat(s.fragmentPath(name))
	found := err == nil
	if !found {
		writeJSON(w, http.StatusOK, fragmentResult{Applied: true, Deleted: &found, Runtime: s.snapshot()})
		return
	}
	s.changeFragment(w, r, name, nil, &found)
}

// changeFragment saves fragment name (nil removes it) and runs the
// configuration with it; a failure restores the fragment as it was.
// Caller holds configMu.
func (s *server) changeFragment(w http.ResponseWriter, r *http.Request, name string, data []byte, deleted *bool) {
	path := s.fragmentPath(name)
	files, err := backupConfigFiles(path)
	if err == nil {
		if data == nil {
			err = os.Remove(path)
		} else {
			err = atomicWrite(path, data, 0o600)
		}
	}
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
		return
	}
	_ = os.Remove(path + ".previous")
	put := ""
	if data != nil {
		put = name
	}
	result, status, err := s.runFragmentsLocked(r.Context(), put)
	if err != nil && (errors.Is(err, errRuntimeUnsaved) || data == nil) {
		// The core runs the change, or a deletion stays one: the next
		// configuration built goes without the fragment.
		s.logs.add(fmt.Sprintf("[kiko] Fragment %s changed, but running it failed: %s", name, err.Error()))
		writeJSON(w, status, map[string]any{"error": err.Error()})
		return
	}
	if err != nil {
		if restoreErr := restoreConfigFiles(files); restoreErr != nil {
			s.logs.add(fmt.Sprintf("[kiko] Failed to restore fragment %s: %s", name, restoreErr.Error()))
		}
		body := map[string]any{"error": err.Error()}
		if errors.Is(err, errFragmentsUnsupported) {
			body["restartRequired"] = false
		}
		writeJSON(w, status, body)
		return
	}
	if data == nil {
		s.logs.add(fmt.Sprintf("[kiko] Fragment %s removed", name))
	} else {
		s.logs.add(fmt.Sprintf("[kiko] Fragment %s saved", name))
	}
	result.Deleted = deleted
	result.Runtime = s.snapshot()
	writeJSON(w, http.StatusOK, result)
	s.emit("runtime", result.Runtime)
}

// appliedDocument is the configuration last applied (config.json); ok is
// false before the first apply.
func (s *server) appliedDocument() (map[string]any, bool, error) {
	data, err := os.ReadFile(filepath.Join(s.dataDir, "config.json"))
	if errors.Is(err, os.ErrNotExist) {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, err
	}
	var config map[string]any
	if err := json.Unmarshal(data, &config); err != nil || config == nil {
		return nil, false, fmt.Errorf("Invalid configuration JSON: %w", err)
	}
	return config, true, nil
}

// runFragmentsLocked runs the applied document with the saved fragments:
// live when the core takes the change so, through a reload of its services
// when it needs a restart, and only on disk while it is stopped. It answers
// the HTTP status of its error. Caller holds configMu.
func (s *server) runFragmentsLocked(ctx context.Context, put string) (fragmentResult, int, error) {
	config, ok, err := s.appliedDocument()
	if err != nil {
		return fragmentResult{}, http.StatusInternalServerError, err
	}
	if !ok {
		// The fragments join the first configuration applied.
		s.emit("fragments", map[string]any{"fragments": s.fragmentStatusList()})
		return fragmentResult{}, 0, nil
	}
	renameBurrowEntries(config)
	build, err := s.buildRuntime(ctx, config, nil)
	if err != nil {
		var failed *buildError
		if errors.As(err, &failed) {
			return fragmentResult{}, failed.status, err
		}
		return fragmentResult{}, http.StatusInternalServerError, err
	}
	// The fragment put runs as it was put, or is refused.
	for _, status := range build.fragments {
		if status.Name == put && status.State != "running" {
			return fragmentResult{}, http.StatusUnprocessableEntity, errors.New(status.Reason)
		}
	}
	runtime := build.runtime
	runtimePath := filepath.Join(s.dataDir, "runtime", "config.json")
	previous, _ := os.ReadFile(runtimePath)
	s.mu.Lock()
	running := (s.cmd != nil || s.helperPID > 0) && !s.stopping && !s.shuttingDown
	disableUDP := s.disableTailscaleUDPDirect
	s.mu.Unlock()
	commit := func() error {
		if err := atomicWrite(runtimePath, runtime, 0o600); err != nil {
			return err
		}
		s.noteRuntimeRules(runtime)
		s.setFragmentStatus(build.fragments)
		return nil
	}
	if !running {
		if err := commit(); err != nil {
			return fragmentResult{}, http.StatusInternalServerError, err
		}
		return fragmentResult{}, 0, nil
	}
	if bytes.Equal(bytes.TrimSpace(previous), bytes.TrimSpace(runtime)) {
		s.setFragmentStatus(build.fragments)
		return fragmentResult{Applied: true, Live: true}, 0, nil
	}
	dial := s.liveDial
	if dial == nil {
		dial = s.dialLiveApplier
	}
	client, closeClient, err := dial()
	if errors.Is(err, errLiveUnsupported) {
		return fragmentResult{}, http.StatusConflict, errFragmentsUnsupported
	}
	if err != nil {
		return fragmentResult{}, http.StatusInternalServerError, fmt.Errorf("Failed to connect to the core: %w", err)
	}
	defer closeClient()
	stateCtx, cancelState := context.WithTimeout(ctx, 3*time.Second)
	started, err := client.GetStartedAt(stateCtx, &emptypb.Empty{})
	cancelState()
	if err != nil {
		return fragmentResult{}, http.StatusInternalServerError, fmt.Errorf("Failed to read core state: %w", err)
	}
	if started.LiveApplyProtocol < fragmentLiveApplyProtocol {
		return fragmentResult{}, http.StatusConflict, errFragmentsUnsupported
	}
	// Finish the transaction even if the client disconnects meanwhile.
	applyCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 30*time.Second)
	result, err := client.ApplyLiveConfig(applyCtx, &daemon.LiveConfigRequest{ConfigJson: string(runtime), Revision: time.Now().UnixNano()})
	cancel()
	switch {
	case err != nil:
		s.logs.add(fmt.Sprintf("[kiko] Live apply failed: %s", err.Error()))
		return fragmentResult{}, http.StatusInternalServerError, fmt.Errorf("Live apply failed: %w", err)
	case result.RestartRequired:
		s.logs.add(fmt.Sprintf("[kiko] Fragments need a core restart: %s", liveRestartReason(result.Reason)))
		result, status, err := s.reloadFragmentsLocked(ctx, runtime, disableUDP)
		if err == nil {
			s.setFragmentStatus(build.fragments)
		}
		return result, status, err
	case !result.Applied:
		s.logs.add(fmt.Sprintf("[kiko] Live apply failed, core kept the previous configuration: %s", result.Reason))
		return fragmentResult{}, http.StatusInternalServerError, fmt.Errorf("Live apply failed, core kept the previous configuration: %s", result.Reason)
	}
	s.refreshGRPCGroups(context.WithoutCancel(ctx))
	if err := commit(); err != nil {
		s.logs.add(fmt.Sprintf("[kiko] Core applied the new configuration, but saving the configuration file failed: %s", err.Error()))
		return fragmentResult{}, http.StatusInternalServerError, fmt.Errorf("%w: %w", errRuntimeUnsaved, err)
	}
	return fragmentResult{Applied: true, Live: true}, 0, nil
}

// reloadFragmentsLocked runs runtime through a reload of the core's
// services, as an apply does: a failure restores the configuration the
// core ran. Caller holds configMu.
func (s *server) reloadFragmentsLocked(ctx context.Context, runtime []byte, disableUDP bool) (fragmentResult, int, error) {
	runtimePath := filepath.Join(s.dataDir, "runtime", "config.json")
	reload, err := s.prepareReload(ctx, disableUDP)
	if err != nil {
		return fragmentResult{}, http.StatusConflict, err
	}
	files, err := backupConfigFiles(runtimePath)
	if err != nil {
		if reload != nil {
			reload.finish()
		}
		return fragmentResult{}, http.StatusInternalServerError, err
	}
	if err = atomicWrite(runtimePath, runtime, 0o600); err != nil {
		if reload != nil {
			reload.finish()
		}
		return fragmentResult{}, http.StatusInternalServerError, err
	}
	if reload == nil {
		// The core stopped meanwhile: it runs the fragments as it starts.
		s.noteRuntimeRules(runtime)
		return fragmentResult{}, 0, nil
	}
	defer reload.finish()
	reload.expectedRevision = configRevision(runtime)
	execCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
	err = reload.execute(execCtx)
	cancel()
	if err != nil {
		restoreErr := restoreConfigFiles(files)
		if restoreErr == nil && reload.signaled {
			restoreErr = reload.recover()
		}
		if restoreErr != nil {
			s.mu.Lock()
			if reload.recoveryAllowedLocked() {
				s.state.State = "failed"
				s.state.Error = restoreErr.Error()
			}
			s.mu.Unlock()
			err = fmt.Errorf("%w; restore status: %s", err, restoreErr.Error())
		}
		s.logs.add(fmt.Sprintf("[kiko] Failed to apply fragments: %s", err.Error()))
		return fragmentResult{}, http.StatusInternalServerError, fmt.Errorf("Failed to apply fragments: %w", err)
	}
	s.noteRuntimeRules(runtime)
	return fragmentResult{Applied: true, Restarted: true}, 0, nil
}
