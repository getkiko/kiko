package subscriptions

import (
	"fmt"
	"net"
	"slices"
	"strings"

	"github.com/getkiko/kiko/app/mygo/locales"

	"github.com/egoist/mygo/ui"
	"github.com/getkiko/kiko/app/mygo/internal/env"
	"github.com/getkiko/kiko/app/mygo/internal/kit"
	"github.com/getkiko/kiko/app/mygo/internal/model"
	"github.com/getkiko/kiko/app/mygo/internal/nodeview"
	"github.com/getkiko/kiko/app/mygo/internal/plugin"
	"github.com/getkiko/kiko/app/mygo/pkg/jsv"
	"github.com/getkiko/kiko/app/mygo/pkg/subscription"
)

// builtinTypes and groupTypes are the outbound types that are not nodes.
var (
	builtinTypes = []string{"direct", "block"}
	groupTypes   = model.GroupTypes
)

// manualNodeTypes are the node types the add menu offers: all but the
// built-in, group and WireGuard outbounds (an endpoint since sing-box 1.13).
func manualNodeTypes() []string {
	var out []string
	for _, t := range model.OutboundTypes {
		if !slices.Contains(builtinTypes, t) && !slices.Contains(groupTypes, t) && t != "wireguard" {
			out = append(out, t)
		}
	}
	return out
}

// outboundAddLabel is a type's name in the add menu: the first word of
// its label.
func outboundAddLabel(t string) string {
	if f := strings.Fields(typeLabel(t)); len(f) > 0 {
		return f[0]
	}
	return t
}

// addManual is the ＋ card opening the outbounds' type picker
// (outboundsSection.add).
const addManual = "manual"

// outboundsSection is the Outbounds section: the Selector and URLTest groups'
// cards (grouprow.go) with their member sheet (groupsheet.go), then the
// manual outbounds' cards, with the add menu and clipboard import;
// "Test all" is the page toolbar's.
type outboundsSection struct {
	w      *Workspace
	editor outEditor
	// add is the type picker of "Add outbound", at the heading's button or the
	// manual outbounds' ＋ card (addManual).
	add kit.MenuAnchor
	// remove is the confirmation of a card's Delete.
	remove cardConfirm
	// regionAt is "Auto-create by region" as last built.
	regionAt ui.Element
	// regionGroups confirms "Auto-create by region".
	regionGroups kit.ConfirmState
	// sheet is the side sheet of a group's members.
	sheet groupSheet
}

func (s *outboundsSection) init(w *Workspace) {
	s.w = w
	s.editor.w = w
	s.sheet.s = s
}

// items are the outbounds list's outbounds, in its order: all of them,
// the Selector and URLTest groups, the outbounds kept by plugins built in
// (by plugin ID), and the others.
func (s *outboundsSection) items(doc *model.Doc) (all []model.TopLevelItem, groups []*model.Outbound, plugged []pluginItems, manual []model.TopLevelItem) {
	byPlugin := map[string]int{}
	for _, item := range model.TopLevelOutboundItems(doc) {
		o := item.Outbound
		switch {
		case o == nil:
			continue
		case model.IsGroup(o.Type):
			groups = append(groups, o)
		default:
			if p, ok := keptBy(o); ok {
				i, seen := byPlugin[p.ID()]
				if !seen {
					i = len(plugged)
					byPlugin[p.ID()] = i
					plugged = append(plugged, pluginItems{plugin: p})
				}
				plugged[i].items = append(plugged[i].items, item)
			} else {
				manual = append(manual, item)
			}
		}
		all = append(all, item)
	}
	slices.SortFunc(plugged, func(a, b pluginItems) int { return strings.Compare(a.plugin.ID(), b.plugin.ID()) })
	return all, groups, plugged, manual
}

// pluginItems are the outbounds a plugin built in keeps, in the list's
// order.
type pluginItems struct {
	plugin plugin.Plugin
	items  []model.TopLevelItem
}

