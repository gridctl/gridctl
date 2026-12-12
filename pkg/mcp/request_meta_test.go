package mcp

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"sync"
	"testing"

	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/propagation"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"

	"github.com/gridctl/gridctl/pkg/jsonrpc"
	"github.com/gridctl/gridctl/pkg/logging"
)

// decodeWithNumbers decodes JSON keeping numbers as json.Number so value
// comparisons never round.
func decodeWithNumbers(t *testing.T, raw []byte) any {
	t.Helper()
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	var out any
	if err := dec.Decode(&out); err != nil {
		t.Fatalf("decoding %s: %v", raw, err)
	}
	return out
}

// downstreamMeta returns the _meta object of params, or nil when absent.
func downstreamMeta(t *testing.T, raw []byte) map[string]any {
	t.Helper()
	obj, ok := decodeWithNumbers(t, raw).(map[string]any)
	if !ok {
		t.Fatalf("params are not an object: %s", raw)
	}
	meta, present := obj["_meta"]
	if !present {
		return nil
	}
	m, ok := meta.(map[string]any)
	if !ok {
		t.Fatalf("_meta is not an object: %s", raw)
	}
	return m
}

func TestStripOwnedMeta(t *testing.T) {
	tests := []struct {
		name string
		in   string
		want string
	}{
		{"protocol version", `{"_meta":{"io.modelcontextprotocol/protocolVersion":"x","v":1}}`, `{"_meta":{"v":1}}`},
		{"client info", `{"_meta":{"io.modelcontextprotocol/clientInfo":{"name":"c"},"v":1}}`, `{"_meta":{"v":1}}`},
		{"client capabilities", `{"_meta":{"io.modelcontextprotocol/clientCapabilities":{"sampling":{}},"v":1}}`, `{"_meta":{"v":1}}`},
		{"traceparent", `{"_meta":{"traceparent":"00-0af7651916cd43dd8448eb211c80319c-b7ad6b7169203331-01","v":1}}`, `{"_meta":{"v":1}}`},
		{"tracestate", `{"_meta":{"tracestate":"vendor=x","v":1}}`, `{"_meta":{"v":1}}`},
		{"baggage", `{"_meta":{"baggage":"k=v","v":1}}`, `{"_meta":{"v":1}}`},
		{"case variant key", `{"_meta":{"IO.ModelContextProtocol/ProtocolVersion":"x","TraceParent":"y","v":1}}`, `{"_meta":{"v":1}}`},
		{"unicode fold key", "{\"_meta\":{\"io.modelcontextprotocol/protocolVer\u017fion\":\"x\",\"v\":1}}", `{"_meta":{"v":1}}`},
		{"escaped unicode fold key", `{"_meta":{"io.modelcontextprotocol/protocolVer\u017fion":"x","v":1}}`, `{"_meta":{"v":1}}`},
		{"case variant member removed whole", `{"name":"n","_META":{"vendor":"keep?","traceparent":"t"}}`, `{"name":"n"}`},
		{"case variant member beside exact", `{"_meta":{"v":1},"_Meta":{"traceparent":"t"}}`, `{"_meta":{"v":1}}`},
		{"escaped member name", `{"_m\u0065ta":{"traceparent":"t","v":1}}`, `{"_meta":{"v":1}}`},
		{"duplicated member", `{"_meta":{"v":1},"_meta":{"traceparent":"t","v":2}}`, `{"_meta":{"v":2}}`},
		{"string meta", `{"name":"n","_meta":"x"}`, `{"name":"n"}`},
		{"null meta", `{"name":"n","_meta":null}`, `{"name":"n"}`},
		{"array meta", `{"name":"n","_meta":[{"traceparent":"t"}]}`, `{"name":"n"}`},
		{"emptied meta", `{"name":"n","_meta":{"baggage":"b","tracestate":"s"}}`, `{"name":"n"}`},
		{"empty meta", `{"name":"n","_meta":{}}`, `{"name":"n"}`},
		{"other keys pass", `{"_meta":{"progressToken":7,"com.example/vendor":{"a":[1,2]},"io.modelcontextprotocol/other":"x"}}`, `{"_meta":{"com.example/vendor":{"a":[1,2]},"io.modelcontextprotocol/other":"x"}}`},
		{"progress beside vendor", `{"_meta":{"progressToken":"t","com.example/v":1}}`, `{"_meta":{"com.example/v":1}}`},
		{"progress alone", `{"name":"n","_meta":{"progressToken":7}}`, `{"name":"n"}`},
		{"invalid progress values", `{"_meta":{"progressToken":null,"ProgressToken":{"id":1},"v":1.0}}`, `{"_meta":{"v":1.0}}`},
		{"progress folds", `{"_meta":{"PROGRESSTOKEN":1,"progres\u017fToken":2,"progressTo\u212aen":3,"progressTokens":4}}`, `{"_meta":{"progressTokens":4}}`},
		{"nested progress", `{"_meta":{"progressToken":1,"vendor":{"progressToken":"t"}},"arguments":{"progressToken":"t"}}`, `{"_meta":{"vendor":{"progressToken":"t"}},"arguments":{"progressToken":"t"}}`},
		{"nested owned name is not top level", `{"_meta":{"vendor":{"traceparent":"t"}}}`, `{"_meta":{"vendor":{"traceparent":"t"}}}`},
		{"sibling big integer", `{"arguments":{"n":12345678901234567890,"f":1.0},"_meta":{"traceparent":"t"}}`, `{"arguments":{"n":12345678901234567890,"f":1.0}}`},
		{"no meta with an escape", `{"arguments":{"s":"\u003cb\u003e"}}`, `{"arguments":{"s":"<b>"}}`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := stripOwnedMeta(json.RawMessage(tt.in))
			if err != nil {
				t.Fatalf("strip: %v", err)
			}
			if !reflect.DeepEqual(decodeWithNumbers(t, got), decodeWithNumbers(t, []byte(tt.want))) {
				t.Fatalf("strip(%s) = %s, want %s", tt.in, got, tt.want)
			}
			if c := strings.Count(strings.ToLower(string(got)), `"_meta"`); c > 1 {
				t.Fatalf("output holds %d _meta members: %s", c, got)
			}
		})
	}
}

