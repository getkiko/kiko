package endpoints

import (
	"encoding/json"
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/getkiko/kiko/app/mygo/locales"

	"github.com/getkiko/kiko/app/mygo/internal/api"
	"github.com/getkiko/kiko/app/mygo/internal/model"
	"github.com/getkiko/kiko/app/mygo/internal/schema"
	"github.com/getkiko/kiko/app/mygo/internal/schema/jsv"
)

// The USB/IP connection guide's logic: the paths and
// what each side does, the fields a path sets, the checklist, Tailscale
// peers and the connection details to hand to a client.

// guideLevel is a checklist item's severity.
type guideLevel string

const (
	levelOK    guideLevel = "ok"
	levelInfo  guideLevel = "info"
	levelWarn  guideLevel = "warn"
	levelError guideLevel = "error"
)

var levelOrder = map[guideLevel]int{levelError: 0, levelWarn: 1, levelInfo: 2, levelOK: 3}

// guideItem is an item of the checklist.
type guideItem struct {
	ID, Title, Detail, Command string
	Level                      guideLevel
}

// guideContext is what the checklist knows of the running host.
type guideContext struct {
	os            string
	preflight     *api.USBIPPreflight
	tailscale     map[string]*api.TailscaleStatus
	serverRuntime bool
}

// usbIPPath is a way the two machines reach each other.
type usbIPPath struct {
	ID, Title, Short, Summary, Scenario string
	Pros, Cons, Server, Client          []string
}

const (
	pathLAN       = "lan"
	pathTailscale = "tailscale"
	pathVPN       = "system-vpn"
)

var usbIPPaths = locales.Lazy(func() []usbIPPath {
	return []usbIPPath{
		{
			ID: pathLAN, Title: locales.EndpointsGuideSameLAN(), Short: locales.EndpointsGuideLAN(),
			Summary:  locales.EndpointsGuideLANSummary(),
			Scenario: locales.EndpointsGuideLANScenario(),
			Pros:     []string{locales.EndpointsGuideLANPro1(), locales.EndpointsGuideLANPro2()},
			Cons: []string{
				locales.EndpointsGuideLANCon1(),
				locales.EndpointsGuideLANCon2(),
				locales.EndpointsGuideLANCon3(),
			},
			Server: []string{
				locales.EndpointsGuideLANStep1(),
				locales.EndpointsGuideLANStep2(),
				locales.EndpointsGuideLANStep3(),
			},
			Client: []string{
				locales.EndpointsGuideCreateClient(),
				locales.EndpointsGuideLANClientAddr(),
				locales.EndpointsGuideNoDetour(),
			},
		},
		{
			ID: pathTailscale, Title: locales.EndpointsGuideTailscale(), Short: "Tailscale",
			Summary:  locales.EndpointsGuideTSSummary(),
			Scenario: locales.EndpointsGuideTSScenario(),
			Pros: []string{
				locales.EndpointsGuideTSPro1(),
				locales.EndpointsGuideTSPro2(),
				locales.EndpointsGuideTSPro3(),
			},
			Cons: []string{
				locales.EndpointsGuideTSCon1(),
				locales.EndpointsGuideTSCon2(),
			},
			Server: []string{
				locales.EndpointsGuideTSStep1(),
				locales.EndpointsGuideTSStep2(),
				locales.EndpointsGuideTSStep3(),
				locales.EndpointsGuideTSStep4(),
			},
			Client: []string{
				locales.EndpointsGuideTSClient1(),
				locales.EndpointsGuideTSClient2(),
				locales.EndpointsGuideTSClient3(),
			},
		},
		{
			ID: pathVPN, Title: locales.EndpointsGuideVPN(), Short: locales.EndpointsGuideVPNShort(),
			Summary:  locales.EndpointsGuideVPNSummary(),
			Scenario: locales.EndpointsGuideVPNScenario(),
			Pros:     []string{locales.EndpointsGuideVPNPro1(), locales.EndpointsGuideVPNPro2()},
			Cons: []string{
				locales.EndpointsGuideVPNCon1(),
				locales.EndpointsGuideVPNCon2(),
				locales.EndpointsGuideVPNCon3(),
			},
			Server: []string{
				locales.EndpointsGuideLANStep1(),
				locales.EndpointsGuideVPNStep1(),
				locales.EndpointsGuideVPNStep2(),
			},
			Client: []string{
				locales.EndpointsGuideVPNClient1(),
				locales.EndpointsGuideVPNClient2(),
			},
		},
	}
})

