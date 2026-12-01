package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"
)

// refuseLocalProbe's outcome (refuseLocalSupported).
type refuseLocalState struct {
	once      sync.Once
	supported bool
}

// A fragment is a part of the core's configuration another app keeps
// beside the document: its own inbounds, with the outbounds, DNS servers,
// rule sets and rules of the connections those inbounds take. Kiko Space
// keeps one per virtual machine, whose traffic leaves through the
// fragment's rules while the document's apply to everything else.
//
// Fragments are saved under runtime/fragments/<name>.json and merged into
// the configuration the core runs (injectRuntime), never into the document
// or config.json: /config/applied and the unapplied changes stay the
// document's. A fragment changes live (PUT and DELETE /fragments/{name}).
//
// Its rules see only its own connections, before the document's: every
// tag starts with kfrag.<name>., every rule names its own inbounds, a rule
// refusing this computer's own addresses starts its route rules, a
// catch-all rule refusing the rest ends its route and DNS rules, and a
// guard refusing every fragment inbound stands between the fragments'
// rules and the document's. Connections of a fragment are never decrypted
// (mitm skip). A fragment never fails the document's apply or the core's
// start: one naming a tag the document no longer has, or that the core's
// check refuses, refuses its connections instead, and one whose inbounds
// cannot listen is left out (fragmentStatus).

// fragmentTagPrefix starts every tag of a fragment; the document's tags
// may not start with it, nor name such a tag.
const fragmentTagPrefix = "kfrag."

// fragmentLiveApplyProtocol is the core's live apply protocol
// (adapter.LiveApplyProtocol) that adds and removes inbounds live: version
// 1 restarts the core on any inbound change.
const fragmentLiveApplyProtocol = 2

// fragmentNamePattern is a fragment's name: lowercase, as it names a file
// on case-insensitive file systems too.
// No name is the start of another's tags: the prefix ends in a dot, which
// no name holds.
var fragmentNamePattern = regexp.MustCompile(`^[a-z0-9][a-z0-9_]{0,63}$`)

// fragment is the body of PUT /fragments/{name}: sing-box's inbounds,
// outbounds, dns.servers, dns.rules, route.rules and route.rule_set.
type fragment struct {
	Inbounds  []map[string]any `json:"inbounds"`
	Outbounds []map[string]any `json:"outbounds,omitempty"`
	DNS       fragmentDNS      `json:"dns,omitzero"`
	Route     fragmentRoute    `json:"route,omitzero"`
}

type fragmentDNS struct {
	Servers []map[string]any `json:"servers,omitempty"`
	Rules   []map[string]any `json:"rules,omitempty"`
}

type fragmentRoute struct {
	Rules   []map[string]any `json:"rules,omitempty"`
	RuleSet []map[string]any `json:"rule_set,omitempty"`
}

// namedFragment is a saved fragment; mode is how it joins the
// configuration.
type namedFragment struct {
	name string
	fragment
	mode fragmentMode
	// reason says why a fragment refuses or is left out.
	reason string
}

// fragmentMode is how a fragment joins the configuration the core runs.
type fragmentMode int

const (
	// fragmentWhole: as it was put.
	fragmentWhole fragmentMode = iota
	// fragmentRefusing: its inbounds alone, refusing their connections.
	fragmentRefusing
	// fragmentLeftOut: not at all.
	fragmentLeftOut
)

// fragmentStatus is how a fragment runs, as GET /fragments and the
// "fragments" event tell it.
type fragmentStatus struct {
	Name string `json:"name"`
	// State is "running" (as it was put), "refusing" (its inbounds refuse
	// their connections), "left-out" (not in the configuration the core
	// runs) or "pending" (saved, not run yet: no configuration was
	// applied).
	State string `json:"state"`
	// Reason says why it is not running as it was put.
	Reason string `json:"reason,omitempty"`
	// Missing are the tags it names that the applied configuration lacks.
	Missing []string `json:"missing,omitempty"`
}

func fragmentPrefix(name string) string { return fragmentTagPrefix + name + "." }

