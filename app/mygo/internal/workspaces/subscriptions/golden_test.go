package subscriptions

import (
	"flag"
	"fmt"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/getkiko/kiko/app/mygo/internal/model"
	"github.com/getkiko/kiko/app/mygo/locales"
)

// The golden tests pin what the Components page shows and tells assistive
// technology (Texts, AccessAll with each element's box) in the states
// the page's proxy pieces have: the page, each editor open, the add menu
// and a card's menu. go test -run TestComponentsGolden -update writes
// them again. With COMPONENTS_PIXELS_DIR set, they also write each state
// as PNG, light and dark, for a pixel diff before and after a change (run
// once per MYGO_LOCALE).

var updateGolden = flag.Bool("update", false, "write the golden files again")

// goldenDoc is sampleDoc with a node dialing through a proxy chain and a
// node with TLS.
func goldenDoc() *model.Doc {
	doc := sampleDoc()
	chained := outboundOf("out_chain", "trojan", "链式节点", model.Fields{"server": "chain.example", "server_port": 443.0, "password": "p",
		"tls.enabled": true, "tls.server_name": "chain.example"})
	chained.Chain = []string{"out_ss"}
	doc.Outbounds = append(doc.Outbounds, chained)
	return doc
}

// goldenStep is a state of the page: open brings the fixture there from
// the page as it loaded.
type goldenStep struct {
	name string
	open func(f *fixture)
}

var goldenSteps = []goldenStep{
	{"page", func(f *fixture) {}},
	{"sub-editor", func(f *fixture) { f.click(locales.CommonEditTitle("机场 A")) }},
	{"sub-add", func(f *fixture) { f.click(locales.SubAddSubscription()) }},
	{"out-editor", func(f *fixture) { f.click(locales.CommonEditTitle("香港 SS")) }},
	{"out-editor-chain", func(f *fixture) { f.click(locales.CommonEditTitle("链式节点")) }},
	{"out-editor-vless", func(f *fixture) { f.click(locales.CommonEditTitle("日本 VLESS")) }},
	{"add-menu", func(f *fixture) {
		f.click(locales.SubAddOutbound())
		f.tt.Frame()
	}},
	{"out-add-trojan", func(f *fixture) {
		f.click(locales.SubAddOutbound())
		f.tt.Frame()
		f.click("Trojan")
	}},
	{"group-editor", func(f *fixture) { f.click(locales.CommonEditTitle("节点选择")) }},
	{"card-menu", func(f *fixture) {
		body, ok := f.tt.Find(locales.CommonEditTitle("日本 VLESS"))
		if !ok {
			f.t.Fatal("no card")
		}
		f.tt.ClickAt(body.X+body.W-11-13, body.Y+11+13)
		f.tt.Frame()
	}},
	{"card-delete", func(f *fixture) {
		body, ok := f.tt.Find(locales.CommonEditTitle("日本 VLESS"))
		if !ok {
			f.t.Fatal("no card")
		}
		f.tt.ClickAt(body.X+body.W-11-13, body.Y+11+13)
		f.tt.Frame()
		f.click(locales.CommonDelete())
	}},
	{"sub-delete", func(f *fixture) {
		body, ok := f.tt.Find(locales.CommonEditTitle("机场 A"))
		if !ok {
			f.t.Fatal("no card")
		}
		f.tt.ClickAt(body.X+body.W-11-13, body.Y+11+13)
		f.tt.Frame()
		f.click(locales.SubDeleteSubscription())
	}},
	{"clipboard-one", func(f *fixture) {
		f.tt.SetClipboard("vless://00000000-0000-0000-0000-000000000000@e.example:443?security=tls&sni=e.example#单个")
		f.click(locales.SubImportFromClipboard())
	}},
}

