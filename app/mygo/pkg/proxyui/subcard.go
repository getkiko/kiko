package proxyui

import (
	"fmt"
	"time"

	"github.com/getkiko/kiko/app/mygo/locales"

	"github.com/egoist/mygo/ui"
	"github.com/getkiko/kiko/app/mygo/internal/kit"
	"github.com/getkiko/kiko/app/mygo/internal/model"
	"github.com/getkiko/kiko/app/mygo/internal/nodeview"
)

// SubscriptionGrid builds the cards of the subscriptions items,
// reordered by dragging, then "+ Add subscription", opening the editor.
// View builds it with every subscription; Kiko's Components page with
// those matching its search.
func (e *Editor) SubscriptionGrid(c *ui.Context, h Host, o Options, items []Item) {
	e.use(h, o)
	doc := h.Doc()
	keys := make([]string, len(items))
	for i, item := range items {
		keys[i] = item.Key()
	}
	kit.ReorderGrid(c, "subs", o.Columns, keys, e.reorder, func(i int) {
		e.subCard(c, doc, items[i])
	}, func() {
		if kit.AddCard(c.Key("add-subscription"), locales.SubAddSubscription()).Clicked() {
			e.sub.openAdd(doc)
		}
	})
}

// subscriptionRemoveMessage says that subscription id goes with its
// nodes.
func subscriptionRemoveMessage(doc *Doc, id string) string {
	return fmt.Sprintf(locales.SubDeleteWithNodesMsg(), len(model.SubscriptionNodes(doc, id)))
}

