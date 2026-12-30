// Package coreapitest stands in for the Rust core's side of coreapi in
// tests.
package coreapitest

import (
	"context"

	"github.com/getkiko/kiko/app/coreapi"

	"google.golang.org/grpc"
	"google.golang.org/protobuf/types/known/emptypb"
)

// Core answers the methods of coreapi.
type Core interface {
	TestOutbound(context.Context, *coreapi.OutboundTestRequest) (*coreapi.OutboundTestResult, error)
	GetRuleSets(context.Context, *emptypb.Empty) (*coreapi.RuleSetList, error)
	UpdateRuleSet(context.Context, *coreapi.RuleSetRequest) (*coreapi.RuleSetStatus, error)
	GetRuleSetSource(context.Context, *coreapi.RuleSetRequest) (*coreapi.RuleSetSource, error)
}

// Extend returns desc with the methods of coreapi added, as the Rust core's
// service has them, answered by core. desc itself is not changed.
func Extend(desc grpc.ServiceDesc, core Core) grpc.ServiceDesc {
	desc.Methods = append(append([]grpc.MethodDesc{}, desc.Methods...),
		method("TestOutbound", core.TestOutbound),
		method("GetRuleSets", core.GetRuleSets),
		method("UpdateRuleSet", core.UpdateRuleSet),
		method("GetRuleSetSource", core.GetRuleSetSource),
	)
	return desc
}

func method[In, Out any](name string, call func(context.Context, *In) (*Out, error)) grpc.MethodDesc {
	return grpc.MethodDesc{MethodName: name, Handler: func(_ any, ctx context.Context, decode func(any) error, interceptor grpc.UnaryServerInterceptor) (any, error) {
		in := new(In)
		if err := decode(in); err != nil {
			return nil, err
		}
		handler := func(ctx context.Context, in any) (any, error) { return call(ctx, in.(*In)) }
		if interceptor == nil {
			return handler(ctx, in)
		}
		return interceptor(ctx, in, &grpc.UnaryServerInfo{FullMethod: "/daemon.StartedService/" + name}, handler)
	}}
}
