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
	defer func() {
		if recover() == nil {
			t.Fatal("registering twice did not panic")
		}
	}()
	Register(fake{"alpha"})
}
