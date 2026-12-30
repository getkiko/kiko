package main

import (
	"context"
	"errors"
	"net/http"
	"time"

	"github.com/getkiko/kiko/app/coreapi"

	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

// What the Go core answers through its Clash API, asked of the Rust core
// through gRPC (coreapi): latency tests and rule sets. The replies to the
// app are the same.

// ruleSetStatusReply is a rule set's state, as the app reads it.
type ruleSetStatusReply struct {
	Tag string `json:"tag"`
	// LastUpdatedAt is in milliseconds, 0 for never.
	LastUpdatedAt int64  `json:"lastUpdatedAt"`
	Type          string `json:"type"`
	LastError     string `json:"lastError,omitempty"`
}

func newRuleSetStatusReply(s *coreapi.RuleSetStatus) ruleSetStatusReply {
	return ruleSetStatusReply{Tag: s.GetTag(), LastUpdatedAt: s.GetUpdatedAt(), Type: s.GetType(), LastError: s.GetLastError()}
}

// rustConn is the connection to the running Rust core, or nil after
// answering that it is not ready.
func (s *server) rustConn(w http.ResponseWriter) grpc.ClientConnInterface {
	conn := s.runningConn()
	if conn == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": coreNotReady})
	}
	return conn
}

func (s *server) runningConn() grpc.ClientConnInterface {
	s.mu.Lock()
	running := (s.cmd != nil || s.helperPID > 0) && s.state.State == "running"
	s.mu.Unlock()
	if !running {
		return nil
	}
	return s.grpcConn()
}

func (s *server) rustRuleSetStatus(w http.ResponseWriter, r *http.Request) {
	conn := s.rustConn(w)
	if conn == nil {
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 3*time.Second)
	defer cancel()
	list, err := coreapi.GetRuleSets(ctx, conn)
	if err != nil {
		writeRPCError(w, err)
		return
	}
	ruleSets := make([]ruleSetStatusReply, 0, len(list.GetRuleSets()))
	for _, status := range list.GetRuleSets() {
		ruleSets = append(ruleSets, newRuleSetStatusReply(status))
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, map[string]any{"ruleSets": ruleSets})
}

// rustUpdateRuleSet answers as the Clash API does: a failed download is a
// bad gateway, a rule set written in the configuration a bad request.
func (s *server) rustUpdateRuleSet(ctx context.Context, w http.ResponseWriter, tag string) {
	conn := s.rustConn(w)
	if conn == nil {
		return
	}
	updated, err := coreapi.UpdateRuleSet(ctx, conn, &coreapi.RuleSetRequest{Tag: tag})
	w.Header().Set("Cache-Control", "no-store")
	if err != nil {
		code := http.StatusBadGateway
		switch status.Code(err) {
		case codes.NotFound:
			code = http.StatusNotFound
		case codes.FailedPrecondition:
			code = http.StatusBadRequest
		}
		writeJSON(w, code, map[string]string{"error": status.Convert(err).Message()})
		return
	}
	writeJSON(w, http.StatusOK, newRuleSetStatusReply(updated))
}

func (s *server) rustRuleSetSource(ctx context.Context, tag string) (ruleSetSourceResponse, int, error) {
	conn := s.runningConn()
	if conn == nil {
		return ruleSetSourceResponse{}, http.StatusServiceUnavailable, errors.New(coreNotReady)
	}
	source, err := coreapi.GetRuleSetSource(ctx, conn, &coreapi.RuleSetRequest{Tag: tag})
	if err != nil {
		code := http.StatusBadGateway
		if status.Code(err) == codes.NotFound {
			code = http.StatusNotFound
		}
		return ruleSetSourceResponse{}, code, errors.New(status.Convert(err).Message())
	}
	result, err := decodedRuleSet(source.GetContent(), "core")
	if err != nil {
		return ruleSetSourceResponse{}, http.StatusBadGateway, err
	}
	return result, http.StatusOK, nil
}

// rustLatency tests target through the core. A core that is not connected
// yet is said so: a direct handshake would measure something else.
func (s *server) rustLatency(ctx context.Context, target latencyTarget, testURL string, result latencyResult) latencyResult {
	conn := s.grpcConn()
	if conn == nil {
		result.Error = coreNotReady
		return result
	}
	delay, err := coreapi.TestOutbound(ctx, conn, &coreapi.OutboundTestRequest{
		Outbound: target.Tag, Url: testURL, Unified: target.Unified,
		TimeoutMs: uint32(latencyCoreTimeout(target.Unified) / time.Millisecond),
	})
	if err != nil {
		result.Error = status.Convert(err).Message()
		return result
	}
	if delay.GetError() != "" {
		result.Error = delay.GetError()
		return result
	}
	result.Success = 1
	result.MedianMS = float64(delay.GetDelayMs())
	result.OneWayMS = result.MedianMS / 2
	return result
}
