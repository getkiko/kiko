package emit

import (
	"slices"
	"sort"

	"github.com/getkiko/kiko/app/mygo/internal/model"
	"github.com/getkiko/kiko/app/mygo/internal/schema/jsv"
	"github.com/getkiko/kiko/app/mygo/locales"
)

// emitInboundResolve adds, for each SOCKS, HTTP or mixed inbound resolving
// domains first, a route rule {"inbound": [tag], "action": "resolve"}, with
// its strategy and DNS server when chosen: a domain a client asks for is
// then looked up by Kiko's DNS, its DNS rules deciding the server unless
// the inbound names one, and the outbound dials the addresses. The rule
// goes where model.ResolvePositions puts it among the emitted rules, as
// they stand after every insertion, built-in ones included.
func (e *emitter) emitInboundResolve(route *object, enabledIn []*model.Inbound) {
	rules, _ := route.get("rules").([]any)
	type insertion struct {
		at, order int
		rule      *object
	}
	var adds []insertion
	for order, in := range enabledIn {
		tag := e.inTagOf[in.ID]
		if !model.InboundResolves(in) || tag == "" {
			continue
		}
		rule := obj("inbound", []any{tag}, "action", "resolve")
		if strategy, _ := in.Fields[model.InboundResolveStrategyKey].(string); strategy != "" {
			rule.set("strategy", strategy)
		}
		if id := model.InboundResolveServer(in); id != "" {
			server, ok := e.dnsByID[id]
			if !ok || server.Type == "fakeip" {
				e.errors = append(e.errors, locales.EmitInboundResolveServerGone(tag))
				continue
			}
			if dns, ok := e.resolveDNS(id, ""); ok && dns != "" {
				rule.set("server", dns)
			}
		}
		for _, at := range model.ResolvePositions(len(rules), func(i int) model.ResolveStep {
			o, ok := rules[i].(*object)
			if !ok {
				return model.StepOther
			}
			return emittedResolveStep(o, tag)
		}) {
			// Each position gets its own copy: the rule map keys rules by
			// pointer.
			copied := obj()
			copied.assign(rule)
			adds = append(adds, insertion{at, order, copied})
		}
	}
	// Inserting from the end keeps the positions valid; at one position
	// the inbounds keep their order.
	sort.SliceStable(adds, func(i, j int) bool {
		if adds[i].at != adds[j].at {
			return adds[i].at > adds[j].at
		}
		return adds[i].order > adds[j].order
	})
	for _, a := range adds {
		rules = slices.Insert(rules, a.at, any(a.rule))
	}
	if len(adds) > 0 {
		route.set("rules", rules)
	}
}

// emittedResolveStep is what an emitted route rule is to the resolve rule
// of the inbound tag.
func emittedResolveStep(o *object, tag string) model.ResolveStep {
	if !emittedMayMatchInbound(o, tag) {
		return model.StepOther
	}
	action, _ := o.get("action").(string)
	switch {
	case o.has("outbound") || action == "route" || action == "reject" || action == "bypass":
		return model.StepFinal
	case action == "sniff" && jsv.Truthy(o.get("override_destination")):
		return model.StepSniffOverride
	}
	return model.StepOther
}

// emittedMayMatchInbound reports whether an emitted rule may match a
// connection of the inbound tag: false only when it certainly names other
// inbounds.
func emittedMayMatchInbound(o *object, tag string) bool {
	if jsv.Truthy(o.get("invert")) {
		return true
	}
	if o.get("type") == "logical" {
		rules, _ := o.get("rules").([]any)
		if len(rules) == 0 {
			return true
		}
		or := o.get("mode") == "or"
		for _, raw := range rules {
			sub, ok := raw.(*object)
			may := !ok || emittedMayMatchInbound(sub, tag)
			if or && may {
				return true
			}
			if !or && !may {
				return false
			}
		}
		return !or
	}
	list, ok := o.get("inbound").([]any)
	return !ok || slices.Contains(list, any(tag))
}
