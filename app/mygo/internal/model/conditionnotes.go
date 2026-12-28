package model

import (
	"strings"

	"github.com/getkiko/kiko/app/mygo/locales"
	"github.com/getkiko/kiko/app/mygo/pkg/jsv"
)

// This file tells which conditions the core cannot check on a platform. It
// reads the kind of a network, its metering and the Wi-Fi state from the
// system's graphical client on Android and iOS; elsewhere it runs on its
// own and has the Wi-Fi state on Linux and Windows only.

// ConditionNote says what a condition on field ("wifi" for both Wi-Fi
// fields) does on a platform where the core cannot check it, "" where it can.
func ConditionNote(platform, field string) string {
	graphical := platform == PlatformAndroid || platform == PlatformIOS
	switch field {
	case "network_type":
		// The core's unknown type is its first one, Wi-Fi.
		if !graphical {
			return locales.ModelNoteNetworkType()
		}
	case "network_is_constrained":
		if platform != PlatformIOS {
			return locales.ModelNoteUnsupported()
		}
	case "network_is_expensive", "network_interface_address":
		if !graphical {
			return locales.ModelNoteUnsupported()
		}
	case "wifi", "wifi_ssid", "wifi_bssid":
		if platform == PlatformDarwin {
			return locales.ModelNoteWifiMac()
		}
	}
	return ""
}

// RuleConditionNotes are the notes of a rule's conditions, a line each with
// the condition's name, "" when the core can check all of them.
func RuleConditionNotes(platform string, match map[string]any, tree *Condition) string {
	used := map[string]bool{}
	for _, m := range ConditionMatches(RuleCondition(match, tree, "")) {
		for key, value := range m {
			// The core gets no condition for a switch turned off, an empty
			// list or an empty map, as imported rules may hold.
			addresses, isMap := value.(map[string]any)
			if jsv.Truthy(value) && len(Values(value)) > 0 && (!isMap || len(addresses) > 0) {
				used[key] = true
			}
		}
	}
	var lines []string
	for _, key := range ConditionLabelKeys {
		if !used[key] {
			continue
		}
		if note := ConditionNote(platform, key); note != "" {
			lines = append(lines, locales.CommonFieldIssue(conditionLabel(key), note))
		}
	}
	return strings.Join(lines, "\n")
}
