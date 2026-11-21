package store_test

import (
	"encoding/json"
	"testing"

	"github.com/getkiko/kiko/app/mygo/internal/model"
)

// What a plugin keeps carries its marks (an inbound's "__" fields, a route
// rule's Meta) through a save to the server and a load from it.
func TestPluginMarksSurviveSaveAndReload(t *testing.T) {
	doc := model.EmptyDoc("linux")
	in := model.MakeInbound("socks", "plugin-socks", "linux", false)
	in.Fields["listen_port"] = float64(17001)
	in.Fields["__plugin"], in.Fields["__plugin_ref"] = "alpha", "socks1"
	doc.Inbounds = append(doc.Inbounds, in)
	doc.Route.Rules = append(doc.Route.Rules, &model.RouteRule{ID: "rr_plugin", DeviceID: model.PreDeviceID, Enabled: true,
		Match: map[string]any{"inbound": []any{in.ID}}, Action: model.ActionSniff, OverrideDestination: true,
		Meta: map[string]string{"__plugin": "alpha", "__plugin_ref": "rule1"}})
	h := newHarness(t, ptr(storeWith(t, 3, profile("p1", "家里", doc))))
	if err := h.s.Update(func(d *model.Doc) { d.Log.Level = "debug" }); err != nil {
		t.Fatal(err)
	}
	h.until(func() bool { return h.srv.Store().Revision == 4 && !h.s.Saving() })
	check := func(where string, d *model.Doc) {
		t.Helper()
		var gotIn *model.Inbound
		for _, x := range d.Inbounds {
			if x.ID == in.ID {
				gotIn = x
			}
		}
		if gotIn == nil || gotIn.Fields["__plugin"] != "alpha" || gotIn.Fields["__plugin_ref"] != "socks1" {
			t.Fatalf("%s: inbound %+v", where, gotIn)
		}
		var rule *model.RouteRule
		for _, r := range d.Route.Rules {
			if r.ID == "rr_plugin" {
				rule = r
			}
		}
		if rule == nil || rule.Meta["__plugin"] != "alpha" || rule.Meta["__plugin_ref"] != "rule1" || !rule.OverrideDestination {
			t.Fatalf("%s: rule %+v", where, rule)
		}
	}
	var saved model.Doc
	if err := json.Unmarshal(h.srv.Store().Doc, &saved); err != nil {
		t.Fatal(err)
	}
	check("saved", &saved)
	check("console", h.s.Doc())

	// Another console loading the server's store reads them back.
	again := newHarness(t, ptr(h.srv.Store()))
	check("reloaded", again.s.Doc())
}