// decodeFragment reads a fragment, refusing fields it does not know.
func decodeFragment(data []byte) (fragment, error) {
	var f fragment
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&f); err != nil {
		return fragment{}, fmt.Errorf("Invalid fragment: %w", err)
	}
	if decoder.More() {
		return fragment{}, errors.New("Invalid fragment: more than one JSON value")
	}
	return f, nil
}

// fragmentTags are a fragment's own tags, by kind.
type fragmentTags struct {
	inbounds, outbounds, dnsServers, ruleSets []string
}

func (t fragmentTags) all() []string {
	return slices.Concat(t.inbounds, t.outbounds, t.dnsServers, t.ruleSets)
}

// fragmentRefs are the tags of the document a fragment names, by kind.
type fragmentRefs struct {
	outbounds, dnsServers, ruleSets []string
}

// validateFragment checks f as fragment name: its tags, its rules and the
// tags it names.
func validateFragment(name string, f fragment) (fragmentTags, fragmentRefs, error) {
	var tags fragmentTags
	var refs fragmentRefs
	if !fragmentNamePattern.MatchString(name) {
		return tags, refs, errors.New("A fragment's name is 1 to 64 lowercase letters, digits and _")
	}
	prefix := fragmentPrefix(name)
	collect := func(kind string, items []map[string]any) ([]string, error) {
		var out []string
		for _, item := range items {
			tag, _ := item["tag"].(string)
			if len(tag) <= len(prefix) || !strings.HasPrefix(tag, prefix) {
				return nil, fmt.Errorf("The fragment's %s tag %q does not start with %s", kind, tag, prefix)
			}
			if slices.Contains(out, tag) {
				return nil, fmt.Errorf("The fragment has two %s tagged %s", kind, tag)
			}
			out = append(out, tag)
		}
		return out, nil
	}
	var err error
	if len(f.Inbounds) == 0 {
		return tags, refs, errors.New("A fragment needs an inbound")
	}
	if tags.inbounds, err = collect("inbound", f.Inbounds); err != nil {
		return tags, refs, err
	}
	for _, in := range f.Inbounds {
		// An inbound's detour hands its connections to another inbound,
		// past this fragment's rules: only to one of its own.
		for _, detour := range stringList(in["detour"]) {
			if !slices.Contains(tags.inbounds, detour) {
				return tags, refs, fmt.Errorf("The fragment's inbound %v hands its connections to %s, which is not the fragment's", in["tag"], detour)
			}
		}
		switch kind, _ := in["type"].(string); kind {
		case "":
			return tags, refs, fmt.Errorf("The fragment's inbound %v has no type", in["tag"])
		case "tun":
			return tags, refs, errors.New("A fragment cannot have a TUN inbound")
		}
		if set, _ := in["set_system_proxy"].(bool); set {
			return tags, refs, errors.New("A fragment's inbound cannot set the system proxy")
		}
	}
	for _, o := range f.Outbounds {
		switch o["type"] {
		case "selector", "urltest":
			// The document's groups are switched from its own pages.
			return tags, refs, fmt.Errorf("A fragment cannot have a group (%v); name the document's", o["tag"])
		}
		if err := needsResolver(o, "outbound"); err != nil {
			return tags, refs, err
		}
	}
	for _, d := range f.DNS.Servers {
		if d["type"] == "fakeip" {
			// Fake addresses are the core's one store, shared with the
			// document's.
			return tags, refs, fmt.Errorf("A fragment cannot have a fake IP DNS server (%v)", d["tag"])
		}
		if err := needsResolver(d, "DNS server"); err != nil {
			return tags, refs, err
		}
	}
	for _, r := range f.Route.RuleSet {
		if r["type"] == "remote" && len(stringList(r["download_detour"])) == 0 {
			return tags, refs, fmt.Errorf("The fragment's rule set %v downloads without a download_detour", r["tag"])
		}
	}
	if tags.outbounds, err = collect("outbound", f.Outbounds); err != nil {
		return tags, refs, err
	}
	if tags.dnsServers, err = collect("DNS server", f.DNS.Servers); err != nil {
		return tags, refs, err
	}
	if tags.ruleSets, err = collect("rule set", f.Route.RuleSet); err != nil {
		return tags, refs, err
	}
	for _, rule := range f.Route.Rules {
		if err = checkFragmentRule(rule, tags.inbounds); err != nil {
			return tags, refs, err
		}
	}
	for _, rule := range f.DNS.Rules {
		if err = checkFragmentRule(rule, tags.inbounds); err != nil {
			return tags, refs, err
		}
	}
	refs = collectFragmentRefs(f)
	// The fragment's own tags of each kind are its own; another
	// fragment's are not for it to name.
	keep := func(names, own []string) ([]string, error) {
		var out []string
		for _, name := range names {
			switch {
			case slices.Contains(own, name):
			case strings.HasPrefix(name, fragmentTagPrefix):
				return nil, fmt.Errorf("The fragment names %s, which is not its own", name)
			case !slices.Contains(out, name):
				out = append(out, name)
			}
		}
		return out, nil
	}
	if refs.outbounds, err = keep(refs.outbounds, tags.outbounds); err != nil {
		return tags, refs, err
	}
	if refs.dnsServers, err = keep(refs.dnsServers, tags.dnsServers); err != nil {
		return tags, refs, err
	}
	if refs.ruleSets, err = keep(refs.ruleSets, tags.ruleSets); err != nil {
		return tags, refs, err
	}
	return tags, refs, nil
}

