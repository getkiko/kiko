package main

import (
	"crypto/subtle"
	"errors"
	"net/http"
	"strings"
)

// kiko-server --embedded runs for another app that shows Kiko's pages in
// a window of its own and owns the machine's settings itself: the core
// starts on launch (--auto-start), and kiko-server never sets the system
// proxy, syncs, listens for remote devices, decrypts HTTPS (the root key's
// credential store entry is the desktop app's) or runs a TUN inbound. The
// API refuses those features; a configuration with a TUN inbound fails its
// apply, and its HTTPS decryption section is left out.

// embeddedTokenEnv holds the token every request to an embedded server
// carries (Authorization: Bearer): the fragments' connections reach this
// computer's loopback addresses only through the app's own rules, and a
// process of another user may reach them anyway.
const embeddedTokenEnv = "KIKO_EMBEDDED_TOKEN"

// requireToken answers 401 to a request without token.
func requireToken(token string, next http.Handler) http.Handler {
	want := []byte("Bearer " + token)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if subtle.ConstantTimeCompare([]byte(r.Header.Get("Authorization")), want) != 1 {
			w.Header().Set("WWW-Authenticate", "Bearer")
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		next.ServeHTTP(w, r)
	})
}

// errEmbeddedFeature answers a request for a feature an embedded server
// leaves to its app.
var errEmbeddedFeature = errors.New("Not available in embedded mode")

// embeddedRefused are the paths whose changes an embedded server refuses:
// the system proxy, sync, remote access, HTTPS decryption, and sharing
// USB devices and files.
var embeddedRefused = []string{"/api/v1/system-proxy", "/api/v1/sync/", "/api/v1/remote", "/api/v1/mitm/",
	// Sharing this computer's devices and files.
	"/api/v1/usbip/", "/api/v1/taildrop/"}

// refuseEmbedded answers 403 to the changes of embeddedRefused while the
// server is embedded; reads still answer, with nothing set.
func (s *server) refuseEmbedded(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if s.embedded && r.Method != http.MethodGet && embeddedRefusedPath(r.URL.Path) {
			writeJSON(w, http.StatusForbidden, map[string]any{"error": errEmbeddedFeature.Error()})
			return
		}
		next.ServeHTTP(w, r)
	})
}

func embeddedRefusedPath(path string) bool {
	for _, prefix := range embeddedRefused {
		if path == strings.TrimSuffix(prefix, "/") || strings.HasPrefix(path, prefix) {
			return true
		}
	}
	return false
}

// errEmbeddedTUN refuses a configuration with a TUN inbound.
var errEmbeddedTUN = errors.New("TUN is not available in embedded mode")

// checkEmbeddedConfig makes config one an embedded server runs: a TUN
// inbound refuses it, and its HTTPS decryption section is left out.
func (s *server) checkEmbeddedConfig(config map[string]any) error {
	if !s.embedded {
		return nil
	}
	inbounds, _ := config["inbounds"].([]any)
	for _, item := range inbounds {
		inbound, ok := item.(map[string]any)
		if !ok {
			continue
		}
		if inbound["type"] == "tun" {
			return &configError{errEmbeddedTUN}
		}
		if _, ok := inbound["set_system_proxy"]; ok {
			delete(inbound, "set_system_proxy")
			if s.logs != nil {
				s.logs.add("[kiko] The system proxy is not set in embedded mode, setting ignored")
			}
		}
	}
	if _, ok := config["mitm"]; ok {
		delete(config, "mitm")
		if s.logs != nil {
			s.logs.add("[kiko] HTTPS decryption is not available in embedded mode, setting ignored")
		}
	}
	return nil
}

// configError is a configuration the server refuses to run, answered
// 422 by the apply that posted it.
type configError struct{ err error }

func (e *configError) Error() string { return e.err.Error() }
func (e *configError) Unwrap() error { return e.err }

// embeddedSecretStore is an embedded server's credential store: none.
type embeddedSecretStore struct{}

func (embeddedSecretStore) Load() ([]byte, error) { return nil, errSecretNotFound }
func (embeddedSecretStore) Save([]byte) error     { return errEmbeddedFeature }
func (embeddedSecretStore) Delete() error         { return nil }