func TestStripOwnedMeta_BigIntegerKeptAsWritten(t *testing.T) {
	got, err := stripOwnedMeta(json.RawMessage(`{"arguments":{"n":12345678901234567890},"_meta":{"baggage":"b","v":1}}`))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(got), `12345678901234567890`) {
		t.Fatalf("big integer rewritten: %s", got)
	}
}

func TestStripOwnedMeta_ReturnsUnchanged(t *testing.T) {
	for _, in := range []string{
		``,
		`  `,
		`"_meta"`,
		`[{"_meta":{"traceparent":"t"}}]`,
		` ["_meta"]`,
		`null`,
		`{"name":"n","arguments":{"a":1}}`,
		`{"arguments":{"s":"\u003c"}}`,
		`{"arguments":{"meta":"_met"}}`,
	} {
		got, err := stripOwnedMeta(json.RawMessage(in))
		if err != nil {
			t.Fatalf("%q: %v", in, err)
		}
		if !bytes.Equal(got, []byte(in)) {
			t.Fatalf("%q changed to %q", in, got)
		}
	}
}

func TestStripOwnedMeta_ReencodesWhenNoOwnedKey(t *testing.T) {
	// A found _meta is always re-encoded so a duplicate collapses to the
	// inspected value even when nothing was removed.
	got, err := stripOwnedMeta(json.RawMessage(`{"_meta":{"v":1}, "_meta":{"v":2}}`))
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != `{"_meta":{"v":2}}` {
		t.Fatalf("got %s", got)
	}
}

func TestStripOwnedMeta_FailsClosed(t *testing.T) {
	for _, in := range []string{
		`{"_meta":{"traceparent":"t"}`,
		`{"_meta":{"traceparent":"t"}} trailing`,
		`{"a":"\u0041",`,
		`{"_MeTa":`,
	} {
		got, err := stripOwnedMeta(json.RawMessage(in))
		if err == nil {
			t.Fatalf("%q: no error, got %s", in, got)
		}
		if got != nil {
			t.Fatalf("%q: returned bytes on failure: %s", in, got)
		}
	}
}

func TestMayHoldMetaMember(t *testing.T) {
	for in, want := range map[string]bool{
		`{"a":1}`:                false,
		`{"_meta":{}}`:           true,
		`{"_MeTA":{}}`:           true,
		`{"x":"_mEta"}`:          true,
		`{"_m\u0065ta":{}}`:      true,
		`{"a":"\\u"}`:            true,
		`{"_met":1,"a":"_meda"}`: false,
		`{"a":"_me"}`:            false,
	} {
		if got := mayHoldMetaMember([]byte(in)); got != want {
			t.Errorf("mayHoldMetaMember(%s) = %v, want %v", in, got, want)
		}
	}
}

