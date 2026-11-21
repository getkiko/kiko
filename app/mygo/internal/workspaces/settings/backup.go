package settings

import (
	"context"
	"fmt"
	"time"

	"github.com/getkiko/kiko/app/mygo/locales"

	"github.com/egoist/mygo/ui"
	"github.com/getkiko/kiko/app/mygo/internal/api"
	"github.com/getkiko/kiko/app/mygo/internal/env"
	"github.com/getkiko/kiko/app/mygo/internal/kit"
)

// Views of the backup dialog besides the one its state decides.
const (
	backupAuto     = "auto"
	backupBackend  = "backend"
	backupPassword = "password"
)

// backupDialog configures, unlocks and runs the encrypted backup and sync,
// with a form per storage backend.
type backupDialog struct {
	w *Workspace

	shown      bool
	mode       string
	typ        string
	draft      api.SyncBackendConfig
	showErrors bool
	busy       string
	password   string
	confirm    string
	unlockErr  string
	reset      kit.ConfirmState

	worker        *api.SyncWorkerInfo
	workerLoading bool
	workerFailed  bool
	readmeOpen    bool
}

func (b *backupDialog) open() {
	b.shown, b.mode = true, backupAuto
	b.password, b.confirm, b.unlockErr, b.showErrors = "", "", "", false
	b.reset = kit.ConfirmState{}
	b.prepareDraft(b.currentType())
}

func (b *backupDialog) status() *api.SyncStatus { return b.w.sync }

func (b *backupDialog) state() string {
	if s := b.status(); s != nil {
		return s.State
	}
	return api.SyncUnconfigured
}

func (b *backupDialog) currentType() string {
	if s := b.status(); s != nil && s.Backend != nil {
		return s.Backend.Type
	}
	return api.SyncWebDAV
}

func (b *backupDialog) prepareDraft(typ string) {
	var current *api.SyncBackendConfig
	if s := b.status(); s != nil {
		current = s.Backend
	}
	b.typ = typ
	b.draft = withDefaults(current, typ)
	b.showErrors = false
}

func (b *backupDialog) openBackendEditor() {
	b.prepareDraft(b.currentType())
	b.mode = backupBackend
}

// run performs a sync request that answers the new status, toasting its
// failure, unless fail handles it.
func (b *backupDialog) run(key string, work func(ctx context.Context) (api.SyncStatus, error), ok func(), fail func(error)) {
	if b.busy != "" && key != "" {
		return
	}
	// A request without a key (auto sync, lock) leaves the busy state of
	// another one running alone.
	if key != "" {
		b.busy = key
	}
	env.Go(b.w.env, work, func(status api.SyncStatus, err error) {
		if key != "" && b.busy == key {
			b.busy = ""
		}
		if err != nil {
			if fail != nil {
				fail(err)
			} else {
				b.w.env.Toast(syncErrorMessage(err))
			}
			return
		}
		b.w.sync = &status
		if ok != nil {
			ok()
		}
	})
}

func (b *backupDialog) testConnection() {
	b.showErrors = true
	if len(validateBackend(b.draft).Errors) > 0 || b.busy != "" {
		return
	}
	backend := toWireBackend(b.draft)
	b.busy = "test"
	env.Go(b.w.env, func(ctx context.Context) (bool, error) {
		return b.w.env.API.SyncTest(ctx, backend)
	}, func(exists bool, err error) {
		b.busy = ""
		switch {
		case err != nil:
			b.w.env.Toast(syncErrorMessage(err))
		case exists:
			b.w.env.Toast(locales.SettingsBackupConnectedHasBackup())
		default:
			b.w.env.Toast(locales.SettingsBackupConnectedNoBackup())
		}
	})
}

