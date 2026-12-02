package connections

import (
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/getkiko/kiko/app/mygo/locales"

	"github.com/getkiko/kiko/app/mygo/internal/api"
	"github.com/getkiko/kiko/app/mygo/internal/kit"
)

// This file holds the DNS query history kept from pages and the live
// stream, and its labels.

// dnsLimit is how many queries the console keeps.
const dnsLimit = 5000

// dnsState is the DNS history of one core instance.
type dnsState struct {
	instance string
	seq      api.Uint64
	queries  map[string]api.DNSQuery
	stats    api.DNSStats
	gap      bool
}

func newDNSState() *dnsState { return &dnsState{queries: map[string]api.DNSQuery{}} }

func (s *dnsState) clone() *dnsState {
	next := *s
	next.queries = maps.Clone(s.queries)
	return &next
}

// apply merges a view, as applyDNSView: a reset or another instance
// replaces the history, a stale cursor is ignored and older revisions
// never replace newer ones. It reports whether the state changed.
func (s *dnsState) apply(view api.DNSView, limit int) bool {
	reset := view.Reset || s.instance != view.Instance
	if !reset && view.Seq < s.seq {
		return false
	}
	if reset {
		s.queries = map[string]api.DNSQuery{}
	}
	for _, q := range view.Queries {
		if old, ok := s.queries[q.ID]; !ok || q.Revision >= old.Revision {
			s.queries[q.ID] = q
		}
	}
	if len(s.queries) > limit {
		newest := slices.Collect(maps.Values(s.queries))
		slices.SortFunc(newest, func(a, b api.DNSQuery) int { return parseTime(b.StartedAt).Compare(parseTime(a.StartedAt)) })
		keep := map[string]bool{}
		for _, q := range newest[:limit] {
			keep[q.ID] = true
		}
		for id := range s.queries {
			if !keep[id] {
				delete(s.queries, id)
			}
		}
	}
	s.gap = view.Gap || (!reset && s.gap)
	s.instance, s.seq, s.stats = view.Instance, view.Seq, view.Stats
	return true
}

// mergeHistory adds an older page of the same instance, as
// mergeDNSHistory, keeping the cursor and the statistics.
func (s *dnsState) mergeHistory(view api.DNSView) {
	if s.instance != view.Instance {
		return
	}
	view.Seq, view.Stats, view.Reset, view.Gap = s.seq, s.stats, false, false
	s.apply(view, dnsLimit)
}

// oldestSeq is the cursor before which older queries load.
func (s *dnsState) oldestSeq() string {
	var oldest api.Uint64
	first := true
	for _, q := range s.queries {
		if first || q.Seq < oldest {
			oldest, first = q.Seq, false
		}
	}
	return oldest.String()
}

func parseTime(value string) time.Time {
	t, _ := time.Parse(time.RFC3339Nano, value)
	return t
}

var dnsStatus = locales.Lazy(func() map[string]string {
	return map[string]string{
		"pending": locales.ConnDnsStatusPending(), "success": locales.ConnDnsStatusSuccess(), "negative": locales.ConnDnsStatusNegative(), "error": locales.CommonError(), "timeout": locales.CommonTimeout(),
		"canceled": locales.CommonCancel(), "rejected": locales.ConnDnsStatusRejected(), "dropped": locales.ConnDnsStatusDropped(),
	}
})

var dnsCache = locales.Lazy(func() map[string]string {
	return map[string]string{
		"hit": locales.ConnDnsCacheHit(), "stale": locales.ConnDnsCacheStale(), "miss": locales.ConnDnsCacheMiss(), "disabled": locales.ConnDnsCacheDisabled(), "coalesced": locales.ConnDnsCacheCoalesced(),
	}
})

var dnsScriptOutcome = locales.Lazy(func() map[string]string {
	return map[string]string{
		"answer": locales.ConnDnsActionAnswer(), "server": locales.ConnDnsActionServer(), "pass": locales.ConnDnsActionPass(), "reject": locales.CommonReject(), "error": locales.ConnDnsActionError(), "maybe": locales.ConnDnsActionMaybe(),
	}
})

func dnsScriptTone(outcome string) kit.Tone {
	switch outcome {
	case "error", "reject":
		return kit.DangerTone
	case "maybe":
		return kit.WarningTone
	}
	return kit.Neutral
}

var dnsRole = locales.Lazy(func() map[string]string {
	return map[string]string{
		"query": locales.ConnDnsRoleQuery(), "lookup_operation": locales.ConnDnsRoleLookupOperation(), "lookup": locales.ConnDnsRoleLookup(), "bootstrap": locales.ConnDnsRoleBootstrap(),
		"background_refresh": locales.ConnDnsRoleBackgroundRefresh(), "reuse_probe": locales.ConnDnsRoleReuseProbe(), "malformed_request": locales.ConnDnsRoleMalformed(),
	}
})