// keptBy reports the plugin built in that keeps o, as its card shows it
// (pluginCard): one the plugin does not own is an outbound as any other.
func keptBy(o *model.Outbound) (plugin.Plugin, bool) {
	p, _, ok := plugin.Of(o)
	if !ok {
		return nil, false
	}
	if _, ok := p.Outbound(o); !ok {
		return nil, false
	}
	return p, true
}

// heading is the section's heading: its count, "Import from clipboard"
// and "Auto-create by region", whose picker and confirmation overlays build.
func (s *outboundsSection) heading(c *ui.Context, doc *model.Doc, count int) {
	kit.SectionHeading(c, locales.SubSectionOutbounds(), fmt.Sprintf(locales.CommonCountItems2(), count), func() {
		kit.ToolbarGroup(c, func() {
			kit.IconButton(c, kit.SymClipboardPaste, locales.SubImportFromClipboard(), kit.IconButtonOptions{IconSize: 17}).
				OnClick(func() { s.importClipboard(c.ReadClipboard()) })
			s.regionAt = kit.IconButton(c, kit.SymGlobe, locales.SubAutoCreateByRegion(), kit.IconButtonOptions{IconSize: 17, Active: s.regionGroups.Open})
			if s.regionAt.Clicked() {
				if len(regionSummaries(doc)) == 0 {
					s.w.env.Toast(locales.SubNoRegionNodes())
				} else {
					s.regionGroups = kit.ConfirmState{Open: true}
				}
			}
		})
	})
}

// grid is the cards of the manual outbounds, reordered by dragging, then
// "+ Add outbound", opening the type picker as the heading's "Add
// outbound" does.
func (s *outboundsSection) grid(c *ui.Context, doc *model.Doc, items []model.TopLevelItem) {
	s.cards(c, doc, "outbounds-other", items, func() {
		s.add.Card(addManual, kit.AddCardHeight(c.Key("add-outbound"), locales.SubAddOutbound(), cardHeight))
	})
}

// pluginGrid is the cards of the outbounds a plugin keeps, reordered by
// dragging among themselves; the plugin adds them, so there is no add card.
func (s *outboundsSection) pluginGrid(c *ui.Context, doc *model.Doc, kept pluginItems) {
	s.cards(c, doc, "outbounds-plugin-"+kept.plugin.ID(), kept.items, nil)
}

// cards is a grid of outbounds' cards under key, reordered by dragging
// within it, ending in tail when not nil.
func (s *outboundsSection) cards(c *ui.Context, doc *model.Doc, key string, items []model.TopLevelItem, tail func()) {
	keys := make([]string, len(items))
	for i, item := range items {
		keys[i] = item.Key()
	}
	regions := s.w.infoOf(doc).matcher
	reorderGrid(c, key, keys, s.w.reorderTopLevel, func(i int) { s.card(c, doc, regions, items[i].Outbound) }, tail)
}

// overlays are the type picker of "Add outbound", the confirmations of
// "Auto-create by region" and of a card's Delete, at their
// buttons when the list built them in this pass, the member sheet and
// the editor.
func (s *outboundsSection) overlays(c *ui.Context, doc *model.Doc) {
	if anchor, _, ok := s.add.At(); ok {
		groups := []pickerGroup{
			{label: locales.SubGroups(), items: []pickerItem{{id: model.ModeManual, label: locales.CommonGroup(), search: locales.SubGroupSearchKeywords(), icon: kit.SymLayers3}}},
		}
		{
			groups = append(groups, pickerGroup{label: locales.SubBasic(), items: []pickerItem{{id: "direct", label: "Direct", search: locales.SubDirectSearchKeywords(), icon: kit.SymLayers3}}})
			var nodes []pickerItem
			for _, t := range manualNodeTypes() {
				nodes = append(nodes, pickerItem{id: t, label: outboundAddLabel(t), search: t + " " + typeLabel(t), icon: kit.SymServer})
			}
			groups = append(groups, pickerGroup{label: locales.CommonNodes(), items: nodes})
		}
		if t := typePicker(c, anchor, &s.add, locales.SubSearchOutboundTypes(), 248, groups); t != "" {
			s.editor.openAdd(t)
		}
	}
	if s.regionGroups.Open && s.regionAt.Valid() {
		s.regionConfirm(c, doc)
	}
	if at, ok := s.remove.anchor(); ok {
		id, title := s.remove.id, s.remove.title
		kit.ConfirmPopover(c, at, &s.remove.state, kit.ConfirmOptions{
			Title: locales.SubDeleteOutboundTitle(), Message: locales.SubOutboundRemoveMsg(title), Confirm: locales.CommonDelete(), Danger: true,
			Run: func(done func(error)) {
				done(s.w.store.Update(func(d *model.Doc) { removeOutbound(d, id) }))
			},
		})
	}
	s.sheet.view(c)
	s.editor.view(c)
}