// needsResolver refuses an entry of a fragment dialing a server by its
// name without its own domain_resolver: the document's default resolver
// is not the fragment's.
func needsResolver(entry map[string]any, kind string) error {
	server, _ := entry["server"].(string)
	if server == "" || net.ParseIP(strings.Trim(server, "[]")) != nil || entry["domain_resolver"] != nil {
		return nil
	}
	return fmt.Errorf("The fragment's %s %v names server %s without a domain_resolver", kind, entry["tag"], server)
}

// checkFragmentRule checks that a route or DNS rule of a fragment matches
// only connections of its own inbounds: a plain rule naming some of them,
// not inverted, without scripts.
func checkFragmentRule(rule map[string]any, inbounds []string) error {
	if kind, ok := rule["type"]; ok && kind != "default" && kind != "" {
		return errors.New("A fragment's rules cannot be logical rules")
	}
	if _, ok := rule["override_address"]; ok {
		// It could send a connection to this computer, past the rule
		// refusing its addresses.
		return errors.New("A fragment's rules cannot override the destination address")
	}
	if invert, _ := rule["invert"].(bool); invert {
		return errors.New("A fragment's rules cannot be inverted")
	}
	if _, ok := rule["script"]; ok {
		return errors.New("A fragment's rules cannot run scripts")
	}
	if rule["action"] == "script" {
		return errors.New("A fragment's rules cannot run scripts")
	}
	named := stringList(rule["inbound"])
	if len(named) == 0 {
		return fmt.Errorf("Every rule of a fragment names its inbounds (%s)", strings.Join(inbounds, ", "))
	}
	for _, tag := range named {
		if !slices.Contains(inbounds, tag) {
			return fmt.Errorf("A fragment's rule names inbound %s, which is not the fragment's", tag)
		}
	}
	return nil
}

// stringList is a sing-box listable string: one string or a list of them.
func stringList(value any) []string {
	switch v := value.(type) {
	case string:
		if v != "" {
			return []string{v}
		}
	case []any:
		var out []string
		for _, item := range v {
			if s, ok := item.(string); ok && s != "" {
				out = append(out, s)
			} else {
				// A list with anything else matches nothing known: an
				// empty name stands for it.
				out = append(out, "")
			}
		}
		return out
	case []string:
		return v
	}
	return nil
}

// resolverRef is the server a domain_resolver names: its string, or its
// object's server.
func resolverRef(value any) []string {
	if object, ok := value.(map[string]any); ok {
		return stringList(object["server"])
	}
	return stringList(value)
}

