package settings

import (
	"bytes"
	"context"
	"strconv"
	"strings"
	"time"

	"github.com/getkiko/kiko/app/mygo/locales"

	"github.com/egoist/mygo/ui"
	"github.com/getkiko/kiko/app/mygo/internal/api"
	"github.com/getkiko/kiko/app/mygo/internal/env"
	"github.com/getkiko/kiko/app/mygo/internal/kit"
	"github.com/getkiko/kiko/app/mygo/internal/servers"
	"github.com/getkiko/kiko/app/mygo/internal/timefmt"
)

// serversPage is Settings › Servers: the servers this app opens a window
// for — the local server and the paired remote servers — with adding,
// renaming, pairing
// again and removing them. The list belongs to the app, so every window
// shows the same.
type serversPage struct {
	w *Workspace

	pair    pairDialog
	rename  renameDialog
	menus   map[string]bool
	confirm map[string]*kit.ConfirmState
}

func newServersPage(w *Workspace) *serversPage {
	p := &serversPage{w: w, menus: map[string]bool{}, confirm: map[string]*kit.ConfirmState{}}
	p.pair.w = w
	p.rename.w = w
	return p
}

// open shows the page; "add" opens the add dialog, "repair:<id>" pairs
// that server again.
func (p *serversPage) open(action string) {
	switch {
	case action == "add":
		p.pair.open("")
	case strings.HasPrefix(action, "repair:"):
		p.pair.open(strings.TrimPrefix(action, "repair:"))
	}
}

func (p *serversPage) view(c *ui.Context) {
	dir, ok := p.w.env.Directory()
	kit.Workspace(c, func() {
		kit.PreferencesForm(c, func() {
			backRow(c, p.w)
			kit.PaneTitle(c, locales.CommonServers(), locales.SettingsServersIntro(), func() {
				if ok {
					kit.Button(c, locales.DnsAddServer2(), kit.ButtonOptions{Variant: kit.Primary, Icon: kit.SymPlus}).OnClick(func() { p.pair.open("") })
				}
			})
			if !ok {
				kit.Notice(c, kit.AccentTone, "", locales.SettingsNoServerList(), nil)
				return
			}
			footer := ""
			if dir.InsecureTokens() {
				footer = locales.SettingsNoKeychain()
			}
			list := dir.Servers()
			kit.SettingsGroup(c, locales.SettingsServerList(), footer, func() {
				for _, s := range list {
					ui.Column(c.Key(s.ID)).Children(func() { p.row(c, dir, s) })
				}
			})
			kit.SettingsGroup(c, locales.SettingsWindows(), "", func() {
				kit.SettingsRow(c, locales.SettingsRestoreWindows(), locales.SettingsRestoreWindowsHint(), func() {
					on := dir.RestoreWindows()
					if kit.Switch(c, &on, locales.SettingsRestoreWindows()).Changed() {
						p.w.env.Run(func(context.Context) error { return dir.SetRestoreWindows(on) }, p.w.env.ToastError)
					}
				})
			})
		})
	})
	if ok {
		p.pair.view(c, dir)
		p.rename.view(c, dir)
	}
}

