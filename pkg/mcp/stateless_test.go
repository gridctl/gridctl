package mcp

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"go.uber.org/mock/gomock"

	"github.com/gridctl/gridctl/pkg/jsonrpc"
)

// statelessBody builds a JSON-RPC request body carrying modern _meta.
func statelessBody(t *testing.T, id any, method string, params map[string]any) []byte {
	t.Helper()
	if params == nil {
		params = map[string]any{}
	}
	params["_meta"] = map[string]any{
		metaKeyProtocolVersion:    StatelessProtocolVersion,
		metaKeyClientInfo:         map[string]any{"name": "Example Client", "version": "1.0.0"},
		metaKeyClientCapabilities: map[string]any{},
	}
	m := map[string]any{"jsonrpc": "2.0", "method": method, "params": params}
	if id != nil {
		m["id"] = id
	}
	body, err := json.Marshal(m)
	if err != nil {
		t.Fatal(err)
	}
	return body
}

// statelessRequest builds a POST with the required request-metadata
// headers derived from the body.
func statelessRequest(t *testing.T, body []byte) *http.Request {
	t.Helper()
	var req struct {
		Method string          `json:"method"`
		Params json.RawMessage `json:"params"`
	}
	if err := json.Unmarshal(body, &req); err != nil {
		t.Fatal(err)
	}
	r := httptest.NewRequest(http.MethodPost, "/mcp", bytes.NewReader(body))
	// httptest defaults Host to example.com, which Host validation rejects.
	r.Host = "localhost:8180"
	r.Header.Set("Content-Type", "application/json")
	r.Header.Set("MCP-Protocol-Version", StatelessProtocolVersion)
	r.Header.Set(headerMcpMethod, req.Method)
	if name := mcpNameForRequest(req.Method, req.Params); name != "" {
		r.Header.Set(headerMcpName, encodeHeaderValue(name))
	}
	return r
}

func doStateless(t *testing.T, srv *StreamableHTTPServer, r *http.Request) (*httptest.ResponseRecorder, jsonrpc.Response) {
	t.Helper()
	w := httptest.NewRecorder()
	srv.ServeHTTP(w, r)
	var resp jsonrpc.Response
	if w.Body.Len() > 0 {
		if err := json.NewDecoder(w.Body).Decode(&resp); err != nil {
			t.Fatalf("decoding response (%d): %v", w.Code, err)
		}
	}
	return w, resp
}

func TestStateless_ServerDiscover(t *testing.T) {
	srv := NewStreamableHTTPServer(NewGateway(), nil)
	w, resp := doStateless(t, srv, statelessRequest(t, statelessBody(t, 1, "server/discover", nil)))

	if w.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", w.Code, w.Body.String())
	}
	if w.Header().Get("Mcp-Session-Id") != "" {
		t.Error("stateless path must not mint sessions")
	}
	var result DiscoverResult
	if err := json.Unmarshal(resp.Result, &result); err != nil {
		t.Fatal(err)
	}
	if result.ResultType != ResultTypeComplete {
		t.Errorf("resultType = %q, want complete", result.ResultType)
	}
	found := false
	for _, v := range result.SupportedVersions {
		if v == StatelessProtocolVersion {
			found = true
		}
	}
	if !found {
		t.Errorf("supportedVersions %v missing %s", result.SupportedVersions, StatelessProtocolVersion)
	}
	if result.CacheScope != CacheScopePrivate || result.TTLMs != 0 {
		t.Errorf("empty fleet must aggregate to 0/private, got %d/%s", result.TTLMs, result.CacheScope)
	}
	if result.Capabilities.Tools == nil || !result.Capabilities.Tools.ListChanged {
		t.Error("discover capabilities must declare tools.listChanged")
	}
}

func TestStateless_MissingMetaRejected(t *testing.T) {
	// _meta completeness is required on every stateless request,
	// server/discover included: the probe endpoint is not exempt
	// (SEP-2575), and a modern prober always stamps full _meta. Each
	// missing piece rejects with -32602 at HTTP 400, checked before the
	// header mirror so a partial _meta is never misread as a header
	// mismatch or version problem.
	srv := NewStreamableHTTPServer(NewGateway(), nil)
	tests := []struct {
		name    string
		method  string
		params  string
		missing string
	}{
		{"discover without _meta", "server/discover", `{}`, "_meta"},
		{"tools/list without _meta", "tools/list", `{}`, "_meta"},
		{"missing protocolVersion", "tools/list",
			`{"_meta":{"io.modelcontextprotocol/clientCapabilities":{}}}`, metaKeyProtocolVersion},
		{"missing clientCapabilities", "tools/list",
			`{"_meta":{"io.modelcontextprotocol/protocolVersion":"` + StatelessProtocolVersion + `"}}`, metaKeyClientCapabilities},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			body := []byte(`{"jsonrpc":"2.0","id":1,"method":"` + tc.method + `","params":` + tc.params + `}`)
			r := loopbackRequest(http.MethodPost, "/mcp", bytes.NewReader(body))
			r.Header.Set("MCP-Protocol-Version", StatelessProtocolVersion)
			r.Header.Set(headerMcpMethod, tc.method)
			w, resp := doStateless(t, srv, r)
			if w.Code != http.StatusBadRequest || resp.Error == nil || resp.Error.Code != jsonrpc.InvalidParams {
				t.Fatalf("expected 400 -32602, got %d %+v", w.Code, resp.Error)
			}
			if !strings.Contains(resp.Error.Message, tc.missing) {
				t.Errorf("rejection must name %q, got %q", tc.missing, resp.Error.Message)
			}
		})
	}
}

func TestStateless_HeaderMismatchBeatsUnsupportedVersion(t *testing.T) {
	// A header/_meta version disagreement is a HeaderMismatch (-32020)
	// even when the _meta side is also unsupported; -32022 is reserved
	// for the agreeing-but-unsupported case.
	srv := NewStreamableHTTPServer(NewGateway(), nil)
	body := []byte(`{"jsonrpc":"2.0","id":1,"method":"server/discover","params":{"_meta":{
		"io.modelcontextprotocol/protocolVersion":"v999.0.0",
		"io.modelcontextprotocol/clientCapabilities":{}}}}`)
	r := loopbackRequest(http.MethodPost, "/mcp", bytes.NewReader(body))
	r.Header.Set("MCP-Protocol-Version", StatelessProtocolVersion)
	r.Header.Set(headerMcpMethod, "server/discover")
	w, resp := doStateless(t, srv, r)
	if w.Code != http.StatusBadRequest || resp.Error == nil || resp.Error.Code != ErrCodeHeaderMismatch {
		t.Fatalf("expected 400 -32020, got %d %+v", w.Code, resp.Error)
	}
}

