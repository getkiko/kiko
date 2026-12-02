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
	in := model.MakeInbound("socks", model.UniqueTag(tag, model.AllTags(doc)), doc.Platform, doc.IPv6Enabled)
	in.ID = id
	in.Fields["listen"] = "127.0.0.1"
	in.Fields["listen_port"] = float64(port)
	in.Fields["auth_enabled"] = true
	in.Fields["username"] = user
	in.Fields["password"] = pass
	return in
}

// NewPacketInbound is a packet inbound of doc: the core listens on the
// unix socket at path and takes the IP packets its peer (a virtual
// machine's network) sends, its flows entering the rules as any
// inbound's, with ID id and a tag from vm no other entry of doc has. mtu
// 0 is the core's 1500. Kiko lists it with the inbounds but offers it
// only to apps. It is not added to doc.
func NewPacketInbound(doc *Doc, id, vm, path string, mtu int) *Inbound {
	in := model.MakeInbound("packet", model.UniqueTag(vm, model.AllTags(doc)), doc.Platform, doc.IPv6Enabled)
	in.ID = id
	in.Fields["listen"] = path
	if mtu > 0 {
		in.Fields["mtu"] = float64(mtu)
	}
	return in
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
// without a page, as the page's Update does: fn changes a copy of the
// document as it shows on this computer's platform; the active profile's
// copy follows it, inline network and TLS fields move into the shared
// library, and a change breaking the document's references is refused.
// fn's error stops it, saving nothing. A server whose store holds no
// document yet gets the document of a first start for this computer
// (SeedDocument), changed by fn.
//
// When another client saved meanwhile, or holds the server's write gate,
// it reads the store again and calls fn anew, up to five times over about
// a second and a half: fn finds what it changes by ID, and changes it as
// the first time. It gives up after editTimeout, or as ctx ends. An error
// after a save may hide a save that took (a reply lost on the way): the
// caller reads the document again and finds its entries by ID. A document
// fn leaves as it was is not saved. It answers the document as stored;
// nothing is applied (ApplyDocument). Any goroutine.
func EditDocument(ctx context.Context, serverURL, token string, fn func(doc *Doc) error) (*Doc, error) {
	doc, _, err := editStore(ctx, serverURL, token, fn, false)
	return doc, err
}

// SeedDocument gives a server whose store holds no document yet the
// document of a first start for this computer, changed by fn before it is
// saved: an app removes there what it does not want, as the mixed inbound
// on 0.0.0.0:7890 a first start brings. A store holding a document stays
// as it is, and seeded is false. Any goroutine.
func SeedDocument(ctx context.Context, serverURL, token string, fn func(doc *Doc) error) (seeded bool, err error) {
	_, seeded, err = editStore(ctx, serverURL, token, fn, true)
	return seeded, err
}

// errSeeded stops SeedDocument on a store that holds a document.
var errSeeded = errors.New("the store holds a document")

// editTimeout bounds an edit with its tries.
const editTimeout = 30 * time.Second

func editStore(ctx context.Context, serverURL, token string, fn func(doc *Doc) error, seedOnly bool) (*Doc, bool, error) {
	ctx, cancel := context.WithTimeout(ctx, editTimeout)
	defer cancel()
	client := api.NewWith(serverURL, api.Options{Token: token})
	info, err := client.Info(ctx)
	if err != nil {
		return nil, false, err
	}
	platform := model.ServerPlatform(info.OS)
	for attempt := 0; ; attempt++ {
		remote, err := client.Store(ctx)
		if err != nil {
			return nil, false, err
		}
		edit, err := editedStore(remote, platform, fn, seedOnly)
		if errors.Is(err, errSeeded) {
			return nil, false, nil
		}
		if err != nil {
			return nil, false, err
		}
		if edit.unchanged {
			return edit.doc, false, nil
		}
		_, err = client.SaveStore(ctx, edit.value)
		var apiErr *api.Error
		switch {
		case err == nil:
			return edit.doc, edit.seeded, nil
		case errors.As(err, &apiErr) && (apiErr.Status == http.StatusConflict || apiErr.Status == http.StatusLocked) && attempt+1 < editAttempts:
			select {
			case <-ctx.Done():
				return nil, false, ctx.Err()
			case <-time.After(time.Duration(attempt) * 200 * time.Millisecond):
			}
		default:
			return nil, false, err
		}
	}
}

// edit is a store changed by editedStore.
type edit struct {
	// doc is the document saved; library the shared network library.
	doc     *Doc
	library []*model.NetworkConfig
	value   api.ServerStore
	seeded  bool
	// unchanged reports a store fn left as it was.
	unchanged bool
}

// storedDoc is the document remote holds: its active profile's, else its
// own; nil for none.
func storedDoc(remote api.ServerStore, profiles []*model.Profile) (*Doc, string) {
	active := ""
	if remote.ActiveProfileID != nil {
		active = *remote.ActiveProfileID
	}
	listed := false
	for _, p := range profiles {
		listed = listed || p.ID == active && active != ""
	}
	if !listed {
		active = ""
		if len(profiles) > 0 {
			active = profiles[0].ID
		}
	}
	for _, p := range profiles {
		if p.ID == active && p.Doc != nil {
			return model.Clone(p.Doc), active
		}
	}
	return model.DecodeDoc(remote.Doc), active
}

// editedStore is remote with its document changed by fn on platform, as
// the page's store keeps it. An empty store gets the document of a first
// start and its profile, as the page's first load makes them; seedOnly
// changes an empty store alone (errSeeded).
func editedStore(remote api.ServerStore, platform string, fn func(doc *Doc) error, seedOnly bool) (edit, error) {
	profiles := model.DecodeProfiles(remote.Profiles)
	doc, active := storedDoc(remote, profiles)
	seeded := doc == nil && len(profiles) == 0
	if seedOnly && !seeded {
		return edit{}, errSeeded
	}
	if doc == nil {
		doc = model.AddDNSPresets(model.EmptyDoc(platform))
	}
	if len(profiles) == 0 {
		profile := &model.Profile{ID: model.NewID("prof"), Name: locales.CommonUntitledConfig(), SavedAt: time.Now().UnixMilli(), Doc: model.Clone(doc)}
		profiles, active = []*model.Profile{profile}, profile.ID
	}
	var library []*model.NetworkConfig
	_ = json.Unmarshal(remote.NetworkConfigs, &library)
	before := fingerprint(doc, library)
	next := model.Clone(model.ProjectRuntimeDoc(doc, platform))
	if err := fn(next); err != nil {
		return edit{}, err
	}
	// Edits use this computer's defaults; the stored document keeps its
	// own platform.
	next.Platform = doc.Platform
	next, library = model.MigrateNetworkDoc(next, library, model.DefaultNetworkProfileName())
	if problems := emit.Emit(next, emit.Options{NetworkConfigs: library}).DependencyErrors; len(problems) > 0 {
		return edit{}, fmt.Errorf(locales.StoreErrDependenciesDetail(), store.ErrDependencies, problems[0])
	}
	for i, p := range profiles {
		if p.ID == active {
			copied := *p
			copied.Doc = model.Clone(next)
			copied.SavedAt = time.Now().UnixMilli()
			profiles[i] = &copied
		}
	}
	if library == nil {
		library = []*model.NetworkConfig{}
	}
	rawDoc, err := json.Marshal(next)
	if err != nil {
		return edit{}, err
	}
	rawProfiles, _ := json.Marshal(profiles)
	rawLibrary, _ := json.Marshal(library)
	value := api.ServerStore{Revision: remote.Revision, Doc: rawDoc, Profiles: rawProfiles, NetworkConfigs: rawLibrary, ActiveProfileID: &active}
	unchanged := !seeded && fingerprint(next, library) == before
	return edit{doc: next, library: library, value: value, seeded: seeded, unchanged: unchanged}, nil
}

// fingerprint tells a document and library apart from another.
func fingerprint(doc *Doc, library []*model.NetworkConfig) string {
	if library == nil {
		library = []*model.NetworkConfig{}
	}
	raw, _ := json.Marshal([]any{doc, library})
	return string(raw)
}

// ApplyDocument applies the document the kiko-server at serverURL holds
// to its core, the whole of it: what the user saved and did not apply yet
// too. It applies as the page's apply does: on this computer's platform,
// with its addresses and the shared library; live when live (an error
// RestartRequired tells a change that needs the core's services
// restarted), else restarting them, or for the core's next start while it
// is stopped. It answers the document applied, which the page takes with
// Components.NoteApplied. Any goroutine.
func ApplyDocument(ctx context.Context, serverURL, token string, live bool) (*Doc, error) {
	client := api.NewWith(serverURL, api.Options{Token: token})
	info, err := client.Info(ctx)
	if err != nil {
		return nil, err
	}
	platform := model.ServerPlatform(info.OS)
	remote, err := client.Store(ctx)
	if err != nil {
		return nil, err
	}
	stored, err := editedStore(remote, platform, func(*Doc) error { return nil }, false)
	if err != nil {
		return nil, err
	}
	if stored.seeded {
		return nil, errors.New("the server holds no document yet")
	}
	doc := model.ProjectRuntimeDoc(stored.doc, platform)
	addresses, err := client.LocalAddresses(ctx)
	if err != nil {
		return nil, err
	}
	if problem := model.TailscaleLimitError(doc); problem != "" {
		return nil, errors.New(problem)
	}
	result := emit.Emit(doc, emit.Options{NetworkConfigs: stored.library, LocalAddresses: addresses})
	if len(result.Errors) > 0 {
		return nil, errors.New(strings.Join(result.Errors, locales.CommonSemicolonSep()))
	}
	options := api.ApplyOptions{DisableTailscaleUDPDirect: model.TailscaleUDPDirectDisabled(doc), RuleMap: result.RuleMap, DNSRuleMap: result.DNSRuleMap}
	if live {
		_, err = client.ApplyLive(ctx, result.JSON, options)
	} else {
		_, err = client.Apply(ctx, result.JSON, options)
	}
	if err != nil {
		return nil, err
	}
	return doc, nil
}
