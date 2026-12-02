package proxyui

import (
	"encoding/json"
	"errors"
	"reflect"
	"slices"
	"testing"

	"github.com/egoist/mygo/ui"
	"github.com/getkiko/kiko/app/mygo/internal/emit"
	"github.com/getkiko/kiko/app/mygo/internal/kit"
	"github.com/getkiko/kiko/app/mygo/internal/model"
	"github.com/getkiko/kiko/app/mygo/pkg/subscription"
)

// shareLinks are a node of each type the share links carry.
var shareLinks = map[string]string{
	"vless":       "vless://00000000-0000-0000-0000-000000000000@v.example:443?security=tls&sni=v.example&type=ws&path=%2Fws#V",
	"trojan":      "trojan://pw@t.example:443?sni=t.example&allowInsecure=1#T",
	"shadowsocks": "ss://YWVzLTI1Ni1nY206cHc=@s.example:8388#S",
	"hysteria2":   "hysteria2://pw@h.example:443?sni=h.example&obfs=salamander&obfs-password=x#H",
	"vmess":       "vmess://eyJ2IjoiMiIsInBzIjoiTSIsImFkZCI6Im0uZXhhbXBsZSIsInBvcnQiOiI0NDMiLCJpZCI6IjAwMDAwMDAwLTAwMDAtMDAwMC0wMDAwLTAwMDAwMDAwMDAwMCIsImFpZCI6IjAiLCJuZXQiOiJ0Y3AiLCJ0bHMiOiJ0bHMifQ==",
	"tuic":        "tuic://00000000-0000-0000-0000-000000000000:pw@u.example:443?sni=u.example&congestion_control=bbr#U",
}

// linkDoc is a library holding a node of each share link, by type.
func linkDoc(t *testing.T) (*Doc, map[string]string) {
	t.Helper()
	doc := NewDoc("linux")
	ids := map[string]string{}
	for typ, link := range shareLinks {
		result := subscription.ParseSubscription(link)
		if len(result.Nodes) != 1 || result.Nodes[0].Type != typ {
			t.Fatalf("%s: parsed %+v", typ, result)
		}
		o := importedOutbounds(doc, result.Nodes)[0]
		doc.Outbounds = append(doc.Outbounds, o)
		ids[typ] = o.ID
	}
	return doc, ids
}

// SingBox writes each outbound as Kiko's configuration does, without a
// detour, in the order asked.
func TestSingBoxMatchesEmit(t *testing.T) {
	doc, ids := linkDoc(t)
	config := emit.Emit(doc, emit.Options{}).Config
	byTag := map[string]any{}
	for _, item := range config["outbounds"].([]any) {
		o := item.(map[string]any)
		byTag[o["tag"].(string)] = o
	}
	var order []string
	for typ := range shareLinks {
		order = append(order, ids[typ])
	}
	slices.Sort(order)
	got, err := SingBox(doc, order)
	if err != nil {
		t.Fatal(err)
	}
	for i, id := range order {
		var o *Outbound
		for _, x := range doc.Outbounds {
			if x.ID == id {
				o = x
			}
		}
		want := byTag[o.Tag]
		if !reflect.DeepEqual(got[i], want) {
			t.Errorf("%s: got %v, want %v", o.Type, got[i], want)
		}
		if got[i]["type"] != o.Type || got[i]["server"] == nil {
			t.Errorf("%s: %v", o.Type, got[i])
		}
	}
}

// TLS kept inline on a node is written in its tls object.
func TestSingBoxInlineTLS(t *testing.T) {
	doc := NewDoc("linux")
	o := model.MakeOutbound("trojan", "T")
	for k, v := range map[string]any{"server": "t.example", "server_port": 443.0, "password": "pw",
		"tls.enabled": true, "tls.server_name": "sni.example", "tls.insecure": true, "tls.alpn": []any{"h2"}} {
		o.Fields[k] = v
	}
	o.Chain = []string{"gone"}
	doc.Outbounds = append(doc.Outbounds, o)
	got, err := SingBox(doc, []string{o.ID})
	if err != nil {
		t.Fatal(err)
	}
	tls, _ := got[0]["tls"].(map[string]any)
	if tls["enabled"] != true || tls["server_name"] != "sni.example" || tls["insecure"] != true || !reflect.DeepEqual(tls["alpn"], []any{"h2"}) {
		t.Errorf("tls %v", got[0])
	}
	if _, ok := got[0]["detour"]; ok {
		t.Errorf("detour %v", got[0]["detour"])
	}
}

