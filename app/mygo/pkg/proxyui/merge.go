package proxyui

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/getkiko/kiko/app/mygo/locales"

	"github.com/getkiko/kiko/app/mygo/internal/model"
	"github.com/getkiko/kiko/app/mygo/pkg/jsv"
	"github.com/getkiko/kiko/app/mygo/pkg/schema"
	"github.com/getkiko/kiko/app/mygo/pkg/subscription"
)

// How a subscription's fetch merges into the library. Each function
// changes the copy that Host.Update hands it.

// subscriptionHeaders are the request headers of a subscription fetch;
// a subscription's own User-Agent replaces the default one.
var subscriptionHeaders = map[string]string{
	"User-Agent": "clash-verge/v2.5.4",
	"Accept":     "text/plain, application/octet-stream, application/json;q=0.9, */*;q=0.8",
}

// fetcher downloads a subscription (Host.Fetch).
type fetcher interface {
	Fetch(ctx context.Context, url string, headers map[string]string) (FetchResult, error)
}

// fetchOutcome is what a fetch brings back.
type fetchOutcome struct {
	phase   string
	fetched bool
	text    string
	traffic *model.Traffic
	result  subscription.Result
	skipped int
}

// fetchSubscription downloads the subscription at link, userAgent
// replacing the default User-Agent unless empty, and converts it,
// keeping the nodes of the types allowed (Options.allows) and counting
// the others as skipped. The outcome tells the phase that failed, and
// keeps the body and traffic of a download that converted to nothing.
func fetchSubscription(ctx context.Context, client fetcher, link, userAgent string, allows func(string) bool) (fetchOutcome, error) {
	headers := map[string]string{}
	for k, v := range subscriptionHeaders {
		headers[k] = v
	}
	if ua := strings.TrimSpace(userAgent); ua != "" {
		headers["User-Agent"] = ua
	}
	var out fetchOutcome
	res, err := client.Fetch(ctx, link, headers)
	if err == nil && (res.Status < 200 || res.Status >= 300) {
		err = errors.New(res.Body)
		if strings.TrimSpace(res.Body) == "" {
			err = fmt.Errorf("HTTP %d", res.Status)
		}
	}
	if err != nil {
		out.phase = locales.SubPhaseFetch()
		return out, err
	}
	out.fetched, out.text, out.traffic = true, res.Body, (*model.Traffic)(subscription.ParseInfo(res.SubscriptionUserinfo))
	out.phase = locales.SubPhaseConvert()
	conv, err := subscription.Convert(res.Body)
	if err != nil {
		return out, convertError(err)
	}
	parsed, ok := subscription.ParseSingBoxConfig(conv.Config)
	if !ok {
		return out, errors.New(locales.SubErrNoOutbounds())
	}
	parsed, dropped := keepTypes(parsed, allows)
	out.result, out.skipped = parsed, conv.Skipped+dropped
	return out, nil
}

// keepTypes keeps the nodes of result whose type allows takes, all when
// allows is nil, and counts the others.
func keepTypes(result subscription.Result, allows func(string) bool) (subscription.Result, int) {
	if allows == nil {
		return result, 0
	}
	kept := result.Nodes[:0:0]
	for _, node := range result.Nodes {
		if allows(node.Type) {
			kept = append(kept, node)
		}
	}
	dropped := len(result.Nodes) - len(kept)
	result.Nodes = kept
	return result, dropped
}

