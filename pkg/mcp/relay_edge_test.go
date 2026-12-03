package mcp

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"testing"
)

// inputRequiredDownstream is the downstream answer used by the
// prompts/get and resources/read capability-guard tests.
const inputRequiredDownstream = `{"resultType":"input_required","inputRequests":{"q":{"method":"elicitation/create","params":{}}},"requestState":"s"}`

func TestClassifyRelay_CapturesInputRequests(t *testing.T) {
	raw := json.RawMessage(inputRequiredDownstream)
	wantRequests := []byte(`{"q":{"method":"elicitation/create","params":{}}}`)
	// resultType alone selects input_required. A handshake-era
	// downstream is not expected to emit it, but the capture has no
	// era condition. The stateless guard keys on that flag.
	for _, era := range []ProtocolEra{EraStateless, EraHandshake} {
		got := classifyRelay(raw, string(era))
		if !got.inputRequired || !got.passThrough {
			t.Fatalf("%s: input_required classification = inputRequired %v passThrough %v", era, got.inputRequired, got.passThrough)
		}
		if !bytes.Equal(got.raw, raw) {
			t.Fatalf("%s: raw = %s, want %s", era, got.raw, raw)
		}
		if !bytes.Equal(got.inputRequests, wantRequests) {
			t.Fatalf("%s: inputRequests = %s, want %s", era, got.inputRequests, wantRequests)
		}
	}

	// A non-input_required result must not capture inputRequests, and
	// embedding StatelessResultFields must still decode resultType so a
	// handshake-era complete result stays a pass-through.
	complete := json.RawMessage(`{"resultType":"complete","ttlMs":5,"cacheScope":"public","inputRequests":{"q":{"method":"elicitation/create","params":{}}}}`)
	got := classifyRelay(complete, string(EraHandshake))
	if got.inputRequired || len(got.inputRequests) != 0 || !got.passThrough {
		t.Fatalf("complete result = inputRequired %v passThrough %v requests %s", got.inputRequired, got.passThrough, got.inputRequests)
	}

	legacy := json.RawMessage(`{"contents":[{"uri":"file:///guide.md","text":"hi"}]}`)
	got = classifyRelay(legacy, string(EraHandshake))
	if got.inputRequired || len(got.inputRequests) != 0 || got.passThrough {
		t.Fatalf("legacy result = inputRequired %v passThrough %v requests %s", got.inputRequired, got.passThrough, got.inputRequests)
	}
	if got.fields.ResultType != ResultTypeComplete {
		t.Fatalf("legacy resultType = %q, want %q", got.fields.ResultType, ResultTypeComplete)
	}
}

// statelessBodyWithCapabilities is statelessBody with a caller-chosen
// clientCapabilities object. statelessBody hard-codes an empty object;
// this helper does not change that signature.
func statelessBodyWithCapabilities(t *testing.T, id any, method string, params, capabilities map[string]any) []byte {
	t.Helper()
	if params == nil {
		params = map[string]any{}
	}
	if capabilities == nil {
		capabilities = map[string]any{}
	}
	params["_meta"] = map[string]any{
		metaKeyProtocolVersion:    StatelessProtocolVersion,
		metaKeyClientInfo:         map[string]any{"name": "Example Client", "version": "1.0.0"},
		metaKeyClientCapabilities: capabilities,
	}
	body, err := json.Marshal(map[string]any{
		"jsonrpc": "2.0",
		"id":      id,
		"method":  method,
		"params":  params,
	})
	if err != nil {
		t.Fatal(err)
	}
	return body
}

func newInputRequiredRelayServer(t *testing.T, era ProtocolEra) *StreamableHTTPServer {
	t.Helper()
	ft := &fakeTransport{
		callFn: func(_ context.Context, method string, _ any, result any) error {
			raw, ok := result.(*json.RawMessage)
			if !ok {
				return fmt.Errorf("result type %T", result)
			}
			switch method {
			case "prompts/get", "resources/read":
				*raw = json.RawMessage(inputRequiredDownstream)
				return nil
			default:
				return fmt.Errorf("unexpected method %s", method)
			}
		},
	}
	client := newFakeRPCClient("docs", ft)
	client.SetEra(era)
	client.SetDownstreamCapabilities(Capabilities{
		Prompts:   &PromptsCapability{},
		Resources: &ResourcesCapability{},
	})
	g := NewGateway()
	g.Router().AddClient(client)
	if collisions := g.Router().ReplaceServerURIs("docs", []string{"file:///guide.md"}); len(collisions) != 0 {
		t.Fatalf("uri collisions: %+v", collisions)
	}
	return NewStreamableHTTPServer(g, nil)
}

