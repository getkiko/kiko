# Development guide

This guide covers building and running Kiko from source. For installing a release, see the [README](../README.md); for publishing one, see [RELEASING.md](../RELEASING.md).

## Prerequisites

- Go 1.27.3 or later. The toolchain is selected automatically from `go.work`.
- Git, with the `core` submodule checked out.
- macOS desktop builds: Xcode Command Line Tools.
- Android builds: the Android NDK.

```sh
git clone --recursive https://github.com/getkiko/kiko.git
cd kiko
git submodule update --init --recursive   # if the clone was not recursive
```

## Workspace layout

`go.work` ties the Go modules together:

| Module | Contents |
| --- | --- |
| `app` | `kiko-server`, the macOS privileged helper and supporting packages |
| `app/mygo` | The desktop app (see [app/mygo/README.md](../app/mygo/README.md)) |
| `core` | `kiko-core`, a sing-box fork; a submodule tracking the `kiko` branch of [getkiko/kiko-core](https://github.com/getkiko/kiko-core) |
| `scripts/release/site` | Generator for the download site |

The core is based on upstream sing-box plus Kiko's changes (HTTPS inspection, scripting, DNS monitoring, policy group selection modes, Burrow NAT traversal and others). Those changes are maintained in `getkiko/kiko-core`; this repository pins the exact commit through the submodule gitlink. The core's Go module path stays `github.com/sagernet/sing-box`, and it depends on [getkiko/burrow](https://github.com/getkiko/burrow) by version (see [RELEASING.md](../RELEASING.md#first-release)).

## Build and test

From the repository root:

```sh
make test        # app and desktop app tests
make core        # kiko-core from the submodule -> app/build/core/kiko-core
make macos-app   # core + Kiko.app
```

`make core` checks that the built binary reports the version recorded in the submodule. The core keeps the upstream version output (`sing-box version <x>`); kiko-server accepts it as is.

Build output lives under `app/build/`, which is ignored by Git:

| Path | Contents |
| --- | --- |
| `app/build/darwin-arm64/` | `Kiko.app` and the DMG (`darwin-amd64` on Intel Macs) |
| `app/build/core/` | `kiko-core` built from the workspace |
| `app/build/bin/` | Standalone `kiko-server` builds |
| `app/build/package-<os>-<arch>/` | Staging directories for platform packages |
| `app/build/deploy-<os>-<arch>/` | Binaries for direct deployment |
| `app/mygo/resources/<os>-<arch>/` | Desktop app resources staged by `make prepare` |

Platform archives are written to `app/build/`.

### kiko-server targets

Run these from `app/` (or with `make -C app`):

| Target | Result |
| --- | --- |
| `build` | `build/bin/kiko-server` for the host |
| `darwin-amd64`, `darwin-arm64`, `linux-amd64`, `linux-arm64`, `windows-amd64`, `windows-arm64` | Cross-compiled `kiko-server` in `build/bin/` |
| `package-linux` | `kiko-server-linux-{amd64,arm64}.tar.gz` with `kiko-core` and the scripts in `packaging/linux` |
| `package-windows` | `kiko-server-windows-{amd64,arm64}.zip` with `kiko-core.exe` and `start.cmd` |
| `package-macos` | `kiko-server-macos-{amd64,arm64}.tar.gz` without `kiko-core` |
| `oneclick-macos` | A package for the current Mac including `kiko-core` and `kiko-helper` (`KIKO_CORE=/path/to/kiko-core` to supply your own core) |
| `android-arm64` | `kiko-server` and `kiko-core` for Android in `build/deploy-android-arm64/` |
| `mygo-dev`, `mygo-app`, `mygo-test` | Shortcuts for `make -C mygo dev/build/test` |

### Android arm64

```sh
make -C app android-arm64
```

The NDK is picked up from the usual Android SDK locations on macOS and Linux. Both `kiko-server` and `kiko-core` (with the default build tags) are built. To choose the NDK and API level:

```sh
make -C app android-arm64 ANDROID_NDK=/absolute/path/to/ndk ANDROID_API=28
```

`ANDROID_CC` overrides the full path to the NDK compiler.

## Running kiko-server

```sh
kiko-server --core /path/to/kiko-core --data-dir ./data
```

| Flag | Meaning |
| --- | --- |
| `--core` | Absolute path to the `kiko-core` binary (required; `--sing-box` is still accepted) |
| `--listen` | Loopback address for local clients, default `127.0.0.1:9099`; only loopback addresses are accepted |
| `--remote-listen` | Enable remote TLS access on this address (for example `:9443`); persisted in `remote.json` |
| `--data-dir` | Data directory |
| `--auto-start` | Start the core on launch and keep retrying until stopped |
| `--privileged-helper` | Start the core through the macOS privileged helper |
| `--embedded` | Run for another app that shows Kiko's pages in its own window (see below); implies `--auto-start` |

`kiko-server pair` prints a one-time pairing string and code for adding the server to a desktop app.

A core kiko-server started itself is recorded in `runtime/core.pid` while it runs, with the kiko-server's process ID. A kiko-server starting on the same data directory first stops a core an earlier run left (killed or crashed), when that process still runs the data directory's runtime configuration and the kiko-server that started it no longer runs (a process whose command line names this data directory, or none and is a kiko-server, counts as it).

### Embedded mode

With `--embedded`, kiko-server serves another app (Kiko Space) that runs it, shows Kiko's Components page (`app/mygo/pkg/components`) and owns the machine's settings itself. It needs `--data-dir`, and a token of at least 16 characters in `KIKO_EMBEDDED_TOKEN`: every request carries it (`Authorization: Bearer <token>`), or is answered 401; the variable is removed from the environment the core starts with. The core starts at launch and is kept running. kiko-server sets no system proxy (it does not even restore one; a document inbound's `set_system_proxy` is left out), does not sync, takes no remote devices (`--remote-listen` and `--privileged-helper` are refused), never decrypts HTTPS (it never touches the desktop app's keychain entry for the root key) and runs no TUN inbound: the API answers 403 to changes of the system proxy, sync, remote access, HTTPS decryption and the sharing of USB devices (`/usbip/`) and files (`/taildrop/`), an apply with a TUN inbound fails with 422, and a configuration's `mitm` section is left out. `GET /api/v1/info` reports `capabilities.embedded`.

### Fragments

A fragment is a part of the running configuration another app keeps beside the document: its own inbounds, with the outbounds, DNS servers, rule sets and rules of the connections they take. Kiko Space keeps one per virtual machine.

| Request | Answer |
| --- | --- |
| `GET /api/v1/fragments` | `{"fragments": [status, …]}`, one status per saved fragment |
| `GET /api/v1/fragments/{name}` | The fragment as saved; 404 without one |
| `PUT /api/v1/fragments/{name}` | Saves the fragment and runs it |
| `DELETE /api/v1/fragments/{name}` | Removes the fragment and stops it; `deleted` is false when there was none |

A status is `{"name", "state", "reason", "missing"}`: `state` is `running` (merged into the configuration as it was put; whether the core itself runs is the `runtime` state), `refusing` (its inbounds refuse their connections), `left-out` (not in the configuration the core runs) or `pending` (no configuration applied yet); `reason` says why it does not run as it was put, and `missing` lists the tags it names that the applied configuration lacks. The `fragments` event (`GET /api/v1/events`) carries the same list as the stream connects and whenever the statuses change.

The body of a PUT has sing-box's sections and nothing else:

```json
{
  "inbounds": [{"type": "socks", "tag": "kfrag.vma.in", "listen": "127.0.0.1", "listen_port": 20000}],
  "outbounds": [{"type": "direct", "tag": "kfrag.vma.direct", "domain_resolver": "kfrag.vma.dns"}],
  "dns": {
    "servers": [{"type": "udp", "tag": "kfrag.vma.dns", "server": "1.1.1.1"}],
    "rules": [{"inbound": "kfrag.vma.in", "server": "kfrag.vma.dns"}]
  },
  "route": {
    "rules": [{"inbound": "kfrag.vma.in", "action": "route", "outbound": "proxy"}]
  }
}
```

- A name is 1 to 64 lowercase letters, digits and `_`. Every tag of fragment `<name>` starts with `kfrag.<name>.`; the document's tags may not start with `kfrag.`, and nothing of the document may name such a tag.
- A fragment has at least one inbound, no TUN inbound and none setting the system proxy; an inbound's `detour` names only the fragment's own inbounds, and no two inbounds of the fragments and the document listen on one port.
- It has no groups (`selector`, `urltest`): it names the document's. It has no fake IP DNS server. An outbound or DNS server naming its server by a domain name has its own `domain_resolver`, and a remote rule set its `download_detour`.
- It dials directly only through its own `direct` outbounds, on which kiko-server always sets `refuse_local` (this computer's own addresses refused after resolution; a core without the option fails the check, and the fragment is reduced). A fragment naming an outbound of the document that dials directly without `refuse_local` (a `direct` outbound, or a `selector` or `urltest` group holding one, however deep) refuses its connections; this is checked again with every apply of the document, and the fragment's status says why. Its rules never set `override_address`.
- Every route and DNS rule names some of the fragment's inbounds (`inbound`), is neither logical nor inverted, and runs no script.
- It may name the document's outbounds, endpoints, DNS servers and rule sets (`outbound`, `detour`, `endpoint`, `server`, `domain_resolver`, `rule_set`…), never another fragment's tags.

The fragments are merged into the configuration the core runs, never into the document: `config.json` and `GET /api/v1/config/applied` stay the document's. Their entries follow the document's; their rules come first, in the order of the fragments' names. Each fragment's route rules start with a rule refusing this computer itself (`127.0.0.0/8`, `::1`, `0.0.0.0/8`, `::`, their IPv4-mapped forms, `localhost` and `*.localhost`), then `{"inbound": [its inbounds], "action": "route-options", "mitm": "skip"}` (when the core decrypts HTTPS), and every route rule that routes carries `"mitm": "skip"`. A fragment whose last route or DNS rule does not take every connection of its inbounds (a rule matching on its inbounds alone with an action that ends the matching: `route`, `reject`, `hijack-dns`, `bypass` with an outbound; for DNS `route`, `reject`, `predefined`) gets one refusing them, and a guard refusing every fragment inbound stands before the document's rules, in route and DNS. The rule maps, connections and policy tests keep naming the document's rules by their own positions.

A fragment never fails the document's apply or the core's start. One naming a tag the applied document lacks is refused by its PUT (422); when a later apply drops the tag, it refuses its connections. When the core's check fails with the fragments and passes without them, each fragment joins as it was put if the check passes so, else refusing its connections, else not at all. A fragment whose inbounds cannot listen (a port the document or another process holds, over TCP and, for inbounds taking UDP, UDP, on both address families of an unspecified address; the running core's own ports aside) is left out, with the listen error as its reason. The search for the fragments a failing check is due to takes at most 15 seconds, and checks each configuration once.

A PUT or DELETE answers `{"applied": true, "live": true, "runtime": …}` once the core runs the change without a restart, `"restarted": true` when it needed its services restarted (kiko-server does it, as an apply does), and `"applied": false` while the core is stopped or before the first apply (the core runs the fragments as it starts). It fails with 400 for a body that is no fragment, 422 for a fragment refused (by the rules above, or by the core's check), 409 when the configuration is being applied or the running core cannot add and remove inbounds live (its live apply protocol is below 2: update kiko-core), and 500 for a failed apply; the fragments then stay as they were, but for a change the core took whose configuration file could not be saved.

Known limits:

- The rule refusing this computer matches destinations as the connection names them; a name that resolves to one of its addresses is refused by the direct outbounds' `refuse_local` (loopback, unspecified and this computer's interface addresses, after resolution).
- A fragment's proxy outbounds dial their own servers directly, without `refuse_local`: the app writing the fragment chooses those servers. So do the document's proxies a fragment names.
- DNS: the core's DNS cache is keyed by the DNS server (`dnsCacheKey` in the core's `dns/client.go` holds the server's tag and its network environment), so a fragment's own servers cache apart from the document's; `independent_cache` is deprecated in sing-box 1.14 and only reports that, so kiko-server does not set it. A fragment naming a DNS server of the document shares that server's answers, which are the same upstream's. Fake IPs are one store of the core: fragments have no fake IP server. The reverse mapping of answered addresses to names (`dns.reverse_mapping`, the document's option) is the router's one table: an address a fragment's query answered may name a connection of the document to the same address.
- The document's own pages and API see the fragments' connections: the connections list, close-all and usage include them. The policy groups the document's pages switch are the document's (a fragment has none).

### Unattended start

With `--auto-start`, kiko-server starts the core at launch. If the runtime configuration has not been generated yet, fails validation, or the process exits, the intent to run is kept and the start is retried with a back-off of up to 30 seconds. Stopping the core from the app cancels the retries for the current run; the next launch with `--auto-start` tries again. After a configuration is applied successfully, a waiting service starts on its next retry.

On Linux, `sudo ./install-service.sh` from the server package enables this flag on the systemd unit and restarts the service. Rerun it after updating the script to refresh `ExecStart`.

## Desktop app

```sh
make macos-app
```

This builds the core from the current `core` submodule, checks that the bundled core version matches the source, and writes the app to `app/build/darwin-$(go env GOHOSTARCH)/Kiko.app`. See [app/mygo/README.md](../app/mygo/README.md) for the desktop app itself.

The Clash API address and secret are generated the first time a configuration is applied and reused across later applies, core restarts and app restarts, so an open Connections workspace reconnects on its own once the core is running again.

Runtime data (including `cache.db`, the runtime configuration and logs) is stored in the user data directory:

```text
~/Library/Application Support/Kiko/kiko-server/
```

When the app starts the core it uses this writable directory as the working directory, since the app bundle's resources are read-only.

### TUN on macOS

On first launch the app offers to install a helper, and macOS asks for administrator approval. The installer copies `kiko-helper`, `kiko-core` and the launchd job to fixed locations:

```text
/Library/PrivilegedHelperTools/io.github.getkiko.kiko.helper
/Library/PrivilegedHelperTools/io.github.getkiko.kiko.core
/Library/LaunchDaemons/io.github.getkiko.kiko.helper.plist
```

The desktop app and kiko-server run as the logged-in user. The privileged helper only starts and stops the bundled core, which lets it create a `utun` interface while configuration and app state stay in the user's directory.

When the bundled core changes, the app prompts to reinstall the helper so the system copy stays in sync; it can also be reinstalled from the app menu.

## Windows

### Portable server package

```sh
make -C app package-windows
```

This produces `app/build/kiko-server-windows-amd64.zip` and `app/build/kiko-server-windows-arm64.zip`, each with `kiko-server.exe`, `kiko-core.exe` and `start.cmd`. Extract the archive for your architecture, run `start.cmd`, and connect from the Kiko app at `127.0.0.1:9099`. Configuration and logs are kept in `%APPDATA%\kiko-server`. Run `start.cmd` as administrator to use a TUN inbound.

### Desktop app

Prepare the `build/package-windows-{amd64,arm64}` binaries for the target architecture, then:

```sh
make -C app/mygo build TARGET_OS=windows TARGET_ARCH=amd64
```

The app is written to `app/build/windows-amd64/`. Keep `Kiko.exe` next to its `bin/` directory. On Windows the app uses the system title bar, and closing the last window quits it.

For TUN on Windows, DNS is configured on the TUN adapter by the core (sing-tun). With `auto_route` enabled and `dns_mode` at its default or `native`, an empty `dns_address` derives the DNS server from the TUN interface address; `dns_mode=disabled` turns this off. On macOS, kiko-server sets and restores the network service DNS itself.

### Manual test checklist

CI covers Windows console control events, restoring temporary registry proxy settings, and builds both architectures. Driver-level behavior needs a real Windows machine of each architecture:

1. Launch the desktop app and check that Settings shows the run privileges. A second launch focuses the existing window; with port 9099 taken, launch reports a port conflict.
2. Create or import a configuration, enable TUN with `auto_route`, clear `dns_address`, and apply. Check the TUN adapter DNS with `Get-DnsClientServerAddress`, then verify name resolution, proxied traffic, IPv4 and IPv6.
3. In the process picker, choose paths containing non-ASCII characters, spaces and parentheses. Check icons, path rules and actual traffic matching. Test Taildrop send, receive and open folder.
4. Record the initial system proxy, enable the mixed system proxy, then switch to PAC. Quit and check that the original value is restored and that `Get-Process kiko-core,kiko-server -ErrorAction SilentlyContinue` returns nothing. Relaunch and check that the configuration is kept.
5. Export and import a device over USB/IP, quit and check that the device is released, then relaunch and reconnect. Also try cancelling UAC, stop then restart, closing the last window, and quitting from the menu.

## Linux: per-device routing

In a routing rule's match conditions, add a source device and pick one or more devices by name, then choose the outbound. Matching uses the MAC address by default and can switch to the DHCP hostname; hostnames are case-sensitive and devices with the same name match together. Device labels are part of the configuration, so they are backed up and synced with it. Exported sing-box configurations use `source_mac_address` or `source_hostname`.

The device list merges the neighbor table of the server's network namespace with DHCP leases, read when the picker opens or on refresh. On OpenWrt `/tmp/dhcp.leases` is detected by default; on other distributions the common ISC dhcpd and Kea lease paths are checked. Additional lease files can be listed (one absolute path per line) under device discovery on the routing page; they are also exported as `route.dhcp_lease_files` so the core can use them for matching. The list is available while the core is stopped.

Each device shows whether it came from the neighbor table or a DHCP lease. When a device disappears temporarily, the selected identifier and saved name are kept. Per-device routing works when LAN traffic is forwarded through the host with the source address preserved; which traffic is captured depends on the inbounds and system routes. Wi-Fi devices that use a fixed private MAC address keep a stable identity.

The discovery API is `GET /api/v1/lan-devices`, with repeatable `lease_file` query parameters. The response contains `devices` (MAC, DHCP hostname, IP addresses and source) and `warnings`. `capabilities.lanDevices` in `GET /api/v1/info` reports whether automatic discovery is available; on other platforms it is off, and existing rules can still be viewed and edited by hand.

## Process monitor

See [app/PROCESS_MONITOR.md](../app/PROCESS_MONITOR.md) for the process monitor's behavior, metrics, platform collectors and HTTP API.

## Self-hosted sync

See [app/syncworker/README.md](../app/syncworker/README.md) for deploying the Cloudflare Worker sync backend.
