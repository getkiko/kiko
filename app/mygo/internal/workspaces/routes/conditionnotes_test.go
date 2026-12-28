package routes

import (
	"strings"
	"testing"

	"github.com/getkiko/kiko/app/mygo/internal/api"
	"github.com/getkiko/kiko/app/mygo/internal/model"
	"github.com/getkiko/kiko/app/mygo/internal/testkit"
	"github.com/getkiko/kiko/app/mygo/locales"
)

// notesFixture is the page on a host of the system os, whose rules
// "开发与协作" and "国内域名" match the Wi-Fi name and the network type.
func notesFixture(t *testing.T, os string) *fixture {
	doc := fixtureDoc()
	tree := func() *model.Condition {
		return &model.Condition{Kind: model.ConditionGroup, Mode: "and", Rules: []*model.Condition{
			matchLeaf(map[string]any{"wifi_ssid": strs("Home")}), matchLeaf(map[string]any{"network_type": strs("ethernet")})}}
	}
	doc.Route.Rules[2].ConditionTree = tree()
	doc.DNS.Rules[0].ConditionTree = tree()
	f := newFixtureDoc(t, doc, func(f *fixture) {
		f.srv.Route("GET", "/info", testkit.JSON(api.ServerInfo{Version: "test", OS: os, Arch: "arm64", PID: 1,
			SingBox: api.SingBoxInfo{Version: "1.14.0"}, ServerName: "test-host", Client: &api.InfoClient{ID: "local", Local: true},
			Capabilities: map[string]bool{"kikoRuntime": true}}))
	})
	f.tt.SetSize(1280, 2200)
	testkit.Until(t, f.tt, func() bool { return f.w.doc().Platform == model.ServerPlatform(os) })
	return f
}

// notesShown counts the notes under the editor's fields; the marks of the
// table name the condition before theirs.
func (f *fixture) notesShown(note string) (n int) {
	for _, text := range f.tt.Texts() {
		if text == note {
			n++
		}
	}
	return n
}

// The rule editor says under a condition that the core cannot check it on
// the host's system.
func TestEditorNotesConditionsTheCoreCannotCheck(t *testing.T) {
	for os, wifi := range map[string]int{"darwin": 1, "windows": 0, "linux": 0} {
		for _, rule := range []string{"r-dev", "d-cn"} {
			t.Run(os+" "+rule, func(t *testing.T) {
				f := notesFixture(t, os)
				testkit.UntilText(t, f.tt, "Apple 服务")
				if rule == "d-cn" {
					f.click("DNS 分流")
					f.tt.Frame()
				}
				f.w.openRule(f.w.doc(), rule)
				f.tt.Frame()
				f.tt.Frame()
				if !f.tt.HasText("按流量计费网络") {
					f.click("高级匹配")
					f.tt.Frame()
				}
				if n := f.notesShown(locales.ModelNoteWifiMac()); n != wifi {
					t.Errorf("Wi-Fi noted %d times, want %d", n, wifi)
				}
				if n := f.notesShown(locales.ModelNoteNetworkType()); n != 1 {
					t.Errorf("network type noted %d times", n)
				}
				// Metered, Low Data Mode and the addresses by network type.
				if n := f.notesShown(locales.ModelNoteUnsupported()); n != 3 {
					t.Errorf("%d other conditions noted", n)
				}
				if os == "darwin" {
					f.snapshot("condition-notes-"+rule+"-light.png", false)
					f.snapshot("condition-notes-"+rule+"-dark.png", true)
				}
			})
		}
	}
}

// The tables and the topology mark the rules holding such a condition.
func TestRulesWithConditionsTheCoreCannotCheck(t *testing.T) {
	f := notesFixture(t, "darwin")
	doc := f.w.doc()
	notes := map[string]string{}
	for _, v := range append(trafficViews(doc, model.LocalDeviceID), dnsViews(doc, model.LocalDeviceID)...) {
		notes[v.ID] = v.Note
	}
	want := "Wi-Fi 名称：" + locales.ModelNoteWifiMac()
	for _, id := range []string{"r-dev", "d-cn"} {
		if !strings.Contains(notes[id], want) || !strings.Contains(notes[id], "网络接口类型：") {
			t.Errorf("%s: note %q", id, notes[id])
		}
	}
	if notes["r-apple"] != "" {
		t.Errorf("a rule by domain noted: %q", notes["r-apple"])
	}
	testkit.UntilText(t, f.tt, "Apple 服务")
	if n := f.notesShown(notes["r-dev"]); n != 1 {
		t.Errorf("%d marks in the table", n)
	}
	f.tt.Click("拓扑")
	testkit.Until(t, f.tt, func() bool { return f.notesShown(notes["r-dev"]) == 1 })
	f.w.topoPreview = "r-dev"
	testkit.Until(t, f.tt, func() bool { return f.notesShown(notes["r-dev"]) == 2 })
	f.tt.SetSize(1280, 820)
	f.tt.Frame()
	f.snapshot("condition-notes-topology-light.png", false)
	f.w.topoPreview = ""
	f.tt.Click("列表")
	testkit.UntilText(t, f.tt, "规则名称")
	f.snapshot("condition-notes-table-light.png", false)
}
