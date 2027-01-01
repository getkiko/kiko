// Package endpoints is the Endpoints section of the subscriptions
// workspace: endpoint (Tailscale, WireGuard, OpenConnect, OpenVPN) and USB/IP
// service hero cards with their editors, the USB/IP guide and wizard, and
// the runtime controls (OpenConnect and OpenVPN authentication; USB/IP
// sharing) fed by the server's events. The Tailscale endpoint's live
// state and control sheet (devices, exit node, ping, Taildrop and SSH)
// show on the Overview page through TailscalePanel.
package endpoints

import (
	"context"
	"fmt"
	"slices"
	"strings"

	"github.com/getkiko/kiko/app/mygo/locales"

	"github.com/egoist/mygo/ui"
	"github.com/getkiko/kiko/app/mygo/internal/api"
	"github.com/getkiko/kiko/app/mygo/internal/env"
	"github.com/getkiko/kiko/app/mygo/internal/kit"
	"github.com/getkiko/kiko/app/mygo/internal/model"
	"github.com/getkiko/kiko/app/mygo/internal/store"
	"github.com/getkiko/kiko/app/mygo/pkg/jsv"
	"github.com/getkiko/kiko/app/mygo/pkg/schema"
)

// Kinds of the section's items.
const (
	kindEndpoint = "endpoint"
	kindService  = "service"
)

// confirmation is a pending "Restore defaults" or Delete of an item, anchored to its
// card's more button or to the editor's button.
type confirmation struct {
	action, kind, id, tag string
	inEditor              bool
	state                 kit.ConfirmState
}

// control is the item whose runtime sheet is open.
type control struct{ kind, id string }

// Section is the Endpoints section. Its state lasts while the console runs.
type Section struct {
	env   *env.Env
	store *store.Store
	rt    *runtimeState

	// add is the add menu, at the heading's add button or a list's ＋
	// card, by its kind.
	add kit.MenuAnchor
	// confirmAt is the more button of the card confirming, as last built,
	// for Overlays to anchor to while they are built in the same pass.
	confirmAt ui.Element

	editor  editor
	wizard  wizard
	confirm confirmation
	control control

	// tailnet is the Tailscale endpoint's state and control sheet for
	// the Overview card.
	tailnet *TailscalePanel
	// reconnects are the Tailscale endpoints reconnecting.
	reconnects reconnects
	tunnel     tunnelSheet
	usbip      usbipSheet
}

// New returns the section.
func New(e *env.Env, s *store.Store) *Section {
	sec := &Section{env: e, store: s, rt: newRuntimeState(e)}
	sec.editor.s = sec
	sec.wizard.s = sec
	sec.tailnet = newTailscalePanel(sec)
	sec.tunnel.s = sec
	sec.usbip.s = sec
	return sec
}

// holderPage holds the runtime state while the section shows.
const holderPage = "page"

// SetActive follows the live status (snapshot, events) while the section
// shows, checking the host for USB/IP as it does.
func (s *Section) SetActive(active bool) {
	s.rt.hold(holderPage, active)
	if active {
		s.rt.refreshPreflight()
	}
}

// lacks reports whether the server's core is known to miss a function
// (api.Capability…), whose controls are then left out.
func (s *Section) lacks(capability string) bool {
	return s.env.Server != nil && s.env.Server.Info.Lacks(capability)
}

func (s *Section) platform(doc *model.Doc) string {
	if doc.Platform == "" {
		return model.PlatformLinux
	}
	return doc.Platform
}

func typeLabel(t string) string {
	if label, ok := schema.TypeLabel[t]; ok && label != "" {
		label = locales.T(label)
		return label
	}
	return t
}

// serviceAddress is a service's address on its card.
func serviceAddress(service *model.Service) string {
	f := service.Fields
	if service.Type == "usbip-client" {
		server, port := text(f["server"]), text(f["server_port"])
		if server == "" {
			return ""
		}
		if port != "" {
			return server + ":" + port
		}
		return server
	}
	listen := "0.0.0.0"
	if jsv.Truthy(f["listen"]) {
		listen = jsv.String(f["listen"])
	}
	port := jsv.StringOr(f["listen_port"], "")
	host := listen
	if strings.Contains(listen, ":") && !strings.HasPrefix(listen, "[") {
		host = "[" + listen + "]"
	}
	if port != "" {
		return host + ":" + port
	}
	return host
}