func TestStateless_ToolsListNoSessionRequired(t *testing.T) {
	srv := NewStreamableHTTPServer(NewGateway(), nil)
	w, resp := doStateless(t, srv, statelessRequest(t, statelessBody(t, 1, "tools/list", nil)))
	if w.Code != http.StatusOK || resp.Error != nil {
		t.Fatalf("tools/list: %d %v", w.Code, resp.Error)
	}
	var result ToolsListResult
	if err := json.Unmarshal(resp.Result, &result); err != nil {
		t.Fatal(err)
	}
	if result.ResultType != ResultTypeComplete {
		t.Errorf("resultType = %q, want complete", result.ResultType)
	}
	if result.TTLMs == nil || *result.TTLMs != 0 || result.CacheScope != CacheScopePrivate {
		t.Errorf("empty fleet cache meta must be 0/private, got %+v", result.StatelessResultFields)
	}
}

func TestStateless_UnsupportedVersionRejected(t *testing.T) {
	srv := NewStreamableHTTPServer(NewGateway(), nil)
	body := []byte(`{"jsonrpc":"2.0","id":1,"method":"tools/list","params":{"_meta":{
		"io.modelcontextprotocol/protocolVersion":"2099-01-01",
		"io.modelcontextprotocol/clientCapabilities":{}}}}`)
	r := loopbackRequest(http.MethodPost, "/mcp", bytes.NewReader(body))
	r.Header.Set("MCP-Protocol-Version", "2099-01-01")
	r.Header.Set(headerMcpMethod, "tools/list")
	w, resp := doStateless(t, srv, r)

	if w.Code != http.StatusBadRequest {
		t.Fatalf("expected 400, got %d", w.Code)
	}
	if resp.Error == nil || resp.Error.Code != ErrCodeUnsupportedProtocolVersion {
		t.Fatalf("expected -32022, got %+v", resp.Error)
	}
	data, _ := json.Marshal(resp.Error.Data)
	if !strings.Contains(string(data), StatelessProtocolVersion) || !strings.Contains(string(data), `"requested":"2099-01-01"`) {
		t.Errorf("error data must list supported and requested versions: %s", data)
	}
}

func TestStateless_HeaderValidation(t *testing.T) {
	srv := NewStreamableHTTPServer(NewGateway(), nil)
	tests := []struct {
		name   string
		mutate func(*http.Request)
	}{
		{"missing version header", func(r *http.Request) { r.Header.Del("MCP-Protocol-Version") }},
		{"version header mismatch", func(r *http.Request) { r.Header.Set("MCP-Protocol-Version", "2025-11-25") }},
		{"missing Mcp-Method", func(r *http.Request) { r.Header.Del(headerMcpMethod) }},
		{"Mcp-Method mismatch", func(r *http.Request) { r.Header.Set(headerMcpMethod, "tools/list") }},
		{"Mcp-Name mismatch", func(r *http.Request) { r.Header.Set(headerMcpName, "other_tool") }},
		{"missing Mcp-Name", func(r *http.Request) { r.Header.Del(headerMcpName) }},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			r := statelessRequest(t, statelessBody(t, 1, "tools/call", map[string]any{"name": "srv__echo", "arguments": map[string]any{}}))
			tc.mutate(r)
			w, resp := doStateless(t, srv, r)
			if w.Code != http.StatusBadRequest {
				t.Fatalf("expected 400, got %d: %s", w.Code, w.Body.String())
			}
			if resp.Error == nil || resp.Error.Code != ErrCodeHeaderMismatch {
				t.Fatalf("expected -32020, got %+v", resp.Error)
			}
		})
	}

	// Task methods mirror params.taskId. A missing or wrong Mcp-Name is
	// the same -32020 rejection, and it is decided before any relay.
	taskGW := NewGateway()
	taskLog := &taskRelayLog{}
	taskGW.Router().AddClient(recordingTaskFake("tasky", taskLog))
	taskSrv := NewStreamableHTTPServer(taskGW, nil)
	taskMutations := []struct {
		name   string
		mutate func(*http.Request)
	}{
		{"missing Mcp-Name", func(r *http.Request) { r.Header.Del(headerMcpName) }},
		{"Mcp-Name mismatch", func(r *http.Request) { r.Header.Set(headerMcpName, "other") }},
	}
	for _, method := range taskMethods() {
		for _, tc := range taskMutations {
			t.Run(method+" "+tc.name, func(t *testing.T) {
				before := len(taskLog.calls)
				r := statelessRequest(t, statelessBody(t, 1, method, map[string]any{"taskId": "t1"}))
				tc.mutate(r)
				w, resp := doStateless(t, taskSrv, r)
				if w.Code != http.StatusBadRequest {
					t.Fatalf("expected 400, got %d: %s", w.Code, w.Body.String())
				}
				if resp.Error == nil || resp.Error.Code != ErrCodeHeaderMismatch {
					t.Fatalf("expected -32020, got %+v", resp.Error)
				}
				if len(taskLog.calls) != before {
					t.Fatalf("header rejection reached downstream: %v", taskLog.calls)
				}
			})
		}
	}
}

func TestStateless_EncodedMcpNameValidates(t *testing.T) {
	srv := NewStreamableHTTPServer(NewGateway(), nil)
	r := statelessRequest(t, statelessBody(t, 1, "tools/call", map[string]any{"name": "srv__echo", "arguments": map[string]any{}}))
	// Base64-sentinel encoding of the same name must validate.
	r.Header.Set(headerMcpName, "=?base64?c3J2X19lY2hv?=")
	w, resp := doStateless(t, srv, r)
	if w.Code == http.StatusBadRequest && resp.Error != nil && resp.Error.Code == ErrCodeHeaderMismatch {
		t.Fatalf("sentinel-encoded matching Mcp-Name must validate: %+v", resp.Error)
	}
}