func (b *backupDialog) saveBackend() {
	b.showErrors = true
	if len(validateBackend(b.draft).Errors) > 0 {
		return
	}
	backend := toWireBackend(b.draft)
	var autoSync *bool
	if s := b.status(); s != nil {
		auto := s.AutoSync
		autoSync = &auto
	}
	b.run("save", func(ctx context.Context) (api.SyncStatus, error) {
		return b.w.env.API.SyncSaveConfig(ctx, backend, autoSync)
	}, func() {
		b.mode = backupAuto
		b.w.env.Toast(locales.SettingsBackupLocationSaved())
	}, nil)
}

func (b *backupDialog) unlock(create bool) {
	if create {
		if problem := validateNewPassword(b.password, b.confirm); problem != "" {
			b.unlockErr = problem
			return
		}
	} else if b.password == "" {
		b.unlockErr = locales.SettingsBackupErrNeedPassword()
		return
	}
	b.unlockErr = ""
	password, confirm := b.password, b.confirm
	b.run("unlock", func(ctx context.Context) (api.SyncStatus, error) {
		return b.w.env.API.SyncUnlock(ctx, password, confirm, create)
	}, func() {
		b.password, b.confirm = "", ""
		if create {
			b.w.env.Toast(locales.SettingsBackupCreated())
		} else {
			b.w.env.Toast(locales.SettingsBackupUnlocked())
		}
	}, func(err error) { b.unlockErr = syncErrorMessage(err) })
}

func (b *backupDialog) syncNow() {
	if b.busy != "" {
		return
	}
	b.busy = "sync"
	type outcome struct {
		status api.SyncStatus
		result api.SyncResult
	}
	env.Go(b.w.env, func(ctx context.Context) (outcome, error) {
		status, result, err := b.w.env.API.SyncNow(ctx)
		return outcome{status, result}, err
	}, func(o outcome, err error) {
		b.busy = ""
		if err != nil {
			b.w.env.Toast(syncErrorMessage(err))
			return
		}
		b.w.sync = &o.status
		b.w.env.Toast(locales.SettingsBackupSyncDone(formatSyncResult(&o.result)))
	})
}

func (b *backupDialog) changePassword() {
	if problem := validateNewPassword(b.password, b.confirm); problem != "" {
		b.unlockErr = problem
		return
	}
	b.unlockErr = ""
	password, confirm := b.password, b.confirm
	b.run("password", func(ctx context.Context) (api.SyncStatus, error) {
		return b.w.env.API.SyncChangePassword(ctx, password, confirm)
	}, func() {
		b.password, b.confirm, b.mode = "", "", backupAuto
		b.w.env.Toast(locales.SettingsBackupPasswordChanged())
	}, nil)
}

func (b *backupDialog) title() string {
	switch {
	case b.mode == backupBackend || b.state() == api.SyncUnconfigured:
		return locales.SettingsBackupLocation()
	case b.mode == backupPassword:
		return locales.SettingsBackupChangePassword()
	}
	return locales.SettingsBackupTitle()
}

func (b *backupDialog) view(c *ui.Context) {
	if !b.shown {
		return
	}
	kit.Dialog(c, &b.shown, b.title(), 520, func() {
		state := b.state()
		switch {
		case b.mode == backupBackend || state == api.SyncUnconfigured:
			b.backendView(c)
		case state == api.SyncLocked:
			b.lockedView(c)
		case state == api.SyncNeedsSetup:
			b.setupView(c)
		case b.mode == backupPassword:
			b.passwordView(c)
		default:
			b.unlockedView(c)
		}
	}, nil)
}

func note(c *ui.Context, tone kit.Tone, text string) {
	kit.Notice(c, tone, "", text, nil)
}

// box is a bordered card of the dialog with an icon and a message.
func box(c *ui.Context, icon kit.Symbol, iconColor ui.Color, text string) {
	k := kit.T(c)
	ui.Row(c).Gap(10).Padding(12).Radius(14).Border(1, k.HairlineSoft).Background(k.Surface).AlignItems(ui.Start).Shrink(0).Children(func() {
		kit.Icon(c, icon, 18).TextColor(iconColor).Margin(1, 0, 0)
		ui.Text(c, text).FontSize(kit.FontBody).TextColor(k.Label2).Wrap().Grow(1).MinWidth(0)
	})
}

