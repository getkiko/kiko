package proxyui

import (
	"github.com/getkiko/kiko/app/mygo/locales"

	"github.com/egoist/mygo/ui"
	"github.com/getkiko/kiko/app/mygo/internal/kit"
	"github.com/getkiko/kiko/app/mygo/internal/model"
)

// Editor shows a library's subscriptions and outbounds as cards, with
// their editors, the add menu and the delete confirmations. Its zero
// value is ready; keep it between frames.
type Editor struct {
	// h and o are the host and options of the last call, which the
	// editors' callbacks use.
	h Host
	o Options

	sub subEditor
	out outEditor
	// refreshing are the subscriptions being fetched again from their
	// cards (refresh).
	refreshing map[string]bool
	// subRemove and outRemove are the confirmations of a card's Delete.
	subRemove, outRemove kit.CardConfirm
	// add is the type picker of "Add outbound", at the ＋ card.
	add kit.MenuAnchor
	// regions is the region matcher of the last library shown.
	regions regionCache
}

// regionCache keeps the region matcher of a library.
type regionCache struct {
	doc     *Doc
	matcher *model.RegionMatcher
}

// use makes h and o those the editor works with until the next call.
func (e *Editor) use(h Host, o Options) {
	e.h, e.o = h, o
	e.sub.e, e.out.e = e, e
}

// View builds the cards: "Subscriptions" over the subscription cards and
// "+ Add subscription", then "Outbounds", with "Import from clipboard",
// over the cards of the outbounds added by hand and "+ Add outbound".
// Build Overlays after it, outside any scrolling.
func (e *Editor) View(c *ui.Context, h Host, o Options) {
	e.use(h, o)
	doc := h.Doc()
	var subs, outs []Item
	for _, item := range model.TopLevelOutboundItems(doc) {
		if item.Subscription != nil {
			subs = append(subs, item)
		} else if item.Outbound != nil && !model.IsHidden(item.Outbound) {
			outs = append(outs, item)
		}
	}
	ui.Column(c.Key("proxyui")).Gap(10).FillWidth().Shrink(0).Children(func() {
		heading(c, locales.SubSectionSubscriptions(), nil)
		e.SubscriptionGrid(c, h, o, subs)
		heading(c, locales.SubSectionOutbounds(), func() {
			kit.IconButton(c, kit.SymClipboardPaste, locales.SubImportFromClipboard(), kit.IconButtonOptions{IconSize: 17}).
				OnClick(func() { e.ImportClipboard(h, o, c.ReadClipboard()) })
		})
		e.OutboundGrid(c, h, o, "outbounds", outs, true)
	})
}

// heading is a section's title with its actions on the right.
func heading(c *ui.Context, title string, actions func()) {
	k := kit.T(c)
	ui.Row(c).MinHeight(36).Gap(8).Margin(6, 0, 0).Shrink(0).Children(func() {
		ui.Text(c, title).FontSize(kit.FontSection).FontWeight(600).TextColor(k.Label).SingleLine()
		ui.Spacer(c)
		if actions != nil {
			ui.Row(c).Gap(6).Children(actions)
		}
	})
}

// Overlays builds what opens over the cards: the editors, the add menu
// and the delete confirmations, at the cards' more buttons when the
// cards were built in this pass.
func (e *Editor) Overlays(c *ui.Context, h Host, o Options) {
	e.use(h, o)
	doc := h.Doc()
	if at, title, ok := e.subRemove.Anchor(); ok && model.FindSubscription(doc, e.subRemove.ID) != nil {
		id := e.subRemove.ID
		kit.ConfirmPopover(c, at, &e.subRemove.State, kit.ConfirmOptions{
			Title: locales.CommonDeleteTitleConfirm(title), Message: subscriptionRemoveMessage(doc, id),
			Confirm: locales.CommonDelete(), Danger: true,
			Run: func(done func(error)) {
				done(h.Update(func(d *Doc) { model.RemoveSubscription(d, id) }))
			},
		})
	}
	e.sub.view(c)
	e.addMenu(c)
	if at, title, ok := e.outRemove.Anchor(); ok {
		id := e.outRemove.ID
		kit.ConfirmPopover(c, at, &e.outRemove.State, kit.ConfirmOptions{
			Title: locales.SubDeleteOutboundTitle(), Message: locales.SubOutboundRemoveMsg(title), Confirm: locales.CommonDelete(), Danger: true,
			Run: func(done func(error)) {
				done(h.Update(func(d *Doc) { model.RemoveOutbound(d, id) }))
			},
		})
	}
	e.out.view(c)
}