func TestStateless_MissingClientCapabilitiesRejected(t *testing.T) {
	srv := NewStreamableHTTPServer(NewGateway(), nil)
	body := []byte(`{"jsonrpc":"2.0","id":1,"method":"tools/list","params":{"_meta":{
		"io.modelcontextprotocol/protocolVersion":"` + StatelessProtocolVersion + `"}}}`)
	r := loopbackRequest(http.MethodPost, "/mcp", bytes.NewReader(body))
	r.Header.Set("MCP-Protocol-Version", StatelessProtocolVersion)
	r.Header.Set(headerMcpMethod, "tools/list")
	w, resp := doStateless(t, srv, r)
	if w.Code != http.StatusBadRequest || resp.Error == nil || resp.Error.Code != jsonrpc.InvalidParams {
		t.Fatalf("expected 400 -32602 for missing clientCapabilities, got %d %+v", w.Code, resp.Error)
	}
}

func TestStateless_ResourceTemplatesList(t *testing.T) {
	// SEP-2549 requires caching hints on resources/templates/list, so a
	// server advertising the resources capability must answer it (an
	// empty list) rather than -32601.
	srv := NewStreamableHTTPServer(NewGateway(), nil)
	w, resp := doStateless(t, srv, statelessRequest(t, statelessBody(t, 1, "resources/templates/list", nil)))
	if w.Code != http.StatusOK || resp.Error != nil {
		t.Fatalf("resources/templates/list: %d %+v", w.Code, resp.Error)
	}
	var result ResourceTemplatesListResult
	if err := json.Unmarshal(resp.Result, &result); err != nil {
		t.Fatal(err)
	}
	if result.ResultType != ResultTypeComplete || result.TTLMs == nil || result.CacheScope != CacheScopePrivate {
		t.Errorf("templates list must carry the stateless result fields, got %+v", result.StatelessResultFields)
	}
	if !strings.Contains(string(resp.Result), `"resourceTemplates":[]`) {
		t.Errorf("empty template set must marshal as an array, got %s", resp.Result)
	}
}

func TestStateless_ToolsListEmptyIsArray(t *testing.T) {
	// The spec requires tools to be an array; a nil slice marshaling as
	// JSON null reads as a failed call to conformance clients.
	srv := NewStreamableHTTPServer(NewGateway(), nil)
	w, resp := doStateless(t, srv, statelessRequest(t, statelessBody(t, 1, "tools/list", nil)))
	if w.Code != http.StatusOK || resp.Error != nil {
		t.Fatalf("tools/list: %d %+v", w.Code, resp.Error)
	}
	if !strings.Contains(string(resp.Result), `"tools":[]`) {
		t.Errorf("empty tool set must marshal as an array, got %s", resp.Result)
	}
}

func TestStateless_RemovedMethodsAre404(t *testing.T) {
	srv := NewStreamableHTTPServer(NewGateway(), nil)
	for _, method := range []string{"ping", "logging/setLevel", "initialize", "resources/subscribe", "no/such/method"} {
		t.Run(method, func(t *testing.T) {
			w, resp := doStateless(t, srv, statelessRequest(t, statelessBody(t, 1, method, nil)))
			if w.Code != http.StatusNotFound {
				t.Fatalf("expected 404, got %d", w.Code)
			}
			if resp.Error == nil || resp.Error.Code != jsonrpc.MethodNotFound {
				t.Fatalf("expected -32601, got %+v", resp.Error)
			}
		})
	}
}

func TestStateless_NotificationAccepted(t *testing.T) {
	srv := NewStreamableHTTPServer(NewGateway(), nil)
	w, _ := doStateless(t, srv, statelessRequest(t, statelessBody(t, nil, "notifications/whatever", nil)))
	if w.Code != http.StatusAccepted {
		t.Fatalf("expected 202, got %d", w.Code)
	}
	if w.Body.Len() != 0 {
		t.Errorf("notification acknowledgment must have no body, got %s", w.Body.String())
	}
}

func TestStateless_GetAndDeleteAre405(t *testing.T) {
	srv := NewStreamableHTTPServer(NewGateway(), nil)
	for _, method := range []string{http.MethodGet, http.MethodDelete} {
		r := loopbackRequest(method, "/mcp", nil)
		r.Header.Set("MCP-Protocol-Version", StatelessProtocolVersion)
		w := httptest.NewRecorder()
		srv.ServeHTTP(w, r)
		if w.Code != http.StatusMethodNotAllowed {
			t.Errorf("%s with stateless version: expected 405, got %d", method, w.Code)
		}
	}
}

func TestStateless_LegacySessionFlowUnchanged(t *testing.T) {
	// A handshake-era client on the same endpoint keeps its full flow.
	srv := NewStreamableHTTPServer(NewGateway(), nil)
	sessionID := initializeStreamable(t, srv)
	resp := streamablePost(t, srv, sessionID, "tools/list", nil)
	if resp.Error != nil {
		t.Fatalf("legacy tools/list failed: %+v", resp.Error)
	}
	// Legacy results must not grow stateless fields.
	if strings.Contains(string(resp.Result), "resultType") {
		t.Errorf("legacy result carries stateless fields: %s", resp.Result)
	}
}

func TestStateless_MRTRForeignRequestStateRejected(t *testing.T) {
	srv := NewStreamableHTTPServer(NewGateway(), nil)
	params := map[string]any{
		"name":         "srv__echo",
		"arguments":    map[string]any{},
		"requestState": "not-a-gridctl-envelope",
	}
	w, resp := doStateless(t, srv, statelessRequest(t, statelessBody(t, 1, "tools/call", params)))
	if w.Code != http.StatusOK || resp.Error == nil || resp.Error.Code != jsonrpc.InvalidParams {
		t.Fatalf("foreign requestState must be rejected with -32602, got %d %+v", w.Code, resp.Error)
	}
}

