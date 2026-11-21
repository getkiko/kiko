package console

import (
	"image/png"
	"os"
	"path/filepath"
	"testing"

	"github.com/getkiko/kiko/app/mygo/internal/api"
	"github.com/getkiko/kiko/app/mygo/internal/env"
	"github.com/getkiko/kiko/app/mygo/internal/testkit"
)

// The console says its navigation in the language the app shows, English
// and Traditional Chinese as well as the Simplified Chinese of the tests.
func TestConsoleSpeaksEachLanguage(t *testing.T) {
	for tag, labels := range map[string][]string{
		"en":      {"Overview", "Route", "Connections", "Usage", "Settings"},
		"zh-Hant": {"概覽", "連線", "設定"},
		"zh-Hans": {"概览", "连接", "设置"},
	} {
		t.Run(tag, func(t *testing.T) {
			t.Setenv("MYGO_LOCALE", tag)
			_, tt, _ := newConsole(t)
			tt.SetLocale(tag)
			for _, label := range labels {
				if !tt.HasText(label) {
					t.Errorf("navigation lacks %q: %q", label, tt.Texts())
				}
			}
		})
	}
}

// TestLocalizedShots writes each page in the language MYGO_LOCALE names
// where L10N_PREVIEW_DIR says, for reviewing translations and layouts.
func TestLocalizedShots(t *testing.T) {
	dir := os.Getenv("L10N_PREVIEW_DIR")
	if dir == "" {
		t.Skip("L10N_PREVIEW_DIR not set")
	}
	tag := os.Getenv("MYGO_LOCALE")
	c, tt, srv := newConsole(t)
	tt.SetLocale(tag)
	running := api.Runtime{State: "running", DesiredRunning: true, StartedAt: "2026-11-06T00:00:00Z"}
	srv.SetRuntime(running)
	srv.Emit("runtime", running)
	testkit.Until(t, tt, func() bool { return c.Env.Server.Runtime.Running() })
	for _, page := range []string{env.PageOverview, env.PageRoute, env.PageSubscriptions, env.PageConnections,
		env.PageUsage, env.PageProcesses, env.PageRewrites, env.PageLogs, env.PageSettings} {
		c.Env.Navigate(page, nil)
		for range 20 {
			tt.Frame()
		}
		f, err := os.Create(filepath.Join(dir, tag+"-"+page+".png"))
		if err != nil {
			t.Fatal(err)
		}
		if err := png.Encode(f, tt.Image()); err != nil {
			t.Fatal(err)
		}
		f.Close()
	}
}
