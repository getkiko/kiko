// Package emit turns the document into a sing-box configuration. It is
// the only place ids become tags: the
// document references entities by id, and the configuration by tag.
package emit

import (
	"bytes"
	"encoding/json"
	"slices"
	"sort"
	"strconv"
	"strings"

	"github.com/getkiko/kiko/app/mygo/locales"

	"github.com/getkiko/kiko/app/mygo/internal/api"
	"github.com/getkiko/kiko/app/mygo/internal/model"
	"github.com/getkiko/kiko/app/mygo/internal/schema"
	"github.com/getkiko/kiko/app/mygo/internal/schema/jsv"
)

// Options are the host's inputs to emitting.
type Options struct {
	NetworkConfigs []*model.NetworkConfig
	// LocalAddresses are the host's detected interface addresses.
	LocalAddresses []string
	// LocalRuleSetCatalog, when set, lists bundled rule set files (the
	// Android app's): user rule sets are emitted as local files.
	LocalRuleSetCatalog model.LocalRuleSetCatalog
	// LocalBasePath is the directory custom local rule set files live in.
	LocalBasePath string
}

// Result is the emitted configuration with its diagnostics.
type Result struct {
	// JSON is the configuration, indented as JSON.stringify(config, null, 2).
	JSON []byte
	// Config is the configuration decoded from JSON.
	Config map[string]any
	// Warnings are adjustments the emitter made (skipped or renamed parts).
	Warnings []string
	// Errors block applying the configuration.
	Errors []string
	// DependencyErrors are the dependency cycles among Errors.
	DependencyErrors []string
	// RuleMap names the route rules that come from the route table, by
	// their index in route.rules; generated rules have no entry.
	RuleMap []api.RuleRef
	// DNSRuleMap names the DNS rules that come from the DNS table by their
	// index in dns.rules (Section "dns"), dns.final at index -1.
	DNSRuleMap []api.RuleRef
}

// orderedSet keeps the first insertion order of strings.
type orderedSet struct {
	order []string
	seen  map[string]bool
}

func (s *orderedSet) add(v string) {
	if s.seen == nil {
		s.seen = map[string]bool{}
	}
	if !s.seen[v] {
		s.seen[v] = true
		s.order = append(s.order, v)
	}
}

func (s *orderedSet) has(v string) bool { return s.seen[v] }

type dnsInstance struct {
	server *model.DNSServer
	detour string
	tag    string
}

// emitter holds the state of one Emit call.
type emitter struct {
	// scriptTypes maps the tag of each emitted script to its type.
	scriptTypes map[string]string
	doc         *model.Doc
	// source is the document before expansion, numbered as the route
	// table numbers it.
	source   *model.Doc
	options  Options
	platform string
	warnings []string
	errors   []string

	skippedLabels []string
	skipped       map[string]*orderedSet

	enabledOut       []*model.Outbound
	enabledEndpoints []*model.Endpoint
	outboundByID     map[string]*model.Outbound
	tagOf            map[string]string

	enabledDNS   []*model.DNSServer
	dnsByID      map[string]*model.DNSServer
	dnsTagOf     map[string]string
	dnsUsed      orderedSet
	instanceKeys []string
	instances    map[string]*dnsInstance
	dnsErrors    map[string]bool
	detourErrors map[string]string
	inTagOf      map[string]string
	// emptyGroups are enabled groups left without a usable member; they are
	// not emitted, so nothing may reference their tags.
	// The value is the group's claimed tag, for messages.
	emptyGroups map[string]string
	// chain holds the copies proxy chains emit (chain.go).
	chain       chainState
	outbounds   []any
	endpoints   []any
	rsTags      orderedSet
	ruleSets    []any
	localSource string
	hasLocalSet bool
	localAddrs  []string
	dnsServers  []any
	coreDNSTag  string
	// ruleRefs are the route (and DNS) table rules of emitted route (and
	// DNS) rules.
	ruleRefs map[*object]api.RuleRef
	ordinals map[string]map[string]int
}

func (e *emitter) noteSkip(where string) func(label string) {
	return func(label string) {
		set, ok := e.skipped[label]
		if !ok {
			set = &orderedSet{}
			e.skipped[label] = set
			e.skippedLabels = append(e.skippedLabels, label)
		}
		set.add(where)
	}
}

func (e *emitter) resolve(id string) (string, bool) {
	if id == "" {
		return "", false
	}
	tag, ok := e.tagOf[id]
	return tag, ok
}

func (e *emitter) resolveIn(id string) (string, bool) {
	if id == "" {
		return "", false
	}
	tag, ok := e.inTagOf[id]
	return tag, ok
}

func (e *emitter) dnsError(message string) {
	if !e.dnsErrors[message] {
		e.dnsErrors[message] = true
		e.errors = append(e.errors, message)
	}
}

// resolveDNS returns the tag of a DNS server used with a query detour,
// creating a shadow copy of the server for each detour it is used with.
func (e *emitter) resolveDNS(id, detour string) (string, bool) {
	if id == "" {
		return "", false
	}
	server, ok := e.dnsByID[id]
	if !ok {
		e.dnsError(locales.EmitDnsServerGone(id))
		return "", false
	}
	if detour != "" && !model.DNSTargetSupportsDetour(server) {
		e.dnsError(locales.EmitDnsDetourProtocolDefault(server.Tag, server.Type))
		return "", false
	}
	if detour != "" {
		problem, ok := e.detourErrors[detour]
		if !ok {
			problem = model.DNSDetourError(e.doc, detour)
			e.detourErrors[detour] = problem
		}
		if problem != "" {
			e.dnsError(locales.EmitDnsDetourProblem(server.Tag, problem))
			return "", false
		}
	}
	key := id + "\x00" + detour
	if existing, ok := e.instances[key]; ok {
		return existing.tag, true
	}
	tag := e.dnsTagOf[id]
	if detour != "" {
		detourTag, _ := e.resolve(detour)
		base := "shadow " + tag + " · " + detourTag
		tag = base
		for n := 2; e.dnsUsed.has(tag); n++ {
			tag = base + " " + strconv.Itoa(n)
		}
		e.dnsUsed.add(tag)
	}
	e.instanceKeys = append(e.instanceKeys, key)
	e.instances[key] = &dnsInstance{server: server, detour: detour, tag: tag}
	return tag, true
}

// Emit builds the sing-box configuration of doc.
func Emit(doc *model.Doc, options Options) Result {
	expanded, expandErrors := model.ExpandNetworkDoc(model.MigrateProxyChains(model.MigrateDNSDetours(doc)), options.NetworkConfigs)
	expanded, moduleIssues := sanitizeModules(expanded)
	e := &emitter{
		doc: expanded, options: options, errors: append([]string{}, expandErrors...),
		skipped: map[string]*orderedSet{}, outboundByID: map[string]*model.Outbound{}, tagOf: map[string]string{},
		dnsByID: map[string]*model.DNSServer{}, dnsTagOf: map[string]string{}, instances: map[string]*dnsInstance{},
		dnsErrors: map[string]bool{}, detourErrors: map[string]string{}, inTagOf: map[string]string{},
		emptyGroups: map[string]string{}, source: doc, ruleRefs: map[*object]api.RuleRef{},
		ordinals: map[string]map[string]int{},
	}
	e.warnings = append(e.warnings, moduleIssues...)
	return e.run()
}