func (b *backupDialog) busyLabel(key, idle, busy string) string {
	if b.busy == key {
		return busy
	}
	return idle
}

func (b *backupDialog) backendView(c *ui.Context) {
	note(c, kit.AccentTone, locales.SettingsBackupIntro())
	b.picker(c)
	validation := validateBackend(b.draft)
	errs := validation.Errors
	if !b.showErrors {
		errs = map[string]string{}
	}
	b.backendForm(c, errs, validation.Warnings)
	ui.Row(c).Gap(8).Justify(ui.End).Shrink(0).Children(func() {
		if b.state() != api.SyncUnconfigured {
			kit.Button(c, locales.ModulesBack(), kit.ButtonOptions{}).OnClick(func() { b.mode = backupAuto })
		}
		kit.Button(c, b.busyLabel("test", locales.SettingsBackupTestConnection(), locales.SettingsBackupTesting()), kit.ButtonOptions{Disabled: b.busy != ""}).OnClick(b.testConnection)
		kit.Button(c, b.busyLabel("save", locales.CommonSave(), locales.CommonSavingEllipsis()), kit.ButtonOptions{Variant: kit.Primary, Disabled: b.busy != ""}).OnClick(b.saveBackend)
	})
}

var backendInfo = locales.Lazy(func() map[string]struct {
	icon kit.Symbol
	desc string
} {
	return map[string]struct {
		icon kit.Symbol
		desc string
	}{
		api.SyncWebDAV: {kit.SymHardDrive, locales.SettingsBackupWebdavDesc()},
		api.SyncS3:     {kit.SymDatabase, locales.SettingsBackupS3Desc()},
		api.SyncKV:     {kit.SymCloud, locales.SettingsBackupKvDesc()},
	}
})

// picker chooses the kind of backup location.
func (b *backupDialog) picker(c *ui.Context) {
	k := kit.T(c)
	ui.Row(c).Gap(8).AlignItems(ui.Stretch).Shrink(0).Label(locales.SettingsBackupLocation()).Children(func() {
		for _, typ := range backendTypes {
			info := backendInfo()[typ]
			selected := b.typ == typ
			card := ui.ButtonBase(c.Key(typ)).Grow(1).Basis(0).MinWidth(0).Column().AlignItems(ui.Start).Gap(4).Padding(10).
				Radius(14).Border(1, k.HairlineSoft).Background(k.Surface).Label(backendLabel()[typ]).Transition(kit.HoverMotion)
			switch {
			case selected:
				card.Border(1.5, k.Accent).Background(k.AccentWeak)
			case card.Hovered():
				card.Background(k.Fill)
			}
			card.Children(func() {
				icon := kit.Icon(c, info.icon, 18).TextColor(k.Label3)
				if selected {
					icon.TextColor(k.AccentText)
				}
				ui.Text(c, backendLabel()[typ]).FontSize(kit.FontBody).FontWeight(500)
				ui.Text(c, info.desc).FontSize(kit.FontCaption).TextColor(k.Label3).Wrap()
			})
			if card.Clicked() && !selected {
				b.prepareDraft(typ)
			}
		}
	})
}

// formField is a labelled control of the backend form with its error or
// hint.
func formField(c *ui.Context, label, err, hint string, control func()) {
	k := kit.T(c)
	ui.Column(c.Key(label)).Gap(4).Shrink(0).Children(func() {
		ui.Text(c, label).FontSize(kit.FontTable).TextColor(k.Label3)
		control()
		if err != "" {
			kit.FormError(c, err)
		} else if hint != "" {
			ui.Text(c, hint).FontSize(kit.FontCaption).TextColor(k.Label3).Wrap()
		}
	})
}

