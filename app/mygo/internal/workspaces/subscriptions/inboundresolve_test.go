package subscriptions

import (
	"testing"
	"time"

	"github.com/getkiko/kiko/app/mygo/internal/model"
	"github.com/getkiko/kiko/app/mygo/internal/testkit"
)

func resolveDoc() *model.Doc {
	doc := inboundsDoc()
	socks := model.MakeInbound("socks", "socks-in", "linux", false)
	socks.ID, socks.Fields["listen_port"] = "in_socks", float64(7100)
	tun := model.MakeInbound("tun", "tun-in", "linux", false)
	tun.ID = "in_tun"
	doc.Inbounds = append(doc.Inbounds, socks, tun)
	return doc
}

// The SOCKS, HTTP and mixed inbounds' editor turns on "Resolve domains
// first", which shows the strategy and DNS server and saves into the
// inbound's fields; turning it off forgets them. Other inbounds lack it.
func TestInboundResolveToggle(t *testing.T) {
	f := newFixture(t, resolveDoc())
	f.tt.SetSize(1280, 1400)
	testkit.UntilText(t, f.tt, "socks-in")
	f.w.inbounds.editor.openEdit(f.store.Doc(), "in_socks")
	f.tt.Frame()
	const label = "先解析域名，始终以 IP 连接"
	// toggle presses the switch at the end of the option's row, below its
	// name and hint, inside the 600-wide dialog.
	toggle := func() {
		t.Helper()
		name, ok := f.tt.Find(label)
		hint, ok2 := f.tt.Find("客户端请求的域名先由 Kiko 的 DNS 解析再路由，出站始终收到 IP 地址。未在下方指定服务器时，由 DNS 规则（包括其中的入站条件）决定用哪个服务器解析。解析失败时连接会被拒绝。")
		if !ok || !ok2 {
			t.Fatalf("no option: %q", f.tt.Texts())
		}
		f.tt.ClickAt(1280/2+300-44, (name.Y+hint.Y+hint.H)/2)
		f.tt.Frame()
	}
	if !f.tt.HasText(label) || f.tt.HasText("地址类型") {
		t.Fatalf("option or its settings wrong: %q", f.tt.Texts())
	}
	toggle()
	for _, text := range []string{"地址类型", "DNS 服务器", "默认（由 DNS 规则决定）", "解析失败时连接会被拒绝"} {
		if !f.tt.HasText(text) {
			t.Fatalf("no %q once on: %q", text, f.tt.Texts())
		}
	}
	// The switch eases into place before the preview.
	f.tt.Advance(time.Second)
	f.tt.Frame()
	f.save("inbound-resolve-light.png")
	f.click("保存")
	doc := f.saved(func(doc *model.Doc) bool {
		return model.InboundResolves(inboundByID(doc, "in_socks"))
	})
	if in := inboundByID(doc, "in_socks"); in.Fields[model.InboundResolveStrategyKey] != nil || in.Fields[model.InboundResolveServerKey] != nil {
		t.Fatalf("fields %v", in.Fields)
	}

	f.w.inbounds.editor.openEdit(f.store.Doc(), "in_socks")
	f.tt.Frame()
	toggle()
	if f.tt.HasText("地址类型") {
		t.Fatal("settings shown once off")
	}
	f.click("保存")
	f.saved(func(doc *model.Doc) bool { return !model.InboundResolves(inboundByID(doc, "in_socks")) })

	f.w.inbounds.editor.openEdit(f.store.Doc(), "in_tun")
	f.tt.Frame()
	if f.tt.HasText(label) {
		t.Fatal("a TUN inbound offers resolving domains first")
	}
	f.w.inbounds.editor.close()
}

func inboundByID(doc *model.Doc, id string) *model.Inbound {
	for _, in := range doc.Inbounds {
		if in.ID == id {
			return in
		}
	}
	return nil
}
