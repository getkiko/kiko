// Package plugin lets features built into the app at compile time run
// beside the console: each plugin has a window of its own, drawn by the
// same ui package in the same process, and may keep outbounds of the
// servers' configurations, which the console then shows with what the
// plugin says of them.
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
	// ID names the plugin in outbounds it keeps (FieldPlugin) and in the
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
	// the outbound's reference (FieldRef) when the console's card of an
	// outbound the plugin keeps is opened; nil shows the window as it is.
	// UI thread of the plugin's window.
	Open(arg any)
	// Outbound says what the console shows of o, an outbound the plugin
	// keeps (FieldPlugin is its ID); ok is false to show it as any other.
	// It is called while drawing the console: keep it quick.
	Outbound(o *model.Outbound) (info OutboundInfo, ok bool)
}

// OutboundInfo is what the console's card of an outbound kept by a plugin
// shows.
type OutboundInfo struct {
	// Detail replaces the card's address line, as "US · AS7922 Comcast".
	Detail string
	// Expired grays the card: the outbound no longer connects.
	Expired bool
}

// The fields an outbound kept by a plugin carries; like every field
// whose name starts with "__", they stay out of the core's configuration.
const (
	// FieldPlugin is the ID of the plugin keeping the outbound.
	FieldPlugin = "__plugin"
	// FieldRef is the plugin's own reference of the outbound, handed to
	// Open.
	FieldRef = "__plugin_ref"
)

// Of reports the plugin keeping o and its reference, when that plugin is
// built in.
func Of(o *model.Outbound) (p Plugin, ref string, ok bool) {
	if o == nil || o.Fields == nil {
		return nil, "", false
	}
	id, _ := o.Fields[FieldPlugin].(string)
	if id == "" {
		return nil, "", false
	}
	p = Get(id)
	if p == nil {
		return nil, "", false
	}
	ref, _ = o.Fields[FieldRef].(string)
	return p, ref, true
}

// Server is a server whose configuration a plugin may change.
type Server struct {
	ID   string
	Name string
	// Remote is a paired server, not this computer's.
	Remote bool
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
