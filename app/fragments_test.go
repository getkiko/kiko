package main

import (
	"encoding/json"
	"errors"
	"net"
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
	p := "kfrag." + name + "."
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
	if _, refs, err := validateFragment("vma", mustFragment(t, vmFragment("vma", "proxy"))); err != nil {
		t.Fatal(err)
	} else if strings.Join(refs.outbounds, ",") != "proxy" || len(refs.dnsServers)+len(refs.ruleSets) != 0 {
		t.Fatalf("refs=%+v", refs)
	}
	// A DNS rule matching any outbound names none.
	if _, refs, err := validateFragment("a", mustFragment(t, `{"inbounds":[{"type":"socks","tag":"kfrag.a.in"}],"dns":{"rules":[{"inbound":"kfrag.a.in","outbound":"any","action":"reject"}]}}`)); err != nil || len(refs.outbounds) != 0 {
		t.Fatalf("any: %v %+v", err, refs)
	}
	in := `"inbounds":[{"type":"socks","tag":"kfrag.a.in"}]`
	for body, want := range map[string]string{
		`{` + in + `}`:    "", // inbounds only
		`{"inbounds":[]}`: "needs an inbound",
		`{"inbounds":[{"type":"socks","tag":"kfrag.b.in"}]}`:                                                                "does not start with kfrag.a.",
		`{"inbounds":[{"type":"socks","tag":"kfrag.a."}]}`:                                                                  "does not start with kfrag.a.",
		`{"inbounds":[{"type":"tun","tag":"kfrag.a.in"}]}`:                                                                  "TUN",
		`{"inbounds":[{"tag":"kfrag.a.in"}]}`:                                                                               "no type",
		`{` + in + `,"outbounds":[{"type":"direct","tag":"direct"}]}`:                                                       "does not start with kfrag.a.",
		`{` + in + `,"route":{"rules":[{"action":"reject"}]}}`:                                                              "names its inbounds",
		`{` + in + `,"route":{"rules":[{"inbound":"mixed-in","action":"reject"}]}}`:                                         "not the fragment's",
		`{` + in + `,"route":{"rules":[{"inbound":"kfrag.a.in","invert":true,"action":"reject"}]}}`:                         "inverted",
		`{` + in + `,"route":{"rules":[{"type":"logical","mode":"or","rules":[],"action":"reject"}]}}`:                      "logical",
		`{` + in + `,"route":{"rules":[{"inbound":"kfrag.a.in","script":["x"],"action":"reject"}]}}`:                        "scripts",
		`{` + in + `,"dns":{"rules":[{"inbound":"kfrag.a.in","action":"script"}]}}`:                                         "scripts",
		`{"inbounds":[{"type":"socks","tag":"kfrag.a.in","detour":"mixed-in"}]}`:                                            "not the fragment's",
		`{` + in + `,"route":{"rules":[{"inbound":"kfrag.a.in","outbound":"kfrag.a.in"}]}}`:                                 "not its own",
		`{"inbounds":[{"type":"mixed","tag":"kfrag.a.in","set_system_proxy":true}]}`:                                        "system proxy",
		`{` + in + `,"outbounds":[{"type":"selector","tag":"kfrag.a.s","outbounds":["proxy"]}]}`:                            "group",
		`{` + in + `,"outbounds":[{"type":"socks","tag":"kfrag.a.s","server":"proxy.example"}]}`:                            "domain_resolver",
		`{` + in + `,"outbounds":[{"type":"socks","tag":"kfrag.a.s","server":"proxy.example","domain_resolver":"local"}]}`:  "",
		`{` + in + `,"dns":{"servers":[{"type":"tls","tag":"kfrag.a.d","server":"dns.example"}]}}`:                          "domain_resolver",
		`{` + in + `,"route":{"rule_set":[{"type":"remote","tag":"kfrag.a.r","url":"https://x"}]}}`:                         "download_detour",
		`{` + in + `,"dns":{"servers":[{"type":"fakeip","tag":"kfrag.a.f"}]}}`:                                              "fake IP",
		`{` + in + `,"route":{"rules":[{"inbound":"kfrag.a.in","action":"route-options","override_address":"127.0.0.1"}]}}`: "override",
		`{` + in + `,"route":{"rules":[{"inbound":"kfrag.a.in","outbound":"kfrag.b.out"}]}}`:                                "not its own",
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
	for _, name := range []string{"", "VM", "-a", "a-b", "a/b", "a.b", strings.Repeat("a", 65)} {
		if _, _, err := validateFragment(name, mustFragment(t, `{"inbounds":[{"type":"socks","tag":"kfrag.`+name+`.in"}]}`)); err == nil {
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
	"outbounds": [{"type": "socks", "tag": "proxy", "server": "1.2.3.4", "server_port": 1080}],
	"dns": {"servers": [{"type": "local", "tag": "local"}], "rules": [{"domain": ["a.example"], "server": "local"}]},
	"route": {"rules": [{"action": "sniff"}, {"domain": ["b.example"], "outbound": "proxy"}], "final": "proxy"}
}`

func TestMergeFragmentsOrdersAndScopesRules(t *testing.T) {
	s := mergeServer(t)
	config := decodeConfig(t, mergeDocument)
	fragments := []namedFragment{
		{name: "vma", fragment: mustFragment(t, vmFragment("vma", "proxy"))},
		{name: "vmb", fragment: mustFragment(t, `{"inbounds":[{"type":"socks","tag":"kfrag.vmb.in"}],"route":{"rules":[{"inbound":"kfrag.vmb.in","action":"reject"}]}}`)},
	}
	statuses, err := s.mergeFragments(config, fragments)
	if err != nil || len(statuses) != 2 || statuses[0].State != "running" || statuses[1].State != "running" {
		t.Fatalf("%v %+v", err, statuses)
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
	if strings.Join(tags(got.Inbounds), ",") != "mixed-in,kfrag.vma.in,kfrag.vmb.in" ||
		strings.Join(tags(got.Outbounds), ",") != "proxy,kfrag.vma.direct" ||
		strings.Join(tags(got.DNS.Servers), ",") != "local,kfrag.vma.dns" {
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
		`{"action":"reject","domain":["localhost"],"domain_suffix":[".localhost"],"inbound":["kfrag.vma.in"],"ip_cidr":["127.0.0.0/8","::1/128","0.0.0.0/8","::/128","::ffff:127.0.0.0/104","::ffff:0.0.0.0/104"]}`,
		`{"action":"route-options","inbound":["kfrag.vma.in"],"mitm":"skip"}`,
		`{"action":"reject","inbound":["kfrag.vma.in"],"ip_cidr":["10.0.0.0/8"]}`,
		`{"action":"route","inbound":["kfrag.vma.in"],"mitm":"skip","outbound":"proxy"}`,
		// vma ends in a catch-all: none is added.
		`{"action":"reject","domain":["localhost"],"domain_suffix":[".localhost"],"inbound":["kfrag.vmb.in"],"ip_cidr":["127.0.0.0/8","::1/128","0.0.0.0/8","::/128","::ffff:127.0.0.0/104","::ffff:0.0.0.0/104"]}`,
		`{"action":"route-options","inbound":["kfrag.vmb.in"],"mitm":"skip"}`,
		`{"action":"reject","inbound":"kfrag.vmb.in"}`,
		`{"action":"reject","inbound":["kfrag.vma.in","kfrag.vmb.in"]}`,
		`{"action":"sniff"}`,
		`{"domain":["b.example"],"outbound":"proxy"}`,
	}
	if strings.Join(rules(got.Route.Rules), "\n") != strings.Join(wantRoute, "\n") {
		t.Fatalf("route rules:\n%s", strings.Join(rules(got.Route.Rules), "\n"))
	}
	wantDNS := []string{
		`{"inbound":"kfrag.vma.in","server":"kfrag.vma.dns"}`,
		`{"action":"reject","inbound":["kfrag.vmb.in"]}`,
		`{"action":"reject","inbound":["kfrag.vma.in","kfrag.vmb.in"]}`,
		`{"domain":["a.example"],"server":"local"}`,
	}
	if strings.Join(rules(got.DNS.Rules), "\n") != strings.Join(wantDNS, "\n") {
		t.Fatalf("DNS rules:\n%s", strings.Join(rules(got.DNS.Rules), "\n"))
	}
	if route, dns := fragmentRuleOffsets(data); route != 8 || dns != 3 {
		t.Fatalf("offsets %d %d", route, dns)
	}
}

func TestMergeFragmentsFailsClosed(t *testing.T) {
	// A core without HTTPS decryption takes no mitm options.
	s := &server{dataDir: t.TempDir()}
	s.mitm.probeOnce.Do(func() {})
	config := decodeConfig(t, mergeDocument)
	statuses, err := s.mergeFragments(config, []namedFragment{{name: "vma", fragment: mustFragment(t, vmFragment("vma", "gone"))}})
	if err != nil || len(statuses) != 1 || statuses[0].State != "refusing" || strings.Join(statuses[0].Missing, ",") != "gone" {
		t.Fatalf("%v %+v", err, statuses)
	}
	data, _ := json.Marshal(config)
	text := string(data)
	if strings.Contains(text, "kfrag.vma.direct") || strings.Contains(text, "kfrag.vma.dns") || strings.Contains(text, `"gone"`) || strings.Contains(text, "mitm") {
		t.Fatalf("missing outbound kept the fragment: %s", text)
	}
	if !strings.Contains(text, `{"action":"reject","inbound":["kfrag.vma.in"]}`) || !strings.Contains(text, `"tag":"kfrag.vma.in"`) {
		t.Fatalf("fragment does not refuse: %s", text)
	}
}

func TestMergeFragmentsRefusesDocumentTags(t *testing.T) {
	s := mergeServer(t)
	for _, doc := range []string{
		`{"outbounds":[{"type":"direct","tag":"kfrag.x"}]}`,
		`{"route":{"rules":[{"inbound":"kfrag.vma.in","action":"reject"}]}}`,
		`{"outbounds":[{"type":"selector","tag":"s","outbounds":["kfrag.vma.direct"]}]}`,
		`{"inbounds":[{"type":"mixed","tag":"m","detour":"kfrag.vma.in"}]}`,
	} {
		_, err := s.mergeFragments(decodeConfig(t, doc), nil)
		var refused *configError
		if !errors.As(err, &refused) {
			t.Errorf("%s: err=%v", doc, err)
		}
	}
}

func TestInjectRuntimeMergesSavedFragments(t *testing.T) {
	s := mergeServer(t)
	s.rpc.probeOnce.Do(func() {})
	if err := atomicWrite(s.fragmentPath("vma"), []byte(vmFragment("vma", "proxy")), 0o600); err != nil {
		t.Fatal(err)
	}
	// A file that is no fragment is left out.
	_ = atomicWrite(s.fragmentPath("broken"), []byte("{"), 0o600)
	out, err := s.injectRuntime(decodeConfig(t, mergeDocument))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(out), "kfrag.vma.in") {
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

func TestRuleMapOffsets(t *testing.T) {
	var m ruleMapState
	m.set([]ruleRef{{Index: 0, ID: "r1", Ordinal: 1, Name: "first"}})
	m.routeOffset = 3
	if got := m.resolve("#3 domain=x => proxy"); got.ID != "r1" {
		t.Fatalf("document rule after fragments: %+v", got)
	}
	if got := m.resolve("#1 inbound=kfrag.a.in => reject"); got.ID != "" || got.Label != "inbound=kfrag.a.in => reject" {
		t.Fatalf("fragment rule: %+v", got)
	}
	s := &server{dataDir: t.TempDir()}
	s.ruleMap.setDNS(dnsRuleMap{Rules: []ruleRef{{Index: 0, ID: "d1"}, {Index: -1, Final: true}}})
	s.noteRuntimeRules([]byte(`{"dns":{"rules":[{"inbound":"kfrag.a.in","action":"reject"},{"inbound":["kfrag.a.in"],"action":"reject"},{"domain":"x","server":"y"}]}}`))
	rec := httptest.NewRecorder()
	s.dnsRuleMap(rec, httptest.NewRequest(http.MethodGet, "/x", nil))
	var served dnsRuleMap
	_ = json.Unmarshal(rec.Body.Bytes(), &served)
	if len(served.Rules) != 2 || served.Rules[0].Index != 2 || served.Rules[1].Index != -1 || served.AppliedAt.IsZero() {
		t.Fatalf("served %s", rec.Body)
	}
}

// fragmentFixture is liveFixture applying a document whose "old" is a
// proxy: fragments dial directly only through their own outbounds.
func fragmentFixture(t *testing.T, fake *fakeLive) (*server, string) {
	t.Helper()
	result := fake.result
	fake.result = &daemon.LiveConfigResult{Applied: true}
	s, marker := liveFixture(t, fake)
	if res := postJSON(s.applyLive, "POST", `{"outbounds":[{"type":"socks","tag":"old","server":"1.2.3.4","server_port":1080}],"route":{"final":"old"}}`); res.Code != 200 {
		t.Fatalf("apply: %d %s", res.Code, res.Body)
	}
	fake.result, fake.calls = result, nil
	return s, marker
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
	s, marker := fragmentFixture(t, fake)
	document, _ := os.ReadFile(filepath.Join(s.dataDir, "config.json"))
	res := fragmentRequest(s.putFragment, http.MethodPut, "vma", vmFragment("vma", "old"))
	if body := fragmentBody(res); res.Code != 200 || !body.Applied || !body.Live {
		t.Fatalf("put: %d %s", res.Code, res.Body)
	}
	if len(fake.calls) != 1 || fake.calls[0].ConfigJson != runtimeText(t, s) || !strings.Contains(runtimeText(t, s), "kfrag.vma.in") {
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
	if strings.TrimSpace(list.Body.String()) != `{"fragments":[{"name":"vma","state":"running"}]}` {
		t.Fatalf("list %s", list.Body)
	}
	if got := fragmentRequest(s.getFragment, http.MethodGet, "vma", ""); got.Code != 200 || !strings.Contains(got.Body.String(), "kfrag.vma.in") {
		t.Fatalf("get %d %s", got.Code, got.Body)
	}

	// A tag the applied configuration lacks, another fragment's tag, a
	// bad body: refused, nothing changes.
	for _, put := range []struct{ name, body string }{
		{"vmb", vmFragment("vmb", "gone")},
		{"vm", `{"inbounds":[{"type":"socks","tag":"kfrag.vma.in"}]}`},
		{"vmb", `{"inbounds":[{"type":"socks","tag":"kfrag.vmb.in","listen_port":20000}]}`},
		{"vmb", `{"inbounds":`},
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
	if !strings.Contains(text, "kfrag.vma.in") || strings.Contains(text, "kfrag.vma.direct") {
		t.Fatalf("fragment after its outbound went: %s", text)
	}

	// An older core cannot take inbounds live.
	fake.protocol = 1
	res = fragmentRequest(s.putFragment, http.MethodPut, "vmc", `{"inbounds":[{"type":"socks","tag":"kfrag.vmc.in","listen_port":20001}]}`)
	if body := fragmentBody(res); res.Code != 409 || body.Error != errFragmentsUnsupported.Error() || body.RestartRequired == nil || *body.RestartRequired {
		t.Fatalf("old core: %d %s", res.Code, res.Body)
	}
	if _, err := os.Stat(s.fragmentPath("vmc")); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("refused fragment saved")
	}
	fake.protocol = fragmentLiveApplyProtocol

	res = fragmentRequest(s.deleteFragment, http.MethodDelete, "vma", "")
	if body := fragmentBody(res); res.Code != 200 || body.Deleted == nil || !*body.Deleted || !body.Live {
		t.Fatalf("delete: %d %s", res.Code, res.Body)
	}
	if strings.Contains(runtimeText(t, s), "kfrag.") || s.ruleMap.routeOffset != 0 {
		t.Fatal("deleted fragment still runs")
	}
	res = fragmentRequest(s.deleteFragment, http.MethodDelete, "vma", "")
	if body := fragmentBody(res); res.Code != 200 || body.Deleted == nil || *body.Deleted {
		t.Fatalf("delete again: %d %s", res.Code, res.Body)
	}
}

func TestFragmentsRestartRequired(t *testing.T) {
	fake := &fakeLive{protocol: fragmentLiveApplyProtocol, result: &daemon.LiveConfigResult{RestartRequired: true, Reason: "inbounds or TUN changed, restart required"}}
	s, marker := fragmentFixture(t, fake)
	res := fragmentRequest(s.putFragment, http.MethodPut, "vma", vmFragment("vma", "old"))
	if body := fragmentBody(res); res.Code != 200 || !body.Applied || !body.Restarted {
		t.Fatalf("put: %d %s", res.Code, res.Body)
	}
	if data, _ := os.ReadFile(marker); string(data) != "h" {
		t.Fatalf("reloads %q", data)
	}
	if !strings.Contains(runtimeText(t, s), "kfrag.vma.in") {
		t.Fatal("runtime lacks the fragment")
	}
}

func TestFragmentsBeforeFirstApply(t *testing.T) {
	s, err := newServer(writeScript(t, "exit 0\n"), t.TempDir(), "test")
	if err != nil {
		t.Fatal(err)
	}
	res := fragmentRequest(s.putFragment, http.MethodPut, "vma", vmFragment("vma", "proxy"))
	if body := fragmentBody(res); res.Code != 200 || body.Applied {
		t.Fatalf("put: %d %s", res.Code, res.Body)
	}
	if _, err := os.Stat(s.fragmentPath("vma")); err != nil {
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

// A fragment the core's check refuses never fails the document's apply:
// it refuses its connections, or is left out when even that fails; a
// fragment put so is refused.
func TestFragmentsNeverFailTheDocument(t *testing.T) {
	script := "if [ \"$1\" = check ]; then if grep -q kfrag.bad \"$3\"; then echo bad fragment; exit 1; fi; exit 0; fi\nexit 0\n"
	s, err := newServer(writeScript(t, script), t.TempDir(), "test")
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range []namedFragment{
		{name: "good", fragment: mustFragment(t, `{"inbounds":[{"type":"socks","tag":"kfrag.good.in","listen_port":20010}]}`)},
		{name: "bad", fragment: mustFragment(t, `{"inbounds":[{"type":"socks","tag":"kfrag.bad.in","listen_port":20011}]}`)},
	} {
		data, _ := json.Marshal(f.fragment)
		_ = atomicWrite(s.fragmentPath(f.name), data, 0o600)
	}
	if res := postJSON(s.apply, "POST", `{"outbounds":[{"type":"direct","tag":"d"}]}`); res.Code != 200 {
		t.Fatalf("apply: %d %s", res.Code, res.Body)
	}
	text := runtimeText(t, s)
	if !strings.Contains(text, "kfrag.good.in") || strings.Contains(text, "kfrag.bad") {
		t.Fatalf("runtime %s", text)
	}
	states := map[string]string{}
	for _, status := range s.fragmentStatusList() {
		states[status.Name] = status.State
	}
	if states["good"] != "running" || states["bad"] != "left-out" {
		t.Fatalf("states %v", states)
	}
	res := fragmentRequest(s.putFragment, http.MethodPut, "bad", `{"inbounds":[{"type":"socks","tag":"kfrag.bad.in","listen_port":20012}]}`)
	if body := fragmentBody(res); res.Code != 422 || !strings.Contains(body.Error, "bad fragment") {
		t.Fatalf("put: %d %s", res.Code, res.Body)
	}
}

// A stopped core starts without the fragments whose ports another
// process or the configuration holds.
func TestBusyFragments(t *testing.T) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	port := listener.Addr().(*net.TCPAddr).Port
	inbound := func(name string, port int) namedFragment {
		return namedFragment{name: name, fragment: mustFragment(t, `{"inbounds":[{"type":"socks","tag":"kfrag.`+name+`.in","listen":"127.0.0.1","listen_port":`+strconv.Itoa(port)+`}]}`)}
	}
	free, _ := net.Listen("tcp", "127.0.0.1:0")
	freePort := free.Addr().(*net.TCPAddr).Port
	free.Close()
	doc := decodeConfig(t, `{"inbounds":[{"type":"mixed","tag":"m","listen_port":7890}]}`)
	fragments := []namedFragment{inbound("held", port), inbound("own", 7890), inbound("free", freePort)}
	busy := busyFragments(doc, fragments, nil)
	if busy["held"].mode != fragmentLeftOut || busy["own"].mode != fragmentLeftOut || len(busy) != 2 ||
		!strings.Contains(busy["held"].reason, "address already in use") {
		t.Fatalf("busy %+v", busy)
	}
	// The running core's own ports are its fragments'.
	if busy := busyFragments(doc, fragments, map[int]bool{port: true}); len(busy) != 1 {
		t.Fatalf("held %+v", busy)
	}
}

// A fragment's direct outbounds refuse this computer's addresses when the
// core can; one dialing through the document's direct outbound refuses
// its connections.
func TestFragmentsDialDirectlyOnTheirOwn(t *testing.T) {
	s := mergeServer(t)
	config := decodeConfig(t, `{"outbounds":[
		{"type":"direct","tag":"direct"},
		{"type":"direct","tag":"safe-direct","refuse_local":true},
		{"type":"socks","tag":"proxy","server":"1.2.3.4","server_port":1},
		{"type":"selector","tag":"inner","outbounds":["proxy","direct"]},
		{"type":"urltest","tag":"auto","outbounds":["proxy","inner"]},
		{"type":"selector","tag":"safe","outbounds":["proxy","safe-direct"]}
	]}`)
	statuses, err := s.mergeFragments(config, []namedFragment{
		{name: "vma", fragment: mustFragment(t, vmFragment("vma", "proxy"))},
		{name: "vmb", fragment: mustFragment(t, vmFragment("vmb", "direct"))},
		{name: "vmc", fragment: mustFragment(t, vmFragment("vmc", "auto"))},
		{name: "vmd", fragment: mustFragment(t, vmFragment("vmd", "safe"))},
	})
	states := []string{}
	for _, status := range statuses {
		states = append(states, status.State)
	}
	if err != nil || strings.Join(states, ",") != "running,refusing,refusing,running" {
		t.Fatalf("%v %+v", err, statuses)
	}
	if !catchAll(map[string]any{"inbound": "x", "action": "bypass", "outbound": "proxy"}, false) ||
		catchAll(map[string]any{"inbound": "x", "action": "bypass"}, false) {
		t.Fatal("bypass")
	}
	data, _ := json.Marshal(config)
	if !strings.Contains(string(data), `{"refuse_local":true,"tag":"kfrag.vma.direct","type":"direct"}`) {
		t.Fatalf("refuse_local: %s", data)
	}
}

// A deletion whose apply fails stays one.
func TestFragmentDeleteFailureStaysDeleted(t *testing.T) {
	fake := &fakeLive{protocol: fragmentLiveApplyProtocol, result: &daemon.LiveConfigResult{Applied: true}}
	s, _ := fragmentFixture(t, fake)
	if res := fragmentRequest(s.putFragment, http.MethodPut, "vma", vmFragment("vma", "old")); res.Code != 200 {
		t.Fatalf("put: %d %s", res.Code, res.Body)
	}
	fake.result = &daemon.LiveConfigResult{Reason: "broken"}
	if res := fragmentRequest(s.deleteFragment, http.MethodDelete, "vma", ""); res.Code != 500 {
		t.Fatalf("delete: %d %s", res.Code, res.Body)
	}
	if _, err := os.Stat(s.fragmentPath("vma")); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("deleted fragment came back")
	}
}
