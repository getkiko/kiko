package emit_test

import (
	"reflect"
	"strings"
	"testing"

	"github.com/getkiko/kiko/app/mygo/internal/emit"
	"github.com/getkiko/kiko/app/mygo/internal/model"
)

// findLeaf is the emitted rule, or nested rule, holding key.
func findLeaf(v any, key string) map[string]any {
	switch v := v.(type) {
	case map[string]any:
		if _, ok := v[key]; ok {
			return v
		}
		for _, x := range v {
			if found := findLeaf(x, key); found != nil {
				return found
			}
		}
	case []any:
		for _, x := range v {
			if found := findLeaf(x, key); found != nil {
				return found
			}
		}
	}
	return nil
}

func dnsConditionDoc(d *model.Doc, match map[string]any) *model.Doc {
	d.DNS.Rules = append(d.DNS.Rules, &model.DNSRule{ID: "cond", Name: "条件", DeviceID: model.LocalDeviceID,
		GroupID: model.DNSGroupsOf(d, model.LocalDeviceID)[0].ID, Enabled: true, Action: model.ActionRoute,
		Server: model.Some(dnsServerTagged(d, "dns-cn").ID), Match: map[string]any{},
		ConditionTree: &model.Condition{Kind: model.ConditionGroup, Mode: "and", Rules: []*model.Condition{{Kind: model.ConditionMatch, Match: match}}}})
	return d
}

// A DNS rule's traffic conditions convert as a route rule's: inbound IDs
// to tags, ports validated, user IDs as numbers, Kiko's own keys dropped.
func TestEmitDNSRuleTrafficConditions(t *testing.T) {
	d := doc()
	in := d.Inbounds[0]
	d = dnsConditionDoc(d, map[string]any{
		"inbound":             []any{in.ID},
		"process_name":        []any{"curl"},
		"port":                []any{"53"},
		"port_range":          []any{"1000:2000"},
		"source_port":         []any{"5353"},
		"user_id":             []any{"1000"},
		"wifi_ssid":           []any{"Home"},
		"query_dnssec":        true,
		"query_client_subnet": []any{"203.0.113.0/24"},
		"query_type":          []any{"A", "AAAA"},
		"package_apps":        true,
		"domain_suffix":       []any{"example.com"},
	})
	r := emit.Emit(d, emit.Options{})
	if len(r.Errors) != 0 {
		t.Fatalf("errors %v", r.Errors)
	}
	leaf := findLeaf(r.Config["dns"], "process_name")
	if leaf == nil {
		t.Fatalf("no DNS rule with the process in %v", r.Config["dns"])
	}
	want := map[string]any{
		"inbound":             []any{in.Tag},
		"process_name":        []any{"curl"},
		"port":                []any{float64(53)},
		"port_range":          []any{"1000:2000"},
		"source_port":         []any{float64(5353)},
		"user_id":             []any{float64(1000)},
		"wifi_ssid":           []any{"Home"},
		"query_dnssec":        true,
		"query_client_subnet": []any{"203.0.113.0/24"},
		"query_type":          []any{"A", "AAAA"},
		"domain_suffix":       []any{"example.com"},
	}
	if !reflect.DeepEqual(leaf, want) {
		t.Fatalf("leaf\n%v\nwant\n%v", leaf, want)
	}
}

// A stored match's invalid ports are skipped with a warning naming the
// DNS rule.
func TestEmitDNSRuleInvalidPort(t *testing.T) {
	d := doc()
	d.DNS.Rules = append(d.DNS.Rules, &model.DNSRule{ID: "legacy", Name: "旧端口", DeviceID: model.LocalDeviceID,
		GroupID: model.DNSGroupsOf(d, model.LocalDeviceID)[0].ID, Enabled: true, Action: model.ActionRoute,
		Server: model.Some(dnsServerTagged(d, "dns-cn").ID), Match: map[string]any{"port": []any{"53", "bad"}}})
	r := emit.Emit(d, emit.Options{})
	if !slicesContains(r.Warnings, "DNS 规则包含无效目标端口，已跳过：bad") {
		t.Fatalf("warnings %v errors %v", r.Warnings, r.Errors)
	}
	if leaf := findLeaf(r.Config["dns"], "port"); leaf == nil || !reflect.DeepEqual(leaf["port"], []any{float64(53)}) {
		t.Fatalf("port leaf %v", leaf)
	}
}

