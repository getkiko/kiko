package components

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/getkiko/kiko/app/mygo/internal/api"
	"github.com/getkiko/kiko/app/mygo/internal/model"
	"github.com/getkiko/kiko/app/mygo/internal/store"
	"github.com/getkiko/kiko/app/mygo/internal/testkit"
	"github.com/getkiko/kiko/app/mygo/locales"
)

func outboundOf(id, typ, tag string, fields model.Fields) *model.Outbound {
	return &model.Outbound{Entity: model.Entity{ID: id, Tag: tag, Enabled: true}, Kind: "outbound", Type: typ, Fields: fields}
}

func sampleDoc() *model.Doc {
	doc := model.EmptyDoc(model.PlatformLinux)
	doc.Inbounds = []*model.Inbound{model.MakeInbound("mixed", "mixed-in", "linux", false)}
	doc.Inbounds[0].Fields["listen_port"] = 7890.0
	ss := outboundOf("out_ss", "shadowsocks", "香港 SS", model.Fields{"server": "hk.example", "server_port": 8388.0, "method": "aes-128-gcm", "password": "secret"})
	sel := outboundOf("out_sel", "selector", "节点选择", model.Fields{})
	sel.Members = []string{"out_ss"}
	doc.Outbounds = append(doc.Outbounds, ss, sel)
	return doc
}

type fixture struct {
	t    *testing.T
	srv  *testkit.Server
	page *Components
	tt   *ui.Tester
}

func newFixture(t *testing.T) *fixture { return newFixtureWith(t, Options{NoInbounds: true}) }

func newFixtureWith(t *testing.T, o Options) *fixture {
	t.Helper()
	f := &fixture{t: t, srv: testkit.NewServer(t)}
	raw, _ := json.Marshal(sampleDoc())
	f.srv.SetStore(api.ServerStore{Revision: 1, Doc: raw, Profiles: json.RawMessage("[]")})
	o.ServerURL = f.srv.URL
	f.page = New(o)
	t.Cleanup(f.page.Close)
	f.tt = ui.NewTester(f.page.View, 1280, 900)
	testkit.Until(t, f.tt, f.page.Loaded)
	return f
}

func (f *fixture) count(request string) int {
	n := 0
	for _, r := range f.srv.Requests() {
		if strings.HasPrefix(r, request) {
			n++
		}
	}
	return n
}

// The page shows the subscriptions and the outbounds, neither the
// inbounds nor the endpoints, and the document changes through Update.
func TestPage(t *testing.T) {
	f := newFixture(t)
	for _, text := range []string{locales.SubSectionSubscriptions(), locales.SubSectionOutbounds(), "香港 SS", "节点选择"} {
		if !f.tt.HasText(text) {
			t.Errorf("no %q in %q", text, f.tt.Texts())
		}
	}
	for _, text := range []string{locales.SubSectionInbounds(), locales.SubSectionEndpoints(), "mixed-in"} {
		if f.tt.HasText(text) {
			t.Errorf("%q shown", text)
		}
	}
	tags := OutboundTags(f.page.Doc())
	if tags["out_ss"] != "香港 SS" || tags["out_sel"] != "节点选择" {
		t.Fatalf("tags %v", tags)
	}
	saved := false
	var saveErr error
	if err := f.page.Update(func(doc *Doc) {
		doc.Outbounds = append(doc.Outbounds, outboundOf("out_new", "socks", "新节点", model.Fields{"server": "127.0.0.1", "server_port": 1080.0}))
	}, func(err error) { saved, saveErr = true, err }); err != nil {
		t.Fatal(err)
	}
	testkit.Until(t, f.tt, func() bool { return saved })
	if saveErr != nil {
		t.Fatal(saveErr)
	}
	if doc := model.DecodeDoc(f.srv.Store().Doc); doc == nil || !slices.ContainsFunc(doc.Outbounds, func(o *model.Outbound) bool { return o.ID == "out_new" }) {
		t.Fatal("the server lacks the change")
	}
	testkit.UntilText(t, f.tt, "新节点")
	if _, ok := RestartRequired(&api.RestartRequiredError{Reason: "x"}); !ok {
		t.Fatal("RestartRequired")
	}
}

