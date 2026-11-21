package routes

import (
	"context"
	"fmt"
	"regexp"
	"slices"
	"sort"
	"strings"

	"github.com/getkiko/kiko/app/mygo/locales"

	"github.com/egoist/mygo/ui"
	"github.com/getkiko/kiko/app/mygo/internal/api"
	"github.com/getkiko/kiko/app/mygo/internal/env"
	"github.com/getkiko/kiko/app/mygo/internal/kit"
	"github.com/getkiko/kiko/app/mygo/internal/model"
	"github.com/getkiko/kiko/app/mygo/internal/procicon"
)

// Tabs of the process picker.
const (
	pickApplications = 0
	pickProcesses    = 1
	pickCustom       = 2
)

// processPicker is the dialog choosing applications, running processes
// or custom process conditions (ProcessPicker).
type processPicker struct {
	open    bool
	path    []int
	editing *model.ProcessTag
	tab     int
	query   string
	loading bool
	err     string
	apps    *api.Applications
	snap    *api.ProcessSnapshot
	// loaded is the tab the data was loaded for, -1 for none.
	loaded    int
	collapsed map[string]bool
	custom    int
	drafts    [3]string
	invalid   string
}

func newProcessPicker(path []int, editing *model.ProcessTag) *processPicker {
	p := &processPicker{open: true, path: path, editing: editing, loaded: -1, collapsed: map[string]bool{}}
	p.tab = pickApplications
	if editing != nil {
		// Editing shows the value as it matches, ready to change.
		item := model.PlainProcessSelection(editing.ProcessSelection)
		p.tab = pickCustom
		p.custom = max(0, slices.Index([]string{model.ProcessTypeName, model.ProcessTypePath, model.ProcessTypeRegex}, item.Type))
		p.drafts[p.custom] = item.Value
	}
	return p
}

// processGroup is the running processes of an application.
type processGroup struct {
	key, name string
	items     []processItem
}

// processItem is a running executable and how many processes run it.
type processItem struct {
	process api.MonitoredProcess
	count   int
}

// groupProcesses groups the running processes with a path by their
// application, matching search; "Other processes" last.
func groupProcesses(snap *api.ProcessSnapshot, search string) []processGroup {
	if snap == nil {
		return nil
	}
	type entry struct {
		key  string
		item processItem
	}
	var order []string
	paths := map[string]*processItem{}
	for _, p := range snap.Processes {
		if p.Path == "" {
			continue
		}
		key := p.Path
		if snap.OS == "windows" {
			key = strings.ToLower(key)
		}
		if item, ok := paths[key]; ok {
			item.count++
			continue
		}
		paths[key] = &processItem{process: p, count: 1}
		order = append(order, key)
	}
	groups := map[string]*processGroup{}
	var keys []string
	for _, k := range order {
		item := paths[k]
		p := item.process
		if !strings.Contains(strings.ToLower(fmt.Sprintf("%s %s %s %d", p.Name, p.AppName, p.Path, p.PID)), search) {
			continue
		}
		key := p.AppPath
		if key == "" {
			key = "other"
		}
		g, ok := groups[key]
		if !ok {
			name := p.AppName
			if name == "" {
				name = locales.RoutesOtherProcesses()
			}
			g = &processGroup{key: key, name: name}
			groups[key] = g
			keys = append(keys, key)
		}
		g.items = append(g.items, *item)
	}
	sort.SliceStable(keys, func(i, j int) bool {
		a, b := keys[i], keys[j]
		switch {
		case a == "other":
			return false
		case b == "other":
			return true
		}
		return groups[a].name < groups[b].name
	})
	out := make([]processGroup, 0, len(keys))
	for _, k := range keys {
		g := groups[k]
		sort.SliceStable(g.items, func(i, j int) bool { return g.items[i].process.Name < g.items[j].process.Name })
		out = append(out, *g)
	}
	return out
}

var reAbsolutePath = regexp.MustCompile(`^(/|[A-Za-z]:[\\/]|\\\\)`)

