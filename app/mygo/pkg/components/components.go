// Package components is Kiko's Components page for another app's
// window: the subscriptions, the outbounds and the policy groups of a
// kiko-server's document, with the page's search, cards, editors, sheets
// and latency tests, and an apply bar under them while the document
// differs from the configuration the core runs. The app runs the
// kiko-server (kiko-server --embedded) and hands its local API to New.
//
// The page shows no endpoints: the package endpoints, with Tailscale's
// logo, is not linked (pkg/LICENSE). Options.NoInbounds leaves out the
// inbounds. RoutingView shows Kiko's Routing page of the same document
// (rules, devices, the topology) with the same apply bar; its devices show
// their type's icon instead of pictures, and its links lead to the app's
// own pages (Options.Pages, Navigate) or are left out.
//
// Without a page, SeedDocument and EditDocument change the document and
// ApplyDocument applies it, as an app keeping inbounds of its own in it
// does (NewSocksInbound, InboundTags); Reread (after an edit) and
// NoteApplied (after an apply) bring a page up to date then.
//
// # Usage
//
//	page := components.New(components.Options{ServerURL: "http://127.0.0.1:9180", Token: token, NoInbounds: true})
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
//	page.SetRoutingActive(routingShown) // with page.RoutingView(c)
//
//	// The document, for an import or a picker of outbounds:
//	doc := page.Doc()
//	tags := components.OutboundTags(doc) // outbound ID → the tag the core runs it as
//	err := page.Update(func(doc *components.Doc) { … }, func(err error) { /* saved, or why not */ })
//
// # Apply
//
// The apply bar applies the document live (ApplyLive); a change the core
// cannot take live asks to restart the core's services first, and never
// restarts them on its own. Only while the server reports the core stopped
// does it apply the document for the core's next start (Apply); before the
// server reported the core's state, it waits. An app applying itself
// calls ApplyLive and Apply, and RestartRequired tells a change that needs
// the restart.
//
// # Threading
//
// Every method of Components is called on the UI thread; the package's
// functions (EditDocument, ApplyDocument, OutboundTags, InboundTags,
// NewSocksInbound, RestartRequired) on any goroutine. Work the page does in the background reaches it through the
// frames: the window calls View, or Frame while the page is not shown, in
// each frame, also while the page is inactive.
//
// # Language
//
// The page says its messages with Kiko's catalogs (package locales), as
// proxyui does: they follow mygo.App.SetLocale.
package components

import (
	"context"
	"errors"
	"fmt"
	"runtime"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/getkiko/kiko/app/mygo/internal/api"
	"github.com/getkiko/kiko/app/mygo/internal/emit"
	"github.com/getkiko/kiko/app/mygo/internal/env"
	"github.com/getkiko/kiko/app/mygo/internal/kit"
	"github.com/getkiko/kiko/app/mygo/internal/model"
	"github.com/getkiko/kiko/app/mygo/internal/store"
	"github.com/getkiko/kiko/app/mygo/internal/workspaces/routes"
	"github.com/getkiko/kiko/app/mygo/internal/workspaces/subscriptions"
	"github.com/getkiko/kiko/app/mygo/locales"
)

// Doc is kiko-server's document: its Outbounds (the nodes added by hand,
// those subscriptions brought and the policy groups), its Subscriptions
// and OutboundOrder, its route and DNS. Each outbound has an ID the
// document keeps across renames.
type Doc = model.Doc

// ErrNotLoaded refuses an Update before the document was read.
var ErrNotLoaded = errors.New("the document is not loaded yet")

// ErrClosed tells Update's saved functions the page closed before the
// save's outcome reached it; the save itself goes on.
var ErrClosed = errors.New("the page is closed")

// Shell is the desktop around the page.
type Shell interface {
	// OpenURL opens a web address in the browser.
	OpenURL(url string) error
}

// Options choose the server and what the page shows.
type Options struct {
	// ServerURL is kiko-server's local API, as "http://127.0.0.1:9180".
	ServerURL string
	// Token is the token kiko-server --embedded takes (its
	// KIKO_EMBEDDED_TOKEN), sent with every request.
	Token string
	// Shell is the desktop around the page; nil opens nothing.
	Shell Shell
	// NoInbounds leaves out the Inbounds section.
	NoInbounds bool
	// Seed changes the document of a first start before it is saved,
	// whether the page reads an empty store first or SeedDocument seeds
	// it: the app passes both the same function, so the store gets its
	// seed whichever saves first.
	Seed func(doc *Doc) error
	// Pages are the app's own pages the Routing page's links lead to
	// (PageConnections), which Navigate shows with the link's arg; without
	// them those links are left out.
	Pages    []string
	Navigate func(page string, arg any)
}