func textInput(c *ui.Context, label string, value *string, placeholder string, password bool) {
	in := kit.Input(c, "input", value, placeholder).Label(label)
	if password {
		in.Password()
	}
}

var secretHint = locales.Lazy(func() string { return locales.SettingsBackupSecretHint(secretMask) })

func secretOr(value, hint string) string {
	if value == secretMask {
		return secretHint()
	}
	return hint
}

// switchRow is a switch with a label and a description.
func switchRow(c *ui.Context, label, description string, on *bool, name string) {
	k := kit.T(c)
	ui.Row(c.Key(name)).MinHeight(44).Gap(12).Shrink(0).Children(func() {
		ui.Column(c).Grow(1).MinWidth(0).Gap(2).Children(func() {
			ui.Text(c, label).FontSize(kit.FontBody)
			if description != "" {
				ui.Text(c, description).FontSize(kit.FontCaption).TextColor(k.Label3).Wrap()
			}
		})
		kit.Switch(c, on, name)
	})
}

func insecureToggle(c *ui.Context, on *bool) {
	switchRow(c, locales.SettingsBackupAllowInsecureHttp(), locales.SettingsBackupAllowInsecureHint(), on, locales.SettingsBackupAllowInsecure())
	if *on {
		note(c, kit.WarningTone, locales.SettingsBackupHttpWarning())
	}
}

func (b *backupDialog) backendForm(c *ui.Context, errs map[string]string, warnings []string) {
	ui.Column(c.Key(b.draft.Type)).Gap(12).Shrink(0).Children(func() {
		switch b.draft.Type {
		case api.SyncWebDAV:
			d := b.draft.WebDAV
			note(c, kit.AccentTone, locales.SettingsBackupWebdavCorsNote())
			formField(c, locales.SettingsBackupWebdavUrl(), errs["webdav.url"], locales.SettingsBackupWebdavUrlHint(), func() {
				textInput(c, locales.SettingsBackupWebdavUrl(), &d.URL, "https://", false)
			})
			formField(c, locales.CommonUsername(), errs["webdav.username"], "", func() { textInput(c, locales.CommonUsername(), &d.Username, "", false) })
			formField(c, locales.CommonPassword(), errs["webdav.password"], secretOr(d.Password, locales.SettingsBackupAppPasswordHint()), func() {
				textInput(c, locales.CommonPassword(), &d.Password, "", true)
			})
			formField(c, locales.SettingsBackupSaveFolder(), errs["webdav.path"], locales.SettingsBackupSaveFolderHint(), func() {
				textInput(c, locales.SettingsBackupSaveFolder(), &d.Path, "kiko", false)
			})
			insecureToggle(c, &d.AllowInsecure)
		case api.SyncS3:
			d := b.draft.S3
			note(c, kit.AccentTone, locales.SettingsBackupS3CorsNote())
			formField(c, locales.SettingsBackupEndpoint(), errs["s3.endpoint"], locales.SettingsBackupEndpointHint(), func() {
				textInput(c, locales.SettingsBackupEndpoint(), &d.Endpoint, "https://", false)
			})
			ui.Row(c).Gap(12).AlignItems(ui.Start).Shrink(0).Children(func() {
				ui.Column(c).Grow(1).Basis(0).MinWidth(0).Children(func() {
					formField(c, locales.SettingsBackupRegion(), errs["s3.region"], locales.SettingsBackupRegionHint(), func() {
						textInput(c, locales.SettingsBackupRegion(), &d.Region, "", false)
					})
				})
				ui.Column(c).Grow(1).Basis(0).MinWidth(0).Children(func() {
					formField(c, locales.SettingsBackupBucket(), errs["s3.bucket"], "", func() { textInput(c, locales.SettingsBackupBucket(), &d.Bucket, "", false) })
				})
			})
			formField(c, locales.SettingsBackupPrefix(), errs["s3.prefix"], locales.SettingsBackupPrefixHint(), func() {
				textInput(c, locales.SettingsBackupPrefix(), &d.Prefix, "kiko", false)
			})
			formField(c, "Access Key", errs["s3.accessKey"], "", func() { textInput(c, "Access Key", &d.AccessKey, "", false) })
			formField(c, "Secret Key", errs["s3.secretKey"], secretOr(d.SecretKey, locales.SettingsBackupSecretKeyHint()), func() {
				textInput(c, "Secret Key", &d.SecretKey, "", true)
			})
			switchRow(c, locales.SettingsBackupPathStyleFull(), locales.SettingsBackupPathStyleHint(), &d.PathStyle, locales.SettingsBackupPathStyle())
			insecureToggle(c, &d.AllowInsecure)
		default:
			d := b.draft.KV
			b.workerGuide(c)
			formField(c, locales.SettingsBackupSyncUrl(), errs["kv.url"], locales.SettingsBackupSyncUrlHint(), func() {
				textInput(c, locales.SettingsBackupSyncUrl(), &d.URL, "https://", false)
			})
			formField(c, locales.SettingsBackupSyncToken(), errs["kv.token"], secretOr(d.Token, locales.SettingsBackupSyncTokenHint()), func() {
				textInput(c, locales.SettingsBackupSyncToken(), &d.Token, "", true)
			})
			insecureToggle(c, &d.AllowInsecure)
		}
		for _, warning := range warnings {
			note(c, kit.WarningTone, warning)
		}
	})
}

