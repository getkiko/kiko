package emit_test

import (
	"reflect"
	"testing"

	"github.com/getkiko/kiko/app/mygo/internal/emit"
	"github.com/getkiko/kiko/app/mygo/internal/model"
)

// resolveDoc is doc() with SOCKS, HTTP and HTTPS proxy inbounds and a TUN
// one, all resolving domains first, and a local rule to the proxy.
func resolveDoc() *model.Doc {
	d := doc()
	add := func(id, typ, tag string, fields model.Fields) {
		in := model.MakeInbound(typ, tag, "linux", false)
		in.ID = id
		for k, v := range fields {
			in.Fields[k] = v
		}
		in.Fields[model.InboundResolveKey] = true
		d.Inbounds = append(d.Inbounds, in)
	}
	add("in_socks", "socks", "socks-in", model.Fields{"listen_port": float64(7101)})
	add("in_http", "http", "http-in", model.Fields{"listen_port": float64(7102)})
	add("in_https", "http", "https-in", model.Fields{"listen_port": float64(7103), "tls.enabled": true, "tls.certificate_path": "/etc/cert.pem", "tls.key_path": "/etc/key.pem"})
	add("in_tun", "tun", "tun-in", nil)
	d.Route.Rules = append(d.Route.Rules, &model.RouteRule{ID: "r-proxy", Name: "代理", DeviceID: model.LocalDeviceID,
		GroupID: model.RouteGroupsOf(d, model.LocalDeviceID)[0].ID, Enabled: true, Action: model.ActionRoute,
		Outbound: model.Some("proxy"), Match: map[string]any{"domain_suffix": []any{"example.com"}}})
	return d
}

// resolveRules are the indexes of the emitted resolve rules of tag.
func resolveRules(rules []map[string]any, tag string) []int {
	var out []int
	for i, r := range rules {
		if r["action"] == "resolve" && reflect.DeepEqual(r["inbound"], []any{tag}) {
			out = append(out, i)
		}
	}
	return out
}

func final(r map[string]any) bool {
	_, routes := r["outbound"]
	return routes || r["action"] == "reject" || r["action"] == "route"
}

// Each SOCKS, HTTP and HTTPS proxy inbound resolving domains first gets a
// resolve rule after the built-in sniff and DNS hijack, before the first
// rule routing its connections; TUN does not, nor an inbound with the
// option off; the inbound itself never carries the option.
func TestEmitInboundResolve(t *testing.T) {
	d := resolveDoc()
	r := emit.Emit(d, emit.Options{})
	if len(r.Errors) != 0 {
		t.Fatalf("errors %v", r.Errors)
	}
	rules := routeRules(r)
	firstFinal := -1
	for i, rule := range rules {
		if final(rule) {
			firstFinal = i
			break
		}
	}
	for _, tag := range []string{"socks-in", "http-in", "https-in"} {
		at := resolveRules(rules, tag)
		if len(at) != 1 || at[0] < 2 || at[0] > firstFinal {
			t.Fatalf("%s resolve rule at %v (first final %d) in %v", tag, at, firstFinal, rules)
		}
		if len(rules[at[0]]) != 2 {
			t.Fatalf("%s resolve rule %v", tag, rules[at[0]])
		}
	}
	for _, tag := range []string{"tun-in", "mixed-in"} {
		if at := resolveRules(rules, tag); len(at) != 0 {
			t.Fatalf("%s got a resolve rule %v", tag, at)
		}
	}
	for _, raw := range r.Config["inbounds"].([]any) {
		for key := range raw.(map[string]any) {
			if key == model.InboundResolveKey || key == "domain_strategy" {
				t.Fatalf("inbound carries %s: %v", key, raw)
			}
		}
	}
	// Off: no rule.
	for _, in := range d.Inbounds {
		delete(in.Fields, model.InboundResolveKey)
	}
	for _, rule := range routeRules(emit.Emit(d, emit.Options{})) {
		if rule["action"] == "resolve" {
			t.Fatalf("resolve rule with the option off: %v", rule)
		}
	}
}

// The strategy and DNS server map to the action's; a server that is gone
// is an error.
func TestEmitInboundResolveOptions(t *testing.T) {
	d := resolveDoc()
	cn := dnsServerTagged(d, "dns-cn")
	socks := d.Inbounds[1]
	socks.Fields[model.InboundResolveStrategyKey] = "ipv4_only"
	socks.Fields[model.InboundResolveServerKey] = cn.ID
	r := emit.Emit(d, emit.Options{})
	rules := routeRules(r)
	at := resolveRules(rules, "socks-in")
	if len(at) != 1 {
		t.Fatalf("rules %v", rules)
	}
	want := map[string]any{"inbound": []any{"socks-in"}, "action": "resolve", "strategy": "ipv4_only", "server": "dns-cn"}
	if !reflect.DeepEqual(rules[at[0]], want) {
		t.Fatalf("rule %v", rules[at[0]])
	}
	socks.Fields[model.InboundResolveServerKey] = "gone"
	r = emit.Emit(d, emit.Options{})
	if !slicesContains(r.Errors, "入站「socks-in」用于解析域名的 DNS 服务器已删除或停用，请在入站中重新选择") {
		t.Fatalf("errors %v", r.Errors)
	}
	if !model.HasInvalidInboundReferences(d, socks, nil) {
		t.Fatal("an inbound resolving with a deleted server is valid")
	}
}