func (e *emitter) run() Result {
	doc := e.doc
	e.platform = doc.Platform
	if e.platform == "" {
		e.platform = model.PlatformLinux
	}
	platform := e.platform

	e.enabledOut = enabledOutbounds(doc)
	for _, o := range e.enabledOut {
		e.outboundByID[o.ID] = o
	}
	e.expandGroupFilters()
	enabledIn := enabledInbounds(doc)
	isEmptyDirect := func(id string) bool {
		o := e.outboundByID[id]
		if id == "" || o == nil || o.Type != "direct" {
			return false
		}
		for _, v := range o.Fields {
			if !isEmpty(v) {
				return false
			}
		}
		return true
	}

	e.enabledEndpoints = enabledEndpoints(doc)
	var renamed []string
	e.tagOf, renamed = outboundTags(e.enabledOut, e.enabledEndpoints)
	for _, t := range renamed {
		e.warnings = append(e.warnings, locales.EmitTagRenamed(t))
	}
	e.dropEmptyGroups()

	for _, s := range doc.DNS.Servers {
		if s.Enabled {
			e.enabledDNS = append(e.enabledDNS, s)
		}
	}
	if problem := model.FakeIPServerError(e.enabledDNS, doc.DNS.Final); problem != "" {
		e.errors = append(e.errors, problem)
	}
	for _, s := range e.enabledDNS {
		tag := strings.TrimSpace(s.Tag)
		if tag == "" {
			tag = s.Type
		}
		if e.dnsUsed.has(tag) {
			suffix := 2
			for e.dnsUsed.has(tag + " " + strconv.Itoa(suffix)) {
				suffix++
			}
			tag = tag + " " + strconv.Itoa(suffix)
		}
		e.dnsUsed.add(tag)
		e.dnsTagOf[s.ID] = tag
	}
	// new Map keeps the last of duplicate ids.
	for _, s := range e.enabledDNS {
		e.dnsByID[s.ID] = s
	}

	// The scripts are built first: route and DNS rules name rule and dns
	// scripts by tag and need to know which of them exist.
	var scripts []any
	var scriptNotes []string
	if doc.HTTPTools != nil {
		merged, moduleWarnings := withModuleScripts(doc.HTTPTools)
		var scriptWarnings []string
		scripts, scriptWarnings = scriptsConfig(merged)
		scriptNotes = append(moduleWarnings, scriptWarnings...)
	}
	e.scriptTypes = scriptTypesOf(scripts)

	e.emitOutbounds()
	e.emitEndpoints()
	services := e.emitServices()
	inbounds := e.emitInbounds(enabledIn)
	e.emitRuleSets()
	route, routeRules := e.emitRoute(inbounds)
	e.emitTailscaleDirect(route, routeRules, services, isEmptyDirect)
	e.emitInboundResolve(route, enabledIn)

	finalTag, finalOK := e.resolve(doc.Route.Final.ID())
	if doc.Route.Final.Valid() && !finalOK {
		target := model.FindOutboundTarget(doc, doc.Route.Final.ID())
		if tag, empty := e.emptyGroups[doc.Route.Final.ID()]; empty {
			e.errors = append(e.errors, locales.EmitFinalEmptyGroup(tag))
		} else if target.Valid() {
			e.errors = append(e.errors, locales.EmitFinalDisabled(orUnnamed(target.Tag())))
		} else {
			e.errors = append(e.errors, locales.EmitFinalDeleted())
		}
	}
	if !doc.Route.AutoDetectInterface && strings.TrimSpace(doc.Route.DefaultInterface) != "" {
		route.set("default_interface", strings.TrimSpace(doc.Route.DefaultInterface))
	}
	var leaseFiles []string
	for _, p := range doc.Route.DHCPLeaseFiles {
		if p = strings.TrimSpace(p); p != "" {
			leaseFiles = append(leaseFiles, p)
		}
	}
	if slices.ContainsFunc(leaseFiles, func(p string) bool { return !strings.HasPrefix(p, "/") || strings.Contains(p, "\x00") }) {
		e.errors = append(e.errors, locales.EmitDhcpLeaseAbsolute())
	}
	if len(leaseFiles) > 0 {
		route.set("dhcp_lease_files", anyStrings(uniqueStrings(leaseFiles)))
	}
	if len(e.ruleSets) > 0 {
		route.set("rule_set", e.ruleSets)
	}
	var clients []*model.HTTPClient
	for _, c := range doc.HTTPClients {
		if c.Enabled {
			clients = append(clients, c)
		}
	}
	var httpClients []any
	for _, c := range clients {
		client := obj("tag", c.Tag)
		if tag, ok := e.resolve(c.Detour.ID()); ok && tag != "" {
			client.set("detour", tag)
		} else if c.Detour.Valid() {
			e.errors = append(e.errors, e.detourError(locales.EmitHttpClientLabel(orUnnamed(c.Tag)), c.Detour.ID()))
		}
		httpClients = append(httpClients, client)
	}
	if doc.Route.DefaultHTTPClient.Valid() {
		if tag, ok := e.httpClientTag(doc.Route.DefaultHTTPClient.ID(), locales.EmitRouteDefault()); ok && tag != "" {
			route.set("default_http_client", tag)
		}
	}
	if finalOK && finalTag != "" {
		route.set("final", finalTag)
	}

	dns := e.emitDNS(route)

	config := obj(
		"log", obj("level", doc.Log.Level, "timestamp", doc.Log.Timestamp),
		"dns", dns,
		"inbounds", inbounds,
		"outbounds", e.outbounds,
	)
	if len(e.endpoints) > 0 {
		config.set("endpoints", e.endpoints)
	}
	config.set("route", route)
	if len(services) > 0 {
		config.set("services", services)
	}
	if len(httpClients) > 0 {
		config.set("http_clients", httpClients)
	}
	mitm, mitmWarnings := mitmConfig(doc)
	if mitm != nil {
		config.set("mitm", mitm)
	}
	e.warnings = append(e.warnings, mitmWarnings...)
	e.warnings = append(e.warnings, scriptNotes...)
	if len(scripts) > 0 {
		config.set("scripts", scripts)
	}
	// The script store lives in the cache file: enabling any script turns
	// it on.
	cacheFile := doc.Experimental.CacheFile || len(scripts) > 0
	if doc.Experimental.ClashAPI || cacheFile {
		exp := obj()
		if doc.Experimental.ClashAPI {
			controller := doc.Experimental.ExternalController
			if controller == "" {
				controller = "127.0.0.1:9090"
			}
			mode := doc.Experimental.DefaultMode
			if mode == "" {
				mode = "Rule"
			}
			exp.set("clash_api", obj("external_controller", controller, "default_mode", mode))
		}
		if cacheFile {
			exp.set("cache_file", obj("enabled", true, "store_fakeip", false))
		}
		config.set("experimental", exp)
	}

	var compact bytes.Buffer
	encode(&compact, config)
	var decoded map[string]any
	_ = json.Unmarshal(compact.Bytes(), &decoded)
	dependencyErrors := ConfigDependencyErrors(decoded)
	e.errors = append(e.errors, dependencyErrors...)

	platLabel := schema.PlatformLabel[platform]
	for _, label := range e.skippedLabels {
		list := e.skipped[label].order
		at := strings.Join(list, locales.CommonListSep())
		if len(list) > 3 {
			at = locales.EmitAndMore(strings.Join(list[:3], locales.CommonListSep()), strconv.Itoa(len(list)))
		}
		e.warnings = append(e.warnings, locales.EmitPlatformUnsupported(platLabel, label, at))
	}

	var indented bytes.Buffer
	_ = json.Indent(&indented, compact.Bytes(), "", "  ")
	return Result{JSON: indented.Bytes(), Config: decoded, Warnings: orEmpty(e.warnings), Errors: orEmpty(e.errors), DependencyErrors: orEmpty(dependencyErrors),
		RuleMap: e.ruleMap(route), DNSRuleMap: e.dnsRuleMap(dns)}
}

