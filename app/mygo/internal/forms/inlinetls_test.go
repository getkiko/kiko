package forms

import (
	"slices"
	"testing"

	"github.com/egoist/mygo/ui"
	"github.com/getkiko/kiko/app/mygo/internal/kit"
	"github.com/getkiko/kiko/app/mygo/internal/model"
	"github.com/getkiko/kiko/app/mygo/locales"
	"github.com/getkiko/kiko/app/mygo/pkg/schema"
)

// An InlineTLS form shows a node's TLS fields as its own, and no dialer
// fields, references or library selects.
func TestInlineTLSForm(t *testing.T) {
	table := schema.Fields(schema.KindOutbound, "trojan")
	values := map[string]any{"server": "a.example", "server_port": 443.0, "password": "p", "tls.enabled": true, "tls.server_name": "a.example"}
	doc := model.EmptyDoc("linux")
	var result Result
	view := func(c *ui.Context) {
		kit.Apply(c)
		ui.Scroll(c).Fill().Padding(16).Children(func() {
			result = Form(c, "form", table, values, Context{Doc: doc, InlineTLS: true,
				OnNetworkRefs: func(model.NetworkConfigRefs) { t.Error("library references offered") }})
		})
	}
	tt := ui.NewTester(view, 600, 2400)
	if !tt.HasText("TLS") {
		t.Fatalf("no TLS group: %q", tt.Texts())
	}
	// The TLS group opens, as it has values.
	for _, text := range []string{"SNI", "跳过证书校验"} {
		if !tt.HasText(text) {
			t.Errorf("missing %q in %q", text, tt.Texts())
		}
	}
	for _, text := range []string{"服务器域名解析", "通用网络设置", "高级 TLS 设置", "拨号", locales.FormsConnResolveSettings()} {
		if tt.HasText(text) {
			t.Errorf("%q shown", text)
		}
	}
	if !result.Valid || len(result.Errors) > 0 {
		t.Errorf("result %+v", result)
	}
	fields := InlineTLSFields(table)
	keys := make([]string, len(fields))
	for i, f := range fields {
		keys[i] = f.Key
	}
	for _, key := range []string{"tls.server_name", "tls.insecure", "tls.alpn"} {
		if !slices.Contains(keys, key) {
			t.Errorf("InlineTLSFields drops %s", key)
		}
	}
	for _, key := range []string{"detour", "domain_resolver", "bind_interface", "connect_timeout", "tcp_fast_open"} {
		if slices.Contains(keys, key) {
			t.Errorf("InlineTLSFields keeps %s", key)
		}
	}
}

// ChainEditorWith names the chain's ends as told and stops offering hops
// at Max.
func TestChainEditorWith(t *testing.T) {
	doc := model.EmptyDoc("linux")
	for _, id := range []string{"a", "b"} {
		doc.Outbounds = append(doc.Outbounds, &model.Outbound{Entity: model.Entity{ID: id, Tag: "节点 " + id, Enabled: true}, Kind: "outbound",
			Type: "trojan", Fields: model.Fields{"server": id + ".example", "server_port": 443.0, "password": "p"}})
	}
	chain := []string{"a"}
	max := 2
	view := func(c *ui.Context) {
		kit.Apply(c)
		ChainEditorWith(c, "chain", doc, &chain, nil, ChainOptions{Start: "本机", End: "互联网", Max: max})
	}
	tt := ui.NewTester(view, 600, 300)
	for _, text := range []string{"本机", "节点 a", "互联网"} {
		if !tt.HasText(text) {
			t.Errorf("missing %q in %q", text, tt.Texts())
		}
	}
	add := len(ChainCandidates(doc, nil, chain)) > 0
	if !add {
		t.Fatal("no candidate for the second hop")
	}
	addShown := tt.HasText(chainAddPrompt())
	chain = []string{"a", "b"}
	tt.Frame()
	if tt.HasText(chainAddPrompt()) {
		t.Error("add offered past Max")
	}
	if !addShown {
		t.Errorf("add not offered under Max: %q", tt.Texts())
	}
}
