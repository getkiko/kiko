package processes

import (
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/getkiko/kiko/app/mygo/locales"

	"github.com/egoist/mygo/ui"
	"github.com/getkiko/kiko/app/mygo/internal/kit"
	"github.com/getkiko/kiko/app/mygo/internal/ruleactions"
)

// statusLabels name the process states.
var statusLabels = locales.Lazy(func() map[string]string {
	return map[string]string{"running": locales.ProcsStatusRunning(), "sleep": locales.ProcsStatusSleeping(), "sleeping": locales.ProcsStatusSleeping(), "idle": locales.ProcsStatusIdle(),
		"stopped": locales.CommonStopped(), "zombie": locales.ProcsStatusZombie(), "blocked": locales.ProcsStatusWaiting(), "wait": locales.ProcsStatusWaiting()}
})

// confirmPopover asks to quit the process beside the button anchor
// names, when that button opened it.
func (w *Workspace) confirmPopover(c *ui.Context, trigger ui.Element, anchor string) {
	if w.confirmTarget == nil || w.confirmTarget.anchor != anchor {
		return
	}
	t := w.confirmTarget
	title, body, label := locales.ProcsQuitProcess(), locales.ProcsQuitBody(), locales.ProcsQuit()
	if t.force {
		title, body, label = locales.ProcsForceQuitProcess(), locales.ProcsForceQuitBody(), locales.ProcsForceQuit()
	}
	kit.ConfirmPopover(c, trigger, &w.confirm, kit.ConfirmOptions{
		Title: title, Message: fmt.Sprintf("%s\n%s · PID %d", body, t.process.Name, t.process.PID),
		Confirm: label, Danger: true, Run: w.signal,
	})
	if !w.confirm.Open && !w.confirm.Busy {
		w.confirmTarget = nil
	}
}