func orEmpty(list []string) []string {
	if list == nil {
		return []string{}
	}
	return list
}

func orUnnamed(tag string) string {
	if tag == "" {
		return locales.CommonUnnamed()
	}
	return tag
}

// expandGroupFilters gives groups with a filter the members it selects
// after their explicit ones (model.GroupMembers), on copies of the groups;
// groups without one stay as they are.
func (e *emitter) expandGroupFilters() {
	for i, o := range e.enabledOut {
		if !model.IsGroup(o.Type) || !o.Filter.Active() {
			continue
		}
		tag := orUnnamed(o.Tag)
		if problem := o.Filter.Error(); problem != "" {
			e.warnings = append(e.warnings, locales.EmitGroupFilterIgnored(tag, problem))
		}
		c := *o
		c.Members = model.GroupMembers(e.doc, o)
		e.enabledOut[i], e.outboundByID[o.ID] = &c, &c
	}
}

// dropEmptyGroups unresolves groups that have no usable member, directly
// or through groups that are themselves empty: they are skipped when
// emitting, and a reference to their tag would make sing-box refuse the
// configuration. Their tags stay claimed, so other tags do not change.
func (e *emitter) dropEmptyGroups() {
	for changed := true; changed; {
		changed = false
		for _, o := range e.enabledOut {
			if _, empty := e.emptyGroups[o.ID]; empty || !model.IsGroup(o.Type) {
				continue
			}
			if !slices.ContainsFunc(o.Members, func(id string) bool { t, ok := e.resolve(id); return ok && t != "" }) {
				e.emptyGroups[o.ID] = e.tagOf[o.ID]
				delete(e.tagOf, o.ID)
				changed = true
			}
		}
	}
}

// detourError is the error of a detour that does not resolve: emitting
// without it would send the traffic direct instead of through the chain
// the user chose.
func (e *emitter) detourError(owner, id string) string {
	target := model.FindOutboundTarget(e.doc, id)
	if tag, empty := e.emptyGroups[id]; empty {
		return locales.EmitDetourEmptyGroup(owner, tag)
	}
	if target.Valid() {
		return locales.EmitDetourUnavailable(owner, orUnnamed(target.Tag()))
	}
	return locales.EmitDetourDeleted(owner)
}

// httpClientTag is the tag of the enabled HTTP client id names; a client
// that is missing or disabled is an error, so requests do not leave
// through another route.
func (e *emitter) httpClientTag(id, owner string) (string, bool) {
	for _, c := range e.doc.HTTPClients {
		if c.ID == id {
			if c.Enabled {
				return c.Tag, true
			}
			e.errors = append(e.errors, locales.EmitHttpClientDisabled(owner, orUnnamed(c.Tag)))
			return "", false
		}
	}
	e.errors = append(e.errors, locales.EmitHttpClientDeleted(owner))
	return "", false
}

func (e *emitter) emitOutbounds() {
	for _, ob := range e.enabledOut {
		tag, ok := e.tagOf[ob.ID]
		if !ok {
			tag = e.emptyGroups[ob.ID]
		}
		o := e.outboundObject(ob, tag, locales.EmitOutboundLabel(tag))
		if ob.Type == "wireguard" {
			e.warnings = append(e.warnings, locales.EmitWireGuardOutboundRemoved(tag))
		}
		if model.IsGroup(ob.Type) {
			members := []any{}
			for _, mid := range ob.Members {
				t, ok := e.resolve(mid)
				if !ok || t == "" {
					e.warnings = append(e.warnings, locales.EmitGroupBadMember(tag))
					continue
				}
				members = append(members, t)
			}
			if len(members) == 0 {
				e.warnings = append(e.warnings, locales.EmitGroupNoMembers(tag))
				continue
			}
			o.set("outbounds", members)
			if ob.Type == "selector" {
				d, ok := e.resolve(idOf(ob.Fields["default_ref"]))
				o.del("default_ref")
				if ok && d != "" && slices.Contains(members, any(d)) {
					o.set("default", d)
				}
			}
		} else if !model.OutboundTakesChain(ob.Type) {
			// A type without a detour has no chain to dial through.
		} else if detour, ok := e.chainDetour(locales.EmitOutboundLabel(tag), ob.Chain); ok && detour != "" {
			o.set("detour", detour)
		}
		e.outbounds = append(e.outbounds, prune(o))
	}
	e.flushChainCopies()
	if e.outbounds == nil {
		e.outbounds = []any{}
	}
}

func (e *emitter) emitEndpoints() {
	for _, ep := range e.enabledEndpoints {
		tag := e.tagOf[ep.ID]
		o := obj("type", ep.Type, "tag", tag)
		applyFields(o, ep.Fields, schema.EndpointSchema[ep.Type], e.resolve, e.platform, e.noteSkip(locales.EmitEndpointLabel(tag)), nil, e.resolveDNS)
		o.del("detour")
		if !model.EndpointTakesChain(ep.Type) {
			// No detour, no chain.
		} else if detour, ok := e.chainDetour(locales.EmitEndpointLabel(tag), ep.Chain); ok && detour != "" {
			o.set("detour", detour)
		}
		postProcessEndpoint(ep.Type, o, ep.Fields, &e.warnings)
		e.endpoints = append(e.endpoints, prune(o))
	}
	e.flushChainCopies()
}

