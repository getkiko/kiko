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

// rulePlugin is a plugin keeping route rules, for the table's tests: it
// keeps every rule it marked but those of reference "other", another
// install's.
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
func (rulePlugin) Rule(r *model.RouteRule) bool { return r.Meta[plugin.FieldRef] != "other" }

func init() { plugin.Register(rulePlugin{}) }

// pluginRulesDoc is the fixture with r-dev kept by the plugin and r-apple
// marked by another install's plugin.
func pluginRulesDoc() *model.Doc {
	doc := fixtureDoc()
	for _, r := range doc.Route.Rules {
		switch r.ID {
		case "r-dev":
			plugin.MarkRule(r, "ruletest", "dev-ref")
		case "r-apple":
			plugin.MarkRule(r, "ruletest", "other")
		}
	}
	return doc
}

// TestPluginRuleReadOnly: a rule a plugin keeps carries the plugin's badge
// and is the plugin's: a click and its menu open it in the plugin, never
// Kiko's editor (no switch, no delete), it neither copies nor moves, and
// the section's copy leaves it out.
func TestPluginRuleReadOnly(t *testing.T) {
	f := newFixtureDoc(t, pluginRulesDoc(), nil)
	tt := f.tt
	testkit.UntilText(t, tt, "开发与协作")
	badges := 0
	for _, s := range tt.Texts() {
		if s == "RuleTest" {
			badges++
		}
	}
	if badges != 1 {
		t.Fatalf("%d plugin badges, want 1: %q", badges, tt.Texts())
	}
	shell := f.env.Shell.(*testkit.Shell)

	// A click opens the plugin, not the editor.
	f.click("编辑 开发与协作")
	testkit.Until(t, tt, func() bool { return len(shell.PluginsOpened()) > 0 })
	if got := shell.PluginsOpened(); !slices.Equal(got, []string{"ruletest dev-ref"}) {
		t.Fatalf("opened %q", got)
	}
	tt.Frame()
	if f.w.editor != nil || tt.HasText("编辑路由规则") || tt.HasText("启用规则") || tt.HasText("删除规则") {
		t.Fatalf("a kept rule opened the editor: %q", tt.Texts())
	}
	// Nor do the keys pick it up.
	tt.Key(0, ui.KeySpace)
	tt.Frame()
	if f.w.moving != nil {
		t.Fatal("space picked a kept rule up")
	}

	// Its menu edits it in the plugin and does not copy it; the row's lock
	// says who manages it.
	if err := tt.RightClick("开发与协作"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if !tt.HasText("由 RuleTest 管理") || tt.HasText("复制到设备…") {
		t.Fatalf("kept rule's menu: %q", tt.Texts())
	}
	f.click("在 RuleTest 中编辑")
	testkit.Until(t, tt, func() bool { return len(shell.PluginsOpened()) > 1 })
	tt.Frame()

	// It does not drag; another rule drops above it.
	table := buildTable(f.w.doc(), sectionTraffic, model.LocalDeviceID, "")
	dev := slices.IndexFunc(table.rows, func(r tableRow) bool { return r.kind == rowRule && r.rule.ID == "r-dev" })
	ads := slices.IndexFunc(table.rows, func(r tableRow) bool { return r.kind == rowRule && r.rule.ID == "r-ads" })
	if _, ok := table.planReorder(dev, 0); ok {
		t.Fatal("a kept rule moves")
	}
	if plan, ok := table.planReorder(ads, dev); !ok || plan.target != "r-dev" {
		t.Fatalf("a rule does not drop above a kept one: %+v %v", plan, ok)
	}

	// The section's copy to another device leaves it out.
	d := newCopyDialog(f.w.doc(), copyRequest{sec: sectionTraffic, owner: model.OtherDeviceID})
	d.selected = model.LocalDeviceID
	if p := d.plan(f.w.doc()); p.rules != 2 {
		t.Fatalf("copy plans %d rules, want 2", p.rules)
	}
	copied, err := model.CopyDevicePolicy(f.w.doc(), model.CopyPolicyOptions{Section: model.SectionTraffic, Source: model.LocalDeviceID,
		Target: model.OtherDeviceID, SkipRoute: keptRule})
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range copied.Route.Rules {
		if r.DeviceID == model.OtherDeviceID && r.Name == "开发与协作" {
			t.Fatal("copy took the kept rule")
		}
	}
}

// TestPluginRuleOfAnotherInstall: a rule marked by a plugin that says it
// is not one it keeps is an ordinary rule: no badge, Kiko's editor, and
// the copy to a device.
func TestPluginRuleOfAnotherInstall(t *testing.T) {
	f := newFixtureDoc(t, pluginRulesDoc(), nil)
	tt := f.tt
	testkit.UntilText(t, tt, "Apple 服务")
	if err := tt.RightClick("Apple 服务"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if tt.HasText("在 RuleTest 中编辑") || !tt.HasText("复制到设备…") {
		t.Fatalf("another install's rule's menu: %q", tt.Texts())
	}
	tt.Key(0, ui.KeyEscape)
	tt.Frame()

	f.click("编辑 Apple 服务")
	testkit.UntilText(t, tt, "编辑路由规则")
	f.click("启用规则")
	f.click("保存规则")
	f.waitSaved(func(doc *model.Doc) bool {
		r := findRule(doc, "r-apple")
		return r != nil && !r.Enabled && r.Meta[plugin.FieldPlugin] == "ruletest" && r.Meta[plugin.FieldRef] == "other"
	})
	if got := f.env.Shell.(*testkit.Shell).PluginsOpened(); len(got) != 0 {
		t.Fatalf("opened %q", got)
	}
}
