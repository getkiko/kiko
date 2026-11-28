package proxyui

import (
	"github.com/egoist/mygo/ui"
	"github.com/getkiko/kiko/app/mygo/internal/forms"
	"github.com/getkiko/kiko/app/mygo/internal/kit"
	"github.com/getkiko/kiko/app/mygo/internal/model"
	"github.com/getkiko/kiko/app/mygo/internal/nodeview"
	"github.com/getkiko/kiko/app/mygo/locales"
	"github.com/getkiko/kiko/app/mygo/pkg/schema"
	"github.com/getkiko/kiko/app/mygo/pkg/subscription"
)

// outEditor is the dialog adding or editing an outbound that is not a
// policy group: the name, the protocol form and the proxy chain. It edits
// a copy, saved by Save.
type outEditor struct {
	e      *Editor
	open   bool
	isNew  bool
	draft  *Outbound
	tried  bool
	remove kit.ConfirmState
	// form is the form's last report.
	form forms.Result
	// generation keys the form, so each opening starts fresh.
	generation int
}

func (e *outEditor) start(o *Outbound, isNew bool) {
	e.close()
	e.open, e.isNew, e.draft, e.tried = true, isNew, o, false
	e.remove = kit.ConfirmState{}
	e.form = forms.Result{Valid: true}
	e.generation++
	e.e.beginEdit()
}

// openAdd starts a new outbound of typ.
func (e *outEditor) openAdd(typ string) {
	e.start(model.MakeOutbound(typ, model.GroupModeDefaultName(typ)), true)
}

// openDraft edits an outbound not in the library yet, as an import.
func (e *outEditor) openDraft(o *Outbound) { e.start(o, true) }

func (e *outEditor) openEdit(doc *Doc, id string) {
	for _, o := range doc.Outbounds {
		if o.ID == id {
			e.start(model.Clone(o), false)
			return
		}
	}
}

func (e *outEditor) close() {
	if !e.open {
		return
	}
	e.open, e.draft = false, nil
	e.e.endEdit()
}

// onChange keeps REALITY's uTLS on: enabling REALITY enables uTLS with
// the chrome fingerprint, and uTLS cannot be turned off under it.
func (e *outEditor) onChange(key string, value any) {
	f := e.draft.Fields
	if key == "tls.reality.enabled" && value == true {
		f["tls.utls.enabled"] = true
		if s, _ := f["tls.utls.fingerprint"].(string); s == "" {
			f["tls.utls.fingerprint"] = "chrome"
		}
	}
	if key == "tls.utls.enabled" && value != true && f["tls.reality.enabled"] == true {
		f["tls.utls.enabled"] = true
		e.e.h.Toast(locales.SchemaErrRealityNeedsUtls())
	}
}

// importAddress fills an HTTP or SOCKS outbound from a pasted proxy
// address in the server field.
func (e *outEditor) importAddress(key, text string) bool {
	if key != "server" || e.draft == nil {
		return false
	}
	patch, ok := model.ProxyAddressPatch(e.draft, text)
	if !ok {
		return false
	}
	e.draft.Fields = patch
	return true
}

// table is the form's fields of type typ: without the detour, which the
// proxy chain replaces, with InlineTLS only the fields it shows, and with
// OnePlatform only those of platform.
func (e *outEditor) table(typ, platform string) []schema.Field {
	table := forms.WithoutDetour(schema.Fields(schema.KindOutbound, typ))
	if e.e.o.InlineTLS {
		table = forms.InlineTLSFields(table)
	}
	if e.e.o.OnePlatform {
		table = forms.PlatformFields(table, platform)
	}
	return table
}

// platform is the platform doc's outbounds run on, Linux when it names
// none.
func platform(doc *Doc) string {
	if doc.Platform == "" {
		return model.PlatformLinux
	}
	return doc.Platform
}

// chains reports whether the editor shows o's proxy chain.
func (e *outEditor) chains(o *Outbound) bool {
	return !e.e.o.NoChains && model.OutboundTakesChain(o.Type)
}

