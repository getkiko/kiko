package main

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"github.com/getkiko/kiko/app/mygo/internal/api"

	"github.com/egoist/mygo"
)

// An install restarts a server that had refused to start its core over the
// old components, and no other.
func TestResumeCoreAfterHelperUpdate(t *testing.T) {
	for _, outdated := range []bool{true, false} {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			_ = json.NewEncoder(w).Encode(api.Runtime{State: "failed", HelperOutdated: outdated})
		}))
		restarts := 0
		resumeCore(context.Background(), api.New(server.URL), func() { restarts++ })
		server.Close()
		if want := map[bool]int{true: 1}[outdated]; restarts != want {
			t.Errorf("outdated %v: %d restarts", outdated, restarts)
		}
	}
}

// The install tells of itself when it ran and succeeded, not when put off or
// failed. Nothing runs as root: the installer is a fake.
func TestHelperInstallFollowUp(t *testing.T) {
	directory, err := os.MkdirTemp("", "h")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(directory) })
	socket := filepath.Join(directory, "s")
	listener, err := net.Listen("unix", socket)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = listener.Close() })
	paths := testHelperResources(t)
	for _, test := range []struct {
		name   string
		agreed bool
		failed error
		ran    bool
	}{{"later", false, nil, false}, {"canceled", true, errors.New("canceled"), false}, {"installed", true, nil, true}} {
		told := false
		manager := &helperManager{paths: paths, cfg: helperPaths{Socket: socket},
			confirm:    func(mygo.MessageOptions) (bool, error) { return test.agreed, nil },
			privileged: func([]string) error { return test.failed },
			installed:  func() { told = true }}
		completed, err := manager.install(helperStatus{})
		if completed != test.ran || told != test.ran || !errors.Is(err, test.failed) {
			t.Errorf("%s: %v %v, told %v", test.name, completed, err, told)
		}
	}
}

// testHelperResources are the app's files an install needs, empty.
func testHelperResources(t *testing.T) *Paths {
	t.Helper()
	paths := &Paths{sourceRoot: t.TempDir()}
	t.Setenv("KIKO_CORE_PATH", filepath.Join(paths.sourceRoot, "core"))
	for file, content := range map[string]string{
		os.Getenv("KIKO_CORE_PATH"): "", paths.helperExecutable(): "", paths.helperInstaller(): "",
		paths.helperVersionsPath(): `{"helper":1,"core":1,"installer":1}`,
	} {
		if err := os.MkdirAll(filepath.Dir(file), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(file, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return paths
}