func usbDevices(list []schema.UsbDeviceMatch) []any {
	out := make([]any, len(list))
	for i, d := range list {
		o := obj()
		if d.BusID != "" {
			o.set("bus_id", d.BusID)
		}
		if d.VendorID != nil {
			o.set("vendor_id", *d.VendorID)
		}
		if d.ProductID != nil {
			o.set("product_id", *d.ProductID)
		}
		if d.Serial != "" {
			o.set("serial", d.Serial)
		}
		out[i] = o
	}
	return out
}

func (e *emitter) emitServices() []any {
	doc, platform := e.doc, e.platform
	var tailscale []*model.Endpoint
	for _, ep := range e.enabledEndpoints {
		if ep.Type == "tailscale" {
			tailscale = append(tailscale, ep)
		}
	}
	var services []any
	tags := orderedSet{}
	for _, sv := range doc.Services {
		if !sv.Enabled {
			continue
		}
		label := locales.T(schema.TypeLabel[sv.Type])
		if label == "" {
			label = sv.Type
		}
		if !schema.ServiceAvailable(sv.Type, platform) {
			e.warnings = append(e.warnings, locales.EmitServiceUnavailable(schema.PlatformLabel[platform], label, schema.ServiceUnavailableReason(sv.Type, platform)))
			continue
		}
		base := strings.TrimSpace(sv.Tag)
		if base == "" {
			base = sv.Type
		}
		tag := base
		for n := 2; tags.has(tag); n++ {
			tag = base + " " + strconv.Itoa(n)
		}
		tags.add(tag)
		o := obj("type", sv.Type, "tag", tag)
		applyFields(o, sv.Fields, schema.ServiceSchema[sv.Type], e.resolve, platform, e.noteSkip(locales.EmitServiceLabel(tag)), nil, e.resolveDNS)
		o.del("devices")
		devices := schema.NormalizeUsbDevices(sv.Fields["devices"])
		if sv.Type == "usbip-server" {
			dynamic := sv.Fields["provider"] == "dynamic"
			if dynamic {
				o.set("provider", "dynamic")
			} else {
				o.del("provider")
				if len(devices) == 0 {
					e.warnings = append(e.warnings, locales.EmitServiceNoDevices(label, tag))
					continue
				}
				o.set("devices", usbDevices(devices))
			}
			listen := jsv.Text(sv.Fields["listen"])
			if dynamic {
				e.warnings = append(e.warnings, locales.EmitServiceDynamic(label, tag))
			}
			if len(tailscale) > 0 && listen != "" && !model.IsWildcardHost(listen) && !model.IsLoopbackHost(listen) {
				e.warnings = append(e.warnings, locales.EmitServiceSpecificIP(label, tag, listen))
			} else if len(tailscale) == 0 && listen != "" && model.IsLoopbackHost(listen) {
				e.warnings = append(e.warnings, locales.EmitServiceLoopbackOnly(label, tag))
			}
		} else {
			server := jsv.Text(sv.Fields["server"])
			if server == "" {
				e.warnings = append(e.warnings, locales.EmitServiceNoServer(label, tag))
				continue
			}
			if len(devices) > 0 {
				o.set("devices", usbDevices(devices))
			}
			detourID := refValue(sv.Fields["detour"])
			target := model.FindOutboundTarget(doc, detourID)
			_, resolved := e.resolve(detourID)
			if detourID != "" && !resolved {
				e.errors = append(e.errors, e.detourError(locales.EmitServiceTagLabel(label, tag), detourID))
			}
			detourIsTailscale := target.Valid() && target.Type() == "tailscale" && resolved
			if model.IsTailnetHost(server) && !detourIsTailscale {
				e.warnings = append(e.warnings, locales.EmitServiceTailscaleAddr(label, tag, server))
			}
		}
		services = append(services, prune(o))
	}
	return services
}

var removedInboundKeys = []string{"sniff", "sniff_override_destination", "sniff_timeout", "domain_strategy", "udp_disable_domain_unmapping"}

func (e *emitter) emitInbounds(enabledIn []*model.Inbound) []any {
	var renamed []string
	e.inTagOf, renamed = inboundTags(enabledIn)
	for _, tag := range renamed {
		e.warnings = append(e.warnings, locales.EmitInboundTagRenamed(tag))
	}
	inbounds := []any{}
	for _, ib := range enabledIn {
		tag := e.inTagOf[ib.ID]
		o := obj("type", ib.Type, "tag", tag)
		table := schema.InboundSchema[ib.Type]
		applyFields(o, ib.Fields, table, e.resolve, e.platform, e.noteSkip(locales.EmitInboundLabel(tag)), e.resolveIn, e.resolveDNS)
		var detourField *schema.Field
		for i := range table {
			if table[i].Key == "detour" {
				detourField = &table[i]
				break
			}
		}
		if ref := ib.Fields["detour"]; jsv.Truthy(ref) && detourField != nil {
			var ok bool
			if detourField.Type == schema.Ref {
				_, ok = e.resolve(idOf(ref))
			} else {
				_, ok = e.resolveIn(idOf(ref))
			}
			if !ok {
				o.del("detour")
				kind := locales.CommonInbound()
				if detourField.Type == schema.Ref {
					kind = locales.CommonOutbound()
				}
				e.warnings = append(e.warnings, locales.EmitInboundDetourCleared(tag, kind))
			}
		}
		postProcessInbound(ib.Type, o, ib.Fields, e.platform)
		removed := slices.Clone(removedInboundKeys)
		if ib.Type == "tun" {
			removed = append(removed, "gso", "endpoint_independent_nat")
		}
		for _, k := range removed {
			if !o.has(k) {
				continue
			}
			o.del(k)
			hint := locales.EmitHintUseSniffAction()
			if k == "gso" || k == "endpoint_independent_nat" {
				hint = locales.EmitHintNoReplacement()
			}
			e.warnings = append(e.warnings, locales.EmitInboundFieldRemoved(tag, k, hint))
		}
		inbounds = append(inbounds, prune(o))
	}
	if len(inbounds) == 0 {
		e.warnings = append(e.warnings, locales.EmitNoInbounds())
	}
	return inbounds
}

func (e *emitter) remoteRuleSet(rs *model.RuleSet) *object {
	interval := rs.UpdateInterval
	if interval == "" {
		interval = "24h0m0s"
	}
	definition := obj("type", "remote", "tag", rs.Tag, "url", rs.URL, "update_interval", interval)
	if rs.HTTPClient.Valid() {
		if tag, ok := e.httpClientTag(rs.HTTPClient.ID(), locales.EmitRuleSetLabel(rs.Tag)); ok && tag != "" {
			definition.set("http_client", tag)
		}
	}
	return definition
}

