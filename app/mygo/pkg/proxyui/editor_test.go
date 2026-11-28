package proxyui

import (
	"context"
	"encoding/base64"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/getkiko/kiko/app/mygo/internal/kit"
	"github.com/getkiko/kiko/app/mygo/internal/model"
)

// fakeHost keeps the library in memory: Update changes a copy, Go runs
// at once, Fetch answers with fetch.
type fakeHost struct {
	doc     *Doc
	toasts  []string
	updates int
	refuse  error
	fetch   func(url string, headers map[string]string) (FetchResult, error)
	fetched []map[string]string
	editing int
}

func (h *fakeHost) Doc() *Doc { return h.doc }

func (h *fakeHost) Update(fn func(*Doc)) error {
	if h.refuse != nil {
		return h.refuse
	}
	next := model.Clone(h.doc)
	fn(next)
	h.doc = next
	h.updates++
	return nil
}

func (h *fakeHost) Fetch(_ context.Context, url string, headers map[string]string) (FetchResult, error) {
	h.fetched = append(h.fetched, headers)
	if h.fetch == nil {
		return FetchResult{}, errors.New("offline")
	}
	return h.fetch(url, headers)
}

func (h *fakeHost) Go(work func(context.Context), done func()) {
	work(context.Background())
	done()
}

func (h *fakeHost) Toast(msg string) { h.toasts = append(h.toasts, msg) }
func (h *fakeHost) BeginEdit()       { h.editing++ }
func (h *fakeHost) EndEdit()         { h.editing-- }

// lastToast is the last toast, "" for none.
func (h *fakeHost) lastToast() string {
	if len(h.toasts) == 0 {
		return ""
	}
	return h.toasts[len(h.toasts)-1]
}

// spaceOptions are the options of an app showing a few proxy types in a
// narrow sheet.
var spaceOptions = Options{Columns: 2, Types: []string{"vless", "trojan", "shadowsocks", "hysteria2"},
	NoChains: true, NoLatency: true, NoRegions: true, NoEnable: true, InlineTLS: true}

// harness shows an Editor over a fakeHost.
type harness struct {
	t    *testing.T
	h    *fakeHost
	e    *Editor
	o    Options
	tt   *ui.Tester
	read string // the clipboard ImportClipboard reads
}

func newHarness(t *testing.T, doc *Doc, o Options) *harness {
	x := &harness{t: t, h: &fakeHost{doc: doc}, e: &Editor{}, o: o}
	x.tt = ui.NewTester(func(c *ui.Context) {
		kit.Apply(c)
		c.Root().Background(kit.T(c).Surface)
		ui.Scroll(c).Fill().Padding(16).Children(func() { x.e.View(c, x.h, x.o) })
		x.e.Overlays(c, x.h, x.o)
	}, 640, 900)
	return x
}

func (x *harness) click(label string) {
	x.t.Helper()
	if err := x.tt.Click(label); err != nil {
		x.t.Fatalf("click %q: %v; texts %q", label, err, x.tt.Texts())
	}
	x.tt.Frame()
}

// more opens the more menu of the card labeled card.
func (x *harness) more(card string) {
	x.t.Helper()
	body, ok := x.tt.Find(card)
	if !ok {
		x.t.Fatalf("no card %q in %q", card, x.tt.Texts())
	}
	x.tt.ClickAt(body.X+body.W-11-13, body.Y+11+13)
	x.tt.Frame()
}

func libraryDoc() *Doc {
	doc := NewDoc("linux")
	doc.Subscriptions = []*Subscription{{ID: "sub_a", Tag: "机场 A", URL: "https://sub.example/a", Enabled: true,
		Traffic: &model.Traffic{Upload: 1 << 30, Download: 2 << 30, Total: 100 << 30}}}
	node := outboundOf("out_node", "trojan", "A-新加坡", model.Fields{"server": "sg.example", "server_port": 443.0, "password": "p",
		"__key": "trojan|sg.example|443|p", "__subscription_name": "新加坡"})
	node.SubID = "sub_a"
	hk := outboundOf("out_hk", "trojan", "香港 01", model.Fields{"server": "hk.example", "server_port": 443.0, "password": "p",
		"tls.enabled": true, "tls.server_name": "hk.example"})
	doc.Outbounds = []*Outbound{node, hk}
	return doc
}

