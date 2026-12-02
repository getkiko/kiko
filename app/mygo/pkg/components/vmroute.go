package components

import (
	"errors"
	"slices"

	"github.com/egoist/mygo/ui"
	"github.com/getkiko/kiko/app/mygo/internal/emit"
	"github.com/getkiko/kiko/app/mygo/internal/forms"
	"github.com/getkiko/kiko/app/mygo/internal/kit"
	"github.com/getkiko/kiko/app/mygo/internal/model"
	"github.com/getkiko/kiko/app/mygo/locales"
)

// RouteRule is a traffic rule of the document's route table.
type RouteRule = model.RouteRule

// Outbound is an outbound of the document: a node, a policy group, a
// chain or Kiko's direct.
type Outbound = model.Outbound

// RejectTarget stands for Kiko's reject action where an outbound's ID is
// chosen: SetRuleTarget makes the rule refuse its connections.
const RejectTarget = "kiko:reject"

// NewRouteRuleID is a new route rule ID, as Kiko gives one.
func NewRouteRuleID() string { return model.NewID("rr") }

// NewOutboundID is a new outbound ID, as Kiko gives one.
func NewOutboundID() string { return model.NewID("out") }

// NewInboundRule is a traffic rule of the connections of the inbound
// inboundID, made as Kiko's route table makes a new rule (enabled, in its
// scope's first group), in the scope matched before every device (the
// rules before all others, after Kiko's system rules: sniffing and the DNS
// hijack). It has ID id and name, and no target yet (SetRuleTarget). It is
// not added to doc; the scope's first group is, when it has none.
func NewInboundRule(doc *Doc, id, name, inboundID string) *RouteRule {
	groups := model.RouteGroupsOf(doc, model.PreDeviceID)
	if len(groups) == 0 {
		g := &model.RouteGroup{ID: model.NewID("rg"), Name: locales.CommonDefaultGroup(), DeviceID: model.PreDeviceID}
		doc.Route.Groups = append(doc.Route.Groups, g)
		groups = []*model.RouteGroup{g}
	}
	tree := model.EmptyConditionGroup()
	tree.Rules = append(tree.Rules, &model.Condition{Kind: model.ConditionMatch, Match: map[string]any{"inbound": []any{inboundID}}})
	return &model.RouteRule{ID: id, Name: name, DeviceID: model.PreDeviceID, GroupID: groups[0].ID, Enabled: true,
		Action: model.ActionRoute, Match: map[string]any{}, ConditionTree: tree}
}

// SetRuleTarget makes rule send its connections to the outbound target, or
// refuse them for RejectTarget.
func SetRuleTarget(rule *RouteRule, target string) {
	if target == RejectTarget {
		rule.Action, rule.Outbound = model.ActionReject, model.Ref{}
		return
	}
	rule.Action, rule.Outbound = model.ActionRoute, model.Some(target)
}

// TargetProblem is why a route rule cannot send connections to the
// outbound id in doc now, in Kiko's words (deleted, turned off, its
// subscription off, an empty group), as applying doc would say it; ""
// when it can, and for RejectTarget.
func TargetProblem(doc *Doc, id string) string {
	if id == RejectTarget {
		return ""
	}
	if id == "" {
		return locales.EmitRouteNoTarget()
	}
	// The emitter's own verdict: the errors a rule to id adds.
	probe := model.Clone(doc)
	before := emit.Emit(probe, emit.Options{}).Errors
	rule := NewInboundRule(probe, model.NewID("rr"), "", "")
	rule.ConditionTree.Rules[0].Match = map[string]any{"domain": []any{"probe.kiko.invalid"}}
	SetRuleTarget(rule, id)
	probe.Route.Rules = append(probe.Route.Rules, rule)
	after := emit.Emit(probe, emit.Options{}).Errors
	for _, e := range after {
		if i := slices.Index(before, e); i >= 0 {
			before = slices.Delete(before, i, i+1)
			continue
		}
		return e
	}
	return ""
}

// NewSocksOutbound is a SOCKS 5 node of doc, made as Kiko's outbound editor
// makes one: server:port with user and pass (none when user is ""), ID
// id, a tag from tag no other entry of doc has. It is not added to doc.
func NewSocksOutbound(doc *Doc, id, tag, server string, port int, user, pass string) *Outbound {
	o := model.MakeOutbound("socks", model.UniqueTag(tag, model.AllTags(doc)))
	o.ID = id
	o.Fields["server"] = server
	o.Fields["server_port"] = float64(port)
	o.Fields["version"] = "5"
	if user != "" {
		o.Fields["username"] = user
		o.Fields["password"] = pass
	}
	return o
}

// ChainedCopy is a chain through hops, first hop first (nearest this
// computer), as Kiko's chain editor makes one: a copy of the last hop
// with ID id, a tag no other entry of doc has, no subscription, dialing
// through the hops before it. Kiko's chain checks refuse it in their
// words. It is not added to doc.
func ChainedCopy(doc *Doc, id string, hops []string) (*Outbound, error) {
	if len(hops) == 0 {
		return nil, errors.New(locales.EmitRouteNoTarget())
	}
	lastID := hops[len(hops)-1]
	last := model.FindOutboundTarget(doc, lastID)
	if !last.Valid() {
		return nil, errors.New(locales.EmitRouteTargetDeleted())
	}
	if last.Outbound == nil || len(hops) > 1 && !model.ChainMiddleHop(last) {
		return nil, errors.New(locales.ModelChainHopInvalid(last.Tag()))
	}
	if issue, ok := model.ChainError(doc, []string{lastID}, hops[:len(hops)-1]); !ok {
		return nil, errors.New(issue.Message)
	}
	o := model.Clone(last.Outbound)
	o.ID, o.SubID = id, ""
	o.Tag = model.UniqueTag(last.Outbound.Tag, model.AllTags(doc))
	o.Chain = slices.Clone(hops[:len(hops)-1])
	return o, nil
}

// OutboundSelectOptions are the outbound picker's: its label, a fixed
// width (0 fills the row), greyed, and Kiko's reject action offered first
// (RejectTarget).
type OutboundSelectOptions struct {
	Label    string
	Width    float32
	Disabled bool
	Reject   bool
}

// OutboundSelect is Kiko's outbound picker over doc, in Kiko's theme: the
// targets every outbound choice of Kiko shows (direct, nodes, groups,
// chains, endpoints), Kiko's reject action first with o.Reject. A chosen
// target no longer offered stays, marked for fixing. It answers the
// trigger, whose Changed reports a new *value. UI thread.
func OutboundSelect(c *ui.Context, key any, doc *Doc, value *string, o OutboundSelectOptions) ui.Element {
	theme := c.Theme()
	kit.Apply(c)
	defer c.SetTheme(theme)
	options := forms.OutboundSelectOptions{Label: o.Label, Width: o.Width, Disabled: o.Disabled}
	if o.Reject {
		options.Lead = []kit.Option{{Value: RejectTarget, Label: locales.CommonRejectConnection()}}
	}
	return forms.OutboundSelect(c, key, doc, value, options)
}
