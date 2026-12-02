package components

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"
	"github.com/getkiko/kiko/app/mygo/internal/emit"
	"github.com/getkiko/kiko/app/mygo/internal/forms"
	"github.com/getkiko/kiko/app/mygo/internal/model"
	"github.com/getkiko/kiko/app/mygo/locales"
)

// virtualDoc is sampleDoc with a SOCKS hop and the virtual outbound of
// the SS node through it, listed first.
func virtualDoc(t *testing.T) (*Doc, *Outbound) {
	t.Helper()
	doc := sampleDoc()
	doc.Outbounds = append(doc.Outbounds, outboundOf("out_hop", "socks", "上海中转", model.Fields{"server": "192.0.2.1", "server_port": 1080.0}))
	v, err := VirtualOutbound(doc, "out_v", "vm-a-outbound", "out_ss", []string{"out_hop"})
	if err != nil {
		t.Fatal(err)
	}
	doc.Outbounds = append([]*Outbound{v}, doc.Outbounds...)
	return doc, v
}

// A hidden outbound is emitted, after every other and with its chain,
// without adding a problem; Kiko lists and offers it nowhere.
func TestHiddenOutbound(t *testing.T) {
	plain := emit.Emit(sampleDoc(), emit.Options{})
	doc, v := virtualDoc(t)
	if !IsHidden(v) || v.Fields[model.FieldHidden] != HiddenBy {
		t.Fatalf("hidden %v", v.Fields)
	}
	r := emit.Emit(doc, emit.Options{})
	if len(r.Errors) != len(plain.Errors) || len(r.Warnings) != len(plain.Warnings) || len(r.DependencyErrors) > 0 {
		t.Fatalf("problems %v %v %v, before %v %v", r.Errors, r.Warnings, r.DependencyErrors, plain.Errors, plain.Warnings)
	}
	outs := r.Config["outbounds"].([]any)
	last := outs[len(outs)-1].(map[string]any)
	if last["tag"] != "vm-a-outbound" || last["detour"] != "上海中转" || last["server"] != "hk.example" {
		t.Fatalf("last %v", last)
	}
	raw, _ := json.Marshal(r.Config)
	if strings.Contains(string(raw), "__") {
		t.Fatalf("bookkeeping emitted: %s", raw)
	}

	items := model.TopLevelOutboundItems(doc)
	if items[len(items)-1].Outbound != v {
		t.Fatal("not last")
	}
	doc.OutboundOrder = []string{"out_v", "out_ss"}
	if items := model.TopLevelOutboundItems(doc); items[len(items)-1].Outbound != v || items[0].Outbound.ID != "out_ss" {
		t.Fatal("not last by its order")
	}
	if slices.Contains(model.FilterNodes(doc), v) || model.IsFilterableNode(v, nil) {
		t.Fatal("filters choose it")
	}
	for _, g := range model.GroupByRegion(doc, model.FilterNodes(doc), false) {
		if slices.Contains(g.Nodes, v) {
			t.Fatal("a region group has it")
		}
	}
	has := func(options []string) bool { return slices.Contains(options, "out_v") }
	var target, outbound, refs []string
	for _, o := range forms.TargetOptions(doc) {
		target = append(target, o.Value)
	}
	for _, o := range forms.OutboundOptions(doc) {
		outbound = append(outbound, o.Value)
	}
	for _, o := range forms.DocRefOptions(doc) {
		refs = append(refs, o.ID)
	}
	if has(target) || has(outbound) || has(refs) || !slices.Contains(target, "out_ss") {
		t.Fatalf("offered %v %v %v", target, outbound, refs)
	}

	// Where it is chosen, it shows by its tag, not as needing a fix.
	value := "out_v"
	tt := ui.NewTester(func(c *ui.Context) {
		OutboundSelect(c, "vm-outbound", doc, &value, OutboundSelectOptions{Label: "Outbound"})
	}, 400, 200)
	tt.Frame()
	if !tt.HasText("vm-a-outbound") || strings.Contains(strings.Join(tt.Texts(), "|"), locales.CommonNeedsFix()) {
		t.Fatalf("texts %q", tt.Texts())
	}
}

