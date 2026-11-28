package proxyui

import (
	"os/exec"
	"slices"
	"strings"
	"testing"
)

// allowedDeps are the app's packages proxyui links, which pkg/LICENSE
// makes available under the MIT License too. Another one joining them
// fails this test: it must hold no third party's code under another
// license, and pkg/LICENSE must name it, before it is added here.
var allowedDeps = []string{
	"internal/api",
	"internal/emit",
	"internal/forms",
	"internal/kit",
	"internal/model",
	"internal/nodeview",
	"internal/timefmt",
	"locales",
	"pkg/jsv",
	"pkg/proxyui",
	"pkg/schema",
	"pkg/subscription",
}

func TestDependencies(t *testing.T) {
	const module = "github.com/getkiko/kiko/app/mygo/"
	out, err := exec.Command("go", "list", "-deps", ".").Output()
	if err != nil {
		t.Skipf("go list: %v", err)
	}
	for _, pkg := range strings.Fields(string(out)) {
		rel, ok := strings.CutPrefix(pkg, module)
		if !ok {
			continue
		}
		if !slices.Contains(allowedDeps, rel) {
			t.Errorf("proxyui links %s", rel)
		}
	}
}