// pathInfo returns a path by id.
func pathInfo(id string) usbIPPath {
	for _, p := range usbIPPaths() {
		if p.ID == id {
			return p
		}
	}
	return usbIPPaths()[0]
}

func bare(host string) string {
	return strings.TrimSuffix(strings.TrimPrefix(strings.TrimSpace(host), "["), "]")
}

func text(v any) string { return jsv.Text(v) }

// tailscaleEndpoints are the document's Tailscale endpoints.
func tailscaleEndpoints(doc *model.Doc, enabledOnly bool) []*model.Endpoint {
	var out []*model.Endpoint
	for _, e := range doc.Endpoints {
		if e.Type == "tailscale" && (!enabledOnly || e.Enabled) {
			out = append(out, e)
		}
	}
	return out
}

func isPathID(v any) bool {
	s, ok := v.(string)
	return ok && (s == pathLAN || s == pathTailscale || s == pathVPN)
}

// detectPath is a service's path: the guide's mark, else inferred.
func detectPath(doc *model.Doc, service *model.Service) string {
	if marked := service.Fields["guide_path"]; isPathID(marked) {
		return marked.(string)
	}
	if service.Type == "usbip-server" {
		if model.IsLoopbackHost(text(service.Fields["listen"])) {
			return pathTailscale
		}
		return pathLAN
	}
	detour := text(service.Fields["detour"])
	if detour != "" && slices.ContainsFunc(tailscaleEndpoints(doc, false), func(e *model.Endpoint) bool { return e.ID == detour }) {
		return pathTailscale
	}
	server := text(service.Fields["server"])
	if server != "" && model.IsTailnetHost(server) {
		return pathVPN
	}
	if server != "" && !model.IsPrivateLanHost(server) && !model.IsLoopbackHost(server) {
		return pathVPN
	}
	return pathLAN
}

// applyPath is the fields a path sets on a service; tailscaleEndpointID
// names the endpoint a client dials through, the first enabled one when
// empty.
func applyPath(doc *model.Doc, serviceType, path, tailscaleEndpointID string) map[string]any {
	patch := map[string]any{"guide_path": path}
	if serviceType == "usbip-server" {
		if path == pathTailscale {
			patch["listen"] = "127.0.0.1"
		} else {
			patch["listen"] = "0.0.0.0"
		}
		return patch
	}
	detour := ""
	if path == pathTailscale {
		detour = tailscaleEndpointID
		if detour == "" {
			if enabled := tailscaleEndpoints(doc, true); len(enabled) > 0 {
				detour = enabled[0].ID
			}
		}
	}
	patch["detour"] = detour
	return patch
}

// tailnetPeer is a device of the tailnet a client may connect to.
type tailnetPeer struct {
	Name, Address, OS, DNSName string
	Online                     bool
}

func dnsTrim(name string) string { return strings.TrimSuffix(strings.TrimSpace(name), ".") }

func dnsLabel(name string) string {
	label, _, _ := strings.Cut(dnsTrim(name), ".")
	return label
}

func preferV4(ips []string) string {
	for _, ip := range ips {
		if !strings.Contains(ip, ":") {
			return ip
		}
	}
	if len(ips) > 0 {
		return ips[0]
	}
	return ""
}

func peerToTailnet(p api.TailscalePeer) (tailnetPeer, bool) {
	address := preferV4(p.TailscaleIPs)
	if address == "" {
		return tailnetPeer{}, false
	}
	name := dnsLabel(p.DNSName)
	if name == "" {
		name = dnsTrim(p.HostName)
	}
	if name == "" {
		name = address
	}
	return tailnetPeer{Name: name, Address: address, Online: p.Online, OS: p.OS, DNSName: dnsTrim(p.DNSName)}, true
}

// tailnetPeers are the other devices, online first.
func tailnetPeers(status *api.TailscaleStatus) []tailnetPeer {
	if status == nil {
		return nil
	}
	var out []tailnetPeer
	for _, g := range status.UserGroups {
		for _, p := range g.Peers {
			if peer, ok := peerToTailnet(p); ok {
				out = append(out, peer)
			}
		}
	}
	slices.SortStableFunc(out, func(a, b tailnetPeer) int {
		if a.Online != b.Online {
			if a.Online {
				return -1
			}
			return 1
		}
		return strings.Compare(a.Name, b.Name)
	})
	return out
}

