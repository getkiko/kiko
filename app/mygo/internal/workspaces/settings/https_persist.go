package settings

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/getkiko/kiko/app/mygo/locales"

	"github.com/egoist/mygo/ui"
	"github.com/getkiko/kiko/app/mygo/internal/api"
	"github.com/getkiko/kiko/app/mygo/internal/env"
	"github.com/getkiko/kiko/app/mygo/internal/kit"
	"github.com/getkiko/kiko/app/mygo/internal/model"
)

// Presets of the stored copy; the segmented controls choose among them.
var (
	persistMBChoices      = []int{64, 256, 1024}
	persistRecordsChoices = []int{5000, 20000, 100000}
	persistDaysChoices    = []int{1, 7, 30}
)

// persistState is the state of Capture Storage on the HTTPS page.
type persistState struct {
	// caps and the counters come from the core; nil until read.
	caps *api.HTTPCapabilities
	// offConfirm asks what happens to the stored data when the copy is
	// switched off; offDelete is its choice (0 keep, 1 delete).
	offConfirm kit.ConfirmState
	offDelete  int
	purgeAll   kit.ConfirmState
	redact     hostField
}

// loadPersist reads the counters of the stored copy.
func (p *httpsPage) loadPersist() {
	env.Go(p.w.env, func(ctx context.Context) (api.HTTPCapabilities, error) {
		return p.w.env.API.HTTPCapabilities(ctx)
	}, func(caps api.HTTPCapabilities, err error) {
		if err == nil {
			p.persist.caps = &caps
		}
	})
}

// persistOf reads the stored settings, defaults when absent.
func persistOf(m model.MITMSettings) model.MITMPersist {
	if m.Persist == nil {
		return model.MITMPersist{}
	}
	return *m.Persist
}

func editPersist(m *model.MITMSettings, fn func(p *model.MITMPersist)) {
	if m.Persist == nil {
		m.Persist = &model.MITMPersist{}
	}
	fn(m.Persist)
}

// nearest is the index of the preset closest to value.
func nearest(choices []int, value int) int {
	best := 0
	for i, choice := range choices {
		if abs(choice-value) < abs(choices[best]-value) {
			best = i
		}
	}
	return best
}

func abs(n int) int {
	if n < 0 {
		return -n
	}
	return n
}

// persistSummary is the data line of the stored copy.
func persistSummary(st *api.HTTPStatus) string {
	if st == nil || st.PersistRecords == 0 {
		return locales.SettingsZeroRecords()
	}
	return fmt.Sprintf(locales.SettingsRecordsSize(), kit.Count(st.PersistRecords), kit.Bytes(float64(st.PersistBytes)))
}

