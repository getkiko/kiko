package connections

import (
	"encoding/json"
	"go/ast"
	"go/parser"
	"go/token"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/getkiko/kiko/app/mygo/internal/api"
	"github.com/getkiko/kiko/app/mygo/internal/testkit"
	"github.com/getkiko/kiko/app/mygo/locales"
)

// fakeConnections answers GET /connections with two virtual machines'
// connections, counting the requests.
type fakeConnections struct {
	mu       sync.Mutex
	requests int
}

func (f *fakeConnections) count() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.requests
}

func (f *fakeConnections) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	f.requests++
	f.mu.Unlock()
	now := time.Now().UnixMilli()
	row := func(id, inbound, host string) api.ConnectionRow {
		return api.ConnectionRow{Connection: api.Connection{ID: id, Inbound: inbound, InboundType: "socks", Network: "tcp",
			Source: "127.0.0.1:50000", Destination: "93.184.216.34:443", Domain: host, Protocol: "tls", CreatedAt: api.Int64(now),
			Rule: "inbound=[" + inbound + "] => route(proxy)", Outbound: "proxy", OutboundType: "socks", ChainList: []string{"proxy"}, User: "vm-user",
			ProcessInfo: &api.ProcessInfo{ProcessID: 4242, ProcessPath: "/usr/bin/curl"}}}
	}
	page := api.ConnectionPage{
		Counts: api.ConnectionCounts{All: 2, Active: 2}, Totals: api.ConnectionCounts{All: 2, Active: 2}, Total: 2, Matched: 2, MatchedActive: 2,
		Rows:   []api.ConnectionRow{row("c1", "kfrag.vm_a.in", "a.example.com"), row("c2", "kfrag.vm_b.in", "b.example.com")},
		Facets: map[string][]api.ConnectionFacet{"inbound": {{Value: "kfrag.vm_a.in", Count: 1}, {Value: "kfrag.vm_b.in", Count: 1}}},
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(page)
}

type fixture struct {
	t     *testing.T
	srv   *testkit.Server
	conns *fakeConnections
	page  *Page
	tt    *ui.Tester
	// dns counts the DNS streams opened, live those still open.
	dns, live int
	mu        sync.Mutex
}

func vmName(tag string) (string, bool) {
	switch tag {
	case "kfrag.vm_a.in":
		return "Ubuntu", true
	case "kfrag.vm_b.in":
		return "Debian", true
	case "kfrag.vm_a.dns":
		return "Ubuntu DNS", true
	case "kfrag.vm_a.exit":
		return "Ubuntu exit", true
	}
	return "", false
}

