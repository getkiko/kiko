package main

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os/exec"
	"strings"
	"testing"

	"github.com/getkiko/kiko/app/coreapi"
	"github.com/sagernet/sing-box/daemon"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/types/known/emptypb"
)

// fakeRust is the Rust core's gRPC service.
type fakeRust struct {
	fakeStarted
	modes   []string
	modeErr error
	tests   []*coreapi.OutboundTestRequest
}

func (f *fakeRust) SetClashMode(_ context.Context, in *daemon.ClashMode) (*emptypb.Empty, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.modeErr != nil {
		return nil, f.modeErr
	}
	f.modes = append(f.modes, in.Mode)
	return &emptypb.Empty{}, nil
}

func (f *fakeRust) TestOutbound(_ context.Context, in *coreapi.OutboundTestRequest) (*coreapi.OutboundTestResult, error) {
	f.mu.Lock()
	f.tests = append(f.tests, in)
	f.mu.Unlock()
	switch in.Outbound {
	case "node-1":
		return &coreapi.OutboundTestResult{DelayMs: 187}, nil
	case "slow":
		return &coreapi.OutboundTestResult{Error: "timeout after 5s"}, nil
	case "bad-url":
		return nil, status.Error(codes.InvalidArgument, "invalid url")
	}
	return nil, status.Error(codes.NotFound, "outbound not found: "+in.Outbound)
}

func (f *fakeRust) GetRuleSets(context.Context, *emptypb.Empty) (*coreapi.RuleSetList, error) {
	return &coreapi.RuleSetList{RuleSets: []*coreapi.RuleSetStatus{
		{Tag: "geosite-cn", Type: "remote", UpdatedAt: 1792720440000},
		{Tag: "broken", Type: "remote", LastError: "unexpected status: 500"},
		{Tag: "mine", Type: "inline"},
	}}, nil
}

func (f *fakeRust) UpdateRuleSet(_ context.Context, in *coreapi.RuleSetRequest) (*coreapi.RuleSetStatus, error) {
	switch in.Tag {
	case "geo site":
		return &coreapi.RuleSetStatus{Tag: in.Tag, Type: "remote", UpdatedAt: 1792720440000}, nil
	case "broken":
		return nil, status.Error(codes.Unavailable, "unexpected status: 500 Internal Server Error")
	case "mine":
		return nil, status.Error(codes.FailedPrecondition, "inline rule-set cannot be updated")
	}
	return nil, status.Error(codes.NotFound, "rule-set not found: "+in.Tag)
}

func (f *fakeRust) GetRuleSetSource(_ context.Context, in *coreapi.RuleSetRequest) (*coreapi.RuleSetSource, error) {
	switch in.Tag {
	case "json":
		return &coreapi.RuleSetSource{Content: []byte(`{"version":3,"rules":[{"domain":["a.test"]}]}`)}, nil
	case "srs":
		return &coreapi.RuleSetSource{Content: rustBinaryRuleSet}, nil
	case "large":
		return &coreapi.RuleSetSource{Content: []byte(`{"version":3,"rules":[{"domain":["` + strings.Repeat("a", 5<<20) + `"]}]}`)}, nil
	case "damaged":
		return &coreapi.RuleSetSource{Content: []byte("<html>")}, nil
	case "huge":
		return nil, status.Error(codes.ResourceExhausted, "rule-set is too large")
	}
	return nil, status.Error(codes.NotFound, "rule-set not saved: "+in.Tag)
}

var rustBinaryRuleSet []byte

// newRustTestServer is a server connected to a fake running Rust core. Its
// Clash address is one nothing may ask.
func newRustTestServer(t *testing.T) (*server, *fakeRust) {
	t.Helper()
	rustBinaryRuleSet = binaryRuleSetForTest(t)
	clash := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t.Errorf("Clash API asked: %s %s", r.Method, r.URL.Path)
	}))
	t.Cleanup(clash.Close)
	s := newGRPCTestServer(t)
	s.rustCore, s.state.State, s.cmd = true, "running", &exec.Cmd{}
	s.clashAddr = strings.TrimPrefix(clash.URL, "http://")
	fake := &fakeRust{}
	connectFake(t, s, fake)
	return s, fake
}

