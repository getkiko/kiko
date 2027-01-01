package main

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"time"
)

// A document's configuration is written for the Go core. This file makes it
// one the Rust core takes: without the Clash API section, and without the
// options and USB/IP services it has not implemented, as long as leaving
// them out neither sends traffic another way nor makes anything less secure.
// Anything else it refuses stays, and the core's check says why.

// coreProbes remembers what `check` said about small configurations.
type coreProbes struct {
	mu      sync.Mutex
	answers map[string]bool
}

// coreRefuses reports whether the core's check refuses config. A check that
// did not run to its end says nothing, and is made again the next time.
func (s *server) coreRefuses(config string) bool {
	s.probes.mu.Lock()
	defer s.probes.mu.Unlock()
	if refused, ok := s.probes.answers[config]; ok {
		return refused
	}
	if s.singBox == "" || s.dataDir == "" {
		return false
	}
	path := filepath.Join(s.dataDir, "runtime", "option-probe.json")
	if atomicWrite(path, []byte(config), 0o600) != nil {
		return false
	}
	defer os.Remove(path)
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	err := hiddenCommandContext(ctx, s.singBox, "check", "-c", path).Run()
	var exit *exec.ExitError
	if err != nil && (ctx.Err() != nil || !errors.As(err, &exit) || exit.ExitCode() < 0) {
		return false
	}
	if s.probes.answers == nil {
		s.probes.answers = map[string]bool{}
	}
	s.probes.answers[config] = err != nil
	return err != nil
}

// missingOption is a group of options the Rust core has not implemented.
type missingOption struct {
	// section and kind select the entries that have the options; without a
	// section they are those of every tls object.
	section, kind string
	keys          []string
	// probe is a configuration the core refuses until it has the options,
	// %s being an option and its value. Empty for options it takes but
	// does nothing with.
	probe string
	// message is the log line: what is left out and what that means.
	message string
}

const (
	tailscaleProbe   = `{"endpoints":[{"type":"tailscale","tag":"probe",%s}]}`
	openConnectProbe = `{"endpoints":[{"type":"openconnect","tag":"probe","server":"https://127.0.0.1",%s}]}`
	tlsProbe         = `{"outbounds":[{"type":"trojan","tag":"probe","server":"127.0.0.1","server_port":443,"password":"probe","tls":{"enabled":true,%s}}]}`
)

var missingOptions = []missingOption{
	{"endpoints", "tailscale", []string{"taildrop_directory"}, fmt.Sprintf(tailscaleProbe, `"taildrop_directory":"probe"`),
		"[kiko] Core does not support Taildrop, receive folder ignored: this device receives no files"},
	{"endpoints", "tailscale", []string{"ssh_server"}, fmt.Sprintf(tailscaleProbe, `"ssh_server":true`),
		"[kiko] Core does not support the Tailscale SSH server, setting ignored: other devices cannot log in to this one with it"},
	{"endpoints", "tailscale", []string{"relay_server_port", "relay_server_static_endpoints"}, fmt.Sprintf(tailscaleProbe, `"relay_server_port":1`),
		"[kiko] Core does not support the Tailscale peer relay, setting ignored: this device does not relay for others"},
	{"endpoints", "tailscale", []string{"system_interface", "system_interface_name", "system_interface_mtu"}, fmt.Sprintf(tailscaleProbe, `"system_interface":true`),
		"[kiko] Core does not support the Tailscale system interface, setting ignored: other programs cannot reach the tailnet directly, only through Kiko"},
	{"endpoints", "openconnect", []string{"dtls_local_port"}, fmt.Sprintf(openConnectProbe, `"dtls_local_port":1`),
		"[kiko] Core does not support a fixed OpenConnect DTLS port, setting ignored: a free port is used"},
	{"endpoints", "openconnect", []string{"allow_insecure_crypto"}, fmt.Sprintf(openConnectProbe, `"allow_insecure_crypto":true`),
		"[kiko] Core does not support outdated OpenConnect encryption, setting ignored: servers that offer nothing newer cannot be reached"},
	{"", "", []string{"kernel_tx", "kernel_rx"}, fmt.Sprintf(tlsProbe, `"kernel_tx":true`),
		"[kiko] Core does not support kernel TLS, setting ignored: the core encrypts by itself"},
	{"inbounds", "tun", []string{"stack"}, "",
		"[kiko] Core has a single TUN network stack, stack setting ignored"},
}

