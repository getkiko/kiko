package emit_test

import (
	"strings"
	"testing"

	"github.com/getkiko/kiko/app/mygo/internal/emit"
	"github.com/getkiko/kiko/app/mygo/internal/model"
)

// What a plugin keeps emits as anything else, without its marks: a SOCKS
// inbound with "__" fields and, at the top of the pre-rules, a sniff rule
// overriding the destination and a route rule to the plugin's outbound,
// each with Meta.
func TestEmitLeavesOutPluginMarks(t *testing.T) {
	d := doc()
	in := model.MakeInbound("socks", "plugin-socks", "linux", false)
	in.Fields["listen"], in.Fields["listen_port"] = "0.0.0.0", float64(17001)
	in.Fields["__plugin"], in.Fields["__plugin_ref"] = "alpha", "socks1"
	d.Inbounds = append(d.Inbounds, in)
	d.Outbounds[len(d.Outbounds)-1].Fields["__plugin"] = "alpha"
	group := model.RouteGroupsOf(d, model.PreDeviceID)[0].ID
	meta := func(ref string) map[string]string { return map[string]string{"__plugin": "alpha", "__plugin_ref": ref} }
	d.Route.Rules = append([]*model.RouteRule{
		{ID: "rr_sniff", DeviceID: model.PreDeviceID, GroupID: group, Enabled: true, Match: map[string]any{"inbound": []any{in.ID}},
			Action: model.ActionSniff, OverrideDestination: true, Meta: meta("socks1-sniff")},
		{ID: "rr_route", DeviceID: model.PreDeviceID, GroupID: group, Enabled: true, Match: map[string]any{"inbound": []any{in.ID}},
			Action: model.ActionRoute, Outbound: model.RefOf("proxy"), Meta: meta("socks1-route")},
	}, d.Route.Rules...)
	r := emit.Emit(d, emit.Options{})
	if len(r.Errors) != 0 {
		t.Fatalf("errors %v", r.Errors)
	}
	text := string(r.JSON)
	for _, leak := range []string{"__plugin", "socks1", `"meta"`} {
		if strings.Contains(text, leak) {
			t.Errorf("%q emitted:\n%s", leak, text)
		}
	}
	rules := r.Config["route"].(map[string]any)["rules"].([]any)
	sniff, route := rules[2].(map[string]any), rules[3].(map[string]any)
	if sniff["action"] != "sniff" || sniff["override_destination"] != true || len(sniff["inbound"].([]any)) != 1 || sniff["inbound"].([]any)[0] != "plugin-socks" {
		t.Errorf("sniff rule %v", sniff)
	}
	if route["outbound"] != "代理" || route["inbound"].([]any)[0] != "plugin-socks" {
		t.Errorf("route rule %v", route)
	}
	if !strings.Contains(text, `"tag": "plugin-socks"`) {
		t.Errorf("no inbound in\n%s", text)
	}
}