// serve sends a request through handler and decodes a JSON reply.
func serve(t *testing.T, handler http.HandlerFunc, method, body string) (int, map[string]any, string) {
	t.Helper()
	w := httptest.NewRecorder()
	handler(w, httptest.NewRequest(method, "/", strings.NewReader(body)))
	var reply map[string]any
	_ = json.Unmarshal(w.Body.Bytes(), &reply)
	return w.Code, reply, strings.TrimSpace(w.Body.String())
}

func TestRustLatency(t *testing.T) {
	s, fake := newRustTestServer(t)
	ctx := context.Background()
	got := s.testProxyTarget(ctx, latencyTarget{ID: "n", Tag: "node-1"})
	if got.Error != "" || got.Success != 1 || got.MedianMS != 187 || got.OneWayMS != 93.5 || got.Mode != "" || got.ID != "n" {
		t.Fatalf("plain: %+v", got)
	}
	got = s.testProxyTarget(ctx, latencyTarget{ID: "n", Tag: "node-1", URL: "http://x.test/", Unified: true})
	if got.Error != "" || got.Mode != "unified" {
		t.Fatalf("unified: %+v", got)
	}
	plain, unified := fake.tests[0], fake.tests[1]
	if plain.Url != "https://www.gstatic.com/generate_204" || plain.TimeoutMs != 5000 || plain.Unified {
		t.Errorf("plain request: %v", plain)
	}
	if unified.Url != "http://x.test/" || unified.TimeoutMs != 8000 || !unified.Unified {
		t.Errorf("unified request: %v", unified)
	}
	for tag, want := range map[string]string{"slow": "timeout after 5s", "bad-url": "invalid url", "gone": "outbound not found: gone"} {
		if got := s.testProxyTarget(ctx, latencyTarget{Tag: tag}); got.Error != want || got.Success != 0 {
			t.Errorf("%s: %+v", tag, got)
		}
	}
}

// While the core runs but is not connected, a direct handshake would pass
// for the outbound's latency; stopped, it is what the app shows.
func TestRustLatencyNotConnected(t *testing.T) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	s := newGRPCTestServer(t)
	target := latencyTarget{Tag: "node-1", Host: "127.0.0.1", Port: listener.Addr().(*net.TCPAddr).Port}
	s.rustCore, s.state.State = true, "running"
	if got := s.testProxyTarget(context.Background(), target); got.Error != coreNotReady || got.Success != 0 {
		t.Fatalf("not connected: %+v", got)
	}
	s.state.State = "stopped"
	if got := s.testProxyTarget(context.Background(), target); got.Mode != "direct" || got.Success == 0 {
		t.Fatalf("stopped: %+v", got)
	}
}

func TestRustRuleSetStatus(t *testing.T) {
	s, _ := newRustTestServer(t)
	code, _, body := serve(t, s.ruleSetStatus, http.MethodGet, "")
	want := `{"ruleSets":[{"tag":"geosite-cn","lastUpdatedAt":1792720440000,"type":"remote"},{"tag":"broken","lastUpdatedAt":0,"type":"remote","lastError":"unexpected status: 500"},{"tag":"mine","lastUpdatedAt":0,"type":"inline"}]}`
	if code != http.StatusOK || body != want {
		t.Fatalf("%d %s", code, body)
	}
}

func TestRustUpdateRuleSet(t *testing.T) {
	s, _ := newRustTestServer(t)
	code, reply, _ := serve(t, s.updateRuleSet, http.MethodPost, `{"tag":"geo site"}`)
	if code != http.StatusOK || reply["tag"] != "geo site" || reply["lastUpdatedAt"] != float64(1792720440000) || reply["type"] != "remote" {
		t.Fatalf("update: %d %v", code, reply)
	}
	for _, c := range []struct {
		tag    string
		status int
		text   string
	}{
		{"broken", http.StatusBadGateway, "unexpected status: 500 Internal Server Error"},
		{"mine", http.StatusBadRequest, "inline rule-set cannot be updated"},
		{"gone", http.StatusNotFound, "rule-set not found: gone"},
		{"", http.StatusBadRequest, "tag required"},
	} {
		if code, reply, _ := serve(t, s.updateRuleSet, http.MethodPost, `{"tag":"`+c.tag+`"}`); code != c.status || reply["error"] != c.text {
			t.Errorf("%q: %d %v", c.tag, code, reply)
		}
	}
}

