// Package connections is the console's Connections workspace: the live
// Network Connections monitor, the HTTP Requests monitor and the DNS
// Queries monitor, one shown at a time.
package connections

import (
	"context"
	"slices"
	"time"

	"github.com/getkiko/kiko/app/mygo/locales"

	"github.com/egoist/mygo/ui"
	"github.com/getkiko/kiko/app/mygo/internal/env"
	"github.com/getkiko/kiko/app/mygo/internal/kit"
	"github.com/getkiko/kiko/app/mygo/internal/store"
)

// Views of the workspace.
const (
	viewNetwork = 0
	viewHTTP    = 1
	viewDNS     = 2
)

// Options choose what the page offers, for a host showing it without the
// console's other pages.
type Options struct {
	// HTTPActions open the Rewrites workspace's editors from a request
	// (package httpeditors); nil offers none.
	HTTPActions HTTPActions
	// NoHTTP leaves out the HTTP Requests monitor.
	NoHTTP bool
	// NoRuleActions leaves out "Add to rule".
	NoRuleActions bool
	// NoFavicons shows no website icons: the server fetching one would
	// reach the site outside the connection's own way out.
	NoFavicons bool
	// DefaultColumns are the connection list's columns before the user
	// chooses (Column values, as "host", "inbound"); nil for the
	// console's.
	DefaultColumns []string
	// TagName names inbounds and outbounds by their tags, as a host names
	// the inbounds of its virtual machines; the tag stays in the hint and
	// the filters' values.
	TagName func(tag string) (name string, ok bool)
	// InboundTitle replaces "Inbound" as the title of the inbound column,
	// filter and property, "" keeping it.
	InboundTitle string
}

// Workspace is the connections page.
type Workspace struct {
	env   *env.Env
	store *store.Store
	opts  Options

	view   int
	active bool
	conn   *connMonitor
	http   *httpMonitor
	dns    *dnsMonitor

	// toolbarWidth is the toolbar's last laid-out width, kept while
	// another page is shown.
	toolbarWidth float32
}

// New returns the workspace as the console shows it, without the
// Rewrites workspace's editors (NewWith).
func New(e *env.Env, s *store.Store) *Workspace { return NewWith(e, s, Options{}) }

// NewWith returns the workspace with the options o.
func NewWith(e *env.Env, s *store.Store, o Options) *Workspace {
	icons := newIconCache(e)
	tags := tagNamer{name: o.TagName, inboundTitle: o.InboundTitle}
	if s != nil {
		tags.shadows = &shadowNames{store: s}
	}
	w := &Workspace{env: e, store: s, opts: o, conn: newConnMonitor(e, icons, o.DefaultColumns), http: newHTTPMonitor(e, icons), dns: newDNSMonitor(e, icons)}
	w.conn.header, w.http.header, w.dns.header = w.header, w.header, w.header
	w.conn.tags, w.http.tags, w.dns.tags = tags, tags, tags
	w.conn.noRuleActions, w.conn.noFavicons, w.conn.noHTTP = o.NoRuleActions, o.NoFavicons, o.NoHTTP
	w.http.actions = o.HTTPActions
	w.conn.store = s
	names := &sourceNamer{store: s}
	w.conn.names, w.http.names, w.dns.names = names, names, names
	if s != nil {
		w.http.doc, w.http.nodes, w.dns.nodes = s, s, s
	}
	return w
}

// header is the page's toolbar: the Network Connections / HTTP Requests /
// DNS Queries tabs with the shown monitor's statistics, then its filters
// (the scope and the search) and its actions on the right, in one row.
// Narrow, the filters take a second row so the actions stay in the window.
// Its empty space drags the window.
func (w *Workspace) header(c *ui.Context, subtitle string, filters, actions func()) {
	head := ui.Column(c).PaddingX(16).PaddingY(8).Gap(8).Shrink(0).DragWindow()
	// The page's own width (the window's less the app sidebar), from the
	// previous frame, or the last one this page was shown in; the window's
	// until the toolbar has been laid out once.
	if box := head.Bounds(); box.W > 0 {
		w.toolbarWidth = box.W
	}
	width := w.toolbarWidth
	if width <= 0 {
		width, _ = c.Size()
	}
	narrow := width < toolbarWrapWidth
	head.Children(func() {
		ui.Row(c).Gap(10).DragWindow().Children(func() {
			views, segments := w.views()
			chosen := slices.Index(views, w.view)
			tabs := kit.Segmented(c, "monitor-view", &chosen, segments...)
			tabs.Label(locales.ConnMonitorView())
			if tabs.Changed() {
				w.view = views[chosen]
				w.SetActive(w.active)
			}
			if subtitle != "" {
				ui.Text(c, subtitle).FontSize(kit.FontCaption).SingleLine().TextColor(kit.T(c).Label3).FontFeatures("tnum")
			}
			ui.Spacer(c)
			if !narrow {
				filters()
			}
			actions()
		})
		if narrow {
			ui.Row(c).Gap(10).DragWindow().Children(filters)
		}
	})
}

