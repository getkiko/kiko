package settings

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/getkiko/kiko/app/mygo/locales"

	"github.com/egoist/mygo/ui"
	"github.com/getkiko/kiko/app/mygo/internal/api"
	"github.com/getkiko/kiko/app/mygo/internal/env"
	"github.com/getkiko/kiko/app/mygo/internal/kit"
	"github.com/getkiko/kiko/app/mygo/internal/timefmt"
)

// remotePage is Settings › Remote Access of the server this window shows: its TLS
// listener for other devices, pairing a new device, and the devices
// paired, which can be revoked. It works the same on the local server and on a remote
// server reached through it.
type remotePage struct {
	w *Workspace

	status    *api.RemoteStatus
	statusErr string
	listen    string
	saving    bool

	pairing    *api.Pairing
	pairingErr string
	pairBusy   bool

	devices    []api.RemoteDevice
	devicesErr string
	revoke     map[string]*kit.ConfirmState
}

func newRemotePage(w *Workspace) *remotePage {
	return &remotePage{w: w, revoke: map[string]*kit.ConfirmState{}}
}

// load reads the remote access state and the paired devices.
func (p *remotePage) load() {
	env.Go(p.w.env, func(ctx context.Context) (api.RemoteStatus, error) {
		return p.w.env.API.Remote(ctx)
	}, func(status api.RemoteStatus, err error) {
		if err != nil {
			p.statusErr = errorText(err, locales.CommonLoadFailed())
			return
		}
		p.statusErr = ""
		p.adopt(status)
	})
	p.loadDevices()
}

func (p *remotePage) adopt(status api.RemoteStatus) {
	p.status = &status
	p.listen = status.Listen
}

func (p *remotePage) loadDevices() {
	env.Go(p.w.env, func(ctx context.Context) ([]api.RemoteDevice, error) {
		return p.w.env.API.RemoteDevices(ctx)
	}, func(devices []api.RemoteDevice, err error) {
		if err != nil {
			p.devicesErr = errorText(err, locales.CommonLoadFailed())
			return
		}
		p.devices, p.devicesErr = devices, ""
	})
}

// save writes the remote access settings.
func (p *remotePage) save(enabled bool, listen string) {
	if p.saving {
		return
	}
	p.saving = true
	settings := api.RemoteSettings{Enabled: enabled, Listen: strings.TrimSpace(listen)}
	env.Go(p.w.env, func(ctx context.Context) (api.RemoteStatus, error) {
		return p.w.env.API.SetRemote(ctx, settings)
	}, func(status api.RemoteStatus, err error) {
		p.saving = false
		if err != nil {
			p.w.env.Toast(errorText(err, locales.SettingsSaveFailed()))
			return
		}
		p.adopt(status)
		if !status.Enabled {
			p.pairing = nil
		}
	})
}

func (p *remotePage) createPairing() {
	if p.pairBusy {
		return
	}
	p.pairBusy, p.pairingErr = true, ""
	env.Go(p.w.env, func(ctx context.Context) (api.Pairing, error) {
		return p.w.env.API.CreatePairing(ctx)
	}, func(pairing api.Pairing, err error) {
		p.pairBusy = false
		if err != nil {
			p.pairingErr = errorText(err, locales.SettingsPairingCodeFailed())
			return
		}
		p.pairing = &pairing
	})
}

func (p *remotePage) view(c *ui.Context) {
	k := kit.T(c)
	kit.Workspace(c, func() {
		kit.PreferencesForm(c, func() {
			backRow(c, p.w)
			kit.PaneTitle(c, locales.SettingsRemoteAccess(), locales.SettingsRemoteAccessIntro(targetName(p.w.env.Target)), nil)
			if p.w.info != nil && !p.w.info.Capabilities["remoteAccess"] {
				kit.Notice(c, kit.WarningTone, "", locales.SettingsRemoteUnsupported(), nil)
				return
			}
			if p.statusErr != "" && p.status == nil {
				kit.Notice(c, kit.DangerTone, locales.SettingsRemoteStatusFailed(), p.statusErr, func() {
					kit.Button(c, locales.CommonRetry(), kit.ButtonOptions{Small: true}).OnClick(p.load)
				})
				return
			}
			if p.status == nil {
				ui.Row(c).Gap(8).Padding(12, 14).Children(func() {
					ui.Spinner(c)
					ui.Text(c, locales.CommonLoading2()).FontSize(kit.FontBody).TextColor(k.Label3)
				})
				return
			}
			p.accessGroup(c)
			if p.status.Enabled {
				p.pairingGroup(c)
			}
			p.devicesGroup(c)
		})
	})
}

