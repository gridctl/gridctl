//go:build integration

package integration

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gridctl/gridctl/internal/api"
	"github.com/gridctl/gridctl/pkg/jsonrpc"
	"github.com/gridctl/gridctl/pkg/mcp"
)

// taskRelayFixture is a real stateless HTTP peer. Registration probes it
// with server/discover and tools/list; only tasks/* hits are evidence of
// a relay. The stock mock cannot stand in: it advertises no tasks
// extension and answers tasks/* with HTTP 404.
type taskRelayFixture struct {
	mu   sync.Mutex
	hits []taskRelayHit
}

type taskRelayHit struct {
	method  string
	mcpName string
}

func (f *taskRelayFixture) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	body, err := io.ReadAll(r.Body)
	if err != nil {
		http.Error(w, "read", http.StatusBadRequest)
		return
	}
	var req jsonrpc.Request
	if err := json.Unmarshal(body, &req); err != nil {
		http.Error(w, "json", http.StatusBadRequest)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	switch req.Method {
	case "server/discover":
		_ = json.NewEncoder(w).Encode(jsonrpc.NewSuccessResponse(req.ID, mcp.DiscoverResult{
			ResultType:        mcp.ResultTypeComplete,
			SupportedVersions: []string{statelessVersion},
			Capabilities: mcp.Capabilities{
				Tools: &mcp.ToolsCapability{},
				Extensions: map[string]json.RawMessage{
					mcp.TasksExtensionID: json.RawMessage(`{}`),
				},
			},
			CacheScope: mcp.CacheScopePrivate,
			Meta: map[string]any{
				"io.modelcontextprotocol/serverInfo": map[string]any{"name": "tasky", "version": "1"},
			},
		}))
	case "tools/list":
		_ = json.NewEncoder(w).Encode(jsonrpc.NewSuccessResponse(req.ID, mcp.ToolsListResult{
			Tools: []mcp.Tool{{Name: "echo", InputSchema: json.RawMessage(`{"type":"object"}`)}},
		}))
	case "tasks/get", "tasks/update", "tasks/cancel":
		f.mu.Lock()
		f.hits = append(f.hits, taskRelayHit{method: req.Method, mcpName: r.Header.Get("Mcp-Name")})
		f.mu.Unlock()
		var params struct {
			TaskID string `json:"taskId"`
		}
		_ = json.Unmarshal(req.Params, &params)
		_ = json.NewEncoder(w).Encode(jsonrpc.NewSuccessResponse(req.ID, map[string]any{
			"resultType": "complete",
			"task":       map[string]any{"taskId": params.TaskID, "status": "working", "echoedMethod": req.Method},
		}))
	default:
		_ = json.NewEncoder(w).Encode(jsonrpc.NewSuccessResponse(req.ID, map[string]any{}))
	}
}

func (f *taskRelayFixture) snapshot() []taskRelayHit {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := make([]taskRelayHit, len(f.hits))
	copy(out, f.hits)
	return out
}

// postTaskStateless sends one stateless request. Task methods carry
// Mcp-Name from params.taskId; without that header the gateway rejects
// the request before the scope check runs.
func postTaskStateless(t *testing.T, client *http.Client, endpoint, clientID, method, taskID string) (int, map[string]any) {
	t.Helper()
	params := map[string]any{
		"_meta": map[string]any{
			"io.modelcontextprotocol/protocolVersion":    statelessVersion,
			"io.modelcontextprotocol/clientInfo":         map[string]any{"name": "task-driver", "version": "1.0"},
			"io.modelcontextprotocol/clientCapabilities": map[string]any{},
		},
	}
	if taskID != "" {
		params["taskId"] = taskID
	}
	body, err := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": 1, "method": method, "params": params})
	if err != nil {
		t.Fatal(err)
	}
	req, err := http.NewRequest(http.MethodPost, endpoint, bytes.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("MCP-Protocol-Version", statelessVersion)
	req.Header.Set("Mcp-Method", method)
	if taskID != "" && (method == "tasks/get" || method == "tasks/update" || method == "tasks/cancel") {
		req.Header.Set("Mcp-Name", taskID)
	}
	if clientID != "" {
		req.Header.Set(mcp.ClientAccessIDHeader, clientID)
	}
	resp, err := client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatal(err)
	}
	var decoded map[string]any
	if len(raw) > 0 {
		if err := json.Unmarshal(raw, &decoded); err != nil {
			t.Fatalf("decoding %d: %v: %s", resp.StatusCode, err, raw)
		}
	}
	return resp.StatusCode, decoded
}

