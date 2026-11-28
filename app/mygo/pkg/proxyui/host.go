package proxyui

import (
	"context"

	"github.com/egoist/mygo/ui"
	"github.com/getkiko/kiko/app/mygo/internal/api"
	"github.com/getkiko/kiko/app/mygo/internal/forms"
	"github.com/getkiko/kiko/app/mygo/internal/kit"
	"github.com/getkiko/kiko/app/mygo/internal/model"
)

// Doc is the library the editor shows and changes: its Outbounds (the
// nodes added by hand and those subscriptions brought, SubID naming the
// subscription), its Subscriptions and OutboundOrder, the order of the
// cards. A Doc made by NewDoc holds nothing else.
type Doc = model.Doc

// Outbound is a node: its type, its tag, its schema fields (TLS settings
// flat as "tls.*" keys) and, for a subscription's node, SubID.
type Outbound = model.Outbound

// Subscription is a subscription: its URL, User-Agent, name prefix, the
// body and traffic of its last fetch and when it was updated.
type Subscription = model.Subscription

// Item is an entry of the outbounds list: a subscription with its nodes,
// or an outbound added by hand.
type Item = model.TopLevelItem

// FetchResult is what Host.Fetch brings back: the status, the body and
// the Subscription-Userinfo header (traffic and expiry), "" without one.
type FetchResult = api.FetchResult

// LatencyResult is a latency test's result.
type LatencyResult = api.LatencyResult

// MenuItem is an action of a card's more menu.
type MenuItem = kit.EntityMenuItem

// CardOptions are what an outbound card is built from (Options.Card).
type CardOptions = kit.HeroCardOptions

// ChainOptions name the ends of a chain ChainEditor edits and limit its
// hops.
type ChainOptions = forms.ChainOptions

// Host is what the editor needs of the app showing it. Its methods are
// called on the UI thread, but Fetch, which runs in Go's work.
type Host interface {
	// Doc is the library as it is now. The editor does not change it:
	// it changes copies through Update.
	Doc() *Doc
	// Update changes the library: fn changes a copy of Doc, which the
	// host checks (Apply), keeps and saves; an error keeps the library
	// as it was and is shown as a toast.
	Update(fn func(doc *Doc)) error
	// Fetch downloads url with headers, as a subscription's fetch does:
	// the status, the body and the Subscription-Userinfo header. It is
	// called off the UI thread, in Go's work, and stops as ctx ends.
	Fetch(ctx context.Context, url string, headers map[string]string) (FetchResult, error)
	// Go runs work on a goroutine, then done on the UI thread.
	Go(work func(ctx context.Context), done func())
	// Toast tells msg briefly; msg is never empty.
	Toast(msg string)
}

// EditTracker is a Host told that an editor opens and closes, as Kiko
// holds its saves back while one is open. A Host need not be one.
type EditTracker interface {
	BeginEdit()
	EndEdit()
}

// networkHost is a Host keeping a shared library of network and TLS
// configs the outbounds reference (Kiko's store). Without one, outbounds
// reference none.
type networkHost interface {
	NetworkConfigs() []*model.NetworkConfig
}

// Latency is where the cards and the editor read and start latency
// tests.
type Latency interface {
	// Result is the last result of outbound id.
	Result(id string) (LatencyResult, bool)
	// Testing reports whether outbound id is being tested.
	Testing(id string) bool
	// Test tests the outbounds ids.
	Test(ids []string)
	// SubscriptionTesting reports whether the nodes of subscription id
	// are being tested as one batch.
	SubscriptionTesting(id string) bool
	// TestSubscription tests nodes, the nodes of subscription id, as one
	// batch.
	TestSubscription(id string, nodes []string)
}

