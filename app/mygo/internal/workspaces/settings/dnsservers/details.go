package dnsservers

import (
	"github.com/egoist/mygo/ui"
	"github.com/getkiko/kiko/app/mygo/internal/kit"
	"github.com/getkiko/kiko/app/mygo/internal/model"
	"github.com/getkiko/kiko/app/mygo/internal/schema/jsv"
	"github.com/getkiko/kiko/app/mygo/locales"
)

// detailsDialog shows a server's details: state, references and TLS.
func (s *Section) detailsDialog(c *ui.Context, doc *model.Doc) {
	server := model.DNSServerByID(doc, s.details)
	if server == nil {
		s.detailsOpen = false
	}
	wasOpen := s.detailsOpen
	title := locales.DnsServerDetails()
	if server != nil && server.Tag != "" {
		title = server.Tag
	}
	kit.Dialog(c, &s.detailsOpen, title, 0, func() {
		if server == nil {
			return
		}
		kit.Section(c, locales.CommonServer(), nil, func() {
			kit.PropertyWith(c, locales.CommonStatus(), func() {
				if server.Enabled {
					kit.Status(c, locales.CommonEnabled(), kit.SuccessTone)
				} else {
					kit.Status(c, locales.CommonDisabled(), kit.Neutral)
				}
			})
			kit.Property(c, locales.CommonName(), server.Tag)
			kit.Property(c, locales.CommonProtocol(), protocolLabel(server.Type))
			kit.Property(c, locales.CommonAddress(), serverEndpoint(server))
		}).Margin(0, 0, 6)
		kit.Section(c, locales.DnsReferences(), nil, func() {
			kit.Property(c, locales.DnsRoutingRules(), locales.DnsRuleCount(itoa(ruleCount(doc, server.ID))))
			final := locales.DnsSetByRouting()
			if doc.DNS.Final.ID() == server.ID {
				final = locales.DnsCurrentServer()
			}
			kit.Property(c, locales.CommonFallbackDns(), final)
			resolver := locales.CommonCoreDefault()
			if server.DomainResolver.Valid() {
				resolver = locales.CommonRefNeedsFix()
				if target := model.DNSServerByID(doc, server.DomainResolver.ID()); target != nil && target.Tag != "" {
					resolver = target.Tag
				}
			}
			kit.Property(c, locales.CommonDomainResolver(), resolver)
		}).Margin(0, 0, 6)
		if model.IsTLSDNS(server.Type) {
			tls := tlsMap(server)
			kit.Section(c, locales.DnsSecureConnection(), nil, func() {
				kit.Property(c, locales.DnsEncryptedTransport(), protocolLabel(server.Type))
				name := locales.DnsUseServerAddress()
				if jsv.Truthy(tls["server_name"]) {
					name = jsv.String(tls["server_name"])
				}
				kit.Property(c, "Server Name", name)
				verify := locales.CommonEnabledState()
				if jsv.Truthy(tls["insecure"]) {
					verify = locales.CommonSkipped()
				}
				kit.Property(c, locales.DnsCertVerification(), verify)
			})
		}
	}, func() {
		if server == nil {
			return
		}
		kit.Button(c, locales.CommonCopyAddress(), kit.ButtonOptions{Icon: kit.SymCopy}).OnClick(func() { s.copyAddress(c, server) })
		kit.Button(c, locales.CommonEdit(), kit.ButtonOptions{Icon: kit.SymSlidersHorizontal, Variant: kit.Primary}).OnClick(func() {
			s.detailsOpen = false
			s.editor.openExisting(doc, server.ID)
		})
	})
	if wasOpen && !s.detailsOpen && !s.editor.open {
		s.focusServer(s.details, true)
	}
}
