package proxyui

import (
	"fmt"
	"net"
	"slices"
	"strings"

	"github.com/getkiko/kiko/app/mygo/locales"

	"github.com/egoist/mygo/ui"
	"github.com/getkiko/kiko/app/mygo/internal/kit"
	"github.com/getkiko/kiko/app/mygo/internal/model"
	"github.com/getkiko/kiko/app/mygo/internal/nodeview"
	"github.com/getkiko/kiko/app/mygo/pkg/jsv"
	"github.com/getkiko/kiko/app/mygo/pkg/subscription"
)

// builtinTypes are the outbound types that are not nodes, besides the
// groups.
var builtinTypes = []string{"direct", "block"}

// manualNodeTypes are the node types the add menu offers: all but the
// built-in, group and WireGuard outbounds (an endpoint since sing-box
// 1.13).
func manualNodeTypes() []string {
	var out []string
	for _, t := range model.OutboundTypes {
		if !slices.Contains(builtinTypes, t) && !slices.Contains(model.GroupTypes, t) && t != "wireguard" {
			out = append(out, t)
		}
	}
	return out
}

// outboundAddLabel is a type's name in the add menu: the first word of
// its label.
func outboundAddLabel(t string) string {
	if f := strings.Fields(kit.TypeLabel(t)); len(f) > 0 {
		return f[0]
	}
	return t
}

// addManual is the ＋ card opening the type picker.
const addManual = "manual"

// OutboundGrid builds the cards of the outbounds items under key,
// reordered by dragging within it, then, with add, "+ Add outbound",
// opening the type picker. View builds it with every outbound added by
// hand; Kiko's Components page with its manual outbounds and those each
// plugin keeps.
func (e *Editor) OutboundGrid(c *ui.Context, h Host, o Options, key string, items []Item, add bool) {
	e.use(h, o)
	doc := h.Doc()
	keys := make([]string, len(items))
	for i, item := range items {
		keys[i] = item.Key()
	}
	regions := e.regionMatcher(doc)
	var tail func()
	if add {
		tail = func() {
			e.add.Card(addManual, kit.AddCardHeight(c.Key("add-outbound"), locales.SubAddOutbound(), kit.CardHeight))
		}
	}
	kit.ReorderGrid(c, key, o.Columns, keys, e.reorder, func(i int) { e.card(c, doc, regions, items[i].Outbound) }, tail)
}

// addMenu is the type picker of "Add outbound" at its ＋ card: a policy
// group (Options.AddGroup) and Direct, then the node types, those the
// library takes (Options.Types).
func (e *Editor) addMenu(c *ui.Context) {
	anchor, _, ok := e.add.At()
	if !ok {
		return
	}
	o := &e.o
	var groups []kit.PickerGroup
	if o.AddGroup != nil {
		groups = append(groups, kit.PickerGroup{Label: locales.SubGroups(), Items: []kit.PickerItem{{ID: model.ModeManual, Label: locales.CommonGroup(), Search: locales.SubGroupSearchKeywords(), Icon: kit.SymLayers3}}})
	}
	if o.allows("direct") {
		groups = append(groups, kit.PickerGroup{Label: locales.SubBasic(), Items: []kit.PickerItem{{ID: "direct", Label: "Direct", Search: locales.SubDirectSearchKeywords(), Icon: kit.SymLayers3}}})
	}
	var nodes []kit.PickerItem
	for _, t := range manualNodeTypes() {
		if o.allows(t) {
			nodes = append(nodes, kit.PickerItem{ID: t, Label: outboundAddLabel(t), Search: t + " " + kit.TypeLabel(t), Icon: kit.SymServer})
		}
	}
	groups = append(groups, kit.PickerGroup{Label: locales.CommonNodes(), Items: nodes})
	switch t := kit.TypePicker(c, anchor, &e.add, locales.SubSearchOutboundTypes(), 248, groups); {
	case t == "":
	case t == model.ModeManual && o.AddGroup != nil:
		o.AddGroup()
	default:
		e.out.openAdd(t)
	}
}

// ImportClipboard adds the outbounds of the share links in text, as read
// from the clipboard: one opens in the editor to confirm, several are
// added at once. Links of types the library does not take are skipped.
func (e *Editor) ImportClipboard(h Host, o Options, text string) {
	e.use(h, o)
	if strings.TrimSpace(text) == "" {
		h.Toast(locales.SubNoClipboardLinks())
		return
	}
	result := subscription.ParseSubscription(text)
	result, dropped := keepTypes(result, o.allowsFunc())
	result.Skipped += dropped
	if len(result.Nodes) == 0 {
		h.Toast(locales.SubNoSupportedLinks())
		return
	}
	imported := importedOutbounds(h.Doc(), result.Nodes)
	if len(imported) == 1 {
		e.out.openDraft(imported[0])
		h.Toast(locales.SubLinkRecognized())
		return
	}
	if err := h.Update(func(doc *Doc) { doc.Outbounds = append(doc.Outbounds, imported...) }); err != nil {
		h.Toast(err.Error())
		return
	}
	msg := fmt.Sprintf(locales.SubOutboundsImported(), len(imported))
	if result.Skipped > 0 {
		msg += fmt.Sprintf(locales.SubSkippedCount(), result.Skipped)
	}
	h.Toast(msg)
}

