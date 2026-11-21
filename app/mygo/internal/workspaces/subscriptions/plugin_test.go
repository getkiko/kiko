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