func TestRustRuleSetSource(t *testing.T) {
	s, _ := newRustTestServer(t)
	for _, tag := range []string{"json", "srs", "large"} {
		code, reply := postRuleSetSource(t, s, `{"tag":"`+tag+`"}`)
		if code != http.StatusOK || reply.From != "core" || reply.Version == 0 || len(reply.Rules) != 1 || reply.Rules[0]["domain"] == nil {
			t.Errorf("%s: %d %s %d rules", tag, code, reply.Error, len(reply.Rules))
		}
	}
	for tag, want := range map[string]int{"damaged": http.StatusBadGateway, "huge": http.StatusBadGateway, "gone": http.StatusNotFound} {
		if code, reply := postRuleSetSource(t, s, `{"tag":"`+tag+`"}`); code != want || reply.Error == "" {
			t.Errorf("%s: %d %+v", tag, code, reply)
		}
	}
	// What the core has not saved is downloaded.
	download := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, `{"version":2,"rules":[{"domain":["new.test"]}]}`)
	}))
	defer download.Close()
	if code, reply := postRuleSetSource(t, s, `{"tag":"gone","url":"`+download.URL+`"}`); code != http.StatusOK || reply.From != "download" {
		t.Errorf("download: %d %+v", code, reply)
	}
}

func TestSetMode(t *testing.T) {
	// Both cores take the mode through gRPC.
	for _, rust := range []bool{true, false} {
		t.Run(fmt.Sprintf("rust=%v", rust), func(t *testing.T) {
			s, fake := newRustTestServer(t)
			s.rustCore = rust
			if code, _, body := serve(t, s.setMode, http.MethodPatch, `{"mode":"Global"}`); code != http.StatusNoContent || body != "" {
				t.Fatalf("%d %q", code, body)
			}
			if len(fake.modes) != 1 || fake.modes[0] != "Global" {
				t.Fatalf("modes: %q", fake.modes)
			}
			if code, _, _ := serve(t, s.setMode, http.MethodPatch, `{"mode":""}`); code != http.StatusBadRequest {
				t.Fatalf("no mode: %d", code)
			}
			fake.mu.Lock()
			fake.modeErr = status.Error(codes.NotFound, "clash mode not available")
			fake.mu.Unlock()
			if code, _, body := serve(t, s.setMode, http.MethodPatch, `{"mode":"Global"}`); code != http.StatusNotFound || body != "clash mode not available" {
				t.Fatalf("refused: %d %q", code, body)
			}
		})
	}
}

// A Rust core that is stopped, or not connected yet, answers 503.
func TestRustNotReady(t *testing.T) {
	s := newGRPCTestServer(t)
	s.rustCore = true
	for _, state := range []string{"stopped", "running"} {
		s.state.State, s.cmd = state, &exec.Cmd{}
		for name, call := range map[string]func() (int, string){
			"mode":   func() (int, string) { c, _, b := serve(t, s.setMode, http.MethodPatch, `{"mode":"Rule"}`); return c, b },
			"status": func() (int, string) { c, _, b := serve(t, s.ruleSetStatus, http.MethodGet, ""); return c, b },
			"update": func() (int, string) {
				c, _, b := serve(t, s.updateRuleSet, http.MethodPost, `{"tag":"a"}`)
				return c, b
			},
			"source": func() (int, string) {
				c, _, b := serve(t, s.ruleSetSource, http.MethodPost, `{"tag":"a"}`)
				return c, b
			},
		} {
			if code, body := call(); code != http.StatusServiceUnavailable || !strings.Contains(body, coreNotReady) {
				t.Errorf("%s while %s: %d %q", name, state, code, body)
			}
		}
	}
}