// collectFragmentRefs are the tags f's entries name: the outbounds their
// detours, groups and route rules go to, the DNS servers they resolve
// with and the rule sets their rules match.
func collectFragmentRefs(f fragment) fragmentRefs {
	var refs fragmentRefs
	for _, o := range f.Outbounds {
		refs.outbounds = append(refs.outbounds, stringList(o["detour"])...)
		refs.outbounds = append(refs.outbounds, stringList(o["outbounds"])...)
		refs.outbounds = append(refs.outbounds, stringList(o["default"])...)
		refs.dnsServers = append(refs.dnsServers, resolverRef(o["domain_resolver"])...)
	}
	for _, d := range f.DNS.Servers {
		refs.outbounds = append(refs.outbounds, stringList(d["detour"])...)
		// A DNS server of an endpoint (Tailscale's) names it, in the
		// outbounds' namespace.
		refs.outbounds = append(refs.outbounds, stringList(d["endpoint"])...)
		refs.dnsServers = append(refs.dnsServers, resolverRef(d["domain_resolver"])...)
	}
	for _, r := range f.Route.Rules {
		refs.outbounds = append(refs.outbounds, stringList(r["outbound"])...)
		refs.ruleSets = append(refs.ruleSets, stringList(r["rule_set"])...)
		if r["action"] == "resolve" {
			refs.dnsServers = append(refs.dnsServers, stringList(r["server"])...)
		}
	}
	for _, r := range f.Route.RuleSet {
		refs.outbounds = append(refs.outbounds, stringList(r["download_detour"])...)
	}
	for _, r := range f.DNS.Rules {
		// A DNS rule's outbound is a condition, "any" any outbound.
		for _, tag := range stringList(r["outbound"]) {
			if tag != "any" {
				refs.outbounds = append(refs.outbounds, tag)
			}
		}
		refs.ruleSets = append(refs.ruleSets, stringList(r["rule_set"])...)
		refs.dnsServers = append(refs.dnsServers, stringList(r["server"])...)
		refs.dnsServers = append(refs.dnsServers, stringList(r["servers"])...)
	}
	return refs
}

// documentTags are the tags of a document's configuration, by kind, and
// its direct outbounds.
type documentTags struct {
	outbounds, dnsServers, ruleSets map[string]bool
	direct                          map[string]bool
}

// directRefs are the document's direct outbounds refs names: a fragment
// dials directly through its own, which refuse this computer's addresses
// (refuse_local), never through the document's.
func (d documentTags) directRefs(refs fragmentRefs) []string {
	var out []string
	for _, tag := range refs.outbounds {
		if d.direct[tag] {
			out = append(out, tag)
		}
	}
	return out
}

// missing are the tags of refs the document lacks.
func (d documentTags) missing(refs fragmentRefs) []string {
	var out []string
	for _, tag := range refs.outbounds {
		if !d.outbounds[tag] {
			out = append(out, tag)
		}
	}
	for _, tag := range refs.dnsServers {
		if !d.dnsServers[tag] {
			out = append(out, tag)
		}
	}
	for _, tag := range refs.ruleSets {
		if !d.ruleSets[tag] {
			out = append(out, tag)
		}
	}
	return out
}

// configObjects are the JSON objects of a configuration's list.
func configObjects(value any) []map[string]any {
	items, _ := value.([]any)
	out := make([]map[string]any, 0, len(items))
	for _, item := range items {
		if object, ok := item.(map[string]any); ok {
			out = append(out, object)
		}
	}
	return out
}

// configSection is config[key] as an object, made when absent.
func configSection(config map[string]any, key string) map[string]any {
	object, _ := config[key].(map[string]any)
	if object == nil {
		object = map[string]any{}
		config[key] = object
	}
	return object
}