// workerGuide shows how to deploy the KV worker, with its source and
// commands from the server, which match its version.
func (b *backupDialog) workerGuide(c *ui.Context) {
	k := kit.T(c)
	if b.worker == nil && !b.workerLoading && !b.workerFailed {
		b.workerLoading = true
		env.Go(b.w.env, func(ctx context.Context) (api.SyncWorkerInfo, error) {
			return b.w.env.API.SyncWorker(ctx)
		}, func(info api.SyncWorkerInfo, err error) {
			b.workerLoading = false
			if err != nil {
				b.workerFailed = true
				return
			}
			b.worker = &info
		})
	}
	if b.workerFailed {
		note(c, kit.WarningTone, locales.SettingsBackupWorkerGuideUnavailable())
		return
	}
	copyText := func(text, done string) {
		c.WriteClipboard(text)
		b.w.env.Toast(done)
	}
	ui.Column(c).Gap(10).Padding(12).Radius(14).Border(1, k.HairlineSoft).Background(k.Surface).Shrink(0).Children(func() {
		ui.Text(c, locales.SettingsBackupDeployWorkerFirst()).FontSize(kit.FontBody).FontWeight(600).TextColor(k.Label2)
		step := func(n int, text string, extra func()) {
			ui.Row(c.Key(n)).Gap(8).AlignItems(ui.Start).Children(func() {
				ui.Text(c, fmt.Sprintf("%d.", n)).FontSize(kit.FontBody).TextColor(k.Label2).Width(14)
				ui.Column(c).Grow(1).MinWidth(0).Gap(6).Children(func() {
					ui.Text(c, text).FontSize(kit.FontBody).TextColor(k.Label2).Wrap()
					if extra != nil {
						extra()
					}
				})
			})
		}
		step(1, locales.SettingsBackupStep1(), func() {
			ui.Row(c).Gap(8).Wrap().Children(func() {
				kit.Button(c, locales.SettingsBackupCopyWorkerCode(), kit.ButtonOptions{Small: true, Disabled: b.worker == nil}).OnClick(func() {
					copyText(b.worker.Source, locales.SettingsBackupWorkerCodeCopied())
				})
				kit.Button(c, locales.SettingsBackupCopyWrangler(), kit.ButtonOptions{Small: true, Disabled: b.worker == nil || b.worker.Wrangler == ""}).OnClick(func() {
					copyText(b.worker.Wrangler, locales.SettingsBackupWranglerCopied())
				})
			})
		})
		step(2, locales.SettingsBackupStep2(), func() {
			if b.worker == nil {
				ui.Text(c, locales.CommonLoading2()).FontSize(kit.FontCaption).TextColor(k.Label3)
				return
			}
			for _, command := range b.worker.Commands {
				ui.Row(c.Key(command)).Gap(6).Children(func() {
					ui.Column(c).Grow(1).MinWidth(0).Children(func() { kit.CodeBlock(c, command) })
					kit.IconButton(c, kit.SymCopy, locales.CommonCopyCommand(), kit.IconButtonOptions{Size: 26, IconSize: 14}).OnClick(func() {
						copyText(command, locales.CommonCommandCopied())
					})
				})
			}
		})
		step(3, locales.SettingsBackupStep3(), nil)
		if b.worker != nil && b.worker.Readme != "" {
			kit.Disclosure(c, locales.SettingsBackupShowDetails(), &b.readmeOpen, func() {
				ui.Text(c, b.worker.Readme).FontSize(kit.FontTable).TextColor(k.Label2).Wrap().Selectable()
			})
		}
		ui.Text(c, locales.SettingsBackupKvNote()).
			FontSize(kit.FontCaption).TextColor(k.Label3).Wrap()
	})
}

