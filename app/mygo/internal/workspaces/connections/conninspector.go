package connections

import (
	"bytes"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/getkiko/kiko/app/mygo/locales"

	"github.com/egoist/mygo/ui"
	"github.com/getkiko/kiko/app/mygo/internal/api"
	"github.com/getkiko/kiko/app/mygo/internal/env"
	"github.com/getkiko/kiko/app/mygo/internal/kit"
	"github.com/getkiko/kiko/app/mygo/internal/model"
	"github.com/getkiko/kiko/app/mygo/internal/ruleactions"
)

// inspectors shows the group's or the connection's detail beside the list.
func (m *connMonitor) inspectors(c *ui.Context, d *connDerived, now time.Time) {
	if m.groupDetails && m.selectedGroup != nil {
		candidate, ok := d.index[m.selectedGroup.Key]
		if ok && candidate.group() {
			m.selectedGroup = candidate
		}
		m.groupDetail(c, m.selectedGroup, !ok)
	}
	if row := m.selection(d); row != nil {
		// An open connection's duration goes on as the inspector shows it.
		if !row.Closed() {
			c.After(time.Second)
		}
		m.detail(c, d, row, now)
	}
}

// detailJSON is a connection as the inspector copies and the export
// writes it: its fields with exact totals, rates and closing time.
func detailJSON(row *Row, rates bool) map[string]any {
	raw, _ := json.Marshal(row.Conn)
	var out map[string]any
	_ = json.Unmarshal(raw, &out)
	// The chain in traffic order, the outbound before the groups that
	// chose it, as the server's history export lists it.
	if len(row.Conn.ChainList) > 0 {
		out["chainList"] = trafficOrder(row.Conn.ChainList)
	}
	out["uplinkTotal"] = strconv.FormatInt(row.UpTotal, 10)
	out["downlinkTotal"] = strconv.FormatInt(row.DownTotal, 10)
	if rates {
		out["uplinkRate"], out["downlinkRate"] = row.UpRate, row.DownRate
	}
	out["peakUplinkRate"], out["peakDownlinkRate"] = row.PeakUp, row.PeakDown
	if row.ClosedAt != 0 {
		out["closedAt"] = row.ClosedAt
	} else {
		out["closedAt"] = nil
	}
	return out
}