// The event stream runs only while the page is active.
func TestSetActive(t *testing.T) {
	f := newFixture(t)
	if n := f.count("GET /api/v1/events"); n != 0 {
		t.Fatalf("inactive page followed events: %d", n)
	}
	f.page.SetActive(true)
	testkit.Until(t, f.tt, func() bool { return f.page.env.Server.Connected })
	f.page.SetActive(false)
	// The stream ended: the server lets go of it, and it does not
	// connect again while the page is inactive.
	before := f.count("GET /api/v1/events")
	for range 20 {
		f.tt.Frame()
		time.Sleep(10 * time.Millisecond)
	}
	if f.count("GET /api/v1/events") != before {
		t.Fatal("inactive page reconnected")
	}
	f.page.SetActive(true)
	testkit.Until(t, f.tt, func() bool { return f.count("GET /api/v1/events") > before })
}

// The apply bar applies live; a change the core takes only with a
// restart asks first, and the restart runs only once confirmed.
func TestApplyBarAsksToRestart(t *testing.T) {
	f := newFixture(t)
	f.srv.SetRuntime(api.Runtime{State: "running", DesiredRunning: true, StartedAt: "2026-12-01T00:00:00Z"})
	f.srv.Route(http.MethodGet, "/config/applied", testkit.JSON(map[string]any{}))
	f.srv.Route(http.MethodPost, "/apply/live", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusConflict)
		_ = json.NewEncoder(w).Encode(map[string]any{"error": "Inbounds changed", "restartRequired": true})
	})
	f.srv.Route(http.MethodPost, "/config/apply", testkit.JSON(map[string]any{"applied": true}))
	f.page.SetActive(true)
	f.page.store.RefreshApplied()
	testkit.Until(t, f.tt, func() bool { return f.page.Unapplied() > 0 && f.tt.HasText(locales.OverviewApply()) })
	if err := f.tt.Click(locales.OverviewApply()); err != nil {
		t.Fatal(err)
	}
	testkit.UntilText(t, f.tt, locales.OverviewRestartRequired())
	if f.count("POST /api/v1/config/apply") != 0 {
		t.Fatal("restarted without asking")
	}
	if !f.tt.HasText("Inbounds changed") {
		t.Fatalf("reason not shown: %q", f.tt.Texts())
	}
	if err := f.tt.Click(locales.OverviewRestartAndApply()); err != nil {
		t.Fatal(err)
	}
	testkit.Until(t, f.tt, func() bool { return f.count("POST /api/v1/config/apply") == 1 })
}

// A closed page stays inactive; Reconfigure moves the page to a server
// restarted elsewhere.
func TestCloseAndReconfigure(t *testing.T) {
	f := newFixture(t)
	f.page.SetActive(true)
	testkit.Until(t, f.tt, func() bool { return f.page.env.Server.Connected })
	moved := testkit.NewServer(t)
	raw, _ := json.Marshal(sampleDoc())
	moved.SetStore(api.ServerStore{Revision: 1, Doc: raw, Profiles: json.RawMessage("[]")})
	f.page.Reconfigure(moved.URL, "")
	testkit.Until(t, f.tt, func() bool {
		return slices.ContainsFunc(moved.Requests(), func(r string) bool { return strings.HasPrefix(r, "GET /api/v1/events") })
	})
	f.page.Close()
	f.page.SetActive(true)
	if f.page.active {
		t.Fatal("a closed page became active")
	}
}

// headlessServer is a server holding a document of linux in a profile,
// with a shared network config, on a darwin host.
func headlessServer(t *testing.T) (*testkit.Server, *model.Doc) {
	srv := testkit.NewServer(t)
	doc := sampleDoc()
	raw, _ := json.Marshal(doc)
	profiles, _ := json.Marshal([]*model.Profile{{ID: "prof_a", Name: "A", Doc: doc}})
	library, _ := json.Marshal([]*model.NetworkConfig{{ID: "net_1", Name: "TLS", Kind: "tls-client", Fields: model.Fields{"tls.min_version": "1.3"}}})
	active := "prof_a"
	srv.SetStore(api.ServerStore{Revision: 1, Doc: raw, Profiles: profiles, NetworkConfigs: library, ActiveProfileID: &active})
	srv.Route(http.MethodGet, "/info", testkit.JSON(api.ServerInfo{Version: "test", OS: "darwin", Arch: "arm64"}))
	return srv, doc
}

