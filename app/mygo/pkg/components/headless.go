package components

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/getkiko/kiko/app/mygo/internal/api"
	"github.com/getkiko/kiko/app/mygo/internal/emit"
	"github.com/getkiko/kiko/app/mygo/internal/model"
	"github.com/getkiko/kiko/app/mygo/internal/store"
	"github.com/getkiko/kiko/app/mygo/locales"
)

// Inbound is an inbound of the document: its ID, which the document keeps
// across renames, its tag, type and schema fields.
type Inbound = model.Inbound

// NewInboundID is a new inbound ID, as Kiko gives one.
func NewInboundID() string { return model.NewID("in") }

// NewSocksInbound is a SOCKS inbound of doc, made as Kiko's Inbounds
// section makes one: listening on 127.0.0.1:port, taking only user with
// pass, with ID id and a tag from tag no other entry of doc has (Kiko's
// tags are unique across inbounds, outbounds, endpoints and DNS servers).
// It is not added to doc.
func NewSocksInbound(doc *Doc, id, tag string, port int, user, pass string) *Inbound {
	in := model.MakeInbound("socks", model.UniqueTag(tag, documentTags(doc)), doc.Platform, doc.IPv6Enabled)
	in.ID = id
	in.Fields["listen"] = "127.0.0.1"
	in.Fields["listen_port"] = float64(port)
	in.Fields["auth_enabled"] = true
	in.Fields["username"] = user
	in.Fields["password"] = pass
	return in
}

// documentTags are the tags of doc's inbounds, outbounds, endpoints and
// DNS servers.
func documentTags(doc *Doc) []string {
	var tags []string
	for _, in := range doc.Inbounds {
		tags = append(tags, in.Tag)
	}
	for _, o := range doc.Outbounds {
		tags = append(tags, o.Tag)
	}
	for _, e := range doc.Endpoints {
		tags = append(tags, e.Tag)
	}
	for _, s := range doc.DNS.Servers {
		tags = append(tags, s.Tag)
	}
	return tags
}

// InboundTags are the tags the core runs doc's enabled inbounds under, by
// the inbounds' IDs, as applying doc names them.
func InboundTags(doc *Doc) map[string]string {
	if doc == nil {
		return map[string]string{}
	}
	return emit.EmittedTags(doc).Inbounds
}

// editAttempts bounds EditDocument's tries while other clients save.
const editAttempts = 5

// EditDocument changes the document of the kiko-server at serverURL
// without a page: it reads the server's store, hands fn a copy of the
// document, checks it as the page's Update does and saves it, reading
// again and calling fn anew when another client saved meanwhile. fn's
// error stops it, saving nothing. It answers the document saved; nothing
// is applied (ApplyDocument). Any goroutine.
func EditDocument(ctx context.Context, serverURL, token string, fn func(doc *Doc) error) (*Doc, error) {
	client := api.NewWith(serverURL, api.Options{Token: token})
	for attempt := 0; ; attempt++ {
		remote, err := client.Store(ctx)
		if err != nil {
			return nil, err
		}
		next, value, err := editedStore(remote, fn)
		if err != nil {
			return nil, err
		}
		_, err = client.SaveStore(ctx, value)
		var apiErr *api.Error
		switch {
		case err == nil:
			return next, nil
		case errors.As(err, &apiErr) && (apiErr.Status == http.StatusConflict || apiErr.Status == http.StatusLocked) && attempt+1 < editAttempts:
			// Another client saved, or holds the server's write gate: try
			// again on what it saved.
			select {
			case <-ctx.Done():
				return nil, ctx.Err()
			case <-time.After(time.Duration(attempt) * 200 * time.Millisecond):
			}
		default:
			return nil, err
		}
	}
}