// installTracing sets a recording tracer provider and the W3C trace
// context and baggage propagator, as pkg/tracing does, and restores
// the previous globals.
func installTracing(t *testing.T) {
	t.Helper()
	oldTP, oldProp := otel.GetTracerProvider(), otel.GetTextMapPropagator()
	tp := sdktrace.NewTracerProvider()
	otel.SetTracerProvider(tp)
	otel.SetTextMapPropagator(propagation.NewCompositeTextMapPropagator(propagation.TraceContext{}, propagation.Baggage{}))
	t.Cleanup(func() {
		_ = tp.Shutdown(context.Background())
		otel.SetTracerProvider(oldTP)
		otel.SetTextMapPropagator(oldProp)
	})
}

const (
	clientTraceparent = "00-0af7651916cd43dd8448eb211c80319c-b7ad6b7169203331-01"
	clientTracestate  = "client=state"
	clientBaggage     = "clientkey=clientvalue"
)

// clientRelayParams is a stateless client's relayed request params: the
// protocol keys, unfiltered capabilities, trace keys, a vendor key, and
// a progress token.
func clientRelayParams() json.RawMessage {
	return json.RawMessage(`{"name":"p","arguments":{"n":12345678901234567890},"_meta":{` +
		`"io.modelcontextprotocol/protocolVersion":"2026-07-28",` +
		`"io.modelcontextprotocol/clientInfo":{"name":"Example Client","version":"1.0.0"},` +
		`"io.modelcontextprotocol/clientCapabilities":{"sampling":{},"x-unknown":{}},` +
		`"traceparent":"` + clientTraceparent + `","tracestate":"` + clientTracestate + `","baggage":"` + clientBaggage + `",` +
		`"com.example/vendor":{"id":"v-1"},"progressToken":"tok-1"}}`)
}

func assertClientKeysSurvive(t *testing.T, meta map[string]any) {
	t.Helper()
	if !reflect.DeepEqual(meta["com.example/vendor"], map[string]any{"id": "v-1"}) {
		t.Errorf("vendor key = %v", meta["com.example/vendor"])
	}
	if _, ok := meta["progressToken"]; ok {
		t.Error("progressToken reached the server")
	}
}

func assertNoProtocolKeys(t *testing.T, meta map[string]any) {
	t.Helper()
	for _, key := range []string{metaKeyProtocolVersion, metaKeyClientInfo, metaKeyClientCapabilities} {
		if v, ok := meta[key]; ok {
			t.Errorf("%s reached a handshake server: %v", key, v)
		}
	}
}

func assertGatewayProtocolKeys(t *testing.T, meta map[string]any) {
	t.Helper()
	if meta[metaKeyProtocolVersion] != StatelessProtocolVersion {
		t.Errorf("protocolVersion = %v", meta[metaKeyProtocolVersion])
	}
	info, _ := meta[metaKeyClientInfo].(map[string]any)
	if info["name"] != "gridctl-gateway" {
		t.Errorf("clientInfo = %v", meta[metaKeyClientInfo])
	}
	caps, ok := meta[metaKeyClientCapabilities].(map[string]any)
	if !ok {
		t.Fatalf("clientCapabilities = %v", meta[metaKeyClientCapabilities])
	}
	if _, leaked := caps["x-unknown"]; leaked {
		t.Errorf("unfiltered client capabilities reached the server: %v", caps)
	}
}

func prepareFor(t *testing.T, ctx context.Context, era ProtocolEra, params json.RawMessage) map[string]any {
	t.Helper()
	out, err := prepareDownstreamParams(ctx, params, era, "srv", StatelessProtocolVersion, func() []string { return nil }, nil)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(out), "12345678901234567890") {
		t.Fatalf("argument integer rewritten: %s", out)
	}
	return downstreamMeta(t, out)
}

func TestPrepareDownstreamParams_NoSpan(t *testing.T) {
	installTracing(t)
	for _, era := range []ProtocolEra{EraHandshake, EraStateless} {
		meta := prepareFor(t, context.Background(), era, clientRelayParams())
		for _, key := range []string{"traceparent", "tracestate", "baggage"} {
			if v, ok := meta[key]; ok {
				t.Errorf("%v: %s sent with no span: %v", era, key, v)
			}
		}
		assertClientKeysSurvive(t, meta)
		if era == EraHandshake {
			assertNoProtocolKeys(t, meta)
		} else {
			assertGatewayProtocolKeys(t, meta)
		}
	}
}