func targetName(t env.Target) string {
	if t.Name == "" {
		return locales.CommonThisDevice()
	}
	return t.Name
}

func (p *remotePage) accessGroup(c *ui.Context) {
	k := kit.T(c)
	status := p.status
	footer := ""
	if !p.w.env.Target.Remote && p.w.env.Shell != nil && p.w.env.Shell.Platform() == "darwin" {
		footer = locales.SettingsRemoteFirewallHint()
	}
	kit.SettingsGroup(c, locales.SettingsRemoteAccess(), footer, func() {
		kit.SettingsRow(c, locales.SettingsAllowRemoteAccess(), remoteState(status), func() {
			on := status.Enabled
			sw := kit.Switch(c, &on, locales.SettingsAllowRemoteAccess())
			if p.saving {
				sw.Disabled(true)
			} else if sw.Changed() {
				p.save(on, p.listen)
			}
		})
		kit.SettingsRow(c, locales.SchemaListen(), locales.SettingsListenHint(), func() {
			ui.Column(c).Width(150).Children(func() {
				in := kit.Input(c, "remote-listen", &p.listen, ":9443").Label(locales.SchemaListen()).FontFeatures("tnum")
				if in.Submitted() && p.listen != status.Listen {
					p.save(status.Enabled, p.listen)
				}
			})
			if strings.TrimSpace(p.listen) != status.Listen {
				kit.Button(c, locales.CommonSave(), kit.ButtonOptions{Small: true, Variant: kit.Primary, Disabled: p.saving}).
					Label(locales.SettingsSaveListenAddress()).OnClick(func() { p.save(status.Enabled, p.listen) })
			}
		})
		if fp, err := api.ParseFingerprint(status.Fingerprint); err == nil {
			kit.SettingsRow(c, locales.SettingsCertFingerprint(), "", func() {
				ui.Text(c, api.GroupFingerprint(fp)).Font(kit.MonoFont).FontSize(11).TextColor(k.Label2).
					Selectable().Wrap().MaxWidth(330)
				kit.IconButton(c, kit.SymCopy, locales.SettingsCopyCertFingerprint(), kit.IconButtonOptions{}).OnClick(func() {
					c.WriteClipboard(status.Fingerprint)
					p.w.env.Toast(locales.SettingsCertFingerprintCopied())
				})
			})
		}
		if status.Running && len(status.Addresses) > 0 {
			kit.SettingsRow(c, locales.SettingsAccessAddresses(), strings.Join(status.Addresses, "\n"), nil)
		}
	})
}

// remoteState is the listener's state in words.
func remoteState(s *api.RemoteStatus) string {
	switch {
	case s.Error != "":
		return locales.SettingsStartFailed(s.Error)
	case s.Running:
		return locales.SettingsRunningListen(s.Listen)
	case s.Enabled:
		return locales.SettingsStarting()
	}
	return locales.SettingsRemoteOff()
}