// taskCapableFake builds a stateless-era downstream client declaring
// the tasks extension whose transport relays tasks methods verbatim.
func taskCapableFake(name string) *RPCClient {
	ft := &fakeTransport{
		callFn: func(_ context.Context, method string, params any, result any) error {
			if raw, ok := result.(*json.RawMessage); ok {
				*raw = json.RawMessage(`{"resultType":"complete","task":{"taskId":"t1","status":"working","echoedMethod":"` + method + `"}}`)
			}
			return nil
		},
	}
	r := newFakeRPCClient(name, ft)
	r.SetEra(EraStateless)
	r.SetDownstreamCapabilities(Capabilities{
		Extensions: map[string]json.RawMessage{TasksExtensionID: json.RawMessage(`{}`)},
	})
	return r
}

func TestStateless_TasksProxyRelaysToSingleCapableServer(t *testing.T) {
	g := NewGateway()
	g.Router().AddClient(taskCapableFake("tasky"))
	srv := NewStreamableHTTPServer(g, nil)

	w, resp := doStateless(t, srv, statelessRequest(t, statelessBody(t, 1, "tasks/get", map[string]any{"taskId": "t1"})))
	if w.Code != http.StatusOK || resp.Error != nil {
		t.Fatalf("tasks/get: %d %+v", w.Code, resp.Error)
	}
	if !strings.Contains(string(resp.Result), `"echoedMethod":"tasks/get"`) {
		t.Fatalf("result not relayed verbatim: %s", resp.Result)
	}
	_, resp = doStateless(t, srv, statelessRequest(t, statelessBody(t, 2, "server/discover", nil)))
	if !strings.Contains(string(resp.Result), `"`+TasksExtensionID+`":{}`) {
		t.Errorf("discover must advertise the tasks extension for the single visible server: %s", resp.Result)
	}
	if !containsString(g.DeclaredExtensions(), TasksExtensionID) {
		t.Fatalf("DeclaredExtensions = %v, want Tasks listed", g.DeclaredExtensions())
	}
}

func TestStateless_TasksAmbiguousWithTwoCapableServers(t *testing.T) {
	g := NewGateway()
	g.Router().AddClient(taskCapableFake("tasky1"))
	g.Router().AddClient(taskCapableFake("tasky2"))
	srv := NewStreamableHTTPServer(g, nil)

	w, resp := doStateless(t, srv, statelessRequest(t, statelessBody(t, 1, "tasks/get", map[string]any{"taskId": "t1"})))
	if w.Code != http.StatusOK || resp.Error == nil || !strings.Contains(resp.Error.Message, "multiple servers") {
		t.Fatalf("expected ambiguity error, got %d %+v", w.Code, resp.Error)
	}
	_, resp = doStateless(t, srv, statelessRequest(t, statelessBody(t, 2, "server/discover", nil)))
	if strings.Contains(string(resp.Result), TasksExtensionID) {
		t.Errorf("discover must not advertise the tasks extension with two visible servers: %s", resp.Result)
	}
	if !containsString(g.DeclaredExtensions(), TasksExtensionID) {
		t.Fatalf("DeclaredExtensions = %v, want Tasks listed with two declaring servers", g.DeclaredExtensions())
	}
}

func TestSessionEntries(t *testing.T) {
	srv := NewStreamableHTTPServer(NewGateway(), nil)
	sessionID := initializeStreamable(t, srv)

	entries := srv.SessionEntries()
	if len(entries) != 1 {
		t.Fatalf("expected 1 entry, got %d", len(entries))
	}
	if entries[0].ID != sessionID {
		t.Errorf("entry ID = %q, want %q", entries[0].ID, sessionID)
	}
	if entries[0].Generation != string(EraHandshake) {
		t.Errorf("generation = %q, want handshake", entries[0].Generation)
	}
	if entries[0].ProtocolVersion == "" {
		t.Error("entry must carry the negotiated protocol version")
	}
	// Client identity rides along so status surfaces can attribute the
	// session to a linked client.
	if entries[0].ClientName != "test-client" || entries[0].ClientVersion != "1.0" {
		t.Errorf("clientInfo = %q/%q, want test-client/1.0", entries[0].ClientName, entries[0].ClientVersion)
	}
	if entries[0].AccessID != "test-client" {
		t.Errorf("accessId = %q, want normalized test-client", entries[0].AccessID)
	}
}

// TestExpiredSessionPostReturns404 pins the expiry contract: a POST on
// a session the gateway manager has reaped must 404 (so the client
// re-initializes) and prune the orphaned transport record, never serve
// unattributed traffic that no status surface counts.
func TestExpiredSessionPostReturns404(t *testing.T) {
	g := NewGateway()
	srv := NewStreamableHTTPServer(g, nil)
	id := initializeStreamable(t, srv)
	if removed := g.Sessions().Cleanup(0); removed != 1 {
		t.Fatalf("cleanup removed %d, want 1", removed)
	}

	body, _ := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": 1, "method": "tools/list"})
	req := loopbackRequest(http.MethodPost, "/mcp", bytes.NewReader(body))
	req.Header.Set("Mcp-Session-Id", id)
	w := httptest.NewRecorder()
	srv.ServeHTTP(w, req)

	if w.Code != http.StatusNotFound {
		t.Fatalf("expired POST = %d, want 404: %s", w.Code, w.Body.String())
	}
	if ids := srv.SessionIDs(); len(ids) != 0 {
		t.Errorf("expired transport record must be pruned, still holds %v", ids)
	}
}

