package main

import "testing"

func TestLiveRestartReason(t *testing.T) {
	for in, want := range map[string]string{
		"inbounds or TUN changed, restart required":                "Inbounds or TUN changed; core restart required",
		"TUN changed, restart required":                            "TUN changed; core restart required",
		"managed Shadowsocks inbound ss changed, restart required": "Managed Shadowsocks inbound “ss” changed; core restart required",
		"new rules need the Wi-Fi state, restart required":         "New rules need Wi-Fi information; core restart required",
		"overrides of rule set geoip-cn changed, restart required": "Overrides of rule set “geoip-cn” changed; core restart required",
		"outbound proxy changed, restart required":                 "Outbound “proxy” changed; core restart required",
		"something new changed, restart required":                  "something new changed, restart required",
		"": "",
	} {
		if got := liveRestartReason(in); got != want {
			t.Errorf("liveRestartReason(%q) = %q, want %q", in, got, want)
		}
	}
}
