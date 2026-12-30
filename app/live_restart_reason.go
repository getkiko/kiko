package main

import (
	"fmt"
	"strings"
)

// liveRestartReasons translates the reasons the core gives when a change
// cannot be applied live. Reasons not listed are shown as the core wrote
// them, so a newer core still reads sensibly.
var liveRestartReasons = map[string]string{
	"inbounds or TUN changed, restart required":                              "Inbounds or TUN changed; core restart required",
	"TUN changed, restart required":                                          "TUN changed; core restart required",
	"endpoints changed, restart required":                                    "Endpoints changed; core restart required",
	"services changed, restart required":                                     "Services changed; core restart required",
	"HTTP clients changed, restart required":                                 "HTTP clients changed; core restart required",
	"experimental options (cache, API and others) changed, restart required": "Experimental options (cache, API and others) changed; core restart required",
	"log options changed, restart required":                                  "Log options changed; core restart required",
	"NTP options changed, restart required":                                  "NTP options changed; core restart required",
	"certificate options changed, restart required":                          "Certificate options changed; core restart required",
	"certificate providers changed, restart required":                        "Certificate providers changed; core restart required",
	"network namespaces changed, restart required":                           "Network namespaces changed; core restart required",
	"rule sets changed, restart required":                                    "Rule sets changed; core restart required",
	"DHCP lease files changed, restart required":                             "DHCP lease files changed; core restart required",
	"global route options changed, restart required":                         "Global route options changed; core restart required",
	"global DNS options changed, restart required":                           "Global DNS options changed; core restart required",
	"FakeIP servers changed, restart required":                               "FakeIP servers changed; core restart required",
	"default DNS server type changed, restart required":                      "Default DNS server type changed; core restart required",
	"new rules need process matching, restart required":                      "New rules need process matching; core restart required",
	"new rules need neighbor device resolution, restart required":            "New rules need to identify local network devices; core restart required",
	"new rules need the Wi-Fi state, restart required":                       "New rules need Wi-Fi information; core restart required",
}

// liveRestartReason is the message shown for a restart the core asks for.
func liveRestartReason(reason string) string {
	if message, ok := liveRestartReasons[reason]; ok {
		return message
	}
	if tag, ok := strings.CutPrefix(reason, "managed Shadowsocks inbound "); ok {
		if tag, ok = strings.CutSuffix(tag, " changed, restart required"); ok {
			return fmt.Sprintf("Managed Shadowsocks inbound “%s” changed; core restart required", tag)
		}
	}
	if tag, ok := strings.CutPrefix(reason, "outbound "); ok {
		if tag, ok = strings.CutSuffix(tag, " changed, restart required"); ok {
			return fmt.Sprintf("Outbound “%s” changed; core restart required", tag)
		}
	}
	if tag, ok := strings.CutPrefix(reason, "overrides of rule set "); ok {
		if tag, ok = strings.CutSuffix(tag, " changed, restart required"); ok {
			return fmt.Sprintf("Overrides of rule set “%s” changed; core restart required", tag)
		}
	}
	return reason
}