// strengthBar rates a new password in four steps.
func strengthBar(c *ui.Context, password string) {
	if password == "" {
		return
	}
	k := kit.T(c)
	score, label, tone := passwordStrength(password)
	color := k.Danger
	switch tone {
	case toneFair:
		color = k.Warning
	case toneGood, toneStrong:
		color = k.Success
	}
	ui.Row(c).Gap(8).Shrink(0).Children(func() {
		ui.Row(c).Grow(1).Gap(4).Children(func() {
			for step := 1; step <= 4; step++ {
				bar := ui.Box(c).Height(4).Grow(1).Basis(0).Radius(2).Background(k.Fill2)
				if score >= step {
					bar.Background(color)
				}
			}
		})
		ui.Text(c, label).FontSize(kit.FontCaption).TextColor(k.Label3).Width(36).TextAlign(ui.End)
	})
}

// newPasswordFields asks for a new password twice, rating it and warning
// that it cannot be recovered.
func (b *backupDialog) newPasswordFields(c *ui.Context, submit func()) {
	k := kit.T(c)
	ui.Column(c).Gap(4).Shrink(0).Children(func() {
		ui.Text(c, locales.SettingsBackupPassword()).FontSize(kit.FontTable).TextColor(k.Label3)
		in := kit.Input(c, "password", &b.password, "").Label(locales.SettingsBackupPassword()).Password().AutoFocus()
		if in.Changed() {
			b.unlockErr = ""
		}
		strengthBar(c, b.password)
	})
	ui.Column(c).Gap(4).Shrink(0).Children(func() {
		ui.Text(c, locales.SettingsBackupPasswordAgain()).FontSize(kit.FontTable).TextColor(k.Label3)
		in := kit.Input(c, "confirm", &b.confirm, "").Label(locales.SettingsBackupPasswordAgain()).Password()
		if in.Changed() {
			b.unlockErr = ""
		}
		if in.Submitted() {
			submit()
		}
	})
	kit.FormError(c, b.unlockErr)
	note(c, kit.WarningTone, locales.SettingsBackupPasswordWarning())
}

