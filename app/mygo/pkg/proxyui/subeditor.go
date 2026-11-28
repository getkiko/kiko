package proxyui

import (
	"context"
	"fmt"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/getkiko/kiko/app/mygo/locales"

	"github.com/egoist/mygo/ui"
	"github.com/getkiko/kiko/app/mygo/internal/forms"
	"github.com/getkiko/kiko/app/mygo/internal/kit"
	"github.com/getkiko/kiko/app/mygo/internal/model"
	"github.com/getkiko/kiko/app/mygo/internal/nodeview"
	"github.com/getkiko/kiko/app/mygo/internal/timefmt"
)

// subEditor is the dialog adding or editing a subscription and fetching
// its nodes. It edits a copy: "Update subscription" keeps the fetched
// body, traffic and nodes in the copy too, and only Save writes them to the document; closing drops them.
type subEditor struct {
	e     *Editor
	open  bool
	add   bool // titled "Add subscription", without "Delete subscription"
	draft model.Subscription
	// fetched is the last successful fetch, applied on save; nodes is
	// how many nodes the subscription then has.
	fetched *fetchOutcome
	nodes   int
	// prefix and chain are the document's, to know what saving changes.
	prefix string
	chain  []string

	busy bool
	msg  string
	// msgWarn shows msg as a problem: a failure, or no nodes found.
	msgWarn bool
	request int
	cancel  context.CancelFunc
	remove  kit.ConfirmState
}

func (e *subEditor) openAdd(doc *model.Doc) {
	e.close()
	e.reset()
	e.open, e.add = true, true
	e.draft = model.Subscription{ID: model.NewID("sub"), Tag: fmt.Sprintf(locales.SubDefaultName(), len(doc.Subscriptions)+1), Enabled: true}
	e.chain = nil
	e.e.beginEdit()
}

func (e *subEditor) openEdit(doc *model.Doc, id string) {
	sub := model.FindSubscription(doc, id)
	if sub == nil {
		return
	}
	e.close()
	e.reset()
	e.open, e.add = true, false
	e.draft = model.Clone(*sub)
	e.prefix, e.chain = sub.NamePrefix, slices.Clone(sub.Chain)
	e.e.beginEdit()
}

func (e *subEditor) reset() {
	e.cancelFetch()
	e.msg, e.remove, e.fetched = "", kit.ConfirmState{}, nil
}

// cancelFetch forgets the fetch in flight.
func (e *subEditor) cancelFetch() {
	e.request++
	if e.cancel != nil {
		e.cancel()
		e.cancel = nil
	}
	e.busy = false
}

func (e *subEditor) close() {
	if !e.open {
		return
	}
	e.cancelFetch()
	e.open = false
	e.e.endEdit()
}

// write puts the draft into doc: a new subscription is added, an existing
// one takes the draft's fields, renaming its nodes for a new prefix and
// moving them to a new proxy chain.
func (e *subEditor) write(doc *model.Doc) {
	draft := e.draft
	draft.Tag = strings.TrimSpace(draft.Tag)
	draft.Chain, draft.Detour = slices.Clone(draft.Chain), model.Ref{}
	sub := model.FindSubscription(doc, draft.ID)
	if sub == nil {
		copied := draft
		doc.Subscriptions = append(doc.Subscriptions, &copied)
		sub = &copied
	} else {
		sub.Tag, sub.URL, sub.UserAgent = draft.Tag, draft.URL, draft.UserAgent
		sub.NamePrefix, sub.Chain, sub.Detour = draft.NamePrefix, draft.Chain, model.Ref{}
		sub.Raw, sub.Traffic, sub.UpdatedAt = draft.Raw, draft.Traffic, draft.UpdatedAt
		if draft.NamePrefix != e.prefix {
			retagNodes(doc, sub.ID, draft.NamePrefix)
		}
		if !slices.Equal(draft.Chain, e.chain) {
			setNodesChain(doc, sub.ID, draft.Chain)
		}
	}
	if e.fetched != nil {
		applyNodes(doc, sub.ID, e.fetched.result, e.fetched.skipped, nil, draft.UpdatedAt)
	}
	sub.LastError = draft.LastError
}

