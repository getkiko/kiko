package subscriptions

import (
	"slices"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"
	"github.com/getkiko/kiko/app/mygo/internal/kit"
	"github.com/getkiko/kiko/app/mygo/internal/model"
	"github.com/getkiko/kiko/app/mygo/internal/plugin"
	"github.com/getkiko/kiko/app/mygo/internal/testkit"
)

// cardPlugin is a plugin keeping outbounds, for the cards' tests.
type cardPlugin struct{}

func (cardPlugin) ID() string              { return "cardtest" }
func (cardPlugin) Name() string            { return "CardTest" }
func (cardPlugin) Icon() kit.Symbol        { return kit.SymGlobe }
func (cardPlugin) Start(plugin.Host) error { return nil }
func (cardPlugin) Stop()                   {}
func (cardPlugin) View(*ui.Context)        {}
func (cardPlugin) Open(any)                {}
func (cardPlugin) Outbound(o *model.Outbound) (plugin.OutboundInfo, bool) {
	ref, _ := o.Fields[plugin.FieldRef].(string)
	if ref == "foreign" {
		return plugin.OutboundInfo{}, false
	}
	return plugin.OutboundInfo{Detail: "US · AS7922 Comcast", Expired: ref == "gone"}, true
}

// Inbound keeps every inbound marked as the plugin's but "foreign"; its
// detail names the reference.
func (cardPlugin) Inbound(in *model.Inbound) (plugin.InboundInfo, bool) {
	ref, _ := in.Fields[plugin.FieldRef].(string)
	if ref == "foreign" {
		return plugin.InboundInfo{}, false
	}
	return plugin.InboundInfo{Detail: "SOCKS5 · " + ref}, true
}

var _ plugin.InboundKeeper = cardPlugin{}

func init() { plugin.Register(cardPlugin{}) }

func pluginDoc() *model.Doc {
	doc := model.EmptyDoc(model.PlatformLinux)
	live := outboundOf("out_live", "http", "card #1", model.Fields{"server": "geo.example", "server_port": 12321.0,
		plugin.FieldPlugin: "cardtest", plugin.FieldRef: "p1"})
	gone := outboundOf("out_gone", "http", "card #2", model.Fields{"server": "geo.example", "server_port": 12321.0,
		plugin.FieldPlugin: "cardtest", plugin.FieldRef: "gone"})
	other := outboundOf("out_other", "http", "elsewhere", model.Fields{"server": "x.example", "server_port": 80.0,
		plugin.FieldPlugin: "absent", plugin.FieldRef: "z"})
	foreign := outboundOf("out_foreign", "http", "card #3", model.Fields{"server": "y.example", "server_port": 81.0,
		plugin.FieldPlugin: "cardtest", plugin.FieldRef: "foreign"})
	doc.Outbounds = append(doc.Outbounds, live, gone, other, foreign)
	return doc
}

func TestPluginOutboundCards(t *testing.T) {
	f := newFixture(t, pluginDoc())
	f.tt.Frame()
	texts := strings.Join(f.tt.Texts(), "\n")
	if !strings.Contains(texts, "US · AS7922 Comcast") {
		t.Fatalf("no plugin detail in %q", texts)
	}
	if !strings.Contains(texts, "已过期 · US · AS7922 Comcast") {
		t.Fatalf("expired card not marked in %q", texts)
	}
	// An outbound of a plugin not built in shows its address.
	if !strings.Contains(texts, "x.example:80") {
		t.Fatalf("outbound of a missing plugin lost its address: %q", texts)
	}
	// One the plugin does not keep shows its address and opens Kiko's editor.
	if !strings.Contains(texts, "y.example:81") {
		t.Fatalf("foreign outbound lost its address: %q", texts)
	}
	f.click("在 CardTest 中编辑")
	shell := f.env.Shell.(*testkit.Shell)
	testkit.Until(t, f.tt, func() bool { return len(shell.PluginsOpened()) > 0 })
	if got := shell.PluginsOpened(); !slices.Contains(got, "cardtest p1") {
		t.Fatalf("opened %q, want cardtest p1", got)
	}
}

// rowKeys are the keys of the list's rows, as last built.
func (f *fixture) rowKeys() []string {
	var keys []string
	for _, r := range f.w.rows.rows {
		keys = append(keys, r.key)
	}
	return keys
}

// outboundIDs are the IDs of items' outbounds.
func outboundIDs(items []model.TopLevelItem) []string {
	var ids []string
	for _, item := range items {
		ids = append(ids, item.Outbound.ID)
	}
	return ids
}