// refresh fetches subscription id again and saves what it brings, as
// "Update subscription" then Save in its editor would: the body and
// traffic downloaded, the nodes (applyNodes), or the failure in
// LastError. One refresh of a subscription runs at a time
// (Editor.refreshing); a subscription gone or given another link
// meanwhile keeps what it has.
func (e *Editor) refresh(id string) {
	h := e.h
	sub := model.FindSubscription(h.Doc(), id)
	if sub == nil || e.refreshing[id] {
		return
	}
	requested := strings.TrimSpace(sub.URL)
	if requested == "" {
		h.Toast(locales.SubEnterURLFirst())
		return
	}
	if e.refreshing == nil {
		e.refreshing = map[string]bool{}
	}
	e.refreshing[id] = true
	userAgent, allows := sub.UserAgent, e.o.allowsFunc()
	var out fetchOutcome
	var err error
	h.Go(func(ctx context.Context) {
		out, err = fetchSubscription(ctx, h, requested, userAgent, allows)
	}, func() {
		delete(e.refreshing, id)
		if x := model.FindSubscription(h.Doc(), id); x == nil || strings.TrimSpace(x.URL) != requested {
			return
		}
		msg := ""
		saved := e.update(func(d *Doc) {
			x := model.FindSubscription(d, id)
			if x == nil {
				return
			}
			if out.fetched {
				x.Raw, x.Traffic = out.text, out.traffic
			}
			if err != nil {
				x.LastError = locales.SubPhaseFailed(out.phase, err.Error())
				return
			}
			msg = applyNodes(d, id, out.result, out.skipped, nil, time.Now().UnixMilli())
		})
		// A save that failed toasted its error; the nodes it brought are
		// not kept. A failure shows on the card, not in a toast.
		if saved && msg != "" {
			h.Toast(msg)
		}
	})
}

// retagNodes renames a subscription's nodes for a new name prefix: each
// becomes prefix + its name in the subscription, numbered when another
// outbound has the tag (updateNamePrefix).
func retagNodes(doc *model.Doc, subID, prefix string) {
	taken := map[string]bool{}
	for _, o := range doc.Outbounds {
		// A shadow has its exit's name, which is no tag of its own.
		if o.SubID != subID && !model.IsShadow(o) {
			taken[o.Tag] = true
		}
	}
	for _, o := range doc.Outbounds {
		if o.SubID != subID {
			continue
		}
		original := jsv.StringOr(o.Fields["__subscription_name"], o.Tag)
		base := model.UserTag(prefix + original)
		tag := base
		for suffix := 2; taken[tag]; suffix++ {
			tag = fmt.Sprintf("%s %d", base, suffix)
		}
		taken[tag] = true
		o.Tag = tag
		if o.Fields == nil {
			o.Fields = model.Fields{}
		}
		o.Fields["__subscription_name"] = original
	}
}

// setNodesChain applies a subscription's proxy chain to all its nodes;
// an empty chain removes it.
func setNodesChain(doc *model.Doc, subID string, chain []string) {
	for _, o := range doc.Outbounds {
		if o.SubID != subID {
			continue
		}
		delete(o.Fields, "detour")
		if len(chain) == 0 || !model.OutboundTakesChain(o.Type) {
			o.Chain = nil
		} else {
			o.Chain = slices.Clone(chain)
		}
	}
}

