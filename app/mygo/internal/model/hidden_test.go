package model

import (
	"slices"
	"testing"
)

// A hidden outbound's problems put no warning on the Components page.
func TestHiddenTabWarnings(t *testing.T) {
	doc := EmptyDoc(PlatformLinux)
	o := &Outbound{Entity: Entity{ID: "out_v", Tag: "vm", Enabled: true}, Kind: "outbound", Type: "socks",
		Fields: Fields{"server": "192.0.2.1", "server_port": 1080.0}, Chain: []string{"out_gone"}}
	doc.Outbounds = append(doc.Outbounds, o)
	if !TabWarnings(doc, nil)["subscriptions"] {
		t.Fatal("a broken chain marks no page")
	}
	SetHidden(o, "kikospace")
	if TabWarnings(doc, nil)["subscriptions"] {
		t.Fatal("a hidden outbound marks Components")
	}
	if SetHidden(o, ""); IsHidden(o) || o.Fields[FieldHidden] != nil {
		t.Fatal("still hidden")
	}
}

// A shadow shows by its exit's tag now, its own when the exit is gone,
// and takes no tag from the user's outbounds.
func TestShadowName(t *testing.T) {
	doc := EmptyDoc(PlatformLinux)
	exit := &Outbound{Entity: Entity{ID: "out_hk", Tag: "香港 01", Enabled: true}, Kind: "outbound", Type: "socks", Fields: Fields{}}
	v := &Outbound{Entity: Entity{ID: "out_v", Tag: "香港 01", Enabled: true}, Kind: "outbound", Type: "socks", Fields: Fields{FieldVirtualOf: "out_hk"}}
	SetHidden(v, "kikospace")
	doc.Outbounds = append(doc.Outbounds, exit, v)
	if !IsShadow(v) || IsShadow(exit) || TagByID(doc, "out_v") != "香港 01" {
		t.Fatal("shadow")
	}
	if TagValidationError(doc, "香港 01", "out_hk") != "" || TagValidationError(doc, "香港 01", "out_new") == "" {
		t.Fatal("validation")
	}
	exit.Tag = "香港 02"
	if TagByID(doc, "out_v") != "香港 02" || slices.Contains(AllTags(doc), "香港 01") {
		t.Fatal("not the exit's tag now")
	}
	doc.Outbounds = slices.DeleteFunc(doc.Outbounds, func(o *Outbound) bool { return o == exit })
	if TagByID(doc, "out_v") != "香港 01" {
		t.Fatal("the exit gone")
	}
}

// A shadow's tag holds its ID and its exit's tag; the cases are also the
// server's TestShadowTags.
func TestShadowCodec(t *testing.T) {
	if tag := ShadowTag("out_v1", "香港 01"); tag != "⇢out_v1 香港 01" {
		t.Fatal(tag)
	}
	if id, exit, ok := ShadowOf("⇢out_v1 香港 01"); !ok || id != "out_v1" || exit != "香港 01" {
		t.Fatal(id, exit)
	}
	for in, want := range map[string]string{
		"⇢out_v1 香港 01":                            "香港 01",
		"inbound=[vm-a] => route(⇢out_v1 香港 01)":   "inbound=[vm-a] => route(香港 01)",
		"⇢out_v1 香港 01 → ⇢out_v2 A&B <\"x\"> \\ y": "香港 01 → A&B <\"x\"> \\ y",
		"⇢ 香港":    "⇢ 香港",
		"香港 01 ⇢": "香港 01 ⇢",
		"plain":   "plain",
	} {
		if got := StripShadowMarks(in); got != want {
			t.Errorf("%q: %q, want %q", in, got, want)
		}
	}
	if _, _, ok := ShadowOf("⇢ 香港"); ok {
		t.Fatal("a lone mark")
	}
}