func (b *backupDialog) lockedView(c *ui.Context) {
	k := kit.T(c)
	host := backendHost(b.status().Backend)
	if host == "" {
		host = locales.CommonConfigured()
	}
	box(c, kit.SymLock, k.Label3, locales.SettingsBackupUnlockPrompt(backendName(b.status().Backend), host))
	ui.Column(c).Gap(4).Shrink(0).Children(func() {
		ui.Text(c, locales.SettingsBackupPassword()).FontSize(kit.FontTable).TextColor(k.Label3)
		in := kit.Input(c, "unlock", &b.password, "").Label(locales.SettingsBackupPassword()).Password().AutoFocus()
		if in.Changed() {
			b.unlockErr = ""
		}
		if in.Submitted() {
			b.unlock(false)
		}
		kit.FormError(c, b.unlockErr)
	})
	note(c, kit.AccentTone, locales.SettingsBackupUnlockNote())
	kit.Button(c, b.busyLabel("unlock", locales.SettingsBackupUnlock(), locales.SettingsBackupUnlocking()), kit.ButtonOptions{Variant: kit.Primary, Disabled: b.busy != ""}).
		FillWidth().OnClick(func() { b.unlock(false) })
	kit.Button(c, locales.SettingsBackupChangeLocation(), kit.ButtonOptions{}).FillWidth().OnClick(b.openBackendEditor)
}

func (b *backupDialog) setupView(c *ui.Context) {
	k := kit.T(c)
	host := backendHost(b.status().Backend)
	if host == "" {
		host = locales.CommonConfigured()
	}
	box(c, kit.SymShieldCheck, k.Success, locales.SettingsBackupCreatePrompt(backendName(b.status().Backend), host))
	b.newPasswordFields(c, func() { b.unlock(true) })
	kit.Button(c, b.busyLabel("unlock", locales.SettingsBackupCreate(), locales.SettingsBackupCreating()), kit.ButtonOptions{Variant: kit.Primary, Disabled: b.busy != ""}).
		FillWidth().OnClick(func() { b.unlock(true) })
	kit.Button(c, locales.SettingsBackupChangeLocation(), kit.ButtonOptions{}).FillWidth().OnClick(b.openBackendEditor)
}

func (b *backupDialog) passwordView(c *ui.Context) {
	note(c, kit.WarningTone, locales.SettingsBackupChangePasswordNote())
	b.newPasswordFields(c, b.changePassword)
	ui.Row(c).Gap(8).Justify(ui.End).Shrink(0).Children(func() {
		kit.Button(c, locales.CommonCancel(), kit.ButtonOptions{}).OnClick(func() { b.mode = backupAuto })
		kit.Button(c, b.busyLabel("password", locales.SettingsBackupChangePasswordButton(), locales.SettingsBackupChanging()), kit.ButtonOptions{Variant: kit.Primary, Disabled: b.busy != ""}).
			OnClick(b.changePassword)
	})
}

