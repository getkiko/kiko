package store

import (
	"slices"
	"testing"

	"github.com/getkiko/kiko/app/mygo/internal/api"
	"github.com/getkiko/kiko/app/mygo/internal/model"
)

func TestLatencyHistory(t *testing.T) {
	s := &Store{}
	ms := func(v float64) api.LatencyResult {
		return api.LatencyResult{ID: "a", MedianConnectMs: &v, SuccessSamples: 1}
	}
	if got := s.LatencyHistory("a"); got != nil {
		t.Fatalf("empty history %v", got)
	}
	s.recordLatency("a", ms(10))
	s.recordLatency("a", api.LatencyResult{ID: "a", Error: "timeout"})
	s.recordLatency("a", api.LatencyResult{ID: "a", SuccessSamples: 1})
	s.recordLatency("a", ms(20))
	s.recordLatency("b", ms(99))
	direct := ms(5)
	direct.Mode = api.LatencyModeDirect
	s.recordLatency("a", direct)
	if got := s.LatencyHistory("a"); !slices.Equal(got, []float64{10, 20}) {
		t.Fatalf("history %v, want failures skipped", got)
	}
	held := s.LatencyHistory("a")
	for i := range 30 {
		s.recordLatency("a", ms(float64(100+i)))
	}
	got := s.LatencyHistory("a")
	if len(got) != latencyHistoryLen || got[0] != 110 || got[len(got)-1] != 129 {
		t.Fatalf("ring %v, want the last %d", got, latencyHistoryLen)
	}
	if !slices.Equal(held, []float64{10, 20}) {
		t.Fatalf("a held history changed to %v", held)
	}
	if got := s.LatencyHistory("b"); !slices.Equal(got, []float64{99}) {
		t.Fatalf("other outbound %v", got)
	}
}

func TestLatencyHistoryNeverMixesModes(t *testing.T) {
	s := &Store{}
	ms := func(v float64, mode string) api.LatencyResult {
		return api.LatencyResult{ID: "a", MedianConnectMs: &v, SuccessSamples: 1, Mode: mode}
	}
	s.recordLatency("a", ms(100, ""))
	s.recordLatency("a", ms(110, ""))
	s.recordLatency("a", ms(30, api.LatencyModeUnified))
	if got := s.LatencyHistory("a"); !slices.Equal(got, []float64{30}) {
		t.Fatalf("history %v, want a restart on the unified mode", got)
	}
	s.recordLatency("a", ms(35, api.LatencyModeUnified))
	if got := s.LatencyHistory("a"); !slices.Equal(got, []float64{30, 35}) {
		t.Fatalf("history %v", got)
	}
	s.Latency = map[string]api.LatencyResult{"a": ms(30, api.LatencyModeUnified)}
	s.ResetLatency()
	if len(s.Latency) != 0 || s.LatencyHistory("a") != nil {
		t.Fatalf("reset left results %v history %v", s.Latency, s.LatencyHistory("a"))
	}
}

func TestLatencyTargetsFollowUnifiedSetting(t *testing.T) {
	doc := &model.Doc{Outbounds: []*model.Outbound{{ID: "a", Tag: "a", Fields: map[string]any{"server": "h", "server_port": 443.0}}}}
	if got := latencyTargets(doc, nil); len(got) != 1 || !got[0].Unified {
		t.Fatalf("default must be unified: %+v", got)
	}
	doc.LatencyPlain = true
	if got := latencyTargets(doc, nil); len(got) != 1 || got[0].Unified {
		t.Fatalf("plain setting must not be unified: %+v", got)
	}
}

// "Test all" leaves hidden outbounds out; one asked for by ID is tested.
func TestLatencyTargetsHidden(t *testing.T) {
	doc := model.EmptyDoc(model.PlatformLinux)
	node := &model.Outbound{Entity: model.Entity{ID: "out_a", Tag: "a", Enabled: true}, Kind: "outbound", Type: "socks", Fields: model.Fields{"server": "192.0.2.1", "server_port": 1080.0}}
	hidden := &model.Outbound{Entity: model.Entity{ID: "out_h", Tag: "h", Enabled: true}, Kind: "outbound", Type: "socks", Fields: model.Fields{"server": "192.0.2.2", "server_port": 1080.0}}
	model.SetHidden(hidden, "kikospace")
	doc.Outbounds = append(doc.Outbounds, node, hidden)
	ids := func(want map[string]bool) []string {
		var out []string
		for _, t := range latencyTargets(doc, want) {
			out = append(out, t.ID)
		}
		return out
	}
	if got := ids(nil); slices.Contains(got, "out_h") || !slices.Contains(got, "out_a") {
		t.Fatalf("all %v", got)
	}
	if got := ids(map[string]bool{"out_h": true}); !slices.Equal(got, []string{"out_h"}) {
		t.Fatalf("asked %v", got)
	}
}