func newFixture(t *testing.T) *fixture {
	t.Helper()
	f := &fixture{t: t, srv: testkit.NewServer(t), conns: &fakeConnections{}}
	f.srv.Route("GET", "/connections", f.conns.ServeHTTP)
	f.srv.Route("GET", "/dns/capabilities", testkit.JSON(api.DNSCapabilities{Supported: true, Enabled: true, SchemaVersion: 1}))
	f.srv.Route("GET", "/dns/stream", func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		f.dns++
		f.live++
		f.mu.Unlock()
		w.Header().Set("Content-Type", "application/x-ndjson")
		raw, _ := json.Marshal(dnsFixture())
		w.Write(append(raw, '\n'))
		w.(http.Flusher).Flush()
		<-r.Context().Done()
		f.mu.Lock()
		f.live--
		f.mu.Unlock()
	})
	// The list ungrouped, so its rows show.
	prefs := filepath.Join(t.TempDir(), "prefs.json")
	if err := os.WriteFile(prefs, []byte(`{"kiko-connections-group-mode":"none"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	f.page = New(Options{ServerURL: f.srv.URL, NoHTTP: true, NoFavicons: true, TagName: vmName, InboundTitle: "VM",
		DefaultColumns: []string{"host", "rule", "uploadRate", "downloadRate", "inbound", "created"}, PrefsPath: prefs})
	t.Cleanup(f.page.Close)
	f.tt = ui.NewTester(f.page.View, 1440, 900)
	f.page.SetActive(true)
	testkit.UntilText(t, f.tt, "a.example.com")
	return f
}

// dnsFixture is a query of a virtual machine, answered by its own DNS
// server through its exit and a proxy.
func dnsFixture() api.DNSView {
	q := api.DNSQuery{ID: "q1", Revision: 1, Seq: 1, StartedAt: "2026-12-01T08:00:01.125Z", FinishedAt: "2026-12-01T08:00:01.150Z",
		DurationMS: 25, Role: "query", Status: "success",
		Source:    api.DNSSource{Address: "127.0.0.1:53001", Inbound: "kfrag.vm_a.in"},
		Questions: []api.DNSQuestion{{Name: "vm.example.org.", Type: "A", Class: "IN"}}, Resolver: "kfrag.vm_a.dns", ResolvedAddresses: []string{"93.184.216.34"},
		Attempts: []api.DNSAttempt{{ID: "q1a", Protocol: "tcp", Resolver: "kfrag.vm_a.dns",
			Connection: &api.DNSConnection{Outbound: []string{"kfrag.vm_a.exit", "proxy"}}}},
		Response: &api.DNSMessage{Rcode: "NOERROR", Size: 64}}
	return api.DNSView{Instance: "a", Seq: 1, Reset: true, Queries: []api.DNSQuery{q}, Stats: api.DNSStats{Total: 1, Retained: 1}}
}

// A virtual machine's DNS queries name its inbound, its DNS server and
// the hops of its chain, in the list and the inspector.
func TestDNSNames(t *testing.T) {
	f := newFixture(t)
	if err := f.tt.Click(locales.ConnViewDnsQueries()); err != nil {
		t.Fatal(err)
	}
	testkit.UntilText(t, f.tt, "vm.example.org")
	for _, text := range []string{"Ubuntu DNS", "Ubuntu exit → proxy", "Ubuntu"} {
		if !f.tt.HasText(text) {
			t.Errorf("list lacks %q: %q", text, f.tt.Texts())
		}
	}
	if err := f.tt.Click("vm.example.org."); err != nil {
		t.Fatal(err, f.tt.Texts())
	}
	testkit.Until(t, f.tt, func() bool { return f.tt.HasText(locales.CommonOutboundChain()) })
	title := false
	for _, text := range f.tt.Texts() {
		title = title || strings.Contains(text, "· Ubuntu DNS ·")
		if strings.Contains(text, "kfrag.vm_a.dns") || strings.Contains(text, "kfrag.vm_a.exit") {
			t.Errorf("tag shown: %q", text)
		}
	}
	if !title {
		t.Errorf("attempt title lacks the resolver's name: %q", f.tt.Texts())
	}
}

// The connections of virtual machines show the machines' names; the
// list has no HTTP Requests monitor.
func TestVMNames(t *testing.T) {
	f := newFixture(t)
	for _, text := range []string{"Ubuntu", "Debian", "VM", locales.ConnViewConnections(), locales.ConnViewDnsQueries()} {
		if !f.tt.HasText(text) {
			t.Errorf("no %q in %q", text, f.tt.Texts())
		}
	}
	for _, text := range []string{"kfrag.vm_a.in", locales.ConnHttpRequests(), "vm-user"} {
		if f.tt.HasText(text) {
			t.Errorf("%q shown", text)
		}
	}
}

// The inspector of a connection links to no page the host lacks and
// offers no rule to add to: its values are plain text.
func TestInspectorStaysOnThePage(t *testing.T) {
	f := newFixture(t)
	if err := f.tt.Click("a.example.com"); err != nil {
		t.Fatal(err)
	}
	testkit.UntilText(t, f.tt, locales.ConnCloseThis())
	if f.tt.HasText(locales.CommonAddToRule()) {
		t.Error("Add to rule shown")
	}
	// The links' names, as their hints say them: what precedes the value.
	prefix := func(format func(string) string) string { return strings.Split(format("\x00"), "\x00")[0] }
	links := []string{
		prefix(locales.ConnShowUsageFor), prefix(locales.ConnShowInProcesses), prefix(locales.ConnShowRuleInRoutes),
		strings.Split(locales.ConnShowPidInProcesses(), "%")[0], locales.ConnShowProcessUsage(), locales.ConnShowDefaultOutbound(),
	}
	for _, a := range f.tt.AccessAll() {
		if a.Role == ui.RoleLink {
			t.Errorf("link %q", a.Name)
		}
		for _, link := range links {
			if link != "" && strings.HasPrefix(a.Name, link) {
				t.Errorf("link %q", a.Name)
			}
		}
	}
	for _, text := range []string{"Ubuntu", "4242", "curl", "/usr/bin/curl"} {
		if !f.tt.HasText(text) {
			t.Errorf("inspector lacks %q: %q", text, f.tt.Texts())
		}
	}
	for _, r := range f.srv.Requests() {
		if strings.Contains(r, "/favicon") {
			t.Errorf("website icon fetched: %s", r)
		}
	}
}

// A hidden page polls nothing and follows no DNS stream, also when
// reconfigured.
func TestHiddenPageStops(t *testing.T) {
	f := newFixture(t)
	if err := f.tt.Click(locales.ConnViewDnsQueries()); err != nil {
		t.Fatal(err)
	}
	streams := func() (int, int) { f.mu.Lock(); defer f.mu.Unlock(); return f.dns, f.live }
	testkit.Until(t, f.tt, func() bool { _, live := streams(); return live > 0 })
	f.page.SetActive(false)
	testkit.Until(t, f.tt, func() bool { _, live := streams(); return live == 0 })
	opened, _ := streams()
	before := f.conns.count()
	idle := func() {
		for range 25 {
			f.tt.Frame()
			time.Sleep(100 * time.Millisecond)
		}
	}
	idle()
	if after := f.conns.count(); after != before {
		t.Fatalf("hidden page polled: %d → %d", before, after)
	}
	f.page.Reconfigure(f.srv.URL, "")
	idle()
	if f.conns.count() != before {
		t.Fatal("an inactive page reconfigured polls")
	}
	if now, _ := streams(); now != opened {
		t.Fatal("an inactive page reconfigured follows DNS")
	}
	// Shown again, it follows the DNS stream it shows.
	f.page.SetActive(true)
	testkit.Until(t, f.tt, func() bool { _, live := streams(); return live > 0 })
}

// No button, link or menu item the page shows ends in an ellipsis.
func TestNoTrailingEllipsis(t *testing.T) {
	for _, locale := range []string{"en", "zh-Hans", "zh-Hant"} {
		t.Run(locale, func(t *testing.T) {
			t.Setenv("MYGO_LOCALE", locale)
			f := newFixture(t)
			check := func(where string) {
				for _, a := range f.tt.AccessAll() {
					switch a.Role {
					case ui.RoleButton, ui.RoleLink, ui.RoleMenuItem, ui.RoleMenuItemCheckBox, ui.RoleMenuItemRadio, ui.RoleTab:
						if ellipsis(a.Name) {
							t.Errorf("%s: %q", where, a.Name)
						}
					}
				}
				items := f.tt.Menu()
				for i, item := range items {
					if ellipsis(item) {
						t.Errorf("%s menu: %q", where, item)
					}
					if item == "-" && (i == 0 || i == len(items)-1 || items[i-1] == "-") {
						t.Errorf("%s menu: separator out of place in %q", where, items)
					}
				}
			}
			check("list")
			if err := f.tt.RightClick("a.example.com"); err != nil {
				t.Fatal(err)
			}
			f.tt.Frame()
			if len(f.tt.Menu()) == 0 {
				t.Fatal("no row menu")
			}
			check("row menu")
			f.tt.CloseMenu()
			if err := f.tt.Click(locales.CommonMoreActions()); err != nil {
				t.Fatal(err)
			}
			f.tt.Frame()
			if len(f.tt.Menu()) == 0 {
				t.Fatal("no More menu")
			}
			check("more menu")
			f.tt.CloseMenu()
			if err := f.tt.Click("a.example.com"); err != nil {
				t.Fatal(err)
			}
			testkit.UntilText(t, f.tt, locales.ConnCloseThis())
			check("inspector")
		})
	}
}

func ellipsis(s string) bool {
	s = strings.TrimSpace(s)
	return strings.HasSuffix(s, "…") || strings.HasSuffix(s, "⋯") || strings.HasSuffix(s, "...")
}

// inProgress are the texts of the page's packages that end in an
// ellipsis and are no button, link or menu item: search placeholders and
// states of work in progress, or actions the page leaves out.
var inProgress = map[string]bool{
	"commonLoading": true, "commonReading": true, "connLoading": true, "connReplaySending": true,
	"connSearchPlaceholder": true, "connDnsSearchPlaceholder": true, "connHttpSearchPlaceholder": true,
	"kitSearchPlaceholder": true, "kitFilterNameOrCode": true, "formsSearchOutbounds": true,
	// Left out by the page (Options.NoRuleActions).
	"commonAddToRule": true,
}

// Every text of the packages the page links that ends in an ellipsis, in
// any language, is a placeholder or a state of work in progress.
func TestTextsEndingInEllipsis(t *testing.T) {
	out, err := exec.Command("go", "list", "-deps", "-f", "{{.ImportPath}} {{.Dir}}", ".").Output()
	if err != nil {
		t.Fatalf("go list: %v", err)
	}
	catalogs := map[string]map[string]any{}
	for _, lang := range []string{"en", "zh-Hans", "zh-Hant"} {
		var values map[string]any
		data, err := os.ReadFile(filepath.Join("..", "..", "locales", lang+".json"))
		if err != nil || json.Unmarshal(data, &values) != nil {
			t.Fatalf("catalog %s: %v", lang, err)
		}
		catalogs[lang] = values
	}
	for _, line := range strings.Split(strings.TrimSpace(string(out)), "\n") {
		pkg, dir, _ := strings.Cut(line, " ")
		if !strings.HasPrefix(pkg, "github.com/getkiko/kiko/app/mygo/") {
			continue
		}
		files, _ := filepath.Glob(filepath.Join(dir, "*.go"))
		for _, file := range files {
			if strings.HasSuffix(file, "_test.go") {
				continue
			}
			parsed, err := parser.ParseFile(token.NewFileSet(), file, nil, 0)
			if err != nil {
				t.Fatal(err)
			}
			ast.Inspect(parsed, func(n ast.Node) bool {
				sel, ok := n.(*ast.SelectorExpr)
				if !ok {
					return true
				}
				if id, ok := sel.X.(*ast.Ident); !ok || id.Name != "locales" {
					return true
				}
				key := strings.ToLower(sel.Sel.Name[:1]) + sel.Sel.Name[1:]
				for lang, values := range catalogs {
					if text, ok := values[key].(string); ok && ellipsis(text) && !inProgress[key] {
						t.Errorf("%s: %s in %s is %q", filepath.Base(file), key, lang, text)
					}
				}
				return true
			})
		}
	}
}