// tailnetSelfInfo is this machine in its tailnet.
type tailnetSelfInfo struct {
	Name, DNSName string
	IPs           []string
}

func tailnetSelf(status *api.TailscaleStatus) (tailnetSelfInfo, bool) {
	if status == nil || status.Self == nil || len(status.Self.TailscaleIPs) == 0 {
		return tailnetSelfInfo{}, false
	}
	self := status.Self
	name := dnsLabel(self.DNSName)
	if name == "" {
		name = dnsTrim(self.HostName)
	}
	if name == "" {
		name = self.TailscaleIPs[0]
	}
	return tailnetSelfInfo{Name: name, IPs: self.TailscaleIPs, DNSName: dnsTrim(self.DNSName)}, true
}

var (
	reRunning = regexp.MustCompile(`(?i)^running$`)
	reLogin   = regexp.MustCompile(`(?i)login`)
)

func tsRunning(s *api.TailscaleStatus) bool { return s != nil && reRunning.MatchString(s.BackendState) }
func tsNeedsLogin(s *api.TailscaleStatus) bool {
	return s != nil && reLogin.MatchString(s.BackendState)
}

// worstLevel is the checklist's worst problem: error, warn or none.
func worstLevel(items []guideItem) guideLevel {
	worst := guideLevel("")
	for _, item := range items {
		if item.Level == levelError {
			return levelError
		}
		if item.Level == levelWarn {
			worst = levelWarn
		}
	}
	return worst
}

// sortItems orders a checklist: errors, warnings, notes, passes.
func sortItems(items []guideItem) []guideItem {
	out := slices.Clone(items)
	slices.SortStableFunc(out, func(a, b guideItem) int { return levelOrder[a.Level] - levelOrder[b.Level] })
	return out
}

const (
	modprobeServer = "sudo modprobe usbip-host"
	modprobeClient = "sudo modprobe vhci-hcd"
)

var (
	reBadServer  = regexp.MustCompile(`[/\s]`)
	reScheme     = regexp.MustCompile(`^\w+://`)
	reHostPort   = regexp.MustCompile(`^[^:\[]+:\d+$`)
	platformName = func(p string) string { return schema.PlatformLabel[p] }
)

