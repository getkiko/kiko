// Package connections is Kiko's Connections page for another app's
// window: the live Network Connections monitor of a kiko-server, with its
// filters, groups and inspector, and the DNS Queries monitor; optionally
// the HTTP Requests monitor. The app runs the kiko-server (kiko-server
// --embedded) and hands its local API to New.
//
// The page links to no other page of Kiko's: links to the Routing,
// Processes, Usage and Settings workspaces show as plain text, "Add to
// rule" and the HTTP requests' rewrite actions are left out, and so are
// exports (the page saves no files).
//
// # Usage
//
//	page := connections.New(connections.Options{ServerURL: url, Token: token, NoHTTP: true,
//		TagName: vmName, InboundTitle: "VM"})
//
//	// In every frame of the window:
//	if shown {
//		page.View(c) // fills the area it is given
//	} else {
//		page.Frame(c)
//	}
//
//	// As the page shows and hides (and the window with it):
//	page.SetActive(shown)
//
// A hidden page polls nothing and follows no stream. Its side panels in a
// narrow window keep clear of the app's own title bar and sidebar
// (proxyui.SetInsets); below 800 DIPs the filters and the inspector open
// as such panels.
//
// # Language
//
// The page says its messages with Kiko's catalogs (package locales), as
// pkg/components does: they follow mygo.App.SetLocale. Options.InboundTitle
// is the host's own text, fixed as New takes it: after the app's language
// changes, Close the page and make it again with the title in the new
// language.
//
// # Threading
//
// Every method is called on the UI thread; the window calls View, or
// Frame while the page is not shown, in each frame.
package connections

import (
	"context"
	"errors"
	"runtime"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/getkiko/kiko/app/mygo/internal/api"
	"github.com/getkiko/kiko/app/mygo/internal/env"
	"github.com/getkiko/kiko/app/mygo/internal/kit"
	"github.com/getkiko/kiko/app/mygo/internal/store"
	conns "github.com/getkiko/kiko/app/mygo/internal/workspaces/connections"
)

// Shell is the desktop around the page.
type Shell interface {
	// OpenURL opens a web address in the browser.
	OpenURL(url string) error
}

// Options choose the server and what the page shows.
type Options struct {
	// ServerURL is kiko-server's local API, as "http://127.0.0.1:9180";
	// Token the token kiko-server --embedded takes (KIKO_EMBEDDED_TOKEN).
	ServerURL, Token string
	// Shell is the desktop around the page; nil opens nothing.
	Shell Shell
	// NoHTTP leaves out the HTTP Requests monitor, as for a server that
	// decrypts no HTTPS.
	NoHTTP bool
	// NoFavicons shows no website icons: the server would fetch them
	// outside the connections' own way out.
	NoFavicons bool
	// DefaultColumns are the connection list's columns before the user
	// chooses: "host", "rule", "uploadRate", "downloadRate",
	// "uploadTotal", "downloadTotal", "source", "destination", "created",
	// "network", "inbound", "outbound", "user"; nil for Kiko's.
	DefaultColumns []string
	// TagName names inbounds, outbounds and DNS servers by their tags, as
	// the inbound of a virtual machine by its name: in the inbound,
	// outbound and rule cells and filters, the hops of connection and DNS
	// chains, the DNS resolvers and parallel servers, and the inspectors.
	// The tag stays in the hint and is what the filters choose. Sorting
	// the inbound column by name sorts the page of rows the server sends
	// (it sorts by tag across pages).
	TagName func(tag string) (name string, ok bool)
	// InboundTitle replaces "Inbound" as the inbounds' title, "" keeping
	// it.
	InboundTitle string
	// PrefsPath keeps the page's view preferences (columns, widths,
	// grouping) in a file; "" keeps them in memory.
	PrefsPath string
}

// Page is the page of one kiko-server.
type Page struct {
	env   *env.Env
	store *store.Store
	ws    *conns.Workspace

	loading, active, closed bool
	cancel                  context.CancelFunc
	// stale marks a Reconfigure since the document was read; hiddenAt
	// is when the page went inactive (reread).
	stale    bool
	hiddenAt time.Time
}

// staleAfter is how long the page stays inactive before it reads the
// document anew as it shows again.
const staleAfter = 5 * time.Minute

// reread reads the document anew once the page went to another server
// or was hidden long. UI thread.
func (p *Page) reread() {
	if !p.stale && (p.hiddenAt.IsZero() || time.Since(p.hiddenAt) < staleAfter) {
		return
	}
	p.stale, p.hiddenAt = false, time.Time{}
	if p.store.Loaded {
		p.store.Resync()
		p.store.RefreshApplied()
	} else if p.loading {
		p.loading = false
	}
}

