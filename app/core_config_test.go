package main

import (
	"bytes"
	"context"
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
	"reflect"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/getkiko/kiko/app/l10n"
)

// coreVersion is the version output of a real core.
func coreVersion(t *testing.T, binary string) string {
	t.Helper()
	out, err := exec.Command(binary, "version").CombinedOutput()
	if err != nil {
		t.Fatalf("version: %v\n%s", err, out)
	}
	return strings.TrimSpace(string(out))
}

// refusingCore is a fake core whose check refuses configurations that match
// an extended regular expression.
func refusingCore(t *testing.T, pattern string) string {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("shell fixture")
	}
	return writeScript(t, "if grep -qE '"+pattern+"' \"$3\"; then exit 1; fi\nexit 0\n")
}

// rustGaps is what the Rust core refused when this was written.
const rustGaps = `clash_api|default_mode|taildrop_directory|ssh_server|relay_server|system_interface|dtls_local_port|allow_insecure_crypto|kernel_`

// goRuntimeConfig is an applied configuration of the Go core with every
// option the Rust core lacks, and content that must survive.
const goRuntimeConfig = `{
  "dns": {"servers": [{"type": "tls", "tag": "dot", "server": "1.1.1.1", "tls": {"enabled": true, "kernel_rx": true, "server_name": "one.test"}}], "final": "dot"},
  "endpoints": [
    {"type": "tailscale", "tag": "ts", "hostname": "home", "state_directory": "tailscale", "taildrop_directory": "files", "ssh_server": true,
     "relay_server_port": 41641, "relay_server_static_endpoints": ["192.0.2.1:41641"], "system_interface": true, "system_interface_name": "utun9", "system_interface_mtu": 1280},
    {"type": "openconnect", "tag": "oc", "server": "https://127.0.0.1", "dtls_local_port": 4433, "allow_insecure_crypto": true}
  ],
  "experimental": {
    "cache_file": {"enabled": true, "store_fakeip": false},
    "clash_api": {"default_mode": "Global", "external_controller": "127.0.0.1:9090", "secret": "old"}
  },
  "inbounds": [
    {"type": "mixed", "tag": "in", "listen": "127.0.0.1", "listen_port": 2080},
    {"type": "tun", "tag": "tun", "address": ["172.19.0.1/30"], "stack": "gvisor", "mtu": 9000},
    {"type": "shadowsocks", "tag": "ss", "listen": "127.0.0.1", "listen_port": 2081, "method": "aes-128-gcm", "password": "a<b>&c", "managed": false}
  ],
  "outbounds": [
    {"type": "trojan", "tag": "node", "server": "192.0.2.1", "server_port": 443, "password": "p", "tls": {"enabled": true, "server_name": "a.test", "kernel_tx": true}},
    {"type": "selector", "tag": "proxy", "outbounds": ["node", "direct"]},
    {"type": "direct", "tag": "direct"}
  ],
  "route": {"final": "proxy", "rules": [{"clash_mode": "Direct", "outbound": "direct"}, {"domain": ["例子.test"], "outbound": "node"}]},
  "services": [{"type": "api", "tag": "kiko-api", "listen": "127.0.0.1", "listen_port": 4321, "secret": "kept", "config_revision": "old"}]
}
`

// rustRuntimeConfig is goRuntimeConfig without what the Rust core lacks.
const rustRuntimeConfig = `{
  "dns": {"servers": [{"type": "tls", "tag": "dot", "server": "1.1.1.1", "tls": {"enabled": true, "server_name": "one.test"}}], "final": "dot"},
  "endpoints": [
    {"type": "tailscale", "tag": "ts", "hostname": "home", "state_directory": "tailscale"},
    {"type": "openconnect", "tag": "oc", "server": "https://127.0.0.1"}
  ],
  "experimental": {"cache_file": {"enabled": true, "store_fakeip": false}},
  "inbounds": [
    {"type": "mixed", "tag": "in", "listen": "127.0.0.1", "listen_port": 2080},
    {"type": "tun", "tag": "tun", "address": ["172.19.0.1/30"], "mtu": 9000},
    {"type": "shadowsocks", "tag": "ss", "listen": "127.0.0.1", "listen_port": 2081, "method": "aes-128-gcm", "password": "a<b>&c", "managed": false}
  ],
  "outbounds": [
    {"type": "trojan", "tag": "node", "server": "192.0.2.1", "server_port": 443, "password": "p", "tls": {"enabled": true, "server_name": "a.test"}},
    {"type": "selector", "tag": "proxy", "outbounds": ["node", "direct"]},
    {"type": "direct", "tag": "direct"}
  ],
  "route": {"final": "proxy", "rules": [{"clash_mode": "Direct", "outbound": "direct"}, {"domain": ["例子.test"], "outbound": "node"}]},
  "services": [{"type": "api", "tag": "kiko-api", "listen": "127.0.0.1", "listen_port": 4321, "secret": "kept"}]
}
`

func parseConfig(t *testing.T, raw string) map[string]any {
	t.Helper()
	var config map[string]any
	if err := json.Unmarshal([]byte(raw), &config); err != nil {
		t.Fatalf("%v in %s", err, raw)
	}
	return config
}

// withoutRevision drops the revision, which follows the rest.
func withoutRevision(t *testing.T, config map[string]any) map[string]any {
	t.Helper()
	service := apiService(config)
	if service == nil || service["config_revision"] == "" || service["config_revision"] == "old" {
		t.Fatalf("API service: %v", service)
	}
	delete(service, "config_revision")
	return config
}

// convert does to the applied configuration what a start does, without
// running the core.
func convert(s *server) {
	record := s.migrateRuntimeConfig(context.Background())
	if accepted, _ := s.coreAccepts(context.Background(), filepath.Join(s.dataDir, "runtime", "config.json")); accepted {
		s.recordConversion(record)
	}
}