// analyzeService is a service's checklist.
func analyzeService(doc *model.Doc, service *model.Service, ctx guideContext) []guideItem {
	var items []guideItem
	add := func(level guideLevel, id, title string, rest ...string) {
		item := guideItem{ID: id, Level: level, Title: title}
		if len(rest) > 0 {
			item.Detail = rest[0]
		}
		if len(rest) > 1 {
			item.Command = rest[1]
		}
		items = append(items, item)
	}
	platform := doc.Platform
	if platform == "" {
		platform = model.PlatformLinux
	}
	isServer := service.Type == "usbip-server"
	role := "Client"
	if isServer {
		role = "Server"
	}
	path := detectPath(doc, service)
	fields := service.Fields
	enabledTS := tailscaleEndpoints(doc, true)
	preflight := ctx.preflight
	portKey := "server_port"
	if isServer {
		portKey = "listen_port"
	}
	port := text(fields[portKey])
	if port == "" {
		port = "3240"
	}

	// Platform and build.
	if !schema.ServiceAvailable(service.Type, platform) {
		add(levelError, "platform", locales.EndpointsPlatformNoUSBIP(platformName(platform), role), schema.ServiceUnavailableReason(service.Type, platform))
	} else {
		add(levelOK, "platform", locales.EndpointsPlatformUSBIP(platformName(platform), role))
	}
	if preflight != nil && !preflight.SingBoxUSBIP {
		add(levelError, "build", locales.EndpointsCoreNoUSBIP(),
			locales.EndpointsCoreNoUSBIPHint())
	} else if preflight == nil {
		add(levelInfo, "build", locales.EndpointsNeedUSBIPCore(),
			locales.EndpointsNeedUSBIPCoreHint())
	}

	// Permissions and drivers.
	where := locales.EndpointsWhereCore()
	if ctx.serverRuntime {
		where = locales.EndpointsWhereServer()
	}
	action := locales.EndpointsActionMount()
	if isServer {
		action = locales.CommonExport()
	}
	if preflight != nil {
		switch {
		case preflight.Elevated:
			user := preflight.User
			if user == "" {
				user = locales.EndpointsCurrentUser()
			}
			add(levelOK, "privilege", locales.EndpointsHasAdmin(user))
		case preflight.OS == "windows":
			add(levelWarn, "privilege", locales.EndpointsNotAdmin(),
				locales.EndpointsAdminHint(action, where))
		default:
			what := locales.EndpointsWhatMount()
			if isServer {
				what = locales.EndpointsWhatExport()
			}
			add(levelWarn, "privilege", locales.EndpointsNotRoot(),
				locales.EndpointsRootHint(what, where))
		}
		if preflight.Kernel != nil {
			module, name, command := preflight.Kernel.VHCIHCD, "vhci-hcd", modprobeClient
			if isServer {
				module, name, command = preflight.Kernel.USBIPHost, "usbip-host", modprobeServer
			}
			switch {
			case module.Loaded:
				add(levelOK, "kernel", locales.EndpointsKernelModLoaded(name))
			case module.Available:
				add(levelWarn, "kernel", locales.EndpointsKernelModNotLoaded(name), locales.EndpointsKernelModLoadManual(), command)
			default:
				add(levelError, "kernel", locales.EndpointsKernelModMissing(name),
					locales.EndpointsKernelModMissingHint())
			}
		}
	} else if platform == "linux" {
		name, command := "vhci-hcd", modprobeClient
		if isServer {
			name, command = "usbip-host", modprobeServer
		}
		add(levelInfo, "kernel", locales.EndpointsLinuxNeedsMod(name), locales.EndpointsLinuxModHint(), command)
	} else if platform == "windows" {
		detail := locales.EndpointsWinClientDriver()
		if isServer {
			detail = locales.EndpointsWinServerDriver()
		}
		add(levelInfo, "driver", locales.EndpointsWinNeedsAdmin(), detail)
	}
	if platform == "darwin" && !isServer {
		add(levelInfo, "macos-client", locales.EndpointsMacClientCGO(),
			locales.EndpointsMacClientHint())
	}

	// Peer requirements.
	if isServer {
		add(levelInfo, "peer", locales.EndpointsPeerClient(), locales.EndpointsPeerClientHint())
	} else {
		add(levelInfo, "peer", locales.EndpointsPeerServer(), locales.EndpointsPeerServerHint())
	}

	devicesOf := func() []any {
		if list, ok := fields["devices"].([]any); ok {
			return list
		}
		return nil
	}

	if isServer {
		listen := text(fields["listen"])
		dynamic := fields["provider"] == "dynamic"
		if dynamic {
			add(levelInfo, "dynamic", locales.EndpointsDynamicDevices(),
				locales.EndpointDevicesInjectedByApi())
		}
		if path == pathTailscale {
			if len(enabledTS) == 0 {
				add(levelError, "ts-endpoint", locales.EndpointNoTailscaleEndpoint(), locales.EndpointTailscaleNeedsEndpoint())
			} else {
				add(levelOK, "ts-endpoint", locales.EndpointTailscaleEnabled())
				for _, endpoint := range enabledTS {
					status := ctx.tailscale[endpoint.Tag]
					switch {
					case tsRunning(status):
						add(levelOK, "ts-login-"+endpoint.ID, locales.EndpointTailscaleOnline())
					case tsNeedsLogin(status):
						add(levelWarn, "ts-login-"+endpoint.ID, locales.EndpointTailscaleNotSignedIn(), locales.EndpointTailscaleSignInHint())
					case ctx.serverRuntime:
						add(levelInfo, "ts-login-"+endpoint.ID, locales.EndpointTailscaleNoStatus(), locales.EndpointTailscaleStatusHint())
					}
				}
				add(levelInfo, "route-rule", locales.EndpointAutoDirectRule(),
					locales.EndpointAutoDirectRuleDetail())
			}
			if !model.IsLoopbackHost(listen) {
				if model.IsWildcardHost(listen) {
					add(levelWarn, "listen", locales.EndpointListenNotLoopback(),
						locales.EndpointListenAllWarn())
				} else {
					add(levelError, "listen", locales.EndpointListenSpecificIpFails(),
						locales.EndpointListenSpecificIpDetail())
				}
			} else {
				add(levelOK, "listen", locales.EndpointListenLoopbackOk())
			}
		} else {
			switch {
			case model.IsLoopbackHost(listen):
				detail := locales.EndpointListenLocalOnly()
				if len(enabledTS) > 0 {
					detail = locales.EndpointListenUseTailscale()
				}
				add(levelWarn, "listen", locales.EndpointListenLoopbackWarn(), detail)
			case path == pathLAN:
				add(levelWarn, "listen", locales.EndpointListenLanOpen(),
					locales.EndpointUsbipNoAuthLan())
				detail := locales.EndpointFirewallLinux()
				if platform == "windows" {
					detail = locales.EndpointFirewallWindows()
				}
				add(levelInfo, "firewall", locales.EndpointAllowTcpPort(port), detail)
			default:
				add(levelWarn, "listen", locales.EndpointListenAllRestrictVpn(), locales.EndpointUsbipNoAuthPublic())
			}
			if isSpecificNonLoopback(listen) && len(enabledTS) > 0 {
				add(levelWarn, "ts-listen", locales.EndpointSpecificIpUnreachable(), locales.EndpointSpecificIpUnreachableDetail())
			}
		}
		if !dynamic {
			if devices := devicesOf(); len(devices) == 0 {
				add(levelError, "devices", locales.EndpointNoDevicesToExport(), locales.EndpointDefaultModeNeedsDevice())
			} else {
				add(levelOK, "devices", fmt.Sprintf(locales.EndpointDeviceMatchesSelected(), len(devices)))
			}
		}
		return items
	}

	server := text(fields["server"])
	detourID := text(fields["detour"])
	var detourEndpoint *model.Endpoint
	if detourID != "" {
		for _, e := range doc.Endpoints {
			if e.ID == detourID {
				detourEndpoint = e
				break
			}
		}
	}
	var detourTS *model.Endpoint
	if detourEndpoint != nil && detourEndpoint.Type == "tailscale" {
		detourTS = detourEndpoint
	}
	var status *api.TailscaleStatus
	if detourTS != nil {
		status = ctx.tailscale[detourTS.Tag]
	}
	switch {
	case server == "":
		detail := locales.EndpointServerAddressHint()
		if path == pathTailscale {
			detail = locales.EndpointServerTailscaleHint()
		}
		add(levelError, "server", locales.EndpointServerAddressMissing(), detail)
	case reBadServer.MatchString(server) || reScheme.MatchString(server):
		add(levelError, "server", locales.EndpointServerAddressInvalid(), locales.EndpointServerAddressFormatHint())
	case reHostPort.MatchString(server):
		add(levelWarn, "server", locales.EndpointServerAddressHasPort(), locales.EndpointServerAddressPortHint())
	case model.IsLoopbackHost(server):
		add(levelWarn, "server", locales.EndpointServerAddressIsLocal(), locales.EndpointServerAddressIsLocalDetail())
	default:
		add(levelOK, "server", locales.EndpointWillConnect(server, port))
	}
	if path == pathTailscale {
		if len(enabledTS) == 0 {
			add(levelError, "ts-endpoint", locales.EndpointNoTailscaleEndpoint(), locales.EndpointTailscaleNeedsEndpoint())
		}
		if detourID == "" {
			add(levelError, "detour", locales.EndpointNoDetour(), locales.EndpointNoDetourDetail())
		}
	}
	switch {
	case detourID != "" && detourEndpoint == nil:
		add(levelError, "detour", locales.EndpointDetourDeleted(), locales.EndpointReselectTailscale())
	case detourEndpoint != nil && !detourEndpoint.Enabled:
		add(levelError, "detour", locales.EndpointDetourDisabled(detourEndpoint.Tag), locales.EndpointEnableEndpointHint())
	case detourEndpoint != nil && detourTS == nil:
		add(levelInfo, "detour", locales.EndpointDetourIs(detourEndpoint.Tag, detourEndpoint.Type), locales.EndpointDetourReachHint())
	case detourTS != nil:
		add(levelOK, "detour", locales.EndpointDialViaTailscale())
		switch {
		case tsRunning(status):
			add(levelOK, "ts-login", locales.EndpointTailscaleOnline())
		case tsNeedsLogin(status):
			add(levelWarn, "ts-login", locales.EndpointTailscaleNotSignedIn(), locales.EndpointTailscaleSignInHint())
		case ctx.serverRuntime:
			add(levelInfo, "ts-login", locales.EndpointTailscaleNoStatus(), locales.EndpointTailscalePeersHint())
		}
		peers := tailnetPeers(status)
		if server != "" && len(peers) > 0 {
			i := slices.IndexFunc(peers, func(p tailnetPeer) bool {
				return p.Address == bare(server) || p.Name == server || p.DNSName != "" && p.DNSName == server
			})
			switch {
			case i >= 0 && peers[i].Online:
				add(levelOK, "peer-online", locales.EndpointPeerOnline(peers[i].Name))
			case i >= 0:
				add(levelWarn, "peer-online", locales.EndpointPeerOffline(peers[i].Name), locales.EndpointPeerOfflineHint())
			default:
				add(levelInfo, "peer-online", locales.EndpointAddressNotInTailnet(), locales.EndpointAddressNotInTailnetHint())
			}
		}
	case server != "" && model.IsTailnetHost(server):
		add(levelWarn, "detour", locales.EndpointTailscaleAddressNoDetour(),
			locales.EndpointTailscaleAddressNoDetourHint())
	}
	title := locales.EndpointImportAllDevices()
	if devices := devicesOf(); len(devices) > 0 {
		title = fmt.Sprintf(locales.EndpointImportMatchedDevices(), len(devices))
	}
	add(levelInfo, "devices", title, locales.EndpointDeviceMatchHint())
	return items
}

