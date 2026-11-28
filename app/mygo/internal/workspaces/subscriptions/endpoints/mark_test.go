package endpoints

import (
	"testing"
	"time"

	"github.com/getkiko/kiko/app/mygo/internal/api"
	"github.com/getkiko/kiko/app/mygo/internal/tailscalemark"
)

// TestSummaryMarkStates: the logo's tone and motion for the card's states.
func TestSummaryMarkStates(t *testing.T) {
	now := time.UnixMilli(22000)
	online := &api.TailscalePeer{Online: true}
	cases := []struct {
		name   string
		live   *api.TailscaleStatus
		tone   stateTone
		motion tailscalemark.Motion
	}{
		{"stopped", nil, toneIdle, tailscalemark.Still},
		{"online", &api.TailscaleStatus{BackendState: "Running", Self: online, ObservedAt: "21000"}, toneOK, tailscalemark.Breathe},
		{"connecting", &api.TailscaleStatus{BackendState: "Starting"}, toneWarn, tailscalemark.Flow},
		{"needs login", &api.TailscaleStatus{BackendState: "NeedsLogin"}, toneWarn, tailscalemark.Still},
		{"expired", &api.TailscaleStatus{BackendState: "Running", Self: online, ObservedAt: "1000"}, toneWarn, tailscalemark.Still},
		{"control lost", &api.TailscaleStatus{BackendState: "Running", Self: &api.TailscalePeer{}}, toneWarn, tailscalemark.Still},
		{"error", &api.TailscaleStatus{BackendState: "Failed"}, toneError, tailscalemark.Still},
	}
	for _, tc := range cases {
		m := summarize(tc.live, nil, now)
		if m.tone != tc.tone || m.Motion != tc.motion {
			t.Errorf("%s: tone %v motion %v, want %v %v", tc.name, m.tone, m.Motion, tc.tone, tc.motion)
		}
	}
}