func (e *emitter) emitRuleSets() {
	doc := e.doc
	imported := map[string]*model.RuleSet{}
	for _, rs := range doc.Route.RuleSets {
		if model.IsImportedRuleSet(rs) {
			imported[rs.Tag] = rs
		}
	}
	useLocal := e.options.LocalRuleSetCatalog != nil
	push := func(tag string, v *object) {
		e.ruleSets = append(e.ruleSets, withOverrides(doc, tag, v))
		e.rsTags.add(tag)
	}
	for _, tag := range model.UsedRuleSetTags(doc) {
		var configured *model.RuleSet
		for _, rs := range doc.Route.RuleSets {
			if rs.Tag == tag {
				configured = rs
				break
			}
		}
		if configured != nil && !configured.Enabled {
			e.warnings = append(e.warnings, locales.EmitRuleSetDisabledRef(tag))
			continue
		}
		custom := imported[tag]
		if custom != nil && custom.Mode == "remote" {
			push(tag, e.remoteRuleSet(custom))
			continue
		}
		if model.IsBuiltinRuleSet(tag) {
			if useLocal {
				if local, ok := e.options.LocalRuleSetCatalog[tag]; ok {
					push(tag, obj("type", "local", "tag", tag, "format", local.Format, "path", local.Path))
				} else {
					e.errors = append(e.errors, locales.EmitAndroidRuleSetMissing(tag))
				}
			} else if configured != nil && len(configured.Rules) > 0 {
				push(tag, obj("type", "inline", "tag", tag, "rules", configured.Rules))
			} else if u := model.BuiltinRuleSetURL(tag, "srs"); u != "" {
				push(tag, obj("type", "remote", "tag", tag, "url", u, "update_interval", "24h0m0s"))
			} else {
				e.warnings = append(e.warnings, locales.EmitBuiltinRuleSetNotImported(tag))
			}
			continue
		}
		rs := imported[tag]
		if useLocal {
			if local, ok := e.options.LocalRuleSetCatalog[tag]; ok {
				push(tag, obj("type", "local", "tag", tag, "format", local.Format, "path", local.Path))
				continue
			}
		}
		if rs == nil {
			e.warnings = append(e.warnings, locales.EmitRuleSetMissingRef(tag))
			continue
		}
		if rs.Mode == "remote" {
			push(tag, e.remoteRuleSet(rs))
			continue
		}
		if len(rs.Rules) == 0 {
			// The core refuses an inline rule set without rules.
			if strings.TrimSpace(rs.URL) != "" {
				e.warnings = append(e.warnings, locales.EmitRuleSetNotUpdated(tag))
			}
			e.ruleSets = append(e.ruleSets, emptyInlineRuleSet(rs))
			e.rsTags.add(tag)
			continue
		}
		if useLocal {
			path := model.CustomLocalRuleSetPath(rs)
			if e.options.LocalBasePath != "" {
				path = strings.TrimSuffix(e.options.LocalBasePath, "/") + "/" + path
			}
			push(tag, obj("type", "local", "tag", rs.Tag, "format", "source", "path", path))
		} else {
			var rules any
			if rs.Rules != nil {
				rules = rs.Rules
			}
			push(tag, obj("type", "inline", "tag", rs.Tag, "rules", rules))
		}
	}
}

// neverMatch is a domain regex no domain matches.
const neverMatch = `[^\s\S]`

// emptyInlineRuleSet is the definition of an inline rule set without
// rules, which the core refuses: its added entries as its rules (they are
// all it has, as nothing is left to remove from), or a rule that never
// matches.
func emptyInlineRuleSet(rs *model.RuleSet) *object {
	var rules []any
	for _, g := range rs.Overrides.AddGroups() {
		rules = append(rules, obj(g.Field, anyStrings(g.Values)))
	}
	if len(rules) == 0 {
		rules = []any{obj("domain_regex", []any{neverMatch})}
	}
	return obj("type", "inline", "tag", rs.Tag, "rules", rules)
}

// withOverrides adds the overrides of the rule set tag names to its
// definition v: the added entries as one headless rule per field, the
// removed values by field. The core applies them to the source each time
// it loads it.
func withOverrides(doc *model.Doc, tag string, v *object) *object {
	var rs *model.RuleSet
	for _, r := range doc.Route.RuleSets {
		if r.Tag == tag {
			rs = r
			break
		}
	}
	if rs == nil || rs.Overrides.Empty() {
		return v
	}
	overrides := obj()
	var add []any
	for _, g := range rs.Overrides.AddGroups() {
		add = append(add, obj(g.Field, anyStrings(g.Values)))
	}
	if len(add) > 0 {
		overrides.set("add", add)
	}
	remove := obj()
	for _, g := range rs.Overrides.RemoveGroups() {
		remove.set(g.Field, anyStrings(g.Values))
	}
	if len(remove.keys) > 0 {
		overrides.set("remove", remove)
	}
	if len(overrides.keys) > 0 {
		v.set("overrides", overrides)
	}
	return v
}

func (e *emitter) ensureLocalSourceSet() {
	if e.hasLocalSet {
		return
	}
	addresses := model.LocalSourceAddresses(e.doc, e.localAddrs)
	e.ruleSets = append(e.ruleSets, obj("type", "inline", "tag", e.localSource, "rules", []any{obj("source_ip_cidr", anyStrings(addresses))}))
	e.hasLocalSet = true
}

// scoped wraps a scope's rule in its source predicate.
func (e *emitter) scoped(owner string, m *object) *object {
	if model.IsLocalScope(owner) {
		e.ensureLocalSourceSet()
	}
	scope := fromMap(model.RouteSourceScope(e.doc, owner, e.localSource))
	if m.len() > 0 {
		return obj("type", "logical", "mode", "and", "rules", []any{scope, m})
	}
	return scope
}

// deviceFinalPrefix starts the id of an owner's default outbound rule.
const deviceFinalPrefix = "device-final:"

func ruleName(name, id string) string {
	if name != "" {
		return name
	}
	return id
}

var listMatchKeys = []string{"ip_cidr", "domain", "domain_suffix", "domain_keyword", "domain_regex",
	"source_ip_cidr", "source_port_range", "port_range", "process_name",
	"process_path", "process_path_regex", "package_name", "user", "auth_user",
	"client", "wifi_ssid", "wifi_bssid", "default_interface_address",
	"network", "network_type", "protocol"}

func hasConditionKey(raw map[string]any) bool {
	for k := range raw {
		if k != "package_apps" {
			return true
		}
	}
	return false
}

func sortedKeys(m map[string]any) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

// convertRouteMatch converts a route rule's match.
func (e *emitter) convertRouteMatch(raw map[string]any) *object { return e.convertMatch(raw, false) }

// convertDNSMatch converts a DNS rule's match as a route rule's, its
// preferred servers being DNS servers and its problems naming a DNS rule.
func (e *emitter) convertDNSMatch(raw map[string]any) *object { return e.convertMatch(raw, true) }