func (e *outEditor) save() {
	o := e.draft
	h := e.e.h
	doc := h.Doc()
	e.tried = true
	if !e.form.Valid {
		h.Toast(locales.CommonFixJSON())
		return
	}
	if msg := model.TagValidationError(doc, o.Tag, o.ID); msg != "" {
		h.Toast(msg)
		return
	}
	if e.chains(o) {
		if issue, ok := model.ChainError(doc, []string{o.ID}, o.Chain); !ok {
			h.Toast(locales.CommonProxyChainIssue(issue.Message))
			return
		}
	}
	target := platform(doc)
	table := e.table(o.Type, target)
	refs := o.NetworkConfigRefs
	if e.e.o.InlineTLS {
		refs = nil
	}
	effective := model.EffectiveNetworkFields(table, o.Fields, refs, e.e.networkConfigs(), doc.Platform)
	if errs := schema.FormValidationErrors(table, effective, target); len(errs) > 0 {
		h.Toast(locales.CommonFieldIssue(errs[0].Field.Label, errs[0].Message))
		return
	}
	saved := model.Clone(o)
	if !model.OutboundTakesChain(saved.Type) || e.e.o.NoChains {
		saved.Chain = nil
	}
	delete(saved.Fields, "detour")
	model.PruneGroupFields(saved)
	if !e.e.update(func(d *Doc) { model.PutOutbound(d, saved) }) {
		return
	}
	e.close()
}

func (e *outEditor) delete(done func(error)) {
	id := e.draft.ID
	if err := e.e.h.Update(func(d *Doc) { model.RemoveOutbound(d, id) }); err != nil {
		done(err)
		return
	}
	done(nil)
	e.close()
}

func (e *outEditor) view(c *ui.Context) {
	if !e.open || e.draft == nil {
		return
	}
	k := kit.T(c)
	o := e.draft
	h := e.e.h
	doc := h.Doc()
	verb := locales.CommonEdit()
	if e.isNew {
		verb = locales.CommonAdd()
	}
	name := o.Tag
	if name == "" {
		name = kit.TypeLabel(o.Type)
	}
	link, hasLink := subscription.FormatOutboundLink(o.Type, o.Tag, o.Fields)
	open := true
	kit.Dialog(c, &open, locales.SubOutboundDialogTitle(verb, name), 600, func() {
		fc := forms.Context{
			Doc: doc, NetworkConfigs: e.e.networkConfigs(), NetworkRefs: o.NetworkConfigRefs,
			OnNetworkRefs: func(r model.NetworkConfigRefs) { o.NetworkConfigRefs = r },
			ExcludeRef:    o.ID, ShowErrors: e.tried, OnChange: e.onChange,
		}
		if e.e.o.InlineTLS {
			fc.InlineTLS, fc.NetworkRefs, fc.OnNetworkRefs = true, nil, nil
		}
		if lat := e.e.o.latency(); lat != nil {
			if r, ok := lat.Result(o.ID); ok {
				ui.Row(c).Padding(8, 12).Radius(12).Background(k.Fill).Shrink(0).Children(func() {
					ui.Text(c, locales.SubConnLatency()).FontSize(kit.FontBody).Grow(1)
					nodeview.LatencyLabel(c, r)
				})
			}
		}
		fc.Leading = func() {
			ui.Column(c).Gap(5).Shrink(0).Children(func() {
				ui.Text(c, locales.CommonName()).FontSize(kit.FontBody).TextColor(k.Label2)
				kit.Input(c, "name", &o.Tag, "").Label(locales.CommonName())
			})
		}
		if e.chains(o) {
			fc.Trailing = func() { forms.ChainEditor(c, "chain", doc, &o.Chain, []string{o.ID}, locales.SubThisOutbound()) }
		}
		fc.OnTextImport = e.importAddress
		e.form = forms.Form(c, []any{"outbound-form", o.Type, o.ID, e.generation}, e.table(o.Type, platform(doc)), o.Fields, fc)
	}, func() {
		if hasLink {
			kit.IconButton(c, kit.SymCopy, locales.CommonCopyShareLink(), kit.IconButtonOptions{}).OnClick(func() {
				c.WriteClipboard(link)
				h.Toast(locales.CommonShareLinkCopied())
			})
		}
		if !e.isNew {
			del := kit.Button(c, locales.CommonDelete(), kit.ButtonOptions{Variant: kit.Danger, Small: true})
			if del.Clicked() {
				e.remove.Open = true
			}
			kit.ConfirmPopover(c, del, &e.remove, kit.ConfirmOptions{
				Title: locales.SubDeleteOutboundTitle(), Message: locales.SubRemoveFromOutbounds(name), Confirm: locales.CommonDelete(), Danger: true, Run: e.delete,
			})
		}
		ui.Spacer(c)
		kit.Button(c, locales.CommonCancel(), kit.ButtonOptions{}).OnClick(e.close)
		kit.Button(c, locales.CommonSave(), kit.ButtonOptions{Variant: kit.Primary}).OnClick(e.save)
	})
	if !open {
		e.close()
	}
}