// Options choose what the editor shows. The zero Options show all of it
// as Kiko's Components page does, but latency.
type Options struct {
	// Columns is how many columns the cards take; by the window's width
	// when 0 (one to four, at 640, 900 and 1200 DIPs).
	Columns int
	// Types are the outbound types the library takes, as sing-box names
	// them ("vless", "hysteria2"): the add menu offers only these, and
	// imports and subscriptions keep only these, counting the others as
	// skipped. All when nil.
	Types []string
	// NoChains leaves out the proxy chains of outbounds and
	// subscriptions: their editors and the cards' chain tags.
	NoChains bool
	// NoLatency leaves out the latency tests, as a nil Latency does.
	NoLatency bool
	// NoRegions leaves out the region of a node's name (its flag and
	// name on its card), the card showing the name's initial.
	NoRegions bool
	// NoEnable leaves out turning outbounds and subscriptions on and
	// off: they stay as they are, on when added.
	NoEnable bool
	// InlineTLS edits an outbound's TLS settings as its own fields, and
	// leaves out its dialer fields and its references to DNS servers and
	// other outbounds (forms.Context.InlineTLS).
	InlineTLS bool
	// OnePlatform shows only the fields of the library's platform
	// (Doc.Platform), with the others: no section of fields other
	// platforms take (forms.PlatformFields).
	OnePlatform bool
	// Latency runs and shows the latency tests.
	Latency Latency
	// MoreMenu adds actions to an outbound card's more menu, before
	// "Copy link" and Delete.
	MoreMenu func(o *Outbound) []MenuItem

	// The rest is for Kiko's Components page, which shows more than the
	// cards and editors.

	// Card, when set, changes an outbound's card before it is built, as
	// for an outbound a plugin keeps; latency builds its latency test,
	// nil for an outbound without one.
	Card func(c *ui.Context, o *Outbound, card *CardOptions, latency func())
	// AddGroup, when set, puts a policy group first in the add menu,
	// which calls it.
	AddGroup func()
	// OnNodes, when set, makes a subscription card's node count a link
	// calling it with the subscription's id. NodeHits counts, by
	// subscription id, the nodes matching a search, which the link then
	// tells; FocusNodes, called with each card's id, returns true once
	// for the card whose link takes the keyboard focus.
	OnNodes    func(id string)
	NodeHits   map[string]int
	FocusNodes func(id string) bool
}

// latency is the latency source shown, nil for none.
func (o *Options) latency() Latency {
	if o.NoLatency {
		return nil
	}
	return o.Latency
}

// allows reports whether the library takes outbounds of typ.
func (o *Options) allows(typ string) bool {
	if o.Types == nil {
		return true
	}
	for _, t := range o.Types {
		if t == typ {
			return true
		}
	}
	return false
}

// allowsFunc is allows, nil when every type is.
func (o *Options) allowsFunc() func(string) bool {
	if o.Types == nil {
		return nil
	}
	types := append([]string(nil), o.Types...)
	return func(typ string) bool {
		for _, t := range types {
			if t == typ {
				return true
			}
		}
		return false
	}
}

// Insets are the room, in DIPs, at the edges of the app's window that the
// editor's dialogs and popovers keep clear of (SetInsets).
type Insets = kit.Insets

// SetInsets keeps in clear at the edges of the app's window, as a title
// bar the app draws on top and a sidebar on the left: the editor's dialogs
// center in the rest of the window, 16 DIPs inside it, and its popovers
// (menus, pickers, the chain editor's "+ Add") keep their height to it.
// It holds for every dialog of Kiko's kit, until called again; none by
// default. Call it on the UI thread, as before the first frame.
func SetInsets(in Insets) { kit.SetInsets(in) }

// PopoversShown is how many popovers of the editor and the chain editor
// (menus, pickers, delete confirmations, the chain's "+ Add") have been
// built open so far, counting each build. A press outside such a popover
// closes it and goes on to what is under the pointer: a host whose own
// dialog holds the editor sees whether one was open between two of its
// builds, and then keeps that press, and its release, from closing the
// dialog too.
func PopoversShown() int { return kit.PopoversShown() }