func isSpecificNonLoopback(listen string) bool {
	return bare(listen) != "" && !model.IsWildcardHost(listen) && !model.IsLoopbackHost(listen)
}

// addressOption is an address a client may use to reach a server.
type addressOption struct{ Label, Address string }

// serverAddressOptions are the server's addresses to give to a client.
func serverAddressOptions(doc *model.Doc, service *model.Service, ctx guideContext) []addressOption {
	var out []addressOption
	if detectPath(doc, service) == pathTailscale {
		for _, endpoint := range tailscaleEndpoints(doc, true) {
			me, ok := tailnetSelf(ctx.tailscale[endpoint.Tag])
			if !ok {
				continue
			}
			if v4 := preferV4(me.IPs); v4 != "" {
				out = append(out, addressOption{locales.EndpointTailscaleAddress(), v4})
			}
			if me.DNSName != "" {
				out = append(out, addressOption{locales.EndpointMagicDnsName(), me.DNSName})
			}
		}
		return out
	}
	listen := text(service.Fields["listen"])
	if listen != "" && !model.IsWildcardHost(listen) && !model.IsLoopbackHost(listen) {
		out = append(out, addressOption{locales.SchemaListen(), listen})
	}
	return out
}

func portNumber(port string) int {
	n, err := strconv.ParseFloat(strings.TrimSpace(port), 64)
	if err != nil || n == 0 {
		return 3240
	}
	return int(n)
}