// TestSessionEntries_AgreesWithGatewayAfterCleanup pins the count
// reconciliation contract: the transport listing must exclude (and tear
// down) sessions the gateway's SessionManager has reaped, so the status
// bar's Gateway.SessionCount and /api/sessions can never diverge — the
// 7-vs-21 failure mode where crashed clients never send the graceful
// DELETE and the transport map grew forever.
func TestSessionEntries_AgreesWithGatewayAfterCleanup(t *testing.T) {
	g := NewGateway()
	srv := NewStreamableHTTPServer(g, nil)
	initializeStreamable(t, srv)
	initializeStreamable(t, srv)

	if got, want := srv.SessionCount(), g.SessionCount(); got != want || got != 2 {
		t.Fatalf("before cleanup: transport %d, gateway %d, want both 2", got, want)
	}

	// Reap everything from the authoritative manager (age 0 expires all),
	// simulating idle sessions whose clients vanished without a DELETE.
	if removed := g.Sessions().Cleanup(0); removed != 2 {
		t.Fatalf("cleanup removed %d, want 2", removed)
	}

	entries := srv.SessionEntries()
	if len(entries) != 0 {
		t.Fatalf("entries after cleanup = %d, want 0 (orphans must not be listed)", len(entries))
	}
	if got, want := srv.SessionCount(), g.SessionCount(); got != want || got != 0 {
		t.Errorf("after cleanup: transport %d, gateway %d, want both 0", got, want)
	}
	// The orphaned transport records were lazily torn down, not merely hidden.
	if ids := srv.SessionIDs(); len(ids) != 0 {
		t.Errorf("transport map still holds %d orphans: %v", len(ids), ids)
	}
}

func TestStateless_TasksWithoutCapableServer(t *testing.T) {
	srv := NewStreamableHTTPServer(NewGateway(), nil)
	w, resp := doStateless(t, srv, statelessRequest(t, statelessBody(t, 1, "tasks/get", map[string]any{"taskId": "t1"})))
	if w.Code != http.StatusOK || resp.Error == nil {
		t.Fatalf("tasks/get with no capable server must error, got %d %+v", w.Code, resp.Error)
	}
	if !strings.Contains(resp.Error.Message, TasksExtensionID) {
		t.Errorf("error should name the extension: %s", resp.Error.Message)
	}
}

func TestStateless_ResourcesReadUsesGatewayOwnedCacheMeta(t *testing.T) {
	// Skill resources are gateway-owned: their cache lifetime must not
	// inherit the downstream tool fleet's aggregate, where one legacy
	// tool server pins everything to uncacheable.
	ctrl := gomock.NewController(t)
	g := NewGateway()
	mock := setupMockAgentClient(ctrl, "registry", nil)
	g.Router().AddClient(&promptProviderClient{
		AgentClient: mock,
		prompts:     []PromptData{{Name: "demo", Content: "body"}},
	})
	srv := NewStreamableHTTPServer(g, nil)

	w, resp := doStateless(t, srv, statelessRequest(t, statelessBody(t, 1, "resources/read",
		map[string]any{"uri": "skills://registry/demo"})))
	if w.Code != http.StatusOK || resp.Error != nil {
		t.Fatalf("resources/read: %d %+v", w.Code, resp.Error)
	}
	var result ResourcesReadResult
	if err := json.Unmarshal(resp.Result, &result); err != nil {
		t.Fatal(err)
	}
	if result.ResultType != ResultTypeComplete || result.TTLMs == nil ||
		*result.TTLMs != skillResourceTTLMs || result.CacheScope != CacheScopePrivate {
		t.Errorf("read cache meta = %+v, want gateway-owned %d/private", result.StatelessResultFields, skillResourceTTLMs)
	}
}

func TestStateless_ResourcesReadNotFoundCarriesURI(t *testing.T) {
	// SEP-2164: not-found is -32602 and the error data carries the
	// requested URI.
	srv := NewStreamableHTTPServer(NewGateway(), nil)
	w, resp := doStateless(t, srv, statelessRequest(t, statelessBody(t, 1, "resources/read",
		map[string]any{"uri": "skills://registry/missing"})))
	if w.Code != http.StatusOK || resp.Error == nil || resp.Error.Code != jsonrpc.InvalidParams {
		t.Fatalf("expected -32602, got %d %+v", w.Code, resp.Error)
	}
	data, _ := json.Marshal(resp.Error.Data)
	if !strings.Contains(string(data), "skills://registry/missing") {
		t.Errorf("error data must carry the requested URI, got %s", data)
	}
}

func TestStateless_SkillListsUseGatewayOwnedCacheMeta(t *testing.T) {
	// prompts/list, resources/list, and resources/templates/list are
	// the same gateway-owned registry surface resources/read serves;
	// their cache metadata must match it, not the downstream fleet's
	// aggregate, or clients see skill content cacheable for 60s while
	// the skill list reads uncacheable.
	srv := NewStreamableHTTPServer(NewGateway(), nil)
	for _, method := range []string{"prompts/list", "resources/list", "resources/templates/list"} {
		t.Run(method, func(t *testing.T) {
			w, resp := doStateless(t, srv, statelessRequest(t, statelessBody(t, 1, method, nil)))
			if w.Code != http.StatusOK || resp.Error != nil {
				t.Fatalf("%s: %d %+v", method, w.Code, resp.Error)
			}
			var fields StatelessResultFields
			if err := json.Unmarshal(resp.Result, &fields); err != nil {
				t.Fatal(err)
			}
			if fields.ResultType != ResultTypeComplete || fields.TTLMs == nil ||
				*fields.TTLMs != skillResourceTTLMs || fields.CacheScope != CacheScopePrivate {
				t.Errorf("%s cache meta = %+v, want gateway-owned %d/private", method, fields, skillResourceTTLMs)
			}
		})
	}
}