func (m *connMonitor) detail(c *ui.Context, d *connDerived, row *Row, now time.Time) {
	k := kit.T(c)
	conn := &row.Conn
	state := locales.ConnStateActive()
	switch {
	case conn.Rejected():
		state = locales.CommonRejected()
	case row.Closed():
		state = locales.CommonClosed()
	}
	icon := func() { m.rowIcon(c, d, conn, 40) }
	kit.ScrollingInspector(c, hostName(conn), state+" · "+upperOr(conn.Network, locales.CommonConnection()), icon, nil, m.closeInspector, func() {
		if !row.Closed() {
			canTerminate := m.loaded && m.streamErr == "" && !m.paused
			kit.Button(c, locales.ConnCloseThis(), kit.ButtonOptions{Variant: kit.Danger, Small: true, Icon: kit.SymTrash2, Disabled: m.busy || !canTerminate}).
				FillWidth().OnClick(func() { m.terminate(conn.ID) })
		}
		ipVersion := "—"
		switch conn.IPVersion {
		case 6:
			ipVersion = "IPv6"
		case 4:
			ipVersion = "IPv4"
		}
		p := connProcess(d, conn)
		kit.Section(c, locales.CommonConnection(), nil, func() {
			if conn.Domain != "" {
				root := ruleactions.RootDomain(conn.Domain)
				m.linkedProperty(c, env.PageUsage, locales.CommonHost(), hostName(conn), locales.CommonUsage(), locales.ConnShowUsageFor(root), func() {
					m.env.Navigate(env.PageUsage, env.UsageView{Group: "host", Filters: map[string]string{"rootDomain": root}})
				})
			} else {
				property(c, locales.CommonHost(), hostName(conn))
			}
			property(c, locales.CommonIPVersion(), ipVersion)
			kit.NamedProperty(c, locales.CommonSourceAddress(), firstNonEmpty(conn.Source, "—"), sourceName(m.sourceNames(), conn.Source))
			property(c, locales.CommonDestination(), conn.Destination)
			m.tags.property(c, m.tags.inbound(), conn.Inbound, firstNonEmpty(conn.Inbound, "—")+" · "+firstNonEmpty(conn.InboundType, "—"))
			property(c, locales.CommonNetwork(), connectionNetworkText(conn))
			switch conn.Mitm {
			case api.MitmFailed:
				property(c, locales.ConnFailureReason(), mitmReasonText(conn.MitmError))
			case api.MitmSkipped:
				if conn.MitmError != "" {
					property(c, locales.ConnSkipReason(), mitmReasonText(conn.MitmError))
				}
			}
			switch {
			case conn.HTTPRequests > 0 && !m.noHTTP && m.env.CanNavigate(env.PageConnections):
				kit.LinkProperty(c, locales.ConnHttpRequests(), kit.Count(int(conn.HTTPRequests)), locales.ConnShowHttpRequests(), func() {
					m.env.Navigate(env.PageConnections, env.ConnectionsView{HTTPConnection: conn.ID})
				})
			case conn.HTTPRequests > 0:
				property(c, locales.ConnHttpRequests(), kit.Count(int(conn.HTTPRequests)))
			case conn.Intercepted():
				property(c, locales.ConnHttpRequests(), "0")
			}
			property(c, locales.ConnEstablishedAt(), formatConnectionDetailTime(int64(conn.CreatedAt), row.ClosedAt, now))
			if row.Closed() && !conn.Rejected() {
				property(c, locales.ConnClosedAt(), formatConnectionDateTime(row.ClosedAt))
			}
			if conn.Rejected() {
				property(c, locales.ConnRejectCount(), kit.Count(int(conn.RejectCount)))
			}
		})
		kit.Section(c, locales.ConsoleRoute(), nil, func() {
			m.ruleProperty(c, conn)
			if conn.Rejected() {
				property(c, locales.CommonOutbound(), locales.CommonReject())
			} else {
				m.tags.property(c, locales.CommonOutbound(), conn.Outbound, firstNonEmpty(conn.Outbound, "—")+" · "+firstNonEmpty(conn.OutboundType, "—"))
			}
			if !conn.Rejected() {
				property(c, locales.ConnChain(), pathDetail(m.tags.path(m.path(conn))))
			}
		})
		kit.Section(c, locales.ConnProcessAndUsage(), nil, func() {
			switch name := processName(conn); {
			case p.PID > 0 && name != "" && m.env.CanNavigate(env.PageProcesses):
				kit.LinkProperty(c, locales.CommonProcess(), name, locales.ConnShowInProcesses(name), func() { m.env.Navigate(env.PageProcesses, p.PID) })
			default:
				property(c, locales.CommonProcess(), name)
			}
			pid, path, user := 0, "", conn.User
			if info := conn.ProcessInfo; info != nil {
				pid, path = info.ProcessID, info.ProcessPath
				user = firstNonEmpty(user, info.UserName)
			}
			if pid != 0 {
				m.pidLink(c, pid)
			} else {
				property(c, "PID", "—")
			}
			if path != "" {
				m.linkedProperty(c, env.PageUsage, locales.CommonPath(), path, locales.CommonUsage(), locales.ConnShowProcessUsage(), func() { m.processUsage(path) })
			} else {
				property(c, locales.CommonPath(), path)
			}
			property(c, locales.CommonUser(), user)
			property(c, locales.CommonUpload(), kit.Bytes(float64(row.UpTotal)))
			property(c, locales.CommonDownload(), kit.Bytes(float64(row.DownTotal)))
			if !conn.Rejected() {
				property(c, locales.ConnPeakUpload(), kit.Bytes(row.PeakUp)+"/s")
				property(c, locales.ConnPeakDownload(), kit.Bytes(row.PeakDown)+"/s")
			}
		})
		if m.ruleActions() {
			target := ruleTarget(d, conn)
			kit.Button(c, locales.CommonAddToRule(), kit.ButtonOptions{Small: true, Icon: kit.SymRoute, Disabled: !ruleactions.Available(m.store, target)}).
				FillWidth().PopoverMenuButton(func(menu *ui.Menu) { ruleactions.Items(menu, m.env, m.store, target) })
		}
		label := locales.ConnCopyDetails()
		if m.copied {
			label = locales.ConnDetailsCopied()
		}
		kit.Button(c, label, kit.ButtonOptions{Small: true, Icon: kit.SymCopy}).FillWidth().OnClick(func() {
			shown := *row
			shown.Conn = shownConnection(row.Conn, m.tags.shadows.get())
			raw, _ := json.MarshalIndent(detailJSON(&shown, false), "", "  ")
			c.WriteClipboard(string(raw))
			m.copied = true
		})
		ui.Text(c, "ID "+conn.ID).FontSize(10).Font(kit.MonoFont).TextColor(k.Label4).Selectable()
	})
}