// The cards show what the options leave in: no latency, region, chain
// or switch, the node count as text.
func TestViewWithOptions(t *testing.T) {
	x := newHarness(t, libraryDoc(), spaceOptions)
	for _, text := range []string{"订阅", "出站", "机场 A", "3.00 GB", "/ 100 GB", "1 个节点", "香港 01", "Trojan", "hk.example:443", "＋ 添加订阅", "＋ 添加出站"} {
		if !x.tt.HasText(text) {
			t.Errorf("missing %q in %q", text, x.tt.Texts())
		}
	}
	for _, text := range []string{"测速", "🇭🇰", "· 香港", "链", "1 节点 ›", "A-新加坡"} {
		if x.tt.HasText(text) {
			t.Errorf("%q shown", text)
		}
	}
	x.more("编辑 香港 01")
	if x.tt.HasText("停用") || !x.tt.HasText("删除") {
		t.Errorf("menu %q", x.tt.Texts())
	}
}

// Kiko's options show the latency, the region and the switch.
func TestViewWithLatency(t *testing.T) {
	lat := &fakeLatency{results: map[string]LatencyResult{}}
	ms := 42.0
	lat.results["out_hk"] = LatencyResult{ID: "out_hk", MedianConnectMs: &ms, SuccessSamples: 1}
	doc := libraryDoc()
	doc.NodeRegions = &model.RegionSettings{Regions: []model.Region{{ID: "hk", Label: "香港", Flag: "🇭🇰", Pattern: "香港"}}}
	x := newHarness(t, doc, Options{Latency: lat})
	for _, text := range []string{"42 ms", "🇭🇰", "· 香港"} {
		if !x.tt.HasText(text) {
			t.Errorf("missing %q in %q", text, x.tt.Texts())
		}
	}
	x.click("测速 香港 01")
	if !slices.Equal(lat.tested, []string{"out_hk"}) {
		t.Errorf("tested %v", lat.tested)
	}
	x.more("编辑 机场 A")
	if !x.tt.HasText("停用") || !x.tt.HasText("测速") {
		t.Errorf("menu %q", x.tt.Texts())
	}
}

type fakeLatency struct {
	results map[string]LatencyResult
	tested  []string
}

func (l *fakeLatency) Result(id string) (LatencyResult, bool) { r, ok := l.results[id]; return r, ok }
func (l *fakeLatency) Testing(string) bool                    { return false }
func (l *fakeLatency) Test(ids []string)                      { l.tested = append(l.tested, ids...) }
func (l *fakeLatency) SubscriptionTesting(string) bool        { return false }
func (l *fakeLatency) TestSubscription(id string, nodes []string) {
	l.tested = append(l.tested, "sub:"+id)
}

// The add menu offers only the library's types, without groups or
// Direct.
func TestAddMenuTypes(t *testing.T) {
	x := newHarness(t, libraryDoc(), spaceOptions)
	x.click("添加出站")
	x.tt.Frame()
	for _, text := range []string{"VLESS", "Trojan", "Shadowsocks", "Hysteria2"} {
		if !x.tt.HasText(text) {
			t.Errorf("missing %q in %q", text, x.tt.Texts())
		}
	}
	for _, text := range []string{"策略组", "Direct", "VMess", "SOCKS"} {
		if x.tt.HasText(text) {
			t.Errorf("%q offered", text)
		}
	}
	x.click("VLESS")
	if !x.e.Open() || x.e.out.draft.Type != "vless" || !x.tt.HasText("添加出站 · vless") {
		t.Fatalf("editor %q", x.tt.Texts())
	}
}