// processField is the Process condition: TAGs of the selections and Add.
func (w *Workspace) processField(c *ui.Context, e *ruleEditor, group *model.Condition, path []int) {
	k := kit.T(c)
	at := slices.IndexFunc(group.Rules, func(n *model.Condition) bool { return n.Kind == model.ConditionGroup && n.UIField == "process" })
	var value *model.Condition
	if at >= 0 {
		value = group.Rules[at]
	}
	commit := func(next *model.Condition) {
		e.update(path, func(g *model.Condition) {
			i := slices.IndexFunc(g.Rules, func(n *model.Condition) bool { return n.Kind == model.ConditionGroup && n.UIField == "process" })
			if next != nil && len(next.Rules) == 0 {
				next = nil
			}
			switch {
			case i >= 0 && next != nil:
				g.Rules[i] = next
			case i >= 0:
				g.Rules = slices.Delete(g.Rules, i, i+1)
			case next != nil:
				g.Rules = append(g.Rules, next)
			}
		})
	}
	source := value
	if source == nil {
		source = model.EmptyProcessCondition()
	}
	tags := model.ProcessTags(source)
	fieldHead(c, locales.CommonProcess(), value != nil, value != nil && value.Invert, false, func() {
		if value != nil {
			next := model.CloneCondition(value)
			next.Invert = !next.Invert
			commit(next)
		}
	}, func() { commit(nil) })
	w.processTokens(c, e, value, tags, path, commit)
	ui.Row(c).Children(func() {
		kit.Button(c, locales.RoutesPickAppOrProcess(), kit.ButtonOptions{Variant: kit.TextButton, Small: true, Icon: kit.SymPlus}).Label(locales.RoutesAddProcessCondition()).OnClick(func() {
			e.cond.process = newProcessPicker(path, nil)
		})
	})
	if value != nil && len(tags) > 1 {
		hint := locales.RoutesProcessHintKeepCombo()
		if value.Mode == "or" {
			hint = locales.RoutesProcessHintMatchAny()
		}
		ui.Text(c, hint).FontSize(kit.FontCaption).TextColor(k.Label3)
	}
	p := e.cond.process
	if p == nil || pathKey(p.path) != pathKey(path) {
		return
	}
	w.processPickerView(c, p, tags, func(item model.ProcessSelection) {
		group := value
		if group == nil {
			group = model.EmptyProcessCondition()
		}
		if p.editing != nil {
			commit(model.ChangeProcessTag(group, *p.editing, &item))
			p.open = false
			return
		}
		commit(model.AddProcessSelection(group, item))
	})
	if !p.open {
		e.cond.process = nil
	}
}

// load reads the picker's list for its tab from the server's host.
func (w *Workspace) loadPicker(p *processPicker, refresh bool) {
	if p.tab == pickCustom {
		return
	}
	p.loading, p.err, p.loaded = true, "", p.tab
	tab := p.tab
	if tab == pickApplications {
		env.Go(w.env, func(ctx context.Context) (api.Applications, error) {
			return w.env.API.Applications(ctx, refresh)
		}, func(apps api.Applications, err error) {
			if p.tab != tab {
				return
			}
			p.loading = false
			if err != nil {
				p.err = err.Error()
				return
			}
			p.apps = &apps
		})
		return
	}
	env.Go(w.env, func(ctx context.Context) (api.ProcessSnapshot, error) {
		return w.env.API.ProcessMonitor(ctx)
	}, func(snap api.ProcessSnapshot, err error) {
		if p.tab != tab {
			return
		}
		p.loading = false
		if err != nil {
			p.err = err.Error()
			return
		}
		p.snap = &snap
	})
}

