package connections

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/getkiko/kiko/app/mygo/locales"

	"github.com/egoist/mygo/ui"
	"github.com/getkiko/kiko/app/mygo/internal/api"
	"github.com/getkiko/kiko/app/mygo/internal/kit"
)

// disclosure returns the open state of a disclosure of the selected
// query, open at first when open.
func (m *dnsMonitor) disclosure(key string, open bool) *bool {
	if state, ok := m.disclosures[key]; ok {
		return state
	}
	state := &open
	m.disclosures[key] = state
	return state
}

func (m *dnsMonitor) inspectorView(c *ui.Context, q *api.DNSQuery) {
	subtitle := fmt.Sprintf("%s · %s · %s", dnsTypes(q, " / "), lookup(dnsStatus(), q.Status), dnsDuration(q))
	actions := func() {
		label := locales.ConnDnsCopyDetails()
		if m.copied {
			label = locales.CommonCopied()
		}
		kit.Button(c, label, kit.ButtonOptions{Small: true, Icon: kit.SymCopy}).OnClick(func() {
			c.WriteClipboard(prettyJSON(shownDNSQuery(*q, m.tags.shadows.get())))
			m.copied = true
		})
		if m.env.SavesFiles() {
			kit.Button(c, locales.ConnDnsExportRecord(), kit.ButtonOptions{Small: true, Icon: kit.SymDownload}).OnClick(func() { m.export(nil, q) })
		}
	}
	kit.ScrollingInspector(c.Key(q.ID), dnsDomain(q), subtitle, func() { m.queryIcon(c, q, 36) }, nil, m.closeInspector, func() {
		ui.Row(c).Gap(8).Shrink(0).Children(actions)
		if m.detailError != "" {
			kit.Notice(c, kit.DangerTone, "", m.detailError, nil)
		}
		m.queryDetails(c, q)
	})
}

func failureText(f *api.DNSFailure) string { return f.Kind + " · " + f.Stage + " · " + f.Message }