// dnsListMatchKeys are list fields of DNS rules only.
var dnsListMatchKeys = []string{"query_type"}

// dnsRuleKeys are the fields of the core's DNS rules (DefaultDNSRule in
// core/option/rule_dns.go, less the deprecated and schema-omitted ones);
// a DNS rule's other keys, as a traffic rule's client, are skipped.
var dnsRuleKeys = []string{
	"inbound", "ip_version", "query_type", "query_client_subnet", "query_dnssec", "network", "auth_user", "protocol",
	"domain", "domain_suffix", "domain_keyword", "domain_regex", "source_ip_cidr", "source_ip_is_private",
	"source_port", "source_port_range", "port", "port_range", "process_name", "process_path", "process_path_regex",
	"package_name", "package_name_regex", "user", "user_id", "clash_mode", "network_type", "network_is_expensive",
	"network_is_constrained", "wifi_ssid", "wifi_bssid", "interface_address", "network_interface_address",
	"default_interface_address", "source_mac_address", "source_hostname", "preferred_by", "script", "rule_set",
	"rule_set_ip_cidr_match_source", "match_response", "ip_cidr", "ip_is_private", "ip_accept_any",
	"response_rcode", "response_answer", "response_ns", "response_extra", "invert",
}

// conditionName is a condition field's label, its key when it has none.
func conditionName(key string) string {
	if label := model.ConditionLabels()[key]; label != "" {
		return label
	}
	return key
}

// convertMatch converts a stored match to the core's: inbound and preferred
// IDs to tags, ports validated, lists split. dns converts a DNS rule's.
func (e *emitter) convertMatch(raw map[string]any, dns bool) *object {
	doc := e.doc
	m := obj()
	for _, k := range sortedKeys(raw) {
		v := raw[k]
		if k == "package_apps" {
			continue
		}
		if dns && !slices.Contains(dnsRuleKeys, k) {
			e.warnings = append(e.warnings, locales.EmitDnsConditionUnsupported(conditionName(k)))
			continue
		}
		if k == "source_mac_address" || k == "source_hostname" {
			values := model.DeviceValues(v)
			normalized := values
			if k == "source_mac_address" {
				normalized = make([]string, len(values))
				for i, value := range values {
					normalized[i] = model.NormalizeMAC(value)
				}
			}
			if len(values) == 0 || slices.Contains(normalized, "") {
				if k == "source_mac_address" {
					e.errors = append(e.errors, locales.EmitSourceMacInvalid())
				} else {
					e.errors = append(e.errors, locales.EmitSourceHostnameRequired())
				}
			} else {
				m.set(k, anyStrings(uniqueStrings(normalized)))
			}
			continue
		}
		if isEmpty(v) {
			continue
		}
		switch {
		case k == "rule_set":
			var sets []string
			for _, t := range splitList(v) {
				if !e.rsTags.has(t) {
					if dns {
						e.errors = append(e.errors, locales.EmitDnsRuleSetMissing(t))
					} else {
						e.errors = append(e.errors, locales.EmitRouteRuleSetMissing(t))
					}
					continue
				}
				sets = append(sets, t)
			}
			switch {
			case dns && len(sets) == 0:
				e.errors = append(e.errors, locales.EmitDnsRuleSetMissingAny())
			case dns && len(sets) == 1:
				m.set(k, sets[0])
			case len(sets) > 0:
				m.set(k, anyStrings(sets))
			}
		case k == "port" || k == "source_port":
			ports, invalid := validPorts(v)
			if len(invalid) > 0 {
				which := locales.CommonSource()
				if k == "port" {
					which = locales.EmitDestination()
				}
				if dns {
					e.warnings = append(e.warnings, locales.EmitDnsInvalidPort(which, strings.Join(invalid, locales.CommonListSep())))
				} else {
					e.warnings = append(e.warnings, locales.EmitRouteInvalidPort(which, strings.Join(invalid, locales.CommonListSep())))
				}
			}
			if len(ports) > 0 {
				m.set(k, ports)
			}
		case k == "inbound":
			var tags []any
			for _, id := range splitList(v) {
				tag := id
				if slices.ContainsFunc(doc.Inbounds, func(in *model.Inbound) bool { return in.ID == id }) {
					tag, _ = e.resolveIn(id)
				} else if slices.ContainsFunc(doc.Endpoints, func(ep *model.Endpoint) bool { return ep.ID == id }) {
					tag, _ = e.resolve(id)
				}
				if tag != "" {
					tags = append(tags, tag)
				}
			}
			// Dropping every inbound would widen the rule to all of them.
			if len(tags) == 0 {
				if dns {
					e.errors = append(e.errors, locales.EmitDnsInboundsGone())
				} else {
					e.errors = append(e.errors, locales.EmitRouteInboundsGone())
				}
				continue
			}
			m.set(k, tags)
		case k == "preferred_by" && dns:
			var tags []any
			for _, id := range splitList(v) {
				if tag, ok := e.resolveDNS(id, ""); ok && tag != "" {
					tags = append(tags, tag)
				}
			}
			// Dropping every server would widen the rule to all queries.
			if len(tags) == 0 {
				e.errors = append(e.errors, locales.EmitDnsPreferredGone())
				continue
			}
			m.set(k, tags)
		case k == "preferred_by":
			var tags []any
			for _, id := range splitList(v) {
				if tag, ok := e.resolve(id); ok && tag != "" {
					tags = append(tags, tag)
				}
			}
			if len(tags) == 0 {
				e.errors = append(e.errors, locales.EmitRoutePreferredGone())
				continue
			}
			m.set(k, tags)
		case k == "user_id":
			var ids []any
			for _, item := range splitList(v) {
				id := jsv.StringToNumber(item)
				if jsv.IsInteger(id) && id >= 0 && id <= 2147483647 {
					ids = append(ids, id)
				}
			}
			if len(ids) > 0 {
				m.set(k, ids)
			}
		case k == "interface_address" || k == "network_interface_address":
			value := v
			if s, ok := v.(string); ok {
				if json.Unmarshal([]byte(s), &value) != nil {
					which := locales.EmitNetworkTypeIfaceAddr()
					if k == "interface_address" {
						which = locales.CommonInterfaceAddress()
					}
					if dns {
						e.errors = append(e.errors, locales.EmitDnsInvalidJson(which))
					} else {
						e.errors = append(e.errors, locales.EmitRouteInvalidJson(which))
					}
					continue
				}
			}
			if object, ok := value.(map[string]any); ok {
				m.set(k, object)
			}
		case dns && k == "network":
			var networks, invalid []string
			for _, n := range splitList(v) {
				if n == "tcp" || n == "udp" {
					networks = append(networks, n)
				} else {
					invalid = append(invalid, n)
				}
			}
			if len(invalid) > 0 {
				e.warnings = append(e.warnings, locales.EmitDnsNetworkUnsupported(strings.Join(invalid, locales.CommonListSep())))
			}
			if len(networks) > 0 {
				m.set(k, anyStrings(networks))
			}
		case dns && k == "query_client_subnet":
			var subnets, invalid []string
			for _, n := range splitList(v) {
				if model.ValidNetwork(n) {
					subnets = append(subnets, n)
				} else {
					invalid = append(invalid, n)
				}
			}
			if len(invalid) > 0 {
				e.warnings = append(e.warnings, locales.EmitDnsInvalidClientSubnet(strings.Join(invalid, locales.CommonListSep())))
			}
			if len(subnets) > 0 {
				m.set(k, anyStrings(subnets))
			}
		case slices.Contains(listMatchKeys, k) || dns && slices.Contains(dnsListMatchKeys, k):
			if list := splitList(v); len(list) > 0 {
				m.set(k, anyStrings(list))
			}
		case k == "ip_version":
			if version := jsv.StringToNumber(firstString(v)); version == 4 || version == 6 {
				m.set(k, version)
			}
		case k == "clash_mode":
			if mode := firstString(v); mode != "" {
				m.set(k, mode)
			}
		case k == "script":
			label := locales.CommonRouteRule()
			if dns {
				label = locales.EmitDnsRule()
			}
			if tags := e.scriptConditionTags(v, label); len(tags) > 0 {
				m.set(k, anyStrings(tags))
			}
		default:
			m.set(k, v)
		}
	}
	if hasConditionKey(raw) && m.len() == 0 {
		e.errors = append(e.errors, locales.EmitMatchEmpty())
	}
	return m
}