// A virtual outbound is the exit as it is, its bookkeeping and
// subscription left out, through the hops; Kiko's checks refuse the rest.
func TestVirtualOutbound(t *testing.T) {
	doc := sampleDoc()
	exit := model.FindOutboundTarget(doc, "out_ss").Outbound
	exit.SubID, exit.NetworkConfigRefs = "sub_1", model.NetworkConfigRefs{"tls": "nc_1"}
	exit.Chain = []string{"out_sel"}
	exit.Fields["__key"] = "abc"
	doc.Subscriptions = append(doc.Subscriptions, &model.Subscription{ID: "sub_1", Tag: "机场", Enabled: true})
	hop := outboundOf("out_hop", "socks", "上海中转", model.Fields{"server": "192.0.2.1", "server_port": 1080.0})
	doc.Outbounds = append(doc.Outbounds, hop)
	v, err := VirtualOutbound(doc, "out_v", "vm-a-outbound", "out_ss", []string{"out_hop"})
	if err != nil {
		t.Fatal(err)
	}
	if v.SubID != "" || v.Fields["__key"] != nil || exit.Fields["__key"] != "abc" || v.NetworkConfigRefs["tls"] != "nc_1" ||
		!slices.Equal(v.Chain, []string{"out_hop"}) || !v.Enabled || v.Fields["password"] != "secret" || v.Tag != "vm-a-outbound" {
		t.Fatalf("virtual %+v", v)
	}
	if v, err := VirtualOutbound(doc, "out_v", "vm-a-outbound", "out_ss", nil); err != nil || len(v.Chain) != 0 {
		t.Fatalf("no hops %v %v", v, err)
	}
	// Rebuilt in a document that has it, its own tag is no clash.
	doc.Outbounds = append(doc.Outbounds, v)
	if _, err := VirtualOutbound(doc, "out_v", "vm-a-outbound", "out_ss", []string{"out_hop"}); err != nil {
		t.Fatal(err)
	}
	if !TagTaken(doc, "vm-a-outbound", "") || TagTaken(doc, "vm-a-outbound", "out_v") || !TagTaken(doc, "mixed-in", "out_v") {
		t.Fatal("TagTaken")
	}
	off := outboundOf("out_off", "socks", "停用", model.Fields{"server": "192.0.2.2", "server_port": 1080.0})
	off.Enabled = false
	direct := outboundOf("out_direct", "direct", "直连", model.Fields{})
	doc.Outbounds = append(doc.Outbounds, off, direct)
	for _, c := range []struct {
		name, tag, exit string
		hops            []string
		want            string
	}{
		{"exit gone", "x", "out_gone", nil, locales.EmitRouteTargetDeleted()},
		{"exit off", "x", "out_off", nil, locales.ModelChainHopDisabled("停用")},
		{"group exit", "x", "out_sel", []string{"out_hop"}, locales.ModelChainHopInvalid("节点选择")},
		{"group exit without hops", "x", "out_sel", nil, locales.ModelChainHopInvalid("节点选择")},
		{"direct exit", "x", "out_direct", []string{"out_hop"}, locales.ModelChainHopInvalid("直连")},
		{"hop gone", "x", "out_ss", []string{"out_gone"}, ""},
		{"hop off", "x", "out_ss", []string{"out_off"}, locales.ModelChainHopDisabled("停用")},
		{"hop is the exit", "x", "out_ss", []string{"out_ss"}, locales.ModelChainSelf()},
		{"tag taken", "mixed-in", "out_ss", nil, locales.ModelNameTaken("mixed-in")},
	} {
		_, err := VirtualOutbound(doc, "out_w", c.tag, c.exit, c.hops)
		if err == nil || c.want != "" && err.Error() != c.want {
			t.Errorf("%s: %v", c.name, err)
		}
	}
}

// The chain editor draws in Kiko's theme, outbound first: the exit, then
// the hops, then where traffic starts.
func TestChainEditor(t *testing.T) {
	doc, _ := virtualDoc(t)
	hops := []string{"out_hop"}
	tt := ui.NewTester(func(c *ui.Context) {
		theme := c.Theme()
		ChainEditor(c, "vm-chain", doc, "out_ss", &hops, ChainEditorOptions{Start: "This Mac", OutboundID: "out_v"})
		if c.Theme() != theme {
			t.Error("the host's theme changed")
		}
	}, 600, 300)
	tt.Frame()
	texts := strings.Join(tt.Texts(), "|")
	end, hop, start := strings.Index(texts, "香港 SS"), strings.Index(texts, "上海中转"), strings.Index(texts, "This Mac")
	if end < 0 || hop < end || start < hop {
		t.Fatalf("texts %q", tt.Texts())
	}
}

// TakesChain is VirtualOutbound's own test of an exit with hops.
func TestTakesChain(t *testing.T) {
	doc := sampleDoc()
	add := func(id, typ string, f func(o *Outbound)) {
		o := outboundOf(id, typ, id, model.Fields{"server": "192.0.2.9", "server_port": 1080.0})
		if f != nil {
			f(o)
		}
		doc.Outbounds = append(doc.Outbounds, o)
	}
	add("out_hop", "socks", nil)
	add("out_direct", "direct", nil)
	add("out_block", "block", nil)
	add("out_dns", "dns", nil)
	add("out_urltest", "urltest", func(o *Outbound) { o.Members = []string{"out_ss"} })
	add("out_empty", "selector", nil)
	add("out_hidden", "socks", func(o *Outbound) { SetHidden(o, HiddenBy) })
	add("out_off", "socks", func(o *Outbound) { o.Enabled = false })
	doc.Endpoints = append(doc.Endpoints, &model.Endpoint{Entity: model.Entity{ID: "ep_wg", Tag: "wg", Enabled: true}, Type: "wireguard", Fields: model.Fields{}})
	for id, want := range map[string]bool{
		"out_ss": true, "out_direct": false, "out_block": false, "out_dns": false, "out_sel": false, "out_urltest": false,
		"out_empty": false, "ep_wg": false, "out_hidden": false, "out_off": false, "out_gone": false,
	} {
		if got := TakesChain(doc, id); got != want {
			t.Errorf("%s: %v", id, got)
		}
		if _, err := VirtualOutbound(doc, "out_v", "vm-v", id, []string{"out_hop"}); (err == nil) != want {
			t.Errorf("%s: VirtualOutbound %v", id, err)
		}
	}
}