func (m *dnsMonitor) queryDetails(c *ui.Context, q *api.DNSQuery) {
	k := kit.T(c)
	muted := func(text string) {
		ui.Text(c, text).FontSize(kit.FontCaption).TextColor(k.Label3).Wrap()
	}
	kit.Section(c, locales.ConnDnsQuery(), nil, func() {
		property(c, locales.ConnDnsQueryId(), "#"+q.ID)
		kit.NamedProperty(c, locales.ConnDnsSourceIp(), dnsSourceIP(q), sourceName(m.names.get(), q.Source.Address))
		questions := make([]string, len(q.Questions))
		for i, question := range q.Questions {
			questions[i] = question.Name + " " + question.Type + " " + question.Class
		}
		property(c, locales.ConnDnsQuestion(), strings.Join(questions, "\n"))
		property(c, locales.CommonResolvedAddresses(), strings.Join(q.ResolvedAddresses, "\n"))
		kit.PropertyWith(c, locales.ConnDnsResult(), func() { kit.Status(c, lookup(dnsStatus(), q.Status), dnsTone(q)) })
		property(c, locales.CommonDuration(), dnsDuration(q))
		property(c, locales.CommonResolver(), m.dnsResolver(q))
		m.ruleProperty(c, q)
		if len(q.Candidates) > 1 {
			servers := make([]string, len(q.Candidates))
			for i, server := range q.Candidates {
				servers[i] = m.tags.text(server)
			}
			property(c, locales.ConnDnsParallelServers(), strings.Join(servers, "\n"))
		}
		property(c, locales.CommonCache(), dnsCache()[q.Cache])
		if q.Rewritten != "" {
			kit.PropertyWith(c, locales.CommonRewritten(), func() { kit.Badge(c, q.Rewritten, kit.AccentTone) })
		}
		property(c, locales.ConnDnsStartedAt(), dnsTime(q.StartedAt))
		property(c, locales.ConnDnsFinishedAt(), dnsTime(q.FinishedAt))
	})
	if q.Error != nil {
		kit.Notice(c, kit.DangerTone, "", failureText(q.Error), nil)
	}
	if q.Incomplete {
		kit.Notice(c, kit.WarningTone, "", locales.ConnDnsBudgetReached(), nil)
	}
	if len(q.Scripts) > 0 {
		scriptCount := func() { ui.Text(c, fmt.Sprint(len(q.Scripts))).FontSize(kit.FontCaption).TextColor(k.Label3) }
		kit.Section(c, locales.CommonScripts(), scriptCount, func() {
			for i, run := range q.Scripts {
				if i > 0 {
					kit.Separator(c).Margin(4, 0)
				}
				property(c, locales.CommonScript(), run.Tag)
				kit.PropertyWith(c, locales.ConnDnsResult(), func() {
					kit.Status(c, lookup(dnsScriptOutcome(), run.Outcome), dnsScriptTone(run.Outcome))
				})
				if run.Detail != "" {
					property(c, locales.CommonDetails(), run.Detail)
				}
				if run.Cached {
					property(c, locales.CommonCache(), locales.CommonHit())
				}
				if run.DurationMS > 0 {
					property(c, locales.CommonDuration(), strconv.FormatFloat(run.DurationMS, 'f', -1, 64)+" ms")
				}
			}
		})
	}
	count := func() { ui.Text(c, fmt.Sprint(len(q.Attempts))).FontSize(kit.FontCaption).TextColor(k.Label3) }
	kit.Section(c, locales.ConnDnsUpstreamAttempts(), count, func() {
		for i := range q.Attempts {
			m.attempt(c, &q.Attempts[i], i)
		}
		if len(q.Attempts) == 0 {
			switch {
			case q.Role == "lookup_operation":
				muted(locales.ConnDnsUpstreamOnSubqueries())
			case q.Status == "pending":
				muted(locales.ConnDnsWaitingAttempts())
			default:
				muted(locales.ConnDnsHandledLocally())
			}
		}
	})
	kit.Section(c, locales.ConnDnsResponseToCaller(), nil, func() { dnsMessage(c, q.Response) })
	role := lookup(dnsRole(), q.Role)
	kit.Disclosure(c, locales.ConnDnsSourceProcess(firstNonEmpty(q.Source.Process, role)), m.disclosure("source", false), func() {
		property(c, locales.CommonType(), role)
		kit.NamedProperty(c, locales.CommonSourceAddress(), firstNonEmpty(q.Source.Address, locales.CommonCoreInternal()), sourceName(m.names.get(), q.Source.Address))
		if q.Source.Destination != "" {
			property(c, locales.CommonDestination(), q.Source.Destination)
		}
		if q.Source.Network != "" {
			property(c, locales.ConnDnsClientProtocol(), strings.ToUpper(q.Source.Network))
		}
		m.tags.property(c, m.tags.inbound(), q.Source.Inbound, q.Source.Inbound)
		process := firstNonEmpty(q.Source.Process, "—")
		if q.Source.PID != 0 {
			process += fmt.Sprintf(" · %d", q.Source.PID)
		}
		property(c, locales.CommonProcess(), process)
		if q.Source.ProcessPath != "" {
			property(c, locales.CommonProcessPath(), q.Source.ProcessPath)
		}
		if q.Source.User != "" {
			property(c, locales.CommonUser(), q.Source.User)
		}
		property(c, locales.ConnDnsClientWriteBack(), firstNonEmpty(dnsDelivery()[q.Delivery], locales.ConnDnsDeliveryPending()))
		var related []string
		if q.ParentID != "" {
			related = append(related, locales.ConnDnsParentQuery(q.ParentID))
		}
		if q.OperationID != "" {
			related = append(related, locales.ConnDnsOperation(q.OperationID))
		}
		if q.SharedWith != "" {
			related = append(related, locales.ConnDnsSharedQuery(q.SharedWith))
		}
		if len(related) > 0 {
			property(c, locales.ConnDnsRelated(), strings.Join(related, "\n"))
		}
		if q.DeliveryError != nil {
			kit.Notice(c, kit.DangerTone, "", q.DeliveryError.Message, nil)
		}
	})
	if len(q.Policy) > 0 {
		kit.Disclosure(c, locales.ConnDnsRulesPolicy(), m.disclosure("policy", false), func() {
			for _, line := range q.Policy {
				ui.Text(c, line).FontSize(kit.FontCaption).Wrap().Selectable()
			}
		})
	}
	kit.Disclosure(c, locales.ConnDnsRequestMessage(), m.disclosure("request", false), func() { dnsMessage(c, q.Request) })
	kit.Disclosure(c, locales.ConnDnsRawRecord(), m.disclosure("raw", false), func() { kit.CodeBlock(c, prettyJSON(shownDNSQuery(*q, m.tags.shadows.get()))) })
}