func TestTaskRelay_ScopeAndMcpName(t *testing.T) {
	if testing.Short() {
		t.Skip("integration test")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	fixture := &taskRelayFixture{}
	downstream := httptest.NewServer(fixture)
	t.Cleanup(downstream.Close)

	gw := mcp.NewGateway()
	t.Cleanup(gw.Close)
	if err := gw.RegisterMCPServer(ctx, mcp.MCPServerConfig{
		Name:         "tasky",
		Transport:    mcp.TransportHTTP,
		Endpoint:     downstream.URL,
		External:     true,
		ReadyTimeout: 10 * time.Second,
	}); err != nil {
		t.Fatalf("register task server: %v", err)
	}
	gw.SetClientAccessPolicy(mcp.NewClientAccessPolicy(&mcp.ClientAccessSpec{
		Default: "deny",
		Profiles: map[string]mcp.ClientProfileSpec{
			"caller-a": {Servers: []string{"tasky"}},
		},
	}))
	gw.SetGroupPolicy(mcp.NewGroupPolicy(mcp.GroupsSpec{
		"included": {Servers: []string{"tasky"}},
		"excluded": {Servers: []string{"other"}},
	}))

	apiServer := httptest.NewServer(api.NewServer(gw, nil).Handler())
	t.Cleanup(apiServer.Close)
	client := apiServer.Client()

	emptyGW := mcp.NewGateway()
	t.Cleanup(emptyGW.Close)
	empty := httptest.NewServer(api.NewServer(emptyGW, nil).Handler())
	t.Cleanup(empty.Close)

	methods := []string{"tasks/get", "tasks/update", "tasks/cancel"}
	noServer := map[string]taskRefusal{}
	for _, method := range methods {
		code, body := postTaskStateless(t, empty.Client(), empty.URL+"/mcp", "", method, "task-none")
		if code != http.StatusOK {
			t.Fatalf("no-server %s: %d %v", method, code, body)
		}
		noServer[method] = taskRefusal{code: code, body: body}
	}

	afterRegister := fixture.snapshot()
	if len(afterRegister) != 0 {
		t.Fatalf("registration recorded task calls: %+v", afterRegister)
	}

	t.Run("caller A relays and stamps Mcp-Name", func(t *testing.T) {
		for _, method := range methods {
			taskID := "task-" + strings.TrimPrefix(method, "tasks/")
			before := len(fixture.snapshot())
			code, body := postTaskStateless(t, client, apiServer.URL+"/mcp", "caller-a", method, taskID)
			if code != http.StatusOK {
				t.Fatalf("%s: %d %v", method, code, body)
			}
			if body["error"] != nil {
				t.Fatalf("%s error: %v", method, body["error"])
			}
			raw, _ := json.Marshal(body["result"])
			if !bytes.Contains(raw, []byte(taskID)) || !bytes.Contains(raw, []byte(method)) {
				t.Fatalf("%s result = %s", method, raw)
			}
			hits := fixture.snapshot()
			if len(hits) != before+1 {
				t.Fatalf("%s hits = %+v", method, hits)
			}
			if hits[len(hits)-1].method != method || hits[len(hits)-1].mcpName != taskID {
				t.Fatalf("%s downstream hit = %+v", method, hits[len(hits)-1])
			}
		}
	})

	t.Run("caller B is refused and nothing is relayed", func(t *testing.T) {
		for _, method := range methods {
			before := fixture.snapshot()
			code, body := postTaskStateless(t, client, apiServer.URL+"/mcp", "caller-b", method, "hidden-"+method)
			if code != noServer[method].code || !jsonEqual(body, noServer[method].body) {
				t.Fatalf("%s refusal = %d %v, want %d %v", method, code, body, noServer[method].code, noServer[method].body)
			}
			if hits := fixture.snapshot(); !sameTaskHits(hits, before) {
				t.Fatalf("%s reached downstream: %+v", method, hits)
			}
		}
	})

	t.Run("excluding group refuses caller A", func(t *testing.T) {
		for _, method := range methods {
			before := fixture.snapshot()
			code, body := postTaskStateless(t, client, apiServer.URL+"/groups/excluded/mcp", "caller-a", method, "group-"+method)
			if code != noServer[method].code || !jsonEqual(body, noServer[method].body) {
				t.Fatalf("%s group refusal = %d %v, want %d %v", method, code, body, noServer[method].code, noServer[method].body)
			}
			if hits := fixture.snapshot(); !sameTaskHits(hits, before) {
				t.Fatalf("%s group reached downstream: %+v", method, hits)
			}
		}
	})

	t.Run("including group relays caller A", func(t *testing.T) {
		for _, method := range methods {
			taskID := "included-" + method
			before := len(fixture.snapshot())
			code, body := postTaskStateless(t, client, apiServer.URL+"/groups/included/mcp", "caller-a", method, taskID)
			if code != http.StatusOK || body["error"] != nil {
				t.Fatalf("%s included: %d %v", method, code, body)
			}
			hits := fixture.snapshot()
			if len(hits) != before+1 || hits[len(hits)-1].mcpName != taskID || hits[len(hits)-1].method != method {
				t.Fatalf("%s included hit = %+v", method, hits)
			}
		}
	})

	t.Run("discover is scoped and status lists tasks", func(t *testing.T) {
		_, allowed := postTaskStateless(t, client, apiServer.URL+"/mcp", "caller-a", "server/discover", "")
		_, denied := postTaskStateless(t, client, apiServer.URL+"/mcp", "caller-b", "server/discover", "")
		allowedRaw, _ := json.Marshal(allowed)
		if !bytes.Contains(allowedRaw, []byte(mcp.TasksExtensionID)) {
			t.Fatalf("discover did not advertise tasks to a caller who sees the server: %s", allowedRaw)
		}
		raw, _ := json.Marshal(denied)
		if bytes.Contains(raw, []byte(mcp.TasksExtensionID)) {
			t.Fatalf("discover advertised tasks to an out-of-scope caller: %s", raw)
		}
		resp, err := client.Get(apiServer.URL + "/api/status")
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		var status map[string]any
		if err := json.NewDecoder(resp.Body).Decode(&status); err != nil {
			t.Fatal(err)
		}
		extensions, _ := status["extensions"].([]any)
		listed := false
		for _, ext := range extensions {
			listed = listed || ext == mcp.TasksExtensionID
		}
		if !listed {
			t.Fatalf("status extensions = %v, want Tasks listed", extensions)
		}
	})
}

type taskRefusal struct {
	code int
	body map[string]any
}

func sameTaskHits(a, b []taskRelayHit) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

func jsonEqual(a, b any) bool {
	left, err1 := json.Marshal(a)
	right, err2 := json.Marshal(b)
	return err1 == nil && err2 == nil && bytes.Equal(left, right)
}
