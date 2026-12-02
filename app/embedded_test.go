package main

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"testing"
	"time"
)

// embeddedServer is an embedded server whose core supports HTTPS
// decryption.
func embeddedServer(t *testing.T) *server {
	s := &server{dataDir: t.TempDir()}
	s.mitm.probeOnce.Do(func() { s.mitm.supported = true })
	s.embedded = true
	return s
}

func decodeConfig(t *testing.T, data string) map[string]any {
	t.Helper()
	var config map[string]any
	if err := json.Unmarshal([]byte(data), &config); err != nil {
		t.Fatal(err)
	}
	return config
}

func TestEmbeddedConfig(t *testing.T) {
	s := embeddedServer(t)
	s.rpc.probeOnce.Do(func() {})
	if _, err := s.injectRuntime(decodeConfig(t, `{"inbounds":[{"type":"tun","tag":"tun-in"}]}`)); !errors.Is(err, errEmbeddedTUN) {
		t.Fatalf("TUN: err=%v", err)
	}
	out, err := s.injectRuntime(decodeConfig(t, `{"mitm":{"enabled":true}}`))
	if err != nil || strings.Contains(string(out), `"mitm"`) {
		t.Fatalf("mitm kept: %v %s", err, out)
	}
	out, err = s.injectRuntime(decodeConfig(t, `{"inbounds":[{"type":"mixed","tag":"m","set_system_proxy":true}]}`))
	if err != nil || strings.Contains(string(out), "set_system_proxy") {
		t.Fatalf("system proxy kept: %v %s", err, out)
	}
	guarded := requireToken("0123456789abcdef", http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusTeapot) }))
	for header, want := range map[string]int{"": 401, "Bearer wrong": 401, "Bearer 0123456789abcdef": http.StatusTeapot} {
		req := httptest.NewRequest(http.MethodGet, "/api/v1/info", nil)
		if header != "" {
			req.Header.Set("Authorization", header)
		}
		rec := httptest.NewRecorder()
		guarded.ServeHTTP(rec, req)
		if rec.Code != want {
			t.Errorf("token %q: %d", header, rec.Code)
		}
	}
	if s.mitmSecretsLocked() != (embeddedSecretStore{}) {
		t.Fatal("embedded server uses the credential store")
	}
	handler := s.refuseEmbedded(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusTeapot) }))
	for request, want := range map[string]int{
		"PUT /api/v1/system-proxy":     http.StatusForbidden,
		"POST /api/v1/sync/now":        http.StatusForbidden,
		"PUT /api/v1/remote":           http.StatusForbidden,
		"POST /api/v1/remote/pairing":  http.StatusForbidden,
		"POST /api/v1/mitm/ca":         http.StatusForbidden,
		"GET /api/v1/system-proxy":     http.StatusTeapot,
		"PUT /api/v1/fragments/vma":    http.StatusTeapot,
		"POST /api/v1/config/apply":    http.StatusTeapot,
		"POST /api/v1/apply/live":      http.StatusTeapot,
		"POST /api/v1/runtime/restart": http.StatusTeapot,
	} {
		method, path, _ := strings.Cut(request, " ")
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, httptest.NewRequest(method, path, nil))
		if rec.Code != want {
			t.Errorf("%s: %d, want %d", request, rec.Code, want)
		}
	}
	s.embedded = false
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequest(http.MethodPut, "/api/v1/system-proxy", nil))
	if rec.Code != http.StatusTeapot {
		t.Fatalf("desktop server refused: %d", rec.Code)
	}
}

// A core an earlier kiko-server left running on the data directory stops
// as the next one starts; another process the file names does not.
func TestStopLeftoverCore(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Unix process groups")
	}
	s := &server{dataDir: t.TempDir()}
	config := filepath.Join(s.dataDir, "runtime", "config.json")
	start := func(args ...string) (*exec.Cmd, <-chan struct{}) {
		cmd := exec.Command(writeScript(t, "trap 'exit 0' TERM\nwhile :; do sleep 0.02; done\n"), args...)
		prepareProcess(cmd)
		if err := cmd.Start(); err != nil {
			t.Fatal(err)
		}
		done := make(chan struct{})
		go func() { _ = cmd.Wait(); close(done) }()
		t.Cleanup(func() { _ = forceProcess(cmd); <-done })
		return cmd, done
	}
	exited := func(done <-chan struct{}) bool {
		select {
		case <-done:
			return true
		case <-time.After(2 * time.Second):
			return false
		}
	}
	other, otherDone := start("run", "-c", filepath.Join(t.TempDir(), "config.json"))
	s.writeCorePID(other.Process.Pid)
	s.stopLeftoverCore()
	if _, err := os.Stat(s.corePIDPath()); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("pid file kept")
	}
	core, coreDone := start("run", "-c", config)
	// A kiko-server still running on the data directory keeps its core;
	// a process that is no kiko-server of it does not count.
	owner, _ := start("--data-dir", s.dataDir)
	_ = atomicWrite(s.corePIDPath(), []byte(strconv.Itoa(core.Process.Pid)+" "+strconv.Itoa(owner.Process.Pid)+"\n"), 0o600)
	s.stopLeftoverCore()
	if exited(coreDone) {
		t.Fatal("the core of a running kiko-server was stopped")
	}
	_ = atomicWrite(s.corePIDPath(), []byte(strconv.Itoa(core.Process.Pid)+" "+strconv.Itoa(other.Process.Pid)+"\n"), 0o600)
	s.writeCorePID(core.Process.Pid)
	s.stopLeftoverCore()
	if !exited(coreDone) {
		t.Fatal("leftover core still runs")
	}
	if exited(otherDone) {
		t.Fatal("another process was stopped")
	}
}
