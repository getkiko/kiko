package connections

import (
	"os/exec"
	"slices"
	"strings"
	"testing"
)

// allowedDeps are the app's packages connections links, which pkg/LICENSE
// makes available under the MIT License too. Another one joining them
// fails this test: it must hold no third party's code under another
// license, and pkg/LICENSE must name it, before it is added here. The
// packages holding others' work stay out: Tailscale's logo
// (tailscalemark), and the region table and the area chart after FlClash
// (regiontable, areachart).
var allowedDeps = []string{
	"internal/api",
	"internal/emit",
	"internal/env",
	"internal/favicon",
	"internal/forms",
	"internal/httprules",
	"internal/kit",
	"internal/mitmpolicy",
	"internal/model",
	"internal/nodeview",
	"internal/nodeview/exits",
	"internal/procicon",
	"internal/ruleactions",
	"internal/servers",
	"internal/srcname",
	"internal/store",
	"internal/supervisor",
	"internal/timefmt",
	"internal/workspaces/connections",
	"locales",
	"pkg/connections",
	"pkg/jsv",
	"pkg/schema",
}

// TestDependencies checks every package of Kiko's repository connections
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
			t.Errorf("connections links %s", pkg)
		}
	}
}
