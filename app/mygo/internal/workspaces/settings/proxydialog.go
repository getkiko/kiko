package settings

import (
	"strconv"
	"strings"

	"github.com/getkiko/kiko/app/mygo/locales"

	"github.com/egoist/mygo/ui"
	"github.com/getkiko/kiko/app/mygo/internal/api"
	"github.com/getkiko/kiko/app/mygo/internal/kit"
	"github.com/getkiko/kiko/app/mygo/internal/model"
)

// proxyDialog edits the system proxy's settings.
type proxyDialog struct {
	w *Workspace

	shown          bool
	status         api.SystemProxyStatus
	host           string
	pac, guard     bool
	interval       string
	defaultBypass  bool
	validateBypass bool
	custom         string
	saving         bool
}

func (d *proxyDialog) open(status api.SystemProxyStatus) {
	d.shown, d.status = true, status
	d.host, d.pac, d.guard = status.Host, status.PAC, status.Guard
	d.interval = strconv.FormatFloat(status.GuardInterval, 'f', -1, 64)
	d.defaultBypass, d.validateBypass = status.DefaultBypass, status.ValidateBypass
	d.custom = strings.Join(status.Bypass, "\n")
}

// settings checks the form and returns the settings to save.
func (d *proxyDialog) settings() (api.SystemProxySettings, string) {
	interval, err := strconv.Atoi(strings.TrimSpace(d.interval))
	if err != nil || interval < 1 || interval > 3600 {
		return api.SystemProxySettings{}, locales.SettingsErrGuardInterval()
	}
	return api.SystemProxySettings{
		Enabled: d.status.Enabled, Host: strings.TrimSpace(d.host), PAC: d.pac, Guard: d.guard,
		GuardInterval: float64(interval), DefaultBypass: d.defaultBypass, ValidateBypass: d.validateBypass,
		Bypass: splitBypass(d.custom),
	}, ""
}

func (d *proxyDialog) save() {
	if d.saving {
		return
	}
	settings, problem := d.settings()
	if problem != "" {
		d.w.env.Toast(problem)
		return
	}
	d.saving = true
	d.w.saveProxy(settings, func(err error) {
		d.saving = false
		if err != nil {
			d.w.env.Toast(errorText(err, locales.SettingsSaveFailed()))
			return
		}
		d.shown = false
	})
}

// proxyRow is a row of the dialog: a label, an optional hint shown as an
// info icon's tooltip, and the control.
func proxyRow(c *ui.Context, label, hint string, control func()) {
	k := kit.T(c)
	ui.Row(c).MinHeight(40).Gap(12).Children(func() {
		ui.Row(c).Grow(1).MinWidth(0).Gap(6).Children(func() {
			ui.Text(c, label).FontSize(kit.FontBody)
			if hint != "" {
				kit.Hint(c, kit.Icon(c, kit.SymInfo, 14).TextColor(k.Label3).Label(hint), hint)
			}
		})
		ui.Row(c).Gap(8).Shrink(0).Children(control)
	})
}

func (d *proxyDialog) view(c *ui.Context, doc *model.Doc) {
	if !d.shown {
		return
	}
	k := kit.T(c)
	endpoint, ok := proxyEndpointOf(doc, d.status.Host)
	address := "—"
	if ok {
		address = formatHostPort(endpoint)
	}
	autoHost := "127.0.0.1"
	if auto, ok := proxyEndpointOf(doc, ""); ok {
		autoHost = auto.Host
	}
	kit.Dialog(c, &d.shown, locales.SettingsSystemProxySettings(), 0, func() {
		ui.Column(c).Padding(4, 12).Radius(12).Border(1, k.HairlineSoft).Shrink(0).Children(func() {
			ui.Text(c, locales.SettingsCurrentSystemProxy()).FontSize(kit.FontCaption).TextColor(k.Label3).Margin(6, 0, 0)
			state := locales.SettingsNotEnabled()
			if d.status.Enabled {
				state = locales.CommonEnabled()
			}
			proxyRow(c, locales.SettingsProxyState(), "", func() { ui.Text(c, state).FontSize(kit.FontBody) })
			proxyRow(c, locales.SettingsServiceAddress(), "", func() { ui.Text(c, address).FontSize(kit.FontBody).FontFeatures("tnum") })
		})
		proxyRow(c, locales.SettingsProxyHost(), "", func() {
			ui.Column(c).Width(160).Children(func() {
				kit.Input(c, "host", &d.host, locales.SettingsAutoHost(autoHost)).Label(locales.SettingsProxyHost())
			})
		})
		ui.Text(c, locales.SettingsProxyHostHint()).
			FontSize(kit.FontCaption).TextColor(k.Label3).Wrap()
		proxyRow(c, locales.SettingsUsePAC(), "", func() { kit.Switch(c, &d.pac, locales.SettingsUsePAC()) })
		proxyRow(c, locales.SettingsProxyGuard(), locales.SettingsProxyGuardHint(), func() { kit.Switch(c, &d.guard, locales.SettingsProxyGuard()) })
		proxyRow(c, locales.SettingsProxyGuardInterval(), "", func() {
			ui.Column(c).Width(96).Children(func() {
				in := kit.Input(c, "interval", &d.interval, "").Label(locales.SettingsProxyGuardInterval())
				if !d.guard {
					in.Disabled(true).Opacity(0.5)
				}
			})
			ui.Text(c, "s").FontSize(kit.FontBody).TextColor(k.Label3)
		})
		proxyRow(c, locales.SettingsAlwaysDefaultBypass(), "", func() { kit.Switch(c, &d.defaultBypass, locales.SettingsAlwaysDefaultBypass()) })
		proxyRow(c, locales.SettingsValidateBypass(), "", func() { kit.Switch(c, &d.validateBypass, locales.SettingsValidateBypass()) })
		ui.Column(c).Gap(5).Shrink(0).Children(func() {
			ui.Text(c, locales.SettingsCustomBypassLines()).FontSize(kit.FontTable).TextColor(k.Label3)
			kit.TextArea(c, "bypass", &d.custom, locales.SettingsBypassExample(), false).Label(locales.SettingsCustomBypass()).MinHeight(72)
		})
		ui.Column(c).Gap(6).Shrink(0).Children(func() {
			ui.Text(c, locales.SettingsCurrentBypass()).FontSize(kit.FontTable).TextColor(k.Label3)
			chips := effectiveBypass(d.defaultBypass, splitBypass(d.custom))
			ui.Row(c).Wrap().Gap(6).Children(func() {
				if len(chips) == 0 {
					ui.Text(c, locales.CommonNone()).FontSize(kit.FontTable).TextColor(k.Label3)
				}
				for _, entry := range chips {
					ui.Row(c.Key(entry)).Children(func() { kit.Tag(c, entry, nil) })
				}
			})
		})
	}, func() {
		kit.Button(c, locales.CommonCancel(), kit.ButtonOptions{}).OnClick(func() { d.shown = false })
		kit.Button(c, locales.CommonSave(), kit.ButtonOptions{Variant: kit.Primary, Disabled: d.saving}).OnClick(d.save)
	})
}