// A subscription is added with a fetch through the host: its nodes of
// the library's types, its traffic, and the others counted as skipped.
func TestAddSubscription(t *testing.T) {
	x := newHarness(t, libraryDoc(), spaceOptions)
	links := "trojan://pw@b.example:443?sni=b.example#节点1\n" +
		"vmess://" + base64.StdEncoding.EncodeToString([]byte(`{"v":"2","ps":"V","add":"v.example","port":"443","id":"00000000-0000-0000-0000-000000000000","aid":"0","net":"tcp"}`)) + "\n" +
		"ss://" + base64.StdEncoding.EncodeToString([]byte("aes-256-gcm:pw")) + "@a.example:8388#节点2\n"
	x.h.fetch = func(url string, _ map[string]string) (FetchResult, error) {
		return FetchResult{Status: 200, Body: links, SubscriptionUserinfo: "upload=1024; download=1024; total=1073741824"}, nil
	}
	x.click("添加订阅")
	if !x.e.Open() || x.h.editing != 1 || x.tt.HasText("代理链") {
		t.Fatalf("editor %q", x.tt.Texts())
	}
	x.e.sub.draft.URL = "https://sub.example/b"
	x.click("更新订阅")
	if !x.tt.HasText("解析到 2 个节点，跳过 1 个不支持的协议") {
		t.Fatalf("message %q", x.tt.Texts())
	}
	if ua := x.h.fetched[0]["User-Agent"]; ua != "clash-verge/v2.5.4" {
		t.Errorf("User-Agent %q", ua)
	}
	if x.h.updates != 0 {
		t.Fatal("fetch saved before Save")
	}
	x.click("保存")
	if x.e.Open() || x.h.editing != 0 {
		t.Fatal("editor still open")
	}
	var sub *Subscription
	for _, s := range x.h.doc.Subscriptions {
		if s.Tag == "订阅 2" {
			sub = s
		}
	}
	if sub == nil || sub.Traffic == nil || sub.Traffic.Total != 1<<30 || sub.UpdatedAt == 0 {
		t.Fatalf("subscription %+v", sub)
	}
	var types []string
	for _, o := range model.SubscriptionNodes(x.h.doc, sub.ID) {
		types = append(types, o.Type)
	}
	if !slices.Equal(types, []string{"trojan", "shadowsocks"}) {
		t.Errorf("node types %v", types)
	}
}

// Updating a subscription from its card keeps its nodes' ids, matched by
// their keys, and shows a failure on the card.
func TestRefreshFromCard(t *testing.T) {
	x := newHarness(t, libraryDoc(), spaceOptions)
	links := "trojan://p@sg.example:443#新加坡\ntrojan://p@jp.example:443#日本\n"
	x.h.fetch = func(string, map[string]string) (FetchResult, error) {
		return FetchResult{Status: 200, Body: links, SubscriptionUserinfo: "upload=1; download=1; total=2"}, nil
	}
	x.click("更新 机场 A")
	nodes := model.SubscriptionNodes(x.h.doc, "sub_a")
	if len(nodes) != 2 || nodes[0].ID != "out_node" || nodes[1].Tag != "日本" {
		t.Fatalf("nodes %+v", nodes)
	}
	if x.e.Refreshing("sub_a") || !strings.Contains(x.h.lastToast(), "2") {
		t.Errorf("refreshing %v, toast %q", x.e.Refreshing("sub_a"), x.h.toasts)
	}
	x.h.fetch = func(string, map[string]string) (FetchResult, error) {
		return FetchResult{Status: 403, Body: "forbidden"}, nil
	}
	toasts := len(x.h.toasts)
	x.click("更新 机场 A")
	if len(x.h.toasts) != toasts {
		t.Errorf("a failed update toasted %q", x.h.toasts[toasts:])
	}
	if sub := model.FindSubscription(x.h.doc, "sub_a"); sub.LastError != "拉取失败（forbidden）" {
		t.Errorf("last error %q", sub.LastError)
	}
	if len(model.SubscriptionNodes(x.h.doc, "sub_a")) != 2 {
		t.Error("a failed update changed the nodes")
	}
	x.tt.Frame()
	if !x.tt.HasText("拉取失败") {
		t.Errorf("card %q", x.tt.Texts())
	}
}

