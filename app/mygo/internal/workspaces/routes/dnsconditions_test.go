package routes

import (
	"strings"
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

// The table and the editor's match preview name inbounds by tag, for
// traffic and DNS rules, marking a disabled one unavailable and a deleted
// one deleted.
func TestInboundConditionShowsTag(t *testing.T) {
	doc := fixtureDoc()
	in := doc.Inbounds[0]
	inbound := &model.Condition{Kind: model.ConditionMatch, Match: map[string]any{"inbound": anyList([]string{in.ID, "in_gone"})}}
	doc.DNS.Rules[0].ConditionTree.Rules = append(doc.DNS.Rules[0].ConditionTree.Rules, inbound)
	apple := findRule(doc, "r-apple")
	apple.ConditionTree.Rules = append(apple.ConditionTree.Rules, model.CloneCondition(inbound))
	f := newFixtureDoc(t, doc, nil)
	testkit.UntilText(t, f.tt, "Apple 服务")
	want := "接入入口 " + in.Tag + ", in_gone（已删除）"
	if !f.tt.HasText(want) || f.tt.HasText(in.ID) {
		t.Fatalf("traffic summary lacks %q: %q", want, f.tt.Texts())
	}
	f.w.openRule(f.w.doc(), "r-apple")
	f.tt.Frame()
	// The preview is the condition in brackets.
	preview := func() bool {
		for _, text := range f.tt.Texts() {
			if strings.HasPrefix(text, "（") && strings.Contains(text, want) && !strings.Contains(text, in.ID) {
				return true
			}
		}
		return false
	}
	if !preview() {
		t.Fatalf("traffic preview: %q", f.tt.Texts())
	}
	f.w.closeEditor()
	f.click("DNS 分流")
	f.tt.Frame()
	if !f.tt.HasText(want) || f.tt.HasText(in.ID) {
		t.Fatalf("DNS summary lacks %q: %q", want, f.tt.Texts())
	}
	f.w.openRule(f.w.doc(), "d-cn")
	f.tt.Frame()
	if !preview() {
		t.Fatalf("DNS preview: %q", f.tt.Texts())
	}
}

func TestReferenceName(t *testing.T) {
	doc := baseTestDoc()
	doc.Inbounds = append(doc.Inbounds, &model.Inbound{Entity: model.Entity{ID: "off", Tag: "off-in"}, Kind: "inbound", Type: "socks", Fields: model.Fields{}})
	doc.Endpoints = append(doc.Endpoints, &model.Endpoint{Entity: model.Entity{ID: "ep", Tag: "tailnet", Enabled: true}, Type: "tailscale", Fields: model.Fields{}})
	cases := []struct {
		dns        bool
		key, value string
		want       string
	}{
		{false, "inbound", "mixed", "mixed-in"},
		{false, "inbound", "mixed-in", "mixed-in"},
		{false, "inbound", "off", "off-in · 当前不可用"},
		{false, "inbound", "gone", "gone（已删除）"},
		{false, "inbound", "ep", "tailnet"},
		{false, "inbound", "tailnet", "tailnet"},
		{false, "preferred_by", "proxy", "代理"},
		{true, "preferred_by", "dns1", "公共 DNS"},
		{true, "preferred_by", "proxy", "proxy（已删除）"},
	}
	for _, c := range cases {
		if got, ok := model.ReferenceName(doc, c.dns, c.key, c.value); !ok || got != c.want {
			t.Errorf("%s %s: %q %v, want %q", c.key, c.value, got, ok, c.want)
		}
	}
	if _, ok := model.ReferenceName(doc, false, "domain", "mixed"); ok {
		t.Error("a domain named as a reference")
	}
}

// A query client subnet is checked as the other address fields are.
func TestQueryClientSubnetValidated(t *testing.T) {
	for _, bad := range []string{"203.0.113.0/33", "foo"} {
		tree := &model.Condition{Kind: model.ConditionGroup, Mode: "and", Rules: []*model.Condition{
			matchLeaf(map[string]any{"query_client_subnet": strs("203.0.113.0/24", bad)})}}
		if model.ValidateCondition(tree, false) == "" {
			t.Errorf("%s accepted", bad)
		}
	}
	tree := &model.Condition{Kind: model.ConditionGroup, Mode: "and", Rules: []*model.Condition{
		matchLeaf(map[string]any{"query_client_subnet": strs("203.0.113.0/24", "2001:db8::/32", "198.51.100.7")})}}
	if problem := model.ValidateCondition(tree, false); problem != "" {
		t.Errorf("valid subnets: %s", problem)
	}
}
