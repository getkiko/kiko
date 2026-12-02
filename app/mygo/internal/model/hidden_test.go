package model

import "testing"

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
