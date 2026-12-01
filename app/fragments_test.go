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

	"github.com/sagernet/sing-box/daemon"
)

// vmFragment is the fragment Kiko Space keeps for a virtual machine:
// a SOCKS inbound, its DNS and its exit through outbound.
func vmFragment(name, outbound string) string {
	p := "frag-" + name + "-"
	return `{
		"inbounds": [{"type": "socks", "tag": "` + p + `in", "listen": "127.0.0.1", "listen_port": 20000}],
		"outbounds": [{"type": "direct", "tag": "` + p + `direct"}],
		"dns": {
			"servers": [{"type": "udp", "tag": "` + p + `dns", "server": "1.1.1.1", "detour": "` + outbound + `"}],
			"rules": [{"inbound": "` + p + `in", "server": "` + p + `dns"}]
		},
		"route": {"rules": [
			{"inbound": ["` + p + `in"], "ip_cidr": ["10.0.0.0/8"], "action": "reject"},
			{"inbound": ["` + p + `in"], "action": "route", "outbound": "` + outbound + `"}
		]}
	}`
}

func mustFragment(t *testing.T, data string) fragment {
	t.Helper()
	f, err := decodeFragment([]byte(data))
	if err != nil {
		t.Fatal(err)
	}
	return f
}

func TestValidateFragment(t *testing.T) {
	if _, refs, err := validateFragment("vm-a", mustFragment(t, vmFragment("vm-a", "proxy"))); err != nil {
		t.Fatal(err)
	} else if strings.Join(refs.outbounds, ",") != "proxy" || len(refs.dnsServers)+len(refs.ruleSets) != 0 {
		t.Fatalf("refs=%+v", refs)
	}
	// A DNS rule matching any outbound names none.
	if _, refs, err := validateFragment("a", mustFragment(t, `{"inbounds":[{"type":"socks","tag":"frag-a-in"}],"dns":{"rules":[{"inbound":"frag-a-in","outbound":"any","action":"reject"}]}}`)); err != nil || len(refs.outbounds) != 0 {
		t.Fatalf("any: %v %+v", err, refs)
	}
	in := `"inbounds":[{"type":"socks","tag":"frag-a-in"}]`
	for body, want := range map[string]string{
		`{` + in + `}`:    "", // inbounds only
		`{"inbounds":[]}`: "needs an inbound",
		`{"inbounds":[{"type":"socks","tag":"frag-b-in"}]}`:                                            "does not start with frag-a-",
		`{"inbounds":[{"type":"socks","tag":"frag-a-"}]}`:                                              "does not start with frag-a-",
		`{"inbounds":[{"type":"tun","tag":"frag-a-in"}]}`:                                              "TUN",
		`{"inbounds":[{"tag":"frag-a-in"}]}`:                                                           "no type",
		`{` + in + `,"outbounds":[{"type":"direct","tag":"direct"}]}`:                                  "does not start with frag-a-",
		`{` + in + `,"route":{"rules":[{"action":"reject"}]}}`:                                         "names its inbounds",
		`{` + in + `,"route":{"rules":[{"inbound":"mixed-in","action":"reject"}]}}`:                    "not the fragment's",
		`{` + in + `,"route":{"rules":[{"inbound":"frag-a-in","invert":true,"action":"reject"}]}}`:     "inverted",
		`{` + in + `,"route":{"rules":[{"type":"logical","mode":"or","rules":[],"action":"reject"}]}}`: "logical",
		`{` + in + `,"route":{"rules":[{"inbound":"frag-a-in","script":["x"],"action":"reject"}]}}`:    "scripts",
		`{` + in + `,"dns":{"rules":[{"inbound":"frag-a-in","action":"script"}]}}`:                     "scripts",
		`{"inbounds":[{"type":"socks","tag":"frag-a-in","detour":"mixed-in"}]}`:                        "not the fragment's",
		`{` + in + `,"route":{"rules":[{"inbound":"frag-a-in","outbound":"frag-a-in"}]}}`:              "not its own",
		`{` + in + `,"route":{"rules":[{"inbound":"frag-a-in","outbound":"frag-b-out"}]}}`:             "not its own",
	} {
		f, err := decodeFragment([]byte(body))
		if err == nil {
			_, _, err = validateFragment("a", f)
		}
		if want == "" && err != nil || want != "" && (err == nil || !strings.Contains(err.Error(), want)) {
			t.Errorf("%s: err=%v, want %q", body, err, want)
		}
	}
	if _, err := decodeFragment([]byte(`{"inbounds":[],"log":{}}`)); err == nil {
		t.Error("unknown field accepted")
	}
	for _, name := range []string{"", "VM", "-a", "a/b", "a.b", strings.Repeat("a", 65)} {
		if _, _, err := validateFragment(name, mustFragment(t, `{"inbounds":[{"type":"socks","tag":"frag-`+name+`-in"}]}`)); err == nil {
			t.Errorf("name %q accepted", name)
		}
	}
}

