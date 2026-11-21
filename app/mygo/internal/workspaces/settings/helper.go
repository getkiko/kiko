package settings

import (
	"context"

	"github.com/getkiko/kiko/app/mygo/locales"

	"github.com/getkiko/kiko/app/mygo/internal/env"
)

// helperResult is the outcome of an install: whether it ran and the
// helper's state after it.
type helperResult struct {
	completed bool
	status    env.HelperStatus
	statusErr error
}

// loadHelper reads the macOS TUN helper's state; elsewhere the shell
// reports it is unavailable.
func (w *Workspace) loadHelper() {
	if w.env.Shell == nil || w.env.Shell.Platform() != "darwin" {
		return
	}
	env.Go(w.env, func(context.Context) (env.HelperStatus, error) {
		return w.env.Shell.HelperStatus()
	}, func(status env.HelperStatus, err error) {
		if err != nil {
			w.helperErr = errorText(err, locales.SettingsHelperStatusFailed())
			return
		}
		w.helper, w.helperErr = &status, ""
	})
}

// installHelper installs or updates the helper.
func (w *Workspace) installHelper() {
	if w.helperBusy || w.env.Shell == nil {
		return
	}
	w.helperBusy = true
	env.Go(w.env, func(context.Context) (helperResult, error) {
		completed, err := w.env.Shell.InstallHelper()
		if err != nil {
			return helperResult{}, err
		}
		status, statusErr := w.env.Shell.HelperStatus()
		return helperResult{completed: completed, status: status, statusErr: statusErr}, nil
	}, func(result helperResult, err error) {
		w.helperBusy = false
		if err != nil {
			w.env.Toast(errorText(err, locales.SettingsHelperInstallFailed()))
			return
		}
		if result.statusErr == nil {
			w.helper, w.helperErr = &result.status, ""
		}
		if result.completed {
			w.env.Toast(locales.SettingsHelperInstalled())
		}
	})
}

// helperText is the helper row's state.
func (w *Workspace) helperText() string {
	switch {
	case w.helperBusy:
		return locales.SettingsInstalling()
	case w.helperErr != "":
		return w.helperErr
	case w.helper == nil:
		return locales.SettingsChecking()
	case !w.helper.Installed:
		return locales.SettingsNotInstalled()
	case w.helper.NeedsUpdate:
		return locales.SettingsNeedsUpdate()
	}
	return locales.SettingsInstalled()
}

// helperAction is the helper row's button.
func (w *Workspace) helperAction() string {
	switch {
	case w.helperBusy:
		return locales.SettingsInstallingShort()
	case w.helper != nil && w.helper.Installed && w.helper.NeedsUpdate:
		return locales.CommonUpdate()
	case w.helper != nil && w.helper.Installed:
		return locales.AppReinstall()
	}
	return locales.ModulesInstall()
}

// errorText is err's message, fallback when it has none.
func errorText(err error, fallback string) string {
	if err != nil && err.Error() != "" {
		return err.Error()
	}
	return fallback
}