func (w *Workspace) inspector(c *ui.Context, v *view) {
	k := kit.T(c)
	p := *v.selected
	subtitle := fmt.Sprintf("PID %d", p.PID)
	if w.selection != nil && w.selection.group {
		// A group shows its own process's PID with its count.
		subtitle += fmt.Sprintf(locales.ProcsProcessCountSuffix(), len(v.members))
	}
	user := p.User
	if user == "" {
		user = "—"
	}
	kit.ScrollingInspector(c, p.Name, subtitle+" · "+user, func() { w.icon(c, p, true) }, nil, func() { w.details = false }, func() {
		if v.exited {
			ui.Text(c, locales.ProcsExitedSnapshot()).FontSize(kit.FontTable).TextColor(k.Label3)
		}
		disabled := v.exited || p.PID <= 1
		ui.Row(c).Gap(8).Shrink(0).Children(func() {
			quit := kit.Button(c, locales.ProcsQuit(), kit.ButtonOptions{Small: true, Disabled: disabled}).Grow(1)
			if quit.Clicked() && !disabled {
				w.askQuit(p, false, "quit")
			}
			w.confirmPopover(c, quit, "quit")
			force := kit.Button(c, locales.ProcsForceQuit(), kit.ButtonOptions{Small: true, Variant: kit.Danger, Disabled: disabled}).Grow(1)
			if force.Clicked() && !disabled {
				w.askQuit(p, true, "force")
			}
			w.confirmPopover(c, force, "force")
			canReveal := p.Path != "" && !v.exited
			reveal := kit.IconButton(c, kit.SymFolder, locales.ProcsRevealProcessFile(), kit.IconButtonOptions{Size: kit.SmallControl, IconSize: 15, Disabled: !canReveal, Hint: locales.ProcsRevealInFileManager()})
			if reveal.Clicked() && canReveal {
				w.reveal(p)
			}
		})
		ui.Row(c).Gap(8).Shrink(0).Children(func() {
			kit.Button(c, locales.CommonConnections(), kit.ButtonOptions{Small: true, Icon: kit.SymCable, Hint: locales.ProcsViewInConnections()}).Grow(1).PopoverMenuButton(func(menu *ui.Menu) {
				if menu.Item(fmt.Sprintf(locales.ProcsThisProcess(), p.PID)).Disabled(p.PID <= 0).Chosen() {
					w.showConnections(p, true)
				}
				if menu.Item(locales.ProcsAllSameName(connectionName(p))).Disabled(connectionName(p) == "").Chosen() {
					w.showConnections(p, false)
				}
			})
			if kit.Button(c, locales.CommonUsage(), kit.ButtonOptions{Small: true, Icon: kit.SymActivity, Disabled: p.Path == "", Hint: locales.ProcsViewInUsage()}).Grow(1).Clicked() {
				w.showUsage(p)
			}
			target := ruleTarget(p)
			kit.Button(c, locales.CommonAddToRule(), kit.ButtonOptions{Small: true, Icon: kit.SymRoute, Disabled: !ruleactions.Available(w.store, target)}).
				Grow(1).PopoverMenuButton(func(menu *ui.Menu) { ruleactions.Items(menu, w.env, w.store, target) })
		})
		var points []sample
		if w.selection != nil {
			points = w.history[w.selection.identity]
		}
		cpu, memory := make([]*float64, len(points)), make([]*float64, len(points))
		for i, s := range points {
			cpu[i], memory[i] = s.cpu, s.memory
		}
		cpuValue := "—"
		if p.CPU != nil {
			cpuValue = FormatPercent(p.CPU, 0) + "%"
		}
		kit.DotChart(c, cpu, kit.DotChartOptions{Label: "CPU", Value: cpuValue, Tone: kit.ChartBlue, MinimumScale: 100})
		kit.DotChart(c, memory, kit.DotChartOptions{Label: locales.CommonMemory(), Value: FormatBytes(p.Memory), Tone: kit.ChartGreen, MinimumScale: 1 << 30})

		kit.Section(c, locales.ProcsDetails(), nil, func() {
			io := func(rate, total *float64) string {
				r := "—"
				if rate != nil {
					r = FormatBytes(rate) + "/s"
				}
				return r + " · " + FormatBytes(total)
			}
			wakeups := "—"
			if p.Wakeups != nil {
				wakeups = fmt.Sprintf(locales.ProcsPerSecond(), *p.Wakeups)
			}
			started := "—"
			if p.StartedAt != 0 && w.snapshot != nil {
				started = FormatStartedAt(p.StartedAt, w.snapshot.CapturedAt)
				uptime := max(0, float64(w.snapshot.CapturedAt-p.StartedAt)/1000)
				started += " · " + FormatUptime(&uptime)
			}
			status := statusLabels()[p.Status]
			switch {
			case v.exited:
				status = locales.ProcsExited()
			case status == "" && p.Status != "":
				status = p.Status
			case status == "":
				status = "—"
			}
			kit.Property(c, "PID", strconv.Itoa(p.PID))
			kit.Property(c, locales.ProcsCpuTime(), FormatCPUTime(p.CPUTime))
			kit.Property(c, locales.ProcsThreads(), FormatCount(p.Threads))
			kit.Property(c, locales.ProcsResidentMemory(), FormatBytes(p.ResidentMemory))
			kit.Property(c, locales.ProcsVirtualMemory(), FormatBytes(p.VirtualMemory))
			kit.Property(c, locales.ProcsPower(), FormatPower(p.Power))
			kit.Property(c, locales.ProcsWakeups(), wakeups)
			kit.Property(c, locales.ProcsDiskRead(), io(p.ReadRate, p.ReadBytes))
			kit.Property(c, locales.ProcsDiskWrite(), io(p.WriteRate, p.WriteBytes))
			kit.Property(c, locales.ProcsReceived(), io(p.ReceiveRate, p.ReceivedBytes))
			kit.Property(c, locales.ProcsSent(), io(p.SendRate, p.SentBytes))
			kit.PropertyWith(c, locales.ProcsStartTime(), func() {
				ui.Text(c, started).FontSize(kit.FontTable).SingleLine().Ellipsis("…").MinWidth(0)
			})
			kit.Property(c, locales.CommonStatus(), status)
		})

		var parent *Process
		for i := range v.processes {
			if v.processes[i].PID == p.PPID {
				parent = &v.processes[i]
				break
			}
		}
		kit.Section(c, locales.ProcsParent(), nil, func() {
			if parent != nil {
				if w.related(c, *parent, strconv.Itoa(parent.PID), "").Clicked() {
					w.selectProcess(*parent, v)
				}
				return
			}
			text := "—"
			if p.PPID > 0 {
				text = fmt.Sprintf("PID %d", p.PPID)
			}
			ui.Text(c, text).FontSize(kit.FontTable).TextColor(k.Label3)
		})

		var related []Process
		if w.selection != nil && w.selection.group {
			for _, m := range v.members {
				if m.PID != p.PID {
					related = append(related, m)
				}
			}
		} else {
			for _, m := range v.processes {
				if m.PPID == p.PID && m.PID != p.PID && InFilter(m, v.filter) {
					related = append(related, m)
				}
			}
		}
		slices.SortStableFunc(related, Compare(SortCPU, true))
		if len(related) > 0 {
			title := locales.ProcsChildren()
			if w.selection != nil && w.selection.group {
				switch v.mode {
				case ModeApp:
					title = locales.ProcsOtherInApp()
				case ModeName:
					title = locales.ProcsSameName()
				}
			}
			kit.Section(c, fmt.Sprintf("%s · %d", title, len(related)), nil, func() {
				for _, m := range related {
					ui.Box(c.Key(Identity(m))).Children(func() {
						cpu := "—"
						if m.CPU != nil {
							cpu = FormatPercent(m.CPU, 1) + "%"
						}
						if w.related(c, m, cpu, FormatBytes(m.Memory)).Clicked() {
							w.selectProcess(m, v)
						}
					})
				}
			})
		}
		w.code(c, locales.ProcsCommand(), p.Command, false)
		w.code(c, locales.CommonPath(), p.Path, true)
		if w.snapshot != nil {
			for _, warning := range w.snapshot.Warnings {
				ui.Text(c, warning).FontSize(kit.FontTable).TextColor(k.Label3).Wrap()
			}
		}
	})
}

