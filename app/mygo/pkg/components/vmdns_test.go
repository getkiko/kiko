package components

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/getkiko/kiko/app/mygo/internal/emit"
	"github.com/getkiko/kiko/app/mygo/internal/model"
	"github.com/getkiko/kiko/app/mygo/locales"
)

func TestParseDNSAddress(t *testing.T) {
	for in, want := range map[string]string{
		"1.1.1.1":                      "udp://1.1.1.1",
		"udp://1.1.1.1:53":             "udp://1.1.1.1:53",
		"tcp://8.8.8.8":                "tcp://8.8.8.8",
		"https://dns.google/dns-query": "https://dns.google/dns-query",
		"tls://dns.google":             "tls://dns.google",
	} {
		if got, problem := ParseDNSAddress(in); got != want || problem != "" {
			t.Errorf("%s: %q %q, want %q", in, got, problem, want)
		}
	}
	if _, problem := ParseDNSAddress("ftp://x"); problem == "" {
		t.Error("ftp accepted")
	}
}

// vmDNSDoc is vmDoc with the VM's DNS server, asked through outbound.
func vmDNSDoc(t *testing.T, address, outbound string) (*Doc, *DNSRule, *DNSServer, *Inbound) {
	doc, _, in := vmDoc("out_ss")
	server, err := NewDNSServer(doc, "dns_vm", "vm-a dns", address)
	if err != nil {
		t.Fatal(err)
	}
	doc.DNS.Servers = append(doc.DNS.Servers, server)
	rule := NewInboundDNSRule(doc, "dr_vm", "vm-a", in.ID)
	SetDNSRuleTarget(rule, server.ID, outbound)
	doc.DNS.Rules = append(doc.DNS.Rules, rule)
	return doc, rule, server, in
}

// dnsSection is the emitted dns section, failing on errors.
func dnsSection(t *testing.T, doc *Doc) map[string]any {
	t.Helper()
	r := emit.Emit(doc, emit.Options{})
	if len(r.Errors) > 0 {
		t.Fatalf("errors %v", r.Errors)
	}
	dns, _ := r.Config["dns"].(map[string]any)
	return dns
}

// A VM's DNS rule asks its server through the VM's outbound (a shadow of
// the server with that detour) for the VM's inbound alone, and leaves the
// document's own first server and final as they were.
func TestInboundDNSRuleEmitted(t *testing.T) {
	plain, _, _ := vmDoc("out_ss")
	base := dnsSection(t, plain)
	doc, rule, server, in := vmDNSDoc(t, "udp://9.9.9.9:53", "out_ss")
	dns := dnsSection(t, doc)
	raw, _ := json.Marshal(dns)
	text := string(raw)
	shadow := "shadow " + server.Tag + " · 香港 SS"
	if !strings.Contains(text, `"inbound":["`+in.Tag+`"]`) || !strings.Contains(text, `"server":"`+shadow+`"`) {
		t.Fatalf("dns %s", text)
	}
	if !strings.Contains(text, `"tag":"`+shadow+`"`) || !strings.Contains(text, `"detour":"香港 SS"`) {
		t.Fatalf("no shadow server in %s", text)
	}
	firstTag := func(dns map[string]any) any { return dns["servers"].([]any)[0].(map[string]any)["tag"] }
	if firstTag(dns) != firstTag(base) || dns["final"] != base["final"] {
		t.Fatalf("first server or final moved: %v %v → %v %v", firstTag(base), base["final"], firstTag(dns), dns["final"])
	}
	SetDNSRuleTarget(rule, RejectTarget, "")
	raw, _ = json.Marshal(dnsSection(t, doc))
	if !strings.Contains(string(raw), `"action":"reject"`) {
		t.Fatalf("reject %s", raw)
	}
}

// DNSTargetProblem says what the emitter says of a DNS rule's target.
func TestDNSTargetProblem(t *testing.T) {
	doc, _, server, _ := vmDNSDoc(t, "udp://9.9.9.9:53", "out_ss")
	var local string
	for _, s := range doc.DNS.Servers {
		if s.Type == "local" {
			local = s.ID
		}
	}
	off := outboundOf("out_off", "socks", "停用", model.Fields{"server": "192.0.2.1", "server_port": 1080.0})
	off.Enabled = false
	doc.Outbounds = append(doc.Outbounds, off)
	for _, c := range []struct {
		server, detour string
		ok             bool
	}{
		{server.ID, "out_ss", true},
		{server.ID, "", true},
		{RejectTarget, "", true},
		{"dns_gone", "", false},
		{local, "out_ss", false},
		{server.ID, "out_off", false},
		{server.ID, "out_gone", false},
	} {
		if got := DNSTargetProblem(doc, c.server, c.detour); (got == "") != c.ok {
			t.Errorf("%s via %s: %q", c.server, c.detour, got)
		}
	}
	if got := DNSTargetProblem(doc, "dns_gone", ""); got != locales.EmitDnsServerGone("dns_gone") {
		t.Errorf("gone: %q", got)
	}
	// The caller's own rule asking the server through the turned off
	// outbound already does not hide that problem.
	rule := doc.DNS.Rules[len(doc.DNS.Rules)-1]
	SetDNSRuleTarget(rule, server.ID, "out_off")
	if got := DNSTargetProblem(doc, server.ID, "out_off"); got == "" {
		t.Error("own rule hides the problem")
	}
	if !rule.Enabled {
		t.Error("the document's rule turned off")
	}
}

// A server named by a host name resolves it with the document's local
// server, unless the document sets a default domain resolver.
func TestDNSServerResolver(t *testing.T) {
	doc := sampleDoc()
	doc.Route.DefaultDomainResolver = model.Ref{}
	var local string
	for _, s := range doc.DNS.Servers {
		if s.Type == "local" && s.Enabled {
			local = s.ID
		}
	}
	named, err := NewDNSServer(doc, "dns_a", "vm dns", "tls://dns.google")
	if err != nil || named.DomainResolver.ID() != local || local == "" || named.Detour.Set() {
		t.Fatalf("named %+v %v", named, err)
	}
	if DNSServerAddress(named) != "tls://dns.google" || named.Type != "tls" {
		t.Fatalf("address %q", DNSServerAddress(named))
	}
	ip, _ := NewDNSServer(doc, "dns_b", "vm dns", "1.1.1.1")
	if ip.DomainResolver.Set() || ip.Type != "udp" {
		t.Fatalf("ip %+v", ip)
	}
	doc.Route.DefaultDomainResolver = model.Some(local)
	if again, _ := NewDNSServer(doc, "dns_c", "vm dns", "tls://dns.google"); again.DomainResolver.Set() {
		t.Fatal("a resolver with the document's default")
	}
	if _, err := NewDNSServer(doc, "dns_d", "vm dns", "not a server"); err == nil {
		t.Fatal("a bad address accepted")
	}
}
