package main

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/sagernet/sing-box/daemon"
	"google.golang.org/protobuf/types/known/emptypb"
)

type fakeLive struct {
	protocol int32
	result   *daemon.LiveConfigResult
	calls    []*daemon.LiveConfigRequest
	// during, when set, runs inside ApplyLiveConfig.
	during func()
}

func (f *fakeLive) GetStartedAt(context.Context, *emptypb.Empty) (*daemon.StartedAt, error) {
	return &daemon.StartedAt{Ready: true, LiveApplyProtocol: f.protocol}, nil
}
func (f *fakeLive) ApplyLiveConfig(_ context.Context, in *daemon.LiveConfigRequest) (*daemon.LiveConfigResult, error) {
	f.calls = append(f.calls, in)
	if f.during != nil {
		f.during()
	}
	return f.result, nil
}

func liveFixture(t *testing.T, fake *fakeLive) (*server, string) {
	s, marker, _ := reloadFixture(t)
	s.liveDial = func() (liveApplier, func(), error) { return fake, func() {}, nil }
	return s, marker
}

func liveBody(res *httptest.ResponseRecorder) (body struct {
	Error           string `json:"error"`
	RestartRequired bool   `json:"restartRequired"`
	Applied         bool   `json:"applied"`
}) {
	_ = json.Unmarshal(res.Body.Bytes(), &body)
	return
}

const liveConfig = `{"outbounds":[{"type":"direct","tag":"live"}],"route":{"final":"live"}}`

func TestApplyLiveWritesConfigWithoutSignal(t *testing.T) {
	fake := &fakeLive{protocol: 1, result: &daemon.LiveConfigResult{Applied: true}}
	s, marker := liveFixture(t, fake)
	before := s.snapshot()
	res := postJSON(s.applyLive, "POST", liveConfig)
	if res.Code != 200 || !liveBody(res).Applied {
		t.Fatalf("live apply: %d %s", res.Code, res.Body)
	}
	if len(fake.calls) != 1 {
		t.Fatalf("calls=%d", len(fake.calls))
	}
	runtimeConfig, _ := os.ReadFile(filepath.Join(s.dataDir, "runtime", "config.json"))
	if fake.calls[0].ConfigJson != string(runtimeConfig) || configRevision(runtimeConfig) == "" {
		t.Fatal("core received a configuration other than the saved runtime one")
	}
	clean, _ := os.ReadFile(filepath.Join(s.dataDir, "config.json"))
	if !strings.Contains(string(clean), `"live"`) || strings.Contains(string(clean), apiServiceTag) {
		t.Fatalf("config.json=%s", clean)
	}
	if data, _ := os.ReadFile(marker); len(data) != 0 {
		t.Fatalf("live apply signaled core: %q", data)
	}
	if after := s.snapshot(); after.PID != before.PID {
		t.Fatal("live apply restarted core")
	}
	applied := httptest.NewRecorder()
	s.appliedConfig(applied, httptest.NewRequest("GET", "/x", nil))
	if applied.Body.String() != string(clean) {
		t.Fatalf("applied=%s", applied.Body)
	}
	// The same configuration again does not reach the core.
	if res := postJSON(s.applyLive, "POST", liveConfig); res.Code != 200 || len(fake.calls) != 1 {
		t.Fatalf("unchanged: %d calls=%d", res.Code, len(fake.calls))
	}
	// The two files are recorded as this core's.
	var writer runtimeWriter
	if err := readJSON(s.runtimeWriterPath(), &writer); err != nil || writer != (runtimeWriter{versionLine(s.sbVersion), fileDigest(runtimeConfig), fileDigest(clean)}) {
		t.Fatalf("record %+v %v", writer, err)
	}
}

