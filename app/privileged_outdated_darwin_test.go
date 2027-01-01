//go:build darwin

package main

import (
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/getkiko/kiko/app/l10n"
)

// fakeHelper answers as the privileged helper and refuses every start, with
// an installed core that reports version. It returns the ops it was asked.
func fakeHelper(t *testing.T, version string) (ops func() []string, install func(version string)) {
	t.Helper()
	// Short: a unix socket's path is limited.
	directory, err := os.MkdirTemp("", "h")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(directory) })
	previous := privilegedHelperPaths
	t.Cleanup(func() { privilegedHelperPaths = previous })
	privilegedHelperPaths.Socket = filepath.Join(directory, "h.sock")
	privilegedHelperPaths.LaunchDaemon = filepath.Join(directory, "none.plist")
	privilegedHelperPaths.CoreLog = filepath.Join(directory, "core.log")
	privilegedHelperPaths.CoreExecutable = filepath.Join(directory, "core")
	install = func(version string) {
		script := "#!/bin/sh\necho '" + version + "'\necho 'Environment: x'\n"
		if err := os.WriteFile(privilegedHelperPaths.CoreExecutable, []byte(script), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	install(version)
	listener, err := net.Listen("unix", privilegedHelperPaths.Socket)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = listener.Close() })
	var mu sync.Mutex
	var asked []string
	go func() {
		for {
			conn, err := listener.Accept()
			if err != nil {
				return
			}
			var request helperRequest
			_ = json.NewDecoder(conn).Decode(&request)
			response := helperResponse{OK: true, ProtocolVersion: 99}
			if request.Op != "status" {
				mu.Lock()
				asked = append(asked, request.Op)
				mu.Unlock()
				response = helperResponse{Error: "not in this test"}
			}
			_ = json.NewEncoder(conn).Encode(response)
			_ = conn.Close()
		}
	}()
	return func() []string { mu.Lock(); defer mu.Unlock(); return append([]string(nil), asked...) }, install
}

func helperServer(t *testing.T, version, dataDir string) *server {
	t.Helper()
	if err := atomicWrite(filepath.Join(dataDir, "runtime", "config.json"),
		[]byte(`{"inbounds":[{"type":"mixed","tag":"in","listen":"127.0.0.1","listen_port":2080}]}`), 0o600); err != nil {
		t.Fatal(err)
	}
	s, err := newServer(writeScript(t, "exit 0\n"), dataDir, version)
	if err != nil {
		t.Fatal(err)
	}
	s.usePrivilegedHelper = true
	return s
}

// An installed core of another version, either way round, is not started,
// and that is no failed start: what was wanted stays, and nothing retries.
func TestOutdatedPrivilegedCoreIsNotStarted(t *testing.T) {
	for _, test := range []struct {
		name, app, installed string
		wanted, autoStart    bool
	}{
		{"go core installed", rustCoreVersion, goCoreVersion, true, false},
		{"rust core installed", goCoreVersion, rustCoreVersion, true, false},
		{"not wanted", rustCoreVersion, goCoreVersion, false, false},
		{"auto start", rustCoreVersion, goCoreVersion, true, true},
	} {
		t.Run(test.name, func(t *testing.T) {
			ops, install := fakeHelper(t, versionLine(test.installed))
			s := helperServer(t, test.app, t.TempDir())
			s.persisted.DesiredRunning, s.state.DesiredRunning, s.autoStart = test.wanted, test.wanted, test.autoStart
			if err := s.start(); !errors.Is(err, errCoreOutdated) {
				t.Fatal(err)
			}
			v := s.snapshot()
			// Asked for, the core is wanted from now on, on disk too.
			var saved persistedRuntime
			raw, err := os.ReadFile(filepath.Join(s.dataDir, "runtime-state.json"))
			if err != nil || json.Unmarshal(raw, &saved) != nil || !saved.DesiredRunning {
				t.Fatalf("saved %s, %v", raw, err)
			}
			if !v.HelperOutdated || v.State != "failed" || v.Error != errCoreOutdated.Error() || !v.DesiredRunning || !s.persisted.DesiredRunning {
				t.Fatalf("state %+v", v)
			}
			if s.restartTimer != nil || v.RestartIn != 0 {
				t.Fatal("retries")
			}
			if got := ops(); len(got) != 0 {
				t.Fatalf("asked the helper %v", got)
			}
			// Updated, the helper is asked to start.
			install(versionLine(test.app))
			if err := s.start(); err == nil || errors.Is(err, errCoreOutdated) {
				t.Fatal(err)
			}
			if got := ops(); len(got) != 1 || got[0] != "start" || s.snapshot().HelperOutdated {
				t.Fatalf("asked the helper %v, %+v", got, s.snapshot())
			}
		})
	}
}