// scanDocument reads a document's tags, refusing those a fragment's could
// be (kfrag.) and anything naming a fragment's tags.
func scanDocument(config map[string]any) (documentTags, error) {
	tags := documentTags{outbounds: map[string]bool{}, dnsServers: map[string]bool{}, ruleSets: map[string]bool{}, direct: map[string]bool{}}
	for _, o := range configObjects(config["outbounds"]) {
		if tag, _ := o["tag"].(string); o["type"] == "direct" && tag != "" {
			tags.direct[tag] = true
		}
	}
	dns, _ := config["dns"].(map[string]any)
	route, _ := config["route"].(map[string]any)
	lists := []struct {
		items []map[string]any
		into  map[string]bool
	}{
		{configObjects(config["inbounds"]), nil},
		{configObjects(config["outbounds"]), tags.outbounds},
		{configObjects(config["endpoints"]), tags.outbounds},
		{configObjects(dns["servers"]), tags.dnsServers},
		{configObjects(route["rule_set"]), tags.ruleSets},
	}
	for _, list := range lists {
		for _, item := range list.items {
			tag, _ := item["tag"].(string)
			if strings.HasPrefix(tag, fragmentTagPrefix) {
				return tags, &configError{fmt.Errorf("Tags starting with %s are kept for fragments: %s", fragmentTagPrefix, tag)}
			}
			if list.into != nil && tag != "" {
				list.into[tag] = true
			}
		}
	}
	// Nothing of the document names a fragment's entries: a fragment
	// comes and goes without the document.
	named := []string{}
	for _, rules := range [][]map[string]any{configObjects(route["rules"]), configObjects(dns["rules"])} {
		for _, rule := range rules {
			named = append(named, stringList(rule["inbound"])...)
		}
	}
	for _, in := range configObjects(config["inbounds"]) {
		named = append(named, stringList(in["detour"])...)
	}
	refs := collectFragmentRefs(fragment{
		Outbounds: append(configObjects(config["outbounds"]), configObjects(config["endpoints"])...),
		DNS:       fragmentDNS{Servers: configObjects(dns["servers"]), Rules: configObjects(dns["rules"])},
		Route:     fragmentRoute{Rules: configObjects(route["rules"]), RuleSet: configObjects(route["rule_set"])},
	})
	named = append(named, refs.outbounds...)
	named = append(named, refs.dnsServers...)
	named = append(named, refs.ruleSets...)
	named = append(named, stringList(route["final"])...)
	named = append(named, stringList(dns["final"])...)
	named = append(named, resolverRef(route["default_domain_resolver"])...)
	for _, tag := range named {
		if strings.HasPrefix(tag, fragmentTagPrefix) {
			return tags, &configError{fmt.Errorf("Tags starting with %s are kept for fragments: %s", fragmentTagPrefix, tag)}
		}
	}
	return tags, nil
}

// routeOptionKeys are the keys of a route rule's action, not conditions.
var routeOptionKeys = []string{
	"type", "inbound", "action", "outbound", "override_address", "override_port", "network_strategy", "fallback_delay",
	"udp_disable_domain_unmapping", "udp_connect", "udp_timeout", "tls_fragment", "tls_fragment_fallback_delay",
	"tls_record_fragment", "tls_spoof", "tls_spoof_method", "mitm", "method", "no_drop",
}

// dnsOptionKeys are the keys of a DNS rule's action, not conditions.
var dnsOptionKeys = []string{
	"type", "inbound", "action", "server", "servers", "speculative", "race", "timeout", "strategy", "disable_cache",
	"disable_optimistic_cache", "rewrite_ttl", "client_subnet", "remove_client_subnet", "method", "no_drop",
	"rcode", "answer", "ns", "extra",
}

// catchAll reports whether rule takes every connection (or query) it
// sees: it matches on its inbounds alone and its action ends the
// matching.
func catchAll(rule map[string]any, dns bool) bool {
	options, final := routeOptionKeys, []string{"", "route", "reject", "hijack-dns", "bypass"}
	if dns {
		options, final = dnsOptionKeys, []string{"", "route", "reject", "predefined"}
	}
	for key := range rule {
		if !slices.Contains(options, key) {
			return false
		}
	}
	action, _ := rule["action"].(string)
	return slices.Contains(final, action)
}

// mitmSkipActions are the route actions that take the mitm option.
var mitmSkipActions = []string{"", "route", "route-options", "bypass"}

// hostAddresses are the destinations a fragment's connections never
// reach: this computer itself, where kiko-server's API, the other
// fragments' inbounds and the document's listen.
var hostAddresses = map[string]any{
	"ip_cidr":       []any{"127.0.0.0/8", "::1/128", "0.0.0.0/8", "::/128", "::ffff:127.0.0.0/104", "::ffff:0.0.0.0/104"},
	"domain":        []any{"localhost"},
	"domain_suffix": []any{".localhost"},
}

