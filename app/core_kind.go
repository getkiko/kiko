package main

import (
	"errors"
	"strings"
)

// The app runs with either of two cores: the Go one, a sing-box fork, and
// the one rewritten in Rust. The Rust core has no Clash API; what the app
// asked it for goes through the core's gRPC API (coreapi). Which core this
// is is read once at startup from the output of `kiko-core version`, and
// never guessed from a failed call.

// rustCorePrefix begins the version output of the Rust core. The Go core
// keeps the upstream one, "sing-box version <x>".
const rustCorePrefix = "kiko version "

// isRustCore reports whether version is the Rust core's version output.
func isRustCore(version string) bool { return strings.HasPrefix(version, rustCorePrefix) }

// coreFeatures are the parts of the core the app offers only when the
// core has them.
type coreFeatures struct {
	clashMetrics, tailscale bool
	// usbip is a core with the USB/IP services, usbipDevices one that can
	// use this machine's own USB devices with them.
	usbip, usbipDevices bool
	// The Tailscale functions beyond the endpoint itself.
	taildrop, tailscaleSSH, tailscaleDiagnostics bool
}

// rustCoreFeatures are the parts the Rust core has. The app's buttons
// follow it: turn a feature on here once the core implements it.
var rustCoreFeatures = coreFeatures{
	tailscale: true, taildrop: true, tailscaleSSH: true, tailscaleDiagnostics: true,
}

// features are the parts the core has. The Go core lists its build tags.
func (s *server) features() coreFeatures {
	if s.rustCore {
		return rustCoreFeatures
	}
	return coreFeatures{
		clashMetrics: strings.Contains(s.sbVersion, "with_clash_api"),
		usbip:        strings.Contains(s.sbVersion, "with_usbip"),
		tailscale:    strings.Contains(s.sbVersion, "with_tailscale"),
		// Every Go core released with these app versions has them.
		usbipDevices: true, taildrop: true, tailscaleSSH: true, tailscaleDiagnostics: true,
	}
}

// clashOnly reports a Go core without the gRPC API service (sing-box
// before 1.14), which is controlled through its Clash API alone.
func (s *server) clashOnly() bool { return !s.rustCore && !s.apiSupported() }

// coreNotReady answers a request the core cannot take yet: it is stopped,
// still starting, or the app is connecting to it.
const coreNotReady = "The core is not ready yet; try again later"

// errCoreOutdated is a privileged component holding the other kind of core
// than the app's: after an update that was put off, or a return to an older
// app.
var errCoreOutdated = errors.New("The core in the privileged components is outdated; update them to start it")

// staleCoreLog notes an installed core that is an older version of the
// app's kind, which runs all the same.
const staleCoreLog = "[kiko] The core in the privileged components is an old version; update them when convenient"

// privilegedCoreError is why the privileged helper must not start or reload
// its core, nil when it may or the server does not use it; stale tells that
// the installed core is another version than the app's.
func (s *server) privilegedCoreError() (stale bool, err error) {
	if !s.usePrivilegedHelper {
		return false, nil
	}
	return requireCurrentCore(s.sbVersion)
}

// proxyWouldDangle tells that the core is not running and must not be
// started, so the system proxy must not point at it.
func (s *server) proxyWouldDangle() bool {
	s.mu.Lock()
	running := s.cmd != nil || s.helperPID > 0
	s.mu.Unlock()
	if running {
		return false
	}
	_, err := s.privilegedCoreError()
	return err != nil
}

// versionLine is the first line of a core's version output, which tells
// its kind and build.
func versionLine(output string) string {
	line, _, _ := strings.Cut(output, "\n")
	return strings.TrimSpace(line)
}