// processPickerView is the dialog adding applications, processes or
// custom conditions.
func (w *Workspace) processPickerView(c *ui.Context, p *processPicker, tags []model.ProcessTag, add func(model.ProcessSelection)) {
	k := kit.T(c)
	if p.loaded != p.tab {
		w.loadPicker(p, false)
	}
	selected := func(item model.ProcessSelection) bool {
		key := model.ProcessSelectionKey(item)
		for _, t := range tags {
			if model.ProcessSelectionKey(t.ProcessSelection) == key &&
				!(p.editing != nil && t.Index == p.editing.Index && fmt.Sprint(t.Path) == fmt.Sprint(p.editing.Path)) {
				return true
			}
		}
		return false
	}
	title := locales.RoutesPickAppOrProcess()
	if p.editing != nil {
		title = locales.RoutesEditProcessCondition()
	}
	changeTab := func(tab int) {
		p.tab, p.query, p.invalid = tab, "", ""
	}
	icons := procicon.For(w.env)
	resultRow := func(item model.ProcessSelection, icon procicon.Process, detail, trailing string) {
		added := selected(item)
		name := item.Label
		if name == "" {
			name = item.Value
		}
		state := locales.RoutesSelectPrefix()
		if added {
			state = locales.RoutesAddedPrefix()
		}
		row := ui.ButtonBase(c.Key(model.ProcessSelectionKey(item))).MinHeight(40).PaddingX(10).Gap(10).Radius(8).FillWidth().
			Justify(ui.Start).Label(state + name).Transition(kit.HoverMotion)
		kit.Hint(c, row, detail)
		if row.Hovered() && !added {
			row.Background(k.Fill)
		}
		row.Children(func() {
			procicon.View(c, icons, icon, procicon.Options{Size: 24})
			ui.Column(c).Grow(1).MinWidth(0).Gap(1).Children(func() {
				ui.Text(c, name).FontSize(kit.FontBody).SingleLine().Ellipsis("…")
				ui.Text(c, detail).FontSize(kit.FontCaption).TextColor(k.Label3).SingleLine().Ellipsis("…")
			})
			if added {
				kit.Icon(c, kit.SymCircleCheck, 15).TextColor(k.AccentText).Label(locales.CommonAdded())
			} else if trailing != "" {
				ui.Text(c, trailing).FontSize(kit.FontCaption).TextColor(k.Label3).Shrink(0)
			} else {
				kit.Icon(c, kit.SymPlus, 14).TextColor(k.Label3)
			}
		})
		if row.Clicked() && !added {
			add(item)
		}
	}
	kit.Dialog(c, &p.open, title, 560, func() {
		if p.editing != nil {
			// The condition being changed, as it matches.
			cur := model.PlainProcessSelection(p.editing.ProcessSelection)
			ui.Column(c).Gap(3).Padding(8, 10).Radius(9).Background(k.Fill).Shrink(0).Children(func() {
				ui.Row(c).Gap(6).Children(func() {
					ui.Text(c, locales.RoutesCurrentConditions()).FontSize(kit.FontCaption).TextColor(k.Label3)
					kit.Badge(c, model.ProcessSelectionType(cur), kit.Neutral)
					if cur.Label != "" {
						ui.Text(c, cur.Label).FontSize(kit.FontCaption).TextColor(k.Label2).SingleLine().Ellipsis("…").MinWidth(0)
					}
				})
				ui.Text(c, cur.Value).Font(kit.MonoFont).FontSize(kit.FontTable).TextColor(k.Label).Selectable()
			})
		}
		ui.Row(c).Gap(8).Shrink(0).Children(func() {
			tab := p.tab
			if kit.Segmented(c, "source", &tab, kit.Segment{Label: locales.RoutesInstalledApps()}, kit.Segment{Label: locales.RoutesRunningProcesses()}, kit.Segment{Label: locales.CommonCustom()}).Label(locales.RoutesProcessSource()).Changed() {
				changeTab(tab)
			}
			ui.Spacer(c)
			if p.tab != pickCustom {
				kit.IconButton(c, kit.SymRotateCcw, locales.RoutesRefreshPickList(), kit.IconButtonOptions{Disabled: p.loading}).OnClick(func() { w.loadPicker(p, true) })
			}
		})
		if p.tab == pickCustom {
			w.customProcess(c, p, selected, add)
			return
		}
		placeholder, label := locales.RoutesSearchAppNameOrFolder(), locales.RoutesSearchInstalledApps()
		if p.tab == pickProcesses {
			placeholder, label = locales.RoutesSearchProcess(), locales.RoutesSearchRunningProcesses()
		}
		kit.Search(c, "search", &p.query, kit.SearchOptions{Placeholder: placeholder}).Label(label)
		os := ""
		if p.apps != nil {
			os = p.apps.OS
		} else if p.snap != nil {
			os = p.snap.OS
		}
		host := map[string]string{"darwin": " macOS", "windows": " Windows", "linux": " Linux"}[os]
		caption := locales.RoutesPickProcessCaption()
		if p.tab == pickApplications {
			caption = locales.RoutesPickAppCaption()
		}
		ui.Text(c, locales.RoutesFromHostCaption(host, caption)).FontSize(kit.FontCaption).TextColor(k.Label3)
		search := strings.ToLower(strings.TrimSpace(p.query))
		ui.Column(c).MinHeight(240).Gap(2).Children(func() {
			switch {
			case p.loading:
				kit.EmptyState(c, "", locales.CommonLoading2(), "", nil)
			case p.err != "":
				kit.EmptyState(c, kit.SymTriangleAlert, locales.CommonLoadFailed(), p.err, func() {
					kit.Button(c, locales.CommonRetry(), kit.ButtonOptions{}).OnClick(func() { w.loadPicker(p, true) })
				})
			case p.tab == pickApplications && p.apps != nil && !p.apps.Supported:
				kit.EmptyState(c, kit.SymLaptop, locales.RoutesSystemProvidesProcesses(), locales.RoutesInstalledAppsMacFirst(), func() {
					kit.Button(c, locales.RoutesPickRunningProcess(), kit.ButtonOptions{}).OnClick(func() { changeTab(pickProcesses) })
				})
			case p.tab == pickApplications:
				shown := 0
				if p.apps != nil {
					for _, app := range p.apps.Applications {
						if !strings.Contains(strings.ToLower(app.Name+" "+app.Path), search) {
							continue
						}
						shown++
						item := model.AppSelection(app.Path, app.Name)
						resultRow(item, procicon.Process{Path: app.Path, Name: app.Name, AppPath: procicon.Bundle(app.Path)}, item.Value, "")
					}
				}
				if shown == 0 {
					kit.EmptyState(c, "", locales.RoutesNoMatchingApps(), "", func() {
						kit.Button(c, locales.RoutesCustomCondition(), kit.ButtonOptions{}).OnClick(func() { changeTab(pickCustom) })
					})
				}
				if p.apps != nil && len(p.apps.Warnings) > 0 {
					kit.Notice(c, kit.Neutral, "", strings.Join(p.apps.Warnings, locales.CommonSemicolonSep()), nil)
				}
			default:
				groups := groupProcesses(p.snap, search)
				for _, g := range groups {
					ui.Column(c.Key(g.key)).Shrink(0).Children(func() {
						head := ui.ButtonBase(c).Height(28).Gap(6).FillWidth().Justify(ui.Start).Label(g.name)
						head.Children(func() {
							sym := kit.SymChevronDown
							if p.collapsed[g.key] {
								sym = kit.SymChevronRight
							}
							kit.Icon(c, sym, 12).TextColor(k.Label3)
							ui.Text(c, g.name).FontSize(kit.FontTable).FontWeight(600).TextColor(k.Label2)
							ui.Text(c, fmt.Sprint(len(g.items))).FontSize(10).TextColor(k.Label3)
						})
						if head.Clicked() {
							p.collapsed[g.key] = !p.collapsed[g.key]
						}
						if p.collapsed[g.key] {
							return
						}
						for _, it := range g.items {
							trailing := fmt.Sprintf("PID %d", it.process.PID)
							if it.count > 1 {
								trailing = fmt.Sprintf(locales.RoutesInstanceCount(), it.count)
							}
							pr := it.process
							resultRow(model.ProcessSelection{Source: model.ProcessSourceProcess, Type: model.ProcessTypePath, Value: pr.Path, Label: pr.Name},
								procicon.Process{PID: pr.PID, StartedAt: pr.StartedAt, Path: pr.Path, Name: pr.Name, AppPath: pr.AppPath}, pr.Path, trailing)
						}
					})
				}
				if len(groups) == 0 {
					kit.EmptyState(c, "", locales.ProcsNoMatches(), "", func() {
						kit.Button(c, locales.RoutesCustomCondition(), kit.ButtonOptions{}).OnClick(func() { changeTab(pickCustom) })
					})
				}
			}
		})
	}, func() {
		ui.Text(c, fmt.Sprintf(locales.RoutesAddedCount(), len(tags))).FontSize(kit.FontTable).TextColor(k.Label3).Grow(1)
		kit.Button(c, locales.CommonDone(), kit.ButtonOptions{Variant: kit.Primary}).OnClick(func() { p.open = false })
	})
}