// mergeFragments adds fragments to config, the document's configuration:
// their entries after the document's, their rules before the document's
// (route and DNS), with a rule refusing this computer's addresses first, a
// catch-all refusing the rest of each fragment's connections and a guard
// refusing every fragment inbound before the document's rules. A fragment
// naming a tag the document lacks, or refusing (its mode), keeps only its
// inbounds, refusing their connections; one left out is not added. It
// answers each fragment's status.
func (s *server) mergeFragments(config map[string]any, fragments []namedFragment) ([]fragmentStatus, error) {
	doc, err := scanDocument(config)
	if err != nil || len(fragments) == 0 {
		return nil, err
	}
	mitm, refuseLocal := s.mitmSupported(), s.refuseLocalSupported()
	var inbounds, outbounds, servers, ruleSets, routeRules, dnsRules []any
	var guard []any
	statuses := make([]fragmentStatus, 0, len(fragments))
	for _, f := range fragments {
		status := fragmentStatus{Name: f.name, State: "running"}
		tags, refs, err := validateFragment(f.name, f.fragment)
		switch {
		case err != nil:
			status.State, status.Reason = "left-out", err.Error()
		case f.mode == fragmentLeftOut:
			status.State, status.Reason = "left-out", f.reason
		case f.mode == fragmentRefusing:
			status.State, status.Reason = "refusing", f.reason
		}
		if missing := doc.missing(refs); err == nil && len(missing) > 0 {
			status.Missing = missing
			if status.State == "running" {
				status.State, status.Reason = "refusing", "The applied configuration has no "+strings.Join(missing, ", ")
			}
		}
		if direct := doc.directRefs(refs); err == nil && len(direct) > 0 && status.State == "running" {
			status.State, status.Reason = "refusing", "A fragment dials directly through its own direct outbound, not "+strings.Join(direct, ", ")
		}
		statuses = append(statuses, status)
		if status.State == "left-out" {
			s.logFragment(fmt.Sprintf("[kiko] Fragment %s left out: %s", f.name, status.Reason))
			continue
		}
		own := make([]any, 0, len(tags.inbounds))
		for _, tag := range tags.inbounds {
			own = append(own, tag)
		}
		guard = append(guard, own...)
		body := f.fragment
		if status.State == "refusing" {
			// Fail closed: the inbounds stay, refusing what they take.
			s.logFragment(fmt.Sprintf("[kiko] Fragment %s refuses its connections: %s", f.name, status.Reason))
			body = fragment{Inbounds: f.Inbounds}
		}
		for _, in := range body.Inbounds {
			inbounds = append(inbounds, in)
		}
		for _, o := range body.Outbounds {
			if o["type"] == "direct" {
				if refuseLocal {
					o["refuse_local"] = true
				} else {
					delete(o, "refuse_local")
				}
			}
			outbounds = append(outbounds, o)
		}
		for _, d := range body.DNS.Servers {
			servers = append(servers, d)
		}
		for _, r := range body.Route.RuleSet {
			ruleSets = append(ruleSets, r)
		}
		host := map[string]any{"inbound": own, "action": "reject"}
		for key, value := range hostAddresses {
			host[key] = value
		}
		routeRules = append(routeRules, host)
		if mitm {
			// Another app's connections are never decrypted.
			routeRules = append(routeRules, map[string]any{"inbound": own, "action": "route-options", "mitm": "skip"})
		}
		for _, rule := range body.Route.Rules {
			if action, _ := rule["action"].(string); mitm && slices.Contains(mitmSkipActions, action) {
				rule["mitm"] = "skip"
			}
			routeRules = append(routeRules, rule)
		}
		if n := len(body.Route.Rules); n == 0 || !catchAll(body.Route.Rules[n-1], false) {
			routeRules = append(routeRules, map[string]any{"inbound": own, "action": "reject"})
		}
		for _, rule := range body.DNS.Rules {
			dnsRules = append(dnsRules, rule)
		}
		if n := len(body.DNS.Rules); n == 0 || !catchAll(body.DNS.Rules[n-1], true) {
			dnsRules = append(dnsRules, map[string]any{"inbound": own, "action": "reject"})
		}
	}
	if len(guard) == 0 {
		return statuses, nil
	}
	routeRules = append(routeRules, map[string]any{"inbound": guard, "action": "reject"})
	dnsRules = append(dnsRules, map[string]any{"inbound": guard, "action": "reject"})
	list := func(value any) []any { items, _ := value.([]any); return items }
	config["inbounds"] = append(list(config["inbounds"]), inbounds...)
	if len(outbounds) > 0 {
		config["outbounds"] = append(list(config["outbounds"]), outbounds...)
	}
	dns, route := configSection(config, "dns"), configSection(config, "route")
	if len(servers) > 0 {
		dns["servers"] = append(list(dns["servers"]), servers...)
	}
	dns["rules"] = append(dnsRules, list(dns["rules"])...)
	route["rules"] = append(routeRules, list(route["rules"])...)
	if len(ruleSets) > 0 {
		route["rule_set"] = append(list(route["rule_set"]), ruleSets...)
	}
	return statuses, nil
}