// startWith opens a server on a data directory holding raw as its applied
// configuration, and returns what the file is afterwards.
func startWith(t *testing.T, binary, version, dataDir, raw string) (*server, string) {
	t.Helper()
	path := filepath.Join(dataDir, "runtime", "config.json")
	if raw != "" {
		if err := atomicWrite(path, []byte(raw), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	s, err := newServer(binary, dataDir, version)
	if err != nil {
		t.Fatal(err)
	}
	convert(s)
	after, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return s, string(after)
}

func backups(t *testing.T, dataDir string) []string {
	t.Helper()
	files, err := filepath.Glob(filepath.Join(dataDir, "runtime", "config.backup-*.json"))
	if err != nil {
		t.Fatal(err)
	}
	return files
}

func TestMigrateRuntimeConfigToRust(t *testing.T) {
	core, dir := refusingCore(t, rustGaps), t.TempDir()
	s, after := startWith(t, core, rustCoreVersion, dir, goRuntimeConfig)
	if got, want := withoutRevision(t, parseConfig(t, after)), parseConfig(t, rustRuntimeConfig); !reflect.DeepEqual(got, want) {
		t.Fatalf("got  %v\nwant %v", got, want)
	}
	if s.rpc.port != 4321 || s.rpc.secret != "kept" {
		t.Fatalf("API service moved: %d %q", s.rpc.port, s.rpc.secret)
	}
	kept := backups(t, dir)
	if len(kept) != 1 {
		t.Fatalf("backups: %v", kept)
	}
	if before, _ := os.ReadFile(kept[0]); string(before) != goRuntimeConfig {
		t.Fatalf("backup: %s", before)
	}
	if runtime.GOOS != "windows" {
		for _, path := range []string{kept[0], filepath.Join(dir, "runtime", "config.json")} {
			if info, _ := os.Stat(path); info.Mode().Perm() != 0o600 {
				t.Errorf("%s: %v", path, info.Mode())
			}
		}
	}
	logs := strings.Join(s.logs.snapshot(), "\n")
	for _, option := range missingOptions {
		if !strings.Contains(logs, option.message) {
			t.Errorf("not logged: %s", option.message)
		}
	}
	for _, text := range []string{"“Global” ignored", kept[0]} {
		if !strings.Contains(logs, text) {
			t.Errorf("not logged: %s", text)
		}
	}
	// Again changes nothing and keeps no further backup.
	if _, again := startWith(t, core, rustCoreVersion, dir, ""); again != after || len(backups(t, dir)) != 1 {
		t.Fatalf("second start: %s", again)
	}
}

// A core that has caught up keeps every option, and the default mode moves
// to the API service.
func TestMigrateKeepsWhatTheCoreSupports(t *testing.T) {
	core, dir := refusingCore(t, "clash_api"), t.TempDir()
	_, after := startWith(t, core, rustCoreVersion, dir, goRuntimeConfig)
	want := parseConfig(t, goRuntimeConfig)
	delete(want["experimental"].(map[string]any), "clash_api")
	delete(want["inbounds"].([]any)[1].(map[string]any), "stack")
	service := apiService(want)
	service["default_mode"] = "Global"
	delete(service, "config_revision")
	if got := withoutRevision(t, parseConfig(t, after)); !reflect.DeepEqual(got, want) {
		t.Fatalf("got  %v\nwant %v", got, want)
	}
	if _, again := startWith(t, core, rustCoreVersion, dir, ""); again != after {
		t.Fatalf("second start: %s", again)
	}
}

// A file from before the API service gets one, else the app could not reach
// the core it starts.
func TestMigrateAddsTheAPIService(t *testing.T) {
	core, dir := refusingCore(t, rustGaps), t.TempDir()
	s, after := startWith(t, core, rustCoreVersion, dir, `{"outbounds":[{"type":"direct","tag":"direct"}]}`)
	service := apiService(parseConfig(t, after))
	if service == nil || s.rpc.port == 0 || service["listen_port"] != float64(s.rpc.port) || service["secret"] != s.rpc.secret || s.rpc.secret == "" {
		t.Fatalf("service %v, port %d", service, s.rpc.port)
	}
}

func TestMigrateLeavesUnreadableFiles(t *testing.T) {
	core := refusingCore(t, rustGaps)
	for _, raw := range []string{`{"experimental":{"clash_api":{"secret":"x"}}`, `{"experimental":{"clash_api":{}}} trailing`, `[]`, `null`, "\x00\x01", " "} {
		for _, version := range []string{rustCoreVersion, goCoreVersion} {
			dir := t.TempDir()
			if _, after := startWith(t, core, version, dir, raw); after != raw || len(backups(t, dir)) != 0 {
				t.Errorf("%q became %q", raw, after)
			}
		}
	}
	// Without an applied configuration none is made.
	dir := t.TempDir()
	if _, err := newServer(core, dir, rustCoreVersion); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(dir, "runtime", "config.json")); !os.IsNotExist(err) {
		t.Fatalf("config.json: %v", err)
	}
}

// Without a backup nothing is rewritten.
func TestMigrateNeedsABackup(t *testing.T) {
	core, dir := refusingCore(t, rustGaps), t.TempDir()
	_, after := startWith(t, core, rustCoreVersion, dir, goRuntimeConfig)
	kept := backups(t, dir)[0]
	// A directory in the backup's place cannot be replaced.
	if err := os.Remove(kept); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(kept, "x"), 0o700); err != nil {
		t.Fatal(err)
	}
	s, again := startWith(t, core, rustCoreVersion, dir, goRuntimeConfig)
	if again != goRuntimeConfig || again == after {
		t.Fatalf("rewritten without a backup: %s", again)
	}
	if !strings.Contains(strings.Join(s.logs.snapshot(), "\n"), "Failed to convert the applied configuration") {
		t.Fatal("failure not logged")
	}
}

// The Go core keeps its files as they are; one the Rust core ran gets its
// Clash API back.
func TestMigrateRuntimeConfigToGo(t *testing.T) {
	core, dir := refusingCore(t, "default_mode"), t.TempDir()
	if _, after := startWith(t, core, goCoreVersion, dir, goRuntimeConfig); after != goRuntimeConfig || len(backups(t, dir)) != 0 {
		t.Fatalf("a Go configuration changed: %s", after)
	}
	fromRust := parseConfig(t, rustRuntimeConfig)
	apiService(fromRust)["default_mode"] = "Direct"
	raw, _ := json.Marshal(fromRust)
	s, after := startWith(t, core, goCoreVersion, dir, string(raw))
	got := withoutRevision(t, parseConfig(t, after))
	clash, _ := got["experimental"].(map[string]any)["clash_api"].(map[string]any)
	if clash["external_controller"] != s.clashAddr || s.clashAddr == "" || clash["secret"] != s.clashSecret || clash["default_mode"] != "Direct" {
		t.Fatalf("clash_api %v", clash)
	}
	delete(got["experimental"].(map[string]any), "clash_api")
	if want := parseConfig(t, rustRuntimeConfig); !reflect.DeepEqual(got, want) {
		t.Fatalf("got  %v\nwant %v", got, want)
	}
	if _, again := startWith(t, core, goCoreVersion, dir, ""); again != after {
		t.Fatalf("second start: %s", again)
	}
}