// PageConnections is the Connections page (pkg/connections' Page.Open
// takes the arg of a link to it).
const PageConnections = env.PageConnections

// Components is the page of one kiko-server.
type Components struct {
	env   *env.Env
	store *store.Store
	page  *subscriptions.Workspace
	// routing is Kiko's Routing page (RoutingView), made as it first
	// shows; routingActive whether it shows.
	routing       *routes.Workspace
	routingActive bool

	loading, active, closed bool
	// following reports that the server's event stream runs (follow).
	following bool
	// stale marks a Reconfigure since the document was read; hiddenAt
	// is when the page went inactive (reread).
	stale    bool
	hiddenAt time.Time
	// cancel ends the page's background work (Close).
	cancel context.CancelFunc

	// restart asks to restart the core when it cannot take the changes
	// live; reason is why.
	restart kit.ConfirmState
	reason  string
}

// New returns the page of the kiko-server at o.ServerURL. It reads the
// document as it first shows (View or SetActive).
func New(o Options) *Components {
	e := env.New(api.NewWith(o.ServerURL, api.Options{Token: o.Token}), shell{o.Shell})
	ctx, cancel := context.WithCancel(context.Background())
	e.SetContext(ctx)
	s := store.New(e)
	s.Seed = o.Seed
	e.SetPages(o.Pages...)
	if o.Navigate != nil {
		e.SetNavigator(o.Navigate)
	}
	return &Components{env: e, store: s, cancel: cancel, page: subscriptions.New(e, s, subscriptions.Options{NoInbounds: o.NoInbounds})}
}

// load reads the document once.
func (p *Components) load() {
	if !p.loading {
		p.loading = true
		p.store.Load()
	}
}

// SetActive starts the page's live state as it shows: the server's event
// stream, which keeps the document current, and the page's own polling;
// false stops them. UI thread.
func (p *Components) SetActive(active bool) {
	if active == p.active || active && p.closed {
		return
	}
	p.active = active
	p.follow()
	p.page.SetActive(active)
}

// SetRoutingActive starts the Routing page's live state as it shows (the
// server's event stream and the rules' live hits); false stops it. UI
// thread.
func (p *Components) SetRoutingActive(active bool) {
	if active == p.routingActive || active && p.closed {
		return
	}
	p.routingActive = active
	p.follow()
	p.routingPage().SetActive(active)
}

// follow runs the server's event stream while a page shows. UI thread.
func (p *Components) follow() {
	shown := p.active || p.routingActive
	switch {
	case shown && !p.following:
		p.following = true
		p.env.Server.Start()
		p.reread()
		p.load()
	case !shown && p.following:
		p.following = false
		p.env.Server.Stop()
		p.hiddenAt = time.Now()
	}
}

// routingPage is the Routing workspace, sharing the page's document.
func (p *Components) routingPage() *routes.Workspace {
	if p.routing == nil {
		p.routing = routes.New(p.env, p.store)
	}
	return p.routing
}

// RoutingView builds Kiko's Routing page of the same server, which fills
// the area it is given, with the apply bar under it. It shares the
// Components page's document, its apply bar and its event stream. UI
// thread.
func (p *Components) RoutingView(c *ui.Context) {
	p.frame(c, "kiko-routing", func() { p.routingPage().View(c) })
}

// NoteApplied takes doc, which ApplyDocument answered, as the document the
// core runs, applied live or not: the page's unapplied changes, its last
// apply's failure and the marks to close connections follow, as after its
// own apply. The app calls it after each ApplyDocument that succeeded.
// UI thread.
func (p *Components) NoteApplied(doc *Doc, live bool) {
	if doc != nil {
		p.store.NoteAppliedElsewhere(doc, live)
	}
}

// Reread reads the document anew from the server, as after the app
// changed it with EditDocument: the app calls it after each EditDocument
// that saved. UI thread.
func (p *Components) Reread() {
	if !p.store.Loaded {
		// A load in flight reads again once it ends.
		p.loading = true
		p.store.Load()
		return
	}
	p.store.Resync()
	p.store.RefreshApplied()
}