// clientConfigSnippet is a sing-box config a client may paste.
func clientConfigSnippet(path, address, port string) string {
	if address == "" {
		address = locales.EndpointServerAddressPlaceholder()
		if path == pathTailscale {
			address = locales.EndpointServerTailscalePlaceholder()
		}
	}
	service := orderedJSON{{"type", "usbip-client"}, {"tag", "usb-client"}, {"server", address}, {"server_port", portNumber(port)}}
	var config orderedJSON
	if path == pathTailscale {
		config = append(config, kv{"endpoints", []any{orderedJSON{{"type", "tailscale"}, {"tag", "ts"}, {"state_directory", "tailscale"},
			{"hostname", "usb-client"}, {"auth_key", locales.EndpointAuthKeyPlaceholder()}}}})
		service = append(service, kv{"detour", "ts"})
	}
	config = append(config, kv{"services", []any{service}})
	raw, _ := json.MarshalIndent(config, "", "  ")
	return string(raw)
}

// clientConnectionText is the connection details to hand to a client.
func clientConnectionText(path, address, port, dnsName string) string {
	info := pathInfo(path)
	shown := address
	if shown == "" {
		shown = locales.EndpointEnterServerAddress()
	}
	if dnsName != "" {
		shown += locales.EndpointMagicDnsSuffix(dnsName)
	}
	lines := []string{
		locales.EndpointServerConnInfo(),
		locales.EndpointAddressLine(shown),
		locales.EndpointPortLine(strconv.Itoa(portNumber(port))),
		locales.EndpointConnMethodLine(info.Title),
		"",
		locales.EndpointOnDeviceMachine(),
	}
	for i, line := range info.Client {
		lines = append(lines, fmt.Sprintf("%d. %s", i+1, line))
	}
	return strings.Join(lines, "\n")
}

