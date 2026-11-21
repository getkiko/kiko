package console

import (
	"errors"
	"fmt"
	"time"

	"github.com/getkiko/kiko/app/mygo/locales"

	"github.com/egoist/mygo/ui"
	"github.com/getkiko/kiko/app/mygo/internal/api"
	"github.com/getkiko/kiko/app/mygo/internal/env"
	"github.com/getkiko/kiko/app/mygo/internal/kit"
)

// lockNotice shows another device holding the server's write gate —
// "X is <operation>... (N s)" — and a save waiting for it.
func (c *Console) lockNotice(ctx *ui.Context) bool {
	server := c.Env.Server
	waiting := c.Store.LockWait
	if !server.LockedByOther() && waiting == "" {
		return false
	}
	title := waiting
	if server.LockedByOther() {
		lock := server.Lock
		holder := lock.Holder.Name
		if holder == "" {
			holder = locales.CommonOtherDevice()
		}
		op := lock.Op
		if op == "" {
			op = locales.CommonOperation()
		}
		title = fmt.Sprintf(locales.ConsoleLockBusy(), holder, op)
		if since, err := time.Parse(time.RFC3339, lock.Since); err == nil {
			title += fmt.Sprintf(locales.ConsoleLockSeconds(), int(max(time.Since(since), 0).Seconds()))
			ctx.After(time.Second - time.Since(since)%time.Second)
		}
	}
	message := ""
	if server.LockedByOther() {
		message = waiting
		if server.Lock.Queued > 0 {
			if message != "" {
				message += locales.CommonSemicolonSep()
			}
			message += fmt.Sprintf(locales.ConsoleLockQueued(), server.Lock.Queued)
		}
	}
	ui.Box(ctx).Padding(6, 12, 4).Shrink(0).Role(ui.RoleStatus).Children(func() {
		kit.Notice(ctx, kit.AccentTone, title, message, nil)
	})
	return true
}

// fatalNotice reports a remote server this device can no longer reach
// without pairing again: its certificate changed, or its token was
// revoked. The event stream stopped retrying.
func (c *Console) fatalNotice(ctx *ui.Context) bool {
	failure := c.Env.Server.Failure
	if !api.Fatal(failure) {
		return false
	}
	tone, title, message := kit.WarningTone, locales.ApiErrDeviceRevoked(), locales.ConsoleRepairPairing()
	var fp *api.FingerprintError
	if errors.As(failure, &fp) {
		tone, title = kit.DangerTone, locales.CommonCertChanged()
		message = locales.ConsoleCertChangedDetail(api.ShortFingerprint(fp.Got), api.ShortFingerprint(fp.Want))
	}
	ui.Box(ctx).Padding(6, 12, 4).Shrink(0).Role(ui.RoleStatus).Children(func() {
		kit.Notice(ctx, tone, title, message, func() {
			_, ok := c.Env.Directory()
			if c.Env.Target.ID != "" && ok {
				kit.Button(ctx, locales.CommonPairAgain(), kit.ButtonOptions{Small: true, Variant: kit.Primary}).OnClick(func() {
					c.Navigate(env.PageSettings, "servers:repair:"+c.Env.Target.ID)
				})
			}
		})
	})
	return true
}