// Open reports whether an editor is open, which takes the keyboard (as
// Escape) before what is under it.
func (e *Editor) Open() bool { return e.sub.open || e.out.open }

// Close closes the editors, dropping what they hold unsaved.
func (e *Editor) Close() {
	e.sub.close()
	e.out.close()
}

// AddSubscription opens the editor of a new subscription.
func (e *Editor) AddSubscription(h Host, o Options) {
	e.use(h, o)
	e.sub.openAdd(h.Doc())
}

// OpenSubscription opens the editor of subscription id.
func (e *Editor) OpenSubscription(h Host, o Options, id string) {
	e.use(h, o)
	e.sub.openEdit(h.Doc(), id)
}

// AddOutbound opens the editor of a new outbound of typ. A policy group
// is not one the editor edits.
func (e *Editor) AddOutbound(h Host, o Options, typ string) {
	e.use(h, o)
	e.out.openAdd(typ)
}

// OpenOutbound opens the editor of outbound id, which is not a policy
// group.
func (e *Editor) OpenOutbound(h Host, o Options, id string) {
	e.use(h, o)
	e.out.openEdit(h.Doc(), id)
}

// Refresh fetches subscription id again from its URL and saves what it
// brings: its body and traffic, its nodes, or the failure. One refresh of
// a subscription runs at a time.
func (e *Editor) Refresh(h Host, o Options, id string) {
	e.use(h, o)
	e.refresh(id)
}

// Refreshing reports whether subscription id is being fetched again
// (Refresh).
func (e *Editor) Refreshing(id string) bool { return e.refreshing[id] }

// update changes the library, showing a refusal as a toast; it reports
// whether the change was kept.
func (e *Editor) update(fn func(doc *Doc)) bool {
	if err := e.h.Update(fn); err != nil {
		e.h.Toast(err.Error())
		return false
	}
	return true
}

// beginEdit and endEdit tell an EditTracker host that an editor opens and
// closes.
func (e *Editor) beginEdit() {
	if t, ok := e.h.(EditTracker); ok {
		t.BeginEdit()
	}
}

func (e *Editor) endEdit() {
	if t, ok := e.h.(EditTracker); ok {
		t.EndEdit()
	}
}

// networkConfigs is the host's library of network and TLS configs, nil
// without one or with InlineTLS.
func (e *Editor) networkConfigs() []*model.NetworkConfig {
	if n, ok := e.h.(networkHost); ok && !e.o.InlineTLS {
		return n.NetworkConfigs()
	}
	return nil
}

// regionMatcher is the region matcher of doc, nil with NoRegions.
func (e *Editor) regionMatcher(doc *Doc) *model.RegionMatcher {
	if e.o.NoRegions {
		return nil
	}
	if e.regions.matcher == nil || e.regions.doc != doc {
		e.regions = regionCache{doc: doc, matcher: model.NewRegionMatcher(model.Regions(doc))}
	}
	return e.regions.matcher
}

// reorder moves the outbounds list's item key to target's place, saving
// only when both are still listed and the order changes.
func (e *Editor) reorder(key, target string) {
	keys := model.TopLevelKeys(e.h.Doc())
	if key == target || !contains(keys, key) || !contains(keys, target) {
		return
	}
	e.update(func(d *Doc) { model.ReorderTopLevel(d, key, target) })
}

func contains(list []string, s string) bool {
	for _, x := range list {
		if x == s {
			return true
		}
	}
	return false
}
