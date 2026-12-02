package subscriptions

import (
	"fmt"
	"math/rand/v2"
	"slices"
	"strings"

	"github.com/getkiko/kiko/app/mygo/locales"

	"github.com/egoist/mygo/ui"
	"github.com/getkiko/kiko/app/mygo/internal/env"
	"github.com/getkiko/kiko/app/mygo/internal/forms"
	"github.com/getkiko/kiko/app/mygo/internal/kit"
	"github.com/getkiko/kiko/app/mygo/internal/model"
	"github.com/getkiko/kiko/app/mygo/internal/plugin"
	"github.com/getkiko/kiko/app/mygo/pkg/jsv"
	"github.com/getkiko/kiko/app/mygo/pkg/schema"
)

var inboundAddLabels = map[string]string{"tun": "TUN", "mixed": "Mixed", "burrow": "Burrow"}

func inboundAddLabel(t string) string {
	if l := inboundAddLabels[t]; l != "" {
		return l
	}
	return typeLabel(t)
}

// inboundSummary is an inbound card's address: "Virtual NIC" for TUN, the
// signal address of burrow, listen:port otherwise.
func inboundSummary(in *model.Inbound) string {
	switch in.Type {
	case "tun":
		return locales.SubVirtualInterface()
	case "burrow":
		return jsv.StringOr(in.Fields["signal_address"], "")
	}
	listen, port := inboundListen(in)
	host := listen
	if strings.Contains(listen, ":") && !strings.HasPrefix(listen, "[") {
		host = "[" + listen + "]"
	}
	if port != "" {
		return host + ":" + port
	}
	return host
}

// inboundListen is a listening inbound's listen address, 127.0.0.1 when
// unset, and its port, "" when unset.
func inboundListen(in *model.Inbound) (listen, port string) {
	listen = "127.0.0.1"
	if jsv.Truthy(in.Fields["listen"]) {
		listen = jsv.String(in.Fields["listen"])
	}
	return listen, jsv.StringOr(in.Fields["listen_port"], "")
}

// inboundConfirm is a pending "Restore defaults" (reset) or Delete of an inbound, by
// its editor or its card.
type inboundConfirm struct {
	reset bool
	id    string
	tag   string
}

// inboundsSection is the Inbounds section.
type inboundsSection struct {
	w      *Workspace
	editor inEditor
	// add is the type picker of "Add inbound", at the heading's button or the
	// grid's ＋ card.
	add kit.MenuAnchor
	// confirm is a card's "Restore defaults" (action "reset") or Delete.
	confirm kit.CardConfirm
}

func (s *inboundsSection) init(w *Workspace) {
	s.w = w
	s.editor.w = w
}

// heading is the section's heading and its count; the grid's ＋ card
// opens the type picker.
func (s *inboundsSection) heading(c *ui.Context, doc *model.Doc) {
	kit.SectionHeading(c, locales.SubSectionInbounds(), fmt.Sprintf(locales.CommonCountItems2(), len(doc.Inbounds)), nil)
}

// grid is the cards of inbounds, reordered by dragging, then "+ Add inbound",
// opening the type picker.
func (s *inboundsSection) grid(c *ui.Context, doc *model.Doc, inbounds []*model.Inbound) {
	ids := make([]string, len(inbounds))
	for i, in := range inbounds {
		ids[i] = in.ID
	}
	kit.ReorderGrid(c, "inbounds", 0, ids, s.w.reorderInbound, func(i int) { s.card(c, doc, inbounds[i]) }, func() {
		s.add.Card("card", kit.AddCard(c.Key("add-inbound"), locales.SubAddInbound()))
	})
}