func TestPrepareDownstreamParams_StatelessFiltersClientCapabilities(t *testing.T) {
	// The stamp reads the client's capabilities from the context, not
	// from params, so the strip loses nothing the allowlist would keep.
	ctx := withUpstreamClientCapabilities(context.Background(), json.RawMessage(`{"sampling":{},"x-unknown":{}}`))
	meta := prepareFor(t, ctx, EraStateless, clientRelayParams())
	assertGatewayProtocolKeys(t, meta)
	caps := meta[metaKeyClientCapabilities].(map[string]any)
	if _, ok := caps["sampling"]; !ok {
		t.Errorf("allowlisted capability dropped: %v", caps)
	}
	assertClientKeysSurvive(t, meta)
}

func TestPrepareDownstreamParams_GatewaySpanNotParentedFromClient(t *testing.T) {
	// The prompts/get and resources/read span is not parented from the
	// client, so the client's tracestate and baggage never arrive.
	installTracing(t)
	ctx, span := otel.Tracer("test").Start(context.Background(), "prompts/get")
	defer span.End()
	for _, era := range []ProtocolEra{EraHandshake, EraStateless} {
		meta := prepareFor(t, ctx, era, clientRelayParams())
		want := "00-" + span.SpanContext().TraceID().String() + "-" + span.SpanContext().SpanID().String() + "-01"
		if meta["traceparent"] != want {
			t.Errorf("%v: traceparent = %v, want %s", era, meta["traceparent"], want)
		}
		if _, ok := meta["tracestate"]; ok {
			t.Errorf("%v: client tracestate arrived: %v", era, meta["tracestate"])
		}
		if _, ok := meta["baggage"]; ok {
			t.Errorf("%v: client baggage arrived: %v", era, meta["baggage"])
		}
		assertClientKeysSurvive(t, meta)
	}
}

func TestPrepareDownstreamParams_ToolsCallContinuesClientTrace(t *testing.T) {
	// On tools/call the root span is parented from the client's valid
	// traceparent, so its tracestate and baggage come back through the
	// propagator. That is W3C propagation, not a copy of the raw keys.
	installTracing(t)
	params := clientRelayParams()
	parent := parentContextFromRequest(context.Background(), params, http.Header{})
	ctx, span := otel.Tracer("test").Start(parent, "tools/call")
	defer span.End()
	if got := span.(sdktrace.ReadOnlySpan).Parent().SpanID().String(); got != "b7ad6b7169203331" {
		t.Fatalf("root span parent = %s", got)
	}
	meta := prepareFor(t, ctx, EraHandshake, params)
	tp, _ := meta["traceparent"].(string)
	if !strings.Contains(tp, span.SpanContext().SpanID().String()) || strings.Contains(tp, "b7ad6b7169203331") {
		t.Errorf("traceparent = %q, want the gateway span", tp)
	}
	if meta["tracestate"] != clientTracestate || meta["baggage"] != clientBaggage {
		t.Errorf("propagated tracestate/baggage = %v / %v", meta["tracestate"], meta["baggage"])
	}
	assertNoProtocolKeys(t, meta)
}

func TestPrepareDownstreamParams_CaseVariantTraceKeyStripped(t *testing.T) {
	installTracing(t)
	ctx, span := otel.Tracer("test").Start(context.Background(), "tools/call")
	defer span.End()
	params := json.RawMessage(`{"_meta":{"TraceState":"client=1","BAGGAGE":"k=v","v":1}}`)
	meta := prepareFor2(t, ctx, params)
	for key := range meta {
		if strings.EqualFold(key, "tracestate") || strings.EqualFold(key, "baggage") {
			t.Errorf("client %s copied downstream", key)
		}
	}
	if meta["v"] != json.Number("1") {
		t.Errorf("vendor key = %v", meta["v"])
	}
}

func prepareFor2(t *testing.T, ctx context.Context, params json.RawMessage) map[string]any {
	t.Helper()
	out, err := prepareDownstreamParams(ctx, params, EraHandshake, "srv", "", func() []string { return nil }, nil)
	if err != nil {
		t.Fatal(err)
	}
	return downstreamMeta(t, out)
}

func TestPrepareDownstreamParams_FailsClosed(t *testing.T) {
	out, err := prepareDownstreamParams(context.Background(), json.RawMessage(`{"_meta":{`), EraStateless, "srv", StatelessProtocolVersion, func() []string { return nil }, nil)
	if err == nil || out != nil {
		t.Fatalf("got %s, %v", out, err)
	}
}