// regionSummaries are the regions "Auto-create by region" would make a group of,
// each with its count of nodes.
func regionSummaries(doc *model.Doc) []string {
	var regions []string
	for _, g := range model.GroupByRegion(doc, model.FilterNodes(doc), false) {
		if g.Region.ID != "" {
			regions = append(regions, fmt.Sprintf("%s %d", model.RegionGroupName(g.Region), len(g.Nodes)))
		}
	}
	return regions
}

// regionConfirm confirms "Auto-create by region": a URLTest group per
// region that has nodes, filtered by that region, and a Selector "Node
// selection" holding them
// (model.AddRegionGroups), listing them.
func (s *outboundsSection) regionConfirm(c *ui.Context, doc *model.Doc) {
	regions := regionSummaries(doc)
	kit.ConfirmPopover(c, s.regionAt, &s.regionGroups, kit.ConfirmOptions{
		Title: locales.SubRegionGroupsTitle(),
		Message: fmt.Sprintf(locales.SubRegionGroupsMsg(),
			len(regions), strings.Join(regions, locales.CommonListSep())),
		Confirm: locales.RoutesCreate(),
		Run: func(done func(error)) {
			created := 0
			err := s.w.store.Update(func(d *model.Doc) { created = len(model.AddRegionGroups(d)) })
			done(err)
			if err == nil && created > 0 {
				s.w.env.Toast(fmt.Sprintf(locales.SubGroupsCreated(), created))
			}
		},
	})
}

// importClipboard adds the outbounds of share links on the clipboard:
// one opens in the editor to confirm, several are added at once.
func (s *outboundsSection) importClipboard(text string) {
	if strings.TrimSpace(text) == "" {
		s.w.env.Toast(locales.SubNoClipboardLinks())
		return
	}
	result := subscription.ParseSubscription(text)
	if len(result.Nodes) == 0 {
		s.w.env.Toast(locales.SubNoSupportedLinks())
		return
	}
	imported := importedOutbounds(s.w.store.Doc(), result.Nodes)
	if len(imported) == 1 {
		s.editor.openDraft(imported[0])
		s.w.env.Toast(locales.SubLinkRecognized())
		return
	}
	if err := s.w.store.Update(func(doc *model.Doc) { doc.Outbounds = append(doc.Outbounds, imported...) }); err != nil {
		s.w.env.Toast(err.Error())
		return
	}
	msg := fmt.Sprintf(locales.SubOutboundsImported(), len(imported))
	if result.Skipped > 0 {
		msg += fmt.Sprintf(locales.SubSkippedCount(), result.Skipped)
	}
	s.w.env.Toast(msg)
}

// copyLink puts an outbound's share link on the clipboard.
func (s *outboundsSection) copyLink(c *ui.Context, o *model.Outbound) {
	link, ok := subscription.FormatOutboundLink(o.Type, o.Tag, o.Fields)
	if !ok {
		s.w.env.Toast(locales.SubOutboundMissingLinkFields())
		return
	}
	c.WriteClipboard(link)
	s.w.env.Toast(locales.CommonShareLinkCopied())
}

