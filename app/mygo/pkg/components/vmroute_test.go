package components

import (
	"slices"
	"testing"

	"github.com/egoist/mygo/ui"
	"github.com/getkiko/kiko/app/mygo/internal/api"
	"github.com/getkiko/kiko/app/mygo/internal/emit"
	"github.com/getkiko/kiko/app/mygo/internal/model"
	"github.com/getkiko/kiko/app/mygo/locales"
)

// vmDoc is sampleDoc with a virtual machine's inbound and its rule to
// target, and a rule of this Mac sending everything else elsewhere.
func vmDoc(target string) (*Doc, *RouteRule, *Inbound) {
	doc := sampleDoc()
	in := NewSocksInbound(doc, NewInboundID(), "vm-a", 20000, "vm", "secret")
	doc.Inbounds = append(doc.Inbounds, in)
	rule := NewInboundRule(doc, NewRouteRuleID(), "vm-a", in.ID)
	SetRuleTarget(rule, target)
	local := &RouteRule{ID: "rr_local", Enabled: true, Action: model.ActionRoute, Match: map[string]any{},
		ConditionTree: &model.Condition{Kind: model.ConditionGroup, Mode: "and", Rules: []*model.Condition{
			{Kind: model.ConditionMatch, Match: map[string]any{"domain_suffix": []any{"example.com"}}}}},
		Outbound: model.Some("out_sel")}
	doc.Route.Rules = append(doc.Route.Rules, local, rule)
	return doc, rule, in
}

// routeRules are the emitted route rules.
func routeRules(t *testing.T, r emit.Result) []map[string]any {
	t.Helper()
	if len(r.Errors) > 0 || len(r.DependencyErrors) > 0 {
		t.Fatalf("errors %v %v", r.Errors, r.DependencyErrors)
	}
	route, _ := r.Config["route"].(map[string]any)
	var out []map[string]any
	for _, x := range route["rules"].([]any) {
		out = append(out, x.(map[string]any))
	}
	return out
}

// A virtual machine's rule runs after Kiko's DNS hijack and before this
// Mac's own rules, named in the rule map; it refuses with reject.
func TestInboundRuleEmitted(t *testing.T) {
	doc, rule, in := vmDoc("out_ss")
	r := emit.Emit(doc, emit.Options{})
	rules := routeRules(t, r)
	index := func(match func(map[string]any) bool) int { return slices.IndexFunc(rules, match) }
	hijack := index(func(m map[string]any) bool { return m["action"] == "hijack-dns" })
	// Kiko emits a route table rule as a logical rule of its conditions.
	holds := func(m map[string]any, key string, value any) bool {
		for _, sub := range append([]any{m}, asList(m["rules"])...) {
			if sm, ok := sub.(map[string]any); ok {
				if v, ok := sm[key]; ok && (value == nil || slices.Contains(asList(v), value)) {
					return true
				}
				for _, inner := range asList(sm["rules"]) {
					if im, ok := inner.(map[string]any); ok {
						if v, ok := im[key]; ok && (value == nil || slices.Contains(asList(v), value)) {
							return true
						}
					}
				}
			}
		}
		return false
	}
	vm := index(func(m map[string]any) bool { return holds(m, "inbound", in.Tag) })
	local := index(func(m map[string]any) bool { return holds(m, "domain_suffix", nil) })
	if hijack < 0 || vm < 0 || local < 0 || !(hijack < vm && vm < local) {
		t.Fatalf("order hijack %d, VM %d, local %d in %v", hijack, vm, local, rules)
	}
	if rules[vm]["outbound"] != "香港 SS" {
		t.Fatalf("VM rule %v", rules[vm])
	}
	if !slices.ContainsFunc(r.RuleMap, func(ref api.RuleRef) bool { return ref.ID == rule.ID && ref.Index == vm }) {
		t.Fatalf("rule map %+v", r.RuleMap)
	}
	SetRuleTarget(rule, RejectTarget)
	rules = routeRules(t, emit.Emit(doc, emit.Options{}))
	if got := rules[vm]; got["action"] != "reject" || got["outbound"] != nil {
		t.Fatalf("reject rule %v", got)
	}
}