func TestInjectRuntimeForRust(t *testing.T) {
	s, err := newServer(refusingCore(t, rustGaps), t.TempDir(), rustCoreVersion)
	if err != nil {
		t.Fatal(err)
	}
	build := func(raw string) (string, map[string]any) {
		out, err := s.injectRuntime(parseConfig(t, raw))
		if err != nil {
			t.Fatal(err)
		}
		return string(out), parseConfig(t, string(out))
	}
	text, config := build(goRuntimeConfig)
	for _, gone := range []string{"clash_api", "default_mode", "taildrop_directory", "ssh_server", "relay_server", "system_interface", "kernel_", "stack", "allow_insecure_crypto", "dtls_local_port"} {
		if strings.Contains(text, gone) {
			t.Errorf("%s is in %s", gone, text)
		}
	}
	first := apiService(config)
	if first == nil || first["secret"] == "" || first["listen_port"] == nil {
		t.Fatalf("API service: %v", first)
	}
	if again, _ := build(goRuntimeConfig); again != text {
		t.Fatalf("port, secret or content changed:\n%s\n%s", text, again)
	}
	// The applied file needs no migration when the server starts again.
	if _, after := startWith(t, s.singBox, rustCoreVersion, s.dataDir, text); after != text {
		t.Fatalf("migrated: %s", after)
	}
}

// What would change where traffic goes, or who may use an inbound, is left
// for the core to refuse.
func TestRustKeepsWhatMatters(t *testing.T) {
	s, err := newServer(refusingCore(t, rustGaps), t.TempDir(), rustCoreVersion)
	if err != nil {
		t.Fatal(err)
	}
	out, err := s.injectRuntime(parseConfig(t, `{
		"inbounds":[{"type":"shadowsocks","tag":"ss","password":"p","managed":true}],
		"outbounds":[{"type":"trojan","tag":"node","tls":{"enabled":true,"min_version":"1.0","max_version":"1.1"}},{"type":"naive","tag":"n"}],
		"services":[{"type":"usbip-client","tag":"usb","server":"127.0.0.1"}]}`))
	if err != nil {
		t.Fatal(err)
	}
	for _, kept := range []string{`"managed": true`, `"min_version": "1.0"`, `"max_version": "1.1"`, `"naive"`, `"usbip-client"`} {
		if !strings.Contains(string(out), kept) {
			t.Errorf("%s left out of %s", kept, out)
		}
	}
}

// usbipServices is one service of each kind, the refused ones first.
const usbipServices = `{"services":[
	{"type":"usbip-client","tag":"attach","server":"127.0.0.1"},
	{"type":"usbip-server","tag":"export","listen":"127.0.0.1","devices":[{"vendor_id":1}]},
	{"type":"usbip-server","tag":"lend","listen":"127.0.0.1","listen_port":%d,"provider":"dynamic"}],
	"outbounds":[{"type":"direct","tag":"direct"}]}`

// A USB/IP service the core does not take is left out, and said; the rest
// runs. A core that takes it keeps it.
func TestRustLeavesOutUSBIP(t *testing.T) {
	tags := func(pattern string) (tags, logs []string) {
		s, err := newServer(refusingCore(t, pattern), t.TempDir(), rustCoreVersion)
		if err != nil {
			t.Fatal(err)
		}
		out, err := s.injectRuntime(parseConfig(t, fmt.Sprintf(usbipServices, 3240)))
		if err != nil {
			t.Fatal(err)
		}
		services, _ := parseConfig(t, string(out))["services"].([]any)
		for _, item := range services {
			if tag, _ := item.(map[string]any)["tag"].(string); tag != "kiko-api" {
				tags = append(tags, tag)
			}
		}
		for _, line := range s.logs.snapshot() {
			if strings.Contains(line, "USB/IP") {
				logs = append(logs, line)
			}
		}
		return tags, logs
	}
	kept, logs := tags(`usbip-client|"devices"`)
	if !slices.Equal(kept, []string{"lend"}) || len(logs) != 2 || !strings.Contains(logs[0], "attach") || !strings.Contains(logs[1], "export") {
		t.Errorf("kept %q, said %q", kept, logs)
	}
	if kept, logs := tags("usbip"); len(kept) != 0 || len(logs) != 3 {
		t.Errorf("without USB/IP: kept %q, said %q", kept, logs)
	}
	if kept, logs := tags("nothing-refused"); len(kept) != 3 || len(logs) != 0 {
		t.Errorf("with USB/IP: kept %q, said %q", kept, logs)
	}
}

// The applied configuration of a user with USB/IP starts with the real
// core. Never with the Go core, which would open this computer's devices.
func TestRealCoreStartsWithoutUSBIP(t *testing.T) {
	binary, version := realCore(t)
	s, err := newServer(binary, t.TempDir(), version)
	if err != nil {
		t.Fatal(err)
	}
	if !s.rustCore {
		t.Skip("the Go core has USB/IP")
	}
	defer stopRealCore(s)
	if res := postJSON(s.apply, "POST", fmt.Sprintf(usbipServices, freeTCPPort(t))); res.Code != http.StatusOK {
		t.Fatalf("apply: %d %s", res.Code, res.Body)
	}
	if err := s.start(); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(20 * time.Second)
	for s.grpcTick(); !s.grpcActive(); s.grpcTick() {
		if time.Now().After(deadline) {
			t.Fatal(s.logs.snapshot())
		}
		time.Sleep(100 * time.Millisecond)
	}
}