// card is a manual outbound's card, opening its editor, titled by its
// name with its type at the end: a proxy's flag (or initial) and name
// over its address, region and last latency, which a click tests again;
// direct and block over how many routes use them. Its menu, the more button's
// and the context menu, tests a proxy, copies its share link and deletes
// it after a confirmation at the more button (heroCard).
func (s *outboundsSection) card(c *ui.Context, doc *model.Doc, regions *model.RegionMatcher, o *model.Outbound) {
	id := o.ID
	invalid := model.HasInvalidOutboundReferences(doc, o, s.w.store.NetworkConfigs())
	title := o.Tag
	if title == "" {
		title = typeLabel(o.Type)
	}
	opts := s.cardOptions(c, o, title)
	if o.Type == "direct" || o.Type == "block" {
		initial := locales.SubDirectInitial()
		if o.Type == "block" {
			initial = locales.SubRejectInitial()
		}
		uses := model.OutboundUseCount(doc, id)
		opts.Header = func() { cardTitle(c, func() { kit.HeroInitial(c, initial) }, title, invalid) }
		opts.HeaderEnd = func() { kit.HeroTags(c, len(o.Chain) > 0, strings.ToUpper(o.Type)) }
		opts.Main = func() { cardDetail(c, !o.Enabled, fmt.Sprintf(locales.SubUsedInPlaces(), uses)) }
	} else {
		region, found := regions.RegionOf(o.Tag)
		server, port := jsv.StringOr(o.Fields["server"], ""), jsv.StringOr(o.Fields["server_port"], "")
		if o.Type == "burrow" {
			server, port = jsv.StringOr(o.Fields["signal_address"], ""), ""
		}
		testable := server != "" && o.Type != "burrow"
		address := server
		if address == "" {
			address = "—"
		} else if port != "" {
			address = net.JoinHostPort(server, port)
		}
		place := ""
		if name := model.RegionName(region); found && name != "" {
			place = name
		}
		flag := ""
		if found {
			flag = region.Flag
		}
		name := nodeview.BesideFlag(flag, title)
		lead := func() {
			if flag != "" {
				ui.Text(c, flag).FontSize(16).SingleLine().Shrink(0)
			} else {
				kit.HeroInitial(c, nodeview.GroupInitial(title))
			}
		}
		opts.Header = func() { cardTitle(c, lead, name, invalid) }
		opts.HeaderEnd = func() { kit.HeroTags(c, len(o.Chain) > 0, nodeview.ProtocolTag(o.Type)) }
		opts.Main = func() {
			cardMono(c, !o.Enabled, address)
			if place != "" {
				cardDetail(c, !o.Enabled, "· "+place)
			}
			if testable {
				ui.Spacer(c)
				s.latencyButton(c, id, title)
			}
		}
		s.pluginCard(c, o, title, &opts, testable)
	}
	s.heroCard(c, o, title, opts)
}

// pluginCard makes opts the card of an outbound a plugin built into the
// app keeps: it shows what the plugin says of it, grayed once expired,
// and opens in the plugin's window rather than the editor.
func (s *outboundsSection) pluginCard(c *ui.Context, o *model.Outbound, title string, opts *kit.HeroCardOptions, testable bool) {
	p, ref, ok := plugin.Of(o)
	if !ok {
		return
	}
	opener, ok := s.w.env.Shell.(env.PluginOpener)
	if !ok {
		return
	}
	info, ok := p.Outbound(o)
	if !ok {
		return // the plugin does not keep it (another install's): an outbound as any other
	}
	id, name := o.ID, p.Name()
	muted := !o.Enabled || info.Expired
	opts.Muted = opts.Muted || info.Expired
	opts.Label = locales.SubEditInPlugin(name)
	opts.OnOpen = func() { go opener.OpenPlugin(p.ID(), ref) }
	opts.Menu = append(opts.Menu, kit.EntityMenuItem{Label: locales.SubEditInPlugin(name), Icon: kit.SymExternalLink, Run: func(ui.Element) {
		go opener.OpenPlugin(p.ID(), ref)
	}})
	if info.Detail == "" && !info.Expired {
		return
	}
	opts.Main = func() {
		detail := info.Detail
		if info.Expired {
			detail = strings.TrimSuffix(locales.SubPluginExpired()+" · "+detail, " · ")
		}
		cardDetail(c, muted, detail)
		if testable && !info.Expired {
			ui.Spacer(c)
			s.latencyButton(c, id, title)
		}
	}
}

