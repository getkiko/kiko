# Public packages

The packages here are for other projects to import, from the module
`github.com/getkiko/kiko/app/mygo`. They are under the GNU General Public
License v3.0 or later, like the rest of Kiko, and under the MIT License
too, as [LICENSE](LICENSE) says, with the app's packages `proxyui`,
`components` and `connections` link.

| Package | What it is |
| --- | --- |
| `jsv` | JSON values with JavaScript's coercions |
| `schema` | The sing-box field tables of every inbound, outbound, endpoint and service type: forms, visibility, validation; its texts go through `schema.SetLocalizer` |
| `subscription` | Share links (parse and format), the `Subscription-Userinfo` header, and a subscription converter (sing-box JSON, Clash YAML, share links) |
| `proxyui` | Kiko's editor of proxy subscriptions and nodes for another app's window: the cards, editors, add menu and clipboard import of Kiko's Components page, the proxy chain editor, and the library behind them (`NewDoc`, `Encode`, `Decode`, `Apply`, `SingBox`) |
| `components` | Kiko's Components and Routing pages for another app's window, showing a kiko-server's document (`kiko-server --embedded`): subscriptions, outbounds, policy groups and rules, with an apply bar; and the document edited and applied without a page |
| `connections` | Kiko's Connections page for another app's window, showing a kiko-server's connections and DNS queries (`kiko-server --embedded`), optionally its HTTP requests |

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

## components

`components` shows the Components page of a kiko-server the app runs
(`kiko-server --embedded`), read and saved through its API. Its
package documentation shows a host; in short:

- `components.New(components.Options{ServerURL: …, Token: …})` once (`Token` is the server's `KIKO_EMBEDDED_TOKEN`); each frame
  the window calls `View` where the page goes, or `Frame` while the page
  is not shown, also while it is inactive.
- `SetActive` follows whether the page shows: the server's event stream
  and the page's polling run only while it does.
- Under the page, an apply bar applies the document live; a change the
  core can only take with a restart asks before restarting.
- `Doc`, `Update` (with the save's outcome) and `OnChange` read and change the document (an import
  of the app's own library, a picker of outbounds); `OutboundTags` names
  the tags the core runs the outbounds under, by their IDs.
- It shows neither endpoints (the package endpoints is not linked) nor,
  with `Options.NoInbounds`, inbounds.
- `RoutingView` and `SetRoutingActive` show Kiko's Routing page of the
  same document with the same apply bar; its devices show their type's
  icon (the device pictures, `deviceimg`, are not linked), and its links
  to Connections lead to the app's own page (`Options.Pages` with
  `PageConnections`, `Options.Navigate`, which hands the link's argument
  to `pkg/connections`' `Page.Open`) or are left out.
- Without a page, `SeedDocument` gives an empty server this computer's
  first-start document changed by the app's seed (it removes there what
  it does not want, as the mixed inbound on 0.0.0.0:7890); the same seed
  as `Options.Seed` serves the page's first load, so the store gets it
  whichever saves first. `EditDocument` changes the document on this
  computer's platform, saving only a change: when another client saved
  meanwhile or holds the write gate, it reads again and calls its
  function again, up to five times over about a second and a half and
  within 30 seconds, so the function finds its entries by ID.
  `ApplyDocument` applies the whole stored document, the user's saved
  and not yet applied changes too, live or restarting the core's
  services. An app keeps inbounds of its own in the document with
  `NewSocksInbound` or `NewPacketInbound` (IP packets over a unix
  socket, as a virtual machine's network hands them; Kiko's constructors,
  a unique tag) and
  `NewInboundID`, and finds their tags with `InboundTags`. A page shown
  meanwhile takes `Reread` after an edit and `NoteApplied` with the
  applied document, and whether it was live, after an apply.
- An app routing its inbounds itself writes Kiko's own model:
  `NewInboundRule` is a rule of one inbound in the scope matched before
  every device (after Kiko's sniffing and DNS hijack), `SetRuleTarget`
  sends it to an outbound or Kiko's reject (`RejectTarget`), and
  `TargetProblem` says, as an apply would, why a target cannot take it.
  `NewSocksOutbound` and `ChainedCopy` make nodes and chains as Kiko's
  editors do; `OutboundSelect` is Kiko's outbound picker, in Kiko's
  theme, with the reject action offered when asked.
- An app sending an inbound's DNS queries itself does it as Kiko's DNS
  editor: `ParseDNSAddress` reads an address (a bare one is UDP),
  `NewDNSServer` makes a server without a detour (append it after the
  document's servers), `NewInboundDNSRule` matches the inbound before
  every device and `SetDNSRuleTarget` asks the server through an
  outbound (the rule's detour) or refuses (`RejectTarget`);
  `DNSTargetProblem` says why a target cannot take it.
- An app chaining an exit for itself keeps a shadow of it:
  `VirtualOutbound` is the exit as it is now through the app's hops,
  hidden (`IsHidden`, `SetHidden`) and recording its exit (`VirtualOf`).
  A shadow has the exit's name: Kiko shows it by the exit's tag now
  wherever it shows it, its tag clashes with none of the user's, the
  configuration gives it a tag of its own that holds its ID and the
  exit's tag (`ShadowTag`, read by `ShadowOf`: "⇢<id> <exit>", a mark no
  tag of the user's may start with), and several may shadow one exit. Kiko emits it after every other outbound and
  offers it nowhere. `TakesChain` says whether an outbound can be the
  exit of a chain, and `ChainEditor` is Kiko's chain editor for the hops
  of an exit (`NoTitle` under a label of the host's).

Its `TestDependencies` keeps the packages it links to those `LICENSE`
names.

## connections

`connections` shows the Connections page of a kiko-server the app runs:
the Network Connections and DNS Queries monitors, with their filters,
groups and inspectors, and the HTTP Requests monitor unless
`Options.NoHTTP`. Its package documentation shows a host; in short:

- `connections.New(connections.Options{ServerURL: …, Token: …})` once;
  `View`, `Frame`, `SetActive`, `Reconfigure` and `Close` as
  `components`. A hidden page polls nothing and follows no stream.
- `Options.TagName` names inbounds, outbounds and DNS servers (a virtual
  machine's inbound by the machine's name) in the list, the filters, the
  rules, the hops of connection and DNS chains, the DNS resolvers and
  parallel servers, and the inspectors; the filters keep the tags as
  their values. Sorting the inbound column by name sorts each page the
  server sends, which sorts by tag across pages.
  `InboundTitle` retitles the inbounds (fixed at `New`: make the page
  again after a language change), `DefaultColumns` chooses the
  first columns, `NoFavicons` leaves out website icons, `PrefsPath`
  keeps the view's preferences.
- The page links to no other page: links to Routing, Processes, Usage
  and Settings are plain text, and "Add to rule", the rewrite actions
  and exports are left out.
- In a window narrower than 800 DIPs its filters and inspector open as
  panels at the window's edges, inside the insets `proxyui.SetInsets`
  keeps.

Its `TestDependencies` keeps the packages it links to those `LICENSE`
names.
