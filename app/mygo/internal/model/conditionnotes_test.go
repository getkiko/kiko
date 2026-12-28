package model

import (
	"strings"
	"testing"
)

func TestConditionNote(t *testing.T) {
	for field, noted := range map[string][]string{
		"network_type":              {PlatformLinux, PlatformDarwin, PlatformWindows},
		"network_is_expensive":      {PlatformLinux, PlatformDarwin, PlatformWindows},
		"network_is_constrained":    {PlatformLinux, PlatformDarwin, PlatformWindows, PlatformAndroid},
		"network_interface_address": {PlatformLinux, PlatformDarwin, PlatformWindows},
		"wifi":                      {PlatformDarwin},
		"wifi_ssid":                 {PlatformDarwin},
		"wifi_bssid":                {PlatformDarwin},
		"interface_address":         nil,
		"default_interface_address": nil,
		"domain":                    nil,
	} {
		for _, platform := range []string{PlatformLinux, PlatformDarwin, PlatformWindows, PlatformAndroid, PlatformIOS} {
			want := strings.Contains(strings.Join(noted, " "), platform)
			if got := ConditionNote(platform, field); (got != "") != want {
				t.Errorf("%s on %s: %q", field, platform, got)
			}
		}
	}
}

func TestRuleConditionNotes(t *testing.T) {
	nested := &Condition{Kind: ConditionGroup, Mode: "and", Rules: []*Condition{
		{Kind: ConditionMatch, Match: map[string]any{"domain": []any{"a.test"}}},
		{Kind: ConditionGroup, Mode: "or", Rules: []*Condition{
			{Kind: ConditionMatch, Match: map[string]any{"wifi_ssid": []any{"Home"}}},
			{Kind: ConditionMatch, Match: map[string]any{"network_type": []any{"wifi"}}},
			{Kind: ConditionMatch, Match: map[string]any{"wifi_ssid": []any{"Office"}}}}}}}
	lines := strings.Split(RuleConditionNotes(PlatformDarwin, nil, nested), "\n")
	if len(lines) != 2 || !strings.HasPrefix(lines[0], "网络接口类型：") || !strings.HasPrefix(lines[1], "Wi-Fi 名称：") {
		t.Errorf("nested: %q", lines)
	}
	if got := RuleConditionNotes(PlatformDarwin, map[string]any{"wifi_ssid": []any{"Home"}}, nil); !strings.HasPrefix(got, "Wi-Fi 名称：") {
		t.Errorf("flat match: %q", got)
	}
	if got := RuleConditionNotes(PlatformWindows, map[string]any{"wifi_ssid": []any{"Home"}}, nil); got != "" {
		t.Errorf("Windows: %q", got)
	}
	unset := map[string]any{"network_is_expensive": false, "wifi_ssid": []any{}, "network_type": "", "network_interface_address": map[string]any{}}
	if got := RuleConditionNotes(PlatformDarwin, unset, nil); got != "" {
		t.Errorf("conditions without a value: %q", got)
	}
	set := map[string]any{"network_is_expensive": true, "network_interface_address": map[string]any{"wifi": []any{"10.0.0.0/8"}}}
	if got := RuleConditionNotes(PlatformDarwin, set, nil); strings.Count(got, "\n") != 1 {
		t.Errorf("a switch and a map: %q", got)
	}
	if got := RuleConditionNotes(PlatformDarwin, nil, nil); got != "" {
		t.Errorf("no conditions: %q", got)
	}
}