// mergeServer is a server whose core supports HTTPS decryption, so that
// fragments' rules skip it.
func mergeServer(t *testing.T) *server {
	s := &server{dataDir: t.TempDir()}
	s.mitm.probeOnce.Do(func() { s.mitm.supported = true })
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

const mergeDocument = `{
	"inbounds": [{"type": "mixed", "tag": "mixed-in", "listen_port": 7890}],
	"outbounds": [{"type": "direct", "tag": "proxy"}],
	"dns": {"servers": [{"type": "local", "tag": "local"}], "rules": [{"domain": ["a.example"], "server": "local"}]},
	"route": {"rules": [{"action": "sniff"}, {"domain": ["b.example"], "outbound": "proxy"}], "final": "proxy"}
}`

func TestMergeFragmentsOrdersAndScopesRules(t *testing.T) {
	s := mergeServer(t)
	config := decodeConfig(t, mergeDocument)
	fragments := []namedFragment{
		{"vm-a", mustFragment(t, vmFragment("vm-a", "proxy"))},
		{"vm-b", mustFragment(t, `{"inbounds":[{"type":"socks","tag":"frag-vm-b-in"}],"route":{"rules":[{"inbound":"frag-vm-b-in","action":"reject"}]}}`)},
	}
	if err := s.mergeFragments(config, fragments); err != nil {
		t.Fatal(err)
	}
	data, _ := json.Marshal(config)
	var got struct {
		Inbounds  []map[string]any `json:"inbounds"`
		Outbounds []map[string]any `json:"outbounds"`
		DNS       struct {
			Servers []map[string]any `json:"servers"`
			Rules   []map[string]any `json:"rules"`
		} `json:"dns"`
		Route struct {
			Rules []map[string]any `json:"rules"`
		} `json:"route"`
	}
	_ = json.Unmarshal(data, &got)
	tags := func(items []map[string]any) (out []string) {
		for _, item := range items {
			out = append(out, item["tag"].(string))
		}
		return
	}
	if strings.Join(tags(got.Inbounds), ",") != "mixed-in,frag-vm-a-in,frag-vm-b-in" ||
		strings.Join(tags(got.Outbounds), ",") != "proxy,frag-vm-a-direct" ||
		strings.Join(tags(got.DNS.Servers), ",") != "local,frag-vm-a-dns" {
		t.Fatalf("entries: %s", data)
	}
	rules := func(items []map[string]any) (out []string) {
		for _, rule := range items {
			encoded, _ := json.Marshal(rule)
			out = append(out, string(encoded))
		}
		return
	}
	wantRoute := []string{
		`{"action":"route-options","inbound":["frag-vm-a-in"],"mitm":"skip"}`,
		`{"action":"reject","inbound":["frag-vm-a-in"],"ip_cidr":["10.0.0.0/8"]}`,
		`{"action":"route","inbound":["frag-vm-a-in"],"mitm":"skip","outbound":"proxy"}`,
		// vm-a ends in a catch-all: none is added.
		`{"action":"route-options","inbound":["frag-vm-b-in"],"mitm":"skip"}`,
		`{"action":"reject","inbound":"frag-vm-b-in"}`,
		`{"action":"reject","inbound":["frag-vm-a-in","frag-vm-b-in"]}`,
		`{"action":"sniff"}`,
		`{"domain":["b.example"],"outbound":"proxy"}`,
	}
	if strings.Join(rules(got.Route.Rules), "\n") != strings.Join(wantRoute, "\n") {
		t.Fatalf("route rules:\n%s", strings.Join(rules(got.Route.Rules), "\n"))
	}
	wantDNS := []string{
		`{"inbound":"frag-vm-a-in","server":"frag-vm-a-dns"}`,
		`{"action":"reject","inbound":["frag-vm-b-in"]}`,
		`{"action":"reject","inbound":["frag-vm-a-in","frag-vm-b-in"]}`,
		`{"domain":["a.example"],"server":"local"}`,
	}
	if strings.Join(rules(got.DNS.Rules), "\n") != strings.Join(wantDNS, "\n") {
		t.Fatalf("DNS rules:\n%s", strings.Join(rules(got.DNS.Rules), "\n"))
	}
	if route, dns := fragmentRuleOffsets(data); route != 6 || dns != 3 {
		t.Fatalf("offsets %d %d", route, dns)
	}
}

func TestMergeFragmentsFailsClosed(t *testing.T) {
	// A core without HTTPS decryption takes no mitm options.
	s := &server{dataDir: t.TempDir()}
	s.mitm.probeOnce.Do(func() {})
	config := decodeConfig(t, mergeDocument)
	if err := s.mergeFragments(config, []namedFragment{{"vm-a", mustFragment(t, vmFragment("vm-a", "gone"))}}); err != nil {
		t.Fatal(err)
	}
	data, _ := json.Marshal(config)
	text := string(data)
	if strings.Contains(text, "frag-vm-a-direct") || strings.Contains(text, "frag-vm-a-dns") || strings.Contains(text, `"gone"`) || strings.Contains(text, "mitm") {
		t.Fatalf("missing outbound kept the fragment: %s", text)
	}
	if !strings.Contains(text, `{"action":"reject","inbound":["frag-vm-a-in"]}`) || !strings.Contains(text, `"tag":"frag-vm-a-in"`) {
		t.Fatalf("fragment does not refuse: %s", text)
	}
}

func TestMergeFragmentsRefusesDocumentTags(t *testing.T) {
	s := mergeServer(t)
	for _, doc := range []string{
		`{"outbounds":[{"type":"direct","tag":"frag-x"}]}`,
		`{"route":{"rules":[{"inbound":"frag-vm-a-in","action":"reject"}]}}`,
		`{"outbounds":[{"type":"selector","tag":"s","outbounds":["frag-vm-a-direct"]}]}`,
		`{"inbounds":[{"type":"mixed","tag":"m","detour":"frag-vm-a-in"}]}`,
	} {
		err := s.mergeFragments(decodeConfig(t, doc), nil)
		var refused *configError
		if !errors.As(err, &refused) {
			t.Errorf("%s: err=%v", doc, err)
		}
	}
}

func TestInjectRuntimeMergesSavedFragments(t *testing.T) {
	s := mergeServer(t)
	s.rpc.probeOnce.Do(func() {})
	if err := atomicWrite(s.fragmentPath("vm-a"), []byte(vmFragment("vm-a", "proxy")), 0o600); err != nil {
		t.Fatal(err)
	}
	// A file that is no fragment is left out.
	_ = atomicWrite(s.fragmentPath("broken"), []byte("{"), 0o600)
	out, err := s.injectRuntime(decodeConfig(t, mergeDocument))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(out), "frag-vm-a-in") {
		t.Fatalf("runtime lacks the fragment: %s", out)
	}
}