// runtimeLine is an endpoint's state on its card; ok is false for types
// without one. Tailscale's shows on the Overview card (TailscalePanel).
func (s *Section) runtimeLine(endpoint *model.Endpoint) (stateLine, bool) {
	idle := stateLine{locales.CommonNotRunning(), toneIdle}
	switch endpoint.Type {
	case "openconnect":
		if st := s.rt.openconnect[endpoint.Tag]; st != nil {
			return stateLine{firstOf(st.Error, st.StateText, st.State, locales.CommonUnknown()), toneOf(st.State, st.Error)}, true
		}
		return idle, true
	case "openvpn-client":
		if st := s.rt.openvpn[endpoint.Tag]; st != nil {
			return stateLine{firstOf(st.Error, st.StateText, st.State, locales.CommonUnknown()), toneOf(st.State, st.Error)}, true
		}
		return idle, true
	}
	return stateLine{}, false
}

func firstOf(values ...string) string {
	for _, v := range values {
		if v != "" {
			return v
		}
	}
	return ""
}

// View builds the section heading and its two lists, then its overlays:
// the section as one column, for a page scrolling it whole.
func (s *Section) View(c *ui.Context) {
	ui.Column(c.Key("endpoints-section")).FillWidth().Shrink(0).Label(locales.EndpointListLabel()).Children(func() {
		s.Heading(c)
		s.Content(c)
	})
	s.Overlays(c)
}

// noUSBIP reports a core without USB/IP. Nothing is added or run then;
// the services a document has stay, to look at and delete.
func (s *Section) noUSBIP() bool { return s.lacks(api.CapabilityUSBIP) }

// showServices tells that the USB/IP list is part of the section.
func (s *Section) showServices(doc *model.Doc) bool {
	return !s.noUSBIP() || len(doc.Services) > 0
}

// Heading is the section heading and its counts; the lists' ＋ cards
// add.
func (s *Section) Heading(c *ui.Context) {
	doc := s.store.Doc()
	count := fmt.Sprintf(locales.EndpointCountSummary(), len(doc.Endpoints), len(doc.Services))
	if !s.showServices(doc) {
		count = fmt.Sprintf(locales.EndpointCount(), len(doc.Endpoints))
	}
	kit.SectionHeading(c, locales.SubSectionEndpoints(), count, nil)
}

// Content is the section's two lists, endpoints then USB/IP services.
func (s *Section) Content(c *ui.Context) {
	doc := s.store.Doc()
	ui.Column(c.Key("endpoints-content")).FillWidth().Shrink(0).Label(locales.EndpointSectionTitle()).Children(func() {
		s.endpointList(c, doc)
		if s.showServices(doc) {
			ui.Box(c).Height(24).Shrink(0)
			s.serviceList(c, doc)
		}
	})
}

// Overlays are what opens over the page: the add menu and a card's
// confirmation, at their buttons when Heading and Content built them in
// this pass, the editors, the wizard and the runtime sheets. Build them
// after Heading and Content, outside a list that may not build those.
func (s *Section) Overlays(c *ui.Context) {
	doc := s.store.Doc()
	if anchor, _, ok := s.add.At(); ok {
		s.addMenu(c, doc, anchor)
	}
	if !s.confirm.inEditor && s.confirm.state.Open && s.confirmAt.Valid() {
		s.confirmPopover(c, s.confirmAt)
	}
	s.editor.view(c, doc)
	s.wizard.view(c, doc)
	s.controlSheets(c, doc)
}

