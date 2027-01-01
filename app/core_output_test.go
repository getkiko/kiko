package main

import (
	"encoding/json"
	"fmt"
	"net"
	"os"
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

// log.timestamp changes the core's other lines, not the one it ends with.
func TestRealCoreFatalStart(t *testing.T) {
	binary, version := realCore(t)
	for _, timestamp := range []bool{true, false} {
		t.Run(fmt.Sprintf("timestamp=%t", timestamp), func(t *testing.T) {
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
			res := postJSON(s.apply, "POST", fmt.Sprintf(`{"log":{"timestamp":%t},"inbounds":[{"type":"mixed","tag":"in","listen":"127.0.0.1","listen_port":%d}],"outbounds":[{"type":"direct","tag":"direct"}]}`, timestamp, busy.Addr().(*net.TCPAddr).Port))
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
		})
	}
}

// A configuration the check refuses at start is not tried again.
func TestRefusedStartIsNotRetried(t *testing.T) {
	s, err := newServer(writeScript(t, "printf '\\033[31mFATAL\\033[0m[0000] bad outbound\\n' >&2\nexit 1\n"), t.TempDir(), "test")
	if err != nil {
		t.Fatal(err)
	}
	if err := atomicWrite(filepath.Join(s.dataDir, "runtime", "config.json"), []byte("{}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.stop(true) })
	if err := s.start(); err == nil {
		t.Fatal("started")
	}
	got := s.snapshot()
	if got.State != "failed" || got.DesiredRunning || got.RestartIn != 0 || got.Error != "FATAL[0000] bad outbound" {
		t.Fatalf("%+v", got)
	}
}

func TestLaterCrashIsNotAFailedStart(t *testing.T) {
	testLaterCrash(t, "degraded", "", func(*server) {})
}

// testLaterCrash crashes a core that ran and logged nothing. What the log has
// of an earlier failed start, or of a configuration check refused, is not why
// it ended.
func testLaterCrash(t *testing.T, state, message string, setup func(*server)) {
	touch := func(path string) {
		t.Helper()
		if err := os.WriteFile(path, nil, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	for name, before := range map[string]func(t *testing.T, s *server, busy string){
		"an earlier start failed": func(t *testing.T, s *server, busy string) {
			touch(busy)
			if err := s.start(); err != nil {
				t.Fatal(err)
			}
			checkFatalStart(t, s, "address already in use")
			if err := os.Remove(busy); err != nil {
				t.Fatal(err)
			}
			if err := s.start(); err != nil {
				t.Fatal(err)
			}
		},
		"a configuration was refused": func(t *testing.T, s *server, _ string) {
			if err := s.start(); err != nil {
				t.Fatal(err)
			}
			if res := postJSON(s.apply, "POST", `{"outbounds":[{"type":"bad","tag":"x"}]}`); res.Code != 422 {
				t.Fatalf("%d %s", res.Code, res.Body)
			}
			if lines := strings.Join(s.logs.snapshot(), "\n"); !strings.Contains(lines, "[kiko] Configuration check failed: FATAL[0000] bad") {
				t.Fatalf("not logged: %s", lines)
			}
		},
	} {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			busy, crash := filepath.Join(dir, "busy"), filepath.Join(dir, "crash")
			s, err := newServer(writeScript(t, `
if [ "$1" = check ]; then
	if grep -q '"bad"' "$3"; then printf '\033[31mFATAL\033[0m[0000] bad outbound\n' >&2; exit 1; fi
	exit 0
fi
if [ -f `+busy+` ]; then printf '\033[31mFATAL\033[0m[0000] listen: address already in use\n' >&2; exit 1; fi
while [ ! -f `+crash+` ]; do sleep 0.02; done
exit 1
`), filepath.Join(dir, "data"), "test")
			if err != nil {
				t.Fatal(err)
			}
			if err := atomicWrite(filepath.Join(s.dataDir, "runtime", "config.json"), []byte("{}\n"), 0o600); err != nil {
				t.Fatal(err)
			}
			setup(s)
			t.Cleanup(func() { s.stop(true) })
			before(t, s, busy)
			touch(crash)
			deadline := time.Now().Add(5 * time.Second)
			for s.snapshot().PID != 0 && time.Now().Before(deadline) {
				time.Sleep(5 * time.Millisecond)
			}
			got := s.snapshot()
			if got.State != state || got.Error != message || state == "degraded" && (!got.DesiredRunning || got.RestartIn == 0) {
				t.Fatalf("%+v\n%q", got, s.logs.snapshot())
			}
		})
	}
}

func TestLogsSince(t *testing.T) {
	l := newLogBuffer(t.TempDir())
	add := func(n int) {
		for i := range n {
			l.lines, l.added = append(l.lines, fmt.Sprint(i)), l.added+1
		}
	}
	add(1998)
	mark := l.mark()
	if got := l.since(mark); len(got) != 0 {
		t.Fatalf("nothing added: %q", got)
	}
	for range 5 {
		l.add("new")
	}
	if got := l.since(mark); len(l.lines) != 2000 || len(got) != 5 || !strings.HasSuffix(got[0], " new") {
		t.Fatalf("past the limit: %d %q", len(l.lines), got)
	}
	l.clear()
	if got := l.since(mark); len(got) != 0 {
		t.Fatalf("cleared: %q", got)
	}
	l.add("later")
	if got := l.since(mark); len(got) != 1 || !strings.HasSuffix(got[0], " later") {
		t.Fatalf("after clearing: %q", got)
	}
}

// A core that cannot be run says nothing: why it did not run is the answer.
func TestApplyWithoutCoreSaysWhy(t *testing.T) {
	core := writeScript(t, "exit 0")
	s, err := newServer(core, filepath.Join(t.TempDir(), "data"), "test")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(core); err != nil {
		t.Fatal(err)
	}
	res := postJSON(s.apply, "POST", `{"outbounds":[{"type":"direct","tag":"x"}]}`)
	var body struct{ Error string }
	if err := json.Unmarshal(res.Body.Bytes(), &body); err != nil || res.Code != 422 || !strings.Contains(body.Error, core) {
		t.Fatalf("%d %s %v", res.Code, res.Body, err)
	}
}