func TestStateless_WhitelistHiddenToolIsUnknown(t *testing.T) {
	g, c := newWhitelistGateway(t)
	srv := NewStreamableHTTPServer(g, nil)

	assertUnknown := func(t *testing.T, name string, r *http.Request) {
		t.Helper()
		before := len(c.called)
		w, resp := doStateless(t, srv, r)
		if w.Code != http.StatusOK || resp.Error == nil || resp.Error.Code != jsonrpc.InvalidParams {
			t.Fatalf("%s: expected -32602, got %d %+v", name, w.Code, resp.Error)
		}
		if resp.Error.Message != "Unknown tool: "+name {
			t.Fatalf("%s message = %q", name, resp.Error.Message)
		}
		if resp.Result != nil {
			t.Fatalf("%s returned a result: %s", name, resp.Result)
		}
		if len(c.called) != before {
			t.Fatalf("%s reached downstream: %v", name, c.called)
		}
	}

	call := func(name string) *http.Request {
		return statelessRequest(t, statelessBody(t, 1, "tools/call", map[string]any{
			"name":      name,
			"arguments": map[string]any{},
		}))
	}

	t.Run("hidden", func(t *testing.T) {
		assertUnknown(t, "alpha__read_secret", call("alpha__read_secret"))
	})
	t.Run("nonexistent", func(t *testing.T) {
		assertUnknown(t, "alpha__missing", call("alpha__missing"))
	})
	t.Run("group", func(t *testing.T) {
		r := call("alpha__read_secret")
		r = r.WithContext(WithGroup(r.Context(), "grp"))
		assertUnknown(t, "alpha__read_secret", r)
	})
	t.Run("code mode on", func(t *testing.T) {
		g.SetCodeMode(5 * time.Second)
		assertUnknown(t, "alpha__read_secret", call("alpha__read_secret"))
	})
	t.Run("visible", func(t *testing.T) {
		before := len(c.called)
		w, resp := doStateless(t, srv, call("alpha__list_paths"))
		if w.Code != http.StatusOK || resp.Error != nil {
			t.Fatalf("visible call: %d %+v", w.Code, resp.Error)
		}
		var result ToolCallResult
		if err := json.Unmarshal(resp.Result, &result); err != nil {
			t.Fatal(err)
		}
		if result.IsError {
			t.Fatalf("visible call errored: %+v", result)
		}
		if len(c.called) != before+1 || c.called[len(c.called)-1] != "list_paths" {
			t.Fatalf("visible call did not reach downstream: %v", c.called)
		}
	})
}

// taskRelayLog records which downstream fake received a relayed call.
type taskRelayLog struct {
	calls []string
}

func (l *taskRelayLog) add(server, method string) {
	l.calls = append(l.calls, server+" "+method)
}

// recordingTaskFake is taskCapableFake with one tool and a call log.
// Group membership reads the router's prefixed-name map, which only
// RefreshTools fills, so group tests must call RefreshTools after
// AddClient. The profile path does not consult this tool list.
func recordingTaskFake(name string, log *taskRelayLog) *RPCClient {
	ft := &fakeTransport{
		callFn: func(_ context.Context, method string, _ any, result any) error {
			if log != nil {
				log.add(name, method)
			}
			if raw, ok := result.(*json.RawMessage); ok {
				body, err := json.Marshal(map[string]any{
					"resultType": "complete",
					"task": map[string]any{
						"taskId":       "t1",
						"status":       "working",
						"echoedMethod": method,
						"server":       name,
					},
				})
				if err != nil {
					return err
				}
				*raw = body
			}
			return nil
		},
	}
	r := newFakeRPCClient(name, ft)
	r.SetEra(EraStateless)
	r.SetDownstreamCapabilities(Capabilities{
		Extensions: map[string]json.RawMessage{TasksExtensionID: json.RawMessage(`{}`)},
	})
	r.SetTools([]Tool{{Name: "echo", InputSchema: json.RawMessage(`{"type":"object"}`)}})
	return r
}

func taskMethods() []string {
	return []string{"tasks/get", "tasks/update", "tasks/cancel"}
}

func taskRequest(t *testing.T, method, clientID, group string) *http.Request {
	t.Helper()
	r := statelessRequest(t, statelessBody(t, 1, method, map[string]any{"taskId": "t1"}))
	if clientID != "" {
		r.Header.Set(ClientAccessIDHeader, clientID)
	}
	if group != "" {
		r = r.WithContext(WithGroup(r.Context(), group))
	}
	return r
}

func statelessRaw(t *testing.T, srv *StreamableHTTPServer, r *http.Request) (int, string) {
	t.Helper()
	w := httptest.NewRecorder()
	srv.ServeHTTP(w, r)
	return w.Code, w.Body.String()
}

func noTaskServerBody(t *testing.T, method string) (int, string) {
	t.Helper()
	srv := NewStreamableHTTPServer(NewGateway(), nil)
	return statelessRaw(t, srv, taskRequest(t, method, "", ""))
}

func TestStateless_TaskRelayHonorsClientProfile(t *testing.T) {
	g := NewGateway()
	log := &taskRelayLog{}
	g.Router().AddClient(recordingTaskFake("tasky", log))
	g.SetClientAccessPolicy(NewClientAccessPolicy(&ClientAccessSpec{
		Default: "deny",
		Profiles: map[string]ClientProfileSpec{
			"allowed": {Servers: []string{"tasky"}},
		},
	}))
	srv := NewStreamableHTTPServer(g, nil)

	for _, method := range taskMethods() {
		t.Run(method+" outsider", func(t *testing.T) {
			before := len(log.calls)
			gotCode, gotBody := statelessRaw(t, srv, taskRequest(t, method, "outsider", ""))
			wantCode, wantBody := noTaskServerBody(t, method)
			if gotCode != wantCode || gotBody != wantBody {
				t.Fatalf("outsider refusal differs from a gateway with no task server:\n got %d %s\nwant %d %s", gotCode, gotBody, wantCode, wantBody)
			}
			if len(log.calls) != before {
				t.Fatalf("refused caller reached downstream: %v", log.calls)
			}
		})
		t.Run(method+" allowed", func(t *testing.T) {
			before := len(log.calls)
			w, resp := doStateless(t, srv, taskRequest(t, method, "allowed", ""))
			if w.Code != http.StatusOK || resp.Error != nil {
				t.Fatalf("allowed %s: %d %+v", method, w.Code, resp.Error)
			}
			if !strings.Contains(string(resp.Result), `"server":"tasky"`) || !strings.Contains(string(resp.Result), `"echoedMethod":"`+method+`"`) {
				t.Fatalf("result not relayed: %s", resp.Result)
			}
			if len(log.calls) != before+1 || log.calls[len(log.calls)-1] != "tasky "+method {
				t.Fatalf("allowed call log = %v", log.calls)
			}
		})
	}
}