// subCard is a subscription's hero card, opening its editor: its state,
// name and node count (with Options.OnNodes a link, "N matches" while
// searching); the traffic used over the total, with a bar of their
// share; the expiry, or when it was updated, or "Fetch failed" with the
// whole failure in a hint, and "Update now". Its menu turns it on or
// off, edits it, tests its nodes, copies its link and deletes it after a
// confirmation at the more button, which Overlays anchors to. The
// context menu lists the same.
func (e *Editor) subCard(c *ui.Context, doc *Doc, item Item) {
	k := kit.T(c)
	o := &e.o
	sub := item.Subscription
	id, title := sub.ID, sub.Tag
	invalid := model.HasInvalidSubscriptionReferences(doc, sub)
	now := c.Now()
	usage := nodeview.UsageOf(sub, now)
	updated := ""
	if sub.UpdatedAt > 0 {
		updated = locales.ModulesUpdatedAgo(kit.Ago(time.UnixMilli(sub.UpdatedAt), now))
	}
	nodeIDs := make([]string, len(item.Nodes))
	for i, n := range item.Nodes {
		nodeIDs[i] = n.ID
	}
	menu := []kit.EntityMenuItem{{Label: locales.SubEditSubscription(), Icon: kit.SymPencil, Run: func(ui.Element) {
		e.sub.openEdit(e.h.Doc(), id)
	}}}
	if lat := o.latency(); lat != nil && len(nodeIDs) > 0 {
		menu = append(menu, kit.EntityMenuItem{Label: locales.CommonTestLatency(), Icon: kit.SymGauge, Disabled: lat.SubscriptionTesting(id),
			Run: func(ui.Element) { lat.TestSubscription(id, nodeIDs) }})
	}
	if url := sub.URL; url != "" {
		menu = append(menu, kit.EntityMenuItem{Label: locales.SubCopySubLink(), Icon: kit.SymCopy, Run: func(ui.Element) {
			c.WriteClipboard(url)
			e.h.Toast(locales.SubSubLinkCopied())
		}})
	}
	menu = append(menu, kit.EntityMenuItem{Label: locales.SubDeleteSubscription(), Icon: kit.SymTrash2, Danger: true, Run: func(ui.Element) {
		e.subRemove.Start(id, "")
	}})
	opts := kit.HeroCardOptions{
		Label: locales.CommonEditTitle(title),
		Muted: !sub.Enabled,
		Header: func() {
			kit.HeroDot(c, sub.Enabled)
			kit.HeroName(c, title)
			if invalid {
				kit.InvalidBadge(c)
			}
		},
		// A chain every node dials through shows as a tag; the more
		// button needs no room kept for it.
		HeaderEnd: func() {
			if len(sub.Chain) > 0 && !o.NoChains {
				kit.HeroTags(c, true, "")
			}
		},
		Main: func() {
			if usage.Used == "" {
				kit.HeroValue(c, "—")
				return
			}
			ui.Column(c).Grow(1).MinWidth(0).Gap(6).AlignItems(ui.Stretch).Children(func() {
				ui.Row(c).Gap(6).MinWidth(0).AlignItems(ui.Baseline).Children(func() {
					kit.HeroValue(c, usage.Used)
					if usage.Total != "" {
						ui.Text(c, "/ "+usage.Total).FontSize(kit.FontBody).FontFeatures("tnum").TextColor(k.Label3).
							SingleLine().Shrink(0)
					}
				})
				if usage.Bar {
					nodeview.UsageBar(c, usage)
				}
			})
		},
		Footer: func() {
			switch {
			case sub.LastError != "":
				failure := ui.Row(c).Gap(4).AlignItems(ui.Center).Shrink(1).MinWidth(0).Label(sub.LastError)
				kit.Hint(c, failure, sub.LastError)
				failure.Children(func() {
					kit.Icon(c, kit.SymTriangleAlert, 12).TextColor(k.Danger).Shrink(0)
					ui.Text(c, locales.SubFetchFailed()).SingleLine().Shrink(0)
				})
			case usage.Expiry != "":
				t := ui.Text(c, usage.Expiry).FontFeatures("tnum").SingleLine().Ellipsis("…").Shrink(1).MinWidth(0)
				if usage.Expired {
					t.TextColor(k.Danger)
				}
				kit.Hint(c, t, updated)
			default:
				ui.Text(c, updated).FontFeatures("tnum").SingleLine().Ellipsis("…").Shrink(1).MinWidth(0)
			}
			ui.Spacer(c)
			if o.OnNodes == nil {
				ui.Text(c, fmt.Sprintf(locales.SubNodeCount(), len(item.Nodes))).FontFeatures("tnum").SingleLine().Shrink(0)
			} else {
				count := fmt.Sprintf(locales.SubNodesCountLink(), len(item.Nodes))
				if hits := o.NodeHits[id]; hits > 0 {
					count = fmt.Sprintf(locales.SubHitsCountLink(), hits)
				}
				nodes := kit.HeroLink(c, count, locales.SubViewNodesOf(title), false)
				if o.FocusNodes != nil && o.FocusNodes(id) {
					nodes.Focus()
				}
				if nodes.Clicked() {
					o.OnNodes(id)
				}
			}
			e.refreshButton(c, sub, 22, 13)
		},
		Menu:        menu,
		KeepMore:    e.subRemove.Showing(id),
		ContextMenu: true,
		OnOpen:      func() { e.sub.openEdit(e.h.Doc(), id) },
	}
	if !o.NoEnable {
		opts.Enabled = sub.Enabled
		opts.OnEnabledChange = func(enabled bool) {
			e.update(func(d *Doc) {
				if x := model.FindSubscription(d, id); x != nil {
					x.Enabled = enabled
				}
			})
		}
	}
	more := kit.HeroCard(c, id, opts)
	e.subRemove.Track(id, title, more)
}

// RefreshButton is "Update now" of subscription sub (Refresh), a
// spinner while it runs, size DIPs wide with an icon of iconSize.
func (e *Editor) RefreshButton(c *ui.Context, h Host, o Options, sub *Subscription, size, iconSize float32) {
	e.use(h, o)
	e.refreshButton(c, sub, size, iconSize)
}

func (e *Editor) refreshButton(c *ui.Context, sub *Subscription, size, iconSize float32) {
	busy := e.refreshing[sub.ID]
	id := sub.ID
	kit.IconButton(c, kit.SymRefreshCw, locales.SubUpdateTag(sub.Tag), kit.IconButtonOptions{Size: size, IconSize: iconSize, Busy: busy, BusyHint: locales.ModulesBadgeUpdating()}).
		OnClick(func() { e.refresh(id) })
}