var dnsEvidence = locales.Lazy(func() map[string]string {
	return map[string]string{
		"observed": locales.ConnDnsPeerObserved(), "configured_direct": locales.ConnDnsPeerConfiguredDirect(), "logical_socket": locales.ConnDnsPeerLogicalSocket(),
		"observed_socket": locales.ConnDnsPeerObservedSocket(), "unknown": locales.CommonUnknown(), "local": locales.ConnDnsPeerLocal(),
		"platform_managed": locales.ConnDnsPeerPlatformManaged(), "transport_managed": locales.ConnDnsPeerTransportManaged(),
	}
})

var dnsDelivery = locales.Lazy(func() map[string]string {
	return map[string]string{"submitted": locales.ConnDnsDeliverySubmitted(), "submitted_truncated": locales.ConnDnsDeliveryTruncated(), "error": locales.ConnDnsDeliveryFailed()}
})

var dnsDiagnostics = locales.Lazy(func() map[string]string {
	return map[string]string{
		"no_matching_response_before_deadline": locales.ConnDnsNoResponseBeforeDeadline(),
		"invalid_response_discarded":           locales.ConnDnsInvalidResponseDiscarded(),
		"udp_truncated_fallback":               locales.ConnDnsUdpTruncatedFallback(),
		"h2_alpn_fallback_to_http_1_1":         locales.ConnDnsH2FallbackHttp11(),
	}
})

func lookup(m map[string]string, key string) string {
	if v, ok := m[key]; ok {
		return v
	}
	return key
}

func uniqueJoin(values []string, sep string) string {
	var seen []string
	for _, v := range values {
		if v != "" && !slices.Contains(seen, v) {
			seen = append(seen, v)
		}
	}
	return strings.Join(seen, sep)
}

// dnsProtocol is the transport path of a query, "UDP → TCP", or where its
// answer came from.
func dnsProtocol(q *api.DNSQuery) string {
	protocols := make([]string, len(q.Attempts))
	for i, a := range q.Attempts {
		protocols[i] = strings.ToUpper(a.Protocol)
	}
	sep := " → "
	if len(q.Candidates) > 1 {
		sep = " / "
	}
	if s := uniqueJoin(protocols, sep); s != "" {
		return s
	}
	if dnsCached(q) {
		return locales.CommonCache()
	}
	return firstNonEmpty(strings.ToUpper(q.Transport), locales.CommonLocalPolicy())
}

// dnsResolver is the server that answered; a concurrent query without one
// (a cached answer, every server failing) lists the servers it asked.
func dnsResolver(q *api.DNSQuery) string {
	if len(q.Candidates) > 1 && !slices.Contains(q.Candidates, q.Resolver) {
		return strings.Join(q.Candidates, locales.CommonListSep())
	}
	return q.Resolver
}

// dnsResolver is dnsResolver with each server named as the host names
// it.
func (m *dnsMonitor) dnsResolver(q *api.DNSQuery) string {
	return m.tags.joined(dnsResolver(q), locales.CommonListSep())
}

// dnsOutbound is dnsOutbound with the hops named as the host names them.
func (m *dnsMonitor) dnsOutbound(q *api.DNSQuery) string {
	return m.tags.joined(dnsOutbound(q), " / ", " → ")
}

// trafficOrder is a DNS query's outbound chain as the core lists it, in
// traffic order: from this device outward. kiko-core's dnsmonitor
// (common/dnsmonitor/connection.go WithOutbound) appends each outbound as
// the dial goes deeper: the DNS server's detour (common/dialer/detour.go
// DetourDialer), a group and then the member it chose
// (protocol/group/selector.go, urltest.go, policy.go), then each detour
// that member dials through; so it lists the outermost first and the hop
// nearest this device last.
func trafficOrder(chain []string) []string {
	shown := slices.Clone(chain)
	slices.Reverse(shown)
	return shown
}

// dnsOutbound is the outbound chains of the query's attempts, each in
// traffic order.
func dnsOutbound(q *api.DNSQuery) string {
	var chains []string
	for _, a := range q.Attempts {
		if a.Connection != nil {
			chains = append(chains, strings.Join(trafficOrder(a.Connection.Outbound), " → "))
		}
	}
	return firstNonEmpty(uniqueJoin(chains, " / "), "—")
}

// dnsSourceIP groups all source ports of an address together.
func dnsSourceIP(q *api.DNSQuery) string {
	return firstNonEmpty(sourceHost(q.Source.Address), locales.CommonCoreInternal())
}

func dnsDomain(q *api.DNSQuery) string {
	names := make([]string, len(q.Questions))
	for i, question := range q.Questions {
		names[i] = question.Name
	}
	return firstNonEmpty(strings.Join(names, ", "), locales.ConnDnsInvalidMessage())
}

func dnsCached(q *api.DNSQuery) bool { return q.Cache == "hit" || q.Cache == "stale" }

func dnsFailed(q *api.DNSQuery) bool {
	return slices.Contains([]string{"negative", "error", "timeout", "rejected", "dropped", "canceled"}, q.Status)
}