// An app keeps an inbound of its own in the document without a page: made
// as Kiko makes one, saved over other clients' saves and write gate, in
// the active profile too, applied live.
func TestHeadlessInbound(t *testing.T) {
	srv, _ := headlessServer(t)
	ctx := context.Background()
	id := NewInboundID()
	// Another client saves, then holds the write gate: the edit reads
	// again and saves on what it finds.
	refusals := []int{http.StatusConflict, http.StatusLocked}
	srv.Route(http.MethodPut, "/store", func(w http.ResponseWriter, r *http.Request) {
		if len(refusals) > 0 {
			status := refusals[0]
			refusals = refusals[1:]
			current := srv.Store()
			current.Revision++
			srv.SetStore(current)
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(status)
			_ = json.NewEncoder(w).Encode(current)
			return
		}
		srv.Unroute(http.MethodPut, "/store")
		srv.Config.Handler.ServeHTTP(w, r)
	})
	calls := 0
	var platform string
	doc, err := EditDocument(ctx, srv.URL, "", func(doc *Doc) error {
		calls++
		platform = doc.Platform
		if slices.ContainsFunc(doc.Inbounds, func(in *Inbound) bool { return in.ID == id }) {
			return nil
		}
		doc.Inbounds = append(doc.Inbounds, NewSocksInbound(doc, id, "mixed-in", 20000, "vm", "secret"))
		return nil
	})
	if err != nil || calls != 3 {
		t.Fatalf("edit: %v, %d calls", err, calls)
	}
	// fn sees the document as it shows on this Mac; it is stored as it was.
	if platform != model.PlatformDarwin || doc.Platform != model.PlatformLinux {
		t.Fatalf("platforms %q %q", platform, doc.Platform)
	}
	stored := srv.Store()
	saved := model.DecodeDoc(stored.Doc)
	var in *Inbound
	for _, x := range saved.Inbounds {
		if x.ID == id {
			in = x
		}
	}
	if in == nil || in.Type != "socks" || in.Tag != "mixed-in 2" || in.Fields["listen"] != "127.0.0.1" || in.Fields["listen_port"] != 20000.0 ||
		in.Fields["auth_enabled"] != true || in.Fields["username"] != "vm" || in.Fields["password"] != "secret" {
		t.Fatalf("inbound %+v", in)
	}
	profiles := model.DecodeProfiles(stored.Profiles)
	if len(profiles) != 1 || !slices.ContainsFunc(profiles[0].Doc.Inbounds, func(x *Inbound) bool { return x.ID == id }) {
		t.Fatal("the active profile does not follow")
	}
	if !strings.Contains(string(stored.NetworkConfigs), "net_1") {
		t.Fatalf("library lost: %s", stored.NetworkConfigs)
	}
	if tags := InboundTags(doc); tags[id] != "mixed-in 2" {
		t.Fatalf("tags %v", tags)
	}
	// fn's error and a broken reference save nothing.
	revision := srv.Store().Revision
	if _, err := EditDocument(ctx, srv.URL, "", func(*Doc) error { return errors.New("no") }); err == nil {
		t.Fatal("fn's error ignored")
	}
	if _, err := EditDocument(ctx, srv.URL, "", func(doc *Doc) error {
		// Two groups holding each other: a dependency cycle.
		loop := outboundOf("out_loop", "selector", "环", model.Fields{})
		loop.Members = []string{"out_sel"}
		doc.Outbounds = append(doc.Outbounds, loop)
		for _, o := range doc.Outbounds {
			if o.ID == "out_sel" {
				o.Members = append(o.Members, "out_loop")
			}
		}
		return nil
	}); !errors.Is(err, store.ErrDependencies) {
		t.Fatalf("broken reference: %v", err)
	}
	if srv.Store().Revision != revision {
		t.Fatal("a refused edit saved")
	}
	var applied map[string]any
	srv.Route(http.MethodPost, "/apply/live", func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewDecoder(r.Body).Decode(&applied)
		testkit.JSON(map[string]any{"applied": true, "live": true})(w, r)
	})
	appliedDoc, err := ApplyDocument(ctx, srv.URL, "", true)
	if err != nil || appliedDoc.Platform != model.PlatformDarwin {
		t.Fatalf("apply: %v", err)
	}
	encoded, _ := json.Marshal(applied)
	if !strings.Contains(string(encoded), `"tag":"mixed-in 2"`) || !strings.Contains(string(encoded), `"username":"vm"`) {
		t.Fatalf("applied %s", encoded)
	}
	// Without this computer's addresses nothing is applied.
	srv.Route(http.MethodGet, "/local-addresses", func(w http.ResponseWriter, r *http.Request) { http.Error(w, "down", 500) })
	if _, err := ApplyDocument(ctx, srv.URL, "", true); err == nil {
		t.Fatal("applied without the addresses")
	}
}

