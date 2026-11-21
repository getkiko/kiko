package overview

import (
	"context"
	"fmt"

	"github.com/getkiko/kiko/app/mygo/locales"

	"github.com/egoist/mygo/ui"
	"github.com/getkiko/kiko/app/mygo/internal/env"
	"github.com/getkiko/kiko/app/mygo/internal/kit"
	"github.com/getkiko/kiko/app/mygo/internal/profiles"
)

// shareDialog uploads a configuration to the share service set in Settings
// (ConfigShareDialog). The service's Cloudflare Turnstile check runs in a
// web page, so the native console saves the file and opens the service's
// upload page in the browser, which checks and uploads it.
type shareDialog struct {
	open      bool
	content   string
	name      string
	confirmed bool
	busy      bool
	done      bool
	err       string
}

// shareAvailable reports whether Settings holds a share address the share
// service can take.
func (w *Workspace) shareAvailable() bool {
	return profiles.ValidShareOrigin(profiles.ShareOrigin(w.env.AppPrefs)) == nil
}

// show opens the dialog for content, saved as name.
func (s *shareDialog) show(content, name string) {
	*s = shareDialog{open: true, content: content, name: name}
}

func (s *shareDialog) start(w *Workspace) {
	if !s.confirmed || len(s.content) > profiles.ShareMaxBytes || s.busy {
		return
	}
	page, err := profiles.ShareUploadPage(profiles.ShareOrigin(w.env.AppPrefs))
	if err != nil {
		s.err = err.Error()
		return
	}
	s.busy, s.err = true, ""
	content, name := s.content, s.name
	env.Go(w.env, func(context.Context) (bool, error) {
		saved, err := w.env.Shell.SaveFile(name, []byte(content), jsonFiles)
		if err != nil || !saved {
			return saved, err
		}
		return true, w.env.Shell.OpenURL(page)
	}, func(opened bool, err error) {
		s.busy = false
		switch {
		case err != nil:
			s.err = err.Error()
		case opened:
			s.done = true
		}
	})
}

func (s *shareDialog) dialog(c *ui.Context, w *Workspace) {
	k := kit.T(c)
	size := len(s.content)
	kit.Dialog(c, &s.open, locales.OverviewUploadSource(), 0, func() {
		kit.Notice(c, kit.WarningTone, locales.OverviewSourcePublic(),
			locales.OverviewShareNotice(), nil)
		ui.Text(c, fmt.Sprintf(locales.OverviewShareSize(), kit.Count(size), kit.Count(profiles.ShareMaxBytes))).
			FontSize(kit.FontTable).TextColor(k.Label3)
		if size > profiles.ShareMaxBytes {
			kit.Notice(c, kit.DangerTone, "", locales.OverviewShareTooLarge(), nil)
		}
		ui.Text(c, locales.OverviewShareBrowserHint()).
			FontSize(kit.FontTable).TextColor(k.Label2)
		if s.done {
			kit.Notice(c, kit.AccentTone, locales.OverviewUploadPageOpened(), locales.OverviewUploadPageHint(), nil)
		}
		if s.err != "" {
			kit.Notice(c, kit.DangerTone, locales.OverviewUploadFailed(), s.err, nil)
		}
		box := kit.Checkbox(c, &s.confirmed, locales.OverviewShareConfirm()).Disabled(s.busy)
		box.Shrink(1)
	}, func() {
		kit.Button(c, locales.CommonClose(), kit.ButtonOptions{Disabled: s.busy}).OnClick(func() { s.open = false })
		label := locales.OverviewVerifyAndUpload()
		if s.busy {
			label = locales.CommonSavingEllipsis()
		}
		kit.Button(c, label, kit.ButtonOptions{Variant: kit.Primary, Disabled: !s.confirmed || size > profiles.ShareMaxBytes || s.busy}).
			OnClick(func() { s.start(w) })
	})
}