// overlays are the type picker of "Add inbound" and a card's confirmation, at
// their buttons when the list built them in this pass, and the editor.
func (s *inboundsSection) overlays(c *ui.Context, doc *model.Doc) {
	if anchor, _, ok := s.add.At(); ok {
		var items []kit.PickerItem
		for _, t := range model.InboundTypes {
			items = append(items, kit.PickerItem{ID: t, Label: inboundAddLabel(t), Search: t + " " + typeLabel(t), Icon: kit.SymServer})
		}
		if t := kit.TypePicker(c, anchor, &s.add, locales.SubSearchInboundTypes(), 240, []kit.PickerGroup{{Label: locales.SubInboundTypes(), Items: items}}); t != "" {
			s.editor.openAdd(doc, t)
		}
	}
	if at, title, ok := s.confirm.Anchor(); ok {
		p := inboundConfirm{reset: s.confirm.Action == "reset", id: s.confirm.ID, tag: title}
		inboundConfirmPopover(c, at, &s.confirm.State, p, func(done func(error)) {
			done(s.w.store.Update(func(d *model.Doc) {
				if p.reset {
					resetInboundFields(d, p.id)
				} else {
					removeInbound(d, p.id)
				}
			}))
		})
	}
	s.editor.view(c)
}

// card is an inbound's hero card: its state, name and type over its
// port (a TUN's IPv4 address, burrow's signal address), its listen
// address or a TUN's routing switches and its active connections; it
// opens the editor, its menu restores the defaults or deletes after a
// confirmation at the more button.
func (s *inboundsSection) card(c *ui.Context, doc *model.Doc, in *model.Inbound) {
	id := in.ID
	invalid := model.HasInvalidInboundReferences(doc, in, s.w.store.NetworkConfigs())
	title := in.Tag
	if title == "" {
		title = typeLabel(in.Type)
	}
	main, note, mono := inboundFacts(in)
	// noteMono sets the bottom line's note in the monospaced font, as
	// addresses are.
	noteMono := in.Type != "tun" && in.Type != "burrow"
	opts := kit.HeroCardOptions{
		Label:     locales.CommonEditTitle(title),
		Muted:     !in.Enabled,
		Header:    func() { kit.CardTitle(c, func() { kit.HeroDot(c, in.Enabled) }, title, invalid) },
		HeaderEnd: func() { kit.HeroTag(c, strings.ToUpper(in.Type)) },
		Main: func() {
			if mono {
				kit.HeroMono(c, main)
			} else {
				kit.HeroValue(c, main)
			}
		},
		Footer: func() {
			t := ui.Text(c, note).SingleLine().Ellipsis("…").Shrink(1).MinWidth(0)
			if noteMono {
				t.Font(kit.MonoFont)
			}
			ui.Spacer(c)
			conns := "—"
			if n, ok := s.w.conns.count(s.w.infoOf(doc).inboundTag(id, in.Tag)); ok {
				conns = fmt.Sprintf(locales.SubConnCount(), n)
			}
			ui.Text(c, conns).FontFeatures("tnum").SingleLine().Shrink(0)
		},
		Enabled: in.Enabled,
		OnEnabledChange: func(enabled bool) {
			s.w.update(func(d *model.Doc) {
				for _, x := range d.Inbounds {
					if x.ID == id {
						x.Enabled = enabled
					}
				}
			})
		},
		Menu: []kit.EntityMenuItem{
			{Label: locales.CommonRestoreDefaults(), Icon: kit.SymRotateCcw, Run: func(ui.Element) { s.confirm.Start(id, "reset") }},
			{Label: locales.CommonDelete(), Icon: kit.SymTrash2, Danger: true, Run: func(ui.Element) { s.confirm.Start(id, "delete") }},
		},
		KeepMore: s.confirm.Showing(id),
		OnOpen:   func() { s.editor.openEdit(s.w.store.Doc(), id) },
	}
	if p, ref, ok := keptInbound(in); ok {
		if detail := s.pluginCard(c, in, p, ref, &opts); detail != "" {
			note, noteMono = detail, false
		}
	}
	more := kit.HeroCard(c, id, opts)
	s.confirm.Track(id, in.Tag, more)
}