// Close stops the page's live state for good: Update's saved functions
// still waiting get ErrClosed, and a save in flight goes on. The page
// takes no SetActive(true) after it. UI thread.
func (p *Components) Close() {
	if p.closed {
		return
	}
	p.SetActive(false)
	p.SetRoutingActive(false)
	p.closed = true
	p.store.DropSaveWaiters(ErrClosed)
	if p.store.Saving() {
		p.store.AfterSave(func(error) { p.cancel() })
		return
	}
	p.cancel()
}

// Reconfigure points the page at a kiko-server restarted with another
// address or token; an active page connects again and reads the
// document anew. UI thread.
func (p *Components) Reconfigure(serverURL, token string) {
	p.env.API.Retarget(serverURL, api.Options{Token: token})
	p.stale = true
	if p.following {
		p.env.Server.Stop()
		p.env.Server.Start()
		p.reread()
	}
}

// staleAfter is how long the page stays inactive before it reads the
// document anew as it shows again.
const staleAfter = 5 * time.Minute

// reread reads the document anew once the page went to another server
// or was hidden long. UI thread.
func (p *Components) reread() {
	if !p.stale && (p.hiddenAt.IsZero() || time.Since(p.hiddenAt) < staleAfter) {
		return
	}
	p.stale, p.hiddenAt = false, time.Time{}
	if p.store.Loaded {
		p.store.Resync()
		p.store.RefreshApplied()
	} else if p.loading {
		p.loading = false
		p.load()
	}
}

// Frame runs the page's background work's results without drawing it,
// for the frames the page does not show in. UI thread.
func (p *Components) Frame(c *ui.Context) { p.env.Drain(c) }

// View builds the page, which fills the area it is given, with the apply
// bar under it. UI thread.
func (p *Components) View(c *ui.Context) { p.frame(c, "kiko-components", func() { p.page.View(c) }) }

// frame builds a page, page, with the apply bar under it once the
// document is read.
func (p *Components) frame(c *ui.Context, key string, page func()) {
	theme := c.Theme()
	kit.Apply(c)
	defer c.SetTheme(theme)
	p.env.Drain(c)
	p.load()
	k := kit.T(c)
	ui.Column(c.Key(key)).Grow(1).MinHeight(0).Background(k.Surface).Children(func() {
		switch {
		case p.store.LoadError != "" && !p.store.Loaded:
			kit.EmptyState(c, kit.SymTriangleAlert, locales.ConsoleCantReadConfig(), p.store.LoadError, func() {
				kit.Button(c, locales.CommonRetry(), kit.ButtonOptions{Variant: kit.Primary}).OnClick(p.store.Load)
			})
		case !p.store.Loaded:
			ui.Column(c).Grow(1).Center().Gap(10).Children(func() {
				ui.Spinner(c)
				ui.Text(c, locales.CommonLoadingConfig()).TextColor(k.Label3)
			})
		default:
			ui.Column(c).Grow(1).MinHeight(0).Children(page)
			p.applyBar(c)
		}
	})
}

// Loaded reports that the document was read. UI thread.
func (p *Components) Loaded() bool { return p.store.Loaded }

// Doc is the document as it is now; change it through Update. UI thread.
func (p *Components) Doc() *Doc { return p.store.Doc() }

// Update changes the document through fn, which receives a copy, and
// saves it; a change breaking the document's references is refused with
// the first problem. saved, when set, receives the save's outcome on the
// UI thread: nil once the server took the change, else why not (a failed
// save, or another client's change that took its place). It is not
// applied: see ApplyLive. UI thread, once Loaded.
func (p *Components) Update(fn func(doc *Doc), saved func(error)) error {
	if !p.store.Loaded {
		return ErrNotLoaded
	}
	if err := p.store.Update(fn); err != nil {
		return err
	}
	if saved != nil {
		p.store.AfterSave(saved)
	}
	return nil
}

// OnChange calls fn after every change of the document, those of other
// clients too while the page is active. UI thread.
func (p *Components) OnChange(fn func()) { p.store.OnChange(fn) }

// Unapplied is how many parts of the document differ from the
// configuration the running core applied. UI thread.
func (p *Components) Unapplied() int { return p.store.Unapplied().Count() }

// ApplyLive applies the document to the running core without restarting
// it; done receives the outcome on the UI thread: an error RestartRequired
// tells when the core needs its services restarted for it (Apply). UI
// thread.
func (p *Components) ApplyLive(done func(error)) { p.store.ApplyLive(done) }