func (e *emitter) emitRoute(inbounds []any) (*object, []any) {
	doc := e.doc
	routeRules := []any{}
	for _, r := range model.SystemRouteRules() {
		if r["protocol"] != nil {
			routeRules = append(routeRules, obj("protocol", r["protocol"], "action", r["action"]))
		} else {
			routeRules = append(routeRules, obj("action", r["action"]))
		}
	}
	localEnabled := model.LocalEnabled(doc)
	var candidates []*model.RouteRule
	for _, r := range doc.Route.Rules {
		if r.Enabled && !model.IsSystemRouteRule(r) && (localEnabled || !model.IsLocalScope(r.PolicyOwner())) {
			candidates = append(candidates, r)
		}
	}
	order := map[string]int{}
	for i, g := range doc.Route.Groups {
		order[g.ID] = i
	}
	rank := func(group string) int {
		if i, ok := order[group]; ok {
			return i
		}
		return int(^uint(0) >> 1)
	}
	sortedRules := slices.Clone(candidates)
	sort.SliceStable(sortedRules, func(i, j int) bool { return rank(sortedRules[i].GroupID) < rank(sortedRules[j].GroupID) })
	devices := doc.Route.Devices
	if localEnabled && slices.ContainsFunc(doc.Route.LocalAddresses, func(a string) bool { return !model.ValidNetwork(a) }) {
		e.errors = append(e.errors, locales.EmitLocalSourceInvalid())
	}
	for _, d := range devices {
		if problem := model.ValidateDevice(d, devices); problem != "" {
			e.errors = append(e.errors, locales.EmitDeviceProblem(d.Name, problem))
		}
	}
	if problem := model.ValidateLocalProfiles(doc); problem != "" {
		e.errors = append(e.errors, locales.EmitLocalDeviceProblem(model.LocalDeviceName(), problem))
	}
	for _, r := range sortedRules {
		if _, _, ok := model.ScopeDevice(doc, r.PolicyOwner()); !model.IsFixedDevice(r.PolicyOwner()) && !ok {
			e.errors = append(e.errors, locales.EmitRouteRuleDeviceGone(ruleName(r.Name, r.ID)))
		}
	}
	localFinal := doc.Route.Final.ID()
	if doc.Route.LocalFinal.Set() {
		localFinal = doc.Route.LocalFinal.ID()
		// The core's default: the first outbound emitted, so not a
		// skipped empty group.
		for _, o := range e.enabledOut {
			if _, ok := e.tagOf[o.ID]; ok && localFinal == "" {
				localFinal = o.ID
			}
		}
		if localFinal == "" && len(e.enabledEndpoints) > 0 {
			localFinal = e.enabledEndpoints[0].ID
		}
	}
	e.localAddrs = append([]string{}, e.options.LocalAddresses...)
	for _, in := range inbounds {
		o := in.(*object)
		if o.get("type") != "tun" {
			continue
		}
		for _, a := range splitList(o.get("address")) {
			e.localAddrs = append(e.localAddrs, strings.Split(a, "/")[0])
		}
	}
	reserved := orderedSet{}
	for _, rs := range doc.Route.RuleSets {
		reserved.add(rs.Tag)
	}
	for _, tag := range model.UsedRuleSetTags(doc) {
		reserved.add(tag)
	}
	e.localSource = "kiko-local-source"
	for suffix := 2; reserved.has(e.localSource); suffix++ {
		e.localSource = "kiko-local-source-" + strconv.Itoa(suffix)
	}
	byOwner := func(owner string) []*model.RouteRule {
		var out []*model.RouteRule
		for _, r := range sortedRules {
			if r.PolicyOwner() == owner {
				out = append(out, r)
			}
		}
		return out
	}
	finalRule := func(owner, outbound string) *model.RouteRule {
		return &model.RouteRule{ID: deviceFinalPrefix + owner, Enabled: true, CatchAll: true, DeviceID: owner, Match: map[string]any{}, Action: model.ActionRoute, Outbound: model.RefOf(outbound)}
	}
	ordered := byOwner(model.PreDeviceID)
	ordered = append(ordered, e.moduleRouteRules()...)
	if localScope := model.LocalActiveScope(doc); localScope == model.LocalDeviceID {
		ordered = append(ordered, byOwner(model.LocalDeviceID)...)
		if localEnabled && localFinal != "" {
			ordered = append(ordered, finalRule(model.LocalDeviceID, localFinal))
		}
	} else if localEnabled {
		ordered = append(ordered, byOwner(localScope)...)
		ordered = append(ordered, finalRule(localScope, model.ProfileFinal(model.LocalDevice(doc), localScope)))
	}
	for _, d := range devices {
		scope := model.ActiveScope(d)
		for _, r := range sortedRules {
			if r.DeviceID == scope {
				ordered = append(ordered, r)
			}
		}
		ordered = append(ordered, finalRule(scope, model.ProfileFinal(d, scope)))
	}
	ordered = append(ordered, byOwner(model.OtherDeviceID)...)

	for _, r := range ordered {
		owner := r.PolicyOwner()
		if r.ConditionTree != nil {
			if problem := model.ValidateCondition(r.ConditionTree, r.CatchAll && owner != model.PreDeviceID); problem != "" {
				e.errors = append(e.errors, locales.EmitRouteRuleProblem(ruleName(r.Name, r.ID), problem))
				continue
			}
		}
		if r.ConditionTree == nil {
			if problem := model.ScriptInvertProblem(model.LegacyCondition(r.Match, r.Logic)); problem != "" {
				e.errors = append(e.errors, locales.EmitRouteRuleProblem(ruleName(r.Name, r.ID), problem))
				continue
			}
		}
		var m *object
		if r.ConditionTree != nil {
			m = compileCondition(r.ConditionTree, e.convertRouteMatch)
		} else {
			m = e.convertRouteMatch(r.Match)
		}
		if owner == model.PreDeviceID && m.len() == 0 {
			e.errors = append(e.errors, locales.EmitPreRuleNoMatch(ruleName(r.Name, r.ID)))
			continue
		}
		if m.len() == 0 && !r.CatchAll && (r.Action == model.ActionRoute || r.Action == model.ActionReject) {
			continue
		}
		if r.ConditionTree == nil && r.Logic == "or" {
			invert := m.get("invert")
			rules := []any{}
			for _, k := range m.keys {
				if k != "invert" {
					rules = append(rules, obj(k, m.get(k)))
				}
			}
			next := obj("type", "logical", "mode", "or", "rules", rules)
			if jsv.Truthy(invert) {
				next.set("invert", true)
			}
			m = next
		}
		action := obj()
		if r.Action == model.ActionRoute {
			t, ok := e.resolve(r.Outbound.ID())
			if !ok && !r.Outbound.Valid() {
				e.errors = append(e.errors, locales.EmitRouteNoTarget())
				continue
			}
			if !ok {
				target := model.FindOutboundTarget(doc, r.Outbound.ID())
				if tag, empty := e.emptyGroups[r.Outbound.ID()]; empty {
					e.errors = append(e.errors, locales.EmitRouteEmptyGroup(tag))
				} else if target.Valid() {
					e.errors = append(e.errors, locales.EmitRouteTargetDisabled(orUnnamed(target.Tag())))
				} else {
					e.errors = append(e.errors, locales.EmitRouteTargetDeleted())
				}
				continue
			}
			action.set("outbound", t)
		} else {
			action.set("action", r.Action)
			if r.Action == model.ActionSniff && r.OverrideDestination {
				action.set("override_destination", true)
			}
		}
		if owner != model.PreDeviceID && owner != model.OtherDeviceID {
			m = e.scoped(owner, m)
		}
		emitted := spread(m, action)
		if ref, ok := e.ruleRef(r); ok {
			e.ruleRefs[emitted] = ref
		}
		routeRules = append(routeRules, emitted)
	}
	route := obj("rules", routeRules, "auto_detect_interface", doc.Route.AutoDetectInterface, "find_process", true)
	return route, routeRules
}