// related is a button for a parent, child or member process.
func (w *Workspace) related(c *ui.Context, p Process, detail, second string) ui.Element {
	k := kit.T(c)
	b := ui.ButtonBase(c).MinHeight(28).PaddingX(5).Gap(8).Radius(8).FontSize(kit.FontTable).Label(p.Name).Transition(kit.HoverMotion)
	if b.Pressed() {
		b.Background(k.Fill2)
	} else if b.Hovered() {
		b.Background(k.Fill)
	}
	b.Children(func() {
		w.icon(c, p, false)
		ui.Text(c, p.Name).SingleLine().Ellipsis("…").Grow(1).MinWidth(0)
		d := ui.Text(c, detail).TextColor(k.Label3).FontFeatures("tnum").SingleLine().TextAlign(ui.End)
		if second != "" {
			d.Width(48)
			ui.Text(c, second).TextColor(k.Label3).FontFeatures("tnum").SingleLine().Width(65).TextAlign(ui.End)
		}
	})
	return b
}

// code shows a command (or a plain path) with its directory muted and the
// executable in bold, a copy button, and folding past four lines.
func (w *Workspace) code(c *ui.Context, label, value string, plain bool) {
	k := kit.T(c)
	ui.Column(c).Gap(8).Shrink(0).Children(func() {
		ui.Row(c).Children(func() {
			ui.Text(c, label).FontSize(kit.FontTable).FontWeight(600).TextColor(k.Label3).Grow(1)
			icon := kit.SymCopy
			if w.copied == label {
				icon = kit.SymCheck
			}
			copyButton := kit.IconButton(c, icon, locales.ProcsCopyLabel(label), kit.IconButtonOptions{Size: 20, IconSize: 12, Disabled: value == ""})
			if copyButton.Clicked() && value != "" {
				c.WriteClipboard(value)
				w.copied, w.copiedAt = label, time.Now()
			}
		})
		shown := value
		if shown == "" {
			shown = "—"
		}
		body := ui.Column(c).Padding(12).Radius(12).Background(k.Fill)
		if plain {
			body.Padding(0).Background(ui.Color{})
		}
		body.Children(func() {
			var text ui.Element
			if plain {
				text = ui.Text(c, shown).TextColor(ui.Hex("#86868A"))
			} else {
				dir, exe, args := CodeParts(shown, false)
				text = ui.RichText(c,
					ui.Span{Text: dir, Color: k.Label3},
					ui.Span{Text: exe, Weight: 600, Color: k.Label},
					ui.Span{Text: args},
				)
			}
			text.Font(kit.MonoFont).FontSize(11).Wrap().Selectable()
			long := !plain && (len(value) > 180 || strings.Count(value, "\n") >= 4)
			if long && !w.codeExpanded {
				text.MaxLines(4).Ellipsis("…")
			}
			if long {
				toggle := locales.ProcsShowMore()
				if w.codeExpanded {
					toggle = locales.ProcsShowLess()
				}
				b := ui.ButtonBase(c).Gap(4).Margin(8, 0, 0).FontSize(kit.FontTable).TextColor(k.Label3).Label(toggle)
				b.Children(func() {
					ui.Text(c, toggle)
					chev := kit.Icon(c, kit.SymChevronDown, 12)
					if w.codeExpanded {
						chev.Rotate(180)
					}
				})
				if b.Clicked() {
					w.codeExpanded = !w.codeExpanded
				}
			}
		})
	})
}