// committed records that the document now has the draft.
func (e *subEditor) committed() {
	e.fetched = nil
	e.prefix, e.chain = e.draft.NamePrefix, slices.Clone(e.draft.Chain)
}

func (e *subEditor) save() {
	if e.busy {
		e.e.h.Toast(locales.SubWaitForUpdate())
		return
	}
	if strings.TrimSpace(e.draft.Tag) == "" {
		e.e.h.Toast(locales.SubEnterName())
		return
	}
	if u, err := url.Parse(strings.TrimSpace(e.draft.URL)); err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		e.e.h.Toast(locales.SubEnterValidUrl())
		return
	}
	doc := e.e.h.Doc()
	var owners []string
	for _, o := range model.SubscriptionNodes(doc, e.draft.ID) {
		owners = append(owners, o.ID)
	}
	if issue, ok := model.ChainError(doc, owners, e.draft.Chain); !ok && !e.e.o.NoChains {
		e.e.h.Toast(locales.CommonProxyChainIssue(issue.Message))
		return
	}
	if !e.e.update(e.write) {
		return
	}
	e.committed()
	e.close()
}

// fetch downloads the subscription through the server and converts it,
// saving the draft with the nodes found.
func (e *subEditor) fetch() {
	requested := strings.TrimSpace(e.draft.URL)
	if requested == "" {
		e.msg, e.msgWarn = locales.SubEnterURLFirst(), false
		return
	}
	if strings.TrimSpace(e.draft.Tag) == "" {
		e.msg, e.msgWarn = locales.SubEnterNameFirst(), false
		return
	}
	e.cancelFetch()
	e.request++
	request := e.request
	ctx, cancel := context.WithCancel(context.Background())
	e.cancel = cancel
	e.busy, e.msg, e.msgWarn = true, locales.SubFetching(), false
	userAgent, allows := e.draft.UserAgent, e.e.o.allowsFunc()
	h := e.e.h
	var out fetchOutcome
	var err error
	h.Go(func(context.Context) {
		out, err = fetchSubscription(ctx, h, requested, userAgent, allows)
	}, func() {
		if request != e.request || ctx.Err() != nil {
			return
		}
		e.cancel, e.busy = nil, false
		cancel()
		if strings.TrimSpace(e.draft.URL) != requested {
			if err == nil {
				e.msg, e.msgWarn = locales.SubUrlChanged(), false
			}
			return
		}
		id := e.draft.ID
		if out.fetched {
			e.draft.Raw, e.draft.Traffic = out.text, out.traffic
		}
		if err != nil {
			failure := locales.SubPhaseFailed(out.phase, err.Error())
			e.draft.LastError, e.msg, e.msgWarn = failure, failure, true
			return
		}
		e.fetched = &out
		if len(out.result.Nodes) > 0 {
			e.draft.UpdatedAt, e.draft.LastError = time.Now().UnixMilli(), ""
		}
		// Preview the outcome on a copy of the document; saving applies it.
		work := model.Clone(e.e.h.Doc())
		e.write(work)
		e.msg = applyNodes(work, id, out.result, out.skipped, nil, e.draft.UpdatedAt)
		e.nodes = len(model.SubscriptionNodes(work, id))
		e.msgWarn = len(out.result.Nodes) == 0
	})
}

func (e *subEditor) delete(done func(error)) {
	e.cancelFetch()
	id := e.draft.ID
	if err := e.e.h.Update(func(doc *model.Doc) { model.RemoveSubscription(doc, id) }); err != nil {
		done(err)
		return
	}
	done(nil)
	e.close()
}

