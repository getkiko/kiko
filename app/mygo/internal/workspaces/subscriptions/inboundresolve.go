package subscriptions

import (
	"strings"

	"github.com/egoist/mygo/ui"
	"github.com/getkiko/kiko/app/mygo/internal/kit"
	"github.com/getkiko/kiko/app/mygo/internal/model"
	"github.com/getkiko/kiko/app/mygo/locales"
)

// resolveStrategies are the strategies of an inbound resolving domains
// first, as the DNS server editor names them.
var resolveStrategies = locales.Lazy(func() []kit.Option {
	return []kit.Option{
		{Value: "", Label: locales.CommonDefault()},
		{Value: "prefer_ipv4", Label: locales.DnsPreferIPv4()},
		{Value: "prefer_ipv6", Label: locales.DnsPreferIPv6()},
		{Value: "ipv4_only", Label: locales.DnsIPv4Only()},
		{Value: "ipv6_only", Label: locales.DnsIPv6Only()},
	}
})

// resolveFields edit "Resolve domains first, always connect by IP" of a
// SOCKS, HTTP or mixed inbound: a switch with its hint and, while on, the
// strategy and the DNS server.
func (e *inEditor) resolveFields(c *ui.Context, doc *model.Doc) {
	in := e.draft
	if !model.InboundResolveSupported(in.Type) {
		return
	}
	k := kit.T(c)
	on := model.InboundResolves(in)
	ui.Column(c.Key("resolve")).Gap(10).Shrink(0).Children(func() {
		ui.Row(c).MinHeight(kit.ControlHeight).Gap(12).Shrink(0).Children(func() {
			ui.Column(c).Grow(1).MinWidth(0).Gap(1).Children(func() {
				ui.Text(c, locales.SubResolveDomains()).FontSize(kit.FontBody).Wrap()
				ui.Text(c, locales.SubResolveDomainsHint()).FontSize(kit.FontCaption).TextColor(k.Label3).Wrap()
			})
			if kit.Switch(c, &on, locales.SubResolveDomains()).Changed() {
				if in.Fields == nil {
					in.Fields = model.Fields{}
				}
				if on {
					in.Fields[model.InboundResolveKey] = true
				} else {
					for _, key := range []string{model.InboundResolveKey, model.InboundResolveStrategyKey, model.InboundResolveServerKey} {
						delete(in.Fields, key)
					}
				}
			}
		})
		if !on {
			return
		}
		strategy, _ := in.Fields[model.InboundResolveStrategyKey].(string)
		var strategies []kit.Option
		for _, o := range resolveStrategies() {
			if doc.IPv6Enabled || !strings.Contains(o.Value, "ipv6") || o.Value == strategy {
				strategies = append(strategies, o)
			}
		}
		server := model.InboundResolveServer(in)
		servers := []kit.Option{{Value: "", Label: locales.SubResolveServerRules()}}
		listed := server == ""
		for _, s := range doc.DNS.Servers {
			if s.Enabled && s.Type != "fakeip" {
				servers = append(servers, kit.Option{Value: s.ID, Label: s.Tag})
				listed = listed || s.ID == server
			}
		}
		if !listed {
			tag := server
			if s := model.DNSServerByID(doc, server); s != nil && s.Tag != "" {
				tag = s.Tag
			}
			servers = append(servers, kit.Option{Value: server, Label: locales.SubResolveServerGone(tag)})
		}
		ui.Grid(c).Columns(2).Gap(12).FillWidth().Shrink(0).Children(func() {
			ui.Column(c).Gap(5).MinWidth(0).Children(func() {
				fieldLabel(c, locales.SubResolveStrategy())
				if kit.Select(c, "resolve-strategy", &strategy, strategies, kit.SelectOptions{Label: locales.SubResolveStrategy()}).Changed() {
					setOrDelete(in.Fields, model.InboundResolveStrategyKey, strategy)
				}
			})
			ui.Column(c).Gap(5).MinWidth(0).Children(func() {
				fieldLabel(c, locales.SubResolveServer())
				if kit.Select(c, "resolve-server", &server, servers, kit.SelectOptions{Label: locales.SubResolveServer()}).Changed() {
					setOrDelete(in.Fields, model.InboundResolveServerKey, server)
				}
			})
		})
	})
}

// setOrDelete sets key to value, or deletes it for "". The fields are
// never nil here: the switch made them.
func setOrDelete(fields model.Fields, key, value string) {
	if value == "" {
		delete(fields, key)
	} else {
		fields[key] = value
	}
}