// copyLink puts an outbound's share link on the clipboard.
func (e *Editor) copyLink(c *ui.Context, o *Outbound) {
	link, ok := subscription.FormatOutboundLink(o.Type, o.Tag, o.Fields)
	if !ok {
		e.h.Toast(locales.SubOutboundMissingLinkFields())
		return
	}
	c.WriteClipboard(link)
	e.h.Toast(locales.CommonShareLinkCopied())
}

// card is an outbound's card, opening its editor, titled by its name
// with its type at the end: a proxy's flag (or initial) and name over its
// address, region and last latency, which a click tests again; direct
// and block over how many routes use them. Its menu, the more button's
// and the context menu, turns it on or off, copies its share link and
// deletes it after a confirmation at the more button.
func (e *Editor) card(c *ui.Context, doc *Doc, regions *model.RegionMatcher, ob *Outbound) {
	o := &e.o
	id := ob.ID
	invalid := model.HasInvalidOutboundReferences(doc, ob, e.networkConfigs())
	title := ob.Tag
	if title == "" {
		title = kit.TypeLabel(ob.Type)
	}
	chained := len(ob.Chain) > 0 && !o.NoChains
	opts := kit.HeroCardOptions{
		Label:       locales.CommonEditTitle(title),
		Muted:       !ob.Enabled,
		OnOpen:      func() { e.out.openEdit(e.h.Doc(), id) },
		KeepMore:    e.outRemove.Showing(id),
		ContextMenu: true,
	}
	if !o.NoEnable {
		opts.Enabled = ob.Enabled
		opts.OnEnabledChange = func(enabled bool) { e.setEnabled(id, enabled) }
	}
	if ob.Type == "direct" || ob.Type == "block" {
		initial := locales.SubDirectInitial()
		if ob.Type == "block" {
			initial = locales.SubRejectInitial()
		}
		uses := model.OutboundUseCount(doc, id)
		opts.Header = func() { kit.CardTitle(c, func() { kit.HeroInitial(c, initial) }, title, invalid) }
		opts.HeaderEnd = func() { kit.HeroTags(c, chained, strings.ToUpper(ob.Type)) }
		opts.Main = func() { kit.CardDetail(c, !ob.Enabled, fmt.Sprintf(locales.SubUsedInPlaces(), uses)) }
	} else {
		var region model.Region
		found := false
		if regions != nil {
			region, found = regions.RegionOf(ob.Tag)
		}
		server, port := jsv.StringOr(ob.Fields["server"], ""), jsv.StringOr(ob.Fields["server_port"], "")
		if ob.Type == "burrow" {
			server, port = jsv.StringOr(ob.Fields["signal_address"], ""), ""
		}
		var latency func()
		if server != "" && ob.Type != "burrow" && o.latency() != nil {
			latency = func() { e.latencyButton(c, id, title) }
		}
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
		opts.Header = func() { kit.CardTitle(c, lead, name, invalid) }
		opts.HeaderEnd = func() { kit.HeroTags(c, chained, nodeview.ProtocolTag(ob.Type)) }
		opts.Main = func() {
			kit.CardMono(c, !ob.Enabled, address)
			if place != "" {
				kit.CardDetail(c, !ob.Enabled, "· "+place)
			}
			if latency != nil {
				ui.Spacer(c)
				latency()
			}
		}
		if o.Card != nil {
			o.Card(c, ob, &opts, latency)
		}
	}
	if o.MoreMenu != nil {
		opts.Menu = append(opts.Menu, o.MoreMenu(ob)...)
	}
	if _, ok := subscription.FormatOutboundLink(ob.Type, ob.Tag, ob.Fields); ok {
		opts.Menu = append(opts.Menu, kit.EntityMenuItem{Label: locales.SettingsCopyLink(), Icon: kit.SymCopy, Run: func(ui.Element) { e.copyLink(c, ob) }})
	}
	opts.Menu = append(opts.Menu, kit.EntityMenuItem{Label: locales.CommonDelete(), Icon: kit.SymTrash2, Danger: true, Run: func(ui.Element) {
		e.outRemove.Start(id, "")
	}})
	opts.StrongHeader, opts.MinHeight = true, kit.CardHeight
	e.outRemove.Track(id, title, kit.HeroCard(c, id, opts))
}

// latencyButton is a proxy card's latency, testing outbound id again
// as clicked, "Test" before its first test; it takes the click from the
// card around it and shows the turning spinner (nodeview.TestingMark)
// while a test runs.
func (e *Editor) latencyButton(c *ui.Context, id, title string) {
	k := kit.T(c)
	lat := e.o.latency()
	running := lat.Testing(id)
	result, _ := lat.Result(id)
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
		if kit.HeroLink(c, locales.CommonTestLatency(), locales.SubTestLatencyTitle(title), false).Clicked() {
			lat.Test([]string{id})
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
		lat.Test([]string{id})
	}
}

// setEnabled turns outbound id on or off.
func (e *Editor) setEnabled(id string, enabled bool) {
	e.update(func(d *Doc) {
		for _, x := range d.Outbounds {
			if x.ID == id {
				x.Enabled = enabled
			}
		}
	})
}