func TestDefaultModeOnlyWhenSupported(t *testing.T) {
	inject := func(pattern, mode string) (map[string]any, string) {
		s, err := newServer(refusingCore(t, pattern), t.TempDir(), rustCoreVersion)
		if err != nil {
			t.Fatal(err)
		}
		out, err := s.injectRuntime(parseConfig(t, `{"experimental":{"clash_api":{"default_mode":"`+mode+`"}}}`))
		if err != nil {
			t.Fatal(err)
		}
		return apiService(parseConfig(t, string(out))), strings.Join(s.logs.snapshot(), "\n")
	}
	if service, logs := inject("nothing", "Direct"); service["default_mode"] != "Direct" || strings.Contains(logs, "default outbound mode") {
		t.Errorf("supported: %v %s", service, logs)
	}
	if service, logs := inject("default_mode", "Direct"); service["default_mode"] != nil || !strings.Contains(logs, "“Direct” ignored") {
		t.Errorf("not supported: %v %s", service, logs)
	}
	if service, logs := inject("default_mode", "Rule"); service["default_mode"] != nil || strings.Contains(logs, "default outbound mode") {
		t.Errorf("Rule: %v %s", service, logs)
	}
}

// A check that could not run is no answer: the option stays and is asked
// about again.
func TestCoreRefusesNeedsAnAnswer(t *testing.T) {
	s := &server{singBox: filepath.Join(t.TempDir(), "missing"), dataDir: t.TempDir()}
	if s.coreRefuses("{}") || len(s.probes.answers) != 0 {
		t.Fatalf("answers %v", s.probes.answers)
	}
	s.singBox = refusingCore(t, "x")
	if !s.coreRefuses(`{"x":1}`) || s.coreRefuses(`{}`) || len(s.probes.answers) != 2 {
		t.Fatalf("answers %v", s.probes.answers)
	}
}

// The log lines are said in the app's language.
func TestCoreConfigMessagesTranslated(t *testing.T) {
	messages := []string{coreNotReady,
		fmt.Sprintf("[kiko] Core does not support this USB/IP service yet, “%s” left out: it does not run", "usb"),
		fmt.Sprintf("[kiko] Core does not support a default outbound mode, “%s” ignored: it starts in the mode used last, or Rule", "Global"),
		"[kiko] Converted the applied configuration for this core; the previous one is /x",
		"[kiko] Failed to convert the applied configuration for this core: x"}
	for _, option := range missingOptions {
		messages = append(messages, option.message)
	}
	for _, message := range messages {
		for _, lang := range l10n.Languages {
			if l10n.Translate(message, lang) == message {
				t.Errorf("no %s for %q", lang, message)
			}
		}
	}
}

// stopRealCore stops the core and waits for the last traffic to be saved:
// the test's directory is removed next.
func stopRealCore(s *server) {
	s.stopGRPC()
	s.stop(true)
	s.usage.collection.Lock()
	defer s.usage.collection.Unlock()
}

func realCore(t *testing.T) (binary, version string) {
	t.Helper()
	binary = os.Getenv("KIKO_TEST_CORE")
	if binary == "" || runtime.GOOS == "windows" {
		t.Skip("set KIKO_TEST_CORE")
	}
	return binary, coreVersion(t, binary)
}

// The real core accepts the configuration it starts with, whichever core
// it was written for.
func TestRealCoreAcceptsMigratedConfig(t *testing.T) {
	binary, version := realCore(t)
	check := func(s *server) {
		t.Helper()
		out, err := s.coreCheckCommand(context.Background(), filepath.Join(s.dataDir, "runtime", "config.json")).CombinedOutput()
		if err != nil {
			t.Fatalf("check: %v\n%s", err, out)
		}
	}
	raw := goRuntimeConfig
	if !isRustCore(version) {
		raw = rustRuntimeConfig
	}
	dir := t.TempDir()
	s, after := startWith(t, binary, version, dir, raw)
	if after == raw {
		t.Fatal("not migrated")
	}
	check(s)
	if _, again := startWith(t, binary, version, dir, ""); again != after {
		t.Fatalf("second start changed it:\n%s\n%s", after, again)
	}
	for _, field := range []string{`"192.0.2.1"`, `"例子.test"`, `"state_directory"`, `"p"`} {
		if !strings.Contains(after, field) {
			t.Errorf("%s lost", field)
		}
	}
}

// An option the core refuses for a reason is the user's to change: applying
// fails with that reason, and nothing is written.
func TestRealCoreRefusalIsShown(t *testing.T) {
	binary, version := realCore(t)
	s, err := newServer(binary, t.TempDir(), version)
	if err != nil {
		t.Fatal(err)
	}
	res := postJSON(s.apply, "POST", `{"outbounds":[{"type":"trojan","tag":"node","server":"127.0.0.1","server_port":443,"password":"p","tls":{"enabled":true,"max_version":"1.1"}}]}`)
	if !isRustCore(version) {
		if res.Code != http.StatusOK {
			t.Fatalf("Go core: %d %s", res.Code, res.Body)
		}
		return
	}
	if res.Code != http.StatusUnprocessableEntity || !strings.Contains(res.Body.String(), "max_version") {
		t.Fatalf("%d %s", res.Code, res.Body)
	}
	if _, err := os.Stat(filepath.Join(s.dataDir, "runtime", "config.json")); !os.IsNotExist(err) {
		t.Fatalf("written: %v", err)
	}
}

