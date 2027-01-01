package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/getkiko/kiko/app/mygo/internal/api"
	"github.com/getkiko/kiko/app/mygo/locales"

	"github.com/egoist/mygo"
)

// helperPaths mirrors the fields of helperpaths/paths.json the shell needs.
type helperPaths struct {
	Label             string `json:"label"`
	Socket            string `json:"socket"`
	HelperExecutable  string `json:"helperExecutable"`
	CoreExecutable    string `json:"coreExecutable"`
	HelperLog         string `json:"helperLog"`
	CoreLog           string `json:"coreLog"`
	LaunchDaemon      string `json:"launchDaemon"`
	ComponentVersions string `json:"componentVersions"`
}

// helperChange describes one component that differs from the installed copy.
type helperChange struct {
	Name   string `json:"name"`
	Reason string `json:"reason"`
}

// helperStatus is what the settings panel reads.
type helperStatus struct {
	Installed   bool           `json:"installed"`
	NeedsUpdate bool           `json:"needsUpdate"`
	Changes     []helperChange `json:"changes"`
}

// helperInstallResult extends the status with whether the install ran.
type helperInstallResult struct {
	helperStatus
	Completed bool `json:"completed"`
}

// helperManager checks explicit component revisions before privileged installation.
type helperManager struct {
	paths *Paths
	cfg   helperPaths
	// confirm asks the user to go on, privileged runs the installer as
	// root; tests replace them. installed, when set, follows an install.
	confirm    func(mygo.MessageOptions) (bool, error)
	privileged func(args []string) error
	installed  func()

	mu         sync.Mutex
	installing bool
	installErr error
}

func newHelperManager(paths *Paths) *helperManager {
	manager := &helperManager{paths: paths, privileged: runPrivileged, confirm: func(options mygo.MessageOptions) (bool, error) {
		result, err := mygo.Dialog.Message(options)
		return err == nil && result.Button == 0, err
	}}
	if raw, err := os.ReadFile(paths.helperConfigPath()); err == nil {
		_ = json.Unmarshal(raw, &manager.cfg)
	}
	return manager
}

// status uses revisions shipped with the app and recorded by the root
// installer, and the versions the app's and the installed core report: a
// core changed without its revision still asks to be installed.
func (m *helperManager) status() (helperStatus, error) {
	versions, err := readHelperVersions(m.paths.helperVersionsPath())
	if err != nil {
		return helperStatus{}, fmt.Errorf(locales.AppErrReadHelperVersion(), err)
	}
	status, err := inspectHelperInstallation(m.cfg, versions)
	if err != nil {
		return status, err
	}
	return withCoreVersion(status, m.paths.binaryPath("kiko-core"), m.cfg.CoreExecutable), nil
}

// ensure installs the helper when needed, or always when force is set.
// Concurrent callers share one installation.
func (m *helperManager) ensure(force bool) (bool, error) {
	m.mu.Lock()
	if m.installing {
		m.mu.Unlock()
		return false, errors.New(locales.AppHelperInstalling())
	}
	m.installing = true
	m.mu.Unlock()
	defer func() {
		m.mu.Lock()
		m.installing = false
		m.mu.Unlock()
	}()

	status, err := m.status()
	if err != nil {
		return false, err
	}
	if !force && !status.NeedsUpdate {
		return false, nil
	}
	return m.install(status)
}

// install prompts, then runs the privileged installer script.
func (m *helperManager) install(status helperStatus) (bool, error) {
	prompt := helperInstallationPrompt(status)
	agreed, err := m.confirm(mygo.MessageOptions{
		Type:          mygo.MessageInfo,
		Title:         prompt.title,
		Message:       prompt.message,
		Detail:        locales.AppHelperInstallDetail(),
		Buttons:       []string{prompt.action, locales.AppLater()},
		DefaultButton: 0,
		CancelButton:  1,
	})
	if err != nil || !agreed {
		return false, err
	}

	helper := m.paths.helperExecutable()
	core := m.paths.binaryPath("kiko-core")
	installer := m.paths.helperInstaller()
	versions := m.paths.helperVersionsPath()
	if _, err := readHelperVersions(versions); err != nil {
		return false, err
	}
	for _, file := range []string{helper, installer, core, versions} {
		if !fileExists(file) {
			return false, fmt.Errorf(locales.AppErrHelperResourceMissing(), file)
		}
	}
	args := []string{
		installer, helper, core,
		m.cfg.Label, m.cfg.HelperExecutable, m.cfg.CoreExecutable,
		m.cfg.LaunchDaemon, m.cfg.Socket, m.cfg.HelperLog, m.cfg.CoreLog,
		versions, m.cfg.ComponentVersions,
	}
	if err := m.privileged(args); err != nil {
		return false, err
	}
	// The socket appears once the launch daemon starts.
	if err := waitForSocket(m.cfg.Socket); err != nil {
		return false, fmt.Errorf(locales.AppErrHelperNotStarted(), m.cfg.HelperLog)
	}
	if m.installed != nil {
		m.installed()
	}
	return true, nil
}

// resumeCore follows an install of the components: a server that refused to
// start its core over the old ones is restarted, which starts the core if it
// was wanted running, as on any launch.
func resumeCore(ctx context.Context, server *api.Client, restart func()) {
	runtime, err := server.Runtime(ctx)
	if err == nil && runtime.HelperOutdated {
		restart()
	}
}

// helperInstallationPrompt keeps installation and update messages focused on TUN.
func helperInstallationPrompt(status helperStatus) struct{ title, action, message string } {
	if !status.Installed {
		return struct{ title, action, message string }{
			title: locales.AppInstallHelperTitle(), action: locales.AppInstallHelper(),
			message: locales.AppInstallHelperMessage(),
		}
	}
	if len(status.Changes) == 0 {
		return struct{ title, action, message string }{
			title: locales.AppReinstallHelperTitle(), action: locales.AppReinstall(),
			message: locales.AppReinstallHelperMessage(),
		}
	}
	repairs := false
	names := make([]string, 0, len(status.Changes))
	for _, change := range status.Changes {
		switch change.Reason {
		case "missing", "unreadable":
			repairs = true
		}
		names = append(names, change.Name)
	}
	joined := strings.Join(names, locales.CommonListSep())
	switch {
	case repairs:
		return struct{ title, action, message string }{
			title: locales.AppRepairHelperTitle(), action: locales.AppRepairComponent(),
			message: locales.AppRepairHelperMessage(joined),
		}
	default:
		return struct{ title, action, message string }{
			title: locales.AppUpdateHelperTitle(), action: locales.AppSyncUpdate(),
			message: locales.AppUpdateHelperMessage(joined),
		}
	}
}

// waitForSocket waits until the helper's socket exists.
func waitForSocket(path string) error {
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if fileExists(path) {
			return nil
		}
		time.Sleep(100 * time.Millisecond)
	}
	return errors.New(locales.AppErrSocketMissing())
}
