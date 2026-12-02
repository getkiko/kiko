// Package proxyui is Kiko's editor of proxy subscriptions and nodes, for
// other apps to show as Kiko's Components page does: the subscription
// cards and editor (fetching a subscription, its traffic and expiry,
// "Update now"), the outbound cards with their add menu (by type) and
// clipboard import, the outbound editor, and the proxy chain editor.
//
// The library is a Doc: its outbounds (the nodes added by hand and those
// subscriptions brought) and its subscriptions. The app keeps it: it
// stores it with Encode and Decode, checks each change with Apply, and
// turns the outbounds it runs into sing-box outbounds with SingBox.
//
// The app hands the editor a Host on every call: the library, its
// changes, the download of a subscription, work off the UI thread and
// toasts. Options choose what shows.
//
// # Usage
//
//	type library struct {
//		doc  *proxyui.Doc // proxyui.NewDoc("linux"), or Decode of the saved file
//		path string
//	}
//
//	func (l *library) Doc() *proxyui.Doc { return l.doc }
//
//	func (l *library) Update(fn func(*proxyui.Doc)) error {
//		next, err := proxyui.Apply(l.doc, fn)
//		if err != nil {
//			return err
//		}
//		data, err := proxyui.Encode(next)
//		if err != nil {
//			return err
//		}
//		if err := writeFileAtomic(l.path, data, 0o600); err != nil {
//			return err
//		}
//		l.doc = next
//		return nil
//	}
//
//	func (l *library) Fetch(ctx context.Context, url string, headers map[string]string) (proxyui.FetchResult, error) {
//		// GET url with headers: the status, the body and the
//		// Subscription-Userinfo response header.
//	}
//
//	func (l *library) Go(work func(context.Context), done func()) {
//		go func() { work(appContext); postToUIThread(done) }()
//	}
//
//	func (l *library) Toast(msg string) { showToast(msg) }
//
//	var editor proxyui.Editor
//	options := proxyui.Options{Columns: 2, Types: []string{"vless", "trojan", "shadowsocks"},
//		NoChains: true, NoLatency: true, NoRegions: true, NoEnable: true, InlineTLS: true, OnePlatform: true}
//
//	// In the view:
//	ui.Scroll(c).Children(func() {
//		editor.View(c, lib, options)
//		// Shown in traffic order, as Kiko shows a chain: for the
//		// chain [A, B] (A nearest this Mac) it reads
//		// "This Mac → A → B → + Add → VM exit".
//		proxyui.ChainEditor(c, "exit-chain", lib.Doc(), &vm.Chain, proxyui.ChainOptions{
//			Start: "This Mac", End: "VM exit", Max: 8})
//	})
//	editor.Overlays(c, lib, options)
//
//	// When the virtual machine starts:
//	outbounds, err := proxyui.SingBox(lib.Doc(), vm.Chain)
//
// Escape and a click outside close the editor's dialogs; while
// editor.Open() a sheet around it leaves Escape to them. A press outside
// one of the popovers (menus, pickers, confirmations, the chain's "+ Add")
// closes it and goes on to what is under the pointer: a dialog of the
// app's own under it keeps that click from closing it too while
// PopoversShown grew since its last build. The dialogs center in the
// window: an app drawing its own title bar or sidebar keeps them clear of
// those with SetInsets.
//
// # Language
//
// The editor says its messages with Kiko's catalogs (package locales),
// which linking it registers with mygo's i18n: they follow the language
// the app sets with mygo.App.SetLocale (en, zh-Hans or zh-Hant). Under
// go test, without a locale set by package mygo, they follow MYGO_LOCALE,
// which Kiko's catalogs set to zh-Hans when it is empty: a test of
// another app that reads English texts sets it to en (os.Setenv in
// TestMain, or go test with MYGO_LOCALE=en). Linking proxyui also
// installs the localizer of package schema (schema.SetLocalizer): an app
// must not install another.
//
// # Threading
//
// Every Host method is called on the UI thread but Fetch, which runs in
// Go's work. Keep the Editor between frames; its zero value is ready.
package proxyui
