package proxyui

import (
	"encoding/json"
	"errors"
	"fmt"

	"github.com/getkiko/kiko/app/mygo/locales"

	"github.com/egoist/mygo/ui"
	"github.com/getkiko/kiko/app/mygo/internal/emit"
	"github.com/getkiko/kiko/app/mygo/internal/forms"
	"github.com/getkiko/kiko/app/mygo/internal/model"
)

// NewDoc returns an empty library for platform, the sing-box platform
// its outbounds run on ("linux", "darwin", ...; "linux" when empty),
// which decides the fields their forms offer and SingBox writes.
func NewDoc(platform string) *Doc {
	if platform == "" {
		platform = model.PlatformLinux
	}
	return &Doc{Version: 1, Platform: platform, Outbounds: []*Outbound{}, Subscriptions: []*Subscription{}}
}

// library is a Doc as Encode writes it: the library's parts alone.
type library struct {
	Version       int             `json:"version"`
	Platform      string          `json:"platform"`
	Outbounds     []*Outbound     `json:"outbounds"`
	Subscriptions []*Subscription `json:"subscriptions"`
	OutboundOrder []string        `json:"outboundOrder,omitempty"`
}

// Encode writes the library of doc as JSON: its platform, outbounds,
// subscriptions and the order of their cards. The rest of a Doc is not
// the library's and is not written.
func Encode(doc *Doc) ([]byte, error) {
	return json.MarshalIndent(library{Version: 1, Platform: doc.Platform, Outbounds: doc.Outbounds,
		Subscriptions: doc.Subscriptions, OutboundOrder: doc.OutboundOrder}, "", "  ")
}

// Decode reads a library Encode wrote.
func Decode(data []byte) (*Doc, error) {
	var lib library
	if err := json.Unmarshal(data, &lib); err != nil {
		return nil, err
	}
	if lib.Version != 1 {
		return nil, fmt.Errorf("proxyui: library version %d, want 1", lib.Version)
	}
	doc := NewDoc(lib.Platform)
	for _, o := range lib.Outbounds {
		if o == nil {
			continue
		}
		if o.Fields == nil {
			o.Fields = model.Fields{}
		}
		if o.Kind == "" {
			o.Kind = "outbound"
		}
		doc.Outbounds = append(doc.Outbounds, o)
	}
	for _, s := range lib.Subscriptions {
		if s != nil {
			doc.Subscriptions = append(doc.Subscriptions, s)
		}
	}
	doc.OutboundOrder = lib.OutboundOrder
	return doc, nil
}

// ErrDependencies is the error of Apply refusing a library whose
// outbounds depend on each other in a cycle or on outbounds that are
// gone; the error says which.
var ErrDependencies = locales.Err("配置引用不完整")

// Apply returns a copy of doc that fn changed, as Host.Update keeps it:
// its platform stays doc's, and a change leaving outbounds depending on
// each other in a cycle, or on outbounds that are gone, is refused with
// an error matching ErrDependencies. doc itself does not change.
func Apply(doc *Doc, fn func(doc *Doc)) (*Doc, error) {
	next := model.Clone(doc)
	fn(next)
	next.Platform = doc.Platform
	if problems := emit.Emit(next, emit.Options{}).DependencyErrors; len(problems) > 0 {
		return nil, fmt.Errorf(locales.StoreErrDependenciesDetail(), ErrDependencies, problems[0])
	}
	return next, nil
}

// ErrNotFound is the error of SingBox for an outbound the library does
// not have, or does not run: turned off, or of a subscription turned off.
var ErrNotFound = errors.New("proxyui: outbound not in the library")

// SingBox returns the sing-box outbound objects of the outbounds ids of
// doc, in the order of ids, as Kiko's configuration writes them, tags
// included (unique among doc's outbounds) and without a detour: the
// caller chains them. An id doc does not run is an error matching
// ErrNotFound.
func SingBox(doc *Doc, ids []string) ([]map[string]any, error) {
	result := emit.Emit(doc, emit.Options{})
	tags := emit.EmittedTags(doc).Outbounds
	byTag := map[string]map[string]any{}
	list, _ := result.Config["outbounds"].([]any)
	for _, item := range list {
		if o, ok := item.(map[string]any); ok {
			if tag, ok := o["tag"].(string); ok {
				byTag[tag] = o
			}
		}
	}
	out := make([]map[string]any, 0, len(ids))
	for _, id := range ids {
		tag, ok := tags[id]
		o := byTag[tag]
		if !ok || o == nil {
			return nil, fmt.Errorf("%w: %s", ErrNotFound, id)
		}
		copied := make(map[string]any, len(o))
		for k, v := range o {
			if k != "detour" {
				copied[k] = v
			}
		}
		out = append(out, copied)
	}
	return out, nil
}

// ChainEditor edits *chain, a proxy chain of doc's outbounds that no
// outbound owns, as a virtual machine's way out, left to right, each item
// dialing through the next: the end, "+ Add" offering the outbounds that
// may stand next to it, a chip for each hop from the last to the first
// (dragged onto another to take its place, removed by its ×), then the
// start, as opts names them; *chain keeps the first hop (next to the
// start) first. A hop at fault is marked and its problem shows below.
// It reports whether the chain changed.
func ChainEditor(c *ui.Context, key any, doc *Doc, chain *[]string, opts ChainOptions) bool {
	return forms.ChainEditorWith(c, key, doc, chain, nil, opts)
}