// An empty store gets this computer's first-start document, which the app
// changes before it is saved; a store holding one stays as it is.
func TestSeedDocument(t *testing.T) {
	srv := testkit.NewServer(t)
	srv.Route(http.MethodGet, "/info", testkit.JSON(api.ServerInfo{Version: "test", OS: "darwin", Arch: "arm64"}))
	ctx := context.Background()
	seeded, err := SeedDocument(ctx, srv.URL, "", func(doc *Doc) error {
		doc.Inbounds = nil
		return nil
	})
	if err != nil || !seeded {
		t.Fatalf("seed: %v %v", seeded, err)
	}
	stored := srv.Store()
	doc := model.DecodeDoc(stored.Doc)
	profiles := model.DecodeProfiles(stored.Profiles)
	if doc == nil || doc.Platform != model.PlatformDarwin || len(doc.Inbounds) != 0 || len(profiles) != 1 || stored.ActiveProfileID == nil || *stored.ActiveProfileID != profiles[0].ID {
		t.Fatalf("seeded %s", stored.Doc)
	}
	again, err := SeedDocument(ctx, srv.URL, "", func(*Doc) error { t.Fatal("fn on a seeded store"); return nil })
	if err != nil || again {
		t.Fatalf("seeded twice: %v %v", again, err)
	}
}

// The Components and Routing pages share one event stream: it runs while
// either shows.
func TestSharedStream(t *testing.T) {
	f := newFixture(t)
	streams := func() int { return f.count("GET /api/v1/events") }
	f.page.SetActive(true)
	testkit.Until(t, f.tt, func() bool { return f.page.env.Server.Connected })
	f.page.SetRoutingActive(true)
	f.page.SetActive(false)
	f.tt.Frame()
	if !f.page.following || streams() != 1 {
		t.Fatalf("stream stopped with Routing shown: %d", streams())
	}
	f.page.SetRoutingActive(false)
	if f.page.following {
		t.Fatal("stream runs with no page shown")
	}
}

// The Routing page shows Kiko's routing of the same document; its link to
// the Connections page shows only where the app has one, and leads there.
func TestRoutingView(t *testing.T) {
	defaultMenu := func(f *fixture) []string {
		tt := ui.NewTester(f.page.RoutingView, 1280, 900)
		f.page.SetRoutingActive(true)
		testkit.Until(t, tt, func() bool { return tt.HasText(locales.CommonDefaultOutbound()) })
		if err := tt.RightClick(locales.CommonDefaultOutbound()); err != nil {
			t.Fatal(err)
		}
		tt.Frame()
		f.tt = tt
		return tt.Menu()
	}
	f := newFixture(t)
	if menu := defaultMenu(f); slices.Contains(menu, locales.CommonViewInConnections()) {
		t.Errorf("link to Connections in %q", menu)
	}
	f.page.SetRoutingActive(false)
	f.page.Close()
	f.page.SetRoutingActive(true)
	if f.page.routingActive {
		t.Fatal("a closed page became active")
	}

	var opened []string
	f = newFixtureWith(t, Options{Pages: []string{PageConnections}, Navigate: func(page string, arg any) { opened = append(opened, page) }})
	menu := defaultMenu(f)
	if !slices.Contains(menu, locales.CommonViewInConnections()) {
		t.Fatalf("no link to Connections in %q", menu)
	}
	if err := f.tt.ChooseMenuItem(locales.CommonViewInConnections()); err != nil {
		t.Fatal(err)
	}
	f.tt.Frame()
	if !slices.Equal(opened, []string{PageConnections}) {
		t.Fatalf("opened %q", opened)
	}
}

