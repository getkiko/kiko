package main

import (
	"bufio"
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"google.golang.org/protobuf/types/known/emptypb"
)

func freeTCPPort(t *testing.T) int {
	t.Helper()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	return listener.Addr().(*net.TCPAddr).Port
}

// The core forgets the HTTPS decryption authority with every instance: it is
// given again after a reload, which keeps the process, and after a restart.
// Decryption is tried each time. The root key is the test's own, in memory.
func TestRealCoreAuthorityAfterReloadAndRestart(t *testing.T) {
	binary, version := realCore(t)
	target := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { _, _ = io.WriteString(w, "target") }))
	defer target.Close()
	s, err := newServer(binary, t.TempDir(), version)
	if err != nil {
		t.Fatal(err)
	}
	s.mitm.secrets, s.mitm.trust, s.mitm.trustRoots = &fakeSecretStore{}, &fakeTrustStore{s: s}, x509.NewCertPool()
	t.Cleanup(func() {
		stopRealCore(s)
		if t.Failed() {
			t.Log(strings.Join(s.logs.snapshot(), "\n"))
		}
	})
	if err := s.mitmGenerate(); err != nil {
		t.Fatal(err)
	}
	root, _ := s.mitmRootSnapshot()
	roots := x509.NewCertPool()
	roots.AddCert(root)

	port, targetPort := freeTCPPort(t), target.Listener.Addr().(*net.TCPAddr).Port
	config := func(level string) string {
		return fmt.Sprintf(`{"log":{"level":%[1]q},
			"inbounds":[{"type":"mixed","tag":"in","listen":"127.0.0.1","listen_port":%[2]d}],
			"outbounds":[{"type":"direct","tag":"direct"},{"type":"block","tag":"none"}],
			"route":{"final":"none","rules":[{"action":"sniff"},{"domain":["example.com"],"outbound":"direct","override_address":"127.0.0.1","override_port":%[3]d}]},
			"mitm":{"enabled":true,"hostnames":{"include":["example.com:%[3]d"]},"upstream":{"fingerprint":"none","skip_verify":["example.com:%[3]d"]}}}`, level, port, targetPort)
	}
	proxy, _ := url.Parse(fmt.Sprintf("http://127.0.0.1:%d", port))
	client := &http.Client{Timeout: 3 * time.Second, Transport: &http.Transport{Proxy: http.ProxyURL(proxy), DisableKeepAlives: true, TLSClientConfig: &tls.Config{RootCAs: roots}}}
	// Only a certificate under the test's root is accepted.
	check := func(step string, pushes int) {
		t.Helper()
		eventually(t, step+": certificate given", func() bool {
			s.grpcTick()
			return strings.Count(strings.Join(s.logs.snapshot(), "\n"), "HTTPS decryption certificate pushed") == pushes
		})
		s.mitm.mu.Lock()
		core := s.mitm.client
		s.mitm.mu.Unlock()
		status, err := core.GetStatus(context.Background(), &emptypb.Empty{})
		if err != nil || !status.GetEnabled() || status.GetAuthorityPending() || status.GetRootFingerprint() != certFingerprint(root.Raw) {
			t.Fatalf("%s: %v %v", step, status, err)
		}
		response, err := client.Get("https://example.com/")
		if err != nil {
			t.Fatalf("%s: %v", step, err)
		}
		defer response.Body.Close()
		if body, _ := io.ReadAll(response.Body); string(body) != "target" {
			t.Fatalf("%s: %s %s", step, response.Status, body)
		}
	}
	apply := func(level string) {
		t.Helper()
		if res := postJSON(s.apply, "POST", config(level)); res.Code != http.StatusOK {
			t.Fatalf("apply: %d %s", res.Code, res.Body)
		}
	}
	apply("info")
	if err := s.start(); err != nil {
		t.Fatal(err)
	}
	check("start", 1)
	pid := s.snapshot().PID
	apply("debug")
	check("reload", 2)
	if s.snapshot().PID != pid {
		t.Fatal("the reload replaced the process")
	}
	s.stop(false)
	if err := s.start(); err != nil {
		t.Fatal(err)
	}
	check("restart", 3)
	if s.snapshot().PID == pid {
		t.Fatal("the restart kept the process")
	}
}

// localOnly lets a program connect to this machine alone.
const localOnly = `(version 1)(allow default)(deny network-outbound)(allow network-outbound (remote ip "localhost:*"))(allow network-outbound (remote unix-socket))`

// tailnetProgram is a running control server or Go node of the program
// protocols/tailscale/tests/go in the Rust core's repository builds.
type tailnetProgram struct {
	t      *testing.T
	input  io.Writer
	output *bufio.Reader
}

func startTailnet(t *testing.T, program, mode string, options map[string]any) (*tailnetProgram, map[string]any) {
	t.Helper()
	raw, _ := json.Marshal(options)
	cmd := exec.Command("sandbox-exec", "-p", localOnly, program, mode, string(raw))
	input, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	output, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
	})
	p := &tailnetProgram{t: t, input: input, output: bufio.NewReader(output)}
	return p, p.line()
}

func (p *tailnetProgram) line() map[string]any {
	p.t.Helper()
	type answer struct {
		raw []byte
		err error
	}
	done := make(chan answer, 1)
	go func() {
		raw, err := p.output.ReadBytes('\n')
		done <- answer{raw, err}
	}()
	select {
	case got := <-done:
		var out map[string]any
		if got.err != nil || json.Unmarshal(got.raw, &out) != nil {
			p.t.Fatalf("tailnet program: %s %v", got.raw, got.err)
		}
		return out
	case <-time.After(60 * time.Second):
		p.t.Fatal("the tailnet program does not answer")
		return nil
	}
}

