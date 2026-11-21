// Package plugin lets features built into the app at compile time run
// beside the console: each plugin has a window of its own, drawn by the
// same ui package in the same process, and may keep outbounds, inbounds
// and route rules of the servers' configurations, which the console then
// shows with what the plugin says of them.
//
// An outbound or an inbound is kept by a plugin when its Fields hold
// FieldPlugin (the plugin's ID) and FieldRef (the plugin's own reference
// of it); a route rule when its Meta holds the same two keys. Neither
// reaches the core's configuration. The user may still edit or delete an
// outbound or an inbound a plugin keeps; the console marks it and offers
// to edit it in the plugin's window, which opens with the reference
// (Plugin.Open). A route rule a plugin keeps (KeptRule) is the plugin's,
// which sets it again as it syncs: the console shows it read-only and
// edits it in the plugin's window.
//
// A plugin registers itself from an init function; the desktop shell
// starts the plugins once the local server serves and stops them as the
// app quits. A build without any plugin shows no trace of them.
package plugin

import (
	"sort"
	"sync"

	"github.com/egoist/mygo/ui"
	"github.com/getkiko/kiko/app/mygo/internal/kit"
	"github.com/getkiko/kiko/app/mygo/internal/model"
)

// Plugin is a feature built into the app.
type Plugin interface {
	// ID names the plugin in what it keeps (FieldPlugin) and in the
	// window's saved position: lower case, stable.
	ID() string
	// Name is the plugin's name, as the menu and the sidebar show it.
	Name() string
	// Icon is the plugin's symbol in the sidebar.
	Icon() kit.Symbol
	// Start runs the plugin, once, after the local server serves. Main
	// thread: start any long work in a goroutine.
	Start(h Host) error
	// Stop ends the plugin as the app quits.
	Stop()
	// View draws the plugin's window. UI thread of that window.
	View(c *ui.Context)
	// Open shows arg in the window that just opened or came forward, as
	// the reference (FieldRef) of an outbound, inbound or route rule the
	// plugin keeps when the console opens it in the plugin; nil shows the
	// window as it is.
	// UI thread of the plugin's window.
	Open(arg any)
	// Outbound says what the console shows of o, an outbound the plugin
	// keeps (FieldPlugin is its ID); ok is false to show it as any other.
	// It is called while drawing the console: keep it quick.
	Outbound(o *model.Outbound) (info OutboundInfo, ok bool)
}

// InboundKeeper is a Plugin that keeps inbounds. Without it the console
// shows an inbound marked as kept by the plugin with the plugin's name
// and its own facts.
type InboundKeeper interface {
	// Inbound says what the console shows of in, an inbound the plugin
	// keeps (FieldPlugin is its ID); ok is false to show it as any other.
	// It is called while drawing the console: keep it quick.
	Inbound(in *model.Inbound) (info InboundInfo, ok bool)
}

// RuleKeeper is implemented by a plugin that keeps route rules: Rule reports whether r is one it keeps (e.g. made by this install).
type RuleKeeper interface {
	Rule(r *model.RouteRule) bool
}

// InboundInfo is what the console's card of an inbound kept by a plugin
// shows.
type InboundInfo struct {
	// Detail replaces the card's bottom line (the listen address), as
	// "SOCKS5 for card #1".
	Detail string
}

// OutboundInfo is what the console's card of an outbound kept by a plugin
// shows.
type OutboundInfo struct {
	// Detail replaces the card's address line, as "US · AS7922 Comcast".
	Detail string
	// Expired grays the card: the outbound no longer connects.
	Expired bool
}

// The keys marking what a plugin keeps: fields of an outbound's or an
// inbound's Fields (like every field whose name starts with "__", they
// stay out of the core's configuration), and keys of a route rule's Meta
// (never emitted). Their values are strings.
const (
	// FieldPlugin is the ID of the plugin keeping the outbound, inbound
	// or route rule.
	FieldPlugin = "__plugin"
	// FieldRef is the plugin's own reference of it, handed to Open.
	FieldRef = "__plugin_ref"
)

// Of reports the plugin keeping o and its reference, when that plugin is
// built in.
func Of(o *model.Outbound) (p Plugin, ref string, ok bool) {
	if o == nil {
		return nil, "", false
	}
	return OfFields(o.Fields)
}

// OfInbound reports the plugin keeping in and its reference, when that
// plugin is built in.
func OfInbound(in *model.Inbound) (p Plugin, ref string, ok bool) {
	if in == nil {
		return nil, "", false
	}
	return OfFields(in.Fields)
}

