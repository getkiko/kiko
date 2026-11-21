package dnsservers

import (
	"github.com/getkiko/kiko/app/mygo/locales"
	"strings"

	"github.com/getkiko/kiko/app/mygo/internal/kit"
)

// dnsTypes are the resolver types the editor offers, in its order.
var dnsTypes = []string{"local", "udp", "tcp", "tls", "https", "quic", "h3", "hosts", "fakeip", "dhcp", "tailscale"}

// strategies are the query strategies with their labels.
var strategies = locales.Lazy(func() []struct {
	value string
	label string
} {
	return []struct{ value, label string }{
		{"", locales.CommonDefault()},
		{"prefer_ipv4", locales.DnsPreferIPv4()},
		{"prefer_ipv6", locales.DnsPreferIPv6()},
		{"ipv4_only", locales.DnsIPv4Only()},
		{"ipv6_only", locales.DnsIPv6Only()},
	}
})

// strategyOptions are the strategies a document offers: the IPv6 ones only
// with IPv6 on.
func strategyOptions(ipv6 bool) []kit.Option {
	var out []kit.Option
	for _, s := range strategies() {
		if ipv6 || !strings.Contains(s.value, "ipv6") {
			out = append(out, kit.Option{Value: s.value, Label: s.label})
		}
	}
	return out
}