// applyNodes merges fetched nodes into a subscription's outbounds and
// reports the outcome. Nodes keep the id,
// enabled state and network configs of the node they update
// (matchNodes), so references to them stay; group members and defaults
// whose node disappeared are removed. patch updates the subscription, which also gets updatedAt
// and loses lastError. Without nodes the document stays as it is.
func applyNodes(doc *model.Doc, subID string, result subscription.Result, conversionSkipped int,
	patch func(*model.Subscription), now int64) string {
	skipped := conversionSkipped + result.Skipped
	if len(result.Nodes) == 0 {
		if skipped > 0 {
			return fmt.Sprintf(locales.SubNoSupportedNodes(), skipped)
		}
		return locales.SubNoNodes()
	}
	sub := model.FindSubscription(doc, subID)
	if sub != nil {
		old := model.SubscriptionNodes(doc, subID)
		prevs := matchNodes(old, result.Nodes)
		taken := map[string]bool{}
		var others []*model.Outbound
		for _, o := range doc.Outbounds {
			if o.SubID != subID {
				if !model.IsShadow(o) {
					taken[o.Tag] = true
				}
				others = append(others, o)
			}
		}
		fresh := make([]*model.Outbound, 0, len(result.Nodes))
		kept := map[string]bool{}
		for i, node := range result.Nodes {
			prev := prevs[i]
			tag := model.UserTag(sub.NamePrefix + node.Name)
			if taken[tag] {
				suffix := 2
				for taken[fmt.Sprintf("%s %d", tag, suffix)] {
					suffix++
				}
				tag = fmt.Sprintf("%s %d", tag, suffix)
			}
			taken[tag] = true
			fields := schema.DefaultFields(schema.OutboundSchema[node.Type])
			for k, v := range node.Fields {
				fields[k] = v
			}
			fields["__key"] = node.Key
			fields["__subscription_name"] = node.Name
			o := &model.Outbound{Entity: model.Entity{ID: model.NewID("out"), Tag: tag, Enabled: true},
				Kind: "outbound", Type: node.Type, SubID: subID, Fields: fields}
			if len(sub.Chain) > 0 && model.OutboundTakesChain(node.Type) {
				o.Chain = slices.Clone(sub.Chain)
			}
			if prev != nil {
				o.ID, o.Enabled, o.NetworkConfigRefs = prev.ID, prev.Enabled, prev.NetworkConfigRefs
			}
			kept[o.ID] = true
			fresh = append(fresh, o)
		}
		var removed []string
		for _, o := range old {
			if !kept[o.ID] {
				removed = append(removed, o.ID)
			}
		}
		doc.Outbounds = append(others, fresh...)
		model.PruneOutboundMembers(doc, removed...)
		if patch != nil {
			patch(sub)
		}
		sub.UpdatedAt, sub.LastError = now, ""
	}
	msg := fmt.Sprintf(locales.SubParsedNodes(), len(result.Nodes))
	if skipped > 0 {
		msg += fmt.Sprintf(locales.SubSkippedUnsupported(), skipped)
	}
	return msg
}

// matchNodes pairs each fetched node with the stored node it updates, or
// nil for a new one. A stored node is used once: by the first fetched
// node with its key, else, when the key changed (a rotated password, a
// new port), by a fetched node of the same type and name. Each stored
// node keeps one identity, so duplicate keys in a fetch do not share an
// id.
func matchNodes(old []*model.Outbound, nodes []subscription.Node) []*model.Outbound {
	prevs := make([]*model.Outbound, len(nodes))
	claimed := map[*model.Outbound]bool{}
	byKey := map[string][]*model.Outbound{}
	for _, o := range old {
		key := jsv.StringOr(o.Fields["__key"], "")
		byKey[key] = append(byKey[key], o)
	}
	for i, node := range nodes {
		for _, o := range byKey[node.Key] {
			if !claimed[o] {
				prevs[i], claimed[o] = o, true
				break
			}
		}
	}
	for i, node := range nodes {
		if prevs[i] != nil {
			continue
		}
		for _, o := range old {
			if !claimed[o] && o.Type == node.Type && jsv.StringOr(o.Fields["__subscription_name"], "") == node.Name {
				prevs[i], claimed[o] = o, true
				break
			}
		}
	}
	return prevs
}

// importedOutbounds turns share links read from the clipboard into
// outbounds with tags unique among the document's
// (importFromClipboard).
func importedOutbounds(doc *model.Doc, nodes []subscription.Node) []*model.Outbound {
	var taken []string
	for _, o := range doc.Outbounds {
		if !model.IsShadow(o) {
			taken = append(taken, o.Tag)
		}
	}
	out := make([]*model.Outbound, 0, len(nodes))
	for _, node := range nodes {
		base := node.Name
		if base == "" {
			base = node.Type
		}
		tag := model.UniqueTag(base, taken)
		taken = append(taken, tag)
		o := model.MakeOutbound(node.Type, tag)
		for k, v := range node.Fields {
			o.Fields[k] = v
		}
		out = append(out, o)
	}
	return out
}

// convertError says an error of subscription.Convert in the app's
// language.
func convertError(err error) error {
	switch {
	case errors.Is(err, subscription.ErrEmptyBody):
		return errors.New(locales.SubErrEmptyBody())
	case errors.Is(err, subscription.ErrNoNodes):
		return errors.New(locales.SubErrNoNodes())
	case errors.Is(err, subscription.ErrNoOutbounds):
		return errors.New(locales.SubErrConvert())
	}
	return err
}
