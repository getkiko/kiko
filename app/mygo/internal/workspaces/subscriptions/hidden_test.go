package subscriptions

import (
	"testing"

	"github.com/getkiko/kiko/app/mygo/internal/model"
)

// A hidden outbound is neither in the outbounds list nor a member to
// choose, unless a group has it already.
func TestHiddenOutboundUnlisted(t *testing.T) {
	doc := model.EmptyDoc(model.PlatformLinux)
	node := &model.Outbound{Entity: model.Entity{ID: "out_a", Tag: "a", Enabled: true}, Kind: "outbound", Type: "socks", Fields: model.Fields{}}
	hidden := &model.Outbound{Entity: model.Entity{ID: "out_h", Tag: "h", Enabled: true}, Kind: "outbound", Type: "socks", Fields: model.Fields{}}
	model.SetHidden(hidden, "kikospace")
	doc.Outbounds = append(doc.Outbounds, hidden, node)
	all, _, _, manual := (&outboundsSection{}).items(doc)
	for _, item := range append(all, manual...) {
		if item.Outbound == hidden {
			t.Fatal("listed")
		}
	}
	ids := func(selected map[string]bool) map[string]bool {
		out := map[string]bool{}
		for _, t := range memberCandidates(doc, "out_g", selected, nil) {
			out[t.ID()] = true
		}
		return out
	}
	if got := ids(nil); got["out_h"] || !got["out_a"] {
		t.Fatalf("candidates %v", got)
	}
	if got := ids(map[string]bool{"out_h": true}); !got["out_h"] {
		t.Fatalf("a chosen member dropped %v", got)
	}
}