// NoteApplied takes a document applied without the page: a live apply
// spends the marks it satisfies and keeps the others, one restarting the
// core's services spends them all; the last apply's failure clears.
func TestNoteApplied(t *testing.T) {
	f := newFixture(t)
	s := f.page.store
	s.SetInterrupt("r_done", "out_ss", "out_sel", true)
	s.SetInterrupt("r_later", "out_ss", "out_sel", true)
	s.SetInterrupt("r_gone", "out_ss", "out_sel", true)
	s.ApplyError = "failed before"
	doc := sampleDoc()
	doc.Route.Rules = []*model.RouteRule{
		{ID: "r_done", Enabled: true, Action: model.ActionRoute, Outbound: model.Some("out_sel")},
		{ID: "r_later", Enabled: true, Action: model.ActionRoute, Outbound: model.Some("out_ss")},
	}
	f.page.NoteApplied(doc, true)
	if rules := s.InterruptRules(); !slices.Equal(rules, []string{"r_later"}) || s.ApplyError != "" {
		t.Fatalf("marks %q, error %q", rules, s.ApplyError)
	}
	if exit, ok := s.AppliedExit("r_done"); !ok || exit != "out_sel" {
		t.Fatalf("applied exit %q %v", exit, ok)
	}
	f.page.NoteApplied(doc, false)
	if rules := s.InterruptRules(); len(rules) != 0 {
		t.Fatalf("marks after a restart %q", rules)
	}
}

// Reread while the document loads reads it again once the load ends.
func TestRereadWhileLoading(t *testing.T) {
	srv := testkit.NewServer(t)
	raw, _ := json.Marshal(sampleDoc())
	srv.SetStore(api.ServerStore{Revision: 1, Doc: raw, Profiles: json.RawMessage("[]")})
	page := New(Options{ServerURL: srv.URL})
	t.Cleanup(page.Close)
	tt := ui.NewTester(page.Frame, 400, 300)
	page.Reread()
	page.Reread()
	testkit.Until(t, tt, func() bool {
		n := 0
		for _, r := range srv.Requests() {
			if strings.HasPrefix(r, "GET /api/v1/store") {
				n++
			}
		}
		return page.Loaded() && n == 2
	})
}

// The host's seed takes whichever saves first: the page's first load of
// an empty store, or SeedDocument, the other then finding it.
func TestSeedRace(t *testing.T) {
	seed := func(doc *Doc) error {
		doc.Inbounds = nil
		return nil
	}
	srv := testkit.NewServer(t)
	srv.Route(http.MethodGet, "/info", testkit.JSON(api.ServerInfo{Version: "test", OS: "darwin", Arch: "arm64"}))
	// The page's first save waits while SeedDocument saves.
	release := make(chan struct{})
	held := false
	srv.Route(http.MethodPut, "/store", func(w http.ResponseWriter, r *http.Request) {
		if !held {
			held = true
			<-release
		}
		srv.Unroute(http.MethodPut, "/store")
		srv.Config.Handler.ServeHTTP(w, r)
	})
	page := New(Options{ServerURL: srv.URL, Seed: seed})
	t.Cleanup(page.Close)
	tt := ui.NewTester(page.View, 1280, 900)
	testkit.Until(t, tt, func() bool { return held })
	srv.Unroute(http.MethodPut, "/store")
	seeded, err := SeedDocument(context.Background(), srv.URL, "", seed)
	if err != nil || !seeded {
		t.Fatalf("seed: %v %v", seeded, err)
	}
	close(release)
	testkit.Until(t, tt, func() bool { return page.Loaded() && !page.store.Saving() && page.store.Version() > 0 })
	for _, doc := range []*model.Doc{model.DecodeDoc(srv.Store().Doc), page.Doc()} {
		if doc == nil || len(doc.Inbounds) != 0 {
			t.Fatalf("an unseeded document: %+v", doc)
		}
	}
	if seeded, err := SeedDocument(context.Background(), srv.URL, "", seed); err != nil || seeded {
		t.Fatalf("seeded twice: %v %v", seeded, err)
	}
}
