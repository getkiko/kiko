// Package coreapi calls the gRPC methods the Rust core adds to the service
// it shares with the Go core (daemon.StartedService). They replace what the
// app asks the Go core's Clash API for: latency tests and rule sets.
package coreapi

import (
	"context"

	"google.golang.org/grpc"
	"google.golang.org/protobuf/types/known/emptypb"
)

const service = "/daemon.StartedService/"

// RuleSetSourceLimit is the largest rule set the core sends; a larger one
// is answered with ResourceExhausted.
const RuleSetSourceLimit = 32 << 20

// TestOutbound tests the latency of an outbound and returns once the test
// ends. A failed test is a result with an error, not a gRPC error; those are
// NotFound for an unknown outbound and InvalidArgument for a bad address.
func TestOutbound(ctx context.Context, conn grpc.ClientConnInterface, in *OutboundTestRequest, opts ...grpc.CallOption) (*OutboundTestResult, error) {
	return invoke[OutboundTestResult](ctx, conn, "TestOutbound", in, opts...)
}

// GetRuleSets returns the state of every rule set, in the configuration's
// order.
func GetRuleSets(ctx context.Context, conn grpc.ClientConnInterface, opts ...grpc.CallOption) (*RuleSetList, error) {
	return invoke[RuleSetList](ctx, conn, "GetRuleSets", &emptypb.Empty{}, opts...)
}

// UpdateRuleSet downloads a remote rule set, or reads a local one again, and
// returns once done, within 60 seconds. It answers NotFound for an unknown
// tag, FailedPrecondition for an inline rule set and Unavailable when the
// update failed.
func UpdateRuleSet(ctx context.Context, conn grpc.ClientConnInterface, in *RuleSetRequest, opts ...grpc.CallOption) (*RuleSetStatus, error) {
	return invoke[RuleSetStatus](ctx, conn, "UpdateRuleSet", in, opts...)
}

// GetRuleSetSource returns a rule set's file before its overrides, or
// NotFound when the core keeps none (no cache file, or never downloaded).
func GetRuleSetSource(ctx context.Context, conn grpc.ClientConnInterface, in *RuleSetRequest, opts ...grpc.CallOption) (*RuleSetSource, error) {
	// gRPC takes 4 MiB by default.
	opts = append([]grpc.CallOption{grpc.MaxCallRecvMsgSize(RuleSetSourceLimit + 1<<20)}, opts...)
	return invoke[RuleSetSource](ctx, conn, "GetRuleSetSource", in, opts...)
}

func invoke[T any](ctx context.Context, conn grpc.ClientConnInterface, method string, in any, opts ...grpc.CallOption) (*T, error) {
	out := new(T)
	if err := conn.Invoke(ctx, service+method, in, out, opts...); err != nil {
		return nil, err
	}
	return out, nil
}