// row is a server: its color, name, address, short fingerprint and last
// connection, with "Open" and a menu of the rest.
func (p *serversPage) row(c *ui.Context, dir env.ServerDirectory, s servers.Server) {
	k := kit.T(c)
	current := s.ID == p.w.env.Target.ID || (s.ID == servers.LocalID && p.w.env.Target.ID == "")
	ui.Row(c).MinHeight(kit.SettingsRowH).PaddingY(10).Gap(12).Children(func() {
		ui.Box(c).Size(28, 28).Radius(8).Center().Background(serverColor(k, s)).Shrink(0).Children(func() {
			icon := kit.SymServer
			if !s.Remote() {
				icon = kit.SymLaptop
			}
			kit.Icon(c, icon, 15).TextColor(ui.Hex("#FFFFFF"))
		})
		ui.Column(c).Grow(1).MinWidth(0).Gap(2).Children(func() {
			ui.Row(c).Gap(6).Children(func() {
				ui.Text(c, s.Name).FontSize(kit.FontBody).FontWeight(500).SingleLine().Ellipsis("…").MinWidth(0)
				if current {
					kit.Badge(c, locales.SettingsCurrentWindow(), kit.AccentTone)
				}
			})
			ui.Text(c, serverDetail(s, time.Now())).FontSize(kit.FontCaption).TextColor(k.Label3).FontFeatures("tnum").
				SingleLine().Ellipsis("…").Selectable()
		})
		ui.Row(c).Gap(6).Shrink(0).Children(func() {
			kit.Button(c, locales.SettingsOpen(), kit.ButtonOptions{Small: true}).Label(locales.SettingsOpenName(s.Name)).OnClick(func() { dir.OpenServer(s.ID) })
			if !s.Remote() {
				return
			}
			open := p.menus[s.ID]
			more := kit.IconButton(c, kit.SymEllipsis, locales.SettingsNameActions(s.Name), kit.IconButtonOptions{})
			if more.Clicked() {
				open = !open
			}
			confirm := p.confirm[s.ID]
			if confirm == nil {
				confirm = &kit.ConfirmState{}
				p.confirm[s.ID] = confirm
			}
			kit.ActionMenu(c, more, &open, []kit.ActionGroup{{Label: s.Name, Items: []kit.ActionItem{
				{ID: "rename", Label: locales.CommonRename(), Icon: kit.SymPencil, Run: func() { p.rename.open(s) }},
				{ID: "repair", Label: locales.CommonPairAgain(), Icon: kit.SymKeyRound, Run: func() { p.pair.open(s.ID) }},
				{ID: "remove", Label: locales.CommonRemove(), Icon: kit.SymTrash2, Danger: true, Run: func() { confirm.Open = true }},
			}}}, kit.ActionMenuOptions{Label: locales.SettingsNameActions(s.Name)})
			p.menus[s.ID] = open
			// The confirmation anchors to the menu's button, which stays.
			kit.ConfirmPopover(c, more, confirm, kit.ConfirmOptions{
				Title:   locales.SettingsRemoveNameQ(s.Name),
				Message: locales.SettingsRemoveServerMsg(),
				Confirm: locales.CommonRemove(), Danger: true,
				Run: func(done func(error)) {
					p.w.env.Run(func(ctx context.Context) error { return dir.RemoveServer(ctx, s.ID) }, func(err error) {
						if err == nil {
							p.w.env.Toast(locales.SettingsRemovedName(s.Name))
						}
						done(err)
					})
				},
			})
		})
	})
}

// serverDetail is a server's second line: address, fingerprint and last
// connection.
func serverDetail(s servers.Server, now time.Time) string {
	parts := []string{s.Address()}
	if !s.Remote() {
		parts = append(parts, locales.SettingsLocalServer())
		return strings.Join(parts, " · ")
	}
	if fp := s.Pin(); fp != nil {
		parts = append(parts, locales.SettingsFingerprintShort(api.ShortFingerprint(fp)))
	}
	if s.LastConnected.IsZero() {
		parts = append(parts, locales.SettingsNotConnectedYet())
	} else {
		parts = append(parts, locales.SettingsLastConnected(relativeTime(s.LastConnected, now)))
	}
	return strings.Join(parts, " · ")
}

// relativeTime is a past time in words: "just now", "N minutes ago",
// "N hours ago", or the date.
func relativeTime(t, now time.Time) string {
	d := now.Sub(t)
	switch {
	case d < time.Minute:
		return locales.CommonJustNow()
	case d < time.Hour:
		return locales.SettingsMinutesAgo(strconv.Itoa(int(d.Minutes())))
	case d < 24*time.Hour:
		return locales.SettingsHoursAgo(strconv.Itoa(int(d.Hours())))
	}
	return timefmt.Format(t, "2006-01-02")
}

