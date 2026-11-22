package routes

import (
	"testing"

	"github.com/getkiko/kiko/app/mygo/internal/model"
	"github.com/getkiko/kiko/app/mygo/internal/testkit"
)

// The DNS rule editor offers the traffic rule's conditions, in the same
// sections, with the query's own; the client type the core's DNS rules
// lack and the Android app off Android stay out.
func TestDNSEditorOffersTrafficConditions(t *testing.T) {
	doc := fixtureDoc()
	in := doc.Inbounds[0]
	doc.DNS.Rules[0].ConditionTree.Rules = append(doc.DNS.Rules[0].ConditionTree.Rules,
		&model.Condition{Kind: model.ConditionMatch, Match: map[string]any{"inbound": anyList([]string{in.ID})}})
	f := newFixtureDoc(t, doc, nil)
	// Tall enough for the whole editor, Advanced Matching open.
	f.tt.SetSize(1280, 2000)
	testkit.UntilText(t, f.tt, "Apple 服务")
	f.click("DNS 分流")
	f.tt.Frame()
	f.w.openRule(f.w.doc(), "d-cn")
	f.tt.Frame()
	for _, text := range []string{"来源端口", "目标端口", "查询类型", "传输协议", "接入入口", in.Tag, "规则集", "进程", "高级匹配"} {
		if !f.tt.HasText(text) {
			t.Fatalf("no %q in %q", text, f.tt.Texts())
		}
	}
	f.click("高级匹配")
	f.tt.Frame()
	for _, text := range []string{"认证用户", "系统用户", "用户 ID", "Wi-Fi", "按流量计费网络", "接口地址", "首选 DNS", "请求 DNSSEC", "查询客户端子网"} {
		if !f.tt.HasText(text) {
			t.Fatalf("no %q under Advanced Matching in %q", text, f.tt.Texts())
		}
	}
	for _, text := range []string{"客户端类型", "Android 应用", "目标 IP 地址"} {
		if f.tt.HasText(text) {
			t.Fatalf("%q offered for a DNS rule", text)
		}
	}
	f.snapshot("dns-rule-editor-light.png", false)
}

// The local test decides a DNS rule's traffic conditions as a traffic
// rule's: the inbound, process and port facts of the sample.
func TestDNSPolicyMatchesTrafficConditions(t *testing.T) {
	doc := baseTestDoc()
	doc.DNS.Rules = []*model.DNSRule{dnsRule("cond", func(r *model.DNSRule) {
		r.ConditionTree = &model.Condition{Kind: model.ConditionGroup, Mode: "and", Rules: []*model.Condition{
			matchLeaf(map[string]any{"inbound": strs("mixed")}),
			matchLeaf(map[string]any{"process_name": strs("curl")}),
			matchLeaf(map[string]any{"port": strs("53"), "port_range": strs("1000:2000")}),
		}}
	})}
	facts := map[string]string{"process_name": "curl", "port": "1500"}
	if r := testDNSPolicy(doc, policyTestInput{deviceID: "local", inboundID: "mixed", domain: "a.example", facts: facts}); r.decision != decisionMatched || r.rule.ID != "cond" {
		t.Fatalf("matched %+v", r)
	}
	if r := testDNSPolicy(doc, policyTestInput{deviceID: "local", inboundID: "other", domain: "a.example", facts: facts}); r.decision != decisionDefault {
		t.Fatalf("another inbound %+v", r)
	}
	if r := testDNSPolicy(doc, policyTestInput{deviceID: "local", inboundID: "mixed", domain: "a.example", facts: map[string]string{"process_name": "wget", "port": "1500"}}); r.decision != decisionDefault {
		t.Fatalf("another process %+v", r)
	}
	if r := testDNSPolicy(doc, policyTestInput{deviceID: "local", inboundID: "mixed", domain: "a.example"}); r.decision != decisionUnknown {
		t.Fatalf("without facts %+v", r)
	}
}

// The local test applies the resolve rule of an inbound resolving domains
// first, as the emitter places it; other inbounds go without.
func TestRoutePolicyAppliesInboundResolve(t *testing.T) {
	doc := baseTestDoc()
	doc.Inbounds[0].Fields[model.InboundResolveKey] = true
	doc.Route.Rules = []*model.RouteRule{routeRule("example", func(r *model.RouteRule) {
		r.Outbound = model.Some("proxy")
		r.Match = map[string]any{"domain_suffix": strs("example.com")}
	})}
	r := testRoutePolicy(doc, policyTestInput{deviceID: "local", inboundID: "mixed", domain: "api.example.com"})
	if r.decision != decisionMatched || r.rule.ID != "example" || len(r.appliedRuleNames) != 1 || r.appliedRuleNames[0] != "解析域名 · mixed-in" {
		t.Fatalf("%+v", r)
	}
	if r := testRoutePolicy(doc, policyTestInput{deviceID: "local", domain: "api.example.com"}); len(r.appliedRuleNames) != 0 {
		t.Fatalf("without the inbound %+v", r)
	}
}