// nextSteps are the wizard's next steps for a role and path.
func nextSteps(role, path string) []string {
	if role == "server" {
		steps := []string{locales.EndpointStepChooseDevices()}
		if path == pathTailscale {
			steps = append(steps, locales.EndpointStepStartCoreSignIn(),
				locales.EndpointStepCopyTailscaleAddress())
		} else {
			steps = append(steps, locales.EndpointStepStartCoreRoot(), locales.EndpointStepNoteIpPort())
		}
		return steps
	}
	if path == pathTailscale {
		return []string{locales.EndpointStepClientStartSignIn(),
			locales.EndpointStepServerTailscaleAddress(),
			locales.EndpointStepRemoteDeviceAppears()}
	}
	return []string{locales.EndpointStepClientStartRoot(), locales.EndpointStepServerAddress(),
		locales.EndpointStepRemoteDeviceAppears()}
}

// usbIPPlan is what the wizard creates: the service, and the Tailscale
// endpoint it needs when the document has none enabled.
type usbIPPlan struct {
	Service  *model.Service
	Endpoint *model.Endpoint
	// Doc is the document with them, for the checklist's preview.
	Doc *model.Doc
}

// planUsbIP prefills a service for a role and path.
func planUsbIP(doc *model.Doc, role, path string) usbIPPlan {
	var endpoint *model.Endpoint
	endpointID := ""
	if enabled := tailscaleEndpoints(doc, true); len(enabled) > 0 {
		endpointID = enabled[0].ID
	}
	if existing := model.TailscaleEndpoint(doc); path == pathTailscale && endpointID == "" && existing != nil {
		// A document keeps one Tailscale endpoint: a disabled one is
		// reused, for the checklist to ask to enable it.
		endpointID = existing.ID
	}
	if path == pathTailscale && endpointID == "" {
		// Named as Tailscale names the system hostname.
		endpoint = model.MakeEndpoint("tailscale", model.TailscaleTagFor(doc, ""), doc.IPv6Enabled)
		endpointID = endpoint.ID
	}
	typ := "usbip-client"
	if role == "server" {
		typ = "usbip-server"
	}
	var taken []string
	for _, s := range doc.Services {
		taken = append(taken, s.Tag)
	}
	service := model.MakeService(typ, model.UniqueTag(typ, taken))
	service.Fields = cloneFields(service.Fields)
	for k, v := range applyPath(doc, typ, path, endpointID) {
		service.Fields[k] = v
	}
	next := model.Clone(doc)
	if endpoint != nil {
		next.Endpoints = append(next.Endpoints, endpoint)
	}
	next.Services = append(next.Services, service)
	return usbIPPlan{Service: service, Endpoint: endpoint, Doc: next}
}

// allTags are the tags inbounds, outbounds, endpoints and DNS servers
// share.
func allTags(doc *model.Doc) []string {
	var tags []string
	for _, in := range doc.Inbounds {
		tags = append(tags, in.Tag)
	}
	for _, o := range doc.Outbounds {
		tags = append(tags, o.Tag)
	}
	for _, e := range doc.Endpoints {
		tags = append(tags, e.Tag)
	}
	for _, s := range doc.DNS.Servers {
		tags = append(tags, s.Tag)
	}
	return tags
}

func cloneFields(f model.Fields) model.Fields {
	out := model.Fields{}
	for k, v := range f {
		out[k] = v
	}
	return out
}

// kv and orderedJSON write JSON objects in a fixed key order, as
// JSON.stringify keeps insertion order.
type kv struct {
	Key   string
	Value any
}

type orderedJSON []kv

// MarshalJSON writes the pairs in order.
func (o orderedJSON) MarshalJSON() ([]byte, error) {
	buf := []byte{'{'}
	for i, p := range o {
		if i > 0 {
			buf = append(buf, ',')
		}
		key, _ := json.Marshal(p.Key)
		value, err := json.Marshal(p.Value)
		if err != nil {
			return nil, err
		}
		buf = append(buf, key...)
		buf = append(buf, ':')
		buf = append(buf, value...)
	}
	return append(buf, '}'), nil
}