// dropMissingOptions removes the options the core has not implemented from
// config. It returns a log line for each that was set, and whether config
// changed.
func (s *server) dropMissingOptions(config map[string]any) (messages []string, changed bool) {
	for _, option := range missingOptions {
		found, set := 0, false
		option.each(config, func(entry map[string]any, key string) {
			found++
			set = set || !isUnset(entry[key])
		})
		if found == 0 || option.probe != "" && !s.coreRefuses(option.probe) {
			continue
		}
		option.each(config, func(entry map[string]any, key string) { delete(entry, key) })
		changed = true
		if set {
			messages = append(messages, option.message)
		}
	}
	return messages, changed
}

// usbipProbe is the smallest configuration with a service of the kind of
// service, "" when it is not a USB/IP one. Which of them a core takes
// depends on the system it runs on.
func usbipProbe(service map[string]any) string {
	const probe = `{"services":[{"type":"%s","tag":"probe",%s}]}`
	switch service["type"] {
	case "usbip-client":
		return fmt.Sprintf(probe, "usbip-client", `"server":"127.0.0.1"`)
	case "usbip-server":
		if service["provider"] == "dynamic" {
			return fmt.Sprintf(probe, "usbip-server", `"listen":"127.0.0.1","provider":"dynamic"`)
		}
		return fmt.Sprintf(probe, "usbip-server", `"listen":"127.0.0.1","devices":[{"bus_id":"probe"}]`)
	}
	return ""
}

// dropMissingServices removes the USB/IP services the core does not take,
// so that the rest of the configuration runs.
func (s *server) dropMissingServices(config map[string]any) (messages []string, changed bool) {
	services, _ := config["services"].([]any)
	kept := make([]any, 0, len(services))
	for _, item := range services {
		service, _ := item.(map[string]any)
		if probe := usbipProbe(service); probe != "" && s.coreRefuses(probe) {
			tag, _ := service["tag"].(string)
			messages = append(messages, fmt.Sprintf("[kiko] Core does not support this USB/IP service yet, “%s” left out: it does not run", tag))
			continue
		}
		kept = append(kept, item)
	}
	if len(messages) > 0 {
		config["services"] = kept
	}
	return messages, len(messages) > 0
}

// each calls visit for every option of the group config has.
func (o *missingOption) each(config map[string]any, visit func(entry map[string]any, key string)) {
	keys := func(entry map[string]any) {
		for _, key := range o.keys {
			if _, ok := entry[key]; ok {
				visit(entry, key)
			}
		}
	}
	if o.section == "" {
		eachTLS(config, keys)
		return
	}
	list, _ := config[o.section].([]any)
	for _, item := range list {
		if entry, ok := item.(map[string]any); ok && entry["type"] == o.kind {
			keys(entry)
		}
	}
}

// eachTLS calls visit for every tls object in value.
func eachTLS(value any, visit func(map[string]any)) {
	switch value := value.(type) {
	case map[string]any:
		if tls, ok := value["tls"].(map[string]any); ok {
			visit(tls)
		}
		for _, child := range value {
			eachTLS(child, visit)
		}
	case []any:
		for _, child := range value {
			eachTLS(child, visit)
		}
	}
}

// isUnset reports a JSON value that leaves an option at its default.
func isUnset(value any) bool {
	switch value := value.(type) {
	case nil:
		return true
	case json.Number:
		return value == "0"
	case []any:
		return len(value) == 0
	case map[string]any:
		return len(value) == 0
	}
	return reflect.ValueOf(value).IsZero()
}

// takeClashAPI removes the Clash API section and returns its default mode.
func takeClashAPI(config map[string]any) (defaultMode string, found bool) {
	experimental, _ := config["experimental"].(map[string]any)
	section, found := experimental["clash_api"]
	if !found {
		return "", false
	}
	delete(experimental, "clash_api")
	clash, _ := section.(map[string]any)
	defaultMode, _ = clash["default_mode"].(string)
	return defaultMode, true
}

