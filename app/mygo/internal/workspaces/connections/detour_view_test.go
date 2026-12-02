package connections

import (
	"encoding/json"
	"image/png"
	"net/http"
	"os"
	"strings"
	"testing"

	"github.com/getkiko/kiko/app/mygo/internal/api"
	"github.com/getkiko/kiko/app/mygo/internal/model"
	"github.com/getkiko/kiko/app/mygo/internal/testkit"
)

// A connection whose outbound dials through a detour shows the whole path
// in traffic order, from this device outward, in its row and in the
// inspector, with each hop's role.
func TestConnectionShowsDetourPath(t *testing.T) {
	h, _ := newSourceHarness(t, 1440, 820, func(srv *testkit.Server) {
		srv.Route("GET", "/config/applied", func(w http.ResponseWriter, r *http.Request) {
			testkit.JSON(map[string]any{"outbounds": []any{
				map[string]any{"tag": "马来西亚服务器", "type": "vless", "detour": "香港 01"},
				map[string]any{"tag": "香港 01", "type": "shadowsocks"},
			}})(w, r)
		})
	})
	h.conns.mu.Lock()
	h.conns.rows[0].Outbound = "马来西亚服务器"
	h.conns.rows[0].ChainList = []string{"自选", "马来西亚服务器"}
	h.conns.mu.Unlock()
	running := api.Runtime{State: "running", DesiredRunning: true, StartedAt: "t1"}
	h.srv.SetRuntime(running)
	h.srv.Emit("runtime", running)
	tt := h.tt
	testkit.UntilText(t, tt, "香港 01 → 马来西亚服务器 → 自选")

	h.click(t, "mtalk.google.com")
	testkit.UntilText(t, tt, "香港 01（前置代理） → 马来西亚服务器 → 自选（策略组）")
	if dir := os.Getenv("CONSOLE_PREVIEW_DIR"); dir != "" {
		f, err := os.Create(dir + "/connections-detour.png")
		if err != nil {
			t.Fatal(err)
		}
		defer f.Close()
		_ = png.Encode(f, tt.Image())
	}
}

// A virtual machine's shadow of an exit shows by the exit's name
// everywhere: the path, the outbound and the rule.
func TestShadowShowsExit(t *testing.T) {
	h, s := newSourceHarness(t, 1440, 820, func(srv *testkit.Server) {
		srv.Route("GET", "/config/applied", func(w http.ResponseWriter, r *http.Request) {
			testkit.JSON(map[string]any{"outbounds": []any{
				map[string]any{"tag": "香港 01", "type": "shadowsocks"},
				map[string]any{"tag": "Mega", "type": "socks"},
				map[string]any{"tag": "shadow 香港 01", "type": "shadowsocks", "detour": "Mega"},
			}})(w, r)
		})
	})
	doc := sourceDoc()
	exit := &model.Outbound{Entity: model.Entity{ID: "out_hk", Tag: "香港 01", Enabled: true}, Kind: "outbound", Type: "shadowsocks", Fields: model.Fields{}}
	mega := &model.Outbound{Entity: model.Entity{ID: "out_mega", Tag: "Mega", Enabled: true}, Kind: "outbound", Type: "socks", Fields: model.Fields{}}
	shadow := &model.Outbound{Entity: model.Entity{ID: "out_v", Tag: "香港 01", Enabled: true}, Kind: "outbound", Type: "shadowsocks",
		Fields: model.Fields{model.FieldVirtualOf: "out_hk"}, Chain: []string{"out_mega"}}
	model.SetHidden(shadow, "kikospace")
	doc.Outbounds = append(doc.Outbounds, exit, mega, shadow)
	raw, _ := json.Marshal(doc)
	h.srv.SetStore(api.ServerStore{Revision: 2, Doc: raw, Profiles: json.RawMessage("[]")})
	s.Load()
	testkit.Until(t, h.tt, func() bool { return s.Loaded && len(s.Doc().Outbounds) == len(doc.Outbounds) })
	h.conns.mu.Lock()
	h.conns.rows[0].Outbound = "shadow 香港 01"
	h.conns.rows[0].OutboundType = "shadowsocks"
	h.conns.rows[0].ChainList = []string{"shadow 香港 01"}
	h.conns.rows[0].Rule = "inbound=[vm-a] => route(shadow 香港 01)"
	h.conns.mu.Unlock()
	running := api.Runtime{State: "running", DesiredRunning: true, StartedAt: "t1"}
	h.srv.SetRuntime(running)
	h.srv.Emit("runtime", running)
	tt := h.tt
	testkit.UntilText(t, tt, "Mega → 香港 01")

	h.click(t, "mtalk.google.com")
	testkit.UntilText(t, tt, "Mega（前置代理） → 香港 01")
	if !tt.HasText("香港 01 · shadowsocks") || !strings.Contains(strings.Join(tt.Texts(), "|"), "route(香港 01)") {
		t.Fatalf("outbound or rule %q", tt.Texts())
	}
	for _, text := range tt.Texts() {
		if strings.Contains(text, "shadow ") {
			t.Fatalf("a shadow's tag shows: %q", text)
		}
	}
	// Nor in what the page exports or copies.
	h.conns.mu.Lock()
	row := rowOf(h.conns.rows[0])
	h.conns.mu.Unlock()
	csv := h.w.conn.tags.shadows.replace(string(connectionsCSV([]*Row{row}, []Column{colRule, colOutbound})))
	exported := h.w.conn.tags.shadows.replace(string(connectionsJSON([]*Row{row})))
	if strings.Contains(csv+exported, "shadow ") || !strings.Contains(csv, "香港 01") {
		t.Fatalf("exported %q %q", csv, exported)
	}
}
