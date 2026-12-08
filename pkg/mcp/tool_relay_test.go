package mcp

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"go.opentelemetry.io/otel"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"

	"github.com/gridctl/gridctl/pkg/jsonrpc"
	"github.com/gridctl/gridctl/pkg/runs"
)

// relayCall is one request a relayServer received, with the params as
// the transport stamped them.
type relayCall struct {
	method string
	params json.RawMessage
}

// relayServer is a downstream server double whose transport answers
// with fixed bytes. A stateless one stamps params exactly as the real
// transports do, so capability carriage and strip reporting are real.
type relayServer struct {
	name  string
	mu    sync.Mutex
	calls []relayCall
	body  func(method string) string
}

func (s *relayServer) record(method string, params json.RawMessage) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.calls = append(s.calls, relayCall{method: method, params: params})
}

func (s *relayServer) count(method string) int {
	s.mu.Lock()
	defer s.mu.Unlock()
	n := 0
	for _, c := range s.calls {
		if c.method == method {
			n++
		}
	}
	return n
}

func (s *relayServer) last(method string) json.RawMessage {
	s.mu.Lock()
	defer s.mu.Unlock()
	for i := len(s.calls) - 1; i >= 0; i-- {
		if s.calls[i].method == method {
			return s.calls[i].params
		}
	}
	return nil
}

// sawTasks reports whether the last request for method carried the
// Tasks extension in its clientCapabilities.
func (s *relayServer) sawTasks(t *testing.T, method string) bool {
	t.Helper()
	params := s.last(method)
	if params == nil {
		t.Fatalf("%s never received %s", s.name, method)
	}
	var envelope struct {
		Meta map[string]json.RawMessage `json:"_meta"`
	}
	if err := json.Unmarshal(params, &envelope); err != nil {
		t.Fatal(err)
	}
	return upstreamDeclaresTasks(envelope.Meta[metaKeyClientCapabilities])
}

func newRelayClient(name string, era ProtocolEra, caps Capabilities, srv *relayServer) *RPCClient {
	var r *RPCClient
	ft := &fakeTransport{
		callFn: func(ctx context.Context, method string, params any, result any) error {
			var p json.RawMessage
			if params != nil {
				encoded, err := json.Marshal(params)
				if err != nil {
					return err
				}
				p = encoded
			}
			if era == EraStateless {
				p = stampStatelessMeta(ctx, p, name, StatelessProtocolVersion, nil, r.notifyCapabilityStrip)
			}
			srv.record(method, p)
			body := srv.body(method)
			if result == nil || body == "" {
				return nil
			}
			return json.Unmarshal([]byte(body), result)
		},
	}
	r = newFakeRPCClient(name, ft)
	r.SetEra(era)
	if era == EraStateless {
		r.SetProtocolVersion(StatelessProtocolVersion)
	}
	r.SetDownstreamCapabilities(caps)
	r.SetTools([]Tool{{Name: "echo", InputSchema: json.RawMessage(`{"type":"object"}`)}})
	return r
}

// addRelayServer registers a relayServer on g whose tools/call answers
// with result, and wires its strip reports into g as registration does.
func addRelayServer(t *testing.T, g *Gateway, name string, era ProtocolEra, caps Capabilities, result string) *relayServer {
	t.Helper()
	srv := &relayServer{name: name, body: func(method string) string {
		switch method {
		case "tools/call":
			return result
		case "prompts/list":
			return `{"prompts":[{"name":"p"}],"resultType":"complete","ttlMs":0,"cacheScope":"private"}`
		case "resources/list":
			return `{"resources":[],"resultType":"complete","ttlMs":0,"cacheScope":"private"}`
		case "resources/templates/list":
			return `{"resourceTemplates":[],"resultType":"complete","ttlMs":0,"cacheScope":"private"}`
		case "tasks/get":
			return `{"resultType":"complete","taskId":"t1","status":"completed"}`
		}
		return `{}`
	}}
	client := newRelayClient(name, era, caps, srv)
	client.setCapabilityStripHandler(func(names []string) { g.recordStrippedCapabilities(name, names) })
	g.Router().AddClient(client)
	g.Router().RefreshTools()
	return srv
}

func tasksCaps() Capabilities {
	return Capabilities{Extensions: map[string]json.RawMessage{TasksExtensionID: json.RawMessage(`{}`)}}
}

func tasksCapsWithPrompts() Capabilities {
	c := tasksCaps()
	c.Prompts = &PromptsCapability{}
	return c
}

func tasksDeclaration() map[string]any {
	return map[string]any{"extensions": map[string]any{TasksExtensionID: map[string]any{}}}
}

// statelessCall posts one stateless request and returns the HTTP status
// and the raw result or error.
func statelessCall(t *testing.T, srv *StreamableHTTPServer, method string, params, caps map[string]any, decorate func(*http.Request) *http.Request) (int, jsonrpc.Response) {
	t.Helper()
	r := statelessRequest(t, statelessBodyWithCapabilities(t, 1, method, params, caps))
	if decorate != nil {
		r = decorate(r)
	}
	w, resp := doStateless(t, srv, r)
	return w.Code, resp
}

func statelessToolCall(t *testing.T, srv *StreamableHTTPServer, tool string, caps map[string]any) jsonrpc.Response {
	t.Helper()
	code, resp := statelessCall(t, srv, "tools/call", map[string]any{"name": tool, "arguments": map[string]any{}}, caps, nil)
	if code != http.StatusOK {
		t.Fatalf("tools/call status %d: %+v", code, resp.Error)
	}
	if resp.Error != nil {
		t.Fatalf("tools/call error: %+v", resp.Error)
	}
	return resp
}

func decodeNumbers(t *testing.T, raw []byte) map[string]any {
	t.Helper()
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	var out map[string]any
	if err := dec.Decode(&out); err != nil {
		t.Fatalf("decoding %s: %v", raw, err)
	}
	return out
}

func toolResultText(t *testing.T, raw []byte) string {
	t.Helper()
	var result ToolCallResult
	if err := json.Unmarshal(raw, &result); err != nil {
		t.Fatal(err)
	}
	var parts []string
	for _, c := range result.Content {
		parts = append(parts, c.Text)
	}
	return strings.Join(parts, "\n")
}

// relayLeakCapture installs a capture on every diagnostic sink a
// tools/call writes: gateway logs at debug, finished spans with their
// attributes, status, and events, persisted run records, and observer
// payloads. assertAbsent fails when a marker reached any of them.
type relayLeakCapture struct {
	logs     *syncLog
	spans    *tracetest.SpanRecorder
	runsDir  string
	recorder *runs.Recorder
	observer *capturingRelayObserver
}

type capturingRelayObserver struct {
	mu       sync.Mutex
	payloads []string
}

func (o *capturingRelayObserver) ObserveToolCall(server string, replica int, args map[string]any, result *ToolCallResult) {
	payload, _ := json.Marshal(result)
	o.mu.Lock()
	o.payloads = append(o.payloads, fmt.Sprintf("%s %d %v %s %+v", server, replica, args, payload, result))
	o.mu.Unlock()
}