// cardOptions are what the cards of outbound o share: they open its
// editor, turn it on or off, keep the more button shown while its Delete
// confirms, and list the more menu in their context menu too.
func (s *outboundsSection) cardOptions(c *ui.Context, o *model.Outbound, title string) kit.HeroCardOptions {
	id := o.ID
	return kit.HeroCardOptions{
		Label:           locales.CommonEditTitle(title),
		Muted:           !o.Enabled,
		Enabled:         o.Enabled,
		OnEnabledChange: func(enabled bool) { s.setEnabled(id, enabled) },
		OnOpen:          func() { s.editor.openEdit(s.w.store.Doc(), id) },
		KeepMore:        s.remove.showing(id),
		ContextMenu:     true,
	}
}

// heroCard is outbound o's card, its menu ending in "Copy link", when o
// has a share link, and Delete, confirmed at the more button.
func (s *outboundsSection) heroCard(c *ui.Context, o *model.Outbound, title string, opts kit.HeroCardOptions) {
	id := o.ID
	opts.Menu = append(opts.Menu, s.w.browserItems(o)...)
	if _, ok := subscription.FormatOutboundLink(o.Type, o.Tag, o.Fields); ok {
		opts.Menu = append(opts.Menu, kit.EntityMenuItem{Label: locales.SettingsCopyLink(), Icon: kit.SymCopy, Run: func(ui.Element) { s.copyLink(c, o) }})
	}
	opts.Menu = append(opts.Menu, kit.EntityMenuItem{Label: locales.CommonDelete(), Icon: kit.SymTrash2, Danger: true, Run: func(ui.Element) {
		s.remove.start(id, "")
	}})
	opts.StrongHeader, opts.MinHeight = true, cardHeight
	s.remove.track(id, title, kit.HeroCard(c, id, opts))
}

// latencyButton is a proxy card's latency, testing outbound id again
// as clicked, "Test" before its first test; it takes the click from the
// card around it and shows the turning spinner (nodeview.TestingMark)
// while a test runs.
func (s *outboundsSection) latencyButton(c *ui.Context, id, title string) {
	k := kit.T(c)
	running := s.w.store.Testing(id)
	result := s.w.store.Latency[id]
	text, fg, bg, ok := nodeview.LatencyTag(k, result)
	if running {
		// The card takes no click on the spinner.
		ui.Row(c).Height(19).AlignItems(ui.Center).Shrink(0).Children(func() {
			nodeview.TestingMark(c)
			kit.BusyCover(c, locales.SubTestLatencyTitle(title))
		})
		return
	}
	if !ok {
		if heroLink(c, locales.CommonTestLatency(), locales.SubTestLatencyTitle(title), false).Clicked() {
			s.w.measureLatency([]string{id})
		}
		return
	}
	b := ui.ButtonBase(c).Height(19).Radius(6).AlignItems(ui.Center).Shrink(0).Label(locales.SubTestLatencyTitle(title)).
		Transition(kit.HoverMotion)
	if b.Pressed() {
		b.Opacity(0.6)
	}
	b.Children(func() { kit.HeroLatency(c, text, fg, bg) })
	kit.Hint(c, b, nodeview.LatencyHint(result))
	if b.Clicked() {
		s.w.measureLatency([]string{id})
	}
}

// setEnabled turns outbound id on or off.
func (s *outboundsSection) setEnabled(id string, enabled bool) {
	s.w.update(func(d *model.Doc) {
		for _, x := range d.Outbounds {
			if x.ID == id {
				x.Enabled = enabled
			}
		}
	})
}