// serverColor is a server's accent: its own color, the accent for the local
// server.
func serverColor(k *kit.Tokens, s servers.Server) ui.Color {
	if s.Color != "" {
		return ui.Hex(s.Color)
	}
	return k.Accent
}

// backRow returns to the main settings page.
func backRow(c *ui.Context, w *Workspace) {
	ui.Row(c).Margin(0, 0, 14).Shrink(0).Children(func() {
		back := kit.Button(c, locales.CommonSettings(), kit.ButtonOptions{Variant: kit.TextButton, Small: true, Icon: kit.SymArrowLeft}).
			Label(locales.RoutesBackToSettings()).OnClick(w.back)
		if w.focusBack {
			back.Focus()
			w.focusBack = false
		}
	})
}

// pairDialog adds a server, from a pairing string or by hand, or pairs a
// listed one again. A certificate seen for the first time (or changed)
// pairs only after the user compared its fingerprint.
type pairDialog struct {
	w *Workspace

	shown  bool
	id     string // the server paired again; "" adds one
	mode   int    // 0 pairing string, 1 by hand
	uri    string
	addr   string
	code   string
	busy   bool
	err    string
	seen   []byte // the certificate to confirm
	trust  []byte // the certificate confirmed
	result string
}

func (d *pairDialog) open(id string) {
	*d = pairDialog{w: d.w, shown: true, id: id}
}

func (d *pairDialog) title(dir env.ServerDirectory) string {
	if d.id == "" {
		return locales.DnsAddServer2()
	}
	for _, s := range dir.Servers() {
		if s.ID == d.id {
			return locales.SettingsRepairName(s.Name)
		}
	}
	return locales.CommonPairAgain()
}

func (d *pairDialog) submit(dir env.ServerDirectory) {
	if d.busy {
		return
	}
	d.busy, d.err = true, ""
	id, mode, uri, addr, code, trust := d.id, d.mode, strings.TrimSpace(d.uri), d.addr, strings.TrimSpace(d.code), d.trust
	var seen []byte
	confirm := func(fp []byte) bool {
		if trust != nil && bytes.Equal(fp, trust) {
			return true
		}
		seen = bytes.Clone(fp)
		return false
	}
	env.Go(d.w.env, func(ctx context.Context) (servers.Server, error) {
		switch {
		case id != "" && mode == 0:
			return servers.Server{ID: id}, dir.RepairServer(ctx, id, uri, confirm)
		case id != "":
			return servers.Server{ID: id}, dir.RepairServer(ctx, id, code, confirm)
		case mode == 0:
			return dir.AddServer(ctx, uri)
		default:
			return dir.AddServerManual(ctx, addr, code, confirm)
		}
	}, func(s servers.Server, err error) {
		d.busy = false
		if err != nil {
			if seen != nil {
				// A certificate to compare first: shown, then trusted.
				d.seen, d.err = seen, ""
				return
			}
			d.err = err.Error()
			return
		}
		d.shown = false
		if id == "" {
			d.w.env.Toast(locales.SettingsAddedName(s.Name))
			dir.OpenServer(s.ID)
		} else {
			d.w.env.Toast(locales.SettingsRepaired())
		}
	})
}