// TargetProblem says what the emitter says of a rule to a target.
func TestTargetProblem(t *testing.T) {
	doc := sampleDoc()
	off := outboundOf("out_off", "socks", "停用", model.Fields{"server": "192.0.2.1", "server_port": 1080.0})
	off.Enabled = false
	empty := outboundOf("out_empty", "selector", "空组", model.Fields{})
	empty.Members = []string{"out_off"}
	doc.Outbounds = append(doc.Outbounds, off, empty)
	doc.Subscriptions = append(doc.Subscriptions, &model.Subscription{ID: "sub_off", Tag: "停用订阅", Enabled: false})
	node := outboundOf("out_subnode", "socks", "订阅节点", model.Fields{"server": "192.0.2.2", "server_port": 1080.0})
	node.SubID = "sub_off"
	doc.Outbounds = append(doc.Outbounds, node)
	for id, want := range map[string]string{
		"out_ss":      "",
		RejectTarget:  "",
		"out_gone":    locales.EmitRouteTargetDeleted(),
		"out_off":     locales.EmitRouteTargetDisabled("停用"),
		"out_subnode": locales.EmitRouteTargetDisabled("订阅节点"),
		"out_empty":   locales.EmitRouteEmptyGroup("空组"),
	} {
		if got := TargetProblem(doc, id); got != want {
			t.Errorf("%s: %q, want %q", id, got, want)
		}
	}
}

// A SOCKS node and a chain through it pass the document's checks, and a
// rule sends to the chain; a chain through what cannot forward is refused.
func TestSocksAndChain(t *testing.T) {
	doc, rule, _ := vmDoc("out_ss")
	socks := NewSocksOutbound(doc, NewOutboundID(), "香港 SS", "198.51.100.7", 1080, "u", "p")
	doc.Outbounds = append(doc.Outbounds, socks)
	if socks.Tag != "香港 SS 2" || socks.Fields["version"] != "5" || socks.Fields["username"] != "u" {
		t.Fatalf("socks %+v", socks)
	}
	chain, err := ChainedCopy(doc, NewOutboundID(), []string{"out_ss", socks.ID})
	if err != nil {
		t.Fatal(err)
	}
	doc.Outbounds = append(doc.Outbounds, chain)
	if !slices.Equal(chain.Chain, []string{"out_ss"}) || chain.SubID != "" || chain.Tag == socks.Tag || chain.Tag == "香港 SS" {
		t.Fatalf("chain %+v", chain)
	}
	SetRuleTarget(rule, chain.ID)
	if problem := TargetProblem(doc, chain.ID); problem != "" {
		t.Fatal(problem)
	}
	r := emit.Emit(doc, emit.Options{})
	routeRules(t, r)
	if _, err := ChainedCopy(doc, NewOutboundID(), []string{"out_ss", "out_sel"}); err == nil {
		t.Fatal("a chain ending in a group accepted")
	}
	if _, err := ChainedCopy(doc, NewOutboundID(), []string{"out_gone", socks.ID}); err == nil {
		t.Fatal("a chain through a deleted hop accepted")
	}
}

// The picker draws in Kiko's theme, offers the reject action first, and
// leaves the host's theme as it was.
func TestOutboundSelect(t *testing.T) {
	doc := sampleDoc()
	value := RejectTarget
	tt := ui.NewTester(func(c *ui.Context) {
		theme := c.Theme()
		OutboundSelect(c, "vm-outbound", doc, &value, OutboundSelectOptions{Label: "Outbound", Reject: true})
		if c.Theme() != theme {
			t.Error("the host's theme changed")
		}
	}, 400, 200)
	tt.Frame()
	if !tt.HasText(locales.CommonRejectConnection()) {
		t.Fatalf("texts %q", tt.Texts())
	}
}

func asList(v any) []any {
	l, _ := v.([]any)
	return l
}
