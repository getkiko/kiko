# Public packages

The packages here are for other projects to import, from the module
`github.com/getkiko/kiko/app/mygo`. They are under the GNU General Public
License v3.0 or later, like the rest of Kiko, and under the MIT License
too, as [LICENSE](LICENSE) says, with the app's packages `proxyui` links.

| Package | What it is |
| --- | --- |
| `jsv` | JSON values with JavaScript's coercions |
| `schema` | The sing-box field tables of every inbound, outbound, endpoint and service type: forms, visibility, validation; its texts go through `schema.SetLocalizer` |
| `subscription` | Share links (parse and format), the `Subscription-Userinfo` header, and a subscription converter (sing-box JSON, Clash YAML, share links) |
| `proxyui` | Kiko's editor of proxy subscriptions and nodes for another app's window: the cards, editors, add menu and clipboard import of Kiko's Components page, the proxy chain editor, and the library behind them (`NewDoc`, `Encode`, `Decode`, `Apply`, `SingBox`) |

## proxyui

`proxyui` draws with MyGo's `ui` package, so the app showing it builds
with the same MyGo version as Kiko (`go.mod`). Its package documentation
shows a host and its use; in short:

- The app keeps the library (`*proxyui.Doc`) and implements `Host`: the
  library, `Update` (check with `Apply`, store with `Encode`), `Fetch` (a
  GET returning the status, body and `Subscription-Userinfo` header),
  `Go` and `Toast`.
- Each frame it builds `Editor.View` where the cards go and
  `Editor.Overlays` outside any scrolling, with the same `Options`.
  `Options.Types` limits the outbound types; `NoChains`, `NoLatency`,
  `NoRegions`, `NoEnable`, `InlineTLS` and `OnePlatform` leave out what
  the app does not run.
- An app drawing its own title bar or sidebar keeps the editor's dialogs
  and popovers clear of them with `proxyui.SetInsets`.
- An app showing the editor inside a dialog of its own ignores that
  dialog's backdrop clicks while `proxyui.PopoversShown` grew since the
  dialog's last build: a press outside one of the editor's popovers closes
  it and goes on to what is under the pointer.
- `proxyui.ChainEditor` edits a chain of the library's outbounds that no
  outbound owns (`ChainOptions.NoTitle` drops its title under a label
  of the app's); `proxyui.SingBox` writes the outbounds to run.
- Messages come from Kiko's catalogs (`locales`), registered with
  MyGo's i18n as it links them: they follow `mygo.App.SetLocale`. Under
  `go test` they follow `MYGO_LOCALE`, Simplified Chinese when it is
  empty.

Its `TestDependencies` keeps the packages it links to those `LICENSE`
names.
