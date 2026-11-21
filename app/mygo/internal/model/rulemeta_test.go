package model_test

import (
	"encoding/json"
	"testing"

	"github.com/getkiko/kiko/app/mygo/internal/model"
)

// A route rule's Meta is stored with the document, keeps a sniff rule
// from being taken for the built-in one, and stays with the rule it marks:
// a copy to another device is the user's own.
func TestRouteRuleMeta(t *testing.T) {
	doc := model.FillDefaults(model.EmptyDoc("linux"))
	group := model.RouteGroupsOf(doc, model.PreDeviceID)[0].ID
	rule := &model.RouteRule{ID: "rr_p", DeviceID: model.PreDeviceID, GroupID: group, Enabled: true, Match: map[string]any{},
		Action: model.ActionSniff, Meta: map[string]string{"__plugin": "alpha", "__plugin_ref": "r1"}}
	doc.Route.Rules = append(doc.Route.Rules, rule)

	raw, err := json.Marshal(doc)
	if err != nil {
		t.Fatal(err)
	}
	var back model.Doc
	if err := json.Unmarshal(raw, &back); err != nil {
		t.Fatal(err)
	}
	got := back.Route.Rules[len(back.Route.Rules)-1]
	if got.Meta["__plugin"] != "alpha" || got.Meta["__plugin_ref"] != "r1" {
		t.Fatalf("meta after a round trip: %+v", got.Meta)
	}
	if c := model.Clone(rule); c.Meta["__plugin_ref"] != "r1" {
		t.Fatalf("clone lost meta: %+v", c.Meta)
	}
	plain := &model.RouteRule{Action: model.ActionSniff, Match: map[string]any{}}
	if !model.IsSystemRouteRule(plain) {
		t.Fatal("plain sniff not a system rule")
	}
	plain.Meta = map[string]string{"__plugin": "alpha"}
	if model.IsSystemRouteRule(plain) {
		t.Fatal("a marked sniff rule taken for the built-in one")
	}
	migrated := model.MigrateRoutePolicy(back.Route)
	if r := migrated.Rules[len(migrated.Rules)-1]; r.ID != "rr_p" || r.Meta["__plugin"] != "alpha" {
		t.Fatalf("migration lost the marked rule: %+v", r)
	}

	copied, err := model.CopyDevicePolicy(doc, model.CopyPolicyOptions{Section: model.SectionTraffic, Source: model.PreDeviceID,
		Target: model.OtherDeviceID, RuleID: "rr_p"})
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range copied.Route.Rules {
		if r.DeviceID == model.OtherDeviceID && r.Meta != nil {
			t.Fatalf("copy kept the meta: %+v", r)
		}
		if r.ID == "rr_p" && r.Meta["__plugin"] != "alpha" {
			t.Fatalf("source rule lost its meta: %+v", r)
		}
	}
}

func TestKeepPrivateFields(t *testing.T) {
	got := model.KeepPrivateFields(model.Fields{"listen_port": 1.0}, model.Fields{"__plugin": "a", "listen_port": 2.0})
	if got["__plugin"] != "a" || got["listen_port"] != 1.0 {
		t.Fatalf("%v", got)
	}
	if got := model.KeepPrivateFields(nil, model.Fields{"x": 1}); got != nil {
		t.Fatalf("nothing private: %v", got)
	}
}
