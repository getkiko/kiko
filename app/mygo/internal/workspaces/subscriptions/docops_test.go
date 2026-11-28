package subscriptions

import (
	"testing"

	"github.com/getkiko/kiko/app/mygo/internal/model"
)

// TestPortOwnerIgnoresInboundsWithoutPort: a cleared port is not taken
// by a TUN inbound, which has none.
func TestPortOwnerIgnoresInboundsWithoutPort(t *testing.T) {
	doc := model.EmptyDoc("linux")
	tun := model.MakeInbound("tun", "tun-in", "linux", false)
	mixed := model.MakeInbound("mixed", "mixed-2", "linux", false)
	mixed.Fields["listen_port"] = ""
	doc.Inbounds = []*model.Inbound{tun}
	if owner := portOwner(doc, mixed); owner != nil {
		t.Fatalf("owner %q", owner.Tag)
	}
	other := model.MakeInbound("mixed", "mixed-1", "linux", false)
	other.Fields["listen_port"] = 7890.0
	mixed.Fields["listen_port"] = "7890"
	doc.Inbounds = append(doc.Inbounds, other)
	if owner := portOwner(doc, mixed); owner == nil || owner.Tag != "mixed-1" {
		t.Fatalf("owner %v", owner)
	}
}