// adaptToRust makes config one for the Rust core, logging what is left out.
// It returns the default mode for the API service.
func (s *server) adaptToRust(config map[string]any) (defaultMode string, changed bool) {
	defaultMode, changed = takeClashAPI(config)
	// Rule is not written at all (injectAPIService): nothing to ask about.
	if strings.EqualFold(defaultMode, "Rule") {
		defaultMode = ""
	}
	if defaultMode != "" && s.coreRefuses(`{"services":[{"type":"api","tag":"probe","listen":"127.0.0.1","default_mode":"Global"}]}`) {
		s.addLog(fmt.Sprintf("[kiko] Core does not support a default outbound mode, “%s” ignored: it starts in the mode used last, or Rule", defaultMode))
		defaultMode = ""
	}
	messages, dropped := s.dropMissingOptions(config)
	leftOut, removed := s.dropMissingServices(config)
	for _, message := range append(messages, leftOut...) {
		s.addLog(message)
	}
	return defaultMode, changed || dropped || removed
}

func (s *server) addLog(line string) {
	if s.logs != nil {
		s.logs.add(line)
	}
}

// apiService is the API service Kiko put in config, nil without one.
func apiService(config map[string]any) map[string]any {
	services, _ := config["services"].([]any)
	for _, item := range services {
		if service, ok := item.(map[string]any); ok && service["type"] == "api" && isAPIServiceTag(service["tag"]) {
			return service
		}
	}
	return nil
}

// migrateRuntimeConfig rewrites the applied configuration
// (runtime/config.json), which the core reads at startup, when it was
// written for the other core. A start calls it, holding configMu. The document and config.json do not change.
// The file as it was is kept beside it; one that cannot be read, or not
// kept, is left alone and the core's check speaks for it.
func (s *server) migrateRuntimeConfig() {
	path := filepath.Join(s.dataDir, "runtime", "config.json")
	raw, err := os.ReadFile(path)
	if err != nil || !json.Valid(raw) {
		return
	}
	value, err := decodeJSONNumbers(raw)
	config, ok := value.(map[string]any)
	if err != nil || !ok {
		return
	}
	if s.rustCore {
		ok = s.migrateToRust(config)
	} else {
		ok = s.migrateToGo(config)
	}
	if !ok {
		return
	}
	migrated, err := json.MarshalIndent(config, "", "  ")
	if err != nil {
		return
	}
	digest := sha256.Sum256(raw)
	backup := filepath.Join(s.dataDir, "runtime", "config.backup-"+hex.EncodeToString(digest[:4])+".json")
	if err = atomicWrite(backup, raw, 0o600); err == nil {
		err = atomicWrite(path, append(migrated, '\n'), 0o600)
	}
	if err != nil {
		s.addLog(fmt.Sprintf("[kiko] Failed to convert the applied configuration for this core: %s", err.Error()))
		return
	}
	s.addLog(fmt.Sprintf("[kiko] Converted the applied configuration for this core; the previous one is %s", backup))
}

func (s *server) migrateToRust(config map[string]any) bool {
	service := apiService(config)
	defaultMode, changed := s.adaptToRust(config)
	if !changed && service != nil {
		return false
	}
	if defaultMode == "" {
		defaultMode, _ = service["default_mode"].(string)
	}
	return s.injectAPIService(config, "", defaultMode) == nil
}

// migrateToGo gives a configuration the Rust core ran its Clash API section
// back: the Go core's latency tests and rule sets need it.
func (s *server) migrateToGo(config map[string]any) bool {
	service := apiService(config)
	experimental, _ := config["experimental"].(map[string]any)
	if _, ok := experimental["clash_api"]; ok || service == nil {
		return false
	}
	address, secret, err := s.runtimeController()
	if err != nil {
		return false
	}
	clash := map[string]any{"external_controller": address, "secret": secret}
	if mode, _ := service["default_mode"].(string); mode != "" {
		clash["default_mode"] = mode
	}
	if experimental == nil {
		experimental = map[string]any{}
		config["experimental"] = experimental
	}
	experimental["clash_api"] = clash
	return s.injectAPIService(config, address, "") == nil
}