// Everything the app asked the Clash API for, against a real core started
// by the app: mode, outbounds, latency, rule sets and traffic.
func TestRealCoreControl(t *testing.T) {
	binary, version := realCore(t)
	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/set.json":
			_, _ = io.WriteString(w, `{"version":3,"rules":[{"domain":["a.test"]}]}`)
		case "/data":
			_, _ = w.Write(bytes.Repeat([]byte("x"), 64<<10))
		default:
			w.WriteHeader(http.StatusNoContent)
		}
	}))
	defer target.Close()
	spare, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := spare.Addr().(*net.TCPAddr).Port
	spare.Close()

	s, err := newServer(binary, t.TempDir(), version)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		stopRealCore(s)
		if t.Failed() {
			t.Log(strings.Join(s.logs.snapshot(), "\n"))
		}
	})
	config := fmt.Sprintf(`{"log":{"level":"info"},
		"inbounds":[{"type":"mixed","tag":"in","listen":"127.0.0.1","listen_port":%d}],
		"outbounds":[{"type":"selector","tag":"proxy","outbounds":["a","b"]},{"type":"direct","tag":"a"},{"type":"direct","tag":"b"},{"type":"block","tag":"none"}],
		"route":{"final":"proxy","rules":[{"clash_mode":"Block","outbound":"none"},{"rule_set":["remote","mine"],"outbound":"none"}],"rule_set":[
			{"type":"remote","tag":"remote","format":"source","url":%q},{"type":"inline","tag":"mine","rules":[{"domain":["b.test"]}]}]},
		"experimental":{"cache_file":{"enabled":true},"clash_api":{"external_controller":"127.0.0.1:9090","default_mode":"Rule"}}}`, port, target.URL+"/set.json")
	if res := postJSON(s.apply, "POST", config); res.Code != http.StatusOK {
		t.Fatalf("apply: %d %s", res.Code, res.Body)
	}
	if err := s.start(); err != nil {
		t.Fatal(err)
	}
	eventually(t, "connection", func() bool { s.grpcTick(); return s.grpcActive() })
	eventually(t, "groups", func() bool { _, ok := s.grpcSelectors(); return ok })

	proxy, _ := url.Parse(fmt.Sprintf("http://127.0.0.1:%d", port))
	client := &http.Client{Timeout: 3 * time.Second, Transport: &http.Transport{Proxy: http.ProxyURL(proxy), DisableKeepAlives: true}}
	reach := func() error {
		response, err := client.Get(target.URL + "/data")
		if err != nil {
			return err
		}
		defer response.Body.Close()
		body, err := io.ReadAll(response.Body)
		if err == nil && len(body) != 64<<10 {
			err = fmt.Errorf("status %d, %d bytes", response.StatusCode, len(body))
		}
		return err
	}
	if err := reach(); err != nil {
		t.Fatal(err)
	}
	eventually(t, "traffic", func() bool {
		s.collectSingBoxMetrics()
		got := s.snapshot()
		return got.MetricsAvailable && got.DownloadTotal >= 64<<10 && got.MemoryBytes > 0
	})

	// The mode takes effect.
	for _, c := range []struct {
		mode    string
		reached bool
	}{{"Block", false}, {"Rule", true}} {
		if code, _, body := serve(t, s.setMode, http.MethodPatch, `{"mode":"`+c.mode+`"}`); code != http.StatusNoContent {
			t.Fatalf("mode: %d %s", code, body)
		}
		if err := reach(); (err == nil) != c.reached {
			t.Fatalf("mode %s: %v", c.mode, err)
		}
	}

	if code, _, body := serve(t, s.setSelector, http.MethodPatch, `{"selector":"proxy","outbound":"b"}`); code != http.StatusNoContent {
		t.Fatalf("select: %d %s", code, body)
	}
	if selectors, _ := s.grpcSelectors(); len(selectors) != 1 || selectors[0].Now != "b" {
		t.Fatalf("selected: %+v", selectors)
	}
	if code, _, body := serve(t, s.setSelector, http.MethodPatch, `{"selector":"proxy","outbound":"gone"}`); code != http.StatusNotFound || !strings.Contains(body, "gone") {
		t.Fatalf("select a missing outbound: %d %s", code, body)
	}

	for _, unified := range []bool{false, true} {
		got := s.testProxyTarget(context.Background(), latencyTarget{Tag: "a", URL: target.URL, Unified: unified})
		if got.Error != "" || got.Success != 1 || got.MedianMS <= 0 {
			t.Errorf("latency, unified=%v: %+v", unified, got)
		}
	}
	if got := s.testProxyTarget(context.Background(), latencyTarget{Tag: "gone", URL: target.URL}); got.Error == "" || got.Success != 0 {
		t.Errorf("latency of a missing outbound: %+v", got)
	}

	var remote map[string]any
	eventually(t, "rule sets", func() bool {
		code, reply, _ := serve(t, s.ruleSetStatus, http.MethodGet, "")
		list, _ := reply["ruleSets"].([]any)
		if code != http.StatusOK || len(list) != 2 {
			return false
		}
		remote, _ = list[0].(map[string]any)
		return remote["lastUpdatedAt"] != float64(0)
	})
	if remote["tag"] != "remote" || remote["type"] != "remote" {
		t.Errorf("rule set: %v", remote)
	}
	if code, reply, body := serve(t, s.updateRuleSet, http.MethodPost, `{"tag":"remote"}`); code != http.StatusOK || reply["tag"] != "remote" || reply["lastUpdatedAt"] == float64(0) {
		t.Errorf("update: %d %s", code, body)
	}
	for tag, want := range map[string]int{"mine": http.StatusBadRequest, "gone": http.StatusNotFound} {
		if code, reply, body := serve(t, s.updateRuleSet, http.MethodPost, `{"tag":"`+tag+`"}`); code != want || reply["error"] == nil {
			t.Errorf("update %s: %d %s", tag, code, body)
		}
	}
	for _, tag := range []string{"remote", "mine"} {
		if code, reply := postRuleSetSource(t, s, `{"tag":"`+tag+`"}`); code != http.StatusOK || reply.From != "core" || len(reply.Rules) != 1 || reply.Rules[0]["domain"] == nil {
			t.Errorf("source of %s: %d %+v", tag, code, reply)
		}
	}
	target.Close()
	if code, reply, body := serve(t, s.updateRuleSet, http.MethodPost, `{"tag":"remote"}`); code != http.StatusBadGateway || reply["error"] == nil {
		t.Errorf("failed update: %d %s", code, body)
	}
}

