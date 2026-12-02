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
	tags := EmittedTags(doc).Outbounds
	if tags["out_v1"] != "⇢out_v1 香港 01" || tags["out_v2"] != "⇢out_v2 香港 01" || tags["out_hk"] != "香港 01" {
		t.Fatalf("tags %v", tags)
	}
	if name, ok := s.Name("⇢out_v2 香港 01"); !ok || name != "香港 01" {
		t.Fatalf("name %q", name)
	}
	if got := s.Replace("inbound=[vm-a] => route(⇢out_v2 香港 01) · outbound/socks[⇢out_v1 香港 01]"); got != "inbound=[vm-a] => route(香港 01) · outbound/socks[香港 01]" {
		t.Fatalf("replace %q", got)
	}
	// A record made before the shadow changed exits keeps the exit it
	// took; the tag the document gives it now shows the exit's name now.
	if name, _ := s.Name("⇢out_v1 日本 01"); name != "日本 01" {
		t.Fatalf("switched %q", name)
	}
	// A shadow since deleted shows by the exit its tag holds, & < > " \
	// and all; a tag that only looks like one is no shadow's.
	if name, ok := s.Name(`⇢out_gone A&B <"x"> \ y`); !ok || name != `A&B <"x"> \ y` {
		t.Fatalf("gone %q", name)
	}
	for _, tag := range []string{"⇢ 香港", "香港 01 ⇢", "shadow 香港 01", "香港 01"} {
		if _, ok := s.Name(tag); ok || s.Text(tag) != tag || s.Replace(tag) != tag {
			t.Errorf("%q taken for a shadow's", tag)
		}
	}
}