// addMenu is the add menu at anchor, the add button or a list's ＋ card:
// Tailscale's quick add, the endpoint types and the USB/IP services.
func (s *Section) addMenu(c *ui.Context, doc *model.Doc, anchor ui.Element) {
	platform := s.platform(doc)
	// A document keeps one Tailscale endpoint: its choices show as taken.
	tailscaleTaken := model.CanAddEndpoint(doc, "tailscale") != ""
	taken := locales.EndpointTailscaleTaken()
	quickItem := kit.ActionItem{ID: "tailscale-quick", Label: locales.EndpointTailscaleLinkSignIn(),
		SearchText: locales.EndpointTailscaleQuickSearch(), Icon: kit.SymSparkles, Run: func() { s.editor.quickAddTailscale(doc) }}
	if tailscaleTaken {
		quickItem.Detail, quickItem.Disabled = taken, true
	}
	quick := kit.ActionGroup{Label: locales.EndpointQuickAdd(), Items: []kit.ActionItem{quickItem}}
	endpoints := kit.ActionGroup{Label: "Endpoint"}
	for _, t := range model.EndpointTypes {
		item := kit.ActionItem{ID: t, Label: typeLabel(t), SearchText: t + " " + typeLabel(t),
			Icon: kit.SymCable, Run: func() { s.editor.addEndpoint(doc, t) }}
		if t == "tailscale" && tailscaleTaken {
			item.Detail, item.Disabled = taken, true
		}
		endpoints.Items = append(endpoints.Items, item)
	}
	services := kit.ActionGroup{Label: "USB/IP"}
	for _, t := range model.ServiceTypes {
		item := kit.ActionItem{ID: t, Label: typeLabel(t), SearchText: t + " " + typeLabel(t) + " usb", Icon: kit.SymUsb,
			Run: func() { s.editor.addService(doc, t) }}
		if !schema.ServiceAvailable(t, platform) {
			item.Detail = locales.EndpointPlatformUnavailable(schema.PlatformLabel[platform])
			item.Disabled = true
		}
		services.Items = append(services.Items, item)
	}
	groups, label := []kit.ActionGroup{quick, endpoints}, locales.EndpointAddEndpoint()
	if !s.noUSBIP() {
		groups, label = append(groups, services), locales.EndpointAddEndpointOrUsbip()
	}
	kit.ActionMenu(c, anchor, &s.add.Open, groups, kit.ActionMenuOptions{Width: 260, Label: label})
}

// dragItem is an endpoint card being dragged to reorder.
type dragItem struct{ id string }

// endpointList is the endpoints' hero cards, reordered by dragging,
// then "+ Add endpoint", opening the add menu at it.
func (s *Section) endpointList(c *ui.Context, doc *model.Doc) {
	library := s.store.NetworkConfigs()
	subHeading(c, "Endpoint", fmt.Sprint(len(doc.Endpoints)), nil)
	ui.Box(c).Height(8).Shrink(0)
	ids := make([]string, len(doc.Endpoints))
	for i, endpoint := range doc.Endpoints {
		ids[i] = endpoint.ID
	}
	heroGrid(c, "endpoint-cards", ids, s.reorderEndpoint, func(i int) {
		endpoint := doc.Endpoints[i]
		h := heroItem{
			kind: kindEndpoint, id: endpoint.ID, tag: endpoint.Tag, typ: endpoint.Type,
			title:   endpoint.Tag,
			enabled: endpoint.Enabled,
			chained: len(endpoint.Chain) > 0,
			invalid: model.HasInvalidEndpointReferences(doc, endpoint, library),
			main:    schema.EndpointAddress(endpoint.Type, endpoint.Fields),
			mono:    true,
		}
		if h.title == "" {
			h.title = typeLabel(endpoint.Type)
		}
		switch endpoint.Type {
		case "tailscale":
			// One endpoint, named by its type. The configuration only: the live
			// state is the Overview card's.
			facts := tailscaleFacts(endpoint.Fields)
			switch {
			case facts.hostname != "":
				h.main = facts.hostname
			case facts.control != "":
				h.main = facts.control
			case s.systemHostname() != "":
				h.main = s.systemHostname()
			default:
				h.main, h.mono = locales.EndpointSystemHostname(), false
			}
			h.title, h.note = "Tailscale", facts.login
			if facts.udpDefault != "" {
				h.badges = append(h.badges, "UDP "+facts.udpDefault)
			} else if facts.udpPath != "" {
				h.badges = append(h.badges, locales.CommonUdpPath())
			}
			if facts.systemInterface {
				h.badges = append(h.badges, locales.EndpointSystemInterface())
			}
		case "wireguard":
			if peers, _ := jsv.Array(endpoint.Fields["peers"]); len(peers) > 0 {
				h.note = fmt.Sprintf(locales.EndpointPeerCount(), len(peers))
			}
		}
		if line, ok := s.runtimeLine(endpoint); ok {
			h.state, h.stateLabel = &line, locales.EndpointTitleStatus(h.title)
		}
		s.heroCard(c, h)
	}, func() ui.Element {
		return s.add.Card(kindEndpoint, kit.AddCard(c.Key("add-endpoint"), locales.EndpointAddEndpoint()))
	})
}

