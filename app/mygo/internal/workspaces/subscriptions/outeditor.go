package subscriptions

import (
	"github.com/egoist/mygo/ui"
	"github.com/getkiko/kiko/app/mygo/internal/forms"
	"github.com/getkiko/kiko/app/mygo/internal/kit"
	"github.com/getkiko/kiko/app/mygo/internal/model"
	"github.com/getkiko/kiko/app/mygo/locales"
	"github.com/getkiko/kiko/app/mygo/pkg/schema"
)

// outEditor is the dialog adding or editing a policy group: the name,
// the mode, the member picker and the options. It edits a copy, saved by
// Save. The other outbounds' editor is package proxyui's.
type outEditor struct {
	w     *Workspace
	open  bool
	isNew bool
	draft *model.Outbound
	tried bool
	group groupUI
	// advOpen unfolds a group's "Health check" or "Options".
	advOpen bool
	remove  kit.ConfirmState
	// form is the form's last report.
	form forms.Result
	// generation keys the form, so each opening starts fresh.
	generation int
}

func (e *outEditor) start(o *model.Outbound, isNew bool) {
	e.close()
	e.open, e.isNew, e.draft, e.tried = true, isNew, o, false
	e.remove = kit.ConfirmState{}
	e.form = forms.Result{Valid: true}
	e.group.reset(o.ID, o.Members)
	e.advOpen = false
	// Patterns that are only literal alternatives become keywords; the
	// rest stay as "Advanced: Custom match".
	model.MigrateFilterKeywords(editableFilter(o))
	e.generation++
	e.w.store.BeginEdit()
}

// openAdd starts a new group of mode typ, with its default name.
func (e *outEditor) openAdd(typ string) {
	e.start(model.MakeOutbound(typ, model.GroupModeDefaultName(typ)), true)
}

func (e *outEditor) openEdit(doc *model.Doc, id string) {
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
	e.w.store.EndEdit()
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
		e.w.env.Toast(locales.SchemaErrRealityNeedsUtls())
	}
}

func (e *outEditor) save() {
	o := e.draft
	doc := e.w.store.Doc()
	e.tried = true
	if !e.form.Valid {
		e.w.env.Toast(locales.CommonFixJSON())
		return
	}
	if msg := model.TagValidationError(doc, o.Tag, o.ID); msg != "" {
		e.w.env.Toast(msg)
		return
	}
	// The filter is checked as it saves, normalized on a copy: a failed
	// save keeps the draft's filter as it was edited.
	if o.Filter != nil {
		e.commitTagInputs(o.Filter)
	}
	probe := &model.Outbound{Filter: model.Clone(o.Filter)}
	normalizeFilter(probe)
	filter := probe.Filter
	if problem := filter.Error(); problem != "" {
		e.w.env.Toast(problem)
		return
	}
	if len(o.Members) == 0 && !filter.Active() {
		e.w.env.Toast(locales.SubGroupNeedsSource())
		return
	}
	if model.OutboundTakesChain(o.Type) {
		if issue, ok := model.ChainError(doc, []string{o.ID}, o.Chain); !ok {
			e.w.env.Toast(locales.CommonProxyChainIssue(issue.Message))
			return
		}
	}
	table := forms.WithoutDetour(schema.Fields(schema.KindOutbound, o.Type))
	platform := doc.Platform
	if platform == "" {
		platform = "linux"
	}
	effective := model.EffectiveNetworkFields(table, o.Fields, o.NetworkConfigRefs, e.w.store.NetworkConfigs(), doc.Platform)
	if errs := schema.FormValidationErrors(table, effective, platform); len(errs) > 0 {
		if isGroupField(o.Type, errs[0].Field.Key) {
			e.advOpen = true
		}
		e.w.env.Toast(locales.CommonFieldIssue(errs[0].Field.Label, errs[0].Message))
		return
	}
	saved := model.Clone(o)
	saved.Filter = filter
	if !model.OutboundTakesChain(saved.Type) {
		saved.Chain = nil
	}
	delete(saved.Fields, "detour")
	// The fields of other modes stay on the draft until the save goes
	// through, so that a failed save keeps switching back lossless.
	model.PruneGroupFields(saved)
	if !e.w.update(func(d *model.Doc) { model.PutOutbound(d, saved) }) {
		return
	}
	e.close()
}

func (e *outEditor) delete(done func(error)) {
	id := e.draft.ID
	if err := e.w.store.Update(func(d *model.Doc) { model.RemoveOutbound(d, id) }); err != nil {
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
	e.groupView(c, e.w.store.Doc(), e.draft)
}
