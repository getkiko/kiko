package plugin

import (
	"testing"

	"github.com/egoist/mygo/ui"
	"github.com/getkiko/kiko/app/mygo/internal/kit"
	"github.com/getkiko/kiko/app/mygo/internal/model"
)

type fake struct{ id string }

func (f fake) ID() string                                  { return f.id }
func (fake) Name() string                                  { return "Fake" }
func (fake) Icon() kit.Symbol                              { return kit.SymGlobe }
func (fake) Start(Host) error                              { return nil }
func (fake) Stop()                                         {}
func (fake) View(*ui.Context)                              {}
func (fake) Open(any)                                      {}
func (fake) Outbound(*model.Outbound) (OutboundInfo, bool) { return OutboundInfo{}, false }

func TestRegistryAndOf(t *testing.T) {
	Register(fake{"zeta"})
	Register(fake{"alpha"})
	all := All()
	if len(all) != 2 || all[0].ID() != "alpha" || all[1].ID() != "zeta" {
		t.Fatalf("All = %v", all)
	}
	o := &model.Outbound{Fields: model.Fields{FieldPlugin: "alpha", FieldRef: "r1"}}
	p, ref, ok := Of(o)
	if !ok || p.ID() != "alpha" || ref != "r1" {
		t.Fatalf("Of = %v %q %v", p, ref, ok)
	}
	for _, o := range []*model.Outbound{nil, {}, {Fields: model.Fields{FieldPlugin: "missing"}}} {
		if _, _, ok := Of(o); ok {
			t.Fatalf("Of(%v) found a plugin", o)
		}
	}
	in := &model.Inbound{Fields: MarkFields(nil, "alpha", "socks1")}
	if p, ref, ok := OfInbound(in); !ok || p.ID() != "alpha" || ref != "socks1" {
		t.Fatalf("OfInbound = %v %q %v", p, ref, ok)
	}
	rule := &model.RouteRule{}
	MarkRule(rule, "zeta", "r2")
	if p, ref, ok := OfRule(rule); !ok || p.ID() != "zeta" || ref != "r2" {
		t.Fatalf("OfRule = %v %q %v", p, ref, ok)
	}
	for _, r := range []*model.RouteRule{nil, {}, {Meta: map[string]string{FieldPlugin: "missing"}}} {
		if _, _, ok := OfRule(r); ok {
			t.Fatalf("OfRule(%v) found a plugin", r)
		}
	}
	if _, _, ok := OfInbound(nil); ok {
		t.Fatal("OfInbound(nil) found a plugin")
	}
	defer func() {
		if recover() == nil {
			t.Fatal("registering twice did not panic")
		}
	}()
	Register(fake{"alpha"})
}

// keeper is a plugin keeping only the rules of reference "mine".
type keeper struct{ fake }

func (keeper) Rule(r *model.RouteRule) bool { return r.Meta[FieldRef] == "mine" }

// TestKeptRule runs after TestRegistryAndOf, which counts the plugins.
func TestKeptRule(t *testing.T) {
	Register(keeper{fake{"keeper"}})
	mine, theirs := &model.RouteRule{}, &model.RouteRule{}
	MarkRule(mine, "keeper", "mine")
	MarkRule(theirs, "keeper", "theirs")
	if p, ref, ok := KeptRule(mine); !ok || p.ID() != "keeper" || ref != "mine" {
		t.Fatalf("KeptRule(mine) = %v %q %v", p, ref, ok)
	}
	if _, _, ok := KeptRule(theirs); ok {
		t.Fatal("KeptRule kept another install's rule")
	}
	if _, _, ok := KeptRule(nil); ok {
		t.Fatal("KeptRule(nil) found a plugin")
	}
}