func (e *subEditor) view(c *ui.Context) {
	if !e.open {
		return
	}
	k := kit.T(c)
	doc := e.e.h.Doc()
	nodes := model.SubscriptionNodes(doc, e.draft.ID)
	nodeCount := len(nodes)
	if e.fetched != nil {
		nodeCount = e.nodes
	}
	title := locales.SubEditSubscription()
	if e.add {
		title = locales.SubAddSubscription()
	}
	open := true
	kit.Dialog(c, &open, title, 600, func() {
		ui.Grid(c).Columns(2).Gap(12).FillWidth().Shrink(0).Children(func() {
			ui.Column(c).Gap(5).MinWidth(0).Children(func() {
				ui.Row(c).Gap(8).MinWidth(0).Children(func() {
					fieldLabel(c, locales.SubName())
					if t := e.draft.Traffic; t != nil {
						used := nodeview.FormatTraffic(t.Upload + t.Download)
						text := used + " / " + nodeview.FormatTraffic(t.Total)
						if d := nodeview.FormatExpireDate(t.Expire); d != "" {
							text += locales.SubExpiresOn(d)
						}
						ui.Text(c, text).FontSize(kit.FontTable).TextColor(k.Label2).FontFeatures("tnum").SingleLine().
							Ellipsis("…").MinWidth(0)
					}
				})
				kit.Input(c, "tag", &e.draft.Tag, "").Label(locales.SubName())
			})
			ui.Column(c).Gap(5).MinWidth(0).Children(func() {
				fieldLabel(c, locales.SubNamePrefix())
				kit.Input(c, "prefix", &e.draft.NamePrefix, locales.SubNamePrefixPlaceholder()).Label(locales.SubNamePrefix())
			})
		})
		owners := make([]string, len(nodes))
		for i, o := range nodes {
			owners[i] = o.ID
		}
		if !e.e.o.NoChains {
			forms.ChainEditor(c, "chain", doc, &e.draft.Chain, owners, locales.SubEachNode())
		}
		ui.Column(c).Gap(5).Shrink(0).Children(func() {
			fieldLabel(c, locales.SubUrl())
			ui.Row(c).Gap(8).Children(func() {
				ui.Box(c).Grow(1).MinWidth(0).Children(func() {
					kit.Input(c, "url", &e.draft.URL, "https://example.com/sub?token=...").Label(locales.SubUrl())
				})
				label := locales.SubUpdateSubscription()
				if e.busy {
					label = locales.SubUpdating()
				}
				kit.Button(c, label, kit.ButtonOptions{Disabled: e.busy}).OnClick(e.fetch)
			})
			if e.msg != "" {
				color := k.Success
				if e.msgWarn {
					color = k.AccentText
				}
				ui.Text(c, e.msg).FontSize(kit.FontTable).TextColor(color).Wrap().Margin(3, 0, 0)
			}
		})
		ui.Column(c).Gap(5).Shrink(0).Children(func() {
			fieldLabel(c, "User-Agent")
			kit.Input(c, "ua", &e.draft.UserAgent, "clash-verge/v2.5.4").Label("User-Agent")
		})
		ui.Row(c).Gap(12).Padding(12, 0, 0).BorderWidth(1, 0, 0, 0).BorderColor(k.HairlineSoft).Shrink(0).Children(func() {
			ui.Row(c).Gap(6).Grow(1).MinWidth(0).Children(func() {
				kit.Badge(c, fmt.Sprintf(locales.SubNodeCount(), nodeCount), kit.SuccessTone)
				if e.draft.UpdatedAt > 0 {
					ui.Text(c, locales.SubUpdatedAt(timefmt.FormatMilli(e.draft.UpdatedAt, "2006/1/2 15:04:05"))).
						FontSize(kit.FontTable).TextColor(k.Label3).SingleLine()
				}
			})
			if !e.add {
				del := kit.Button(c, locales.SubDeleteSubscription(), kit.ButtonOptions{Variant: kit.Danger, Small: true})
				if del.Clicked() {
					e.remove.Open = true
				}
				kit.ConfirmPopover(c, del, &e.remove, kit.ConfirmOptions{
					Title: locales.SubDeleteTagTitle(e.draft.Tag), Message: fmt.Sprintf(locales.SubDeleteWithNodesMsg(), len(nodes)),
					Confirm: locales.CommonDelete(), Danger: true, Run: e.delete,
				})
			}
		})
	}, func() {
		kit.Button(c, locales.CommonCancel(), kit.ButtonOptions{}).OnClick(e.close)
		kit.Button(c, locales.CommonSave(), kit.ButtonOptions{Variant: kit.Primary}).OnClick(e.save)
	})
	if !open {
		e.close()
	}
}

// fieldLabel is the caption above an editor's own fields.
func fieldLabel(c *ui.Context, text string) ui.Element {
	return ui.Text(c, text).FontSize(kit.FontTable).TextColor(kit.T(c).Label3).SingleLine()
}