// property is a key-value row showing "—" for an empty value.
func property(c *ui.Context, label, value string) {
	kit.Property(c, label, firstNonEmpty(value, "—"))
}

// ruleProperty is the Rule row: a rule of the route table, or the default
// outbound, linking to its row in Routing.
func (m *connMonitor) ruleProperty(c *ui.Context, conn *api.Connection) {
	rule := ruleText(conn)
	if !m.env.CanNavigate(env.PageRoute) {
		property(c, locales.CommonRule(), m.tags.rule(rule))
		if conn.CoreRule != "" && conn.CoreRule != rule {
			property(c, locales.ConnCoreRule(), m.tags.rule(conn.CoreRule))
		} else if conn.CoreRule != "" {
			property(c, locales.ConnCoreRule(), locales.ConnCoreRuleUnnumbered())
		}
		return
	}
	if conn.RuleID == "" && locales.Matches(rule, locales.Messages.CommonDefaultOutbound) {
		kit.LinkProperty(c, locales.CommonRule(), rule, locales.ConnShowDefaultOutbound(), func() {
			m.env.Navigate(env.PageRoute, env.RouteRule{Owner: finalOwner(conn), Section: "route", Final: true})
		})
		return
	}
	if conn.RuleID == "" || rule == "" {
		property(c, locales.CommonRule(), rule)
		// An unnamed rule shows what the core reported: "#<index> …" from a
		// core that numbers rules, which the applied rule map lacks.
		if conn.CoreRule != "" && conn.CoreRule != rule {
			property(c, locales.ConnCoreRule(), conn.CoreRule)
		} else if conn.CoreRule != "" {
			property(c, locales.ConnCoreRule(), locales.ConnCoreRuleUnnumbered())
		}
		return
	}
	target := env.RouteRule{ID: conn.RuleID, Owner: conn.RuleOwner, Section: conn.RuleSection}
	kit.LinkProperty(c, locales.CommonRule(), rule, locales.ConnShowRuleInRoutes(rule), func() { m.env.Navigate(env.PageRoute, target) })
}

// finalOwner is the scope whose default outbound carried conn: the one
// its rule names, or Other Devices for route.final ("route", or no owner
// from an older record).
func finalOwner(conn *api.Connection) string {
	if owner := conn.RuleOwner; owner != "" && owner != "route" {
		return owner
	}
	return model.OtherDeviceID
}

// linkedProperty is a key-value row whose value is followed by a short
// accent link, such as Usage, to page; hint names the link. Without the
// page it is a plain row.
func (m *connMonitor) linkedProperty(c *ui.Context, page, label, value, link, hint string, open func()) {
	if !m.env.CanNavigate(page) {
		property(c, label, value)
		return
	}
	k := kit.T(c)
	kit.PropertyWith(c, label, func() {
		ui.Text(c, firstNonEmpty(value, "—")).FontSize(kit.FontTable).Selectable().Grow(1).MinWidth(0).Wrap()
		button := ui.ButtonBase(c).Label(hint).TextColor(k.AccentText).FontSize(kit.FontTable).Shrink(0)
		if button.Hovered() {
			button.Opacity(0.75)
		}
		button.Children(func() { ui.Text(c, link).SingleLine() })
		if button.Clicked() {
			open()
		}
	})
}