// keptInbound reports the plugin built in that keeps in and its
// reference: one whose plugin says it does not keep it (another
// install's) is an inbound as any other.
func keptInbound(in *model.Inbound) (plugin.Plugin, string, bool) {
	p, ref, ok := plugin.OfInbound(in)
	if !ok {
		return nil, "", false
	}
	if keeper, is := p.(plugin.InboundKeeper); is {
		if _, ok := keeper.Inbound(in); !ok {
			return nil, "", false
		}
	}
	return p, ref, true
}

// pluginCard makes opts the card of an inbound plugin p keeps under ref:
// the plugin's name tags it and it opens in the plugin's window, its menu
// still opening Kiko's editor. It returns what the plugin says of the
// inbound, to replace the bottom line's note, "" for the note as it is.
func (s *inboundsSection) pluginCard(c *ui.Context, in *model.Inbound, p plugin.Plugin, ref string, opts *kit.HeroCardOptions) (detail string) {
	opener, ok := s.w.env.Shell.(env.PluginOpener)
	if !ok {
		return ""
	}
	id, name, typ := in.ID, p.Name(), strings.ToUpper(in.Type)
	if keeper, is := p.(plugin.InboundKeeper); is {
		info, _ := keeper.Inbound(in)
		detail = info.Detail
	}
	opts.HeaderEnd = func() {
		ui.Row(c).Gap(4).Shrink(0).Children(func() {
			kit.HeroTag(c, name)
			kit.HeroTag(c, typ)
		})
	}
	opts.Label = locales.SubEditInPlugin(name)
	opts.OnOpen = func() { go opener.OpenPlugin(p.ID(), ref) }
	opts.Menu = append([]kit.EntityMenuItem{
		{Label: locales.SubEditInPlugin(name), Icon: kit.SymExternalLink, Run: func(ui.Element) { go opener.OpenPlugin(p.ID(), ref) }},
		{Label: locales.CommonEdit(), Icon: kit.SymPencil, Run: func(ui.Element) { s.editor.openEdit(s.w.store.Doc(), id) }},
	}, opts.Menu...)
	return detail
}

// inboundFacts are what an inbound's card shows: its main value, the
// port as ":7890", a TUN's IPv4 address or burrow's signal address
// (mono, as addresses); and the bottom line's note, the listen address,
// a TUN's prefix and routing switches ("/30 · Auto route · Strict route",
// "Manual route" without auto_route) or "Hole-punch signaling".
func inboundFacts(in *model.Inbound) (main, note string, mono bool) {
	switch in.Type {
	case "tun":
		ipv4, _ := tunAddresses(in)
		addr, prefix, _ := strings.Cut(ipv4, "/")
		var parts []string
		if prefix != "" {
			parts = append(parts, "/"+prefix)
		}
		if jsv.Truthy(in.Fields["auto_route"]) {
			parts = append(parts, locales.SubAutoRoute())
		} else {
			parts = append(parts, locales.SubManualRoute())
		}
		if jsv.Truthy(in.Fields["strict_route"]) {
			parts = append(parts, locales.SubStrictRoute())
		}
		if addr == "" {
			addr = locales.SubVirtualInterface()
		}
		return addr, strings.Join(parts, " · "), true
	case "burrow":
		return jsv.StringOr(in.Fields["signal_address"], "—"), locales.SubHolePunchSignaling(), true
	case "packet":
		// The socket its peer's IP packets come over.
		return jsv.StringOr(in.Fields["listen"], "—"), locales.T(schema.TypeLabel["packet"]), true
	}
	listen, port := inboundListen(in)
	if port != "" {
		return ":" + port, listen, false
	}
	return listen, locales.SubNoPort(), true
}

