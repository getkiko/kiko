package coreapi_test

import (
	"bytes"
	"context"
	"net"
	"testing"

	"github.com/getkiko/kiko/app/coreapi"
	"github.com/getkiko/kiko/app/coreapi/coreapitest"
	"github.com/sagernet/sing-box/daemon"

	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/status"
	"google.golang.org/grpc/test/bufconn"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/emptypb"
)

type core struct{ content []byte }

func (c *core) TestOutbound(_ context.Context, in *coreapi.OutboundTestRequest) (*coreapi.OutboundTestResult, error) {
	if in.Outbound == "none" {
		return nil, status.Error(codes.NotFound, "outbound not found: none")
	}
	if in.Url != "https://x.test/204" || in.TimeoutMs != 8000 || !in.Unified {
		return nil, status.Errorf(codes.InvalidArgument, "request %v", in)
	}
	return &coreapi.OutboundTestResult{DelayMs: 42, TestedAt: 1792720440000}, nil
}

func (c *core) GetRuleSets(context.Context, *emptypb.Empty) (*coreapi.RuleSetList, error) {
	return &coreapi.RuleSetList{RuleSets: []*coreapi.RuleSetStatus{{Tag: "geo", Type: "remote", UpdatedAt: 7, LastError: "boom"}, {Tag: "mine", Type: "inline"}}}, nil
}

func (c *core) UpdateRuleSet(_ context.Context, in *coreapi.RuleSetRequest) (*coreapi.RuleSetStatus, error) {
	return &coreapi.RuleSetStatus{Tag: in.Tag, Type: "remote", UpdatedAt: 9}, nil
}

func (c *core) GetRuleSetSource(context.Context, *coreapi.RuleSetRequest) (*coreapi.RuleSetSource, error) {
	return &coreapi.RuleSetSource{Content: c.content}, nil
}

func dial(t *testing.T, fake *core) *grpc.ClientConn {
	t.Helper()
	listener := bufconn.Listen(1 << 20)
	server := grpc.NewServer(grpc.MaxSendMsgSize(64 << 20))
	desc := coreapitest.Extend(daemon.StartedService_ServiceDesc, fake)
	server.RegisterService(&desc, daemon.UnimplementedStartedServiceServer{})
	go server.Serve(listener)
	t.Cleanup(server.Stop)
	conn, err := grpc.NewClient("passthrough:///core", grpc.WithTransportCredentials(insecure.NewCredentials()),
		grpc.WithContextDialer(func(ctx context.Context, _ string) (net.Conn, error) { return listener.DialContext(ctx) }))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { conn.Close() })
	return conn
}

func TestMethods(t *testing.T) {
	// Over the 4 MiB gRPC takes by default.
	fake := &core{content: bytes.Repeat([]byte("rule"), 5<<18)}
	conn, ctx := dial(t, fake), context.Background()

	result, err := coreapi.TestOutbound(ctx, conn, &coreapi.OutboundTestRequest{Outbound: "proxy", Url: "https://x.test/204", TimeoutMs: 8000, Unified: true})
	if err != nil || result.DelayMs != 42 || result.TestedAt != 1792720440000 || result.Error != "" {
		t.Fatalf("TestOutbound: %v %v", result, err)
	}
	if _, err := coreapi.TestOutbound(ctx, conn, &coreapi.OutboundTestRequest{Outbound: "none"}); status.Code(err) != codes.NotFound || status.Convert(err).Message() != "outbound not found: none" {
		t.Fatalf("unknown outbound: %v", err)
	}
	list, err := coreapi.GetRuleSets(ctx, conn)
	if err != nil || len(list.RuleSets) != 2 || list.RuleSets[0].Tag != "geo" || list.RuleSets[0].UpdatedAt != 7 || list.RuleSets[0].LastError != "boom" || list.RuleSets[1].Type != "inline" {
		t.Fatalf("GetRuleSets: %v %v", list, err)
	}
	updated, err := coreapi.UpdateRuleSet(ctx, conn, &coreapi.RuleSetRequest{Tag: "geo"})
	if err != nil || updated.Tag != "geo" || updated.UpdatedAt != 9 {
		t.Fatalf("UpdateRuleSet: %v %v", updated, err)
	}
	source, err := coreapi.GetRuleSetSource(ctx, conn, &coreapi.RuleSetRequest{Tag: "geo"})
	if err != nil || len(fake.content) <= 4<<20 || !bytes.Equal(source.Content, fake.content) {
		t.Fatalf("GetRuleSetSource: %d bytes, %v", len(source.GetContent()), err)
	}
}

// The Go core has none of these methods, and says so.
func TestGoCoreUnimplemented(t *testing.T) {
	listener := bufconn.Listen(1 << 16)
	server := grpc.NewServer()
	daemon.RegisterStartedServiceServer(server, daemon.UnimplementedStartedServiceServer{})
	go server.Serve(listener)
	defer server.Stop()
	conn, err := grpc.NewClient("passthrough:///core", grpc.WithTransportCredentials(insecure.NewCredentials()),
		grpc.WithContextDialer(func(ctx context.Context, _ string) (net.Conn, error) { return listener.DialContext(ctx) }))
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	if _, err := coreapi.GetRuleSets(context.Background(), conn); status.Code(err) != codes.Unimplemented {
		t.Fatalf("got %v", err)
	}
}

// The field numbers are the wire format shared with the Rust core.
func TestWireFormat(t *testing.T) {
	for _, c := range []struct {
		message proto.Message
		want    map[int32]string
	}{
		{&coreapi.RuleSetRequest{}, map[int32]string{1: "tag string"}},
		{&coreapi.RuleSetList{}, map[int32]string{1: "rule_sets message"}},
		{&coreapi.RuleSetStatus{}, map[int32]string{1: "tag string", 2: "type string", 3: "updated_at int64", 4: "last_error string"}},
		{&coreapi.RuleSetSource{}, map[int32]string{1: "content bytes"}},
		{&coreapi.OutboundTestRequest{}, map[int32]string{1: "outbound string", 2: "url string", 3: "timeout_ms uint32", 4: "unified bool"}},
		{&coreapi.OutboundTestResult{}, map[int32]string{1: "delay_ms uint32", 2: "error string", 3: "tested_at int64"}},
	} {
		descriptor := c.message.ProtoReflect().Descriptor()
		fields := descriptor.Fields()
		if fields.Len() != len(c.want) {
			t.Errorf("%s has %d fields, want %d", descriptor.Name(), fields.Len(), len(c.want))
		}
		for i := range fields.Len() {
			f := fields.Get(i)
			if got := string(f.Name()) + " " + f.Kind().String(); got != c.want[int32(f.Number())] {
				t.Errorf("%s field %d is %q, want %q", descriptor.Name(), f.Number(), got, c.want[int32(f.Number())])
			}
		}
	}
}