// The default mode is where a core without a saved mode starts.
func TestRealCoreDefaultMode(t *testing.T) {
	binary, version := realCore(t)
	target := httptest.NewServer(http.NotFoundHandler())
	defer target.Close()
	spare, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := spare.Addr().(*net.TCPAddr).Port
	spare.Close()
	s, err := newServer(binary, t.TempDir(), version)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { stopRealCore(s) })
	res := postJSON(s.apply, "POST", fmt.Sprintf(`{"inbounds":[{"type":"mixed","tag":"in","listen":"127.0.0.1","listen_port":%d}],
		"outbounds":[{"type":"direct","tag":"direct"},{"type":"block","tag":"none"}],
		"route":{"final":"direct","rules":[{"clash_mode":"Block","outbound":"none"},{"clash_mode":"Rule","outbound":"direct"}]},
		"experimental":{"clash_api":{"default_mode":"Block"}}}`, port))
	if res.Code != http.StatusOK {
		t.Fatalf("apply: %d %s", res.Code, res.Body)
	}
	if strings.Contains(strings.Join(s.logs.snapshot(), "\n"), "default outbound mode") {
		t.Fatal("the core has no default_mode")
	}
	if err := s.start(); err != nil {
		t.Fatal(err)
	}
	eventually(t, "connection", func() bool { s.grpcTick(); return s.grpcActive() })
	proxy, _ := url.Parse(fmt.Sprintf("http://127.0.0.1:%d", port))
	client := &http.Client{Timeout: 3 * time.Second, Transport: &http.Transport{Proxy: http.ProxyURL(proxy), DisableKeepAlives: true}}
	// The target answers 404, the core 502 for it.
	reached := func() bool {
		response, err := client.Get(target.URL)
		if err != nil {
			return false
		}
		response.Body.Close()
		return response.StatusCode == http.StatusNotFound
	}
	if reached() {
		t.Fatal("reached in mode Block")
	}
	if code, _, body := serve(t, s.setMode, http.MethodPatch, `{"mode":"Rule"}`); code != http.StatusNoContent {
		t.Fatalf("mode: %d %s", code, body)
	}
	if !reached() {
		t.Fatal("not reached in mode Rule")
	}
}

// What this version writes for a new document, the Go core an older Kiko
// ships takes: going back to it still starts. The default mode Rule is not
// written, as that core does not know the option.
func TestDefaultConfigStartsAnOlderKiko(t *testing.T) {
	binary, version := realCore(t)
	older := os.Getenv("KIKO_GO")
	if older == "" || !isRustCore(version) {
		t.Skip("set KIKO_TEST_CORE to the Rust core and KIKO_GO to the Go one")
	}
	raw, err := os.ReadFile("testdata/default-config.json")
	if err != nil {
		t.Fatal(err)
	}
	s, err := newServer(binary, t.TempDir(), version)
	if err != nil {
		t.Fatal(err)
	}
	out, err := s.injectRuntime(parseConfig(t, string(raw)))
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(s.dataDir, "runtime", "config.json")
	if err := atomicWrite(path, out, 0o600); err != nil {
		t.Fatal(err)
	}
	for _, core := range []string{binary, older} {
		cmd := exec.Command(core, "check", "-c", path)
		cmd.Dir = s.dataDir
		if output, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("%s refuses it: %s\n%s", core, output, out)
		}
	}
}

// Rule, in any case, is not written; another mode is.
func TestRuleDefaultModeIsNotWritten(t *testing.T) {
	for mode, written := range map[string]bool{"Rule": false, "rule": false, "Global": true} {
		s, err := newServer(refusingCore(t, "nothing-refused"), t.TempDir(), rustCoreVersion)
		if err != nil {
			t.Fatal(err)
		}
		out, err := s.injectRuntime(parseConfig(t, `{"experimental":{"clash_api":{"default_mode":"`+mode+`"}}}`))
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(string(out), "default_mode") != written {
			t.Errorf("%s: %s", mode, out)
		}
	}
}

// The server opens without asking the core anything about the applied
// configuration: a slow core does not delay listening. The start converts.
func TestRuntimeConfigIsConvertedByTheStart(t *testing.T) {
	core, dir := refusingCore(t, rustGaps), t.TempDir()
	path := filepath.Join(dir, "runtime", "config.json")
	if err := atomicWrite(path, []byte(goRuntimeConfig), 0o600); err != nil {
		t.Fatal(err)
	}
	slow := writeScript(t, "exec sleep 60\n")
	began := time.Now()
	s, err := newServer(slow, dir, rustCoreVersion)
	if err != nil {
		t.Fatal(err)
	}
	if after, _ := os.ReadFile(path); string(after) != goRuntimeConfig || time.Since(began) > 5*time.Second {
		t.Fatalf("opening took %s, left %s", time.Since(began), after)
	}
	s.singBox = core
	_ = s.start()
	defer s.stop(true)
	if after, _ := os.ReadFile(path); strings.Contains(string(after), "clash_api") {
		t.Fatalf("not converted: %s", after)
	}
	var writer runtimeWriter
	if err := readJSON(s.runtimeWriterPath(), &writer); err != nil || writer.Config != fileDigest([]byte(runtimeText(t, dir))) {
		t.Fatalf("the start records its core: %+v %v", writer, err)
	}
}