func TestOutdatedPrivilegedCoreMessageTranslated(t *testing.T) {
	for _, message := range []string{errCoreOutdated.Error(), staleCoreLog} {
		for _, lang := range l10n.Languages {
			if l10n.Translate(message, lang) == message {
				t.Errorf("no %s for %q", lang, message)
			}
		}
	}
}

// A start nobody asked for, and a stop, leave the core not wanted.
func TestOutdatedPrivilegedCoreNotWanted(t *testing.T) {
	fakeHelper(t, versionLine(goCoreVersion))
	s := helperServer(t, rustCoreVersion, t.TempDir())
	// A retry or a restart, not the user's start.
	s.persisted.DesiredRunning = true
	generation := s.restartGeneration
	if generation == 0 {
		s.restartGeneration, generation = 1, 1
	}
	if err := s.startForGeneration(generation); !errors.Is(err, errCoreOutdated) {
		t.Fatal(err)
	}
	s.stop(true)
	if v := s.snapshot(); v.DesiredRunning || s.persisted.DesiredRunning || v.HelperOutdated {
		t.Fatalf("stopped: %+v", v)
	}
	// Applying or launching again does not make it wanted.
	if again := helperServer(t, rustCoreVersion, s.dataDir); again.persisted.DesiredRunning {
		t.Fatal("wanted after a stop")
	}
}

// An older core of the same kind starts, and that is logged.
func TestOlderPrivilegedCoreOfTheSameKindRuns(t *testing.T) {
	for _, app := range []string{rustCoreVersion, goCoreVersion} {
		ops, _ := fakeHelper(t, versionLine(app)+"-older")
		s := helperServer(t, app, t.TempDir())
		if err := s.start(); errors.Is(err, errCoreOutdated) {
			t.Fatal(err)
		}
		logged := false
		for _, line := range s.logs.snapshot() {
			logged = logged || strings.Contains(line, staleCoreLog)
		}
		if got := ops(); len(got) != 1 || got[0] != "start" || !logged || s.snapshot().HelperOutdated || s.proxyWouldDangle() {
			t.Fatalf("%s: asked %v, logged %v", app, got, logged)
		}
	}
}

// A running helper core is not reloaded when the installed one differs.
func TestOutdatedPrivilegedCoreIsNotReloaded(t *testing.T) {
	ops, _ := fakeHelper(t, versionLine(goCoreVersion))
	s := helperServer(t, rustCoreVersion, t.TempDir())
	s.helperPID, s.coreDone = 12345, make(chan struct{})
	if _, err := s.prepareReload(t.Context(), false); !errors.Is(err, errCoreOutdated) {
		t.Fatal(err)
	}
	if got := ops(); len(got) != 0 {
		t.Fatalf("asked the helper %v", got)
	}
}

// The system proxy does not point at a core that cannot be started; the
// setting stays.
func TestOutdatedPrivilegedCoreLeavesSystemProxy(t *testing.T) {
	_, install := fakeHelper(t, versionLine(goCoreVersion))
	s := helperServer(t, rustCoreVersion, t.TempDir())
	var set, cleared int
	previousSet, previousClear := setSysProxy, clearSysProxy
	t.Cleanup(func() { setSysProxy, clearSysProxy = previousSet, previousClear })
	setSysProxy = func(sysProxyApply, string) error { set++; return nil }
	clearSysProxy = func(string) error { cleared++; return nil }
	s.sys.settings.Enabled = true
	s.syncSysProxy()
	if set != 0 || cleared != 0 || !s.sys.settings.Enabled {
		t.Fatalf("set %d, cleared %d", set, cleared)
	}
	s.sys.applied = true
	s.syncSysProxy()
	if set != 0 || cleared != 1 || s.sys.applied || !s.sys.settings.Enabled {
		t.Fatalf("applied: set %d, cleared %d", set, cleared)
	}
	if res := postJSON(s.putSysProxy, http.MethodPut, `{"enabled":true,"guardInterval":30}`); res.Code != http.StatusConflict || set != 0 {
		t.Fatalf("enabled: %d %s", res.Code, res.Body)
	}
	install(versionLine(rustCoreVersion))
	s.syncSysProxy()
	if set != 1 {
		t.Fatalf("updated: set %d", set)
	}
}