// TestPluginOutboundsSection: the outbounds a plugin built in keeps list
// under the plugin's name after the manual outbounds; those of a plugin not
// built in, and those the plugin does not keep, stay under 手动出站. A search
// leaves out a plugin's section without matches.
func TestPluginOutboundsSection(t *testing.T) {
	f := newFixture(t, pluginDoc())
	f.tt.Frame()
	keys := f.rowKeys()
	manual, kept := slices.Index(keys, "sub:manual"), slices.Index(keys, "sub:plugin:cardtest")
	if manual < 0 || kept < 0 || kept < manual || !slices.Contains(keys, "grid:plugin:cardtest") {
		t.Fatalf("rows %q", keys)
	}
	if got := outboundIDs(f.w.rows.manual); len(got) != 3 || !slices.Equal(got[1:], []string{"out_other", "out_foreign"}) {
		t.Errorf("manual outbounds %q", got)
	}
	if len(f.w.rows.plugins) != 1 || f.w.rows.plugins[0].plugin.ID() != "cardtest" {
		t.Fatalf("plugin sections %+v", f.w.rows.plugins)
	}
	if got := outboundIDs(f.w.rows.plugins[0].items); !slices.Equal(got, []string{"out_live", "out_gone"}) {
		t.Errorf("plugin outbounds %q", got)
	}
	if f.w.rows.counts[secOutbounds] != 5 {
		t.Errorf("outbounds counted %d, want 5", f.w.rows.counts[secOutbounds])
	}
	texts := f.tt.Texts()
	heading := slices.Index(texts, "CardTest")
	if heading < 0 || heading < slices.Index(texts, "手动出站") {
		t.Fatalf("no plugin heading after 手动出站 in %q", texts)
	}
	// The plugin's grid has no add card: the page has one "＋ 添加出站".
	if n := strings.Count(strings.Join(texts, "\n"), "＋ 添加出站"); n != 1 {
		t.Errorf("%d add cards, want 1: %q", n, texts)
	}

	f.w.query = "elsewhere"
	f.tt.Frame()
	if keys := f.rowKeys(); slices.Contains(keys, "sub:plugin:cardtest") || !slices.Contains(keys, "sub:manual") {
		t.Errorf("searching elsewhere: rows %q", keys)
	}
	f.w.query = "card #2"
	f.tt.Frame()
	if keys := f.rowKeys(); !slices.Contains(keys, "sub:plugin:cardtest") || slices.Contains(keys, "sub:manual") {
		t.Errorf("searching card #2: rows %q", keys)
	}
	if got := outboundIDs(f.w.rows.plugins[0].items); !slices.Equal(got, []string{"out_gone"}) {
		t.Errorf("searched plugin outbounds %q", got)
	}
}

// TestNoPluginOutboundsManual: without plugin outbounds the manual outbounds
// show as before, empty with their add card, and no plugin heading.
func TestNoPluginOutboundsManual(t *testing.T) {
	f := newFixture(t, model.EmptyDoc(model.PlatformLinux))
	f.tt.Frame()
	keys := f.rowKeys()
	if !slices.Contains(keys, "grid:manual") || slices.ContainsFunc(keys, func(k string) bool { return strings.Contains(k, "plugin") }) {
		t.Fatalf("rows %q", keys)
	}
}

func pluginInboundDoc() *model.Doc {
	doc := model.EmptyDoc(model.PlatformLinux)
	kept := model.MakeInbound("socks", "plugin-socks", "linux", false)
	kept.ID = "in_kept"
	kept.Fields["listen_port"] = 17001.0
	plugin.MarkFields(kept.Fields, "cardtest", "card #1")
	foreign := model.MakeInbound("socks", "foreign-socks", "linux", false)
	foreign.ID = "in_foreign"
	foreign.Fields["listen_port"] = 17002.0
	plugin.MarkFields(foreign.Fields, "cardtest", "foreign")
	doc.Inbounds = []*model.Inbound{kept, foreign}
	return doc
}

// TestPluginInboundCard: an inbound a plugin keeps is tagged with the
// plugin's name, shows what the plugin says of it and opens in the
// plugin's window; one the plugin does not keep is an inbound as any other.
func TestPluginInboundCard(t *testing.T) {
	f := newFixture(t, pluginInboundDoc())
	f.tt.Frame()
	texts := strings.Join(f.tt.Texts(), "\n")
	if !strings.Contains(texts, "SOCKS5 · card #1") {
		t.Fatalf("no plugin detail in %q", texts)
	}
	tags := 0
	for _, text := range f.tt.Texts() {
		if text == "CardTest" {
			tags++
		}
	}
	if tags != 1 {
		t.Fatalf("want one plugin tag (the foreign inbound has none): %q", texts)
	}
	if strings.Contains(texts, "SOCKS5 · foreign") {
		t.Fatalf("foreign inbound shows the plugin's detail: %q", texts)
	}
	f.click("在 CardTest 中编辑")
	shell := f.env.Shell.(*testkit.Shell)
	testkit.Until(t, f.tt, func() bool { return len(shell.PluginsOpened()) > 0 })
	if got := shell.PluginsOpened(); !slices.Contains(got, "cardtest card #1") {
		t.Fatalf("opened %q, want cardtest card #1", got)
	}
	if f.w.inbounds.editor.open {
		t.Fatal("Kiko's editor opened too")
	}
}

// TestInboundEditorKeepsPluginFields: saving an inbound in Kiko's editor,
// or restoring its defaults, keeps its "__" fields.
func TestInboundEditorKeepsPluginFields(t *testing.T) {
	f := newFixture(t, pluginInboundDoc())
	f.w.inbounds.editor.openEdit(f.store.Doc(), "in_kept")
	f.tt.Frame()
	f.w.inbounds.editor.draft.Fields["listen_port"] = 17011.0
	f.click("保存")
	kept := func(d *model.Doc, port float64) bool {
		for _, in := range d.Inbounds {
			if in.ID == "in_kept" {
				return in.Fields["listen_port"] == port && in.Fields[plugin.FieldPlugin] == "cardtest" && in.Fields[plugin.FieldRef] == "card #1"
			}
		}
		return false
	}
	f.saved(func(d *model.Doc) bool { return kept(d, 17011.0) })
	if f.w.inbounds.editor.open {
		t.Fatal("editor still open")
	}
	if err := f.store.Update(func(d *model.Doc) { resetInboundFields(d, "in_kept") }); err != nil {
		t.Fatal(err)
	}
	f.saved(func(d *model.Doc) bool {
		for _, in := range d.Inbounds {
			if in.ID == "in_kept" {
				return in.Fields["listen_port"] != 17011.0 && in.Fields[plugin.FieldPlugin] == "cardtest" && in.Fields[plugin.FieldRef] == "card #1"
			}
		}
		return false
	})
}