func TestComponentsGolden(t *testing.T) {
	pixels := os.Getenv("COMPONENTS_PIXELS_DIR")
	locale := os.Getenv("MYGO_LOCALE")
	for _, step := range goldenSteps {
		t.Run(step.name, func(t *testing.T) {
			f := newFixture(t, goldenDoc())
			step.open(f)
			f.tt.Frame()
			got := goldenText(f.tt)
			if pixels != "" {
				writePixels(t, f, filepath.Join(pixels, locale+"-"+step.name))
			}
			if locale != "zh-Hans" {
				return // the golden files are in the tests' language
			}
			path := filepath.Join("testdata", "golden", step.name+".txt")
			if *updateGolden {
				if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(path, []byte(got), 0o644); err != nil {
					t.Fatal(err)
				}
				return
			}
			want, err := os.ReadFile(path)
			if err != nil {
				t.Fatalf("%v (go test -run TestComponentsGolden -update writes it)", err)
			}
			if got != string(want) {
				t.Errorf("%s differs from %s:\n%s", step.name, path, lineDiff(string(want), got))
			}
		})
	}
}

// writePixels writes the frame as base-light.png and base-dark.png.
func writePixels(t *testing.T, f *fixture, base string) {
	t.Helper()
	write := func(path string) {
		out, err := os.Create(path)
		if err != nil {
			t.Fatal(err)
		}
		defer out.Close()
		if err := png.Encode(out, f.tt.Image()); err != nil {
			t.Fatal(err)
		}
	}
	write(base + "-light.png")
	f.tt.SetDark(true)
	f.tt.Advance(time.Second)
	f.tt.Frame()
	write(base + "-dark.png")
	f.tt.SetDark(false)
	f.tt.Advance(time.Second)
	f.tt.Frame()
}

// goldenText is the frame's texts, then every element assistive
// technology sees, one a line.
func goldenText(tt *ui.Tester) string {
	var b strings.Builder
	b.WriteString("# Texts\n")
	for _, s := range tt.Texts() {
		fmt.Fprintf(&b, "%q\n", s)
	}
	b.WriteString("# Access\n")
	for _, a := range tt.AccessAll() {
		fmt.Fprintf(&b, "role=%d name=%q", a.Role, a.Name)
		for _, kv := range [][2]string{{"value", a.Value}, {"desc", a.Description}, {"placeholder", a.Placeholder}, {"roledesc", a.RoleDescription}} {
			if kv[1] != "" {
				fmt.Fprintf(&b, " %s=%q", kv[0], kv[1])
			}
		}
		fmt.Fprintf(&b, " box=%.0f,%.0f,%.0f,%.0f", a.Bounds.X, a.Bounds.Y, a.Bounds.W, a.Bounds.H)
		flags := []struct {
			on   bool
			name string
		}{
			{a.Checked, "checked"}, {a.Mixed, "mixed"}, {a.Expanded, "expanded"}, {a.Selected, "selected"},
			{a.Busy, "busy"}, {a.Disabled, "disabled"}, {a.Invalid, "invalid"}, {a.Focusable, "focusable"},
			{a.Focused, "focused"}, {a.ReadOnly, "readonly"}, {a.Multiline, "multiline"}, {a.Password, "password"},
			{a.Search, "search"}, {a.Offscreen, "offscreen"}, {a.Segment, "segment"},
		}
		for _, fl := range flags {
			if fl.on {
				b.WriteString(" " + fl.name)
			}
		}
		if a.HasPopup != 0 {
			fmt.Fprintf(&b, " popup=%d", a.HasPopup)
		}
		if a.Level != 0 {
			fmt.Fprintf(&b, " level=%d", a.Level)
		}
		if a.PosInSet != 0 || a.SetSize != 0 {
			fmt.Fprintf(&b, " pos=%d/%d", a.PosInSet, a.SetSize)
		}
		b.WriteString("\n")
	}
	return b.String()
}

// lineDiff lists the lines of want and got that differ, at most 40.
func lineDiff(want, got string) string {
	w, g := strings.Split(want, "\n"), strings.Split(got, "\n")
	var b strings.Builder
	shown := 0
	for i := 0; i < max(len(w), len(g)) && shown < 40; i++ {
		var a, c string
		if i < len(w) {
			a = w[i]
		}
		if i < len(g) {
			c = g[i]
		}
		if a != c {
			fmt.Fprintf(&b, "line %d\n- %s\n+ %s\n", i+1, a, c)
			shown++
		}
	}
	return b.String()
}
