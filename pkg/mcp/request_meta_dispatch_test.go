package mcp

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gridctl/gridctl/pkg/jsonrpc"
)

// metaDownstream is a real HTTP MCP server double that records the raw
// params of every request it receives.
type metaDownstream struct {
	mu        sync.Mutex
	requests  map[string][]json.RawMessage
	toolsCall func(n int, params json.RawMessage) string
	client    *Client
}

func (d *metaDownstream) params(method string) []json.RawMessage {
	d.mu.Lock()
	defer d.mu.Unlock()
	return append([]json.RawMessage(nil), d.requests[method]...)
}

func (d *metaDownstream) lastToolsCall(t *testing.T) json.RawMessage {
	t.Helper()
	calls := d.params("tools/call")
	if len(calls) == 0 {
		t.Fatal("server received no tools/call")
	}
	return calls[len(calls)-1]
}

const completeToolResult = `{"resultType":"complete","content":[{"type":"text","text":"ok"}]}`

// addMetaHTTPServer registers a real HTTP downstream named name with an
// echo tool on g.
func addMetaHTTPServer(t *testing.T, g *Gateway, name string, era ProtocolEra) *metaDownstream {
	t.Helper()
	d := &metaDownstream{requests: map[string][]json.RawMessage{}}
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		var req jsonrpc.Request
		if err := json.Unmarshal(body, &req); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		d.mu.Lock()
		d.requests[req.Method] = append(d.requests[req.Method], req.Params)
		n := len(d.requests[req.Method])
		handler := d.toolsCall
		d.mu.Unlock()
		result := `{}`
		if req.Method == "tools/call" {
			result = completeToolResult
			if handler != nil {
				result = handler(n, req.Params)
			}
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(jsonrpc.Response{JSONRPC: "2.0", ID: req.ID, Result: json.RawMessage(result)})
	}))
	t.Cleanup(ts.Close)
	c := NewClient(name, ts.URL)
	c.SetEra(era)
	if era == EraStateless {
		c.SetProtocolVersion(StatelessProtocolVersion)
	} else {
		c.SetProtocolVersion("2025-11-25")
	}
	c.SetTools([]Tool{{Name: "echo", InputSchema: json.RawMessage(`{"type":"object"}`)}})
	d.client = c
	g.Router().AddClient(c)
	g.Router().RefreshTools()
	return d
}

// statelessMetaBody is a stateless request body whose _meta holds the
// protocol keys plus extra client keys. params holds raw JSON members.
func statelessMetaBody(method, params string, extraMeta string, caps string) []byte {
	if caps == "" {
		caps = `{}`
	}
	meta := `{"` + metaKeyProtocolVersion + `":"` + StatelessProtocolVersion + `",` +
		`"` + metaKeyClientInfo + `":{"name":"Example Client","version":"1.0.0"},` +
		`"` + metaKeyClientCapabilities + `":` + caps
	if extraMeta != "" {
		meta += "," + extraMeta
	}
	meta += "}"
	if params != "" {
		params += ","
	}
	return []byte(`{"jsonrpc":"2.0","id":1,"method":"` + method + `","params":{` + params + `"_meta":` + meta + `}}`)
}

func statelessMetaCall(t *testing.T, srv *StreamableHTTPServer, body []byte) jsonrpc.Response {
	t.Helper()
	w, resp := doStateless(t, srv, statelessRequest(t, body))
	if w.Code != http.StatusOK {
		t.Fatalf("status %d: %+v", w.Code, resp.Error)
	}
	if resp.Error != nil {
		t.Fatalf("error: %+v", resp.Error)
	}
	return resp
}

func streamableRaw(t *testing.T, srv *StreamableHTTPServer, session string, body []byte) jsonrpc.Response {
	t.Helper()
	req := loopbackRequest(http.MethodPost, "/mcp", bytes.NewReader(body))
	req.Header.Set("Mcp-Session-Id", session)
	w := httptest.NewRecorder()
	srv.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("status %d: %s", w.Code, w.Body.String())
	}
	var resp jsonrpc.Response
	if err := json.NewDecoder(w.Body).Decode(&resp); err != nil {
		t.Fatal(err)
	}
	if resp.Error != nil {
		t.Fatalf("error: %+v", resp.Error)
	}
	return resp
}