// refuseLocalProbe carries the direct outbound's refuse_local option: a
// core without it rejects it.
const refuseLocalProbe = `{"outbounds":[{"type":"direct","tag":"probe","refuse_local":true}]}`

// refuseLocalSupported reports, once, whether the core's direct outbound
// refuses this computer's own addresses after resolution (refuse_local);
// without it, a fragment's direct outbound reaches a name that resolves
// to them.
func (s *server) refuseLocalSupported() bool {
	s.refuseLocal.once.Do(func() {
		if s.singBox == "" || s.dataDir == "" {
			return
		}
		path := filepath.Join(s.dataDir, "runtime", "refuse-local-probe.json")
		if atomicWrite(path, []byte(refuseLocalProbe), 0o600) != nil {
			return
		}
		defer os.Remove(path)
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		s.refuseLocal.supported = hiddenCommandContext(ctx, s.singBox, "check", "-c", path).Run() == nil
		if !s.refuseLocal.supported {
			s.logFragment("[kiko] The core's direct outbound cannot refuse this computer's addresses after resolution (refuse_local); update kiko-core")
		}
	})
	return s.refuseLocal.supported
}

func (s *server) logFragment(line string) {
	if s.logs != nil {
		s.logs.add(line)
	}
}

// fragmentsDir holds the saved fragments.
func (s *server) fragmentsDir() string { return filepath.Join(s.dataDir, "runtime", "fragments") }

func (s *server) fragmentPath(name string) string {
	return filepath.Join(s.fragmentsDir(), name+".json")
}

// loadFragments reads the saved fragments in the order of their names.
func (s *server) loadFragments() ([]namedFragment, error) {
	if s.dataDir == "" {
		return nil, nil
	}
	entries, err := os.ReadDir(s.fragmentsDir())
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var out []namedFragment
	for _, entry := range entries {
		name, ok := strings.CutSuffix(entry.Name(), ".json")
		if !ok || entry.IsDir() || !fragmentNamePattern.MatchString(name) {
			continue
		}
		data, err := os.ReadFile(filepath.Join(s.fragmentsDir(), entry.Name()))
		if err != nil {
			return nil, err
		}
		f, err := decodeFragment(data)
		if err != nil {
			s.logFragment(fmt.Sprintf("[kiko] Fragment %s left out: %s", name, err.Error()))
			continue
		}
		out = append(out, namedFragment{name: name, fragment: f})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].name < out[j].name })
	return out, nil
}

// fragmentRuleOffsets are how many route and DNS rules of a runtime
// configuration come before the document's: the fragments' rules, which
// name fragment inbounds alone (the document's may not).
func fragmentRuleOffsets(runtime []byte) (route, dns int) {
	var config struct {
		Route struct {
			Rules []map[string]any `json:"rules"`
		} `json:"route"`
		DNS struct {
			Rules []map[string]any `json:"rules"`
		} `json:"dns"`
	}
	if json.Unmarshal(runtime, &config) != nil {
		return 0, 0
	}
	count := func(rules []map[string]any) int {
		n := 0
		for _, rule := range rules {
			tags := stringList(rule["inbound"])
			if len(tags) == 0 || slices.ContainsFunc(tags, func(tag string) bool { return !strings.HasPrefix(tag, fragmentTagPrefix) }) {
				break
			}
			n++
		}
		return n
	}
	return count(config.Route.Rules), count(config.DNS.Rules)
}
