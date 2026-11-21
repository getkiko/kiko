package settings

import (
	"fmt"
	"slices"

	"github.com/getkiko/kiko/app/mygo/locales"

	"github.com/egoist/mygo/ui"
	"github.com/getkiko/kiko/app/mygo/internal/kit"
	"github.com/getkiko/kiko/app/mygo/internal/model"
)

// regionsPage is Settings › Region Detection: the document's region table (name,
// flag and the pattern over node names, model.Regions) and the patterns
// of subscription info nodes, each with its match count over the current
// nodes. Rows edit a draft taken as the page opens; a valid change saves
// at once, an invalid pattern shows its error and waits.
type regionsPage struct {
	w     *Workspace
	draft *model.RegionSettings
	// remove confirms deleting removeID (a region or an info pattern).
	remove   kit.ConfirmState
	removeID string
	restore  kit.ConfirmState
}

func (p *regionsPage) open() {
	p.draft = model.Clone(model.Regions(p.w.store.Doc()))
	p.remove, p.restore, p.removeID = kit.ConfirmState{}, kit.ConfirmState{}, ""
}

// save stores the draft when every pattern compiles.
func (p *regionsPage) save() {
	for _, list := range [][]model.Region{p.draft.Regions, p.draft.Info} {
		for _, r := range list {
			if _, err := model.CompileNodePattern(r.Pattern); err != nil {
				return
			}
		}
	}
	saved := model.Clone(p.draft)
	p.w.update(func(d *model.Doc) { d.NodeRegions = saved })
}

// regionsSummary describes the row opening the page.
func regionsSummary(doc *model.Doc) string {
	return fmt.Sprintf(locales.SettingsRegionsSummary(), len(model.Regions(doc).Regions))
}

func (p *regionsPage) view(c *ui.Context) {
	if p.draft == nil {
		p.open()
	}
	doc := p.w.store.Doc()
	nodes := model.FilterNodes(doc)
	matcher := model.NewRegionMatcher(p.draft)
	recognized := 0
	for _, n := range nodes {
		if _, ok := matcher.RegionOf(n.Tag); ok {
			recognized++
		}
	}
	kit.Workspace(c, func() {
		kit.PreferencesForm(c, func() {
			backRow(c, p.w)
			kit.PaneTitle(c, locales.SettingsRegionDetection(), locales.SettingsRegionsIntro(), func() {
				restore := kit.Button(c, locales.CommonRestoreDefaults(), kit.ButtonOptions{Small: true, Icon: kit.SymRotateCcw})
				if restore.Clicked() {
					p.restore.Open = true
				}
				kit.ConfirmPopover(c, restore, &p.restore, kit.ConfirmOptions{
					Title: locales.SettingsRestoreRegionsQ(), Message: locales.SettingsRestoreRegionsMsg(), Confirm: locales.CommonRestore(), Danger: true,
					Run: func(done func(error)) {
						err := p.w.store.Update(func(d *model.Doc) { d.NodeRegions = nil })
						if err == nil {
							p.open()
						}
						done(err)
					},
				})
			})
			footer := fmt.Sprintf(locales.SettingsRegionsFooter(), recognized, len(nodes))
			kit.SettingsGroup(c, locales.CommonRegion(), footer, func() {
				for i := range p.draft.Regions {
					p.row(c, nodes, &p.draft.Regions[i], true)
				}
				p.addRow(c, locales.SettingsAddRegion(), func() {
					p.draft.Regions = append(p.draft.Regions, model.Region{ID: model.NewID("region"), Label: locales.SettingsNewRegion()})
				})
			})
			kit.SettingsGroup(c, locales.CommonInfoNodes(), locales.SettingsInfoNodesHint(), func() {
				for i := range p.draft.Info {
					p.row(c, nodes, &p.draft.Info[i], false)
				}
				p.addRow(c, locales.CommonAddRule(), func() {
					p.draft.Info = append(p.draft.Info, model.Region{ID: model.NewID("info"), Label: locales.SettingsNewRule()})
				})
			})
		})
	})
}

// row edits one region (with a flag) or info pattern.
func (p *regionsPage) row(c *ui.Context, nodes []*model.Outbound, r *model.Region, region bool) {
	k := kit.T(c)
	re, err := model.CompileNodePattern(r.Pattern)
	// A region counts the nodes it is the region of, flags deciding
	// first; an info rule the names its pattern matches.
	count := 0
	matcher := model.NewRegionMatcher(p.draft)
	for _, n := range nodes {
		switch {
		case region:
			if got, ok := matcher.RegionOf(n.Tag); ok && got.ID == r.ID {
				count++
			}
		case re != nil && re.MatchString(n.Tag):
			count++
		}
	}
	id := r.ID
	ui.Column(c.Key("region-" + id)).PaddingY(10).Gap(6).Shrink(0).Children(func() {
		ui.Row(c).Gap(8).Children(func() {
			if region {
				ui.Column(c).Width(56).Shrink(0).Children(func() {
					if kit.Input(c, "flag", &r.Flag, locales.SettingsFlag()).Label(locales.SettingsFlag()).Changed() {
						p.save()
					}
				})
			}
			ui.Column(c).Width(140).Shrink(0).Children(func() {
				if kit.Input(c, "label", &r.Label, locales.CommonName()).Label(locales.CommonName()).Changed() {
					p.save()
				}
			})
			text := fmt.Sprintf(locales.SettingsMatchCount(), count)
			if err != nil {
				text = locales.SettingsInvalidRegex()
			}
			ui.Text(c, text).FontSize(kit.FontTable).TextColor(k.Label3).FontFeatures("tnum").Grow(1).TextAlign(ui.End)
			del := kit.IconButton(c, kit.SymTrash2, locales.SettingsDeleteLabel(r.Label), kit.IconButtonOptions{Size: kit.SmallControl, Danger: true})
			if del.Clicked() {
				p.removeID, p.remove = id, kit.ConfirmState{Open: true}
			}
			if p.removeID == id {
				kit.ConfirmPopover(c, del, &p.remove, kit.ConfirmOptions{
					Title: locales.SettingsDeleteLabelQ(r.Label), Message: locales.SettingsDeleteRegionMsg(), Confirm: locales.CommonDelete(), Danger: true,
					Run: func(done func(error)) {
						drop := func(list []model.Region) []model.Region {
							return slices.DeleteFunc(slices.Clone(list), func(x model.Region) bool { return x.ID == id })
						}
						p.draft.Regions, p.draft.Info = drop(p.draft.Regions), drop(p.draft.Info)
						p.save()
						done(nil)
					},
				})
			}
		})
		if kit.Input(c, "pattern", &r.Pattern, locales.SettingsRegex()).Label(locales.SettingsLabelRegex(r.Label)).Font(kit.MonoFont).Changed() {
			p.save()
		}
		if err != nil {
			kit.FormError(c, err.Error())
		}
	})
}

func (p *regionsPage) addRow(c *ui.Context, label string, add func()) {
	ui.Row(c).MinHeight(44).Shrink(0).Children(func() {
		kit.Button(c, label, kit.ButtonOptions{Variant: kit.TextButton, Small: true, Icon: kit.SymPlus}).OnClick(func() {
			add()
			p.save()
		})
	})
}