const clientMetaKeys = `"com.example/vendor":{"id":"v-1"},"progressToken":"tok-1","io.modelcontextprotocol/unknown":"kept"`

const bigArguments = `"arguments":{"big":12345678901234567890,"one":1.0,"huge":1e400}`

func assertBigArguments(t *testing.T, params json.RawMessage) {
	t.Helper()
	for _, literal := range []string{`12345678901234567890`, `1.0`, `1e400`} {
		if !strings.Contains(string(params), literal) {
			t.Errorf("argument %s not relayed as written: %s", literal, params)
		}
	}
}

func TestToolsCallMeta_CarriedOnBothEdges(t *testing.T) {
	for _, edge := range []string{"stateless", "handshake"} {
		for _, era := range []ProtocolEra{EraStateless, EraHandshake} {
			t.Run(fmt.Sprintf("%s client %v server", edge, era), func(t *testing.T) {
				g := NewGateway()
				d := addMetaHTTPServer(t, g, "srv", era)
				srv := NewStreamableHTTPServer(g, nil)
				params := `"name":"srv__echo",` + bigArguments
				if edge == "stateless" {
					statelessMetaCall(t, srv, statelessMetaBody("tools/call", params, clientMetaKeys, `{"sampling":{},"x-unknown":{}}`))
				} else {
					session := initializeStreamable(t, srv)
					streamableRaw(t, srv, session, []byte(`{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{`+params+`,"_meta":{`+clientMetaKeys+`,"io.modelcontextprotocol/protocolVer\u017fion":"spoofed","TraceState":"spoofed"}}}`))
				}
				got := d.lastToolsCall(t)
				meta := downstreamMeta(t, got)
				assertClientKeysSurvive(t, meta)
				if meta["io.modelcontextprotocol/unknown"] != "kept" {
					t.Errorf("unknown reserved-prefix key = %v", meta["io.modelcontextprotocol/unknown"])
				}
				if era == EraHandshake {
					assertNoProtocolKeys(t, meta)
				} else {
					assertGatewayProtocolKeys(t, meta)
				}
				for key, value := range meta {
					if isOwnedMetaKey(key) && key != metaKeyProtocolVersion && key != metaKeyClientInfo && key != metaKeyClientCapabilities && key != "traceparent" {
						t.Errorf("client value for %s reached the server: %v", key, value)
					}
				}
				assertBigArguments(t, got)
			})
		}
	}
}

func TestPromptsGetMeta(t *testing.T) {
	checkRelayedMeta(t, "prompts/get", `"name":"srv__greet"`)
}

func TestResourcesReadMeta(t *testing.T) {
	checkRelayedMeta(t, "resources/read", `"uri":"file:///note"`)
}

func checkRelayedMeta(t *testing.T, method, params string) {
	t.Helper()
	for _, era := range []ProtocolEra{EraHandshake, EraStateless} {
		t.Run(string(era), func(t *testing.T) {
			g := NewGateway()
			d := addMetaHTTPServer(t, g, "srv", era)
			d.client.SetDownstreamCapabilities(Capabilities{Prompts: &PromptsCapability{}, Resources: &ResourcesCapability{}})
			g.Router().SetResourceIndex("srv", []string{"file:///note"}, nil)
			srv := NewStreamableHTTPServer(g, nil)
			statelessMetaCall(t, srv, statelessMetaBody(method, params, clientMetaKeys, ""))
			calls := d.params(method)
			if len(calls) != 1 {
				t.Fatalf("server received %d %s calls", len(calls), method)
			}
			assertClientKeysSurvive(t, downstreamMeta(t, calls[0]))
		})
	}
}

