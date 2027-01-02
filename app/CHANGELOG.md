# Changelog

## 0.4.0

- The core is rewritten in Rust ([kiko-core-rs](https://github.com/getkiko/kiko-core-rs)). Your configuration carries over, and the old one is backed up. On the Mac we measured, connections open about as fast as before with about half the memory. On macOS, TUN needs the privileged helper updated; Kiko asks for it.
- The core has its own API and no Clash API or V2Ray API: external dashboards such as Yacd or Zashboard can no longer connect to it. Kiko's own pages do not need one.
- TUN has a single network stack, so the "stack" setting no longer does anything.
- Not in the new core yet, ignored with a line in the log: USB/IP sharing, Tailscale's SSH server, peer relay and system interface, kernel TLS, a fixed OpenConnect DTLS port and outdated OpenConnect encryption.
- Not in the new core, and refused when the configuration is applied: the Windows TLS engine, OpenConnect's Pulse, Juniper and GlobalProtect protocols, DERP services, certificates from Tailscale, a rule's network strategy and `refuse_local`. Stay on 0.3.4 if you need one of these.
- After an update whose helper was not installed, Kiko no longer runs the old core with the new configuration: the status card offers to update the components.
- When the core fails to start, the status card says why.
- Naive inbounds work; OpenVPN and OpenConnect keep their TLS settings.
- Usage goes on recording when its database is deleted while Kiko runs.
- The Mac menu bar has a Window menu, with the shortcuts to close and minimize.
- Going back to 0.3.4: if the core does not start, start it once more or apply the configuration again. Latency tests, rule sets and switching the mode may also need the configuration applied once.

## 0.3.4

- The app, kiko-server's messages and the website are in English, Simplified Chinese and Traditional Chinese. Settings → General chooses the app's language; it follows the system by default.
- DNS rules take the traffic conditions route rules have (ports, inbound, process, user, Wi-Fi, network type, interface addresses), and the query's client subnet and DNSSEC flag.
- SOCKS, HTTP and mixed inbounds can resolve domains first and always connect by IP.
- Inbounds other than TUN change without a restart, except Shadowsocks inbounds an API service manages.
- Switching an outbound no longer waits behind unrelated writes.
- The rule editor, the rule list and the topology note the conditions the core cannot check on this system. The first rule that needs the Wi-Fi state asks for a restart on Windows and Linux.
- Rules applied without a restart match at once when they are the first to use a rule set, and rule sets change together with the rules that use them.
- The DNS monitor names the node a group chose for a query.
- Subscriptions leave WireGuard nodes out, and refuse transports and TLS settings the core does not support instead of misreading them.
- Every proxy chain reads in traffic order, as a request goes: from this device outward, the hops, the server, then the group that chose it ("A → B → C → G"). This covers the Connections page (row, inspector, rule and chain), DNS queries, the routing tables, the topology preview, the policy test and the usage "Outbound chain" dimension. Usage history recorded before this is turned round once when kiko-server first opens it. The connections' JSON exports (the page's and the server's history) list `chainList` in traffic order too.
- An app may keep a shadow of an outbound, the outbound dialing through hops of its own: Kiko shows it by that outbound's name everywhere (pages, exports, logs), offers it nowhere and never renames the user's outbounds for it.
- "Test Exit" on a DNS query tests the server its queries left through, not the hop nearest this device.
- The core is based on sing-box 1.14.11, with its fixes for a TLS client authentication bypass, Taildrop symbolic links and paths in external UI archives. On macOS, TUN needs the privileged helper updated; Kiko asks for it.

## 0.3.0

First public release of Kiko: a desktop client based on sing-box for macOS and Windows, and `kiko-server`, a headless server for Linux that the desktop app manages remotely.

### Desktop app

- Native console drawn by MyGo on the GPU, with no webview or bundled web frontend.
- Overview with traffic charts, policy groups, unapplied changes and a Tailscale status card.
- "Apply without restart": configuration changes are applied to the running core in place; when a rule's outbound changes, you can choose to interrupt the connections it already carries.
- Configurable time zone for every timestamp and exported file name.
- Signed in-app updates, checked daily.

### Proxies and policy groups

- Subscriptions, inbounds, outbounds and endpoints as compact cards, with search, section jump and usage meters for subscriptions.
- Policy groups with manual, fastest, failover, load-balance and smart selection. Failed members are re-probed and failover returns to the preferred member once it recovers; nested groups fail over as a whole.
- Region detection from flag emoji, keyword-based member selection and a two-pane group editor that shows the final member list.
- Parallel latency tests from any server entry, with a unified latency mode that measures a warmed-up request.

### Routing and DNS

- Per-device routing with several profiles per device, preview on click and switch with confirmation.
- Topology view of devices, rules and outbounds, with live activity, path testing and the connections each rule currently carries.
- LAN scan that identifies devices by name, type and model, with device images.
- Linux per-device matching by MAC address or DHCP hostname, from the neighbor table and DHCP leases.
- DNS split rules that query several DNS servers in parallel, each with its own outbound, using the first valid answer.
- Rule sets as a settings page: browse and search contents (including very large sets), add or remove rules on top of any rule set, and create your own.
- Draggable and resizable columns in the rule tables, with unsaved-change protection in the rule editor.

### Monitoring

- Connections, rejected connections and DNS queries with faceted filters, grouping by domain or root domain, and jumps between connections, rules and DNS.
- Usage history recorded per minute, with grouping, cross-breakdowns, time ranges and CSV export.
- Process monitor with app, parent and flat grouping, per-process CPU, memory, energy, disk and network, and quit or reveal actions.
- Shared app icon cache across Connections, Processes and Usage.

### HTTPS inspection and scripting

- Opt-in HTTPS decryption for listed hosts, with built-in exclusions for banking and system services and automatic skipping of hosts that reject the certificate.
- Root certificate generated locally, with the private key in the system credential store (Keychain, DPAPI, Secret Service, or a 0600 file on headless hosts). Export as `.crt`, `.p12` or `.mobileconfig` and a time-limited LAN download page with QR code.
- HTTP/1.1, HTTP/2, gRPC, WebSocket and SSE with streaming preserved. QUIC is blocked for decrypted hosts so traffic falls back to TCP.
- HTTP request inspector with timing waterfall, headers and bodies, copy as cURL, edit and replay, and HAR 1.2 export. Optional on-disk capture with size limits and redaction of sensitive headers.
- Rewrites: URL reject and redirect, header rewrites, local mapping, body rewrites (regex and JSONPath) and internal host rewrites.
- Surge-compatible JavaScript scripts (request, response, generic, cron, rule and DNS) with editor, dry run, logs, storage and notifications.
- Modules: import a `.sgmodule` subset or `.kikomodule` after reviewing the hosts, scripts and rules they add; automatic update checks.

### Remote management

- `kiko-server` for Linux, installed with one command and managed with the `kiko` command (`pair`, `status`, `restart`, `logs`, `upgrade`, `uninstall`).
- Remote access over TLS with certificate pinning, one-time pairing codes and per-device tokens that can be revoked.
- Write operations are serialized across clients, with the current holder shown to other clients.
- `--auto-start` for unattended hosts, retrying until the core is running.

### Tailscale and devices

- Tailscale endpoint with browser or auth key login, network diagnostics, UDP path control through a proxy, Taildrop and SSH.
- USB/IP device export and import.

### Backup and sync

- End-to-end encrypted configuration backup and sync over WebDAV, S3 or a self-hosted Cloudflare KV Worker with multi-user access tokens.

### Platforms

- macOS (Apple silicon and Intel) with a privileged helper for TUN.
- Windows (x64 and ARM64) desktop app and portable server package.
- Linux server (x86_64 and ARM64) with system proxy support through GSettings.

### Known limitations

- The user interface is in Chinese only.
- The macOS app is ad-hoc signed and the Windows app is not code-signed.
- The local API has no access token; it listens on loopback only.
- Certificate installation and the LAN download page have not been verified on real Windows, Linux, iOS and Android devices.
