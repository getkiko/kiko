package overview

import (
	"image/png"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/getkiko/kiko/app/mygo/internal/api"
	"github.com/getkiko/kiko/app/mygo/internal/testkit"
	"github.com/getkiko/kiko/app/mygo/locales"
)

// A core not started over old privileged components says so on the status
// card, which updates them on the Mac they are on.
func TestOutdatedHelperOnStatusCard(t *testing.T) {
	const text, button = "特权组件里的核心是旧的", "更新特权组件"
	for _, test := range []struct {
		name, os string
		remote   bool
		button   bool
	}{{"mac", "darwin", false, true}, {"remote", "darwin", true, false}, {"linux", "linux", false, false}} {
		f := newFixture(t)
		f.shell.OS, f.env.Target.Remote = test.os, test.remote
		f.srv.SetRuntime(api.Runtime{State: "failed", DesiredRunning: true, HelperOutdated: true,
			Error: "The core in the privileged components is not the version in the app"})
		testkit.Until(t, f.tt, func() bool { return f.env.Server.Runtime.HelperOutdated })
		f.tt.Advance(time.Second)
		found := false
		for _, shown := range f.tt.Texts() {
			found = found || strings.HasPrefix(shown, text)
		}
		if !found || slices.Contains(f.tt.Texts(), button) != test.button {
			t.Fatalf("%s: %q", test.name, f.tt.Texts())
		}
		// Nothing runs: the power button starts, there is nothing to stop.
		start, stop := locales.OverviewStart(), locales.OverviewStop()
		if !slices.Contains(f.tt.Texts(), start) || slices.Contains(f.tt.Texts(), stop) {
			t.Fatalf("%s: power: %q", test.name, f.tt.Texts())
		}
		if !test.button {
			continue
		}
		if directory := os.Getenv("OVERVIEW_PREVIEW_DIR"); directory != "" {
			for suffix, dark := range map[string]bool{"light": false, "dark": true} {
				f.tt.SetDark(dark)
				f.tt.Frame()
				out, err := os.Create(filepath.Join(directory, "overview-helper-outdated-"+suffix+".png"))
				if err != nil {
					t.Fatal(err)
				}
				_ = png.Encode(out, f.tt.Image())
				_ = out.Close()
			}
			f.tt.SetDark(false)
		}
		if err := f.tt.Click(button); err != nil {
			t.Fatal(err)
		}
		testkit.Until(t, f.tt, func() bool { return f.shell.Installs == 1 })
		// Pressed, it tries again.
		f.click(t, start)
		testkit.Until(t, f.tt, func() bool { return f.requested("POST /api/v1/runtime/start") })
	}
}

// Why the core failed is read on the card: the cause ends what it says.
func TestCoreErrorWrapsOnStatusCard(t *testing.T) {
	const cause = "核心启动失败：start service: start inbound/mixed[mixed-in]: listen tcp 127.0.0.1:38820: Address already in use (os error 48)"
	f := newFixture(t)
	f.srv.SetRuntime(api.Runtime{State: "failed", DesiredRunning: true, Error: cause})
	testkit.Until(t, f.tt, func() bool { return f.env.Server.Runtime.Error == cause })
	f.tt.Advance(time.Second)
	// One line of the caption is under 20 high.
	if r := find(t, f.tt, cause); r.H < 24 {
		t.Fatalf("one line: %+v", r)
	}
}