func (m *dnsMonitor) attempt(c *ui.Context, a *api.DNSAttempt, index int) {
	reuse := locales.CommonNewConnection()
	if a.Reused {
		reuse = locales.ConnDnsReusedConnection()
	}
	title := fmt.Sprintf("%d · %s · %s · %s", index+1, strings.ToUpper(a.Protocol), firstNonEmpty(a.Endpoint, m.tags.text(a.Resolver)), reuse)
	kit.Disclosure(c.Key("attempt"+a.ID), title, m.disclosure("attempt:"+a.ID, true), func() {
		conn := a.Connection
		if conn == nil {
			conn = &api.DNSConnection{}
		}
		property(c, locales.CommonResolver(), m.tags.text(a.Resolver))
		property(c, locales.CommonEndpoint(), firstNonEmpty(a.Endpoint, conn.Configured))
		network := locales.ConnDnsLocalHandling()
		if a.NetworkUsed {
			network = locales.ConnDnsNetworkAccessed()
		}
		property(c, locales.ConnDnsTransport(), a.Transport+" · "+network)
		property(c, locales.CommonOutboundChain(), firstNonEmpty(m.tags.chain(trafficOrder(conn.Outbound)), locales.CommonUnknown()))
		connID := locales.ConnDnsConnUnknown()
		if conn.ID != "" {
			connID = "#" + conn.ID
		}
		property(c, locales.ConnDnsConnectionId(), connID)
		property(c, locales.SchemaLocalAddress(), conn.Local)
		property(c, locales.ConnDnsPeerAddress(), conn.Peer)
		if conn.CreatedAt != "" {
			property(c, locales.ConnDnsConnectedAt(), dnsTime(conn.CreatedAt))
		}
		property(c, locales.ConnDnsEncryption(), uniqueJoin([]string{conn.TLSVersion, conn.ServerName, conn.ALPN}, " · "))
		if a.HTTPVersion != "" {
			status := "—"
			if a.HTTPStatus != 0 {
				status = fmt.Sprint(a.HTTPStatus)
			}
			property(c, "HTTP", a.HTTPVersion+" · "+status)
		}
		wire := fmt.Sprint(a.WireID)
		if a.StreamID != "" {
			wire += " / " + a.StreamID
		}
		property(c, locales.ConnDnsWireStream(), wire)
		property(c, locales.ConnDnsStartSend(), dnsTime(a.StartedAt)+" / "+dnsTime(a.SentAt))
		property(c, locales.ConnDnsFirstByte(), dnsTime(a.FirstByteAt))
		property(c, locales.ConnDnsFinishedAt(), dnsTime(a.FinishedAt))
		var evidence []string
		for _, v := range []string{a.Visibility, conn.OutboundEvidence, conn.PeerEvidence} {
			if v != "" {
				evidence = append(evidence, lookup(dnsEvidence(), v))
			}
		}
		property(c, locales.ConnDnsEvidence(), strings.Join(evidence, " · "))
		if a.Error != nil {
			kit.Notice(c, kit.DangerTone, "", failureText(a.Error), nil)
		}
		for _, diagnostic := range a.Diagnostics {
			kit.Notice(c, kit.Neutral, "", lookup(dnsDiagnostics(), diagnostic), nil)
		}
		kit.Disclosure(c, locales.ConnDnsUpstreamResponse(), m.disclosure("response:"+a.ID, false), func() { dnsMessage(c, a.Response) })
	})
}

// dnsMessage shows a DNS message: its header, questions and records.
func dnsMessage(c *ui.Context, message *api.DNSMessage) {
	k := kit.T(c)
	if message == nil {
		ui.Text(c, locales.ConnDnsWaitingResponseRecord()).FontSize(kit.FontCaption).TextColor(k.Label3)
		return
	}
	ui.Column(c).Gap(4).Children(func() {
		meta := fmt.Sprintf("%s · ID %d · %d B", message.Rcode, message.ID, message.Size)
		if len(message.Flags) > 0 {
			meta += " · " + strings.Join(message.Flags, " ")
		}
		ui.Text(c, meta).FontSize(10).TextColor(k.Label3).Wrap().Selectable()
		if message.TruncatedCapture {
			kit.Notice(c, kit.WarningTone, "", locales.ConnDnsTruncatedByBudget(), nil)
		}
		for _, q := range message.Questions {
			ui.Text(c, q.Name+" "+q.Type+" "+q.Class).FontSize(kit.FontCaption).Wrap().Selectable()
		}
		dnsRecords(c, "Answer", message.Answer)
		dnsRecords(c, "Authority", message.Authority)
		dnsRecords(c, "Additional / EDNS", message.Additional)
	})
}

func dnsRecords(c *ui.Context, title string, records []api.DNSRecord) {
	k := kit.T(c)
	ui.Column(c).Margin(10, 0, 0).Children(func() {
		ui.Row(c).Margin(0, 0, 3).Children(func() {
			ui.Text(c, title).FontSize(10).FontWeight(600).TextColor(k.Label3).Grow(1)
			ui.Text(c, fmt.Sprint(len(records))).FontSize(10).TextColor(k.Label3)
		})
		if len(records) == 0 {
			ui.Text(c, locales.ConnDnsEmpty()).FontSize(kit.FontCaption).TextColor(k.Label3)
		}
		for _, rr := range records {
			ui.Column(c).PaddingY(7).BorderWidth(0, 0, 1, 0).BorderColor(k.HairlineSoft).Children(func() {
				ui.Row(c).Gap(7).Children(func() {
					kit.Badge(c, rr.Type, kit.Neutral)
					ui.Text(c, fmt.Sprintf("TTL %ds", rr.TTL)).FontSize(10).TextColor(k.Label3).FontFeatures("tnum")
				})
				ui.Text(c, rr.Data).Font(kit.MonoFont).FontSize(10).TextColor(k.Label2).Wrap().Selectable().Margin(5, 0, 0)
			})
		}
	})
}
