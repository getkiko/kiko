package routes

import (
	"slices"
	"testing"

	"github.com/egoist/mygo/ui"
	"github.com/getkiko/kiko/app/mygo/internal/kit"
	"github.com/getkiko/kiko/app/mygo/internal/model"
	"github.com/getkiko/kiko/app/mygo/internal/plugin"
	"github.com/getkiko/kiko/app/mygo/internal/testkit"
)

// rulePlugin is a plugin keeping route rules, for the table's tests.
type rulePlugin struct{}

func (rulePlugin) ID() string              { return "ruletest" }
func (rulePlugin) Name() string            { return "RuleTest" }
func (rulePlugin) Icon() kit.Symbol        { return kit.SymGlobe }
func (rulePlugin) Start(plugin.Host) error { return nil }
func (rulePlugin) Stop()                   {}
func (rulePlugin) View(*ui.Context)        {}
func (rulePlugin) Open(any)                {}
func (rulePlugin) Outbound(*model.Outbound) (plugin.OutboundInfo, bool) {
	return plugin.OutboundInfo{}, false
}

func init() { plugin.Register(rulePlugin{}) }

// TestPluginRuleMarked: a rule a plugin keeps carries the plugin's badge
// and its menu edits it in the plugin; it stays the user's to edit, and an
// edit keeps its marks.
func TestPluginRuleMarked(t *testing.T) {
	doc := fixtureDoc()
	for _, r := range doc.Route.Rules {
		if r.ID == "r-dev" {
			plugin.MarkRule(r, "ruletest", "dev-ref")
		}
	}
	f := newFixtureDoc(t, doc, nil)
	tt := f.tt
	testkit.UntilText(t, tt, "开发与协作")
	badges := func() int {
		n := 0
		for _, s := range tt.Texts() {
			if s == "RuleTest" {
				n++
			}
		}
		return n
	}
	if n := badges(); n != 1 {
		t.Fatalf("%d plugin badges, want 1: %q", n, tt.Texts())
	}
	if err := tt.RightClick("开发与协作"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	f.click("在 RuleTest 中编辑")
	shell := f.env.Shell.(*testkit.Shell)
	testkit.Until(t, tt, func() bool { return len(shell.PluginsOpened()) > 0 })
	if got := shell.PluginsOpened(); !slices.Equal(got, []string{"ruletest dev-ref"}) {
		t.Fatalf("opened %q", got)
	}
	// Another rule's menu has no such item.
	tt.Frame()
	if err := tt.RightClick("Apple 服务"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if tt.HasText("在 RuleTest 中编辑") {
		t.Fatal("unmarked rule offers the plugin")
	}
	tt.Key(0, ui.KeyEscape)
	tt.Frame()

	f.click("编辑 开发与协作")
	testkit.UntilText(t, tt, "编辑路由规则")
	f.click("启用规则")
	f.click("保存规则")
	f.waitSaved(func(doc *model.Doc) bool {
		r := findRule(doc, "r-dev")
		return r != nil && !r.Enabled && r.Meta[plugin.FieldPlugin] == "ruletest" && r.Meta[plugin.FieldRef] == "dev-ref"
	})
}
