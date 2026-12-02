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

func newFixture(t *testing.T) *fixture {
	t.Helper()
	f := &fixture{t: t, srv: testkit.NewServer(t)}
	raw, _ := json.Marshal(sampleDoc())
	f.srv.SetStore(api.ServerStore{Revision: 1, Doc: raw, Profiles: json.RawMessage("[]")})
	f.page = New(Options{ServerURL: f.srv.URL, NoInbounds: true})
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

// An app keeps an inbound of its own in the document without a page: made
// as Kiko makes one, saved over another client's save, applied live.
func TestHeadlessInbound(t *testing.T) {
	srv := testkit.NewServer(t)
	raw, _ := json.Marshal(sampleDoc())
	srv.SetStore(api.ServerStore{Revision: 1, Doc: raw, Profiles: json.RawMessage("[]")})
	ctx := context.Background()
	id := NewInboundID()
	// Another client saves first: the edit reads again and saves on it.
	conflicts := 1
	srv.Route(http.MethodPut, "/store", func(w http.ResponseWriter, r *http.Request) {
		if conflicts > 0 {
			conflicts--
			current := srv.Store()
			current.Revision++
			srv.SetStore(current)
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusConflict)
			_ = json.NewEncoder(w).Encode(current)
			return
		}
		srv.Unroute(http.MethodPut, "/store")
		srv.Config.Handler.ServeHTTP(w, r)
	})
	calls := 0
	doc, err := EditDocument(ctx, srv.URL, "", func(doc *Doc) error {
		calls++
		doc.Inbounds = append(doc.Inbounds, NewSocksInbound(doc, id, "mixed-in", 20000, "vm", "secret"))
		return nil
	})
	if err != nil || calls != 2 {
		t.Fatalf("edit: %v, %d calls", err, calls)
	}
	saved := model.DecodeDoc(srv.Store().Doc)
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
	if tags := InboundTags(doc); tags[id] != "mixed-in 2" {
		t.Fatalf("tags %v", tags)
	}
	// fn's error saves nothing.
	revision := srv.Store().Revision
	if _, err := EditDocument(ctx, srv.URL, "", func(*Doc) error { return errors.New("no") }); err == nil || srv.Store().Revision != revision {
		t.Fatal("a refused edit saved")
	}
	var applied map[string]any
	srv.Route(http.MethodPost, "/apply/live", func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewDecoder(r.Body).Decode(&applied)
		testkit.JSON(map[string]any{"applied": true, "live": true})(w, r)
	})
	if err := ApplyDocument(ctx, srv.URL, "", nil, true); err != nil {
		t.Fatal(err)
	}
	encoded, _ := json.Marshal(applied)
	if !strings.Contains(string(encoded), `"tag":"mixed-in 2"`) || !strings.Contains(string(encoded), `"username":"vm"`) {
		t.Fatalf("applied %s", encoded)
	}
}

// The Routing page shows Kiko's routing of the same document, without
// links to the pages the app does not show, and shares the apply bar.
func TestRoutingView(t *testing.T) {
	f := newFixture(t)
	tt := ui.NewTester(f.page.RoutingView, 1280, 900)
	f.page.SetRoutingActive(true)
	testkit.Until(t, tt, func() bool { return tt.HasText(locales.CommonDefaultOutbound()) })
	if tt.HasText(locales.CommonViewInConnections()) {
		t.Error("link to Connections shown")
	}
	f.page.SetRoutingActive(false)
	f.page.Close()
	f.page.SetRoutingActive(true)
	if f.page.routingActive {
		t.Fatal("a closed page became active")
	}
}
