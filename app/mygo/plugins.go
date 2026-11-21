package main

import (
	"errors"
	"log"
	"sync"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
	"github.com/getkiko/kiko/app/mygo/internal/model"
	"github.com/getkiko/kiko/app/mygo/internal/plugin"
	"github.com/getkiko/kiko/app/mygo/locales"
)

// pluginWindow is the window of a plugin built into the app: one each,
// opened from the Plugins menu, the console's sidebar or an outbound the
// plugin keeps.
type pluginWindow struct {
	plugin  plugin.Plugin
	content *ui.Content

	mu     sync.Mutex
	window *mygo.Window
}

// pluginHost is the plugin.Host of the desktop shell.
type pluginHost struct {
	shell *shell

	mu      sync.Mutex
	windows map[string]*pluginWindow
}

var _ plugin.Host = (*pluginHost)(nil)

func newPluginHost(s *shell) *pluginHost {
	h := &pluginHost{shell: s, windows: map[string]*pluginWindow{}}
	for _, p := range plugin.All() {
		h.windows[p.ID()] = &pluginWindow{plugin: p, content: ui.View(p.View)}
	}
	return h
}

// start runs the plugins, once the local server serves. Main thread.
func (h *pluginHost) start() {
	for _, p := range plugin.All() {
		if err := p.Start(h); err != nil {
			log.Printf("[plugin %s] start: %v", p.ID(), err)
		}
	}
}

// stop ends the plugins as the app quits.
func (h *pluginHost) stop() {
	for _, p := range plugin.All() {
		p.Stop()
	}
}

// Servers lists this computer's server and the paired servers.
func (h *pluginHost) Servers() []plugin.Server {
	var out []plugin.Server
	for _, entry := range h.shell.servers.List() {
		out = append(out, plugin.Server{ID: entry.ID, Name: entry.Name, Remote: entry.Remote(), Host: entry.Host()})
	}
	return out
}

// errNotLoaded is the outcome of an edit whose server's configuration
// did not load in time.
var errNotLoaded = errors.New("configuration not loaded")

// errEditLost is the outcome of an edit whose saves kept losing to newer
// configurations on the server.
var errEditLost = errors.New("configuration changed on the server meanwhile")

const (
	// editWait is how long an edit waits for the configuration of a
	// server whose window it opened, and for its save.
	editWait = 20 * time.Second
	// editTries is how often an edit is made again after its save lost
	// to a newer configuration on the server.
	editTries = 3
	// editGiveUp is the longest an edit waits for its save in any case.
	editGiveUp = 2 * time.Minute
)

// errEditPending is the outcome of an edit whose save did not reach the
// server in time, as while an editor of the console holds it back.
var errEditPending = errors.New("configuration not saved yet; close the open editor and try again")

// Edit changes the configuration of the server through its console's
// store. fn runs on the main thread, as every window's frames do; it runs
// again on the configuration the console adopts when the save conflicted
// with a newer one, until it reports no change (the edit is in) or the
// tries run out. A failed save fails the edit. A background edit (not
// open) of a server whose console is not running or not connected does
// nothing and does not call done.
func (h *pluginHost) Edit(serverID string, open bool, fn func(doc *model.Doc) bool, done func(error)) {
	var w *serverWindow
	if open {
		var ok bool
		if w, ok = h.shell.windowFor(serverID); !ok {
			return
		}
	} else {
		// A background edit leaves servers whose console is not running
		// alone, and creates none.
		h.shell.mu.Lock()
		w = h.shell.windows[serverID]
		h.shell.mu.Unlock()
		if w == nil || w.current() == nil {
			return
		}
	}
	finish := func(err error) {
		if done != nil {
			done(err)
		}
	}
	deadline := time.Now().Add(editWait)
	// A save waiting on another device's operation may take longer
	// than editWait (the store retries for about half a minute); an edit
	// gives up after giveUp in any case.
	giveUp := time.Now().Add(editGiveUp)
	tries := 0
	var attempt func()
	// later runs attempt on the main thread after a moment, off the frame
	// that asked: a window never opens while another builds its frame.
	later := func() {
		time.AfterFunc(250*time.Millisecond, func() {
			mygo.RunOnMain(func() {
				attempt()
				w.update(func() {})
			})
		})
	}
	wait := func(err error) {
		if now := time.Now(); now.After(giveUp) || (now.After(deadline) && w.console.Store.LockWait == "") {
			finish(err)
			return
		}
		later()
	}
	attempt = func() {
		st := w.console.Store
		ready := st.Loaded && w.env.Server.Connected
		if !open && tries == 0 && (w.current() == nil || !ready) {
			return // a background edit leaves a server that is not running alone
		}
		if w.current() == nil {
			if open && time.Now().Before(deadline) {
				later() // the window is opening
				return
			}
			finish(errNotLoaded)
			return
		}
		// A window opened again reads the server's configuration anew
		// once its event stream is up; an edit waits for that.
		if !ready {
			wait(errNotLoaded)
			return
		}
		// What fn finds in the console's copy counts only once the server
		// took that copy: a save in flight or waiting is waited for, a
		// failed one fails the edit, one held back by an open editor is
		// waited for as long as the edit waits.
		if st.Unsaved() {
			if !st.Saving() && st.LockWait == "" && st.SaveError != "" {
				finish(errors.New(st.SaveError))
				return
			}
			wait(errEditPending)
			return
		}
		next := model.Clone(st.Doc())
		if !fn(next) {
			finish(nil) // nothing to change: the edit is in
			return
		}
		if tries == editTries {
			finish(errEditLost)
			return
		}
		tries++
		if err := st.Update(func(doc *model.Doc) { *doc = *next }); err != nil {
			finish(err)
			return
		}
		// Check once the save is done: a conflict adopts the server's
		// configuration, without the edit, which then runs again.
		deadline = time.Now().Add(editWait)
		later()
	}
	if open && (w.current() == nil || !w.console.Store.Loaded) {
		// Open the window (and load its configuration) off the frame
		// that asked.
		go h.shell.openServer(serverID)
	}
	later()
}

