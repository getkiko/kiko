package settings

import (
	"context"
	"time"

	"github.com/getkiko/kiko/app/mygo/locales"

	"github.com/egoist/mygo/ui"
	"github.com/getkiko/kiko/app/mygo/internal/api"
	"github.com/getkiko/kiko/app/mygo/internal/env"
	"github.com/getkiko/kiko/app/mygo/internal/kit"
)

// shareState is the LAN download page as the settings show it.
type shareState struct {
	info *api.MITMShare
	err  string
	// writes counts the starts and stops, started and answered: a read
	// that one overtook does not show its older state.
	writes int
	busy   bool
	// addr is the candidate picked to start on.
	addr string
}

// loadShare reads the state of the LAN download page.
func (p *httpsPage) loadShare() {
	s := &p.share
	writes := s.writes
	env.Go(p.w.env, func(ctx context.Context) (api.MITMShare, error) {
		return p.w.env.API.MITMShare(ctx)
	}, func(info api.MITMShare, err error) {
		if writes != s.writes {
			return
		}
		if err != nil {
			s.err = errorText(err, locales.CommonLoadFailed())
			return
		}
		s.info, s.err = &info, ""
	})
}

// shareAct starts or stops the page; the state shown follows its answer.
func (p *httpsPage) shareAct(work func(ctx context.Context, c *api.Client) (api.MITMShare, error)) {
	s := &p.share
	if s.busy {
		return
	}
	s.busy, s.err = true, ""
	s.writes++
	env.Go(p.w.env, func(ctx context.Context) (api.MITMShare, error) {
		return work(ctx, p.w.env.API)
	}, func(info api.MITMShare, err error) {
		s.busy = false
		s.writes++
		if err != nil {
			s.err = errorText(err, locales.CommonActionFailed())
			p.loadShare()
			return
		}
		s.info = &info
	})
}

// shareGroup is LAN Distribution: start and stop, and while it runs the link,
// the fingerprint, the time left, the downloads and the QR code.
func (p *httpsPage) shareGroup(c *ui.Context) {
	k := kit.T(c)
	s := &p.share
	info := s.info
	reason := shareReason(p.status)
	active := info != nil && info.Active && reason == ""
	var addresses []string
	if info != nil {
		addresses = info.Addresses
	}
	s.addr = shareAddress(addresses, s.addr)
	kit.SettingsGroup(c, locales.SettingsLANSharing(), "", func() {
		kit.SettingsRow(c, locales.SettingsSharing(), reason, func() {
			if active {
				kit.Button(c, locales.OverviewStop(), kit.ButtonOptions{Small: true, Disabled: s.busy}).Label(locales.SettingsStopLANSharing()).OnClick(func() {
					p.shareAct(func(ctx context.Context, cl *api.Client) (api.MITMShare, error) { return cl.MITMShareStop(ctx) })
				})
				return
			}
			if len(addresses) > 1 {
				options := make([]kit.Option, len(addresses))
				for i, a := range addresses {
					options[i] = kit.Option{Value: a, Label: a}
				}
				kit.Select(c, "mitm-share-address", &s.addr, options, kit.SelectOptions{Width: 190, Label: locales.SettingsSharingAddress(), Disabled: s.busy || reason != ""})
			} else if len(addresses) == 1 && reason == "" {
				ui.Text(c, addresses[0]).FontSize(kit.FontBody).TextColor(k.Label2).FontFeatures("tnum").Selectable()
			}
			kit.Button(c, locales.SettingsStart(), kit.ButtonOptions{Small: true, Variant: kit.Primary,
				Disabled: s.busy || reason != "" || len(addresses) == 0}).Label(locales.SettingsStartLANSharing()).OnClick(func() {
				address := s.addr
				p.shareAct(func(ctx context.Context, cl *api.Client) (api.MITMShare, error) {
					return cl.MITMShareStart(ctx, address)
				})
			})
		})
		if active {
			p.shareDetails(c, info)
		}
		if s.err != "" {
			ui.Box(c).PaddingY(8).Children(func() { kit.FormError(c, s.err) })
		}
	})
}

// shareDetails are the rows of a running page.
func (p *httpsPage) shareDetails(c *ui.Context, info *api.MITMShare) {
	k := kit.T(c)
	kit.SettingsRow(c, locales.CommonLink(), "", func() {
		ui.Text(c, info.URL).FontSize(kit.FontBody).Selectable().Wrap().MaxWidth(330)
		kit.IconButton(c, kit.SymCopy, locales.SettingsCopyLink(), kit.IconButtonOptions{}).OnClick(func() {
			c.WriteClipboard(info.URL)
			p.w.env.Toast(locales.SettingsLinkCopied())
		})
	})
	kit.SettingsRow(c, locales.CommonFingerprint(), "", func() {
		ui.Text(c, shareFingerprintText(info.Fingerprint)).Font(kit.MonoFont).FontSize(11).TextColor(k.Label2).
			FontFeatures("tnum").Selectable().Wrap().MaxWidth(330)
		kit.IconButton(c, kit.SymCopy, locales.SettingsCopySharingFingerprint(), kit.IconButtonOptions{}).OnClick(func() {
			c.WriteClipboard(info.Fingerprint)
			p.w.env.Toast(locales.SettingsFingerprintCopied())
		})
	})
	kit.SettingsRow(c, locales.SettingsRemaining(), "", func() {
		text, expired := shareRemaining(info.ExpiresAt, time.Now())
		color := k.Label
		if expired {
			color = k.Label3
		} else {
			c.After(time.Second)
		}
		ui.Text(c, text).FontSize(kit.FontBody).TextColor(color).FontFeatures("tnum")
	})
	kit.SettingsRow(c, locales.CommonDownload(), "", func() {
		ui.Text(c, kit.Count(info.Downloads)).FontSize(kit.FontBody).FontFeatures("tnum")
	})
	if m, ok := kit.ParseQR(info.QR); ok {
		kit.SettingsRow(c, locales.SettingsQRCode(), "", func() { kit.QRCode(c, m, locales.SettingsLANSharingQRCode()) })
	}
}