func (d *pairDialog) view(c *ui.Context, dir env.ServerDirectory) {
	if !d.shown {
		return
	}
	k := kit.T(c)
	kit.Dialog(c, &d.shown, d.title(dir), 480, func() {
		if d.seen != nil {
			d.fingerprintView(c)
			return
		}
		kit.Segmented(c, "mode", &d.mode, kit.Segment{Label: locales.SettingsPairingString()}, kit.Segment{Label: locales.SettingsManualEntry()}).Label(locales.SettingsPairingMethod())
		if d.mode == 0 {
			ui.Text(c, locales.SettingsPairStringHint()).
				FontSize(kit.FontCaption).TextColor(k.Label3).Wrap()
			kit.TextArea(c, "uri", &d.uri, "kiko-pair://…", true).Label(locales.SettingsPairingString()).MinHeight(72)
		} else {
			if d.id == "" {
				kit.FormRow(c, locales.CommonAddress(), locales.SettingsAddressHint(), func() {
					kit.Input(c, "addr", &d.addr, "nas.local:9443").Label(locales.SchemaServerAddress())
				})
			}
			kit.FormRow(c, locales.SettingsPairingCode(), locales.SettingsPairingCodeHint(), func() {
				kit.Input(c, "code", &d.code, "ABCD-EFGH").Label(locales.SettingsPairingCode()).Font(kit.MonoFont)
			})
			ui.Text(c, locales.SettingsManualHint()).
				FontSize(kit.FontCaption).TextColor(k.Label3).Wrap()
		}
		kit.FormError(c, d.err)
	}, func() {
		kit.Button(c, locales.CommonCancel(), kit.ButtonOptions{}).OnClick(func() { d.shown = false })
		if d.seen != nil {
			kit.Button(c, locales.SettingsFingerprintMatchPair(), kit.ButtonOptions{Variant: kit.Primary, Disabled: d.busy}).OnClick(func() {
				d.trust, d.seen = d.seen, nil
				d.submit(dir)
			})
			return
		}
		ready := strings.TrimSpace(d.uri) != ""
		if d.mode == 1 {
			ready = strings.TrimSpace(d.code) != "" && (d.id != "" || strings.TrimSpace(d.addr) != "")
		}
		label := locales.SettingsPair()
		if d.busy {
			label = locales.SettingsPairing()
		}
		kit.Button(c, label, kit.ButtonOptions{Variant: kit.Primary, Disabled: d.busy || !ready}).OnClick(func() { d.submit(dir) })
	})
}

// fingerprintView asks to compare the server's certificate.
func (d *pairDialog) fingerprintView(c *ui.Context) {
	k := kit.T(c)
	title := locales.SettingsVerifyFingerprint()
	message := locales.SettingsVerifyFingerprintMsg()
	if d.id != "" {
		title = locales.CommonCertChanged()
		message = locales.SettingsCertChangedMsg()
	}
	tone := kit.WarningTone
	if d.id != "" {
		tone = kit.DangerTone
	}
	kit.Notice(c, tone, title, message, nil)
	ui.Column(c).Gap(4).Padding(10, 12).Radius(10).Background(k.Surface2).Shrink(0).Children(func() {
		ui.Text(c, "SHA-256").FontSize(kit.FontCaption).TextColor(k.Label3)
		ui.Text(c, api.GroupFingerprint(d.seen)).Font(kit.MonoFont).FontSize(13).Selectable().Wrap()
	})
}

// renameDialog names a remote server.
type renameDialog struct {
	w     *Workspace
	shown bool
	id    string
	name  string
	err   string
}

func (d *renameDialog) open(s servers.Server) {
	*d = renameDialog{w: d.w, shown: true, id: s.ID, name: s.Name}
}

func (d *renameDialog) view(c *ui.Context, dir env.ServerDirectory) {
	if !d.shown {
		return
	}
	save := func() {
		id, name := d.id, d.name
		d.w.env.Run(func(context.Context) error { return dir.RenameServer(id, name) }, func(err error) {
			if err != nil {
				d.err = err.Error()
				return
			}
			d.shown = false
		})
	}
	kit.Dialog(c, &d.shown, locales.SettingsRenameServer(), 400, func() {
		kit.FormRow(c, locales.CommonName(), "", func() {
			in := kit.Input(c, "name", &d.name, "").Label(locales.SettingsServerName()).AutoFocus()
			if in.Submitted() {
				save()
			}
		})
		kit.FormError(c, d.err)
	}, func() {
		kit.Button(c, locales.CommonCancel(), kit.ButtonOptions{}).OnClick(func() { d.shown = false })
		kit.Button(c, locales.CommonSave(), kit.ButtonOptions{Variant: kit.Primary, Disabled: strings.TrimSpace(d.name) == ""}).OnClick(save)
	})
}