// OpenPlugin opens the plugin's window, or brings it forward, and shows
// arg in it.
func (h *pluginHost) OpenPlugin(id string, arg any) {
	h.mu.Lock()
	w := h.windows[id]
	h.mu.Unlock()
	if w == nil {
		return
	}
	mygo.RunOnMain(func() {
		window := w.open()
		if window != nil {
			window.Update(func() { w.plugin.Open(arg) })
		}
	})
}

// OpenServer opens a server's window.
func (h *pluginHost) OpenServer(id string) { go h.shell.openServer(id) }

// Update runs fn on the main thread and redraws the plugin's window.
func (h *pluginHost) Update(id string, fn func()) {
	h.mu.Lock()
	w := h.windows[id]
	h.mu.Unlock()
	if w == nil {
		return
	}
	if window := w.current(); window != nil {
		window.Update(fn)
		return
	}
	go mygo.RunOnMain(fn)
}

// menuItems open each plugin's window.
func (h *pluginHost) menuItems() []*mygo.MenuItem {
	var items []*mygo.MenuItem
	for _, p := range plugin.All() {
		id := p.ID()
		items = append(items, &mygo.MenuItem{Label: p.Name(), Click: func(_ *mygo.MenuItem, _ *mygo.Window) {
			go h.OpenPlugin(id, nil)
		}})
	}
	return items
}

// open creates the plugin's window, or brings it forward. Main thread.
func (w *pluginWindow) open() *mygo.Window {
	if window := w.current(); window != nil {
		window.Show()
		window.Focus()
		return window
	}
	options := mygo.WindowOptions{
		Title:     w.plugin.Name(),
		Width:     1240,
		Height:    820,
		MinWidth:  900,
		MinHeight: 600,
		StateKey:  "plugin:" + w.plugin.ID(),
		Content:   w.content,
	}
	if runtimeIsDarwin() {
		options.TitleBarStyle = mygo.TitleBarHidden
		options.TrafficLightPosition = &mygo.Point{X: 16, Y: 16}
		options.Vibrancy = sidebarVibrancy()
	}
	window := mygo.NewWindow(options)
	if window == nil || window.IsDestroyed() {
		return nil
	}
	if runtimeIsDarwin() {
		off := mygo.Theme.OnUpdated(func() { window.SetVibrancy(sidebarVibrancy()) })
		window.OnClosed(off)
	}
	w.mu.Lock()
	w.window = window
	w.mu.Unlock()
	return window
}

func (w *pluginWindow) current() *mygo.Window {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.window == nil || w.window.IsDestroyed() {
		return nil
	}
	return w.window
}

// retitle names the plugins' windows again in another language.
func (h *pluginHost) retitle() {
	h.mu.Lock()
	defer h.mu.Unlock()
	for _, w := range h.windows {
		if window := w.current(); window != nil {
			window.SetTitle(w.plugin.Name())
		}
	}
}

// pluginsMenu is the Plugins menu, nil without plugins.
func (m *menuBuilder) pluginsMenu() *mygo.MenuItem {
	if m.shell.plugins == nil {
		return nil
	}
	items := m.shell.plugins.menuItems()
	if len(items) == 0 {
		return nil
	}
	return &mygo.MenuItem{Label: locales.AppMenuPlugins(), Submenu: items}
}

// OpenPlugin opens a plugin's window from a console (env.PluginOpener).
func (b baseServices) OpenPlugin(id string, arg any) {
	if b.shell.plugins != nil {
		go b.shell.plugins.OpenPlugin(id, arg)
	}
}
