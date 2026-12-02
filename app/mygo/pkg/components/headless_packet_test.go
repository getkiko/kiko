package components

import (
	"encoding/json"
	"slices"
	"testing"

	"github.com/getkiko/kiko/app/mygo/internal/emit"
	"github.com/getkiko/kiko/app/mygo/internal/model"
	"github.com/getkiko/kiko/app/mygo/pkg/schema"
)

// A packet inbound is emitted as the core takes it; Kiko offers the type
// to apps alone, not in its own Inbounds section.
func TestPacketInbound(t *testing.T) {
	doc := sampleDoc()
	in := NewPacketInbound(doc, "in_pkt", "mixed-in", "/Users/me/VMs/a/kiko.sock", 0)
	if in.Tag != "mixed-in 2" || in.Type != "packet" || in.ID != "in_pkt" {
		t.Fatalf("inbound %+v", in)
	}
	doc.Inbounds = append(doc.Inbounds, in)
	r := emit.Emit(doc, emit.Options{})
	if len(r.Errors) > 0 {
		t.Fatal(r.Errors)
	}
	var got any
	for _, x := range r.Config["inbounds"].([]any) {
		if x.(map[string]any)["tag"] == "mixed-in 2" {
			got = x
		}
	}
	raw, _ := json.Marshal(got)
	if string(raw) != `{"listen":"/Users/me/VMs/a/kiko.sock","mtu":1500,"tag":"mixed-in 2","type":"packet"}` {
		t.Fatalf("emitted %s", raw)
	}
	big := NewPacketInbound(doc, "in_big", "vm", "/tmp/b.sock", 9000)
	if big.Fields["mtu"] != 9000.0 || schema.TypeLabel["packet"] == "" {
		t.Fatalf("mtu %v", big.Fields)
	}
	if slices.Contains(model.InboundTypes, "packet") {
		t.Fatal("offered in Kiko's Inbounds section")
	}
	// A rule of the inbound routes its flows, as any inbound's.
	rule := NewInboundRule(doc, NewRouteRuleID(), "vm", in.ID)
	SetRuleTarget(rule, RejectTarget)
	doc.Route.Rules = append(doc.Route.Rules, rule)
	if r := emit.Emit(doc, emit.Options{}); len(r.Errors) > 0 {
		t.Fatal(r.Errors)
	}
}