// persistGroup is Capture Storage: whether finished exchanges are written to disk,
// its limits and the stored data.
func (p *httpsPage) persistGroup(c *ui.Context) {
	m := mitmSettingsOf(p.w.store.Doc())
	persist := persistOf(m)
	st := p.persist.caps
	var status *api.HTTPStatus
	if st != nil {
		status = st.Status
	}
	unsupported := st != nil && !st.Persist
	kit.SettingsGroup(c, locales.SettingsCaptureStorage(), "", func() {
		kit.SettingsRow(c, locales.SettingsSaveToDisk(), "", func() {
			on := persist.Enabled
			sw := kit.Switch(c, &on, locales.SettingsSaveToDisk())
			if unsupported && !on {
				sw.Disabled(true)
			}
			if sw.Changed() {
				if on {
					p.w.update(func(d *model.Doc) {
						editMITM(d, func(m *model.MITMSettings) { editPersist(m, func(p *model.MITMPersist) { p.Enabled = true }) })
					})
				} else {
					p.persist.offDelete = 0
					p.persist.offConfirm.Open = true
				}
			}
			kit.ConfirmPopover(c, sw, &p.persist.offConfirm, kit.ConfirmOptions{
				Title: locales.SettingsTurnOffDiskSaveQ(),
				Body: func() {
					kit.Segmented(c, "persist-off", &p.persist.offDelete, kit.Segment{Label: locales.SettingsKeepData()}, kit.Segment{Label: locales.SettingsDeleteData()}).Label(locales.SettingsSavedData())
				},
				Confirm: locales.CommonTurnOff(), Danger: p.persist.offDelete == 1,
				Run: p.switchOff,
			})
		})
		if unsupported {
			ui.Text(c, locales.SettingsCurrentCoreUnsupported()).FontSize(kit.FontCaption).TextColor(kit.T(c).Label3).PaddingY(6)
		}
		if persist.Enabled {
			kit.SettingsRow(c, locales.CommonBody(), "", func() {
				on := persist.Body
				sw := kit.Switch(c, &on, locales.SettingsSaveBodiesToDisk())
				if !m.SaveBody && !on {
					sw.Disabled(true)
				}
				if sw.Changed() {
					p.w.update(func(d *model.Doc) {
						editMITM(d, func(m *model.MITMSettings) { editPersist(m, func(p *model.MITMPersist) { p.Body = on }) })
					})
				}
			})
			limits := persist.Limits()
			p.choiceRow(c, locales.SettingsCapacity(), "persist-mb", persistMBChoices, limits.MaxMB, []string{"64 MB", "256 MB", "1 GB"},
				func(p *model.MITMPersist, v int) { p.MaxMB = v })
			p.choiceRow(c, locales.SettingsRecordCount(), "persist-records", persistRecordsChoices, limits.MaxRecords, []string{locales.Settings5k(), locales.Settings20k(), locales.Settings100k()},
				func(p *model.MITMPersist, v int) { p.MaxRecords = v })
			p.choiceRow(c, locales.SettingsRetention(), "persist-days", persistDaysChoices, limits.RetentionDays, []string{locales.Settings1Day(), locales.Settings7Days(), locales.Settings30Days()},
				func(p *model.MITMPersist, v int) { p.RetentionDays = v })
			p.redactRows(c, persist)
		}
		if persist.Enabled || (status != nil && status.PersistRecords > 0) {
			kit.SettingsRow(c, locales.SettingsSaved(), persistSummary(status), func() {
				purge := kit.Button(c, locales.SettingsDeleteAll(), kit.ButtonOptions{Small: true, Icon: kit.SymTrash2, Disabled: status != nil && status.PersistRecords == 0 && !persist.Enabled})
				purge.OnClick(func() { p.persist.purgeAll.Open = true })
				kit.ConfirmPopover(c, purge, &p.persist.purgeAll, kit.ConfirmOptions{
					Title: locales.SettingsDeleteAllSavedQ(), Confirm: locales.SettingsDeleteAll(), Danger: true, Run: p.purge,
				})
			})
		}
		if status != nil && persist.Enabled && (status.PersistFailed || status.PersistErrors > 0 || status.PersistDropped > 0) {
			text := ""
			switch {
			case status.PersistFailed:
				text = locales.SettingsStorageDirFailed()
			case status.PersistErrors > 0:
				text = fmt.Sprintf(locales.SettingsWriteFailures(), status.PersistErrors)
			default:
				text = fmt.Sprintf(locales.SettingsWriteDropped(), status.PersistDropped)
			}
			ui.Box(c).PaddingY(8).Children(func() { kit.FormError(c, text) })
		}
	})
}

// choiceRow is a row choosing one of the presets of a limit.
func (p *httpsPage) choiceRow(c *ui.Context, label, key string, choices []int, current int, labels []string, set func(p *model.MITMPersist, v int)) {
	kit.SettingsRow(c, label, "", func() {
		selected := nearest(choices, current)
		segments := make([]kit.Segment, len(labels))
		for i, l := range labels {
			segments[i] = kit.Segment{Label: l}
		}
		if kit.Segmented(c, key, &selected, segments...).Label(label).Changed() {
			value := choices[selected]
			p.w.update(func(d *model.Doc) {
				editMITM(d, func(m *model.MITMSettings) { editPersist(m, func(p *model.MITMPersist) { set(p, value) }) })
			})
		}
	})
}