func (p *tailnetProgram) ask(command map[string]any) map[string]any {
	p.t.Helper()
	raw, _ := json.Marshal(command)
	if _, err := p.input.Write(append(raw, '\n')); err != nil {
		p.t.Fatal(err)
	}
	return p.line()
}

// The diagnostics of an endpoint in a tailnet on this machine: regions, the
// other node and how the path to it changed. KIKO_GO_TAILNET is the program
// with the control server and the other node.
func TestRealCoreTailscaleDiagnostics(t *testing.T) {
	binary, version := realCore(t)
	program := os.Getenv("KIKO_GO_TAILNET")
	if program == "" || runtime.GOOS != "darwin" {
		t.Skip("set KIKO_GO_TAILNET, on macOS")
	}
	t.Setenv("TS_DISABLE_PORTMAPPER", "1")
	t.Setenv("TS_NO_LOGS_NO_SUPPORT", "true")
	_, info := startTailnet(t, program, "serve", map[string]any{})
	node, _ := startTailnet(t, program, "node", map[string]any{"directory": t.TempDir(), "name": "other", "control": info["control"]})

	// The core connects to this machine alone too.
	wrapper := filepath.Join(t.TempDir(), "core")
	script := fmt.Sprintf("#!/bin/sh\nexec sandbox-exec -p '%s' '%s' \"$@\"\n", localOnly, binary)
	if err := os.WriteFile(wrapper, []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	s, err := newServer(wrapper, t.TempDir(), version)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		stopRealCore(s)
		if t.Failed() {
			lines := s.logs.snapshot()
			t.Log(strings.Join(lines[max(0, len(lines)-60):], "\n"))
		}
	})
	config, _ := json.Marshal(map[string]any{
		"log":         map[string]any{"level": "debug"},
		"certificate": map[string]any{"certificate": []any{info["certificate"]}},
		"endpoints":   []any{map[string]any{"type": "tailscale", "tag": "ts", "control_url": info["control"], "hostname": "kiko", "state_directory": "tailscale"}},
		"outbounds":   []any{map[string]any{"type": "block", "tag": "none"}},
		"route":       map[string]any{"final": "none"},
	})
	if res := postJSON(s.apply, "POST", string(config)); res.Code != http.StatusOK {
		t.Fatalf("apply: %d %s", res.Code, res.Body)
	}
	if err := s.start(); err != nil {
		t.Fatal(err)
	}
	until := func(what string, condition func() bool) {
		t.Helper()
		for deadline := time.Now().Add(40 * time.Second); time.Now().Before(deadline); time.Sleep(200 * time.Millisecond) {
			if condition() {
				return
			}
		}
		t.Fatalf("timed out waiting for %s", what)
	}
	until("connection", func() bool { s.grpcTick(); return s.grpcActive() })
	// Pinging the other node from the app moves the path from the relay to a
	// direct one.
	var reply string
	until("a direct path", func() bool {
		self, _ := node.ask(map[string]any{"do": "status"})["Self"].(map[string]any)
		addresses, _ := self["TailscaleIPs"].([]any)
		if len(addresses) == 0 {
			return false
		}
		_, _, reply = serve(t, s.tailscalePing, http.MethodPost, fmt.Sprintf(`{"endpointTag":"ts","peerIP":%q}`, addresses[0]))
		return strings.Contains(strings.ReplaceAll(reply, " ", ""), `"isDirect":true`)
	})
	t.Log(reply)

	type change struct{ At, What, From, To string }
	type region struct {
		ID        int
		Code      string
		LatencyMs float64
	}
	var got struct {
		Netcheck struct {
			CheckedAt      string
			UDP            bool
			GlobalV4       string
			UPnP, PMP, PCP string
			CaptivePortal  string
			PreferredDERP  int
			Regions        []region
		}
		Peers []struct {
			StableID  string
			Endpoints []struct{ Address string }
			Changes   []change
		}
	}
	var body string
	until("diagnostics", func() bool {
		rec := httptest.NewRecorder()
		s.tailscaleDiagnostics(rec, httptest.NewRequest(http.MethodGet, "/api/v1/tailscale/diagnostics?endpointTag=ts&refresh=1", nil))
		body = rec.Body.String()
		if rec.Code != http.StatusOK {
			t.Fatalf("%d %s", rec.Code, body)
		}
		got.Peers, got.Netcheck.Regions = nil, nil
		if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
			t.Fatal(err)
		}
		// "What" is the name the app has words for.
		return len(got.Peers) == 1 && slices.ContainsFunc(got.Peers[0].Changes, func(c change) bool {
			return c.What == "handlePongConnLocked-bestAddr-update" && c.To != "" && c.At != "0"
		}) && len(got.Netcheck.Regions) == 1 && got.Netcheck.Regions[0].LatencyMs > 0
	})
	t.Log(body)
	check := got.Netcheck
	if check.PreferredDERP != 1 || check.Regions[0].ID != 1 || check.Regions[0].Code != "test1" {
		t.Errorf("region: %+v", check)
	}
	if !check.UDP || check.CheckedAt == "0" || !strings.HasPrefix(check.GlobalV4, "127.0.0.1:") {
		t.Errorf("network check: %+v", check)
	}
	if check.CaptivePortal == "true" || s.rustCore && check.UPnP+check.PMP+check.PCP != "" {
		t.Errorf("not looked for: %+v", check)
	}
	peer := got.Peers[0]
	if peer.StableID == "" || len(peer.Endpoints) == 0 {
		t.Errorf("peer: %+v", peer)
	}
}