func TestEmbeddedConfig(t *testing.T) {
	s := mergeServer(t)
	s.embedded = true
	s.rpc.probeOnce.Do(func() {})
	if _, err := s.injectRuntime(decodeConfig(t, `{"inbounds":[{"type":"tun","tag":"tun-in"}]}`)); !errors.Is(err, errEmbeddedTUN) {
		t.Fatalf("TUN: err=%v", err)
	}
	out, err := s.injectRuntime(decodeConfig(t, `{"mitm":{"enabled":true}}`))
	if err != nil || strings.Contains(string(out), `"mitm"`) {
		t.Fatalf("mitm kept: %v %s", err, out)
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
		"PUT /api/v1/fragments/vm-a":   http.StatusTeapot,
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

func TestRuleMapOffsets(t *testing.T) {
	var m ruleMapState
	m.set([]ruleRef{{Index: 0, ID: "r1", Ordinal: 1, Name: "first"}})
	m.routeOffset = 3
	if got := m.resolve("#3 domain=x => proxy"); got.ID != "r1" {
		t.Fatalf("document rule after fragments: %+v", got)
	}
	if got := m.resolve("#1 inbound=frag-a-in => reject"); got.ID != "" || got.Label != "inbound=frag-a-in => reject" {
		t.Fatalf("fragment rule: %+v", got)
	}
	s := &server{dataDir: t.TempDir()}
	s.ruleMap.setDNS(dnsRuleMap{Rules: []ruleRef{{Index: 0, ID: "d1"}, {Index: -1, Final: true}}})
	s.noteRuntimeRules([]byte(`{"dns":{"rules":[{"inbound":"frag-a-in","action":"reject"},{"inbound":["frag-a-in"],"action":"reject"},{"domain":"x","server":"y"}]}}`))
	rec := httptest.NewRecorder()
	s.dnsRuleMap(rec, httptest.NewRequest(http.MethodGet, "/x", nil))
	var served dnsRuleMap
	_ = json.Unmarshal(rec.Body.Bytes(), &served)
	if len(served.Rules) != 2 || served.Rules[0].Index != 2 || served.Rules[1].Index != -1 || served.AppliedAt.IsZero() {
		t.Fatalf("served %s", rec.Body)
	}
}

func fragmentRequest(handler http.HandlerFunc, method, name, body string) *httptest.ResponseRecorder {
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(method, "/api/v1/fragments/"+name, strings.NewReader(body))
	req.SetPathValue("name", name)
	handler(rec, req)
	return rec
}

func fragmentBody(rec *httptest.ResponseRecorder) (body struct {
	fragmentResult
	Error           string `json:"error"`
	RestartRequired *bool  `json:"restartRequired"`
}) {
	_ = json.Unmarshal(rec.Body.Bytes(), &body)
	return
}

func runtimeText(t *testing.T, s *server) string {
	data, err := os.ReadFile(filepath.Join(s.dataDir, "runtime", "config.json"))
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func TestFragmentsLive(t *testing.T) {
	fake := &fakeLive{protocol: fragmentLiveApplyProtocol, result: &daemon.LiveConfigResult{Applied: true}}
	s, marker := liveFixture(t, fake)
	document, _ := os.ReadFile(filepath.Join(s.dataDir, "config.json"))
	res := fragmentRequest(s.putFragment, http.MethodPut, "vm-a", vmFragment("vm-a", "old"))
	if body := fragmentBody(res); res.Code != 200 || !body.Applied || !body.Live {
		t.Fatalf("put: %d %s", res.Code, res.Body)
	}
	if len(fake.calls) != 1 || fake.calls[0].ConfigJson != runtimeText(t, s) || !strings.Contains(runtimeText(t, s), "frag-vm-a-in") {
		t.Fatalf("core did not receive the saved runtime: %d", len(fake.calls))
	}
	if after, _ := os.ReadFile(filepath.Join(s.dataDir, "config.json")); string(after) != string(document) {
		t.Fatal("a fragment changed config.json")
	}
	if s.ruleMap.routeOffset == 0 || s.ruleMap.dnsOffset != 2 {
		t.Fatalf("offsets %d %d", s.ruleMap.routeOffset, s.ruleMap.dnsOffset)
	}
	if data, _ := os.ReadFile(marker); len(data) != 0 {
		t.Fatal("a live fragment signaled the core")
	}
	list := httptest.NewRecorder()
	s.listFragments(list, httptest.NewRequest(http.MethodGet, "/x", nil))
	if strings.TrimSpace(list.Body.String()) != `{"fragments":["vm-a"]}` {
		t.Fatalf("list %s", list.Body)
	}
	if got := fragmentRequest(s.getFragment, http.MethodGet, "vm-a", ""); got.Code != 200 || !strings.Contains(got.Body.String(), "frag-vm-a-in") {
		t.Fatalf("get %d %s", got.Code, got.Body)
	}

	// A tag the applied configuration lacks, another fragment's tag, a
	// bad body: refused, nothing changes.
	for _, put := range []struct{ name, body string }{
		{"vm-b", vmFragment("vm-b", "gone")},
		{"vm", `{"inbounds":[{"type":"socks","tag":"frag-vm-a-in"}]}`},
		{"vm-b", `{"inbounds":`},
	} {
		if res := fragmentRequest(s.putFragment, http.MethodPut, put.name, put.body); res.Code != 422 && res.Code != 400 {
			t.Fatalf("%s: %d %s", put.body, res.Code, res.Body)
		}
	}
	if len(fake.calls) != 1 {
		t.Fatalf("refused fragments reached the core: %d", len(fake.calls))
	}

	// The document applied again keeps the fragment; one whose outbound
	// went refuses its connections.
	if res := postJSON(s.applyLive, "POST", `{"outbounds":[{"type":"direct","tag":"new"}],"route":{"final":"new"}}`); res.Code != 200 {
		t.Fatalf("apply: %d %s", res.Code, res.Body)
	}
	text := runtimeText(t, s)
	if !strings.Contains(text, "frag-vm-a-in") || strings.Contains(text, "frag-vm-a-direct") {
		t.Fatalf("fragment after its outbound went: %s", text)
	}

	// An older core cannot take inbounds live.
	fake.protocol = 1
	res = fragmentRequest(s.putFragment, http.MethodPut, "vm-c", `{"inbounds":[{"type":"socks","tag":"frag-vm-c-in","listen_port":20001}]}`)
	if body := fragmentBody(res); res.Code != 409 || body.Error != errFragmentsUnsupported.Error() || body.RestartRequired == nil || *body.RestartRequired {
		t.Fatalf("old core: %d %s", res.Code, res.Body)
	}
	if _, err := os.Stat(s.fragmentPath("vm-c")); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("refused fragment saved")
	}
	fake.protocol = fragmentLiveApplyProtocol

	res = fragmentRequest(s.deleteFragment, http.MethodDelete, "vm-a", "")
	if body := fragmentBody(res); res.Code != 200 || body.Deleted == nil || !*body.Deleted || !body.Live {
		t.Fatalf("delete: %d %s", res.Code, res.Body)
	}
	if strings.Contains(runtimeText(t, s), "frag-") || s.ruleMap.routeOffset != 0 {
		t.Fatal("deleted fragment still runs")
	}
	res = fragmentRequest(s.deleteFragment, http.MethodDelete, "vm-a", "")
	if body := fragmentBody(res); res.Code != 200 || body.Deleted == nil || *body.Deleted {
		t.Fatalf("delete again: %d %s", res.Code, res.Body)
	}
}

func TestFragmentsRestartRequired(t *testing.T) {
	fake := &fakeLive{protocol: fragmentLiveApplyProtocol, result: &daemon.LiveConfigResult{RestartRequired: true, Reason: "inbounds or TUN changed, restart required"}}
	s, marker := liveFixture(t, fake)
	res := fragmentRequest(s.putFragment, http.MethodPut, "vm-a", vmFragment("vm-a", "old"))
	if body := fragmentBody(res); res.Code != 200 || !body.Applied || !body.Restarted {
		t.Fatalf("put: %d %s", res.Code, res.Body)
	}
	if data, _ := os.ReadFile(marker); string(data) != "h" {
		t.Fatalf("reloads %q", data)
	}
	if !strings.Contains(runtimeText(t, s), "frag-vm-a-in") {
		t.Fatal("runtime lacks the fragment")
	}
}

func TestFragmentsBeforeFirstApply(t *testing.T) {
	s, err := newServer(writeScript(t, "exit 0\n"), t.TempDir(), "test")
	if err != nil {
		t.Fatal(err)
	}
	res := fragmentRequest(s.putFragment, http.MethodPut, "vm-a", vmFragment("vm-a", "proxy"))
	if body := fragmentBody(res); res.Code != 200 || body.Applied {
		t.Fatalf("put: %d %s", res.Code, res.Body)
	}
	if _, err := os.Stat(s.fragmentPath("vm-a")); err != nil {
		t.Fatal("fragment not saved")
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
	// A kiko-server still running keeps its core.
	_ = atomicWrite(s.corePIDPath(), []byte(strconv.Itoa(core.Process.Pid)+" "+strconv.Itoa(other.Process.Pid)+"\n"), 0o600)
	s.stopLeftoverCore()
	if exited(coreDone) {
		t.Fatal("the core of a running kiko-server was stopped")
	}
	s.writeCorePID(core.Process.Pid)
	s.stopLeftoverCore()
	if !exited(coreDone) {
		t.Fatal("leftover core still runs")
	}
	if exited(otherDone) {
		t.Fatal("another process was stopped")
	}
}