// An inbound condition whose inbounds are all disabled fails as a route
// rule's does, and the rule needs fixing in the table.
func TestEmitDNSRuleInboundGone(t *testing.T) {
	d := doc()
	in := d.Inbounds[0]
	d = dnsConditionDoc(d, map[string]any{"inbound": []any{in.ID}, "domain_suffix": []any{"example.com"}})
	d.Inbounds[0].Enabled = false
	r := emit.Emit(d, emit.Options{})
	if !slicesContains(r.Errors, "DNS 规则引用的入站均已删除或停用，请修改规则") {
		t.Fatalf("errors %v", r.Errors)
	}
	if findLeaf(r.Config["dns"], "inbound") != nil {
		t.Fatal("a dropped inbound condition was emitted")
	}
	var rule *model.DNSRule
	for _, x := range d.DNS.Rules {
		if x.ID == "cond" {
			rule = x
		}
	}
	if !model.HasInvalidDNSRuleReferences(d, rule) {
		t.Fatal("a DNS rule naming a disabled inbound is valid")
	}
	d.Inbounds = d.Inbounds[1:]
	if !model.HasInvalidDNSRuleReferences(d, rule) {
		t.Fatal("a DNS rule naming a deleted inbound is valid")
	}
}

// The DNS rule keeps its own conversions: one rule set as a string, DNS
// servers as preferred, and a missing rule set named for a DNS rule.
func TestEmitDNSRuleKeepsItsConversions(t *testing.T) {
	d := dnsConditionDoc(doc(), map[string]any{"rule_set": []any{"missing-set"}, "domain_suffix": []any{"example.com"}})
	r := emit.Emit(d, emit.Options{})
	if !slices2Contains(r.Errors, "DNS 规则引用的规则集「missing-set」缺失或尚未拉取") {
		t.Fatalf("errors %v", r.Errors)
	}
}

func slices2Contains(list []string, prefix string) bool {
	for _, s := range list {
		if strings.HasPrefix(s, prefix) {
			return true
		}
	}
	return false
}

// A stored DNS match keeps only what the core's DNS rules take: valid
// client subnets, TCP or UDP, no traffic-only fields; a preferred_by whose
// servers are all gone fails rather than widening the rule.
func TestEmitDNSRuleDropsWhatTheCoreRejects(t *testing.T) {
	d := doc()
	d.DNS.Rules = append(d.DNS.Rules, &model.DNSRule{ID: "legacy", Name: "旧条件", DeviceID: model.LocalDeviceID,
		GroupID: model.DNSGroupsOf(d, model.LocalDeviceID)[0].ID, Enabled: true, Action: model.ActionRoute,
		Server: model.Some(dnsServerTagged(d, "dns-cn").ID), Match: map[string]any{
			"query_client_subnet": []any{"203.0.113.0/24", "203.0.113.0/33", "foo"},
			"network":             []any{"tcp", "icmp"},
			"client":              []any{"chromium"},
			"domain_suffix":       []any{"legacy.example"},
		}})
	r := emit.Emit(d, emit.Options{})
	leaf := findLeaf(r.Config["dns"], "query_client_subnet")
	want := map[string]any{"query_client_subnet": []any{"203.0.113.0/24"}, "network": []any{"tcp"}, "domain_suffix": []any{"legacy.example"}}
	if !reflect.DeepEqual(leaf, want) {
		t.Fatalf("leaf %v", leaf)
	}
	for _, w := range []string{"DNS 规则包含无效的查询客户端子网，已跳过：203.0.113.0/33、foo", "DNS 规则只匹配 TCP 或 UDP，已跳过：icmp", "DNS 规则不支持条件「客户端类型」，已跳过"} {
		if !slicesContains(r.Warnings, w) {
			t.Errorf("warnings %v lack %q", r.Warnings, w)
		}
	}

	d = dnsConditionDoc(doc(), map[string]any{"preferred_by": []any{"gone"}, "domain_suffix": []any{"example.com"}})
	r = emit.Emit(d, emit.Options{})
	if !slicesContains(r.Errors, "DNS 规则的首选 DNS 服务器均已删除或停用，请修改规则") {
		t.Fatalf("errors %v", r.Errors)
	}
	if findLeaf(r.Config["dns"], "preferred_by") != nil {
		t.Fatal("a preferred_by without servers was emitted")
	}
}