// New returns the page of the kiko-server at o.ServerURL.
func New(o Options) *Page {
	e := env.New(api.NewWith(o.ServerURL, api.Options{Token: o.Token}), shell{o.Shell})
	if o.PrefsPath != "" {
		e.Prefs = env.NewPrefs(o.PrefsPath)
	}
	ctx, cancel := context.WithCancel(context.Background())
	e.SetContext(ctx)
	s := store.New(e)
	p := &Page{env: e, store: s, cancel: cancel}
	p.ws = conns.NewWith(e, s, conns.Options{NoHTTP: o.NoHTTP, NoRuleActions: true, NoFavicons: o.NoFavicons,
		DefaultColumns: o.DefaultColumns, TagName: o.TagName, InboundTitle: o.InboundTitle})
	// The page reaches itself alone: an inspector's link to a connection
	// shows it.
	e.SetPages(env.PageConnections)
	e.SetNavigator(func(page string, arg any) {
		if page == env.PageConnections {
			p.ws.Open(arg)
		}
	})
	return p
}

// SetActive starts the page's live state as it shows: the server's event
// stream and the shown monitor's polling or stream; false stops them.
// A closed page stays inactive. UI thread.
func (p *Page) SetActive(active bool) {
	if active == p.active || active && p.closed {
		return
	}
	p.active = active
	if active {
		p.env.Server.Start()
		p.reread()
		if !p.loading {
			p.loading = true
			p.store.Load()
		}
		p.ws.SetActive(true)
		return
	}
	p.ws.SetActive(false)
	p.env.Server.Stop()
	p.hiddenAt = time.Now()
}

// Reconfigure points the page at a kiko-server restarted with another
// address or token: an active page follows it at once, an inactive one
// as it shows again, reading the document anew either way. UI thread.
func (p *Page) Reconfigure(serverURL, token string) {
	active := p.active
	p.SetActive(false)
	p.env.API.Retarget(serverURL, api.Options{Token: token})
	p.stale = true
	if active {
		p.SetActive(true)
	}
}

// Close stops the page for good. UI thread.
func (p *Page) Close() {
	if p.closed {
		return
	}
	p.SetActive(false)
	p.closed = true
	p.cancel()
}

// Open shows what a link of another page asks, as the arg of a link to
// the Connections page from components' Routing page (Options.Navigate):
// the connections of a rule, or one connection. UI thread.
func (p *Page) Open(arg any) { p.ws.Open(arg) }

// Frame runs the page's background work's results without drawing it.
// UI thread.
func (p *Page) Frame(c *ui.Context) { p.env.Drain(c) }

// View builds the page, which fills the area it is given. UI thread.
func (p *Page) View(c *ui.Context) {
	theme := c.Theme()
	kit.Apply(c)
	defer c.SetTheme(theme)
	p.env.Drain(c)
	k := kit.T(c)
	ui.Column(c.Key("kiko-connections")).Grow(1).MinHeight(0).Background(k.Surface).Children(func() {
		p.ws.View(c)
	})
}

// shell is Options.Shell as the console's shell: the page opens web
// addresses and nothing else of the desktop's, and saves no files.
type shell struct{ s Shell }

var errNoShell = errors.New("not available here")

func (shell) Platform() string                                         { return runtime.GOOS }
func (shell) OpenLogsDirectory() error                                 { return errNoShell }
func (shell) HelperStatus() (env.HelperStatus, error)                  { return env.HelperStatus{}, errNoShell }
func (shell) InstallHelper() (bool, error)                             { return false, errNoShell }
func (shell) AppIcon(string) []byte                                    { return nil }
func (shell) SaveFile(string, []byte, ...env.FileFilter) (bool, error) { return false, errNoShell }
func (shell) SavesFiles() bool                                         { return false }
func (shell) OpenFile(...env.FileFilter) ([]byte, string, bool, error) {
	return nil, "", false, errNoShell
}
func (shell) OpenPath(string) error      { return errNoShell }
func (shell) RevealPath(string) error    { return errNoShell }
func (shell) OpenInConsole(string) error { return errNoShell }
func (sh shell) OpenURL(url string) error {
	if sh.s == nil {
		return errNoShell
	}
	return sh.s.OpenURL(url)
}

var (
	_ env.Shell      = shell{}
	_ env.FileSaving = shell{}
)