func TestPrepareDownstreamParams_GatewayBuiltParamsUnchanged(t *testing.T) {
	// Gateway-built params carry no _meta; the prepared bytes match what
	// the two writers produced before the strip existed.
	installTracing(t)
	ctx, span := otel.Tracer("test").Start(context.Background(), "x")
	defer span.End()
	in := json.RawMessage(`{"name":"echo","arguments":{"n":12345678901234567890}}`)
	for _, era := range []ProtocolEra{EraHandshake, EraStateless} {
		got, err := prepareDownstreamParams(ctx, in, era, "srv", StatelessProtocolVersion, func() []string { return nil }, nil)
		if err != nil {
			t.Fatal(err)
		}
		want := injectMetaTraceparent(ctx, in)
		if era == EraStateless {
			want = stampStatelessMeta(ctx, want, "srv", StatelessProtocolVersion, nil, nil)
		}
		if !bytes.Equal(got, want) {
			t.Fatalf("%v: got %s, want %s", era, got, want)
		}
	}
}

func TestEncodeParams_ProbeKeepsItsProtocolKeys(t *testing.T) {
	// The server/discover probe declares the stateless keys while the
	// client is still handshake; the strip does not touch gateway-built
	// probe params.
	r := newFakeRPCClient("srv", &fakeTransport{})
	out, err := r.encodeParams(context.Background(), gatewayMetaParams{"_meta": statelessMetaMap(StatelessProtocolVersion, nil)})
	if err != nil {
		t.Fatal(err)
	}
	if downstreamMeta(t, out)[metaKeyProtocolVersion] != StatelessProtocolVersion {
		t.Fatalf("probe params = %s", out)
	}
	out, err = r.encodeParams(context.Background(), map[string]any{"_meta": statelessMetaMap(StatelessProtocolVersion, nil)})
	if err != nil {
		t.Fatal(err)
	}
	if meta := downstreamMeta(t, out); meta != nil {
		t.Fatalf("plain params kept protocol keys: %s", out)
	}
}

// metaTransport is one real downstream transport wired to a recorder of
// the params each request carried.
type metaTransport struct {
	name   string
	client interface {
		call(ctx context.Context, method string, params any, result any) error
		SetEra(ProtocolEra)
		SetProtocolVersion(string)
	}
	mu       sync.Mutex
	received []json.RawMessage
}

func (m *metaTransport) record(p json.RawMessage) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.received = append(m.received, append(json.RawMessage(nil), p...))
}

func (m *metaTransport) count() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return len(m.received)
}

func (m *metaTransport) last() json.RawMessage {
	m.mu.Lock()
	defer m.mu.Unlock()
	if len(m.received) == 0 {
		return nil
	}
	return m.received[len(m.received)-1]
}

// serveStdioPeer answers every request line read from in with an empty
// result on out, recording its params.
func serveStdioPeer(m *metaTransport, in io.Reader, out io.Writer) {
	scanner := bufio.NewScanner(in)
	scanner.Buffer(make([]byte, 1<<20), 1<<20)
	for scanner.Scan() {
		var req jsonrpc.Request
		if json.Unmarshal(scanner.Bytes(), &req) != nil || req.ID == nil {
			continue
		}
		m.record(req.Params)
		resp, _ := json.Marshal(jsonrpc.Response{JSONRPC: "2.0", ID: req.ID, Result: json.RawMessage(`{}`)})
		if _, err := out.Write(append(resp, '\n')); err != nil {
			return
		}
	}
}

