package main

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/sagernet/sing-box/daemon"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

const (
	goCoreVersion   = "sing-box version 1.14.0\n\nEnvironment: go1.27.3 darwin/arm64\nTags: with_quic,with_clash_api,with_tailscale,with_usbip\nCGO: enabled"
	rustCoreVersion = "kiko version 0.1.0\n\nEnvironment: macos/aarch64"
)

func TestCoreKindAndCapabilities(t *testing.T) {
	for _, c := range []struct {
		name, version string
		rust          bool
		want          map[string]bool
	}{
		{"go", goCoreVersion, false, map[string]bool{"clashMetrics": true, "usbip": true, "usbipDevices": true, "tailscale": true, "taildrop": true, "tailscaleSSH": true, "tailscaleDiagnostics": true}},
		{"rust", rustCoreVersion, true, map[string]bool{"clashMetrics": false, "usbip": false, "usbipDevices": false, "tailscale": true, "taildrop": true, "tailscaleSSH": true, "tailscaleDiagnostics": true}},
	} {
		t.Run(c.name, func(t *testing.T) {
			s, err := newServer(filepath.Join(t.TempDir(), "no-core"), t.TempDir(), c.version)
			if err != nil {
				t.Fatal(err)
			}
			if s.rustCore != c.rust {
				t.Fatalf("rustCore = %v", s.rustCore)
			}
			w := httptest.NewRecorder()
			s.info(w, httptest.NewRequest(http.MethodGet, "/api/v1/info", nil))
			var info struct{ Capabilities map[string]bool }
			if err := json.Unmarshal(w.Body.Bytes(), &info); err != nil {
				t.Fatal(err)
			}
			for name, want := range c.want {
				if got, ok := info.Capabilities[name]; !ok || got != want {
					t.Errorf("%s = %v (reported %v), want %v", name, got, ok, want)
				}
			}
		})
	}
	// Only the first words count: a path or a tag does not make a core Rust.
	if isRustCore("sing-box version 1.14.0\nkiko version 0.1.0") {
		t.Error("a Go core read as the Rust one")
	}
}

// connectFake connects s to a gRPC service, as a session would.
func connectFake(t *testing.T, s *server, fake daemon.StartedServiceServer) {
	t.Helper()
	_, address := startFakeStarted(t, "127.0.0.1:0", fake)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	// The worker writes the log in the test's directory until it returns.
	t.Cleanup(func() {
		cancel()
		select {
		case <-done:
		case <-time.After(10 * time.Second):
			t.Error("the gRPC worker did not stop")
		}
		s.logs.mu.Lock()
		defer s.logs.mu.Unlock()
		for _, line := range s.logs.lines {
			if strings.Contains(line, "did not exit in time") {
				t.Error(line)
			}
		}
	})
	go func() { defer close(done); s.grpcWorker(ctx, "http://"+address, testSecret) }()
	eventually(t, "grpc active", s.grpcActive)
}

// The gRPC numbers stay without a Clash address, and are cleared, not
// kept, once the Rust core is no longer connected.
func TestMetricsWithoutClash(t *testing.T) {
	s := newGRPCTestServer(t)
	s.rustCore, s.state.State, s.cmd = true, "running", &exec.Cmd{}
	connectFake(t, s, &fakeStarted{})
	eventually(t, "second frame", func() bool { return s.snapshot().UploadRate == 50 })
	s.collectSingBoxMetrics()
	if got := s.snapshot(); !got.MetricsAvailable || got.UploadTotal != 150 || got.DownloadRate != 70 {
		t.Fatalf("gRPC metrics cleared: %+v", got)
	}
	s.rpc.mu.Lock()
	s.rpc.client = nil
	s.rpc.mu.Unlock()
	s.collectSingBoxMetrics()
	if got := s.snapshot(); got.MetricsAvailable || got.UploadTotal != 0 || got.DownloadRate != 0 {
		t.Fatalf("metrics of a disconnected core: %+v", got)
	}
}

func TestSetSelectorReturnsTheCoreError(t *testing.T) {
	clash := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t.Errorf("Clash API asked: %s %s", r.Method, r.URL.Path)
	}))
	defer clash.Close()
	for _, rust := range []bool{false, true} {
		fake := &fakeStarted{}
		s := newGRPCTestServer(t)
		s.rustCore = rust
		s.clashAddr, s.clashSecret = strings.TrimPrefix(clash.URL, "http://"), "clash"
		connectFake(t, s, fake)
		for _, c := range []struct {
			err    error
			status int
			text   string
		}{
			{status.Error(codes.NotFound, "selector not found: proxy"), http.StatusNotFound, "selector not found: proxy"},
			{status.Error(codes.InvalidArgument, "outbound is not a selector: proxy"), http.StatusBadRequest, "outbound is not a selector: proxy"},
			{io.ErrUnexpectedEOF, http.StatusBadGateway, "unexpected EOF"},
		} {
			fake.mu.Lock()
			fake.selectErr = c.err
			fake.mu.Unlock()
			w := httptest.NewRecorder()
			s.setSelector(w, httptest.NewRequest(http.MethodPatch, "/api/v1/runtime/selector", strings.NewReader(`{"selector":"proxy","outbound":"a"}`)))
			if w.Code != c.status || strings.TrimSpace(w.Body.String()) != c.text {
				t.Errorf("rust=%v %v: %d %q", rust, c.err, w.Code, w.Body)
			}
		}
	}
}

// A core with the gRPC API that is not connected is not ready; its Clash
// API is not asked instead.
func TestSelectorsWhileNotConnected(t *testing.T) {
	clash := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t.Errorf("Clash API asked: %s %s", r.Method, r.URL.Path)
	}))
	defer clash.Close()
	for _, rust := range []bool{false, true} {
		s := newGRPCTestServer(t)
		s.rustCore = rust
		s.rpc.probeOnce.Do(func() { s.rpc.supported = true })
		s.clashAddr = strings.TrimPrefix(clash.URL, "http://")
		for _, request := range []*http.Request{
			httptest.NewRequest(http.MethodGet, "/api/v1/runtime/selectors", nil),
			httptest.NewRequest(http.MethodPatch, "/api/v1/runtime/selector", strings.NewReader(`{"selector":"proxy","outbound":"a"}`)),
		} {
			request.Header.Set("Accept-Language", "zh-Hans")
			request.Header.Set("Content-Type", "application/json")
			w := httptest.NewRecorder()
			s.routes().ServeHTTP(w, request)
			if w.Code != http.StatusServiceUnavailable || !strings.Contains(w.Body.String(), "核心还没有就绪") {
				t.Errorf("rust=%v %s: %d %q", rust, request.Method, w.Code, w.Body)
			}
		}
	}
}