// InlineTLS edits a node's TLS as its own fields, without its dialer
// fields, references or chain, and saves them on the node.
func TestOutboundEditorInlineTLS(t *testing.T) {
	x := newHarness(t, libraryDoc(), spaceOptions)
	x.click("编辑 香港 01")
	if !x.tt.HasText("编辑出站 · 香港 01") || !x.tt.HasText("SNI") {
		t.Fatalf("editor %q", x.tt.Texts())
	}
	for _, text := range []string{"服务器域名解析", "通用网络设置", "高级 TLS 设置", "代理链"} {
		if x.tt.HasText(text) {
			t.Errorf("%q shown", text)
		}
	}
	x.e.out.draft.Fields["tls.insecure"] = true
	x.click("保存")
	if x.e.Open() {
		t.Fatalf("not saved: %q", x.h.toasts)
	}
	for _, o := range x.h.doc.Outbounds {
		if o.ID == "out_hk" && (o.Fields["tls.insecure"] != true || o.Fields["tls.server_name"] != "hk.example" || len(o.NetworkConfigRefs) > 0) {
			t.Errorf("fields %v refs %v", o.Fields, o.NetworkConfigRefs)
		}
	}
}

// A new node is refused until its required fields are filled.
func TestNewOutboundNeedsFields(t *testing.T) {
	x := newHarness(t, libraryDoc(), spaceOptions)
	x.e.AddOutbound(x.h, x.o, "vless")
	x.tt.Frame()
	x.click("保存")
	if !x.e.Open() || x.h.updates != 0 || x.h.lastToast() == "" {
		t.Fatalf("saved without a server: %q", x.h.toasts)
	}
	d := x.e.out.draft
	d.Fields["server"], d.Fields["server_port"], d.Fields["uuid"] = "v.example", 443.0, "00000000-0000-0000-0000-000000000000"
	// The pointer leaves the button between the clicks, as a hand does.
	x.tt.Move(1, 1)
	x.tt.Advance(time.Second)
	x.click("保存")
	if x.e.Open() || len(x.h.doc.Outbounds) != 3 {
		t.Fatalf("not saved: %q; %q; %+v", x.h.toasts, x.tt.Texts(), x.e.out.form)
	}
}

// The clipboard import keeps the library's types: one link opens the
// editor, several are added, others are skipped.
func TestImportClipboard(t *testing.T) {
	x := newHarness(t, libraryDoc(), spaceOptions)
	x.e.ImportClipboard(x.h, x.o, shareLinks["vmess"])
	if x.h.lastToast() != "未识别到支持的出站链接" || x.e.Open() {
		t.Fatalf("vmess imported: %q", x.h.toasts)
	}
	x.e.ImportClipboard(x.h, x.o, "trojan://pw@c.example:443#C\ntrojan://pw@d.example:443#D\n"+shareLinks["vmess"])
	if len(x.h.doc.Outbounds) != 4 || x.h.lastToast() != "已导入 2 个出站，跳过 1 个" {
		t.Fatalf("outbounds %d, toast %q", len(x.h.doc.Outbounds), x.h.toasts)
	}
	x.e.ImportClipboard(x.h, x.o, "trojan://pw@e.example:443#E")
	x.tt.Frame()
	if !x.e.Open() || !x.tt.HasText("添加出站 · E") {
		t.Fatalf("editor %q", x.tt.Texts())
	}
}

// A card's Delete asks first; a refused change keeps the card and says
// why.
func TestDeleteFromCard(t *testing.T) {
	x := newHarness(t, libraryDoc(), spaceOptions)
	x.more("编辑 机场 A")
	x.click("删除订阅")
	if !x.tt.HasText("删除「机场 A」？") {
		t.Fatalf("no confirmation %q", x.tt.Texts())
	}
	x.click("删除")
	if len(x.h.doc.Subscriptions) != 0 || len(x.h.doc.Outbounds) != 1 {
		t.Fatalf("left %d subscriptions, %d outbounds", len(x.h.doc.Subscriptions), len(x.h.doc.Outbounds))
	}
	x.h.refuse = errors.New("refused")
	x.more("编辑 香港 01")
	x.click("删除")
	x.click("删除")
	if len(x.h.doc.Outbounds) != 1 || !x.tt.HasText("refused") {
		t.Errorf("outbounds %d, texts %q", len(x.h.doc.Outbounds), x.tt.Texts())
	}
}