func TestStateless_InputRequiredCapabilityGuard(t *testing.T) {
	elicitation := map[string]any{"elicitation": map[string]any{}}
	tests := []struct {
		name         string
		method       string
		params       map[string]any
		capabilities map[string]any
		noun         string
		era          ProtocolEra
		refuse       bool
	}{
		{
			name:   "prompts/get undeclared",
			method: "prompts/get",
			params: map[string]any{"name": "docs__ask"},
			noun:   "prompt",
			era:    EraStateless,
			refuse: true,
		},
		{
			name:         "prompts/get declared",
			method:       "prompts/get",
			params:       map[string]any{"name": "docs__ask"},
			capabilities: elicitation,
			era:          EraStateless,
		},
		{
			name:   "resources/read undeclared",
			method: "resources/read",
			params: map[string]any{"uri": "file:///guide.md"},
			noun:   "resource",
			era:    EraStateless,
			refuse: true,
		},
		{
			name:         "resources/read declared",
			method:       "resources/read",
			params:       map[string]any{"uri": "file:///guide.md"},
			capabilities: elicitation,
			era:          EraStateless,
		},
		// A handshake-era downstream answering input_required is still
		// refused. The guard keys on outcome.inputRequired, not era.
		{
			name:   "prompts/get undeclared handshake downstream",
			method: "prompts/get",
			params: map[string]any{"name": "docs__ask"},
			noun:   "prompt",
			era:    EraHandshake,
			refuse: true,
		},
		{
			name:   "resources/read undeclared handshake downstream",
			method: "resources/read",
			params: map[string]any{"uri": "file:///guide.md"},
			noun:   "resource",
			era:    EraHandshake,
			refuse: true,
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			srv := newInputRequiredRelayServer(t, tc.era)
			body := statelessBodyWithCapabilities(t, 1, tc.method, tc.params, tc.capabilities)
			w, resp := doStateless(t, srv, statelessRequest(t, body))
			if tc.refuse {
				if w.Code != http.StatusBadRequest {
					t.Fatalf("status = %d, want 400; error = %+v", w.Code, resp.Error)
				}
				if resp.Error == nil || resp.Error.Code != ErrCodeMissingRequiredClientCapability {
					t.Fatalf("error = %+v, want %d", resp.Error, ErrCodeMissingRequiredClientCapability)
				}
				want := fmt.Sprintf("%s requires the %q client capability, which the request did not declare", tc.noun, "elicitation")
				if resp.Error.Message != want {
					t.Fatalf("message = %q, want %q", resp.Error.Message, want)
				}
				if len(resp.Result) != 0 {
					t.Fatalf("refusal returned a result: %s", resp.Result)
				}
				return
			}
			if w.Code != http.StatusOK || resp.Error != nil {
				t.Fatalf("status = %d, error = %+v", w.Code, resp.Error)
			}
			if !bytes.Equal(resp.Result, []byte(inputRequiredDownstream)) {
				t.Fatalf("result = %s, want %s", resp.Result, inputRequiredDownstream)
			}
			var fields StatelessResultFields
			if err := json.Unmarshal(resp.Result, &fields); err != nil {
				t.Fatal(err)
			}
			if fields.ResultType != ResultTypeInputRequired {
				t.Fatalf("resultType = %q, want %q", fields.ResultType, ResultTypeInputRequired)
			}
		})
	}
}

// TestStateless_ToolsCallMissingCapabilityMessage pins the tools/call
// refusal that prompts/get and resources/read now share. The call site
// in handleStatelessToolsCall is unchanged.
func TestStateless_ToolsCallMissingCapabilityMessage(t *testing.T) {
	ft := &fakeTransport{
		callFn: func(_ context.Context, method string, _ any, result any) error {
			if method != "tools/call" {
				return fmt.Errorf("unexpected method %s", method)
			}
			out, ok := result.(*ToolCallResult)
			if !ok {
				return fmt.Errorf("result type %T", result)
			}
			out.ResultType = ResultTypeInputRequired
			out.InputRequests = json.RawMessage(`{"q":{"method":"elicitation/create","params":{}}}`)
			out.RequestState = "s"
			return nil
		},
	}
	client := newFakeRPCClient("docs", ft)
	client.SetEra(EraStateless)
	client.SetTools([]Tool{{Name: "ask"}})
	g := NewGateway()
	g.Router().AddClient(client)
	g.Router().RefreshTools()
	srv := NewStreamableHTTPServer(g, nil)

	t.Run("undeclared", func(t *testing.T) {
		body := statelessBodyWithCapabilities(t, 1, "tools/call", map[string]any{
			"name":      "docs__ask",
			"arguments": map[string]any{},
		}, map[string]any{})
		w, resp := doStateless(t, srv, statelessRequest(t, body))
		if w.Code != http.StatusBadRequest {
			t.Fatalf("status = %d, want 400; error = %+v", w.Code, resp.Error)
		}
		if resp.Error == nil || resp.Error.Code != ErrCodeMissingRequiredClientCapability {
			t.Fatalf("error = %+v, want %d", resp.Error, ErrCodeMissingRequiredClientCapability)
		}
		const want = `tool requires the "elicitation" client capability, which the request did not declare`
		if resp.Error.Message != want {
			t.Fatalf("message = %q, want %q", resp.Error.Message, want)
		}
	})

	t.Run("declared", func(t *testing.T) {
		body := statelessBodyWithCapabilities(t, 1, "tools/call", map[string]any{
			"name":      "docs__ask",
			"arguments": map[string]any{},
		}, map[string]any{"elicitation": map[string]any{}})
		w, resp := doStateless(t, srv, statelessRequest(t, body))
		if w.Code != http.StatusOK || resp.Error != nil {
			t.Fatalf("declared capability: status = %d, error = %+v", w.Code, resp.Error)
		}
		var result ToolCallResult
		if err := json.Unmarshal(resp.Result, &result); err != nil {
			t.Fatal(err)
		}
		if result.ResultType != ResultTypeInputRequired {
			t.Fatalf("resultType = %q, want %q", result.ResultType, ResultTypeInputRequired)
		}
	})
}
