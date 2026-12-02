package emit

import (
	"testing"

	"github.com/getkiko/kiko/app/mygo/internal/model"
)

// Shadows name their tags alone and in texts, the longest tag first.
func TestShadowsReplace(t *testing.T) {
	doc := model.EmptyDoc(model.PlatformLinux)
	exit := &model.Outbound{Entity: model.Entity{ID: "out_hk", Tag: "香港 01", Enabled: true}, Kind: "outbound", Type: "socks",
		Fields: model.Fields{"server": "192.0.2.1", "server_port": 1080.0}}
	doc.Outbounds = append(doc.Outbounds, exit)
	for _, id := range []string{"out_v1", "out_v2"} {
		v := &model.Outbound{Entity: model.Entity{ID: id, Tag: "香港 01", Enabled: true}, Kind: "outbound", Type: "socks",
			Fields: model.Fields{"server": "192.0.2.1", "server_port": 1080.0, model.FieldVirtualOf: "out_hk"}}
		model.SetHidden(v, "kikospace")
		doc.Outbounds = append(doc.Outbounds, v)
	}
	s := ShadowNames(doc)
	if s.Len() != 2 {
		t.Fatalf("len %d", s.Len())
	}
	if name, ok := s.Name("shadow 香港 01 2"); !ok || name != "香港 01" {
		t.Fatalf("name %q", name)
	}
	if got := s.Replace("inbound=[vm-a] => route(shadow 香港 01 2) · outbound/socks[shadow 香港 01]"); got != "inbound=[vm-a] => route(香港 01) · outbound/socks[香港 01]" {
		t.Fatalf("replace %q", got)
	}
	if got := s.Replace("香港 01 → 直连"); got != "香港 01 → 直连" {
		t.Fatalf("plain %q", got)
	}
	if (Shadows{}).Replace("shadow x") != "shadow x" {
		t.Fatal("empty")
	}
}