func inboundConfirmPopover(c *ui.Context, anchor ui.Element, state *kit.ConfirmState, p inboundConfirm, run func(func(error))) {
	o := kit.ConfirmOptions{Title: locales.SubDeleteInboundTitle(), Message: locales.SubRemoveFromInbounds(p.tag), Confirm: locales.CommonDelete(), Danger: true, Run: run}
	if p.reset {
		o.Title, o.Message, o.Confirm = locales.EndpointRestoreDefaults(), locales.EndpointRestoreDefaultsMsg(p.tag), locales.CommonRestore()
	}
	kit.ConfirmPopover(c, anchor, state, o)
}

// resetInboundFields returns an inbound's fields to its type's defaults,
// keeping its tag, state and "__" fields (as of the plugin keeping it).
func resetInboundFields(doc *model.Doc, id string) {
	for _, in := range doc.Inbounds {
		if in.ID == id {
			in.Fields = model.KeepPrivateFields(model.MakeInbound(in.Type, in.Tag, doc.Platform, doc.IPv6Enabled).Fields, in.Fields)
		}
	}
}

// inEditor is the dialog adding or editing an inbound, editing a copy.
type inEditor struct {
	w       *Workspace
	open    bool
	isNew   bool
	draft   *model.Inbound
	tried   bool
	form    forms.Result
	confirm kit.ConfirmState
	pending inboundConfirm
	// generation keys the form, so each opening starts fresh.
	generation int
}

func (e *inEditor) start(in *model.Inbound, isNew bool) {
	e.close()
	e.open, e.isNew, e.draft, e.tried = true, isNew, in, false
	e.form = forms.Result{Valid: true}
	e.confirm = kit.ConfirmState{}
	e.generation++
	e.w.store.BeginEdit()
}

// openAdd starts a new inbound with a random free listen port.
func (e *inEditor) openAdd(doc *model.Doc, typ string) {
	in := model.MakeInbound(typ, "", platformOf(doc), doc.IPv6Enabled)
	if slices.ContainsFunc(schema.InboundSchema[typ], func(f schema.Field) bool { return f.Key == "listen_port" }) {
		used := map[float64]bool{}
		for _, x := range doc.Inbounds {
			used[jsv.Number(x.Fields["listen_port"])] = true
		}
		port := 0
		for range 200 {
			candidate := rand.IntN(50000) + 10000
			if !used[float64(candidate)] {
				port = candidate
				break
			}
		}
		if port == 0 {
			port = 20000
		}
		in.Fields["listen_port"] = float64(port)
	}
	e.start(in, true)
}

func (e *inEditor) openEdit(doc *model.Doc, id string) {
	for _, in := range doc.Inbounds {
		if in.ID == id {
			e.start(model.Clone(in), false)
			return
		}
	}
}

func (e *inEditor) close() {
	if !e.open {
		return
	}
	e.open, e.draft = false, nil
	e.w.store.EndEdit()
}

func platformOf(doc *model.Doc) string {
	if doc.Platform == "" {
		return "linux"
	}
	return doc.Platform
}

// tunAddresses splits a TUN inbound's addresses into its IPv4 and IPv6
// ranges.
func tunAddresses(in *model.Inbound) (ipv4, ipv6 string) {
	values, _ := jsv.Array(in.Fields["address"])
	for _, v := range values {
		a := jsv.String(v)
		if strings.Contains(a, ":") {
			if ipv6 == "" {
				ipv6 = a
			}
		} else if ipv4 == "" {
			ipv4 = a
		}
	}
	return ipv4, ipv6
}

// setTunAddresses sets a TUN inbound's ranges and recomputes its route
// exclusions.
func setTunAddresses(in *model.Inbound, ipv4, ipv6 string, ipv6Enabled bool) {
	var address []string
	if v := strings.TrimSpace(ipv4); v != "" {
		address = append(address, v)
	}
	if v := strings.TrimSpace(ipv6); ipv6Enabled && v != "" {
		address = append(address, v)
	}
	values := make([]any, len(address))
	for i, a := range address {
		values[i] = a
	}
	in.Fields["address"] = values
	exclude := model.TunDefaultExclude(address, ipv6Enabled)
	ex := make([]any, len(exclude))
	for i, a := range exclude {
		ex[i] = a
	}
	in.Fields["route_exclude_address"] = ex
}

