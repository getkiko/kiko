package emit

import (
	"os"
	"regexp"
	"slices"
	"strings"
	"testing"
)

// dnsRuleKeys follows the core's DefaultDNSRule fields, less the
// deprecated ones and outbound, which the core's schema omits.
func TestDNSRuleKeysFollowTheCore(t *testing.T) {
	raw, err := os.ReadFile("../../../../core/option/rule_dns.go")
	if err != nil {
		t.Skip("no core source:", err)
	}
	text := string(raw)
	start := strings.Index(text, "type RawDefaultDNSRule struct {")
	if start < 0 {
		t.Fatal("no RawDefaultDNSRule")
	}
	body := text[start:]
	body = body[:strings.Index(body, "\n}")]
	var core []string
	for _, line := range strings.Split(body, "\n") {
		if strings.Contains(line, `schema:"omit"`) {
			continue
		}
		if m := regexp.MustCompile(`json:"([a-z_]+)`).FindStringSubmatch(line); m != nil {
			core = append(core, m[1])
		}
	}
	slices.Sort(core)
	ours := slices.Clone(dnsRuleKeys)
	slices.Sort(ours)
	if !slices.Equal(core, ours) {
		t.Fatalf("core %v\nours %v", core, ours)
	}
}