func TestStateless_TaskRelayHonorsGroup(t *testing.T) {
	g := NewGateway()
	log := &taskRelayLog{}
	g.Router().AddClient(recordingTaskFake("tasky", log))
	g.Router().RefreshTools()
	g.SetGroupPolicy(NewGroupPolicy(GroupsSpec{
		"in":  {Tools: []string{"tasky__echo"}},
		"out": {Tools: []string{"other__echo"}},
	}))
	srv := NewStreamableHTTPServer(g, nil)

	for _, method := range taskMethods() {
		t.Run(method+" excluded", func(t *testing.T) {
			before := len(log.calls)
			gotCode, gotBody := statelessRaw(t, srv, taskRequest(t, method, "", "out"))
			wantCode, wantBody := noTaskServerBody(t, method)
			if gotCode != wantCode || gotBody != wantBody {
				t.Fatalf("group refusal differs from a gateway with no task server:\n got %d %s\nwant %d %s", gotCode, gotBody, wantCode, wantBody)
			}
			if len(log.calls) != before {
				t.Fatalf("excluded group reached downstream: %v", log.calls)
			}
		})
		t.Run(method+" included", func(t *testing.T) {
			before := len(log.calls)
			w, resp := doStateless(t, srv, taskRequest(t, method, "", "in"))
			if w.Code != http.StatusOK || resp.Error != nil {
				t.Fatalf("included %s: %d %+v", method, w.Code, resp.Error)
			}
			if !strings.Contains(string(resp.Result), `"server":"tasky"`) {
				t.Fatalf("included group did not relay: %s", resp.Result)
			}
			if len(log.calls) != before+1 {
				t.Fatalf("included group call log = %v", log.calls)
			}
		})
	}
}

func TestStateless_TaskRelayUsesPrincipalAlias(t *testing.T) {
	// Exact raw-subject alias precedence matches tools/call. A profile
	// keyed by the normalized subject would hide tasky; the principal
	// must win that race. A different subject is refused.
	g := NewGateway()
	log := &taskRelayLog{}
	g.Router().AddClient(recordingTaskFake("tasky", log))
	g.SetClientAccessPolicy(NewClientAccessPolicy(&ClientAccessSpec{
		Default: "deny",
		Profiles: map[string]ClientProfileSpec{
			"alice":                          {Aliases: []string{testPrincipal}, Servers: []string{"tasky"}},
			NormalizeClientID(testPrincipal): {Servers: []string{"hidden"}},
			"cursor":                         {Servers: []string{"hidden"}},
		},
	}))
	srv := NewStreamableHTTPServer(g, nil)

	allowed := taskRequest(t, "tasks/get", "cursor", "")
	allowed = allowed.WithContext(WithPrincipal(allowed.Context(), testPrincipal))
	w, resp := doStateless(t, srv, allowed)
	if w.Code != http.StatusOK || resp.Error != nil || !strings.Contains(string(resp.Result), `"server":"tasky"`) {
		t.Fatalf("principal alias must relay: %d %+v %s", w.Code, resp.Error, resp.Result)
	}
	if len(log.calls) != 1 || log.calls[0] != "tasky tasks/get" {
		t.Fatalf("principal call log = %v", log.calls)
	}

	other := taskRequest(t, "tasks/get", "cursor", "")
	other = other.WithContext(WithPrincipal(other.Context(), "Bob+/Subject="))
	before := len(log.calls)
	gotCode, gotBody := statelessRaw(t, srv, other)
	wantCode, wantBody := noTaskServerBody(t, "tasks/get")
	if gotCode != wantCode || gotBody != wantBody {
		t.Fatalf("other principal differs from no task server:\n got %d %s\nwant %d %s", gotCode, gotBody, wantCode, wantBody)
	}
	if len(log.calls) != before {
		t.Fatalf("other principal reached downstream: %v", log.calls)
	}
}

func TestStateless_TaskDiscoverScopedToCaller(t *testing.T) {
	g := NewGateway()
	g.Router().AddClient(taskCapableFake("tasky"))
	srv := NewStreamableHTTPServer(g, nil)

	_, openDiscover := statelessRaw(t, srv, statelessRequest(t, statelessBody(t, 1, "server/discover", nil)))
	openExtensions := append([]string(nil), g.DeclaredExtensions()...)
	if !strings.Contains(openDiscover, `"`+TasksExtensionID+`":{}`) {
		t.Fatalf("discover did not advertise tasks to a caller who sees the task server: %s", openDiscover)
	}
	if !containsString(openExtensions, TasksExtensionID) {
		t.Fatalf("DeclaredExtensions = %v, want Tasks listed", openExtensions)
	}

	g.SetClientAccessPolicy(NewClientAccessPolicy(&ClientAccessSpec{Default: "deny"}))
	outsider := statelessRequest(t, statelessBody(t, 1, "server/discover", nil))
	outsider.Header.Set(ClientAccessIDHeader, "outsider")
	_, deniedDiscover := statelessRaw(t, srv, outsider)
	if deniedDiscover == openDiscover {
		t.Fatalf("server/discover did not change for a caller who cannot see the task server: %s", deniedDiscover)
	}
	if strings.Contains(deniedDiscover, TasksExtensionID) {
		t.Fatalf("discover advertised tasks to a caller who cannot see the task server: %s", deniedDiscover)
	}
	if !strings.Contains(deniedDiscover, `"cacheScope":"private"`) {
		t.Fatalf("a scoped caller's discover result must not be public: %s", deniedDiscover)
	}
	deniedExtensions := g.DeclaredExtensions()
	if len(deniedExtensions) != len(openExtensions) {
		t.Fatalf("DeclaredExtensions = %v, want %v", deniedExtensions, openExtensions)
	}
	for i := range openExtensions {
		if deniedExtensions[i] != openExtensions[i] {
			t.Fatalf("DeclaredExtensions = %v, want %v", deniedExtensions, openExtensions)
		}
	}
}

