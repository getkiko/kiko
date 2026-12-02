package components

import (
	"os/exec"
	"slices"
	"strings"
	"testing"
)

// allowedDeps are the app's packages components links, which pkg/LICENSE
// makes available under the MIT License too. Another one joining them
// fails this test: it must hold no third party's code under another
// license, and pkg/LICENSE must name it, before it is added here. The
// package endpoints, with Tailscale's logo (tailscalemark), and the
// devices' pictures (deviceimg, which the Routing page takes from Kiko's
// main) stay out.
var allowedDeps = []string{
	"internal/api",
	"internal/emit",
	"internal/env",
	"internal/forms",
	"internal/kit",
	"internal/mitmpolicy",
	"internal/model",
	"internal/nodeview",
	"internal/nodeview/exits",
	"internal/plugin",
	"internal/procicon",
	"internal/servers",
	"internal/store",
	"internal/supervisor",
	"internal/timefmt",
	"internal/workspaces/routes",
	"internal/workspaces/subscriptions",
	"locales",
	"pkg/components",
	"pkg/jsv",
	"pkg/proxyui",
	"pkg/schema",
	"pkg/subscription",
}

// TestDependencies checks every package of Kiko's repository components
// links, also those of its other modules (app, core), which go.work puts
// beside this one.
func TestDependencies(t *testing.T) {
	const repo, module = "github.com/getkiko/kiko/", "github.com/getkiko/kiko/app/mygo/"
	out, err := exec.Command("go", "list", "-deps", ".").Output()
	if err != nil {
		t.Fatalf("go list: %v", err)
	}
	for _, pkg := range strings.Fields(string(out)) {
		if !strings.HasPrefix(pkg, repo) {
			continue
		}
		rel, ok := strings.CutPrefix(pkg, module)
		if !ok || !slices.Contains(allowedDeps, rel) {
			t.Errorf("components links %s", pkg)
		}
	}
}