// appliedFiles writes config.json and the run configuration made from it, in
// the order an apply does, and gives a server on them.
func appliedFiles(t *testing.T, binary, version, dir, source, made string) *server {
	t.Helper()
	for _, content := range []struct{ name, data string }{{"config.json", source}, {"runtime/config.json", made}} {
		if err := atomicWrite(filepath.Join(dir, content.name), []byte(content.data), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	s, err := newServer(binary, dir, version)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func runtimeText(t *testing.T, dir string) string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(dir, "runtime", "config.json"))
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

const appliedSource = `{
  "endpoints": [{"type": "tailscale", "tag": "ts", "state_directory": "tailscale", "taildrop_directory": "files"}],
  "outbounds": [{"type": "direct", "tag": "direct"}],
  "services": [{"type": "usbip-client", "tag": "usb", "server": "127.0.0.1"}]
}`

const appliedMade = `{
  "endpoints": [{"type": "tailscale", "tag": "ts", "state_directory": "tailscale", "taildrop_directory": "files"}],
  "outbounds": [{"type": "direct", "tag": "direct"}],
  "experimental": {"clash_api": {"external_controller": "127.0.0.1:9090", "secret": "old"}},
  "services": [{"type": "usbip-client", "tag": "usb", "server": "127.0.0.1"},
    {"type": "api", "tag": "kiko-api", "listen": "127.0.0.1", "listen_port": 4321, "secret": "kept"}]
}`

// What one core lacked is back when a core that has it starts, made again
// from config.json, on the same port with the same secret.
func TestRuntimeConfigIsMadeAgainForAnotherCore(t *testing.T) {
	lacks, has := refusingCore(t, `clash_api|taildrop_directory|usbip`), refusingCore(t, "nothing-refused")
	dir := t.TempDir()
	keepsAPI := func(step string) {
		t.Helper()
		service := apiService(parseConfig(t, runtimeText(t, dir)))
		if service == nil || service["secret"] != "kept" || service["listen_port"] != float64(4321) {
			t.Fatalf("%s: %v", step, service)
		}
	}
	convert(appliedFiles(t, lacks, rustCoreVersion, dir, appliedSource, appliedMade))
	text := runtimeText(t, dir)
	if strings.Contains(text, "taildrop_directory") || strings.Contains(text, "usbip") || strings.Contains(text, "clash_api") {
		t.Fatal(text)
	}
	keepsAPI("first")
	if len(backups(t, dir)) != 1 {
		t.Fatal(backups(t, dir))
	}
	// The same core again: nothing to do, even if it would now say otherwise.
	s, err := newServer(has, dir, rustCoreVersion)
	if err != nil {
		t.Fatal(err)
	}
	convert(s)
	if runtimeText(t, dir) != text {
		t.Fatal("made again for the same core")
	}
	s, err = newServer(has, dir, "kiko version 0.2.0")
	if err != nil {
		t.Fatal(err)
	}
	convert(s)
	text = runtimeText(t, dir)
	if !strings.Contains(text, "taildrop_directory") || !strings.Contains(text, "usbip-client") {
		t.Fatalf("not back: %s", text)
	}
	keepsAPI("newer")
	// An older Kiko writes the file, which the record does not know of.
	if err := atomicWrite(filepath.Join(dir, "runtime", "config.json"), []byte(appliedMade), 0o600); err != nil {
		t.Fatal(err)
	}
	convert(s)
	if text = runtimeText(t, dir); strings.Contains(text, "clash_api") || !strings.Contains(text, "usbip-client") {
		t.Fatalf("after an older Kiko: %s", text)
	}
	keepsAPI("older Kiko")
}

// A config.json newer than the run configuration was not applied, and one
// whose result the core refuses is no use: the file itself is rewritten.
func TestRuntimeConfigIsRewrittenWhenItCannotBeMadeAgain(t *testing.T) {
	draft := `{"outbounds": [{"type": "direct", "tag": "not-applied"}]}`
	for name, test := range map[string]struct {
		source, refused string
		newer           bool
	}{
		"not applied":   {draft, `clash_api`, true},
		"refused":       {draft, `clash_api|not-applied`, false},
		"unreadable":    {"{", `clash_api`, false},
		"bad reference": {`{"outbounds": [], "route": {"final": "not-applied"}}`, `clash_api`, false},
	} {
		dir := t.TempDir()
		s := appliedFiles(t, refusingCore(t, test.refused), rustCoreVersion, dir, test.source, appliedMade)
		if test.newer {
			later := time.Now().Add(time.Minute)
			if err := os.Chtimes(filepath.Join(dir, "config.json"), later, later); err != nil {
				t.Fatal(err)
			}
		}
		convert(s)
		text := runtimeText(t, dir)
		if strings.Contains(text, "not-applied") || strings.Contains(text, "clash_api") || !strings.Contains(text, "usbip-client") {
			t.Errorf("%s: %s", name, text)
		}
	}
}

// An apply records its core, so the next start leaves its file alone.
func TestApplyRecordsTheCore(t *testing.T) {
	dir := t.TempDir()
	s, err := newServer(refusingCore(t, "nothing-refused"), dir, rustCoreVersion)
	if err != nil {
		t.Fatal(err)
	}
	if res := postJSON(s.apply, "POST", appliedSource); res.Code != http.StatusOK {
		t.Fatalf("apply: %d %s", res.Code, res.Body)
	}
	var writer runtimeWriter
	if err := readJSON(s.runtimeWriterPath(), &writer); err != nil || writer.Core != versionLine(rustCoreVersion) || writer.Config != fileDigest([]byte(runtimeText(t, dir))) {
		t.Fatalf("%+v %v", writer, err)
	}
}

// A check that did not run to its end, stopped at the time limit or by a
// signal, is no refusal, and is not remembered.
func TestUnansweredProbeIsNoRefusal(t *testing.T) {
	previous := probeTimeout
	t.Cleanup(func() { probeTimeout = previous })
	for name, script := range map[string]string{"stuck": "exec sleep 60\n", "killed": "kill -9 $$\n"} {
		probeTimeout = time.Second
		s, err := newServer(writeScript(t, script), t.TempDir(), rustCoreVersion)
		if err != nil {
			t.Fatal(err)
		}
		began := time.Now()
		if s.coreRefuses("{}") || time.Since(began) > 30*time.Second {
			t.Fatalf("%s: a refusal after %s", name, time.Since(began))
		}
		probeTimeout = previous
		s.singBox = writeScript(t, "exit 1\n")
		if !s.coreRefuses("{}") {
			t.Fatalf("%s: the answer was remembered", name)
		}
	}
}

// startOnce starts the core of a new server on dir and stops it.
func startOnce(t *testing.T, binary, version, dir string) {
	t.Helper()
	s, err := newServer(binary, dir, version)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.start(); err != nil {
		t.Fatal(err)
	}
	s.stop(true)
}

// An apply cut off between its two files leaves a config.json that was never
// applied. Starting on it, and a later change of core, do not apply it.
func TestHalfAppliedConfigNeverTakesEffect(t *testing.T) {
	core := refusingCore(t, "nothing-refused")
	for _, recorded := range []bool{true, false} {
		dir := t.TempDir()
		s := appliedFiles(t, core, rustCoreVersion, dir, appliedSource, appliedMade)
		if recorded {
			s.recordApplied()
		}
		draft := strings.Replace(appliedSource, `"tag": "direct"}`, `"tag": "direct"}, {"type": "direct", "tag": "not-applied"}`, 1)
		path := filepath.Join(dir, "config.json")
		if err := atomicWrite(path, []byte(draft), 0o600); err != nil || draft == appliedSource {
			t.Fatal(err)
		}
		// Later than the run configuration, also on a coarse clock.
		later := time.Now().Add(time.Second)
		if err := os.Chtimes(path, later, later); err != nil {
			t.Fatal(err)
		}
		for _, version := range []string{rustCoreVersion, "kiko version 0.2.0", "kiko version 0.3.0"} {
			startOnce(t, core, version, dir)
			if text := runtimeText(t, dir); strings.Contains(text, "not-applied") {
				t.Fatalf("recorded %v, %s: %s", recorded, version, text)
			}
		}
	}
}

// A check or a probe that got no answer records nothing: the next start makes
// the configuration again, with what the old core lacked.
func TestUnansweredConversionIsMadeAgain(t *testing.T) {
	previous := probeTimeout
	t.Cleanup(func() { probeTimeout = previous })
	source := strings.Replace(appliedSource, `{`, `{"mitm": {"enabled": false},`, 1)
	for _, stuck := range []string{"candidate.json", "-probe.json"} {
		dir, once := t.TempDir(), filepath.Join(t.TempDir(), "stuck")
		lacks := refusingCore(t, "taildrop_directory")
		appliedFiles(t, lacks, rustCoreVersion, dir, source, appliedMade).recordApplied()
		startOnce(t, lacks, "kiko version 0.1.1", dir)
		if text := runtimeText(t, dir); strings.Contains(text, "taildrop_directory") {
			t.Fatal(text)
		}
		// The next core has it, and does not answer once.
		has := writeScript(t, "case \"$3\" in *"+stuck+") if [ -f '"+once+"' ]; then rm '"+once+"'; exec sleep 60; fi;; esac\nexit 0\n")
		if err := os.WriteFile(once, nil, 0o600); err != nil {
			t.Fatal(err)
		}
		s, err := newServer(has, dir, "kiko version 0.2.0")
		if err != nil {
			t.Fatal(err)
		}
		var before, after runtimeWriter
		if err := readJSON(s.runtimeWriterPath(), &before); err != nil {
			t.Fatal(err)
		}
		probeTimeout = 2 * time.Second
		err = s.start()
		probeTimeout = previous
		if err != nil {
			t.Fatal(err)
		}
		s.stop(true)
		_ = readJSON(s.runtimeWriterPath(), &after)
		if _, err := os.Stat(once); err == nil || after != before {
			t.Fatalf("%s: recorded %+v, was %+v", stuck, after, before)
		}
		startOnce(t, has, "kiko version 0.2.0", dir)
		if text := runtimeText(t, dir); !strings.Contains(text, "taildrop_directory") {
			t.Fatalf("%s: not back: %s", stuck, text)
		}
		_ = readJSON(s.runtimeWriterPath(), &after)
		if after.Core != "kiko version 0.2.0" || after.Source != fileDigest([]byte(source)) {
			t.Fatalf("%s: %+v", stuck, after)
		}
	}
}

// Only the three newest backups stay, and no other file goes.
func TestRuntimeBackupsArePruned(t *testing.T) {
	dir := t.TempDir()
	s := appliedFiles(t, refusingCore(t, "nothing-refused"), rustCoreVersion, dir, appliedSource, appliedMade)
	other := filepath.Join(dir, "runtime", "config.backup-mine.json")
	for i, name := range []string{"00000001", "00000002", "00000003", "00000004"} {
		for _, file := range []string{filepath.Join(dir, "runtime", "config.backup-"+name+".json"), other} {
			if err := atomicWrite(file, []byte("{}"), 0o600); err != nil {
				t.Fatal(err)
			}
			old := time.Now().Add(time.Duration(i-10) * time.Hour)
			if err := os.Chtimes(file, old, old); err != nil {
				t.Fatal(err)
			}
		}
	}
	path := filepath.Join(dir, "runtime", "config.json")
	applied := time.Now().Add(-time.Hour).Truncate(time.Second)
	if err := os.Chtimes(path, applied, applied); err != nil {
		t.Fatal(err)
	}
	s.replaceRuntimeConfig([]byte(appliedMade), []byte("{}"))
	// The rewritten file keeps the time it was applied at.
	if info, err := os.Stat(path); err != nil || !info.ModTime().Equal(applied) {
		t.Fatal(info.ModTime(), err)
	}
	var left []string
	for _, path := range backups(t, dir) {
		left = append(left, filepath.Base(path))
	}
	want := []string{"config.backup-00000003.json", "config.backup-00000004.json", "config.backup-" + fileDigest([]byte(appliedMade))[:8] + ".json", "config.backup-mine.json"}
	slices.Sort(left)
	slices.Sort(want)
	if !slices.Equal(left, want) {
		t.Fatalf("left %q, want %q", left, want)
	}
}

// The backup just written stays when the others are dated later than it.
func TestNewBackupSurvivesAClockSetBack(t *testing.T) {
	dir := t.TempDir()
	s := appliedFiles(t, refusingCore(t, "nothing-refused"), rustCoreVersion, dir, appliedSource, appliedMade)
	later := time.Now().Add(time.Hour)
	for _, name := range []string{"00000001", "00000002", "00000003"} {
		path := filepath.Join(dir, "runtime", "config.backup-"+name+".json")
		if err := atomicWrite(path, []byte("{}"), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.Chtimes(path, later, later); err != nil {
			t.Fatal(err)
		}
	}
	s.replaceRuntimeConfig([]byte(appliedMade), []byte("{}"))
	written := filepath.Join(dir, "runtime", "config.backup-"+fileDigest([]byte(appliedMade))[:8]+".json")
	if data, err := os.ReadFile(written); err != nil || string(data) != appliedMade {
		t.Fatalf("new backup: %q %v", data, err)
	}
	if left := backups(t, dir); len(left) != runtimeBackups {
		t.Fatalf("left %q", left)
	}
}

// With a record about the run configuration, the times say nothing: only
// whether config.json is the recorded one.
func TestRecordedSourceDecidesNotTheTimes(t *testing.T) {
	core := refusingCore(t, "nothing-refused")
	// What a core without the directory was given.
	made := strings.Replace(appliedMade, `, "taildrop_directory": "files"`, "", 1)
	for _, changed := range []bool{false, true} {
		dir := t.TempDir()
		appliedFiles(t, core, rustCoreVersion, dir, appliedSource, made).recordApplied()
		path := filepath.Join(dir, "config.json")
		// Unchanged but touched later, or changed but dated earlier.
		at := time.Now().Add(time.Hour)
		if changed {
			at = time.Now().Add(-time.Hour)
			if err := atomicWrite(path, []byte(strings.Replace(appliedSource, "files", "other", 1)), 0o600); err != nil {
				t.Fatal(err)
			}
		}
		if err := os.Chtimes(path, at, at); err != nil {
			t.Fatal(err)
		}
		startOnce(t, core, "kiko version 0.2.0", dir)
		if text := runtimeText(t, dir); strings.Contains(text, "taildrop_directory") == changed {
			t.Fatalf("changed %v: %s", changed, text)
		}
	}
}