// serviceList is the USB/IP services' hero cards, then "+ Add USB/IP",
// opening the add menu at it. With a core without USB/IP the cards have no
// running state and nothing adds one.
func (s *Section) serviceList(c *ui.Context, doc *model.Doc) {
	library := s.store.NetworkConfigs()
	platform := s.platform(doc)
	unsupported := s.noUSBIP()
	var wizard func()
	if !unsupported {
		wizard = func() {
			kit.Button(c, locales.EndpointConnWizard(), kit.ButtonOptions{Small: true, Icon: kit.SymWandSparkles}).OnClick(s.wizard.open)
		}
	}
	subHeading(c, "USB/IP", fmt.Sprint(len(doc.Services)), wizard)
	ui.Box(c).Height(8).Shrink(0)
	ctx := s.rt.guideContext()
	ids := make([]string, len(doc.Services))
	for i, service := range doc.Services {
		ids[i] = service.ID
	}
	var add func() ui.Element
	if !unsupported {
		add = func() ui.Element {
			return s.add.Card(kindService, kit.AddCard(c.Key("add-service"), locales.EndpointAddUsbip()))
		}
	}
	heroGrid(c, "service-cards", ids, nil, func(i int) {
		service := doc.Services[i]
		unavailable := !schema.ServiceAvailable(service.Type, platform)
		h := heroItem{
			kind: kindService, id: service.ID, tag: service.Tag, typ: service.Type,
			title:   service.Tag,
			enabled: service.Enabled,
			main:    serviceAddress(service),
			mono:    true,
		}
		if h.title == "" {
			h.title = typeLabel(service.Type)
		}
		level := guideLevel("")
		switch {
		case unsupported:
			h.unsupported = true
		case unavailable:
			h.main, h.mono = schema.ServiceUnavailableReason(service.Type, platform), false
		default:
			level = worstLevel(analyzeService(doc, service, ctx))
			h.note = pathInfo(detectPath(doc, service)).Short
		}
		if !unsupported && !unavailable && service.Type == "usbip-server" && service.Fields["provider"] == "dynamic" {
			line := stateLine{locales.EndpointDevicesSharing(), toneIdle}
			if s.rt.share != nil && s.rt.share.Running && s.rt.share.ServiceTag == service.Tag {
				line = stateLine{locales.EndpointSharing(), toneOK}
			}
			h.state, h.stateLabel = &line, locales.EndpointTagDevicesSharing(service.Tag)
		}
		switch {
		case unsupported:
			h.badge, h.badgeTone = locales.EndpointUsbipUnsupportedBadge(), kit.WarningTone
		case unavailable:
			h.badge, h.badgeTone = locales.EndpointPlatformNotSupported(), kit.DangerTone
		case model.HasInvalidServiceReferences(doc, service, library):
			h.invalid = true
		case level == levelError:
			h.badge, h.badgeTone = locales.EndpointNeedsCheck(), kit.DangerTone
		case level != "":
			h.badge, h.badgeTone = locales.EndpointNeedsCheck(), kit.WarningTone
		}
		s.heroCard(c, h)
	}, add)
}

// heroItem is what an endpoint's or a service's hero card shows.
type heroItem struct {
	kind, id, tag, typ, title string
	enabled                   bool
	// unsupported marks an item the core cannot run: its dot does not
	// show it as on.
	unsupported bool
	// chained marks an item dialing through a proxy chain.
	chained bool
	// invalid marks a card needing a fix ("Needs fix"); badge, in
	// badgeTone, marks one otherwise, as "Needs check".
	invalid   bool
	badge     string
	badgeTone kit.Tone
	// main is the main value, an address when mono; note the bottom
	// line's text, badges the tags after it.
	main   string
	mono   bool
	note   string
	badges []string
	// state is the runtime state, nil for items without one; stateLabel
	// names its button at the bottom right, opening the control sheet.
	state      *stateLine
	stateLabel string
}

