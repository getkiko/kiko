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
	v, err := VirtualOutbound(doc, "out_v", "out_ss", []string{"out_hop"})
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
	if last["tag"] != "⇢out_v 香港 SS" || last["detour"] != "上海中转" || last["server"] != "hk.example" {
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

	// Where it is chosen, it shows by its exit's name, not as needing a fix.
	value := "out_v"
	tt := ui.NewTester(func(c *ui.Context) {
		OutboundSelect(c, "vm-outbound", doc, &value, OutboundSelectOptions{Label: "Outbound"})
	}, 400, 200)
	tt.Frame()
	if !tt.HasText("香港 SS") || strings.Contains(strings.Join(tt.Texts(), "|"), locales.CommonNeedsFix()) {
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
	v, err := VirtualOutbound(doc, "out_v", "out_ss", []string{"out_hop"})
	if err != nil {
		t.Fatal(err)
	}
	if v.SubID != "" || v.Fields["__key"] != nil || exit.Fields["__key"] != "abc" || v.NetworkConfigRefs["tls"] != "nc_1" ||
		!slices.Equal(v.Chain, []string{"out_hop"}) || !v.Enabled || v.Fields["password"] != "secret" || v.Tag != "香港 SS" ||
		VirtualOf(v) != "out_ss" {
		t.Fatalf("virtual %+v", v)
	}
	if v, err := VirtualOutbound(doc, "out_v", "out_ss", nil); err != nil || len(v.Chain) != 0 {
		t.Fatalf("no hops %v %v", v, err)
	}
	// Several shadow one exit.
	doc.Outbounds = append(doc.Outbounds, v)
	if w, err := VirtualOutbound(doc, "out_w", "out_ss", []string{"out_hop"}); err != nil || w.Tag != "香港 SS" {
		t.Fatal(w, err)
	}
	off := outboundOf("out_off", "socks", "停用", model.Fields{"server": "192.0.2.2", "server_port": 1080.0})
	off.Enabled = false
	direct := outboundOf("out_direct", "direct", "直连", model.Fields{})
	doc.Outbounds = append(doc.Outbounds, off, direct)
	for _, c := range []struct {
		name, exit string
		hops       []string
		want       string
	}{
		{"exit gone", "out_gone", nil, locales.EmitRouteTargetDeleted()},
		{"exit off", "out_off", nil, locales.ModelChainHopDisabled("停用")},
		{"group exit", "out_sel", []string{"out_hop"}, locales.ModelChainHopInvalid("节点选择")},
		{"group exit without hops", "out_sel", nil, locales.ModelChainHopInvalid("节点选择")},
		{"direct exit", "out_direct", []string{"out_hop"}, locales.ModelChainHopInvalid("直连")},
		{"hop gone", "out_ss", []string{"out_gone"}, ""},
		{"hop off", "out_ss", []string{"out_off"}, locales.ModelChainHopDisabled("停用")},
		{"hop is the exit", "out_ss", []string{"out_ss"}, locales.ModelChainSelf()},
	} {
		_, err := VirtualOutbound(doc, "out_x", c.exit, c.hops)
		if err == nil || c.want != "" && err.Error() != c.want {
			t.Errorf("%s: %v", c.name, err)
		}
	}
}

// The chain editor draws in Kiko's theme, in traffic order: where traffic
// starts, the hops, "+ Add", then the exit.
func TestChainEditor(t *testing.T) {
	doc, _ := virtualDoc(t)
	// Another node, for "+ Add" to offer.
	doc.Outbounds = append(doc.Outbounds, outboundOf("out_more", "socks", "备用中转", model.Fields{"server": "192.0.2.3", "server_port": 1080.0}))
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
	start, hop, add, end := strings.Index(texts, "This Mac"), strings.Index(texts, "上海中转"), strings.Index(texts, "＋ 添加"), strings.LastIndex(texts, "香港 SS")
	if start < 0 || hop < start || add < hop || end < add || !tt.HasText(locales.FormsProxyChain()) {
		t.Fatalf("texts %q", tt.Texts())
	}
	// Under a label of the host's, without its own title.
	untitled := ui.NewTester(func(c *ui.Context) {
		ChainEditor(c, "vm-chain", doc, "out_ss", &hops, ChainEditorOptions{Start: "This Mac", NoTitle: true})
	}, 600, 300)
	untitled.Frame()
	if untitled.HasText(locales.FormsProxyChain()) || !untitled.HasText("上海中转") {
		t.Fatalf("untitled %q", untitled.Texts())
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
		if _, err := VirtualOutbound(doc, "out_v", id, []string{"out_hop"}); (err == nil) != want {
			t.Errorf("%s: VirtualOutbound %v", id, err)
		}
	}
}

// Shadows have their exit's name: no tag of their own in Kiko's checks,
// a tag of their own in the configuration, the exit's name now wherever
// Kiko shows them; several may shadow one exit.
func TestShadows(t *testing.T) {
	doc := sampleDoc()
	doc.Outbounds = append(doc.Outbounds, outboundOf("out_mega", "socks", "Mega", model.Fields{"server": "192.0.2.1", "server_port": 1080.0}))
	exit := model.FindOutboundTarget(doc, "out_ss").Outbound
	exit.Tag = "香港 01"
	for _, id := range []string{"out_v1", "out_v2"} {
		v, err := VirtualOutbound(doc, id, "out_ss", []string{"out_mega"})
		if err != nil {
			t.Fatal(err)
		}
		doc.Outbounds = append(doc.Outbounds, v)
	}
	// The user's outbounds keep their names, and may take the exit's.
	if problem := model.TagValidationError(doc, "香港 01", "out_ss"); problem != "" {
		t.Fatalf("the exit's own name: %q", problem)
	}
	if model.UniqueTag("Mega", model.AllTags(doc)) != "Mega 2" || model.UniqueTag("新节点", model.AllTags(doc)) != "新节点" {
		t.Fatal("AllTags")
	}
	r := emit.Emit(doc, emit.Options{})
	if len(r.Errors) > 0 || len(r.Warnings) > 0 || len(r.DependencyErrors) > 0 {
		t.Fatalf("problems %v %v %v", r.Errors, r.Warnings, r.DependencyErrors)
	}
	seen := map[string]bool{}
	byTag := map[string]map[string]any{}
	for _, o := range r.Config["outbounds"].([]any) {
		o := o.(map[string]any)
		tag := o["tag"].(string)
		if seen[tag] {
			t.Fatalf("tag %q twice", tag)
		}
		seen[tag], byTag[tag] = true, o
	}
	if byTag["香港 01"] == nil || byTag["香港 01"]["detour"] != nil || byTag["⇢out_v1 香港 01"]["detour"] != "Mega" || byTag["⇢out_v2 香港 01"]["detour"] != "Mega" {
		t.Fatalf("outbounds %v", byTag)
	}
	names := emit.ShadowNames(doc)
	first, _ := names.Name("⇢out_v1 香港 01")
	second, _ := names.Name("⇢out_v2 香港 01")
	if first != "香港 01" || second != "香港 01" || ShadowTag("out_v1", "香港 01") != "⇢out_v1 香港 01" {
		t.Fatalf("names %q %q", first, second)
	}
	if id, exit, ok := ShadowOf("⇢out_v1 香港 01"); !ok || id != "out_v1" || exit != "香港 01" {
		t.Fatal("ShadowOf")
	}
	// The user's tags may not start with the mark.
	if model.TagValidationError(doc, "⇢out_x 香港", "out_new") == "" || model.TagValidationError(doc, "香港 ⇢ 01", "out_new") == "" {
		t.Fatal("a user tag with the mark")
	}
	// Names from outside leave the mark out.
	if model.UniqueTag("⇢out_x 香港", model.AllTags(doc)) != "out_x 香港" {
		t.Fatal("UniqueTag")
	}
	// Renamed, the exit names its shadows at once.
	exit.Tag = "香港 02"
	// Its tag in the configuration made now names the exit's name now; a
	// record from before keeps the name it had.
	now, _ := emit.ShadowNames(doc).Name("⇢out_v1 香港 02")
	before, _ := emit.ShadowNames(doc).Name("⇢out_v1 香港 01")
	if model.TagByID(doc, "out_v1") != "香港 02" || now != "香港 02" || before != "香港 01" {
		t.Fatal("not the exit's name now")
	}
	// A rule routing to a shadow is shown by the exit's name in Kiko's
	// picker.
	value := "out_v1"
	tt := ui.NewTester(func(c *ui.Context) {
		OutboundSelect(c, "vm-outbound", doc, &value, OutboundSelectOptions{Label: "Outbound"})
	}, 400, 200)
	tt.Frame()
	if !tt.HasText("香港 02") {
		t.Fatalf("texts %q", tt.Texts())
	}
}