func (b *backupDialog) unlockedView(c *ui.Context) {
	k := kit.T(c)
	s := b.status()
	ui.Column(c).Padding(6, 12).Radius(14).Border(1, k.HairlineSoft).Background(k.Surface).Shrink(0).Children(func() {
		kit.PropertyWith(c, locales.CommonStatus(), func() {
			tone := kit.SuccessTone
			if s.LastError != "" {
				tone = kit.DangerTone
			}
			text := locales.SettingsBackupUnlockedStatus()
			if s.Syncing {
				text = locales.CommonSyncing()
			}
			kit.Status(c, text, tone)
		})
		location := backendName(s.Backend)
		if host := backendHost(s.Backend); host != "" {
			location += " · " + host
		}
		kit.Property(c, locales.SettingsBackupLocation(), location)
		last := locales.SettingsBackupNotSynced()
		if s.LastSyncedAt != 0 {
			last = formatAgo(s.LastSyncedAt, time.Now())
		}
		kit.Property(c, locales.SettingsBackupLastSync(), last)
		if s.RemoteRevision != nil {
			kit.Property(c, locales.SettingsBackupRemoteRevision(), fmt.Sprintf("#%d", *s.RemoteRevision))
		}
		device := s.DeviceID
		if len(device) > 12 {
			device = device[:12]
		}
		kit.Property(c, locales.SettingsBackupDeviceId(), device)
	})
	if s.LastError != "" {
		note(c, kit.DangerTone, locales.SettingsBackupLastSyncFailed(s.LastError))
	}
	if s.LastResult != nil && s.LastResult.Conflicts > 0 {
		note(c, kit.WarningTone, fmt.Sprintf(locales.SettingsBackupConflicts(), s.LastResult.Conflicts))
	}
	syncing := b.busy == "sync" || s.Syncing
	label := locales.SettingsBackupSyncNow()
	if syncing {
		label = locales.CommonSyncing()
	}
	kit.Button(c, label, kit.ButtonOptions{Variant: kit.Primary, Icon: kit.SymRefreshCw, Disabled: b.busy != "" || s.Syncing}).
		FillWidth().OnClick(b.syncNow)
	ui.Column(c).Padding(4, 12).Radius(14).Border(1, k.HairlineSoft).Background(k.Surface).Shrink(0).Children(func() {
		auto := s.AutoSync
		ui.Row(c).MinHeight(52).Gap(12).Children(func() {
			ui.Column(c).Grow(1).MinWidth(0).Gap(2).Children(func() {
				ui.Text(c, locales.SettingsBackupAutoSync()).FontSize(kit.FontBody)
				ui.Text(c, locales.SettingsBackupAutoSyncDesc()).FontSize(kit.FontCaption).TextColor(k.Label3).Wrap()
			})
			if kit.Switch(c, &auto, locales.SettingsBackupAutoSync()).Changed() {
				b.run("", func(ctx context.Context) (api.SyncStatus, error) { return b.w.env.API.SyncAuto(ctx, auto) }, nil, nil)
			}
		})
	})
	note(c, kit.AccentTone, locales.SettingsBackupMergeNote())
	ui.Column(c).Gap(8).Shrink(0).Children(func() {
		kit.Button(c, locales.SettingsBackupChangePassword(), kit.ButtonOptions{Icon: kit.SymKeyRound}).FillWidth().OnClick(func() {
			b.password, b.confirm, b.unlockErr, b.mode = "", "", "", backupPassword
		})
		kit.Button(c, locales.SettingsBackupChangeLocation(), kit.ButtonOptions{}).FillWidth().OnClick(b.openBackendEditor)
		kit.Button(c, locales.SettingsBackupLock(), kit.ButtonOptions{Icon: kit.SymLock}).FillWidth().OnClick(func() {
			b.run("", func(ctx context.Context) (api.SyncStatus, error) { return b.w.env.API.SyncLock(ctx) }, func() {
				b.w.env.Toast(locales.SettingsBackupLocked())
			}, nil)
		})
		reset := kit.Button(c, locales.SettingsBackupResetMenu(), kit.ButtonOptions{Variant: kit.Danger, Disabled: b.busy != ""}).FillWidth()
		if reset.Clicked() {
			b.reset.Open = true
		}
		kit.ConfirmPopover(c, reset, &b.reset, kit.ConfirmOptions{
			Title:   locales.SettingsBackupResetTitle(),
			Message: locales.SettingsBackupResetMsg(),
			Confirm: locales.SettingsBackupDeleteCloud(), Danger: true,
			Run: func(done func(error)) {
				b.busy = "reset"
				env.Go(b.w.env, func(ctx context.Context) (api.SyncStatus, error) {
					return b.w.env.API.SyncReset(ctx)
				}, func(status api.SyncStatus, err error) {
					b.busy = ""
					if err != nil {
						done(fmt.Errorf("%s", syncErrorMessage(err)))
						return
					}
					b.w.sync = &status
					b.w.env.Toast(locales.SettingsBackupResetDone())
					done(nil)
				})
			},
		})
	})
	ui.Text(c, locales.SettingsBackupLockNote()).FontSize(kit.FontCaption).TextColor(k.Label3).Wrap()
}
