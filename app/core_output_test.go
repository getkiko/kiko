package main

import (
	"fmt"
	"net"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

// A core that ends at once: the outputs are those of the real cores, with a
// port in use.
func TestFatalStartShowsTheReason(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("shell fixture")
	}
	for name, c := range map[string]struct{ output, reason string }{
		"go": {`\033[31mFATAL\033[0m[0000] start service: start inbound: start inbound/mixed[in]: listen tcp 127.0.0.1:50643: bind: address already in use\n`,
			"start service: start inbound: start inbound/mixed[in]: listen tcp 127.0.0.1:50643: bind: address already in use"},
		"rust": {`\033[36mINFO\033[0m[0000] network: updated default interface en0, index 5\n\033[31mFATAL\033[0m[0000] start service: start inbound/mixed[in]: listen tcp 127.0.0.1:50643: Address already in use (os error 48)\n`,
			"start service: start inbound/mixed[in]: listen tcp 127.0.0.1:50643: Address already in use (os error 48)"},
		"plain": {`FATAL[0000] startup failed\n`, "startup failed"},
	} {
		t.Run(name, func(t *testing.T) {
			s, err := newServer(writeScript(t, "if [ \"$1\" = check ]; then exit 0; fi\nprintf '"+c.output+"'\nexit 1\n"), t.TempDir(), "test")
			if err != nil {
				t.Fatal(err)
			}
			if err := atomicWrite(filepath.Join(s.dataDir, "runtime", "config.json"), []byte("{}\n"), 0o600); err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { s.stop(true) })
			if err := s.start(); err != nil {
				t.Fatal(err)
			}
			checkFatalStart(t, s, c.reason)
		})
	}
}

// checkFatalStart waits for the started core to end, and checks that the
// state says why and that it is not started again.
func checkFatalStart(t *testing.T, s *server, reason string) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for s.snapshot().State == "running" && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	got := s.snapshot()
	if got.State != "failed" || got.DesiredRunning || !strings.HasPrefix(got.Error, "The core failed to start: ") || !strings.Contains(got.Error, reason) || strings.Contains(got.Error, "\x1b") {
		t.Fatalf("%+v\n%q", got, s.logs.snapshot())
	}
}

func TestRealCoreFatalStart(t *testing.T) {
	binary, version := realCore(t)
	s, err := newServer(binary, t.TempDir(), version)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { stopRealCore(s) })
	busy, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer busy.Close()
	res := postJSON(s.apply, "POST", fmt.Sprintf(`{"inbounds":[{"type":"mixed","tag":"in","listen":"127.0.0.1","listen_port":%d}],"outbounds":[{"type":"direct","tag":"direct"}]}`, busy.Addr().(*net.TCPAddr).Port))
	if res.Code != 200 {
		t.Fatalf("apply: %d %s", res.Code, res.Body)
	}
	if err := s.start(); err != nil {
		t.Fatal(err)
	}
	checkFatalStart(t, s, "ddress already in use")

	// What check refuses reads plainly too.
	res = postJSON(s.apply, "POST", `{"outbounds":[{"type":"nonsense","tag":"x"}]}`)
	if body := res.Body.String(); res.Code != 422 || !strings.Contains(body, "nonsense") || strings.Contains(body, `u001b`) {
		t.Fatalf("refused: %d %s", res.Code, body)
	}
}