func (p *remotePage) pairingGroup(c *ui.Context) {
	k := kit.T(c)
	kit.SettingsGroup(c, locales.SettingsPairNewDevice(), locales.SettingsPairNewDeviceHint(), func() {
		pairing := p.pairing
		var left time.Duration
		if pairing != nil {
			if expires, err := time.Parse(time.RFC3339, pairing.ExpiresAt); err == nil {
				left = time.Until(expires)
			}
		}
		if pairing == nil || left <= 0 {
			description := ""
			if pairing != nil {
				description = locales.SettingsPairingCodeExpired()
			}
			kit.SettingsRow(c, locales.SettingsPairingCode(), description, func() {
				kit.Button(c, locales.SettingsGeneratePairingCode(), kit.ButtonOptions{Small: true, Variant: kit.Primary, Disabled: p.pairBusy}).OnClick(p.createPairing)
			})
			if p.pairingErr != "" {
				ui.Box(c).PaddingY(8).Children(func() { kit.FormError(c, p.pairingErr) })
			}
			return
		}
		// The countdown ticks each second.
		c.After(max(left%time.Second, 50*time.Millisecond))
		kit.SettingsRow(c, locales.SettingsPairingCode(), fmt.Sprintf(locales.SettingsPairingTimeLeft(), int(left.Minutes()), int(left.Seconds())%60), func() {
			ui.Text(c, pairing.Code).Font(kit.MonoFont).FontSize(20).FontWeight(600).Selectable()
			kit.Button(c, locales.SettingsRegenerate(), kit.ButtonOptions{Small: true, Disabled: p.pairBusy}).OnClick(p.createPairing)
		})
		ui.Column(c).PaddingY(10).Gap(6).Children(func() {
			ui.Row(c).Gap(8).Children(func() {
				ui.Text(c, locales.SettingsPairingString()).FontSize(kit.FontBody).Grow(1)
				kit.Button(c, locales.CommonCopy(), kit.ButtonOptions{Small: true, Icon: kit.SymCopy}).Label(locales.SettingsCopyPairingString()).OnClick(func() {
					c.WriteClipboard(pairing.URI)
					p.w.env.Toast(locales.SettingsPairingStringCopied())
				})
			})
			ui.Text(c, pairing.URI).Font(kit.MonoFont).FontSize(11).TextColor(k.Label2).Selectable().Wrap()
		})
	})
}

func (p *remotePage) devicesGroup(c *ui.Context) {
	k := kit.T(c)
	kit.SettingsGroup(c, locales.SettingsPairedDevices(), locales.SettingsPairedDevicesHint(), func() {
		if p.devicesErr != "" {
			kit.SettingsRow(c, locales.SettingsDeviceListFailed(), p.devicesErr, func() {
				kit.Button(c, locales.CommonRetry(), kit.ButtonOptions{Small: true}).OnClick(p.loadDevices)
			})
			return
		}
		if len(p.devices) == 0 {
			ui.Text(c, locales.SettingsNoPairedDevices()).FontSize(kit.FontBody).TextColor(k.Label3).PaddingY(16)
			return
		}
		self := ""
		if p.w.info != nil && p.w.info.Client != nil {
			self = p.w.info.Client.ID
		}
		for _, d := range p.devices {
			ui.Column(c.Key(d.ID)).Children(func() {
				description := deviceDetail(d, time.Now())
				name := d.Name
				if d.ID == self {
					name += locales.SettingsThisDeviceSuffix()
				}
				kit.SettingsRow(c, name, description, func() {
					state := p.revoke[d.ID]
					if state == nil {
						state = &kit.ConfirmState{}
						p.revoke[d.ID] = state
					}
					b := kit.Button(c, locales.SettingsRevoke(), kit.ButtonOptions{Small: true, Variant: kit.TextButton}).Label(locales.SettingsRevokeName(d.Name))
					if b.Clicked() {
						state.Open = true
					}
					message := locales.SettingsRevokeMsg()
					if d.ID == self {
						message = locales.SettingsRevokeSelfMsg()
					}
					kit.ConfirmPopover(c, b, state, kit.ConfirmOptions{Title: locales.SettingsRevokeNameQ(d.Name), Message: message,
						Confirm: locales.SettingsRevokeDevice(), Danger: true, Run: func(done func(error)) {
							id := d.ID
							p.w.env.Run(func(ctx context.Context) error { return p.w.env.API.RevokeDevice(ctx, id) }, func(err error) {
								if err != nil {
									done(fmt.Errorf("%s", errorText(err, locales.SettingsRevokeFailed())))
									return
								}
								done(nil)
								p.loadDevices()
							})
						}})
				})
			})
		}
	})
}

// deviceDetail is a device's last address and when it was last seen.
func deviceDetail(d api.RemoteDevice, now time.Time) string {
	var parts []string
	if d.LastAddr != "" {
		parts = append(parts, d.LastAddr)
	}
	if t, err := time.Parse(time.RFC3339, d.LastSeenAt); err == nil && !t.IsZero() {
		parts = append(parts, locales.SettingsLastConnected(relativeTime(t, now)))
	} else if t, err := time.Parse(time.RFC3339, d.CreatedAt); err == nil {
		parts = append(parts, locales.SettingsPairedOn(timefmt.Format(t, "2006-01-02")))
	}
	return strings.Join(parts, " · ")
}
