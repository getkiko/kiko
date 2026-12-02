package subscriptions

import (
	"fmt"
	"slices"
	"strings"

	"github.com/getkiko/kiko/app/mygo/locales"

	"github.com/egoist/mygo/ui"
	"github.com/getkiko/kiko/app/mygo/internal/env"
	"github.com/getkiko/kiko/app/mygo/internal/kit"
	"github.com/getkiko/kiko/app/mygo/internal/model"
	"github.com/getkiko/kiko/app/mygo/internal/plugin"
	"github.com/getkiko/kiko/app/mygo/pkg/subscription"
)

// outboundsSection is the Outbounds section: the Selector and URLTest groups'
// cards (grouprow.go) with their member sheet (groupsheet.go) and editor,
// then the manual outbounds' cards, with the add menu and clipboard
// import (package proxyui's); "Test all" is the page toolbar's.
type outboundsSection struct {
	w      *Workspace
	editor outEditor
	// remove is the confirmation of a group card's Delete.
	remove kit.CardConfirm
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
		case o == nil || model.IsHidden(o):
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
				OnClick(func() { s.w.proxy.ImportClipboard(s.w.host(), s.w.proxyOptions(), c.ReadClipboard()) })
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
// "+ Add outbound", opening the type picker (proxyui).
func (s *outboundsSection) grid(c *ui.Context, items []model.TopLevelItem) {
	s.w.proxy.OutboundGrid(c, s.w.host(), s.w.proxyOptions(), "outbounds-other", items, true)
}

// pluginGrid is the cards of the outbounds a plugin keeps, reordered by
// dragging among themselves; the plugin adds them, so there is no add card.
func (s *outboundsSection) pluginGrid(c *ui.Context, kept pluginItems) {
	s.w.proxy.OutboundGrid(c, s.w.host(), s.w.proxyOptions(), "outbounds-plugin-"+kept.plugin.ID(), kept.items, false)
}

// overlays are the confirmations of "Auto-create by region" and of a
// group card's Delete, at their buttons when the list built them in this
// pass, the member sheet and the group editor.
func (s *outboundsSection) overlays(c *ui.Context, doc *model.Doc) {
	if s.regionGroups.Open && s.regionAt.Valid() {
		s.regionConfirm(c, doc)
	}
	if at, title, ok := s.remove.Anchor(); ok {
		id := s.remove.ID
		kit.ConfirmPopover(c, at, &s.remove.State, kit.ConfirmOptions{
			Title: locales.SubDeleteOutboundTitle(), Message: locales.SubOutboundRemoveMsg(title), Confirm: locales.CommonDelete(), Danger: true,
			Run: func(done func(error)) {
				done(s.w.store.Update(func(d *model.Doc) { model.RemoveOutbound(d, id) }))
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

// pluginCard makes card the card of an outbound a plugin built into the
// app keeps (proxyui.Options.Card): it shows what the plugin says of it,
// grayed once expired, and opens in the plugin's window rather than the
// editor; latency builds its latency test, nil without one.
func (w *Workspace) pluginCard(c *ui.Context, o *model.Outbound, opts *kit.HeroCardOptions, latency func()) {
	p, ref, ok := plugin.Of(o)
	if !ok {
		return
	}
	opener, ok := w.env.Shell.(env.PluginOpener)
	if !ok {
		return
	}
	info, ok := p.Outbound(o)
	if !ok {
		return // the plugin does not keep it (another install's): an outbound as any other
	}
	name := p.Name()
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
		kit.CardDetail(c, muted, detail)
		if latency != nil && !info.Expired {
			ui.Spacer(c)
			latency()
		}
	}
}

// cardOptions are what the cards of group o share: they open its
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
		KeepMore:        s.remove.Showing(id),
		ContextMenu:     true,
	}
}

// heroCard is group o's card, its menu ending in "Copy link", when o
// has a share link, and Delete, confirmed at the more button.
func (s *outboundsSection) heroCard(c *ui.Context, o *model.Outbound, title string, opts kit.HeroCardOptions) {
	id := o.ID
	opts.Menu = append(opts.Menu, s.w.browserItems(o)...)
	if _, ok := subscription.FormatOutboundLink(o.Type, o.Tag, o.Fields); ok {
		opts.Menu = append(opts.Menu, kit.EntityMenuItem{Label: locales.SettingsCopyLink(), Icon: kit.SymCopy, Run: func(ui.Element) { s.copyLink(c, o) }})
	}
	opts.Menu = append(opts.Menu, kit.EntityMenuItem{Label: locales.CommonDelete(), Icon: kit.SymTrash2, Danger: true, Run: func(ui.Element) {
		s.remove.Start(id, "")
	}})
	opts.StrongHeader, opts.MinHeight = true, kit.CardHeight
	s.remove.Track(id, title, kit.HeroCard(c, id, opts))
}

// setEnabled turns group id on or off.
func (s *outboundsSection) setEnabled(id string, enabled bool) {
	s.w.update(func(d *model.Doc) {
		for _, x := range d.Outbounds {
			if x.ID == id {
				x.Enabled = enabled
			}
		}
	})
}
