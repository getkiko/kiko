package proxyui

import (
	"testing"

	"github.com/egoist/mygo/ui"
	"github.com/getkiko/kiko/app/mygo/internal/kit"
)

// With OnePlatform the outbound editor shows no section of another
// platform's fields; without it, Kiko's form shows them all.
func TestOutboundEditorOnePlatform(t *testing.T) {
	const linux = "Linux 专有配置"
	for _, tc := range []struct {
		platform string
		one      bool
		shown    bool
	}{
		{"darwin", false, true},
		{"darwin", true, false},
		{"linux", true, false},
	} {
		doc := libraryDoc()
		doc.Platform = tc.platform
		o := spaceOptions
		o.OnePlatform = tc.one
		x := newHarness(t, doc, o)
		x.click("编辑 香港 01")
		if !x.tt.HasText("SNI") {
			t.Fatalf("editor %q", x.tt.Texts())
		}
		if got := x.tt.HasText(linux); got != tc.shown {
			t.Errorf("%s, OnePlatform %v: %q shown %v", tc.platform, tc.one, linux, got)
		}
		x.click("保存")
		if x.e.Open() {
			t.Errorf("%s, OnePlatform %v: not saved: %q", tc.platform, tc.one, x.h.toasts)
		}
	}
}

// NoTitle leaves out the chain's title.
func TestChainEditorNoTitle(t *testing.T) {
	doc, ids := linkDoc(t)
	chain := []string{ids["vless"]}
	for _, noTitle := range []bool{false, true} {
		tt := ui.NewTester(func(c *ui.Context) {
			kit.Apply(c)
			ChainEditor(c, "chain", doc, &chain, ChainOptions{Start: "本机", End: "互联网", NoTitle: noTitle})
		}, 640, 200)
		if got := tt.HasText("代理链"); got == noTitle {
			t.Errorf("NoTitle %v: title shown %v in %q", noTitle, got, tt.Texts())
		}
	}
}

// SetInsets keeps the dialogs clear of the app's title bar and sidebar.
func TestDialogInsets(t *testing.T) {
	const top, left = 52, 201
	defer SetInsets(Insets{})
	for _, in := range []Insets{{}, {Top: top, Bottom: 8, Left: left}} {
		SetInsets(in)
		x := newHarness(t, libraryDoc(), spaceOptions)
		x.click("编辑 香港 01")
		b, ok := x.tt.Find("编辑出站 · 香港 01")
		if !ok {
			t.Fatalf("no dialog in %q", x.tt.Texts())
		}
		if b.Y < 16+in.Top || b.X < 16+in.Left || b.Y+b.H > 900-16-in.Bottom {
			t.Errorf("insets %+v: dialog at %+v", in, b)
		}
		if in.Top == 0 && b.Y >= top {
			t.Errorf("no insets: dialog at %+v, not at the window's top", b)
		}
	}
}

// PopoversShown grows with each build while a popover is open (the add
// menu, a card's more menu) and stands while none is.
func TestPopoversShown(t *testing.T) {
	x := newHarness(t, libraryDoc(), spaceOptions)
	x.tt.Frame()
	n := PopoversShown()
	x.tt.Frame()
	if PopoversShown() != n {
		t.Fatalf("grew without a popover: %d, then %d", n, PopoversShown())
	}
	for _, open := range []func(){func() { x.click("添加出站") }, func() { x.more("编辑 香港 01") }} {
		open()
		n = PopoversShown()
		x.tt.Frame()
		if PopoversShown() <= n {
			t.Errorf("did not grow with a popover open: %d, then %d; texts %q", n, PopoversShown(), x.tt.Texts())
		}
		x.tt.Key(0, ui.KeyEscape)
		x.tt.Frame()
		x.tt.Frame()
		n = PopoversShown()
		x.tt.Frame()
		if PopoversShown() != n {
			t.Errorf("grew once closed: %d, then %d", n, PopoversShown())
		}
	}
}