// portOwner is the other inbound listening on in's port, or nil. An
// inbound without a port, as TUN, owns none.
func portOwner(doc *model.Doc, in *model.Inbound) *model.Inbound {
	port, ok := in.Fields["listen_port"]
	if !ok || port == nil {
		return nil
	}
	n := jsv.Number(port)
	for _, x := range doc.Inbounds {
		if x.ID != in.ID && jsv.NumberOrNaN(x.Fields["listen_port"]) == n {
			return x
		}
	}
	return nil
}

func (e *inEditor) save() {
	in := e.draft
	doc := e.w.store.Doc()
	e.tried = true
	if !e.form.Valid {
		e.w.env.Toast(locales.CommonFixJSON())
		return
	}
	if msg := model.TagValidationError(doc, in.Tag, in.ID); msg != "" {
		e.w.env.Toast(msg)
		return
	}
	if owner := portOwner(doc, in); owner != nil {
		e.w.env.Toast(locales.SubListenPortInUse(owner.Tag))
		return
	}
	if !doc.IPv6Enabled && in.Fields["listen"] == "::" {
		e.w.env.Toast(locales.SubEnableIpv6First())
		return
	}
	if in.Type == "tun" {
		ipv4, ipv6 := tunAddresses(in)
		if ipv4 == "" || !schema.IsCIDR(ipv4) || doc.IPv6Enabled && (ipv6 == "" || !schema.IsCIDR(ipv6)) {
			msg := locales.SubInvalidTunIpv4()
			if doc.IPv6Enabled {
				msg += locales.SubAndIpv6Subnet()
			}
			e.w.env.Toast(msg)
			return
		}
	}
	table := schema.Fields(schema.KindInbound, in.Type)
	effective := model.EffectiveNetworkFields(table, in.Fields, in.NetworkConfigRefs, e.w.store.NetworkConfigs(), doc.Platform)
	if errs := schema.FormValidationErrors(table, effective, platformOf(doc)); len(errs) > 0 {
		e.w.env.Toast(locales.CommonFieldIssue(errs[0].Field.Label, errs[0].Message))
		return
	}
	saved := model.Clone(in)
	if !e.w.update(func(d *model.Doc) { putInbound(d, saved) }) {
		return
	}
	e.close()
}