func TestToolsCallMeta_NonObjectDropped(t *testing.T) {
	for _, meta := range []string{`"x"`, `[1,2]`, `null`, `7`} {
		g := NewGateway()
		d := addMetaHTTPServer(t, g, "srv", EraHandshake)
		srv := NewStreamableHTTPServer(g, nil)
		session := initializeStreamable(t, srv)
		resp := streamableRaw(t, srv, session, []byte(`{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"srv__echo","arguments":{},"_meta":`+meta+`}}`))
		if !strings.Contains(string(resp.Result), `"ok"`) {
			t.Fatalf("%s: result = %s", meta, resp.Result)
		}
		if m := downstreamMeta(t, d.lastToolsCall(t)); m != nil {
			t.Fatalf("%s: server received _meta %v", meta, m)
		}
	}
}

func TestToolsCallMeta_MRTRRetryCarriesRetryMeta(t *testing.T) {
	g := NewGateway()
	d := addMetaHTTPServer(t, g, "srv", EraStateless)
	d.toolsCall = func(n int, _ json.RawMessage) string {
		if n == 1 {
			return `{"resultType":"input_required","inputRequests":{"q":{"method":"elicitation/create","params":{}}},"requestState":"origin-state"}`
		}
		return completeToolResult
	}
	srv := NewStreamableHTTPServer(g, nil)
	caps := `{"elicitation":{}}`
	first := statelessMetaCall(t, srv, statelessMetaBody("tools/call", `"name":"srv__echo","arguments":{}`, `"com.example/vendor":"first"`, caps))
	var interim struct {
		RequestState string `json:"requestState"`
	}
	if err := json.Unmarshal(first.Result, &interim); err != nil || interim.RequestState == "" {
		t.Fatalf("interim = %s (%v)", first.Result, err)
	}
	state, _ := json.Marshal(interim.RequestState)
	retry := `"name":"srv__echo","arguments":{},"requestState":` + string(state) + `,"inputResponses":{"q":{"action":"accept"}}`
	statelessMetaCall(t, srv, statelessMetaBody("tools/call", retry, `"com.example/vendor":"second","progressToken":"retry-tok"`, caps))

	calls := d.params("tools/call")
	if len(calls) != 2 {
		t.Fatalf("server saw %d tools/call", len(calls))
	}
	meta := downstreamMeta(t, calls[1])
	if _, present := meta["progressToken"]; present || meta["com.example/vendor"] != "second" {
		t.Fatalf("retry _meta = %v", meta)
	}
	var sent struct {
		RequestState string `json:"requestState"`
	}
	_ = json.Unmarshal(calls[1], &sent)
	if sent.RequestState != "origin-state" {
		t.Fatalf("retry requestState = %q", sent.RequestState)
	}
}

func TestToolsCallMeta_DeferredCallToolCarries(t *testing.T) {
	for _, era := range []ProtocolEra{EraHandshake, EraStateless} {
		t.Run(string(era), func(t *testing.T) {
			checkDeferredMeta(t, era)
		})
	}
}

func checkDeferredMeta(t *testing.T, era ProtocolEra) {
	t.Helper()
	g := NewGateway()
	d := addMetaHTTPServer(t, g, "srv", era)
	g.SetToolDiscovery(DiscoveryDeferred, nil)
	srv := NewStreamableHTTPServer(g, nil)
	statelessMetaCall(t, srv, statelessMetaBody("tools/call", `"name":"search_tools","arguments":{"query":"echo"}`, clientMetaKeys, ""))
	if n := len(d.params("tools/call")); n != 0 {
		t.Fatalf("search_tools sent %d downstream calls", n)
	}
	statelessMetaCall(t, srv, statelessMetaBody("tools/call", `"name":"call_tool","arguments":{"name":"srv__echo",`+bigArguments+`}`, clientMetaKeys, ""))
	got := d.lastToolsCall(t)
	meta := downstreamMeta(t, got)
	assertClientKeysSurvive(t, meta)
	if era == EraHandshake {
		assertNoProtocolKeys(t, meta)
	} else {
		assertGatewayProtocolKeys(t, meta)
	}
	assertBigArguments(t, got)
}