// An outbound turned off, of a subscription turned off, or gone is not
// found.
func TestSingBoxNotFound(t *testing.T) {
	doc, ids := linkDoc(t)
	doc.Subscriptions = []*Subscription{{ID: "s", Tag: "S"}}
	for _, o := range doc.Outbounds {
		switch o.ID {
		case ids["vless"]:
			o.Enabled = false
		case ids["trojan"]:
			o.SubID = "s"
		}
	}
	for _, id := range []string{ids["vless"], ids["trojan"], "gone"} {
		if _, err := SingBox(doc, []string{ids["vmess"], id}); !errors.Is(err, ErrNotFound) {
			t.Errorf("%s: %v", id, err)
		}
	}
}

// Encode keeps the library alone, which Decode reads back.
func TestEncodeDecode(t *testing.T) {
	doc, _ := linkDoc(t)
	doc.Subscriptions = []*Subscription{{ID: "s", Tag: "S", URL: "https://sub.example", Enabled: true, Traffic: &model.Traffic{Total: 3}}}
	doc.OutboundOrder = []string{"sub:s"}
	doc.Route.Final = model.Some("x")
	data, err := Encode(doc)
	if err != nil {
		t.Fatal(err)
	}
	var keys map[string]any
	_ = json.Unmarshal(data, &keys)
	for k := range keys {
		if !slices.Contains([]string{"version", "platform", "outbounds", "subscriptions", "outboundOrder"}, k) {
			t.Errorf("encoded %q", k)
		}
	}
	back, err := Decode(data)
	if err != nil {
		t.Fatal(err)
	}
	if back.Platform != "linux" || len(back.Outbounds) != len(doc.Outbounds) || back.Subscriptions[0].Traffic.Total != 3 ||
		!slices.Equal(back.OutboundOrder, doc.OutboundOrder) || back.Route.Final.Valid() {
		t.Errorf("decoded %+v", back)
	}
	again, _ := Encode(back)
	if string(again) != string(data) {
		t.Error("encoding changed after a round trip")
	}
	if _, err := Decode([]byte(`{"version":2}`)); err == nil {
		t.Error("version 2 read")
	}
	if _, err := Decode([]byte(`{`)); err == nil {
		t.Error("broken JSON read")
	}
}

// Apply changes a copy, keeps the platform and refuses a dependency
// cycle.
func TestApply(t *testing.T) {
	doc, ids := linkDoc(t)
	next, err := Apply(doc, func(d *Doc) {
		d.Platform = "windows"
		d.Outbounds[0].Tag = "renamed"
	})
	if err != nil || next.Platform != "linux" || next.Outbounds[0].Tag != "renamed" || doc.Outbounds[0].Tag == "renamed" {
		t.Fatalf("next %+v, %v", next, err)
	}
	_, err = Apply(doc, func(d *Doc) {
		for _, o := range d.Outbounds {
			switch o.ID {
			case ids["vless"]:
				o.Chain = []string{ids["trojan"]}
			case ids["trojan"]:
				o.Chain = []string{ids["vless"]}
			}
		}
	})
	if !errors.Is(err, ErrDependencies) {
		t.Errorf("cycle: %v", err)
	}
}

// ChainEditor edits a chain no outbound owns, between the ends named,
// up to Max hops.
func TestChainEditor(t *testing.T) {
	doc, ids := linkDoc(t)
	chain := []string{ids["vless"]}
	tt := ui.NewTester(func(c *ui.Context) {
		kit.Apply(c)
		ChainEditor(c, "chain", doc, &chain, ChainOptions{Start: "本机", End: "互联网", Max: 1})
	}, 640, 200)
	// In traffic order: this device, the hops, then where traffic goes.
	inOrder := func(texts ...string) bool {
		last := -1
		for _, text := range texts {
			i := slices.Index(tt.Texts(), text)
			if i <= last {
				return false
			}
			last = i
		}
		return true
	}
	if !inOrder("本机", "V", "互联网") {
		t.Errorf("order in %q", tt.Texts())
	}
	if tt.HasText("＋ 添加") {
		t.Error("add offered at Max")
	}
	if err := tt.Click("移除 V"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if len(chain) != 0 || !inOrder("本机", "＋ 添加", "互联网") {
		t.Errorf("chain %v, texts %q", chain, tt.Texts())
	}
}