// views are the monitors the page offers, in the order of their tabs,
// with the tabs.
func (w *Workspace) views() ([]int, []kit.Segment) {
	if w.opts.NoHTTP {
		return []int{viewNetwork, viewDNS}, []kit.Segment{{Label: locales.ConnViewConnections()}, {Label: locales.ConnViewDnsQueries()}}
	}
	return []int{viewNetwork, viewHTTP, viewDNS}, []kit.Segment{{Label: locales.ConnViewConnections()}, {Label: locales.ConnHttpRequests()}, {Label: locales.ConnViewDnsQueries()}}
}

// SetActive starts the shown monitor's streams while the page is visible.
func (w *Workspace) SetActive(active bool) {
	w.active = active
	w.conn.setActive(active && w.view == viewNetwork)
	w.http.setActive(active && w.view == viewHTTP)
	w.dns.setActive(active && w.view == viewDNS)
}

// Open shows the Network Connections monitor as another page asks
// (env.ConnectionsView): its filters, search and process.
func (w *Workspace) Open(arg any) {
	v, ok := arg.(env.ConnectionsView)
	if !ok {
		return
	}
	if v.HTTPConnection != "" && !w.opts.NoHTTP {
		w.view = viewHTTP
		w.http.showConnection(v.HTTPConnection)
		w.SetActive(w.active)
		return
	}
	w.view = viewNetwork
	w.conn.open(v)
	w.SetActive(w.active)
}

// View builds the workspace.
func (w *Workspace) View(c *ui.Context) {
	kit.Workspace(c, func() {
		switch w.view {
		case viewNetwork:
			w.conn.view(c)
		case viewHTTP:
			w.http.view(c)
		default:
			w.dns.view(c)
		}
	})
}

// sleep waits d unless ctx ends first, reporting whether it waited.
func sleep(ctx context.Context, d time.Duration) bool {
	select {
	case <-ctx.Done():
		return false
	case <-time.After(d):
		return true
	}
}

// toolbarWrapWidth is the page width below which the monitor toolbar's
// filters take a second row. One row holds the tabs, the statistics, the
// scope, the search and the actions uncompressed from about 1200 DIPs with
// eight-digit counts (DNS Queries, the longest statistics).
const toolbarWrapWidth = 1240

// narrowWidth is the window width at and below which filters and
// inspectors become overlays.
const narrowWidth = 800

// sidePanel shows a panel over the window's left or right edge, full
// height inside the window's insets (kit.SetInsets: a host's title bar
// and sidebar), for narrow windows; a press outside it calls onClose.
func sidePanel(c *ui.Context, right bool, onClose func(), fn func()) {
	k := kit.T(c)
	in := kit.WindowInsets()
	var panel ui.Element
	ui.Overlay(c, func() {
		panel = ui.Row(c).Absolute().Top(in.Top).Bottom(in.Bottom).AlignItems(ui.Stretch).
			Shadow(0, 12, 40, 0, k.Shadow.Alpha(0.25)).Children(fn)
		if right {
			panel.Right(in.Right)
		} else {
			panel.Left(in.Left)
		}
		if panel.OverlayShortcut(0, ui.KeyEscape) {
			onClose()
		}
	})
	if panel.PressedOutside() {
		onClose()
	}
}

// saveFile asks where to save data on a goroutine; done gets the error.
func saveFile(e *env.Env, name string, data []byte, filter env.FileFilter, done func(error)) {
	e.Run(func(context.Context) error {
		_, err := e.Shell.SaveFile(name, data, filter)
		return err
	}, done)
}