func (e *inEditor) view(c *ui.Context) {
	if !e.open || e.draft == nil {
		return
	}
	k := kit.T(c)
	in := e.draft
	doc := e.w.store.Doc()
	verb := locales.CommonEdit()
	if e.isNew {
		verb = locales.CommonAdd()
	}
	name := in.Tag
	if name == "" {
		name = typeLabel(in.Type)
	}
	open := true
	kit.Dialog(c, &open, verb+" "+name, 600, func() {
		if in.Type == "tun" {
			e.tunFields(c, doc)
		}
		var inOptions []forms.RefOption
		for _, x := range doc.Inbounds {
			if x.Enabled {
				inOptions = append(inOptions, forms.RefOption{ID: x.ID, Tag: x.Tag, Type: x.Type})
			}
		}
		table := schema.Fields(schema.KindInbound, in.Type)
		if in.Type == "tun" {
			table = slices.DeleteFunc(slices.Clone(table), func(f schema.Field) bool { return f.Key == "address" })
		}
		e.form = forms.Form(c, []any{"inbound-form", in.Type, in.ID, e.generation}, table, in.Fields, forms.Context{
			Doc: doc, NetworkConfigs: e.w.store.NetworkConfigs(), NetworkRefs: in.NetworkConfigRefs,
			OnNetworkRefs: func(r model.NetworkConfigRefs) { in.NetworkConfigRefs = r },
			ExcludeRef:    in.ID, InOptions: inOptions, ShowErrors: e.tried,
			Leading: func() {
				ui.Column(c).Gap(5).Shrink(0).Children(func() {
					ui.Text(c, locales.CommonName()).FontSize(kit.FontBody).TextColor(k.Label2)
					kit.Input(c, "name", &in.Tag, "").Label(locales.CommonName())
				})
			},
			Trailing: func() { e.resolveFields(c, doc) },
		})
	}, func() {
		if !e.isNew {
			reset := kit.Button(c, locales.CommonRestoreDefaults(), kit.ButtonOptions{Small: true})
			if reset.Clicked() {
				e.pending, e.confirm = inboundConfirm{reset: true, id: in.ID, tag: in.Tag}, kit.ConfirmState{Open: true}
			}
			if e.pending.reset {
				inboundConfirmPopover(c, reset, &e.confirm, e.pending, func(done func(error)) {
					in.Fields = model.KeepPrivateFields(model.MakeInbound(in.Type, in.Tag, platformOf(doc), doc.IPv6Enabled).Fields, in.Fields)
					done(nil)
				})
			}
			ui.Spacer(c)
			del := kit.Button(c, locales.CommonDelete(), kit.ButtonOptions{Variant: kit.Danger, Small: true})
			if del.Clicked() {
				e.pending, e.confirm = inboundConfirm{id: in.ID, tag: in.Tag}, kit.ConfirmState{Open: true}
			}
			if !e.pending.reset {
				inboundConfirmPopover(c, del, &e.confirm, e.pending, func(done func(error)) {
					id := in.ID
					if err := e.w.store.Update(func(d *model.Doc) { removeInbound(d, id) }); err != nil {
						done(err)
						return
					}
					done(nil)
					e.close()
				})
			}
		} else {
			ui.Spacer(c)
		}
		kit.Button(c, locales.CommonCancel(), kit.ButtonOptions{}).OnClick(e.close)
		kit.Button(c, locales.CommonSave(), kit.ButtonOptions{Variant: kit.Primary}).OnClick(e.save)
	})
	if !open {
		e.close()
	}
}

// tunFields edit a TUN inbound's IPv4 and IPv6 ranges, side by side.
func (e *inEditor) tunFields(c *ui.Context, doc *model.Doc) {
	in := e.draft
	ipv4, ipv6 := tunAddresses(in)
	defaults := model.TunDefaultAddress(platformOf(doc), doc.IPv6Enabled)
	placeholder6 := ""
	for _, a := range defaults {
		if strings.Contains(a, ":") {
			placeholder6 = a
		}
	}
	placeholder4 := ""
	if len(defaults) > 0 {
		placeholder4 = defaults[0]
	}
	columns := 1
	if doc.IPv6Enabled {
		columns = 2
	}
	ui.Grid(c).Columns(columns).Gap(12).FillWidth().Shrink(0).Children(func() {
		ui.Column(c).Gap(5).MinWidth(0).Children(func() {
			fieldLabel(c, locales.SubIpv4Subnet())
			v := ipv4
			if kit.Input(c, "tun-ipv4", &v, placeholder4).Label(locales.SubIpv4Subnet()).Changed() {
				setTunAddresses(in, v, ipv6, doc.IPv6Enabled)
			}
			if v != "" && !schema.IsCIDR(v) {
				kit.FormError(c, locales.SubIpv4CidrHint())
			}
		})
		if doc.IPv6Enabled {
			ui.Column(c).Gap(5).MinWidth(0).Children(func() {
				fieldLabel(c, locales.SubIpv6Subnet())
				v := ipv6
				if kit.Input(c, "tun-ipv6", &v, placeholder6).Label(locales.SubIpv6Subnet()).Changed() {
					setTunAddresses(in, ipv4, v, doc.IPv6Enabled)
				}
				if v != "" && !schema.IsCIDR(v) {
					kit.FormError(c, locales.SubIpv6CidrHint())
				}
			})
		}
	})
}