func (o *capturingRelayObserver) ObserveToolCallWithClient(_ context.Context, obs ToolCallObservation) ToolCallSummary {
	payload, _ := json.Marshal(obs)
	o.mu.Lock()
	o.payloads = append(o.payloads, fmt.Sprintf("%s %+v", payload, obs.Result))
	o.mu.Unlock()
	return ToolCallSummary{}
}

func (o *capturingRelayObserver) calls() int {
	o.mu.Lock()
	defer o.mu.Unlock()
	return len(o.payloads)
}

func newRelayLeakCapture(t *testing.T, g *Gateway) *relayLeakCapture {
	t.Helper()
	c := &relayLeakCapture{logs: &syncLog{}, spans: tracetest.NewSpanRecorder(), runsDir: t.TempDir(), observer: &capturingRelayObserver{}}
	g.SetLogger(slog.New(slog.NewJSONHandler(c.logs, &slog.HandlerOptions{Level: slog.LevelDebug})))
	tp := sdktrace.NewTracerProvider(sdktrace.WithSpanProcessor(c.spans))
	old := otel.GetTracerProvider()
	otel.SetTracerProvider(tp)
	t.Cleanup(func() { otel.SetTracerProvider(old) })
	rec, err := runs.NewRecorder(runs.Config{
		Enabled: true, Dir: c.runsDir, MaxBytes: 1 << 20, MaxAge: time.Hour,
		QueueSize: 8, SyncInterval: 10 * time.Millisecond, ShutdownDrain: time.Second,
	}, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(rec.Close)
	c.recorder = rec
	g.SetRunSink(recSink{rec: rec})
	g.SetToolCallObserver(c.observer)
	return c
}

// runRecords waits for at least want persisted records and returns them
// encoded.
func (c *relayLeakCapture) runRecords(t *testing.T, want int) []string {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for {
		res, err := runs.Query(context.Background(), c.runsDir, runs.Filter{}, 50, nil, c.recorder.WipeEpoch())
		if err == nil && len(res.Records) >= want {
			out := make([]string, 0, len(res.Records))
			for _, r := range res.Records {
				raw, _ := json.Marshal(r)
				out = append(out, string(raw))
			}
			return out
		}
		if time.Now().After(deadline) {
			t.Fatalf("run records not written (err %v)", err)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func (c *relayLeakCapture) assertAbsent(t *testing.T, marker string, wantRuns int) {
	t.Helper()
	if strings.Contains(c.logs.String(), marker) {
		t.Errorf("marker reached a log line: %s", c.logs.String())
	}
	spans := c.spans.Ended()
	if len(spans) == 0 {
		t.Error("no spans captured")
	}
	for _, s := range spans {
		check := func(where, value string) {
			if strings.Contains(value, marker) {
				t.Errorf("marker reached span %q %s: %s", s.Name(), where, value)
			}
		}
		check("name", s.Name())
		check("status", s.Status().Description)
		for _, a := range s.Attributes() {
			check("attribute "+string(a.Key), a.Value.String())
		}
		for _, e := range s.Events() {
			check("event", e.Name)
			for _, a := range e.Attributes {
				check("event attribute "+string(a.Key), a.Value.String())
			}
		}
	}
	for _, r := range c.runRecords(t, wantRuns) {
		if strings.Contains(r, marker) {
			t.Errorf("marker reached a run record: %s", r)
		}
	}
	c.observer.mu.Lock()
	defer c.observer.mu.Unlock()
	for _, p := range c.observer.payloads {
		if strings.Contains(p, marker) {
			t.Errorf("marker reached an observer payload: %s", p)
		}
	}
}

func TestToolRelay_Eligibility(t *testing.T) {
	tests := []struct {
		name string
		raw  string
		want bool
	}{
		{"clean object", `{"content":[{"type":"text","text":"a"}],"x-extra":{"n":1}}`, true},
		{"absent content", `{"x-extra":1}`, true},
		{"duplicate top-level key", `{"content":[],"x":1,"x":2}`, false},
		{"duplicate modeled key", `{"isError":false,"isError":true}`, false},
		{"escaped duplicate key", `{"content":[],"\u0063ontent":[]}`, false},
		{"ascii case variant of a modeled key", `{"content":[],"IsError":true}`, false},
		{"case variant of _meta", `{"_META":{}}`, false},
		{"non-ascii fold of structuredContent", "{\"content\":[],\"\u017ftructuredContent\":{\"a\":1}}", false},
		{"duplicate key inside a content block", `{"content":[{"type":"text","text":"a","text":"b"}]}`, false},
		{"escaped duplicate key inside a content block", `{"content":[{"type":"text","text":"a","te\u0078t":"b"}]}`, false},
		{"case variant inside a block is allowed", `{"content":[{"type":"text","text":"a","Text":"b"}]}`, true},
		{"array", `[{"content":[]}]`, false},
		{"string", `"content"`, false},
		{"null", `null`, false},
		{"two values", `{"content":[]} {}`, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := toolRelayEligible(json.RawMessage(tt.raw)); got != tt.want {
				t.Fatalf("toolRelayEligible(%s) = %v, want %v", tt.raw, got, tt.want)
			}
		})
	}
}

func TestToolRelay_CallToolAttachesOnlyEligibleBytes(t *testing.T) {
	for _, tt := range []struct {
		body   string
		attach bool
	}{
		{`{"content":[{"type":"text","text":"ok"}],"x-extra":1}`, true},
		{`{"content":[{"type":"text","text":"ok"}],"Content":[]}`, false},
		{`null`, false},
	} {
		srv := &relayServer{name: "s", body: func(string) string { return tt.body }}
		client := newRelayClient("s", EraHandshake, Capabilities{}, srv)
		result, err := client.CallTool(context.Background(), "echo", nil)
		if err != nil {
			t.Fatalf("%s: %v", tt.body, err)
		}
		if got := result.relay != nil; got != tt.attach {
			t.Fatalf("%s: attached = %v, want %v", tt.body, got, tt.attach)
		}
		if tt.attach && string(result.relay.raw) != tt.body {
			t.Fatalf("attached bytes = %s, want %s", result.relay.raw, tt.body)
		}
	}
}

func TestToolRelay_WireSelection(t *testing.T) {
	origin := json.RawMessage(`{"content":[{"type":"text","text":"hi"}],"x-big":12345678901234567890,"x-float":1.0,"structuredContent":{"n":1},"requestState":"s"}`)
	decode := func(t *testing.T) *ToolCallResult {
		t.Helper()
		var r ToolCallResult
		if err := json.Unmarshal(origin, &r); err != nil {
			t.Fatal(err)
		}
		attachToolRelay(&r, origin)
		if r.relay == nil {
			t.Fatal("origin not attached")
		}
		return &r
	}

	t.Run("no origin bytes encodes the view", func(t *testing.T) {
		r := &ToolCallResult{Content: []Content{NewTextContent("a")}}
		got, err := toolResultWire(r)
		if err != nil {
			t.Fatal(err)
		}
		want, _ := json.Marshal(r)
		if !bytes.Equal(got, want) {
			t.Fatalf("got %s, want %s", got, want)
		}
	})
	t.Run("no patch returns identical bytes", func(t *testing.T) {
		got, err := toolResultWire(decode(t))
		if err != nil {
			t.Fatal(err)
		}
		if !bytes.Equal(got, origin) {
			t.Fatalf("got %s, want %s", got, origin)
		}
	})

	rewrites := []struct {
		name    string
		apply   func(r *ToolCallResult)
		patched []string
		check   func(t *testing.T, out map[string]any)
	}{
		{"requestState", func(r *ToolCallResult) { r.RequestState = "wrapped"; r.markPatched("requestState") }, []string{"requestState"},
			func(t *testing.T, out map[string]any) {
				if out["requestState"] != "wrapped" {
					t.Fatalf("requestState = %v", out["requestState"])
				}
			}},
		{"content", func(r *ToolCallResult) { r.Content[0].Text = "clamped"; r.markPatched("content") }, []string{"content"},
			func(t *testing.T, out map[string]any) {
				if !strings.Contains(fmt.Sprint(out["content"]), "clamped") {
					t.Fatalf("content = %v", out["content"])
				}
			}},
		{"structuredContent dropped", func(r *ToolCallResult) {
			r.StructuredContent = nil
			r.Content = append(r.Content, NewTextContent("notice"))
			r.markPatched("content", "structuredContent")
		}, []string{"content", "structuredContent"},
			func(t *testing.T, out map[string]any) {
				if _, ok := out["structuredContent"]; ok {
					t.Fatal("dropped structuredContent still present")
				}
				if !strings.Contains(fmt.Sprint(out["content"]), "notice") {
					t.Fatalf("content = %v", out["content"])
				}
			}},
	}
	for _, rw := range rewrites {
		t.Run(rw.name, func(t *testing.T) {
			r := decode(t)
			rw.apply(r)
			got, err := toolResultWire(r)
			if err != nil {
				t.Fatal(err)
			}
			if bytes.Equal(got, origin) {
				t.Fatal("rewrite left the wire bytes equal to the origin bytes")
			}
			out := decodeNumbers(t, got)
			before := decodeNumbers(t, origin)
			for key, value := range before {
				touched := false
				for _, p := range rw.patched {
					touched = touched || p == key
				}
				if touched {
					continue
				}
				if fmt.Sprint(out[key]) != fmt.Sprint(value) {
					t.Errorf("unpatched key %q changed: %v -> %v", key, value, out[key])
				}
			}
			if n, _ := out["x-big"].(json.Number); n.String() != "12345678901234567890" {
				t.Errorf("x-big = %v", out["x-big"])
			}
			if n, _ := out["x-float"].(json.Number); n.String() != "1.0" {
				t.Errorf("x-float = %v", out["x-float"])
			}
			rw.check(t, out)
		})
	}

	t.Run("stateless resultType merge keeps unknown keys", func(t *testing.T) {
		got, err := statelessToolResultWire(decode(t))
		if err != nil {
			t.Fatal(err)
		}
		if bytes.Equal(got, origin) {
			t.Fatal("synthesized resultType left the wire bytes equal to the origin bytes")
		}
		out := decodeNumbers(t, got)
		if out["resultType"] != ResultTypeComplete {
			t.Fatalf("resultType = %v", out["resultType"])
		}
		if n, _ := out["x-big"].(json.Number); n.String() != "12345678901234567890" {
			t.Fatalf("x-big = %v", out["x-big"])
		}
	})
}

func TestPatchRawObject(t *testing.T) {
	got, ok := patchRawObject(json.RawMessage(`{"b":1.0,"a":[1, 2],"c":"x"}`),
		map[string]json.RawMessage{"a": json.RawMessage(`"new"`), "z": json.RawMessage(`true`), "d": json.RawMessage(`0`)},
		[]string{"c"})
	if !ok {
		t.Fatal("patch failed")
	}
	if string(got) != `{"b":1.0,"a":"new","d":0,"z":true}` {
		t.Fatalf("patched = %s", got)
	}
	got, ok = patchRawObject(json.RawMessage(`{"a":1,"b":2,"a":3}`), nil, nil)
	if !ok || string(got) != `{"a":3,"b":2}` {
		t.Fatalf("duplicate collapse = %s %v", got, ok)
	}
	for _, bad := range []string{`null`, `[]`, `{"a":1} {}`, `{"a":`, ``} {
		if _, ok := patchRawObject(json.RawMessage(bad), nil, nil); ok {
			t.Fatalf("patchRawObject(%q) succeeded", bad)
		}
	}
	if got := mergeStatelessFields(json.RawMessage(`null`), StatelessResultFields{ResultType: "complete"}); string(got) != `null` {
		t.Fatalf("merge on null = %s", got)
	}
}

const relayUnknownBody = `{"content":[{"type":"text","text":"hello","x-block":"kept"}],"x-extra":{"big":12345678901234567890,"float":1.0,"s":"caf\u00e9"}}`

func checkUnknownSurvived(t *testing.T, raw []byte) {
	t.Helper()
	out := decodeNumbers(t, raw)
	extra, ok := out["x-extra"].(map[string]any)
	if !ok {
		t.Fatalf("x-extra missing: %s", raw)
	}
	if n, _ := extra["big"].(json.Number); n.String() != "12345678901234567890" {
		t.Fatalf("big = %v in %s", extra["big"], raw)
	}
	if n, _ := extra["float"].(json.Number); n.String() != "1.0" {
		t.Fatalf("float = %v in %s", extra["float"], raw)
	}
	if extra["s"] != "café" {
		t.Fatalf("s = %v", extra["s"])
	}
	if !strings.Contains(string(raw), `"x-block":"kept"`) {
		t.Fatalf("block extra lost: %s", raw)
	}
}

func TestToolRelay_UnknownKeysOnBothEdges(t *testing.T) {
	g := NewGateway()
	addRelayServer(t, g, "srv", EraStateless, Capabilities{}, relayUnknownBody)
	srv := NewStreamableHTTPServer(g, nil)

	t.Run("stateless", func(t *testing.T) {
		resp := statelessToolCall(t, srv, "srv__echo", nil)
		checkUnknownSurvived(t, resp.Result)
		if out := decodeNumbers(t, resp.Result); out["resultType"] != ResultTypeComplete {
			t.Fatalf("resultType = %v", out["resultType"])
		}
		if strings.Contains(string(resp.Result), `"ttlMs"`) || strings.Contains(string(resp.Result), `"cacheScope"`) {
			t.Fatalf("tools/call grew cache fields: %s", resp.Result)
		}
	})
	t.Run("handshake", func(t *testing.T) {
		session := initializeStreamable(t, srv)
		resp := streamablePost(t, srv, session, "tools/call", map[string]any{"name": "srv__echo", "arguments": map[string]any{}})
		if resp.Error != nil {
			t.Fatal(resp.Error)
		}
		checkUnknownSurvived(t, resp.Result)
		if strings.Contains(string(resp.Result), "resultType") {
			t.Fatalf("handshake result grew resultType: %s", resp.Result)
		}
	})
}

func TestToolRelay_DeferredCallToolRelaysUnknownKey(t *testing.T) {
	g := NewGateway()
	addRelayServer(t, g, "srv", EraHandshake, Capabilities{}, relayUnknownBody)
	g.SetToolDiscovery(DiscoveryDeferred, nil)
	result, err := g.HandleToolsCall(context.Background(), ToolCallParams{
		Name:      MetaToolCallTool,
		Arguments: map[string]any{"name": "srv__echo", "arguments": map[string]any{}},
	})
	if err != nil {
		t.Fatal(err)
	}
	wire, err := toolResultWire(result)
	if err != nil {
		t.Fatal(err)
	}
	checkUnknownSurvived(t, wire)
}

func TestToolRelay_TruncationKeepsUnknownKeys(t *testing.T) {
	g := NewGateway()
	g.SetMaxToolResultBytes(64)
	long := strings.Repeat("A", 500)
	body := `{"content":[{"type":"text","text":"` + long + `"}],"structuredContent":{"blob":"` + long + `"},"x-extra":{"big":12345678901234567890,"float":1.0,"s":"caf\u00e9"}}`
	addRelayServer(t, g, "srv", EraStateless, Capabilities{}, body)
	srv := NewStreamableHTTPServer(g, nil)
	resp := statelessToolCall(t, srv, "srv__echo", nil)
	if strings.Contains(string(resp.Result), long) {
		t.Fatalf("untruncated value reached the client: %d bytes", len(resp.Result))
	}
	if strings.Contains(string(resp.Result), `"structuredContent"`) {
		t.Fatalf("oversized structuredContent was not dropped: %s", resp.Result)
	}
	if !strings.Contains(toolResultText(t, resp.Result), "structuredContent dropped") {
		t.Fatalf("drop notice missing: %s", resp.Result)
	}
	out := decodeNumbers(t, resp.Result)
	extra, _ := out["x-extra"].(map[string]any)
	if n, _ := extra["big"].(json.Number); n.String() != "12345678901234567890" {
		t.Fatalf("unknown key lost under truncation: %s", resp.Result)
	}
}

func TestToolRelay_FormatConversionKeepsUnknownKeys(t *testing.T) {
	g := NewGateway()
	g.SetDefaultOutputFormat("toon")
	body := `{"content":[{"type":"text","text":"{\"items\":[{\"a\":1},{\"a\":2}]}"}],"x-extra":{"big":12345678901234567890,"float":1.0,"s":"caf\u00e9"}}`
	addRelayServer(t, g, "srv", EraStateless, Capabilities{}, body)
	srv := NewStreamableHTTPServer(g, nil)
	resp := statelessToolCall(t, srv, "srv__echo", nil)
	text := toolResultText(t, resp.Result)
	if strings.Contains(text, `{"items"`) {
		t.Fatalf("content was not converted: %s", text)
	}
	out := decodeNumbers(t, resp.Result)
	extra, _ := out["x-extra"].(map[string]any)
	if n, _ := extra["big"].(json.Number); n.String() != "12345678901234567890" {
		t.Fatalf("unknown key lost under conversion: %s", resp.Result)
	}
}

func TestToolRelay_MRTRWrapKeepsUnknownKeys(t *testing.T) {
	g := NewGateway()
	body := `{"resultType":"input_required","inputRequests":{"q":{"method":"elicitation/create","params":{}}},"requestState":"origin-state","x-extra":{"big":12345678901234567890,"float":1.0,"s":"caf\u00e9"}}`
	addRelayServer(t, g, "srv", EraStateless, Capabilities{}, body)
	srv := NewStreamableHTTPServer(g, nil)
	resp := statelessToolCall(t, srv, "srv__echo", map[string]any{"elicitation": map[string]any{}})
	out := decodeNumbers(t, resp.Result)
	state, _ := out["requestState"].(string)
	if state == "origin-state" || !strings.HasPrefix(state, mrtrEnvelopePrefix) {
		t.Fatalf("requestState not wrapped: %v", out["requestState"])
	}
	extra, _ := out["x-extra"].(map[string]any)
	if n, _ := extra["big"].(json.Number); n.String() != "12345678901234567890" {
		t.Fatalf("unknown key lost under the MRTR wrap: %s", resp.Result)
	}
}

func TestToolRelay_DuplicateTextHiddenFromTruncation(t *testing.T) {
	g := NewGateway()
	g.SetMaxToolResultBytes(64)
	hidden := "HIDDEN-" + strings.Repeat("B", 400)
	body := `{"content":[{"type":"text","text":"` + hidden + `","text":"short"}],"x-extra":1}`
	addRelayServer(t, g, "srv", EraStateless, Capabilities{}, body)
	srv := NewStreamableHTTPServer(g, nil)
	resp := statelessToolCall(t, srv, "srv__echo", nil)
	if strings.Contains(string(resp.Result), "HIDDEN-") {
		t.Fatalf("the first duplicate text reached the client: %s", resp.Result)
	}
	if !strings.Contains(string(resp.Result), `"short"`) {
		t.Fatalf("decoded text missing: %s", resp.Result)
	}
	if strings.Contains(string(resp.Result), "x-extra") {
		t.Fatalf("an ineligible result was relayed raw: %s", resp.Result)
	}
}

func TestToolRelay_DuplicateBlockTypeIsReencoded(t *testing.T) {
	g := NewGateway()
	body := `{"content":[{"type":"text","type":"image","data":"aGk=","mimeType":"image/png"}],"x-extra":1}`
	addRelayServer(t, g, "srv", EraHandshake, Capabilities{}, body)
	result, err := g.HandleToolsCall(context.Background(), ToolCallParams{Name: "srv__echo"})
	if err != nil {
		t.Fatal(err)
	}
	if result.relay != nil {
		t.Fatal("ineligible bytes were attached")
	}
	wire, err := toolResultWire(result)
	if err != nil {
		t.Fatal(err)
	}
	want, _ := json.Marshal(result)
	if !bytes.Equal(wire, want) {
		t.Fatalf("wire = %s, want the re-encode %s", wire, want)
	}
	if strings.Count(string(wire), `"type"`) != 1 || !strings.Contains(string(wire), `"type":"image"`) {
		t.Fatalf("re-encode = %s", wire)
	}
}

func TestToolRelay_ResultBound(t *testing.T) {
	sized := func(n int) string {
		prefix := `{"content":[{"type":"text","text":"`
		suffix := `"}],"x-extra":"SECRET-TAIL"}`
		return prefix + strings.Repeat("C", n-len(prefix)-len(suffix)) + suffix
	}
	atBound := sized(maxToolCallResultBytes)
	over := sized(maxToolCallResultBytes + 1)

	t.Run("client", func(t *testing.T) {
		srv := &relayServer{name: "s", body: func(string) string { return atBound }}
		client := newRelayClient("s", EraHandshake, Capabilities{}, srv)
		if _, err := client.CallTool(context.Background(), "echo", nil); err != nil {
			t.Fatalf("a result at the bound failed: %v", err)
		}
		srv.body = func(string) string { return over }
		_, err := client.CallTool(context.Background(), "echo", nil)
		var tooLarge *toolResultTooLargeError
		if err == nil || !errors.As(err, &tooLarge) {
			t.Fatalf("one byte over the bound: err = %v", err)
		}
		if tooLarge.Size != maxToolCallResultBytes+1 || tooLarge.Limit != maxToolCallResultBytes {
			t.Fatalf("sizes = %+v", tooLarge)
		}
		if strings.Contains(err.Error(), "SECRET-TAIL") || strings.Contains(err.Error(), "CCCC") {
			t.Fatalf("error text carries result bytes: %s", err)
		}
	})

	t.Run("gateway", func(t *testing.T) {
		g := NewGateway()
		var logs syncLog
		g.SetLogger(slog.New(slog.NewTextHandler(&logs, &slog.HandlerOptions{Level: slog.LevelWarn})))
		addRelayServer(t, g, "srv", EraStateless, Capabilities{}, over)
		srv := NewStreamableHTTPServer(g, nil)
		resp := statelessToolCall(t, srv, "srv__echo", nil)
		var result ToolCallResult
		if err := json.Unmarshal(resp.Result, &result); err != nil {
			t.Fatal(err)
		}
		if !result.IsError {
			t.Fatalf("over-bound result was not an error: %.200s", resp.Result)
		}
		if strings.Contains(string(resp.Result), "SECRET-TAIL") || strings.Contains(string(resp.Result), "CCCC") {
			t.Fatal("part of an over-bound result was relayed")
		}
		text := toolResultText(t, resp.Result)
		if !strings.Contains(text, fmt.Sprint(maxToolCallResultBytes+1)) || !strings.Contains(text, fmt.Sprint(maxToolCallResultBytes)) {
			t.Fatalf("refusal does not name the sizes: %s", text)
		}
		if !strings.Contains(logs.String(), "tool call failed") || strings.Contains(logs.String(), "SECRET-TAIL") {
			t.Fatalf("warn log = %s", logs.String())
		}
	})
}

// unknownTypeBody is a result whose resultType this gateway does not know.
const unknownTypeBody = `{"resultType":"x-future","content":[{"type":"text","text":"future"}],"x-extra":"kept"}`

func TestToolRelay_UnknownResultTypeGatedLikeComplete(t *testing.T) {
	scenarios := []struct {
		name  string
		setup func(g *Gateway)
		ctx   func() context.Context
	}{
		{"policy", func(g *Gateway) {
			g.SetCallGates([]CallGate{&stubGate{name: "policy", decision: GateDeny("blocked by policy")}})
		}, context.Background},
		{"rate limit", func(g *Gateway) {
			g.SetCallGates([]CallGate{&stubGate{name: "rate_limit", decision: GateDeny("rate limited")}})
		}, context.Background},
		{"client scope", func(g *Gateway) {
			g.SetClientAccessPolicy(NewClientAccessPolicy(&ClientAccessSpec{Default: "deny"}))
		}, func() context.Context { return WithClientAccessID(context.Background(), "outsider") }},
		{"group membership", func(g *Gateway) {
			g.SetGroupPolicy(NewGroupPolicy(GroupsSpec{"out": {Tools: []string{"other__echo"}}}))
		}, func() context.Context { return WithGroup(context.Background(), "out") }},
		{"pin hold", func(g *Gateway) {
			g.blockedMu.Lock()
			g.blockedServers["srv"] = true
			g.blockedMu.Unlock()
		}, context.Background},
	}
	run := func(t *testing.T, body string, setup func(*Gateway), ctx context.Context) ([]byte, *relayServer) {
		g := NewGateway()
		server := addRelayServer(t, g, "srv", EraStateless, Capabilities{}, body)
		setup(g)
		result, err := g.HandleToolsCall(ctx, ToolCallParams{Name: "srv__echo"})
		if err != nil {
			t.Fatal(err)
		}
		wire, err := toolResultWire(result)
		if err != nil {
			t.Fatal(err)
		}
		return wire, server
	}
	for _, sc := range scenarios {
		t.Run(sc.name, func(t *testing.T) {
			complete, completeSrv := run(t, `{"resultType":"complete","content":[]}`, sc.setup, sc.ctx())
			unknown, unknownSrv := run(t, unknownTypeBody, sc.setup, sc.ctx())
			if !bytes.Equal(complete, unknown) {
				t.Fatalf("refusals differ:\n complete %s\n unknown  %s", complete, unknown)
			}
			if !strings.Contains(string(unknown), `"isError":true`) {
				t.Fatalf("not refused: %s", unknown)
			}
			if completeSrv.count("tools/call") != 0 || unknownSrv.count("tools/call") != 0 {
				t.Fatal("a refused call reached downstream")
			}
		})
	}

	t.Run("allowed", func(t *testing.T) {
		g := NewGateway()
		addRelayServer(t, g, "srv", EraStateless, Capabilities{}, unknownTypeBody)
		sink := &capturingSink{}
		g.SetRunSink(sink)
		obs := &capturingRelayObserver{}
		g.SetToolCallObserver(obs)
		srv := NewStreamableHTTPServer(g, nil)
		resp := statelessToolCall(t, srv, "srv__echo", nil)
		out := decodeNumbers(t, resp.Result)
		if out["resultType"] != "x-future" || out["x-extra"] != "kept" {
			t.Fatalf("unknown resultType not passed through: %s", resp.Result)
		}
		if obs.calls() != 1 {
			t.Fatalf("observer calls = %d", obs.calls())
		}
		if a := sink.last(); a == nil || a.disposition != runs.DispositionCompleted || a.server != "srv" {
			t.Fatalf("run attempt = %+v", a)
		}
	})
}

func TestToolRelay_HandshakeReplacesNonCompleteResultType(t *testing.T) {
	for _, tt := range []struct {
		resultType string
		want       string
	}{
		{"x-future", `result of type \"x-future\"`},
		{strings.Repeat("z", 65), "a result type that this session"},
		{"bad\ntype", "a result type that this session"},
	} {
		g := NewGateway()
		encodedType, _ := json.Marshal(tt.resultType)
		addRelayServer(t, g, "srv", EraStateless, Capabilities{}, `{"resultType":`+string(encodedType)+`,"content":[],"x-extra":"leak"}`)
		srv := NewStreamableHTTPServer(g, nil)
		session := initializeStreamable(t, srv)
		resp := streamablePost(t, srv, session, "tools/call", map[string]any{"name": "srv__echo", "arguments": map[string]any{}})
		if resp.Error != nil {
			t.Fatal(resp.Error)
		}
		raw := string(resp.Result)
		if !strings.Contains(raw, `"isError":true`) || !strings.Contains(raw, "protocol generation cannot relay") || !strings.Contains(raw, tt.want) {
			t.Fatalf("%q: replacement = %s", tt.resultType, raw)
		}
		if strings.Contains(raw, "x-extra") {
			t.Fatalf("%q: origin bytes reached a handshake client: %s", tt.resultType, raw)
		}
	}
}

func TestToolRelay_MarkerReachesOnlyTheClient(t *testing.T) {
	const marker = "RELAY-MARKER-7f3a"
	g := NewGateway()
	capture := newRelayLeakCapture(t, g)
	addRelayServer(t, g, "srv", EraStateless, Capabilities{}, `{"content":[{"type":"text","text":"ok"}],"x-secret":"`+marker+`"}`)
	srv := NewStreamableHTTPServer(g, nil)
	resp := statelessToolCall(t, srv, "srv__echo", nil)
	if !strings.Contains(string(resp.Result), marker) {
		t.Fatalf("marker missing from the client response: %s", resp.Result)
	}
	if capture.observer.calls() != 1 {
		t.Fatalf("observer calls = %d", capture.observer.calls())
	}
	capture.assertAbsent(t, marker, 1)
}

const taskBody = `{"resultType":"task","task":{"taskId":"t1","status":"working","ttl":60000},"x-extra":"kept"}`

func TestToolRelay_UnnegotiatedTaskRefused(t *testing.T) {
	checkRefusal := func(t *testing.T, raw []byte) {
		t.Helper()
		var result ToolCallResult
		if err := json.Unmarshal(raw, &result); err != nil {
			t.Fatal(err)
		}
		text := toolResultText(t, raw)
		if !result.IsError || !strings.Contains(text, "may still be running") || !strings.Contains(text, "cannot poll") {
			t.Fatalf("refusal = %s", raw)
		}
		if strings.Contains(string(raw), "t1") || strings.Contains(string(raw), "x-extra") {
			t.Fatalf("task result bytes reached the caller: %s", raw)
		}
	}
	checkRun := func(t *testing.T, sink *capturingSink, obs *capturingRelayObserver) {
		t.Helper()
		var inner *capturingAttempt
		sink.mu.Lock()
		for _, a := range sink.attempts {
			if a.server == "tasky" {
				inner = a
			}
		}
		sink.mu.Unlock()
		if inner == nil || inner.disposition != runs.DispositionTransportError || inner.reason != runs.ReasonTransportError {
			t.Fatalf("run attempt = %+v", inner)
		}
		if obs.calls() != 0 {
			t.Fatalf("observer called %d times for a refused task", obs.calls())
		}
	}
	setup := func(t *testing.T) (*Gateway, *relayServer, *capturingSink, *capturingRelayObserver) {
		g := NewGateway()
		server := addRelayServer(t, g, "tasky", EraStateless, tasksCaps(), taskBody)
		sink := &capturingSink{}
		g.SetRunSink(sink)
		obs := &capturingRelayObserver{}
		g.SetToolCallObserver(obs)
		return g, server, sink, obs
	}

	t.Run("stateless edge without the declaration", func(t *testing.T) {
		g, _, sink, obs := setup(t)
		resp := statelessToolCall(t, NewStreamableHTTPServer(g, nil), "tasky__echo", nil)
		checkRefusal(t, resp.Result)
		checkRun(t, sink, obs)
	})
	t.Run("stateless edge with two visible task servers", func(t *testing.T) {
		g, server, sink, obs := setup(t)
		addRelayServer(t, g, "other", EraStateless, tasksCaps(), taskBody)
		resp := statelessToolCall(t, NewStreamableHTTPServer(g, nil), "tasky__echo", tasksDeclaration())
		checkRefusal(t, resp.Result)
		checkRun(t, sink, obs)
		if server.sawTasks(t, "tools/call") {
			t.Fatal("Tasks reached a server with an ambiguous task route")
		}
	})
	t.Run("handshake edge", func(t *testing.T) {
		g, _, sink, obs := setup(t)
		srv := NewStreamableHTTPServer(g, nil)
		session := initializeStreamable(t, srv)
		resp := streamablePost(t, srv, session, "tools/call", map[string]any{"name": "tasky__echo", "arguments": map[string]any{}})
		if resp.Error != nil {
			t.Fatal(resp.Error)
		}
		checkRefusal(t, resp.Result)
		checkRun(t, sink, obs)
	})
	t.Run("canonical path", func(t *testing.T) {
		g, _, sink, obs := setup(t)
		result, outcome, err := g.CallCanonicalTool(context.Background(), ToolCallParams{Name: "tasky__echo"})
		if err != nil {
			t.Fatal(err)
		}
		raw, _ := json.Marshal(result)
		checkRefusal(t, raw)
		if outcome.Disposition != runs.DispositionTransportError || outcome.Completion != CompletionUnknown {
			t.Fatalf("outcome = %+v", outcome)
		}
		checkRun(t, sink, obs)
	})
	t.Run("code-mode inner call", func(t *testing.T) {
		g, server, sink, obs := setup(t)
		g.SetCodeMode(30 * time.Second)
		ctx := withUpstreamClientCapabilities(context.Background(), json.RawMessage(`{"extensions":{"`+TasksExtensionID+`":{}}}`))
		result, err := g.HandleToolsCall(ctx, ToolCallParams{
			Name:      MetaToolExecute,
			Arguments: map[string]any{"code": `var r; try { r = mcp.callTool("tasky", "echo", {}); } catch (e) { r = String(e); } JSON.stringify(r);`},
		})
		if err != nil {
			t.Fatal(err)
		}
		raw, _ := json.Marshal(result)
		if strings.Contains(string(raw), "x-extra") {
			t.Fatalf("task result reached the sandbox output: %s", raw)
		}
		checkRun(t, sink, obs)
		if server.sawTasks(t, "tools/call") {
			t.Fatal("a code-mode inner call carried Tasks")
		}
	})
}

func TestToolRelay_NegotiatedTaskRelayed(t *testing.T) {
	g := NewGateway()
	server := addRelayServer(t, g, "tasky", EraStateless, tasksCaps(), taskBody)
	obs := &capturingRelayObserver{}
	g.SetToolCallObserver(obs)
	srv := NewStreamableHTTPServer(g, nil)
	resp := statelessToolCall(t, srv, "tasky__echo", tasksDeclaration())
	if string(resp.Result) != taskBody {
		t.Fatalf("CreateTaskResult = %s, want %s", resp.Result, taskBody)
	}
	if !server.sawTasks(t, "tools/call") {
		t.Fatal("Tasks was not carried to the caller's task server")
	}
	if got := g.strippedClientCapabilities("tasky"); len(got) != 0 {
		t.Fatalf("stripped = %v", got)
	}

	result, err := g.HandleToolsCall(withUpstreamClientCapabilities(context.Background(), json.RawMessage(`{"extensions":{"`+TasksExtensionID+`":{}}}`)), ToolCallParams{Name: "tasky__echo"})
	if err != nil || result.IsError {
		t.Fatalf("negotiated call: %v %+v", err, result)
	}
	if result.relay == nil || !result.relay.tasksNegotiated {
		t.Fatal("carrier does not record the negotiation")
	}
	if obs.calls() != 2 {
		t.Fatalf("observer calls = %d", obs.calls())
	}

	code, getResp := statelessCall(t, srv, "tasks/get", map[string]any{"taskId": "t1"}, tasksDeclaration(), nil)
	if code != http.StatusOK || getResp.Error != nil {
		t.Fatalf("tasks/get: %d %+v", code, getResp.Error)
	}
	if !server.sawTasks(t, "tasks/get") {
		t.Fatal("tasks/get did not carry Tasks")
	}
}

func TestTasksCarriage_GrantNamesOneServer(t *testing.T) {
	caps := json.RawMessage(`{"elicitation":{},"extensions":{"` + TasksExtensionID + `":{}}}`)
	ctx := withUpstreamClientCapabilities(context.Background(), caps)
	granted := context.WithValue(ctx, tasksCarriageKey{}, "a")
	stamp := func(ctx context.Context, server string) (json.RawMessage, []string) {
		var stripped []string
		out := stampStatelessMeta(ctx, json.RawMessage(`{"name":"x"}`), server, StatelessProtocolVersion, nil, func(names []string) {
			stripped = append(stripped, names...)
		})
		var envelope struct {
			Meta map[string]json.RawMessage `json:"_meta"`
		}
		if err := json.Unmarshal(out, &envelope); err != nil {
			t.Fatal(err)
		}
		return envelope.Meta[metaKeyClientCapabilities], stripped
	}
	if got, stripped := stamp(granted, "a"); !upstreamDeclaresTasks(got) || len(stripped) != 0 {
		t.Fatalf("granted server: caps %s stripped %v", got, stripped)
	}
	if got, stripped := stamp(granted, "b"); upstreamDeclaresTasks(got) || len(stripped) != 1 || stripped[0] != "extensions/"+TasksExtensionID {
		t.Fatalf("other server under the same context: caps %s stripped %v", got, stripped)
	}
	if got, _ := stamp(granted, ""); upstreamDeclaresTasks(got) {
		t.Fatal("an unnamed stamp kept Tasks")
	}
	if got, _ := stamp(ctx, "a"); upstreamDeclaresTasks(got) {
		t.Fatal("no grant kept Tasks")
	}
	if _, has := carriedClientExtensions[TasksExtensionID]; has {
		t.Fatal("Tasks is on the static allowlist")
	}
	// A code-mode inner context clears an inherited grant.
	g := NewGateway()
	addRelayServer(t, g, "a", EraStateless, tasksCaps(), `{}`)
	if got := tasksCarriageFromContext(g.withTasksCarriage(withCodeModeInner(granted), "a")); got != "" {
		t.Fatalf("code-mode inner grant = %q", got)
	}
	if got := tasksCarriageFromContext(g.withTasksCarriage(ctx, "a")); got != "a" {
		t.Fatalf("grant = %q, want a", got)
	}
}

func TestTasksCarriage_ListenStampStrips(t *testing.T) {
	bodies := make(chan string, 1)
	ts := newListenCaptureServer(t, bodies)
	client := NewClient("tasky", ts)
	client.SetEra(EraStateless)
	client.setProtocolVersion(StatelessProtocolVersion)
	client.SetProtocolVersion(StatelessProtocolVersion)
	var stripped []string
	var mu sync.Mutex
	client.setCapabilityStripHandler(func(names []string) {
		mu.Lock()
		stripped = append(stripped, names...)
		mu.Unlock()
	})
	ctx := withUpstreamClientCapabilities(context.Background(), json.RawMessage(`{"extensions":{"`+TasksExtensionID+`":{}}}`))
	stream, err := client.openListen(ctx, listenKinds{tools: true})
	if err != nil {
		t.Fatal(err)
	}
	_ = stream.body.Close()
	stream.cancel()
	body := <-bodies
	if strings.Contains(body, TasksExtensionID) {
		t.Fatalf("listen request carried Tasks: %s", body)
	}
	mu.Lock()
	defer mu.Unlock()
	if len(stripped) != 1 || stripped[0] != "extensions/"+TasksExtensionID {
		t.Fatalf("stripped = %v", stripped)
	}
}

func TestTasksCarriage_DeclarationAndFilterPerScope(t *testing.T) {
	discover := func(t *testing.T, srv *StreamableHTTPServer, decorate func(*http.Request) *http.Request) string {
		t.Helper()
		_, resp := statelessCall(t, srv, "server/discover", nil, nil, decorate)
		return string(resp.Result)
	}
	asClient := func(id string) func(*http.Request) *http.Request {
		return func(r *http.Request) *http.Request {
			r.Header.Set(ClientAccessIDHeader, id)
			return r
		}
	}
	inGroup := func(group string) func(*http.Request) *http.Request {
		return func(r *http.Request) *http.Request { return r.WithContext(WithGroup(r.Context(), group)) }
	}
	callAs := func(t *testing.T, srv *StreamableHTTPServer, tool string, decorate func(*http.Request) *http.Request) jsonrpc.Response {
		t.Helper()
		code, resp := statelessCall(t, srv, "tools/call", map[string]any{"name": tool, "arguments": map[string]any{}}, tasksDeclaration(), decorate)
		if code != http.StatusOK || resp.Error != nil {
			t.Fatalf("tools/call: %d %+v", code, resp.Error)
		}
		return resp
	}

	t.Run("profile", func(t *testing.T) {
		g := NewGateway()
		a := addRelayServer(t, g, "a", EraStateless, tasksCaps(), `{"content":[]}`)
		b := addRelayServer(t, g, "b", EraStateless, tasksCaps(), `{"content":[]}`)
		g.SetClientAccessPolicy(NewClientAccessPolicy(&ClientAccessSpec{
			Default: "deny",
			Profiles: map[string]ClientProfileSpec{
				"one":  {Servers: []string{"a"}},
				"zero": {Servers: []string{"none"}},
				"two":  {Servers: []string{"a", "b"}},
			},
		}))
		srv := NewStreamableHTTPServer(g, nil)

		if !strings.Contains(discover(t, srv, asClient("one")), TasksExtensionID) {
			t.Fatal("one visible server: Tasks not declared")
		}
		callAs(t, srv, "a__echo", asClient("one"))
		if !a.sawTasks(t, "tools/call") {
			t.Fatal("one visible server: Tasks not carried")
		}
		if got := g.strippedClientCapabilities("a"); len(got) != 0 {
			t.Fatalf("one visible server reported stripped: %v", got)
		}

		if strings.Contains(discover(t, srv, asClient("zero")), TasksExtensionID) {
			t.Fatal("zero visible servers: Tasks declared")
		}

		if strings.Contains(discover(t, srv, asClient("two")), TasksExtensionID) {
			t.Fatal("two visible servers: Tasks declared")
		}
		callAs(t, srv, "a__echo", asClient("two"))
		callAs(t, srv, "b__echo", asClient("two"))
		if a.sawTasks(t, "tools/call") || b.sawTasks(t, "tools/call") {
			t.Fatal("two visible servers: Tasks carried")
		}
		for _, name := range []string{"a", "b"} {
			if got := g.strippedClientCapabilities(name); !containsString(got, "extensions/"+TasksExtensionID) {
				t.Fatalf("%s stripped = %v", name, got)
			}
		}
	})

	t.Run("group", func(t *testing.T) {
		g := NewGateway()
		a := addRelayServer(t, g, "a", EraStateless, tasksCaps(), `{"content":[]}`)
		b := addRelayServer(t, g, "b", EraStateless, tasksCaps(), `{"content":[]}`)
		addRelayServer(t, g, "plain", EraStateless, Capabilities{}, `{"content":[]}`)
		g.SetGroupPolicy(NewGroupPolicy(GroupsSpec{
			"one":  {Tools: []string{"a__echo"}},
			"zero": {Tools: []string{"plain__echo"}},
			"two":  {Tools: []string{"a__echo", "b__echo"}},
		}))
		srv := NewStreamableHTTPServer(g, nil)

		oneDiscover := discover(t, srv, inGroup("one"))
		if !strings.Contains(oneDiscover, TasksExtensionID) {
			t.Fatal("group with one task server: Tasks not declared")
		}
		if !strings.Contains(oneDiscover, `"cacheScope":"private"`) {
			t.Fatalf("group discover is cacheable across callers: %s", oneDiscover)
		}
		callAs(t, srv, "a__echo", inGroup("one"))
		if !a.sawTasks(t, "tools/call") {
			t.Fatal("group with one task server: Tasks not carried")
		}

		if strings.Contains(discover(t, srv, inGroup("zero")), TasksExtensionID) {
			t.Fatal("group with no task server: Tasks declared")
		}
		resp := callAs(t, srv, "plain__echo", inGroup("zero"))
		if strings.Contains(string(resp.Result), `"isError":true`) {
			t.Fatalf("ordinary call failed: %s", resp.Result)
		}

		if strings.Contains(discover(t, srv, inGroup("two")), TasksExtensionID) {
			t.Fatal("group with two task servers: Tasks declared")
		}
		callAs(t, srv, "b__echo", inGroup("two"))
		if b.sawTasks(t, "tools/call") {
			t.Fatal("group with two task servers: Tasks carried")
		}
	})
}

func TestTasksCarriage_MultiReplicaServerGetsNothing(t *testing.T) {
	g := NewGateway()
	server := addRelayServer(t, g, "tasky", EraStateless, tasksCaps(), `{"content":[]}`)
	second := newRelayClient("tasky", EraStateless, tasksCaps(), server)
	second.setCapabilityStripHandler(func(names []string) { g.recordStrippedCapabilities("tasky", names) })
	g.Router().GetReplicaSet("tasky").AddReplica(second)
	if g.Router().GetReplicaSet("tasky").Size() != 2 {
		t.Fatal("replica not added")
	}
	srv := NewStreamableHTTPServer(g, nil)

	_, resp := statelessCall(t, srv, "server/discover", nil, nil, nil)
	if strings.Contains(string(resp.Result), TasksExtensionID) {
		t.Fatalf("multi-replica server declared: %s", resp.Result)
	}
	if !containsString(g.DeclaredExtensions(), TasksExtensionID) {
		t.Fatalf("DeclaredExtensions = %v, want Tasks listed", g.DeclaredExtensions())
	}
	statelessToolCall(t, srv, "tasky__echo", tasksDeclaration())
	if server.sawTasks(t, "tools/call") {
		t.Fatal("multi-replica server received Tasks on tools/call")
	}
	code, getResp := statelessCall(t, srv, "tasks/get", map[string]any{"taskId": "t1"}, tasksDeclaration(), nil)
	if code != http.StatusOK || getResp.Error != nil {
		t.Fatalf("tasks/get must still route: %d %+v", code, getResp.Error)
	}
	if server.sawTasks(t, "tasks/get") {
		t.Fatal("multi-replica server received Tasks on tasks/get")
	}
	if got := g.strippedClientCapabilities("tasky"); !containsString(got, "extensions/"+TasksExtensionID) {
		t.Fatalf("stripped = %v", got)
	}
}

// The carriage decision and Tasks resolution inspect the fleet without
// picking, so stateless tools/call traffic keeps alternating across a
// round-robin set while other servers are called and resolved in between.
func TestTasksCarriage_DoesNotAdvanceReplicaCursor(t *testing.T) {
	cases := []struct {
		name    string
		caps    map[string]any
		srvCaps Capabilities
	}{
		{"no declaration", map[string]any{}, Capabilities{}},
		{"tasks declared", tasksDeclaration(), Capabilities{}},
		{"tasks declared, target declares tasks", tasksDeclaration(), tasksCaps()},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			g := NewGateway()
			first := addRelayServer(t, g, "srv", EraStateless, tc.srvCaps, `{"content":[]}`)
			secondSrv := &relayServer{name: "srv", body: first.body}
			second := newRelayClient("srv", EraStateless, tc.srvCaps, secondSrv)
			g.Router().GetReplicaSet("srv").AddReplica(second)
			addRelayServer(t, g, "tasky", EraStateless, tasksCaps(), `{"content":[]}`)
			srv := NewStreamableHTTPServer(g, nil)

			const n = 10
			var order []int
			for i := 0; i < n; i++ {
				before := first.count("tools/call")
				statelessToolCall(t, srv, "srv__echo", tc.caps)
				if first.count("tools/call") > before {
					order = append(order, 0)
				} else {
					order = append(order, 1)
				}
				// Traffic and resolution that walk the fleet between calls.
				statelessToolCall(t, srv, "tasky__echo", tc.caps)
				_ = g.DeclaredExtensions()
				_, _, _ = g.taskCapableClient(context.Background())
			}
			for i := 1; i < n; i++ {
				if order[i] == order[i-1] {
					t.Fatalf("calls did not alternate across replicas: %v", order)
				}
			}
			if a, b := first.count("tools/call"), secondSrv.count("tools/call"); a != n/2 || b != n/2 {
				t.Fatalf("replica0=%d replica1=%d, want %d each", a, b, n/2)
			}
		})
	}
}

func TestTasksCarriage_ListThenCallRecordsNoStrip(t *testing.T) {
	g := NewGateway()
	server := addRelayServer(t, g, "tasky", EraStateless, tasksCapsWithPrompts(), `{"content":[]}`)
	srv := NewStreamableHTTPServer(g, nil)
	code, resp := statelessCall(t, srv, "prompts/list", nil, tasksDeclaration(), nil)
	if code != http.StatusOK || resp.Error != nil {
		t.Fatalf("prompts/list: %d %+v", code, resp.Error)
	}
	if !server.sawTasks(t, "prompts/list") {
		t.Fatal("list fan-out did not carry Tasks to the caller's task server")
	}
	statelessToolCall(t, srv, "tasky__echo", tasksDeclaration())
	if got := g.strippedClientCapabilities("tasky"); len(got) != 0 {
		t.Fatalf("strippedClientCapabilities = %v, want empty", got)
	}
	if st := statusFor(g, "tasky"); st != nil && len(st.StrippedClientCapabilities) != 0 {
		t.Fatalf("status stripped = %v", st.StrippedClientCapabilities)
	}
}

// newListenCaptureServer answers subscriptions/listen with an ack and
// sends each request body to bodies.
func newListenCaptureServer(t *testing.T, bodies chan<- string) string {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		var req struct {
			ID json.RawMessage `json:"id"`
		}
		_ = json.Unmarshal(body, &req)
		select {
		case bodies <- string(body):
		default:
		}
		w.Header().Set("Content-Type", "text/event-stream")
		w.WriteHeader(http.StatusOK)
		ack := listenAckPayload(req.ID, listenKinds{tools: true})
		_, _ = w.Write([]byte("event: message\ndata: " + string(ack) + "\n\n"))
	}))
	t.Cleanup(srv.Close)
	return srv.URL
}
