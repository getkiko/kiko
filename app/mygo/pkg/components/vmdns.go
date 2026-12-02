package components

import (
	"errors"
	"net"
	"slices"

	"github.com/getkiko/kiko/app/mygo/internal/emit"
	"github.com/getkiko/kiko/app/mygo/internal/model"
	"github.com/getkiko/kiko/app/mygo/locales"
)

// DNSServer is a DNS server of the document.
type DNSServer = model.DNSServer

// DNSRule is a rule of the document's DNS table.
type DNSRule = model.DNSRule

// ParseDNSAddress reads a DNS server's address as Kiko's DNS editor does,
// a bare address being plain UDP ("1.1.1.1", "udp://1.1.1.1:53",
// "tcp://…", "tls://…", "https://…/dns-query" and Kiko's other forms):
// normal is the address as Kiko writes it, problem why it is none, in
// Kiko's words.
func ParseDNSAddress(address string) (normal, problem string) {
	parsed, problem := model.ParseDNSAddress(address, "udp")
	if problem != "" {
		return "", problem
	}
	return model.FormatDNSAddress(model.DNSAddressPatch(&model.DNSServer{Type: parsed.Type}, parsed)), ""
}

// NewDNSServer is a DNS server of doc at address (ParseDNSAddress), made
// as Kiko's DNS editor makes one: ID id, a tag from tag no other entry of
// doc has, no detour (a DNS rule names the outbound its queries go
// through, SetDNSRuleTarget). A server named by a host name resolves it
// with doc's local server while doc sets no default domain resolver. It
// is not added to doc; added after doc's servers, it never becomes the
// core's first server.
func NewDNSServer(doc *Doc, id, tag, address string) (*DNSServer, error) {
	parsed, problem := model.ParseDNSAddress(address, "udp")
	if problem != "" {
		return nil, errors.New(problem)
	}
	s := &model.DNSServer{ID: id, Tag: model.UniqueTag(tag, model.AllTags(doc)), Enabled: true, Type: parsed.Type}
	if model.IsTLSDNS(parsed.Type) {
		s.Fields = model.Fields{"tls": map[string]any{}}
	}
	s = model.DNSAddressPatch(model.WithFakeIPDefaults(s), parsed)
	if net.ParseIP(s.Server) == nil && !doc.Route.DefaultDomainResolver.Valid() {
		for _, local := range doc.DNS.Servers {
			if local.Enabled && local.Type == "local" {
				s.DomainResolver = model.Some(local.ID)
				break
			}
		}
	}
	return s, nil
}

// DNSServerAddress is a DNS server's address as Kiko writes it.
func DNSServerAddress(s *DNSServer) string { return model.FormatDNSAddress(s) }

// NewInboundDNSRule is a DNS rule of the queries from the inbound
// inboundID, made as Kiko's DNS table makes a new rule (enabled, in its
// scope's first group), in the scope matched before every device. It has
// ID id and name, and no target yet (SetDNSRuleTarget). It is not added to
// doc; the scope's first DNS group is, when it has none.
func NewInboundDNSRule(doc *Doc, id, name, inboundID string) *DNSRule {
	groups := model.DNSGroupsOf(doc, model.PreDeviceID)
	if len(groups) == 0 {
		g := &model.RouteGroup{ID: model.NewID("rg"), Name: locales.CommonDefaultGroup(), DeviceID: model.PreDeviceID}
		doc.DNS.Groups = append(doc.DNS.Groups, g)
		groups = []*model.RouteGroup{g}
	}
	tree := model.EmptyConditionGroup()
	tree.Rules = append(tree.Rules, &model.Condition{Kind: model.ConditionMatch, Match: map[string]any{"inbound": []any{inboundID}}})
	return &model.DNSRule{ID: id, Name: name, DeviceID: model.PreDeviceID, GroupID: groups[0].ID, Enabled: true,
		Action: model.ActionRoute, Match: map[string]any{}, ConditionTree: tree}
}

// SetDNSRuleTarget makes rule ask the server serverID through the outbound
// detour ("" for none, the server dialing directly), or refuse the
// queries for RejectTarget.
func SetDNSRuleTarget(rule *DNSRule, serverID, detour string) {
	rule.MoreServers = nil
	if serverID == RejectTarget {
		rule.Action, rule.Server, rule.Detour = model.ActionReject, model.Ref{}, model.Ref{}
		return
	}
	rule.Action, rule.Server, rule.Detour = model.ActionRoute, model.Some(serverID), model.Ref{}
	if detour != "" {
		rule.Detour = model.Some(detour)
	}
}

// DNSTargetProblem is why a DNS rule cannot ask the server serverID
// through detour in doc now, in Kiko's words, as applying doc would say
// it; "" when it can, and for RejectTarget. The rules of doc asking that
// server through that detour already, as the caller's own, are left out
// of the probe, so their problem is told and not taken as doc's own.
func DNSTargetProblem(doc *Doc, serverID, detour string) string {
	if serverID == RejectTarget {
		return ""
	}
	probe := model.Clone(doc)
	for _, r := range probe.DNS.Rules {
		if r.Action != model.ActionReject && slices.ContainsFunc(r.Targets(), func(t model.DNSTarget) bool {
			return t.Server.ID() == serverID && t.Detour.ID() == detour
		}) {
			r.Enabled = false
		}
	}
	before := emit.Emit(probe, emit.Options{}).Errors
	rule := NewInboundDNSRule(probe, model.NewID("dr"), "", "")
	rule.ConditionTree.Rules[0].Match = map[string]any{"domain": []any{"probe.kiko.invalid"}}
	SetDNSRuleTarget(rule, serverID, detour)
	probe.DNS.Rules = append(probe.DNS.Rules, rule)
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