func TestToolsCallMeta_CodeModeInnerCallCarriesNone(t *testing.T) {
	g := NewGateway()
	d := addMetaHTTPServer(t, g, "srv", EraHandshake)
	g.SetCodeMode(5 * time.Second)
	srv := NewStreamableHTTPServer(g, nil)
	code, _ := json.Marshal(`mcp.callTool("srv", "echo", {}); "done";`)
	resp := statelessMetaCall(t, srv, statelessMetaBody("tools/call", `"name":"execute","arguments":{"code":`+string(code)+`}`, clientMetaKeys, ""))
	if !strings.Contains(string(resp.Result), "done") {
		t.Fatalf("execute result = %s", resp.Result)
	}
	if meta := downstreamMeta(t, d.lastToolsCall(t)); meta != nil {
		t.Fatalf("inner call carried _meta: %v", meta)
	}
}

func TestSearchToolsLimit_NumberSpellingsOverMCP(t *testing.T) {
	g := NewGateway()
	addMetaHTTPServer(t, g, "srv", EraHandshake)
	g.SetToolDiscovery(DiscoveryDeferred, nil)
	srv := NewStreamableHTTPServer(g, nil)
	for limit, ok := range map[string]bool{`20`: true, `20.0`: true, `2e1`: true, `20.5`: false} {
		resp := statelessMetaCall(t, srv, statelessMetaBody("tools/call", `"name":"search_tools","arguments":{"limit":`+limit+`}`, "", ""))
		var result ToolCallResult
		if err := json.Unmarshal(resp.Result, &result); err != nil {
			t.Fatal(err)
		}
		if result.IsError == ok {
			t.Errorf("limit %s: isError = %v, result %s", limit, result.IsError, resp.Result)
		}
		if !ok && !strings.Contains(result.Content[0].Text, "limit") {
			t.Errorf("limit %s: refusal = %s", limit, resp.Result)
		}
	}
}

func TestIntegerArg_JSONNumber(t *testing.T) {
	for in, want := range map[json.Number]int{"20": 20, "20.0": 20, "2e1": 20, "-3": -3} {
		got, ok := integerArg(in)
		if !ok || got != want {
			t.Errorf("integerArg(%s) = %d, %v", in, got, ok)
		}
	}
	for _, in := range []json.Number{"20.5", "1e400", "x"} {
		if _, ok := integerArg(in); ok {
			t.Errorf("integerArg(%s) accepted", in)
		}
	}
}

func TestToolsCallMeta_OpenAPIGetsExactNumbers(t *testing.T) {
	type seen struct {
		path, query, header string
		body                []byte
	}
	got := make(chan seen, 1)
	var api *httptest.Server
	api = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Path == "/openapi.json" {
			_, _ = fmt.Fprintf(w, `{"openapi":"3.0.3","info":{"title":"t","version":"1"},"servers":[{"url":%q}],
"paths":{"/items/{id}":{"post":{"operationId":"putItem","parameters":[
{"name":"id","in":"path","required":true,"schema":{"type":"integer"}},
{"name":"q","in":"query","schema":{"type":"number"}},
{"name":"X-N","in":"header","schema":{"type":"integer"}}],
"requestBody":{"content":{"application/json":{"schema":{"type":"object"}}}},
"responses":{"200":{"description":"ok"}}}}}}`, api.URL)
			return
		}
		body, _ := io.ReadAll(r.Body)
		got <- seen{path: r.URL.EscapedPath(), query: r.URL.RawQuery, header: r.Header.Get("X-N"), body: body}
		_, _ = w.Write([]byte(`{"ok":true}`))
	}))
	defer api.Close()

	client, err := NewOpenAPIClient("api", &OpenAPIClientConfig{Spec: api.URL + "/openapi.json", BaseURL: api.URL})
	if err != nil {
		t.Fatal(err)
	}
	if err := client.Initialize(context.Background()); err != nil {
		t.Fatal(err)
	}
	if err := client.RefreshTools(context.Background()); err != nil {
		t.Fatal(err)
	}
	g := NewGateway()
	g.Router().AddClient(client)
	g.Router().RefreshTools()
	srv := NewStreamableHTTPServer(g, nil)
	session := initializeStreamable(t, srv)
	resp := streamableRaw(t, srv, session, []byte(`{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"api__putItem",`+
		`"arguments":{"id":12345678901234567890,"q":1.0,"X-N":9007199254740993,"body":{"n":12345678901234567890,"f":1.0}},`+
		`"_meta":{`+clientMetaKeys+`}}}`))
	select {
	case s := <-got:
		if s.path != "/items/12345678901234567890" || s.query != "q=1.0" || s.header != "9007199254740993" {
			t.Fatalf("request = %+v", s)
		}
		if string(s.body) != `{"f":1.0,"n":12345678901234567890}` {
			t.Fatalf("body = %s", s.body)
		}
		if strings.Contains(string(s.body), "tok-1") {
			t.Fatalf("OpenAPI request carried _meta: %s", s.body)
		}
	case <-time.After(5 * time.Second):
		t.Fatalf("OpenAPI server never called: %s", resp.Result)
	}
}