func newMetaTransports(t *testing.T) []*metaTransport {
	t.Helper()
	var out []*metaTransport

	httpT := &metaTransport{name: "http"}
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req jsonrpc.Request
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		httpT.record(req.Params)
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(jsonrpc.Response{JSONRPC: "2.0", ID: req.ID, Result: json.RawMessage(`{}`)})
	}))
	t.Cleanup(ts.Close)
	httpT.client = NewClient("srv", ts.URL)
	out = append(out, httpT)

	stdioT := &metaTransport{name: "stdio"}
	stdinR, stdinW := io.Pipe()
	stdoutR, stdoutW := io.Pipe()
	sc := newTestStdioClient("srv", logging.NewDiscardLogger())
	sc.attached = true
	sc.stdin = stdinW
	sc.stdout = stdoutR
	stdioT.client = sc
	out = append(out, stdioT)

	procT := &metaTransport{name: "process"}
	pinR, pinW := io.Pipe()
	poutR, poutW := io.Pipe()
	pc := newTestProcessClient("srv", logging.NewDiscardLogger())
	pc.started = true
	pc.stdin = pinW
	pc.stdout = poutR
	procT.client = pc
	out = append(out, procT)

	ctx, cancel := context.WithCancel(context.Background())
	go serveStdioPeer(stdioT, stdinR, stdoutW)
	go sc.readResponses(ctx, stdoutR)
	go serveStdioPeer(procT, pinR, poutW)
	go pc.readResponses(ctx, poutR)
	t.Cleanup(func() {
		cancel()
		for _, c := range []io.Closer{stdinR, stdinW, stdoutR, stdoutW, pinR, pinW, poutR, poutW} {
			_ = c.Close()
		}
	})
	return out
}

func TestTransports_StripClientOwnedMeta(t *testing.T) {
	installTracing(t)
	params := clientRelayParams()
	// Spellings of the owned keys and of the member name a Go server
	// would bind.
	variants := []json.RawMessage{
		json.RawMessage(`{"_meta":{"IO.MODELCONTEXTPROTOCOL/PROTOCOLVERSION":"x","TRACEPARENT":"` + clientTraceparent + `","progressToken":"tok-1","com.example/vendor":{"id":"v-1"}}}`),
		json.RawMessage("{\"_meta\":{\"io.modelcontextprotocol/protocolVer\u017fion\":\"x\",\"io.modelcontextprotocol/clientCapabilitie\u017f\":{},\"progressToken\":\"tok-1\",\"com.example/vendor\":{\"id\":\"v-1\"}}}"),
		json.RawMessage(`{"_m\u0065ta":{"io.modelcontextprotocol/clientInfo":{},"tracestate":"s","progressToken":"tok-1","com.example/vendor":{"id":"v-1"}}}`),
		json.RawMessage(`{"_meta":{"progressToken":"tok-1","com.example/vendor":{"id":"v-1"}},"_META":{"io.modelcontextprotocol/protocolVersion":"x"}}`),
		json.RawMessage(`{"_meta":{"io.modelcontextprotocol/protocolVersion":"x"},"_meta":{"baggage":"b","progressToken":"tok-1","com.example/vendor":{"id":"v-1"}}}`),
	}
	for _, mt := range newMetaTransports(t) {
		for _, era := range []ProtocolEra{EraHandshake, EraStateless} {
			mt.client.SetEra(era)
			if era == EraStateless {
				mt.client.SetProtocolVersion(StatelessProtocolVersion)
			} else {
				mt.client.SetProtocolVersion("2025-11-25")
			}
			for i, p := range append([]json.RawMessage{params}, variants...) {
				for _, method := range []string{"tools/call", "prompts/get", "resources/read", "tasks/get", "tasks/update", "tasks/cancel"} {
					var result json.RawMessage
					if err := mt.client.call(context.Background(), method, p, &result); err != nil {
						t.Fatalf("%s %v %s: %v", mt.name, era, method, err)
					}
					meta := downstreamMeta(t, mt.last())
					for key, value := range meta {
						if !isOwnedMetaKey(key) {
							continue
						}
						if era == EraStateless && (key == metaKeyProtocolVersion || key == metaKeyClientInfo || key == metaKeyClientCapabilities) {
							continue
						}
						{
							t.Errorf("%s %v %s case %d: owned key %s = %v reached the server", mt.name, era, method, i, key, value)
						}
					}
					if era == EraStateless {
						assertGatewayProtocolKeys(t, meta)
					}
					assertClientKeysSurvive(t, meta)
				}
			}
		}
	}
}

func TestTransports_UnpreparableParamsSendNothing(t *testing.T) {
	for _, mt := range newMetaTransports(t) {
		mt.client.SetEra(EraHandshake)
		before := mt.count()
		err := mt.client.call(context.Background(), "prompts/get", json.RawMessage(`{"_meta":{"traceparent":"t"}`), nil)
		if err == nil {
			t.Fatalf("%s: malformed params were sent", mt.name)
		}
		var ok json.RawMessage
		if err := mt.client.call(context.Background(), "ping", nil, &ok); err != nil {
			t.Fatalf("%s: %v", mt.name, err)
		}
		if got := mt.count() - before; got != 1 {
			t.Fatalf("%s: server saw %d requests, want only the ping", mt.name, got)
		}
	}
}