// pidLink is the PID row, opening the process in Processes.
func (m *connMonitor) pidLink(c *ui.Context, pid int) {
	if !m.env.CanNavigate(env.PageProcesses) {
		property(c, "PID", strconv.Itoa(pid))
		return
	}
	k := kit.T(c)
	kit.PropertyWith(c, "PID", func() {
		link := ui.ButtonBase(c).Label(fmt.Sprintf(locales.ConnShowPidInProcesses(), pid)).TextColor(k.AccentText).FontSize(kit.FontTable)
		if link.Hovered() {
			link.Opacity(0.75)
		}
		link.Children(func() { ui.Text(c, strconv.Itoa(pid)).FontFeatures("tnum") })
		if link.Clicked() {
			m.env.Navigate(env.PageProcesses, pid)
		}
	})
}

func (m *connMonitor) groupDetail(c *ui.Context, group *node, missing bool) {
	k := kit.T(c)
	subtitle := fmt.Sprintf(locales.ConnGroupSubtitle(), kit.Count(group.Count), kit.Count(group.ProcessCount))
	icon := func() { m.icons.processIcon(c, groupIcon(group.Process), 40) }
	if domainGroupKey(group.Key) {
		icon = func() { m.domainGroupIcon(c, group.Key, group.Label, 40) }
	}
	kit.ScrollingInspector(c, groupLabel(group.Key, group.Label), subtitle, icon, nil, func() { m.groupDetails = false }, func() {
		if missing {
			ui.Text(c, locales.ConnGroupStale()).FontSize(kit.FontTable).TextColor(k.Label3)
		}
		kit.Section(c, locales.ConnUsageSummary(), nil, func() {
			property(c, locales.ConnUploadSpeed(), kit.Rate(group.Totals.UpRate))
			property(c, locales.ConnDownloadSpeed(), kit.Rate(group.Totals.DownRate))
			property(c, locales.ConnUploaded(), kit.Bytes(float64(group.Totals.UpTotal)))
			property(c, locales.ConnDownloaded(), kit.Bytes(float64(group.Totals.DownTotal)))
			property(c, locales.ConnEarliest(), formatConnectionDateTime(group.CreatedAt))
		})
		if !domainGroupKey(group.Key) {
			kit.Section(c, locales.CommonProcess(), nil, func() {
				property(c, locales.CommonName(), group.Process.Name)
				if group.Process.PID > 0 {
					m.pidLink(c, group.Process.PID)
				}
				property(c, locales.CommonPath(), firstNonEmpty(group.Process.AppPath, group.Process.Path))
				property(c, locales.ConnRelatedProcesses(), kit.Count(group.ProcessCount))
			})
		}
		kit.Section(c, locales.ConsoleRoute(), nil, func() {
			ui.Text(c, m.tags.shadows.replace(connectionGroupText(group, colRule))).FontSize(kit.FontTable).TextColor(k.Label3)
		})
	})
}

// connectionsCSV writes rows as CSV of the shown columns, with a BOM.
func connectionsCSV(rows []*Row, columns []Column) []byte {
	var buf bytes.Buffer
	buf.WriteString("\xef\xbb\xbf")
	quote := func(values []string) string {
		for i, v := range values {
			values[i] = `"` + strings.ReplaceAll(v, `"`, `""`) + `"`
		}
		return strings.Join(values, ",")
	}
	lines := make([]string, 0, len(rows)+1)
	header := make([]string, len(columns))
	for i, col := range columns {
		header[i] = columnLabels()[col]
	}
	lines = append(lines, quote(header))
	for _, row := range rows {
		values := make([]string, len(columns))
		for i, col := range columns {
			values[i] = columnText(row, col)
		}
		lines = append(lines, quote(values))
	}
	buf.WriteString(strings.Join(lines, "\r\n"))
	return buf.Bytes()
}

// connectionsJSON writes rows as JSON with their totals, rates and
// closing times.
func connectionsJSON(rows []*Row) []byte {
	out := make([]map[string]any, len(rows))
	for i, row := range rows {
		out[i] = detailJSON(row, true)
	}
	raw, _ := json.MarshalIndent(out, "", "  ")
	return raw
}

func joinComma(values []string) string { return strings.Join(values, ", ") }