// heroCard is an item's compact hero card, as the inbounds' and
// outbounds': its state dot, name and type over its address and a
// bottom line of its note, tags and, for items with one, the runtime
// state, a button opening the control sheet. The card opens the editor;
// its menu switches, restores the defaults or deletes after a
// confirmation at the more button.
func (s *Section) heroCard(c *ui.Context, h heroItem) {
	kind, id := h.kind, h.id
	more := kit.HeroCard(c, id, kit.HeroCardOptions{
		Label: locales.CommonEditTitle(h.title),
		Muted: !h.enabled,
		Header: func() {
			kit.HeroDot(c, h.enabled && !h.unsupported)
			kit.HeroName(c, h.title)
			switch {
			case h.invalid:
				kit.Badge(c, locales.CommonNeedsFix(), kit.DangerTone)
			case h.badge != "":
				kit.Badge(c, h.badge, h.badgeTone)
			}
		},
		HeaderEnd: func() { kit.HeroTags(c, h.chained, strings.ToUpper(h.typ)) },
		Main: func() {
			switch {
			case h.main == "":
				kit.HeroValue(c, "—")
			case h.mono:
				kit.HeroMono(c, h.main)
			default:
				kit.HeroValue(c, h.main).FontSize(18)
			}
		},
		Footer: func() {
			if h.note != "" {
				ui.Text(c, h.note).SingleLine().Ellipsis("…").Shrink(1).MinWidth(0)
			}
			ui.Spacer(c)
			for _, badge := range h.badges {
				kit.Badge(c, badge, kit.Neutral)
			}
			if h.state != nil && stateButton(c, *h.state, h.stateLabel) {
				s.control = control{kind, id}
			}
		},
		OnOpen:          func() { s.editor.edit(kind, id) },
		Enabled:         h.enabled,
		OnEnabledChange: func(enabled bool) { s.setEnabled(kind, id, enabled) },
		Menu:            s.itemMenu(kind, id, h.tag),
		KeepMore:        s.confirm.onCard(kind, id),
	})
	if s.confirm.onCard(kind, id) {
		s.confirmAt = more
	}
}

// itemMenu is a card's Edit, "Restore defaults" and Delete.
func (s *Section) itemMenu(kind, id, tag string) []kit.EntityMenuItem {
	return []kit.EntityMenuItem{
		{Label: locales.CommonEdit(), Icon: kit.SymPencil, Run: func(ui.Element) { s.editor.edit(kind, id) }},
		{Label: locales.CommonRestoreDefaults(), Icon: kit.SymRotateCcw, Run: func(ui.Element) { s.askConfirm("reset", kind, id, tag, false) }},
		{Label: locales.CommonDelete(), Icon: kit.SymTrash2, Danger: true, Run: func(ui.Element) { s.askConfirm("delete", kind, id, tag, false) }},
	}
}

func (s *Section) askConfirm(action, kind, id, tag string, inEditor bool) {
	s.confirm = confirmation{action: action, kind: kind, id: id, tag: tag, inEditor: inEditor}
	s.confirm.state.Open = true
}

// onCard tells that the confirmation is open at the more button of
// item id's card, which keeps that button shown and anchors it.
func (cf *confirmation) onCard(kind, id string) bool {
	return !cf.inEditor && cf.state.Open && cf.kind == kind && cf.id == id
}

func (s *Section) confirmPopover(c *ui.Context, anchor ui.Element) {
	cf := &s.confirm
	o := kit.ConfirmOptions{Title: locales.EndpointRestoreDefaults(), Message: locales.EndpointRestoreDefaultsMsg(cf.tag), Confirm: locales.CommonRestore(), Danger: true}
	if cf.action == "delete" {
		o.Title, o.Message, o.Confirm = locales.EndpointDeleteTitle(), locales.EndpointDeleteMsg(cf.tag), locales.CommonDelete()
	}
	o.Run = func(done func(error)) { done(s.runConfirm()) }
	kit.ConfirmPopover(c, anchor, &cf.state, o)
	if !cf.state.Open {
		*cf = confirmation{}
	}
}