// redactRows lists the extra header names masked before writing.
func (p *httpsPage) redactRows(c *ui.Context, persist model.MITMPersist) {
	limits := persist.Limits()
	field := &p.persist.redact
	var remove string
	for _, name := range limits.RedactHeaders {
		ui.Column(c.Key("redact:" + name)).Children(func() {
			kit.SettingsRow(c, name, "", func() {
				if kit.IconButton(c, kit.SymX, locales.CommonRemoveName(name), kit.IconButtonOptions{Size: kit.SmallControl, IconSize: 14}).Clicked() {
					remove = name
				}
			})
		})
	}
	add := func() {
		name := strings.TrimSpace(field.text)
		switch {
		case name == "":
			return
		case !model.ValidMITMHeaderName(name):
			field.err, field.errAt = locales.SettingsInvalidHeaderName(), time.Now()
		case slices.ContainsFunc(limits.RedactHeaders, func(h string) bool { return strings.EqualFold(h, name) }):
			field.err, field.errAt = locales.MitmErrAlreadyInList(), time.Now()
		case len(limits.RedactHeaders) >= model.MITMPersistMaxRedactHeaders:
			field.err, field.errAt = locales.SettingsLimitReached(), time.Now()
		default:
			field.text, field.err = "", ""
			next := append(slices.Clone(persist.RedactHeaders), name)
			p.w.update(func(d *model.Doc) {
				editMITM(d, func(m *model.MITMSettings) { editPersist(m, func(p *model.MITMPersist) { p.RedactHeaders = next }) })
			})
		}
	}
	kit.SettingsRow(c, locales.SettingsRedactHeaders(), "", func() {
		ui.Column(c).Width(200).Children(func() {
			if kit.Input(c, "persist-redact", &field.text, "X-Token").Label(locales.SettingsExtraRedactHeaders()).Submitted() {
				add()
			}
		})
		kit.Button(c, locales.CommonAdd(), kit.ButtonOptions{Small: true, Disabled: field.text == ""}).Label(locales.SettingsAddRedactHeader()).OnClick(add)
	})
	if field.err != "" {
		if left := httpsErrorShown - time.Since(field.errAt); left > 0 {
			c.After(left)
			ui.Box(c).PaddingY(8).Children(func() { kit.FormError(c, field.err) })
		} else {
			field.err = ""
		}
	}
	if remove != "" {
		p.w.update(func(d *model.Doc) {
			editMITM(d, func(m *model.MITMSettings) {
				editPersist(m, func(p *model.MITMPersist) {
					p.RedactHeaders = slices.DeleteFunc(slices.Clone(p.RedactHeaders), func(h string) bool { return strings.EqualFold(strings.TrimSpace(h), remove) })
				})
			})
		})
	}
}

// switchOff turns the stored copy off, deleting the data first when chosen.
func (p *httpsPage) switchOff(done func(error)) {
	finish := func() {
		done(p.w.store.Update(func(d *model.Doc) {
			editMITM(d, func(m *model.MITMSettings) { editPersist(m, func(p *model.MITMPersist) { p.Enabled = false }) })
		}))
		p.loadPersist()
	}
	if p.persist.offDelete != 1 {
		finish()
		return
	}
	env.Go(p.w.env, func(ctx context.Context) (api.HTTPStatus, error) {
		return p.w.env.API.PurgeHTTPPersisted(ctx)
	}, func(_ api.HTTPStatus, err error) {
		if err != nil {
			done(errors.New(errorText(err, locales.SettingsDeleteFailed())))
			return
		}
		finish()
	})
}

// purge deletes everything stored.
func (p *httpsPage) purge(done func(error)) {
	env.Go(p.w.env, func(ctx context.Context) (api.HTTPStatus, error) {
		return p.w.env.API.PurgeHTTPPersisted(ctx)
	}, func(_ api.HTTPStatus, err error) {
		if err != nil {
			done(errors.New(errorText(err, locales.SettingsDeleteFailed())))
			return
		}
		p.loadPersist()
		done(nil)
	})
}