// ruleRef is the route table rule an emitted rule comes from: a rule the
// table numbers, or an owner's default outbound.
func (e *emitter) ruleRef(r *model.RouteRule) (api.RuleRef, bool) {
	owner := r.PolicyOwner()
	if model.IsModuleRule(r.ID) {
		return e.moduleRuleRef(r), true
	}
	if strings.HasPrefix(r.ID, deviceFinalPrefix) {
		return api.RuleRef{Owner: owner, Section: "route", Final: true, Name: locales.CommonDefaultOutbound()}, true
	}
	ordinals, ok := e.ordinals[owner]
	if !ok {
		ordinals = model.RouteRuleOrdinals(e.source, owner)
		e.ordinals[owner] = ordinals
	}
	ordinal, ok := ordinals[r.ID]
	if !ok {
		return api.RuleRef{}, false
	}
	name := r.Name
	if name == "" {
		name = locales.CommonUnnamedRule()
	}
	return api.RuleRef{ID: r.ID, Owner: owner, Section: "route", Ordinal: ordinal, Name: name}, true
}

// ruleMap lists the refs of route.rules by index, after every insertion.
func (e *emitter) ruleMap(route *object) []api.RuleRef {
	rules, _ := route.get("rules").([]any)
	var out []api.RuleRef
	for i, raw := range rules {
		o, ok := raw.(*object)
		if !ok {
			continue
		}
		if ref, ok := e.ruleRefs[o]; ok {
			ref.Index = i
			out = append(out, ref)
		}
	}
	return out
}

// emitTailscaleDirect adds a direct rule for connections a Tailscale
// endpoint rewrites to 127.0.0.1, so a USB/IP server receives them when
// the default outbound is not direct. The rule is not written into the
// document.
func (e *emitter) emitTailscaleDirect(route *object, rules []any, services []any, isEmptyDirect func(string) bool) {
	routeRules := &rules
	var tailnetTags []any
	for _, ep := range e.enabledEndpoints {
		if ep.Type == "tailscale" {
			if tag, ok := e.tagOf[ep.ID]; ok && tag != "" {
				tailnetTags = append(tailnetTags, tag)
			}
		}
	}
	hasServer := slices.ContainsFunc(services, func(s any) bool { return s.(*object).get("type") == "usbip-server" })
	defer func() { route.set("rules", *routeRules) }()
	if len(tailnetTags) == 0 || !hasServer {
		return
	}
	var final *model.Outbound
	if e.doc.Route.Final.Valid() {
		final = e.outboundByID[e.doc.Route.Final.ID()]
	} else if len(e.enabledOut) > 0 {
		final = e.enabledOut[0]
	}
	if final != nil && final.Type == "direct" {
		return
	}
	var direct *model.Outbound
	for _, o := range e.enabledOut {
		if isEmptyDirect(o.ID) {
			direct = o
			break
		}
	}
	if direct == nil {
		for _, o := range e.enabledOut {
			if o.Type == "direct" {
				direct = o
				break
			}
		}
	}
	directTag := ""
	if direct != nil {
		directTag = e.tagOf[direct.ID]
	}
	if directTag == "" {
		e.warnings = append(e.warnings, locales.EmitTailscaleNoDirect())
		return
	}
	covered := slices.ContainsFunc(*routeRules, func(rule any) bool {
		o := rule.(*object)
		inbound, ok := o.get("inbound").([]any)
		if o.get("outbound") != directTag || !ok {
			return false
		}
		for _, t := range tailnetTags {
			if !slices.Contains(inbound, t) {
				return false
			}
		}
		return true
	})
	if covered {
		return
	}
	rule := obj("inbound", tailnetTags, "ip_cidr", []any{"127.0.0.0/8", "::1/128"}, "outbound", directTag)
	*routeRules = slices.Insert(*routeRules, len(model.SystemRouteRules()), any(rule))
	var names []string
	for _, t := range tailnetTags {
		names = append(names, locales.EmitQuotedValue(t.(string)))
	}
	e.warnings = append(e.warnings, locales.EmitTailscaleDirectAdded(strings.Join(names, locales.CommonListSep()), directTag))
}