// editedStore is remote with its document changed by fn, as the page's
// store keeps it: the active profile's copy follows the document, inline
// network and TLS fields move into the shared library.
func editedStore(remote api.ServerStore, fn func(doc *Doc) error) (*Doc, api.ServerStore, error) {
	profiles := model.DecodeProfiles(remote.Profiles)
	active := ""
	if remote.ActiveProfileID != nil {
		active = *remote.ActiveProfileID
	}
	if !profileListed(profiles, active) {
		active = ""
		if len(profiles) > 0 {
			active = profiles[0].ID
		}
	}
	var doc *Doc
	for _, p := range profiles {
		if p.ID == active && p.Doc != nil {
			doc = model.Clone(p.Doc)
		}
	}
	if doc == nil {
		doc = model.DecodeDoc(remote.Doc)
	}
	if doc == nil {
		doc = model.EmptyDoc("")
	}
	var library []*model.NetworkConfig
	_ = json.Unmarshal(remote.NetworkConfigs, &library)
	next := model.Clone(doc)
	if err := fn(next); err != nil {
		return nil, api.ServerStore{}, err
	}
	next.Platform = doc.Platform
	next, library = model.MigrateNetworkDoc(next, library, model.DefaultNetworkProfileName())
	if problems := emit.Emit(next, emit.Options{NetworkConfigs: library}).DependencyErrors; len(problems) > 0 {
		return nil, api.ServerStore{}, fmt.Errorf(locales.StoreErrDependenciesDetail(), store.ErrDependencies, problems[0])
	}
	for i, p := range profiles {
		if p.ID == active {
			copied := *p
			copied.Doc = model.Clone(next)
			copied.SavedAt = time.Now().UnixMilli()
			profiles[i] = &copied
		}
	}
	if profiles == nil {
		profiles = []*model.Profile{}
	}
	if library == nil {
		library = []*model.NetworkConfig{}
	}
	rawDoc, err := json.Marshal(next)
	if err != nil {
		return nil, api.ServerStore{}, err
	}
	rawProfiles, _ := json.Marshal(profiles)
	rawLibrary, _ := json.Marshal(library)
	value := api.ServerStore{Revision: remote.Revision, Doc: rawDoc, Profiles: rawProfiles, NetworkConfigs: rawLibrary}
	if active != "" {
		value.ActiveProfileID = &active
	}
	return next, value, nil
}

func profileListed(profiles []*model.Profile, id string) bool {
	for _, p := range profiles {
		if p.ID == id && id != "" {
			return true
		}
	}
	return false
}

// ApplyDocument applies doc, or the server's document when doc is nil, to
// the core of the kiko-server at serverURL, as the page's apply does: with
// the server's addresses and shared library, live when live (an error
// RestartRequired tells a change that needs the core's services
// restarted), else restarting them, or for the core's next start while it
// is stopped. Any goroutine.
func ApplyDocument(ctx context.Context, serverURL, token string, doc *Doc, live bool) error {
	client := api.NewWith(serverURL, api.Options{Token: token})
	remote, err := client.Store(ctx)
	if err != nil {
		return err
	}
	if doc == nil {
		doc, _, err = editedStore(remote, func(*Doc) error { return nil })
		if err != nil {
			return err
		}
	}
	var library []*model.NetworkConfig
	_ = json.Unmarshal(remote.NetworkConfigs, &library)
	addresses, _ := client.LocalAddresses(ctx)
	if problem := model.TailscaleLimitError(doc); problem != "" {
		return errors.New(problem)
	}
	result := emit.Emit(doc, emit.Options{NetworkConfigs: library, LocalAddresses: addresses})
	if len(result.Errors) > 0 {
		return errors.New(strings.Join(result.Errors, locales.CommonSemicolonSep()))
	}
	options := api.ApplyOptions{DisableTailscaleUDPDirect: tailscaleUDPDirectDisabled(doc), RuleMap: result.RuleMap, DNSRuleMap: result.DNSRuleMap}
	if live {
		_, err = client.ApplyLive(ctx, result.JSON, options)
	} else {
		_, err = client.Apply(ctx, result.JSON, options)
	}
	return err
}

// tailscaleUDPDirectDisabled reports a Tailscale endpoint that turns off
// direct UDP, a runtime option sent with the configuration.
func tailscaleUDPDirectDisabled(doc *Doc) bool {
	for _, e := range doc.Endpoints {
		if e.Enabled && e.Type == "tailscale" && e.Fields["disable_udp_direct"] == true {
			return true
		}
	}
	return false
}