// Apply applies the document restarting the core's services, or, while
// the core is stopped, for its next start. UI thread.
func (p *Components) Apply(done func(error)) { p.store.Apply(done) }

// RestartRequired reports whether err, from ApplyLive, asks for a restart
// of the core's services, and why.
func RestartRequired(err error) (reason string, ok bool) {
	var restart *api.RestartRequiredError
	if errors.As(err, &restart) {
		return restart.Reason, true
	}
	return "", false
}

// OutboundTags are the tags the core runs doc's enabled outbounds (nodes
// and policy groups) under, by the outbounds' IDs, as applying doc names
// them.
func OutboundTags(doc *Doc) map[string]string {
	if doc == nil {
		return map[string]string{}
	}
	return emit.EmittedTags(doc).Outbounds
}

// applyBar is the page's apply entry while the document differs from the
// applied configuration: how many parts changed, a hint naming them, and
// Apply.
func (p *Components) applyBar(c *ui.Context) {
	changes := p.store.Unapplied()
	if changes.Count() == 0 {
		p.restart.Open = false
		return
	}
	k := kit.T(c)
	server := p.env.Server
	// Apply restarts the core's services: only for a core the server
	// reports stopped, else live.
	stopped := server.HasRuntime && server.Runtime.State == "stopped"
	busy := p.store.Applying() || !server.HasRuntime || server.Runtime.State == "reloading"
	count := fmt.Sprintf(locales.OverviewChangesCount(), changes.Count())
	var button ui.Element
	ui.Row(c.Key("kiko-components-apply")).FillWidth().Shrink(0).Gap(10).AlignItems(ui.Center).Padding(8, 16).
		Background(k.Accent.Alpha(0.08)).BorderWidth(0.5, 0, 0, 0).BorderColor(k.HairlineSoft).
		Label(locales.OverviewUnappliedChanges()).Children(func() {
		head := ui.Row(c).Gap(6).AlignItems(ui.Center).Grow(1).MinWidth(0)
		head.Children(func() {
			ui.Box(c).Size(7, 7).Radius(3.5).Background(k.Accent).Shrink(0)
			ui.Text(c, count).FontSize(kit.FontTable).FontWeight(600).TextColor(k.Label).FontFeatures("tnum").
				SingleLine().Ellipsis("…").MinWidth(0)
		})
		kit.Hint(c, head, strings.Join(changes.Parts, locales.CommonListSep()))
		button = kit.Button(c, locales.OverviewApply(), kit.ButtonOptions{Variant: kit.Primary, Small: true, Disabled: busy})
		if button.Clicked() {
			p.applyNow(stopped)
		}
	})
	kit.ConfirmPopover(c, button, &p.restart, kit.ConfirmOptions{
		Title: locales.OverviewRestartRequired(), Message: p.reason, Confirm: locales.OverviewRestartAndApply(),
		Run: func(done func(error)) { p.store.Apply(done) },
	})
}

// applyNow applies the document: live while the core runs, asking to
// restart when it cannot take the changes so; for the core's next start
// while it is stopped.
func (p *Components) applyNow(stopped bool) {
	if model.HasBlockingReferenceWarnings(p.store.Doc(), p.store.NetworkConfigs()) {
		p.env.Toast(locales.OverviewBlockingRefs())
		return
	}
	report := func(err error) {
		if reason, ok := RestartRequired(err); ok {
			p.reason, p.restart.Open = reason, true
			return
		}
		if err != nil {
			p.env.ToastError(err)
			return
		}
		p.env.Toast(locales.OverviewApplied())
	}
	if stopped {
		p.store.Apply(report)
	} else {
		p.store.ApplyLive(report)
	}
}

// shell is Options.Shell as the console's shell: the page opens web
// addresses and nothing else of the desktop's.
type shell struct{ s Shell }

var errNoShell = errors.New("not available here")

func (sh shell) Platform() string                                      { return runtime.GOOS }
func (shell) OpenLogsDirectory() error                                 { return errNoShell }
func (shell) HelperStatus() (env.HelperStatus, error)                  { return env.HelperStatus{}, errNoShell }
func (shell) InstallHelper() (bool, error)                             { return false, errNoShell }
func (shell) AppIcon(string) []byte                                    { return nil }
func (shell) SaveFile(string, []byte, ...env.FileFilter) (bool, error) { return false, errNoShell }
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

var _ env.Shell = shell{}