func TestApplyLiveRestartRequiredKeepsFiles(t *testing.T) {
	for name, fake := range map[string]*fakeLive{
		"restart":     {protocol: 1, result: &daemon.LiveConfigResult{RestartRequired: true, Reason: "inbounds or TUN changed, restart required"}},
		"unsupported": {protocol: 0},
	} {
		t.Run(name, func(t *testing.T) {
			s, _ := liveFixture(t, fake)
			before, _ := os.ReadFile(filepath.Join(s.dataDir, "config.json"))
			res := postJSON(s.applyLive, "POST", liveConfig)
			body := liveBody(res)
			if res.Code != 409 || !body.RestartRequired || body.Error == "" {
				t.Fatalf("live apply: %d %s", res.Code, res.Body)
			}
			if name == "restart" && body.Error != "Inbounds or TUN changed; core restart required" {
				t.Fatalf("error=%q", body.Error)
			}
			if name == "unsupported" && body.Error != liveUnsupportedMessage {
				t.Fatalf("error=%q", body.Error)
			}
			if after, _ := os.ReadFile(filepath.Join(s.dataDir, "config.json")); string(after) != string(before) {
				t.Fatal("restart-required apply wrote config.json")
			}
		})
	}
}

func TestApplyLiveFailureAndStoppedCore(t *testing.T) {
	fake := &fakeLive{protocol: 1, result: &daemon.LiveConfigResult{Reason: "outbound live: bad address"}}
	s, _ := liveFixture(t, fake)
	before, _ := os.ReadFile(filepath.Join(s.dataDir, "config.json"))
	res := postJSON(s.applyLive, "POST", liveConfig)
	if body := liveBody(res); res.Code != 500 || body.RestartRequired || !strings.Contains(body.Error, "bad address") {
		t.Fatalf("failed live apply: %d %s", res.Code, res.Body)
	}
	if after, _ := os.ReadFile(filepath.Join(s.dataDir, "config.json")); string(after) != string(before) {
		t.Fatal("failed live apply wrote config.json")
	}
	s.stop(true)
	res = postJSON(s.applyLive, "POST", liveConfig)
	if body := liveBody(res); res.Code != 409 || !body.RestartRequired || body.Error != "The core is not running" {
		t.Fatalf("stopped live apply: %d %s", res.Code, res.Body)
	}
}

// A selector switch arriving while the core swaps in a live configuration
// waits for the swap: the core copies each rebuilt group's choice from the
// instance it replaces, so a switch in between would be lost.
func TestApplyLiveHoldsSelectorSwitches(t *testing.T) {
	fake := &fakeLive{protocol: 1, result: &daemon.LiveConfigResult{Applied: true}}
	s, _ := liveFixture(t, fake)
	var switched <-chan struct{}
	fake.during = func() { switched = switchHeld(t, s) }
	if res := postJSON(s.applyLive, "POST", liveConfig); res.Code != 200 {
		t.Fatalf("live apply: %d %s", res.Code, res.Body)
	}
	switchRuns(t, switched)
}

func switchRequest() *http.Request {
	return httptest.NewRequest("PATCH", "/api/v1/runtime/selector", strings.NewReader(`{"selector":"proxy","outbound":"a"}`))
}

// switchHeld sends a selector switch and expects it to wait; the returned
// channel closes once it is answered.
func switchHeld(t *testing.T, s *server) <-chan struct{} {
	switched := make(chan struct{})
	go func() {
		s.setSelector(httptest.NewRecorder(), switchRequest())
		close(switched)
	}()
	select {
	case <-switched:
		t.Error("selector switch ran while the core's outbounds were replaced")
	case <-time.After(200 * time.Millisecond):
	}
	return switched
}

func switchRuns(t *testing.T, switched <-chan struct{}) {
	t.Helper()
	select {
	case <-switched:
	case <-time.After(15 * time.Second):
		t.Fatal("selector switch never ran after the replacement")
	}
}

// A switch whose client goes away stops waiting and leaves selectMu free.
func TestSelectorSwitchWaitHonorsCancellation(t *testing.T) {
	s, _ := newGateServer(t)
	s.selectMu.RLock()
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	recorder := httptest.NewRecorder()
	s.setSelector(recorder, switchRequest().WithContext(ctx))
	if recorder.Code != http.StatusConflict {
		t.Fatalf("canceled switch: %d %s", recorder.Code, recorder.Body)
	}
	s.selectMu.RUnlock()
	if !s.selectMu.TryLock() {
		t.Fatal("canceled switch kept selectMu")
	}
	s.selectMu.Unlock()
}
