package main

import "testing"

func TestLiveRestartReason(t *testing.T) {
	for in, want := range map[string]string{
		"inbounds or TUN changed, restart required":                "Inbounds or TUN changed; core restart required",
		"overrides of rule set geoip-cn changed, restart required": "Overrides of rule set “geoip-cn” changed; core restart required",
		"something new changed, restart required":                  "something new changed, restart required",
		"": "",
	} {
		if got := liveRestartReason(in); got != want {
			t.Errorf("liveRestartReason(%q) = %q, want %q", in, got, want)
		}
	}
}