func TestStateless_TaskRelayCountsAfterVisibilityFilter(t *testing.T) {
	g := NewGateway()
	log1 := &taskRelayLog{}
	log2 := &taskRelayLog{}
	g.Router().AddClient(recordingTaskFake("tasky1", log1))
	g.Router().AddClient(recordingTaskFake("tasky2", log2))
	g.SetClientAccessPolicy(NewClientAccessPolicy(&ClientAccessSpec{
		Default: "deny",
		Profiles: map[string]ClientProfileSpec{
			"one":  {Servers: []string{"tasky1"}},
			"two":  {Servers: []string{"tasky2"}},
			"both": {Servers: []string{"tasky1", "tasky2"}},
		},
	}))
	srv := NewStreamableHTTPServer(g, nil)

	w, resp := doStateless(t, srv, taskRequest(t, "tasks/get", "one", ""))
	if w.Code != http.StatusOK || resp.Error != nil || !strings.Contains(string(resp.Result), `"server":"tasky1"`) {
		t.Fatalf("caller who sees one server: %d %+v %s", w.Code, resp.Error, resp.Result)
	}
	if len(log1.calls) != 1 || len(log2.calls) != 0 {
		t.Fatalf("routed to the wrong server: %v %v", log1.calls, log2.calls)
	}

	w, resp = doStateless(t, srv, taskRequest(t, "tasks/update", "two", ""))
	if w.Code != http.StatusOK || resp.Error != nil || !strings.Contains(string(resp.Result), `"server":"tasky2"`) {
		t.Fatalf("caller who sees the other server: %d %+v %s", w.Code, resp.Error, resp.Result)
	}
	if len(log2.calls) != 1 {
		t.Fatalf("second visible server was not used: %v", log2.calls)
	}

	ambiguous := NewStreamableHTTPServer(func() *Gateway {
		ag := NewGateway()
		ag.Router().AddClient(taskCapableFake("tasky1"))
		ag.Router().AddClient(taskCapableFake("tasky2"))
		return ag
	}(), nil)
	before1, before2 := len(log1.calls), len(log2.calls)
	_, wantAmbiguous := statelessRaw(t, ambiguous, taskRequest(t, "tasks/cancel", "", ""))
	gotCode, gotBody := statelessRaw(t, srv, taskRequest(t, "tasks/cancel", "both", ""))
	if gotCode != http.StatusOK || gotBody != wantAmbiguous || !strings.Contains(gotBody, "multiple servers") {
		t.Fatalf("two visible servers:\n got %d %s\nwant %d %s", gotCode, gotBody, http.StatusOK, wantAmbiguous)
	}
	if len(log1.calls) != before1 || len(log2.calls) != before2 {
		t.Fatalf("ambiguous caller reached downstream: %v %v", log1.calls, log2.calls)
	}

	gotCode, gotBody = statelessRaw(t, srv, taskRequest(t, "tasks/get", "outsider", ""))
	wantCode, wantBody := noTaskServerBody(t, "tasks/get")
	if gotCode != wantCode || gotBody != wantBody || strings.Contains(gotBody, "multiple servers") {
		t.Fatalf("caller who sees neither must match no-server, not multiple:\n got %d %s\nwant %d %s", gotCode, gotBody, wantCode, wantBody)
	}
	if len(log1.calls) != before1 || len(log2.calls) != before2 {
		t.Fatalf("hidden fleet reached downstream: %v %v", log1.calls, log2.calls)
	}
}

func TestMcpNameForRequest_TaskMethods(t *testing.T) {
	params := json.RawMessage(`{"taskId":"t1"}`)
	for _, method := range taskMethods() {
		if got := mcpNameForRequest(method, params); got != "t1" {
			t.Errorf("%s = %q, want t1", method, got)
		}
	}
	if got := mcpNameForRequest("tasks/get", json.RawMessage(`{}`)); got != "" {
		t.Errorf("missing taskId = %q, want empty", got)
	}
	if got := mcpNameForRequest("tools/list", params); got != "" {
		t.Errorf("tools/list = %q, want empty", got)
	}
}

func TestStateless_EncodedTaskIDValidates(t *testing.T) {
	// A non-ASCII task id is sentinel-encoded. A matching header must
	// validate and the call must be relayed.
	g := NewGateway()
	log := &taskRelayLog{}
	g.Router().AddClient(recordingTaskFake("tasky", log))
	srv := NewStreamableHTTPServer(g, nil)
	const taskID = "tâche"
	r := statelessRequest(t, statelessBody(t, 1, "tasks/get", map[string]any{"taskId": taskID}))
	if got := r.Header.Get(headerMcpName); got == taskID || !strings.HasPrefix(got, headerSentinelPrefix) {
		t.Fatalf("non-ASCII task id must travel as a sentinel, got %q", got)
	}
	w, resp := doStateless(t, srv, r)
	if w.Code != http.StatusOK || resp.Error != nil {
		t.Fatalf("sentinel-encoded matching task id: %d %+v", w.Code, resp.Error)
	}
	if !strings.Contains(string(resp.Result), `"server":"tasky"`) || !strings.Contains(string(resp.Result), `"echoedMethod":"tasks/get"`) {
		t.Fatalf("encoded task id was not relayed: %s", resp.Result)
	}
	if len(log.calls) != 1 || log.calls[0] != "tasky tasks/get" {
		t.Fatalf("call log = %v, want one relay", log.calls)
	}
}

func TestClient_TaskMethodsCarryMcpName(t *testing.T) {
	var mu sync.Mutex
	var hits []string
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req jsonrpc.Request
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			t.Errorf("decode request: %v", err)
			return
		}
		mu.Lock()
		hits = append(hits, req.Method+" "+r.Header.Get(headerMcpName))
		mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(jsonrpc.NewSuccessResponse(req.ID, map[string]any{"ok": true}))
	}))
	defer ts.Close()

	c := NewClient("tasky", ts.URL)
	c.SetEra(EraStateless)
	c.setProtocolVersion(StatelessProtocolVersion)
	for _, method := range taskMethods() {
		if _, err := c.RelayRaw(context.Background(), method, json.RawMessage(`{"taskId":"t1"}`)); err != nil {
			t.Fatalf("%s: %v", method, err)
		}
	}
	if _, err := c.RelayRaw(context.Background(), "tasks/get", json.RawMessage(`{"taskId":"tâche"}`)); err != nil {
		t.Fatalf("encoded task id: %v", err)
	}

	mu.Lock()
	defer mu.Unlock()
	want := []string{
		"tasks/get t1",
		"tasks/update t1",
		"tasks/cancel t1",
		"tasks/get " + encodeHeaderValue("tâche"),
	}
	if len(hits) != len(want) {
		t.Fatalf("outbound hits = %v, want %v", hits, want)
	}
	for i := range want {
		if hits[i] != want[i] {
			t.Errorf("hit %d = %q, want %q", i, hits[i], want[i])
		}
	}
}