// customProcess adds a process by name, path or path regex.
func (w *Workspace) customProcess(c *ui.Context, p *processPicker, selected func(model.ProcessSelection) bool, add func(model.ProcessSelection)) {
	k := kit.T(c)
	types := []string{model.ProcessTypeName, model.ProcessTypePath, model.ProcessTypeRegex}
	labels := []string{locales.RoutesProcessName(), locales.SchemaExecutablePath(), locales.CommonProcessPathRegex()}
	placeholders := []string{locales.RoutesProcessNamePlaceholder(), locales.RoutesProcessPathPlaceholder(), locales.RoutesProcessRegexPlaceholder()}
	hints := []string{locales.RoutesProcessNameHint(), locales.RoutesProcessPathHint(), locales.RoutesProcessRegexHint()}
	if kit.Segmented(c, "custom-type", &p.custom, kit.Segment{Label: locales.CommonName()}, kit.Segment{Label: locales.CommonPath()}, kit.Segment{Label: locales.CommonRegex()}).Label(locales.RoutesCustomProcessType()).Changed() {
		p.invalid = ""
	}
	submit := func() {
		value := strings.TrimSpace(p.drafts[p.custom])
		switch {
		case value == "":
			p.invalid = locales.RoutesPleaseFill([]string{locales.RoutesProcessName(), locales.RoutesFullPath(), locales.RoutesPathRegex()}[p.custom])
			return
		case types[p.custom] == model.ProcessTypePath && !reAbsolutePath.MatchString(value):
			p.invalid = locales.RoutesErrNeedFullExePath()
			return
		}
		item := model.ProcessSelection{Source: model.ProcessSourceCustom, Type: types[p.custom], Value: value}
		if selected(item) {
			p.invalid = locales.RoutesErrConditionExists()
			return
		}
		add(item)
		p.drafts[p.custom], p.invalid = "", ""
	}
	ui.Text(c, labels[p.custom]).FontSize(kit.FontTable).TextColor(k.Label2)
	ui.Row(c).Gap(8).Children(func() {
		var in ui.Element
		ui.Column(c).Grow(1).MinWidth(0).Children(func() {
			in = kit.Input(c, fmt.Sprint("custom", p.custom), &p.drafts[p.custom], placeholders[p.custom]).Label(labels[p.custom])
		})
		if in.Changed() {
			p.invalid = ""
		}
		if in.Submitted() {
			submit()
		}
		label := locales.CommonAdd()
		if p.editing != nil {
			label = locales.CommonUpdate()
		}
		kit.Button(c, label, kit.ButtonOptions{Variant: kit.Primary}).OnClick(submit)
	})
	ui.Text(c, hints[p.custom]).FontSize(kit.FontCaption).TextColor(k.Label3)
	kit.FormError(c, p.invalid)
}
