package model

import "slices"

// "Resolve domains first, always connect by IP" of a SOCKS, HTTP or mixed
// inbound. Its fields stay in the inbound's Fields, which the inbound
// schema leaves out, so they are never emitted into the inbound (the
// core's inbound domain_strategy is legacy): the emitter turns them into a
// route rule resolving the inbound's connections.
const (
	// InboundResolveKey turns the option on (true).
	InboundResolveKey = "kiko_resolve"
	// InboundResolveStrategyKey is the resolve action's strategy, "" for
	// the DNS settings' own.
	InboundResolveStrategyKey = "kiko_resolve_strategy"
	// InboundResolveServerKey is the DNS server's ID, "" for the server
	// the DNS rules choose.
	InboundResolveServerKey = "kiko_resolve_server"
)

// InboundResolveSupported reports an inbound type whose clients may ask
// for a domain: the SOCKS, HTTP (with or without TLS) and mixed proxies.
func InboundResolveSupported(typ string) bool {
	return typ == "socks" || typ == "http" || typ == "mixed"
}

// InboundResolves reports an inbound that resolves domains first.
func InboundResolves(in *Inbound) bool {
	return in != nil && InboundResolveSupported(in.Type) && in.Fields[InboundResolveKey] == true
}

// InboundResolveServer is the DNS server an inbound resolves domains
// with, "" for the one the DNS rules choose.
func InboundResolveServer(in *Inbound) string {
	s, _ := in.Fields[InboundResolveServerKey].(string)
	return s
}

// InboundResolveServerInvalid reports a resolving inbound whose chosen DNS
// server is deleted, disabled or a FakeIP one.
func InboundResolveServerInvalid(doc *Doc, in *Inbound) bool {
	id := InboundResolveServer(in)
	if !InboundResolves(in) || id == "" {
		return false
	}
	s := DNSServerByID(doc, id)
	return s == nil || !s.Enabled || s.Type == "fakeip"
}

// ResolveStep is what a route rule is to an inbound's resolve rule.
type ResolveStep int

const (
	// StepOther is a rule that cannot match the inbound, or does not
	// change where its connections go.
	StepOther ResolveStep = iota
	// StepSniffOverride sniffs and may turn the destination back into a
	// domain.
	StepSniffOverride
	// StepFinal decides the connection: route or reject.
	StepFinal
)

// ResolvePositions are the indexes, ascending, among n route rules before
// which an inbound's resolve rule goes, step telling what each rule is to
// that inbound.
//
// The rule goes before the first final rule that may match the inbound:
// every sniff before it (the built-in one, and Pre-rules or a plugin's
// sniffing with override_destination) has then run, so the sniffed domain
// is what gets resolved, and no route or reject has taken a connection
// still unresolved. hijack-dns is not final here: the core answers those
// queries itself and the destination needs no address. A sniff with
// override_destination further down may give a connection no final rule
// took its domain back, so the rule goes again right after each.
func ResolvePositions(n int, step func(i int) ResolveStep) []int {
	at := n
	for i := range n {
		if step(i) == StepFinal {
			at = i
			break
		}
	}
	out := []int{at}
	for i := at + 1; i < n; i++ {
		if step(i) == StepSniffOverride {
			out = append(out, i+1)
		}
	}
	return out
}

// ConditionMayMatchInbound reports whether a condition may match a
// connection of the inbound id: false only when it certainly names other
// inbounds.
func ConditionMayMatchInbound(node *Condition, id string) bool {
	if node == nil || node.Invert {
		return true
	}
	if node.Kind == ConditionMatch {
		v, ok := node.Match["inbound"]
		return !ok || slices.Contains(RuleSetValues(v), id)
	}
	if len(node.Rules) == 0 {
		return true
	}
	may := func(r *Condition) bool { return ConditionMayMatchInbound(r, id) }
	if node.Mode == "or" {
		return slices.ContainsFunc(node.Rules, may)
	}
	return !slices.ContainsFunc(node.Rules, func(r *Condition) bool { return !may(r) })
}

// RouteRuleResolveStep is what rule is to the resolve rule of the inbound
// id.
func RouteRuleResolveStep(rule *RouteRule, id string) ResolveStep {
	if !rule.Enabled || !ConditionMayMatchInbound(RuleCondition(rule.Match, rule.ConditionTree, rule.Logic), id) {
		return StepOther
	}
	switch {
	case rule.Action == ActionRoute || rule.Action == ActionReject:
		return StepFinal
	case rule.Action == ActionSniff && rule.OverrideDestination:
		return StepSniffOverride
	}
	return StepOther
}