// runConfirm resets or deletes the item. A reset inside the editor
// changes the draft only, saved with it.
func (s *Section) runConfirm() error {
	cf := s.confirm
	if cf.inEditor && cf.action == "reset" && s.editor.draftID() == cf.id {
		s.editor.resetDraft()
		return nil
	}
	err := s.store.Update(func(doc *model.Doc) {
		switch {
		case cf.action == "delete" && cf.kind == kindService:
			doc.Services = slices.DeleteFunc(doc.Services, func(x *model.Service) bool { return x.ID == cf.id })
		case cf.action == "delete":
			model.RemoveEndpoint(doc, cf.id)
		case cf.kind == kindService:
			for _, x := range doc.Services {
				if x.ID == cf.id {
					x.Fields = model.MakeService(x.Type, x.Tag).Fields
				}
			}
		default:
			for _, x := range doc.Endpoints {
				if x.ID == cf.id {
					x.Fields = model.MakeEndpoint(x.Type, x.Tag, doc.IPv6Enabled).Fields
				}
			}
		}
	})
	if err != nil {
		return err
	}
	if cf.action == "delete" && s.editor.draftID() == cf.id {
		s.editor.close()
	}
	return nil
}

func (s *Section) setEnabled(kind, id string, enabled bool) {
	err := s.store.Update(func(doc *model.Doc) {
		if kind == kindService {
			for _, x := range doc.Services {
				if x.ID == id {
					x.Enabled = enabled
				}
			}
			return
		}
		for _, x := range doc.Endpoints {
			if x.ID == id {
				x.Enabled = enabled
			}
		}
	})
	s.env.ToastError(err)
}

func (s *Section) reorderEndpoint(id, target string) {
	// A drag onto itself, or of a card that is gone, changes nothing to
	// save.
	endpoints := s.store.Doc().Endpoints
	has := func(id string) bool {
		return slices.ContainsFunc(endpoints, func(e *model.Endpoint) bool { return e.ID == id })
	}
	if id == target || !has(id) || !has(target) {
		return
	}
	err := s.store.Update(func(doc *model.Doc) {
		from := slices.IndexFunc(doc.Endpoints, func(e *model.Endpoint) bool { return e.ID == id })
		to := slices.IndexFunc(doc.Endpoints, func(e *model.Endpoint) bool { return e.ID == target })
		if from < 0 || to < 0 {
			return
		}
		item := doc.Endpoints[from]
		doc.Endpoints = slices.Delete(doc.Endpoints, from, from+1)
		doc.Endpoints = slices.Insert(doc.Endpoints, to, item)
	})
	s.env.ToastError(err)
}

// controlSheets shows the runtime sheet of the item s.control names.
func (s *Section) controlSheets(c *ui.Context, doc *model.Doc) {
	if s.control.id == "" {
		s.tunnel.forget()
		return
	}
	if s.control.kind == kindService {
		i := slices.IndexFunc(doc.Services, func(x *model.Service) bool { return x.ID == s.control.id })
		if i < 0 {
			s.control = control{}
			return
		}
		s.usbip.view(c, doc.Services[i].Tag)
		return
	}
	i := slices.IndexFunc(doc.Endpoints, func(x *model.Endpoint) bool { return x.ID == s.control.id })
	if i < 0 {
		s.control = control{}
		return
	}
	endpoint := doc.Endpoints[i]
	switch endpoint.Type {
	case "openconnect":
		s.tunnel.view(c, endpoint.Tag, "openconnect")
	case "openvpn-client":
		s.tunnel.view(c, endpoint.Tag, "openvpn")
	default:
		s.control = control{}
	}
}

// openURL opens a page in the browser.
func (s *Section) openURL(url string) {
	s.env.Run(func(context.Context) error { return s.env.Shell.OpenURL(url) }, s.env.ToastError)
}

// copy puts text on the clipboard and says so.
func (s *Section) copy(c *ui.Context, text, done string) {
	c.WriteClipboard(text)
	s.env.Toast(done)
}