// OfRule reports the plugin keeping r (its Meta) and its reference, when
// that plugin is built in.
func OfRule(r *model.RouteRule) (p Plugin, ref string, ok bool) {
	if r == nil {
		return nil, "", false
	}
	return of(r.Meta[FieldPlugin], r.Meta[FieldRef])
}

// KeptRule reports the plugin keeping r and its reference as OfRule
// does, unless that plugin is a RuleKeeper saying r is not one it keeps
// (another install's), which is then a rule as any other. A rule a
// plugin keeps is the plugin's: the console shows it read-only.
func KeptRule(r *model.RouteRule) (p Plugin, ref string, ok bool) {
	p, ref, ok = OfRule(r)
	if !ok {
		return nil, "", false
	}
	if keeper, is := p.(RuleKeeper); is && !keeper.Rule(r) {
		return nil, "", false
	}
	return p, ref, true
}

// OfFields reports the plugin keeping the entity of fields (FieldPlugin)
// and its reference (FieldRef), when that plugin is built in.
func OfFields(fields model.Fields) (p Plugin, ref string, ok bool) {
	id, _ := fields[FieldPlugin].(string)
	ref, _ = fields[FieldRef].(string)
	return of(id, ref)
}

func of(id, ref string) (Plugin, string, bool) {
	if id == "" {
		return nil, "", false
	}
	p := Get(id)
	if p == nil {
		return nil, "", false
	}
	return p, ref, true
}

// MarkFields marks the fields of an outbound or an inbound as kept by the
// plugin id under ref, creating them when nil, and returns them.
func MarkFields(fields model.Fields, id, ref string) model.Fields {
	if fields == nil {
		fields = model.Fields{}
	}
	fields[FieldPlugin], fields[FieldRef] = id, ref
	return fields
}

// MarkRule marks r as kept by the plugin id under ref.
func MarkRule(r *model.RouteRule, id, ref string) {
	if r.Meta == nil {
		r.Meta = map[string]string{}
	}
	r.Meta[FieldPlugin], r.Meta[FieldRef] = id, ref
}

// Server is a server whose configuration a plugin may change.
type Server struct {
	ID   string
	Name string
	// Remote is a paired server, not this computer's.
	Remote bool
	// Host is the host name or address this computer reaches a remote
	// server at, as "203.0.113.7" or "box.example" (no port; an IPv6
	// address without brackets): the host of a listener the plugin adds
	// there, as an inbound. Empty for this computer's server.
	Host string
}

// Host is the app around the plugins.
type Host interface {
	// Servers lists this computer's server and then the paired servers.
	Servers() []Server
	// Edit runs fn on the configuration of the server once it is loaded,
	// on the UI thread of that server's console; fn changes the copy it
	// receives and reports whether it changed anything, which is then
	// saved as any edit of the console is (and applied as the console
	// applies its edits). With open, the server's window opens first, so
	// that its configuration loads; without, a server whose configuration
	// is not loaded is left out and done is not called. done, when not nil,
	// receives the outcome on the same thread.
	Edit(serverID string, open bool, fn func(doc *model.Doc) bool, done func(error))
	// OpenPlugin opens the plugin's window, or brings it forward, and
	// hands arg to its Open.
	OpenPlugin(id string, arg any)
	// OpenServer opens a server's window.
	OpenServer(id string)
	// Update redraws the plugin's window, running fn on its UI thread
	// first; nothing while the window is closed but fn. Safe from any
	// goroutine.
	Update(id string, fn func())
}

var (
	mu      sync.Mutex
	plugins = map[string]Plugin{}
)

// Register makes p one of the app's plugins. Call it from an init
// function.
func Register(p Plugin) {
	mu.Lock()
	defer mu.Unlock()
	if _, dup := plugins[p.ID()]; dup {
		panic("plugin: registered twice: " + p.ID())
	}
	plugins[p.ID()] = p
}

// All lists the plugins built in, by ID.
func All() []Plugin {
	mu.Lock()
	defer mu.Unlock()
	out := make([]Plugin, 0, len(plugins))
	for _, p := range plugins {
		out = append(out, p)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID() < out[j].ID() })
	return out
}

// Get returns the plugin of the ID, nil when it is not built in.
func Get(id string) Plugin {
	mu.Lock()
	defer mu.Unlock()
	return plugins[id]
}