// ctxObserver records whether any observer callback saw the carried
// _meta on its context.
type ctxObserver struct {
	mu   sync.Mutex
	seen []json.RawMessage
}

func (o *ctxObserver) ObserveToolCall(string, int, map[string]any, *ToolCallResult) {}

func (o *ctxObserver) ObserveToolCallWithClient(ctx context.Context, _ ToolCallObservation) ToolCallSummary {
	o.mu.Lock()
	o.seen = append(o.seen, carriedMetaFromContext(ctx))
	o.mu.Unlock()
	return ToolCallSummary{}
}

func (o *ctxObserver) ObserveDispatch(ctx context.Context, _ DispatchObservation) {
	o.mu.Lock()
	o.seen = append(o.seen, carriedMetaFromContext(ctx))
	o.mu.Unlock()
}

func TestToolsCallMeta_OnlyTheDownstreamCallHoldsIt(t *testing.T) {
	g := NewGateway()
	d := addMetaHTTPServer(t, g, "srv", EraHandshake)
	obs := &ctxObserver{}
	g.SetToolCallObserver(obs)
	g.SetDispatchObserver(obs)
	srv := NewStreamableHTTPServer(g, nil)
	statelessMetaCall(t, srv, statelessMetaBody("tools/call", `"name":"srv__echo","arguments":{}`, clientMetaKeys, ""))
	assertClientKeysSurvive(t, downstreamMeta(t, d.lastToolsCall(t)))
	obs.mu.Lock()
	defer obs.mu.Unlock()
	if len(obs.seen) < 2 {
		t.Fatalf("observers called %d times", len(obs.seen))
	}
	for _, m := range obs.seen {
		if m != nil {
			t.Fatalf("observer context held the carried _meta: %s", m)
		}
	}
}

func TestToolsCallMeta_MarkerReachesOnlyTheServer(t *testing.T) {
	const marker = "META-MARKER-91c2"
	g := NewGateway()
	capture := newRelayLeakCapture(t, g)
	d := addMetaHTTPServer(t, g, "srv", EraStateless)
	d.client.SetLogger(slog.New(slog.NewJSONHandler(capture.logs, &slog.HandlerOptions{Level: slog.LevelDebug})))
	srv := NewStreamableHTTPServer(g, nil)
	statelessMetaCall(t, srv, statelessMetaBody("tools/call", `"name":"srv__echo","arguments":{}`,
		`"x-`+marker+`":"`+marker+`","progressToken":"`+marker+`"`, ""))
	got := d.lastToolsCall(t)
	meta := downstreamMeta(t, got)
	if _, present := meta["progressToken"]; present || meta["x-"+marker] != marker {
		t.Fatalf("unexpected downstream marker keys: %s", got)
	}
	if capture.observer.calls() != 1 {
		t.Fatalf("observer calls = %d", capture.observer.calls())
	}
	capture.assertAbsent(t, marker, 1)
}

func TestToolCallParams_MetaNeverMarshals(t *testing.T) {
	raw, err := json.Marshal(ToolCallParams{Name: "n", meta: json.RawMessage(`{"secret":1}`)})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(raw), "_meta") || strings.Contains(string(raw), "secret") {
		t.Fatalf("meta marshaled: %s", raw)
	}
}
