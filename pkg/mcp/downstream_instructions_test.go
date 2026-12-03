package mcp

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"go.uber.org/mock/gomock"
)

func TestDownstreamInstructions_StoresBooleanOnly(t *testing.T) {
	var base ClientBase
	if base.DownstreamInstructions() {
		t.Fatal("zero value reported instructions")
	}
	base.SetDownstreamInstructions(true)
	if !base.DownstreamInstructions() {
		t.Fatal("setter did not record true")
	}
	base.SetDownstreamInstructions(false)
	if base.DownstreamInstructions() {
		t.Fatal("setter did not clear a previous true")
	}
}

func TestAdoptDiscoverResult_RecordsInstructionsBoolean(t *testing.T) {
	const secret = "secret downstream instructions"
	r := newFakeRPCClient("echo", &fakeTransport{})
	adopted, err := r.adoptDiscoverResult(DiscoverResult{
		ResultType:        ResultTypeComplete,
		SupportedVersions: []string{StatelessProtocolVersion},
		Instructions:      secret,
		Capabilities:      Capabilities{Tools: &ToolsCapability{}},
	})
	if err != nil || !adopted {
		t.Fatalf("adopt = %v, %v", adopted, err)
	}
	if !r.DownstreamInstructions() {
		t.Fatal("non-empty instructions were not recorded")
	}
	if strings.Contains(fmt.Sprintf("%+v", r), secret) {
		t.Fatal("discover adoption stored instruction text")
	}

	cleared := newFakeRPCClient("echo", &fakeTransport{})
	cleared.SetDownstreamInstructions(true)
	adopted, err = cleared.adoptDiscoverResult(DiscoverResult{
		ResultType:        ResultTypeComplete,
		SupportedVersions: []string{StatelessProtocolVersion},
		Capabilities:      Capabilities{Tools: &ToolsCapability{}},
	})
	if err != nil || !adopted {
		t.Fatalf("adopt empty = %v, %v", adopted, err)
	}
	if cleared.DownstreamInstructions() {
		t.Fatal("empty instructions left a stale true")
	}
}

func TestInitializeHandshake_RecordsInstructionsBoolean(t *testing.T) {
	const secret = "secret handshake instructions"
	ft := &fakeTransport{
		callFn: func(_ context.Context, method string, _ any, result any) error {
			if method == "server/discover" {
				return &RPCError{Code: -32601, Message: "Unknown method"}
			}
			if r, ok := result.(*InitializeResult); ok {
				r.ProtocolVersion = MCPProtocolVersion
				r.ServerInfo = ServerInfo{Name: "legacy", Version: "1.0"}
				r.Instructions = secret
			}
			return nil
		},
		sendFn: func(context.Context, string, any) error { return nil },
	}
	r := newFakeRPCClient("echo", ft)
	if err := r.Initialize(context.Background()); err != nil {
		t.Fatal(err)
	}
	if r.Era() != EraHandshake {
		t.Fatalf("era = %q", r.Era())
	}
	if !r.DownstreamInstructions() {
		t.Fatal("handshake adoption did not record instructions")
	}
	if strings.Contains(fmt.Sprintf("%+v", r), secret) {
		t.Fatal("handshake adoption stored instruction text")
	}

	empty := &fakeTransport{
		callFn: func(_ context.Context, method string, _ any, result any) error {
			if method == "server/discover" {
				return &RPCError{Code: -32601, Message: "Unknown method"}
			}
			if got, ok := result.(*InitializeResult); ok {
				got.ProtocolVersion = MCPProtocolVersion
				got.ServerInfo = ServerInfo{Name: "legacy"}
			}
			return nil
		},
		sendFn: func(context.Context, string, any) error { return nil },
	}
	again := newFakeRPCClient("echo", empty)
	again.SetDownstreamInstructions(true)
	if err := again.Initialize(context.Background()); err != nil {
		t.Fatal(err)
	}
	if again.DownstreamInstructions() {
		t.Fatal("empty handshake instructions left a stale true")
	}
}

func TestExecutionClient_ForwardsInstructions(t *testing.T) {
	inner := newFakeRPCClient("echo", &fakeTransport{})
	inner.SetDownstreamInstructions(true)
	wrapped := &executionClient{AgentClient: inner}
	if !wrapped.DownstreamInstructions() {
		t.Fatal("wrapper dropped a true instructions flag")
	}
	inner.SetDownstreamInstructions(false)
	if wrapped.DownstreamInstructions() {
		t.Fatal("wrapper kept a stale true")
	}

	if (&executionClient{}).DownstreamInstructions() {
		t.Fatal("nil inner reported instructions")
	}
	ctrl := gomock.NewController(t)
	if (&executionClient{AgentClient: NewMockAgentClient(ctrl)}).DownstreamInstructions() {
		t.Fatal("client without the method reported instructions")
	}
}
