package subscriptions

import (
	"context"

	"github.com/getkiko/kiko/app/mygo/internal/api"
	"github.com/getkiko/kiko/app/mygo/internal/model"
	"github.com/getkiko/kiko/app/mygo/pkg/proxyui"
)

// proxyHost is the page's store and environment as proxyui's Host: the
// editors' changes go through Store.Update, which moves inline TLS into
// the shared library, holding the saves back while an editor is open.
type proxyHost struct{ w *Workspace }

// host is the page as proxyui's Host.
func (w *Workspace) host() proxyHost { return proxyHost{w} }

func (h proxyHost) Doc() *model.Doc                        { return h.w.store.Doc() }
func (h proxyHost) Update(fn func(doc *model.Doc)) error   { return h.w.store.Update(fn) }
func (h proxyHost) Toast(msg string)                       { h.w.env.Toast(msg) }
func (h proxyHost) BeginEdit()                             { h.w.store.BeginEdit() }
func (h proxyHost) EndEdit()                               { h.w.store.EndEdit() }
func (h proxyHost) NetworkConfigs() []*model.NetworkConfig { return h.w.store.NetworkConfigs() }

func (h proxyHost) Fetch(ctx context.Context, url string, headers map[string]string) (api.FetchResult, error) {
	return h.w.env.API.Fetch(ctx, url, headers)
}

func (h proxyHost) Go(work func(ctx context.Context), done func()) {
	h.w.env.Run(func(ctx context.Context) error {
		work(ctx)
		return nil
	}, func(error) { done() })
}

// proxyLatency is the store's latency tests as proxyui's Latency; a
// subscription's nodes are tested as the batch subBatch.
type proxyLatency struct{ w *Workspace }

func (l proxyLatency) Result(id string) (api.LatencyResult, bool) {
	r, ok := l.w.store.Latency[id]
	return r, ok
}

func (l proxyLatency) Testing(id string) bool { return l.w.store.Testing(id) }
func (l proxyLatency) Test(ids []string)      { l.w.measureLatency(ids) }
func (l proxyLatency) SubscriptionTesting(id string) bool {
	return l.w.store.BatchTesting(subBatch(id))
}
func (l proxyLatency) TestSubscription(id string, nodes []string) {
	l.w.measureBatch(subBatch(id), nodes)
}

// proxyOptions are the page's proxyui options: the latency tests, the
// browser items, the plugins' cards, groups in the add menu (opening the
// group editor) and the subscriptions' node counts opening the nodes
// sheet, telling the matches of the search.
func (w *Workspace) proxyOptions() proxyui.Options {
	if w.popts.Latency == nil {
		w.popts = proxyui.Options{
			Latency:  proxyLatency{w},
			MoreMenu: w.browserItems,
			Card:     w.pluginCard,
			AddGroup: func() { w.outbounds.editor.openAdd(model.ModeManual) },
			OnNodes:  func(id string) { w.subs.nodes.show(id, w.query) },
			FocusNodes: func(id string) bool {
				n := &w.subs.nodes
				if n.sheet.Refocus && n.id == id {
					n.sheet.Refocus = false
					return true
				}
				return false
			},
		}
	}
	w.popts.NodeHits = w.rows.subHits
	return w.popts
}