func preRule(d *model.Doc, id string, patch func(r *model.RouteRule)) *model.RouteRule {
	r := &model.RouteRule{ID: id, Name: id, DeviceID: model.PreDeviceID, GroupID: model.RouteGroupsOf(d, model.PreDeviceID)[0].ID,
		Enabled: true, Match: map[string]any{}}
	patch(r)
	return r
}

// A plugin's Pre-rules sniffing with override_destination and routing the
// inbound put its resolve rule between them; a sniff of another inbound
// does not move it, and an overriding sniff after a route resolves again.
func TestEmitInboundResolveOrdering(t *testing.T) {
	d := resolveDoc()
	sniff := func(inbound string) func(r *model.RouteRule) {
		return func(r *model.RouteRule) {
			r.Action, r.OverrideDestination, r.Match = model.ActionSniff, true, map[string]any{"inbound": []any{inbound}}
		}
	}
	d.Route.Rules = append([]*model.RouteRule{
		preRule(d, "sniff-socks", sniff("in_socks")),
		preRule(d, "sniff-http", sniff("in_http")),
		preRule(d, "route-socks", func(r *model.RouteRule) {
			r.Action, r.Outbound, r.Match = model.ActionRoute, model.Some("proxy"), map[string]any{"inbound": []any{"in_socks"}, "domain_suffix": []any{"plugin.example"}}
		}),
		preRule(d, "sniff-again", func(r *model.RouteRule) {
			r.Action, r.OverrideDestination = model.ActionSniff, true
			r.Match = map[string]any{"port": []any{"443"}}
		}),
	}, d.Route.Rules...)
	r := emit.Emit(d, emit.Options{})
	if len(r.Errors) != 0 {
		t.Fatalf("errors %v", r.Errors)
	}
	rules := routeRules(r)
	index := func(pred func(map[string]any) bool) int {
		for i, rule := range rules {
			if pred(rule) {
				return i
			}
		}
		t.Fatalf("no such rule in %v", rules)
		return -1
	}
	sniffSocks := index(func(r map[string]any) bool {
		return r["action"] == "sniff" && reflect.DeepEqual(r["inbound"], []any{"socks-in"})
	})
	sniffHTTP := index(func(r map[string]any) bool {
		return r["action"] == "sniff" && reflect.DeepEqual(r["inbound"], []any{"http-in"})
	})
	routeSocks := index(func(r map[string]any) bool {
		return reflect.DeepEqual(r["inbound"], []any{"socks-in"}) && r["outbound"] != nil
	})
	sniffAgain := index(func(r map[string]any) bool { return r["action"] == "sniff" && r["port"] != nil })
	socks := resolveRules(rules, "socks-in")
	if len(socks) != 2 || socks[0] != routeSocks-1 || socks[0] < sniffHTTP || socks[1] != sniffAgain+1 {
		t.Fatalf("socks resolve at %v: sniff %d, sniff http %d, route %d, sniff again %d\n%v", socks, sniffSocks, sniffHTTP, routeSocks, sniffAgain, rules)
	}
	// http-in: no final rule before its own sniffs; its first final rule
	// may be after the second sniff, which then does not add another.
	http := resolveRules(rules, "http-in")
	if len(http) == 0 || http[0] < sniffAgain || http[0] < sniffHTTP {
		t.Fatalf("http resolve at %v: sniff %d sniff again %d\n%v", http, sniffHTTP, sniffAgain, rules)
	}
}

func TestResolvePositions(t *testing.T) {
	o, s, f := model.StepOther, model.StepSniffOverride, model.StepFinal
	cases := []struct {
		steps []model.ResolveStep
		want  []int
	}{
		{nil, []int{0}},
		{[]model.ResolveStep{o, o}, []int{2}},
		{[]model.ResolveStep{o, s, f, o}, []int{2}},
		{[]model.ResolveStep{s, f, s, o, s, f}, []int{1, 3, 5}},
		{[]model.ResolveStep{f, f}, []int{0}},
	}
	for _, c := range cases {
		got := model.ResolvePositions(len(c.steps), func(i int) model.ResolveStep { return c.steps[i] })
		if !reflect.DeepEqual(got, c.want) {
			t.Errorf("%v: got %v want %v", c.steps, got, c.want)
		}
	}
}
