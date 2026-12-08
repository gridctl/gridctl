//go:build integration

package integration

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"testing"
	"time"

	"github.com/gridctl/gridctl/internal/api"
	"github.com/gridctl/gridctl/pkg/mcp"
)

// TestCapabilityAllowlist_TasksRoundTrip proves a stateless caller's
// Tasks declaration reaches its single visible Tasks server, the
// CreateTaskResult comes back with every field the server sent, and
// tasks/get through the gateway returns that task. The direct call is
// the control for the result shape.
func TestCapabilityAllowlist_TasksRoundTrip(t *testing.T) {
	if testing.Short() {
		t.Skip("integration test")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()

	port := freePort(t)
	startMockServer(t, mockHTTPServerBin, "-port", fmt.Sprintf("%d", port), "-protocol", "2026-07-28", "-tasks")
	waitForPort(t, ctx, port)
	mockURL := fmt.Sprintf("http://127.0.0.1:%d", port)

	direct := postAllowlistCall(t, mockURL+"/mcp", "echo", "hello")
	directResult, _ := direct["result"].(map[string]any)
	taskID, _ := directResult["taskId"].(string)
	if directResult["resultType"] != "task" || taskID == "" {
		t.Fatalf("fixture did not return a task when asked directly: %v", direct)
	}
	directGet := postAllowlist(t, mockURL+"/mcp", "tasks/get", map[string]any{"taskId": taskID})
	if directGet["error"] != nil {
		t.Fatalf("direct tasks/get: %v", directGet["error"])
	}

	gw := mcp.NewGateway()
	t.Cleanup(gw.Close)
	registerAllowlistServer(t, ctx, gw, "echo", mockURL)
	ts := httptest.NewServer(mcp.NewStreamableHTTPServer(gw, nil))
	t.Cleanup(ts.Close)

	through := postAllowlistCall(t, ts.URL+"/mcp", "echo__echo", "hello")
	if through["error"] != nil {
		t.Fatalf("gateway tools/call: %v", through["error"])
	}
	result, _ := through["result"].(map[string]any)
	if !reflect.DeepEqual(result, directResult) {
		t.Fatalf("CreateTaskResult through the gateway = %v, want the direct result %v", result, directResult)
	}

	caps := getAllowlistJSON(t, port)
	if _, ok := caps["elicitation"]; !ok {
		t.Fatalf("downstream capabilities dropped elicitation: %v", caps)
	}
	ext, _ := caps["extensions"].(map[string]any)
	if _, ok := ext["io.modelcontextprotocol/tasks"]; !ok {
		t.Fatalf("downstream capabilities did not carry tasks: %v", caps)
	}

	got := postAllowlist(t, ts.URL+"/mcp", "tasks/get", map[string]any{"taskId": taskID})
	if got["error"] != nil {
		t.Fatalf("gateway tasks/get: %v", got["error"])
	}
	if !reflect.DeepEqual(got["result"], directGet["result"]) {
		t.Fatalf("tasks/get through the gateway = %v, want %v", got["result"], directGet["result"])
	}
	if task, _ := got["result"].(map[string]any); task["taskId"] != taskID {
		t.Fatalf("tasks/get returned another task: %v", got)
	}

	discover := postAllowlist(t, ts.URL+"/mcp", "server/discover", map[string]any{})
	discoverResult, _ := discover["result"].(map[string]any)
	discoverCaps, _ := discoverResult["capabilities"].(map[string]any)
	discoverExt, _ := discoverCaps["extensions"].(map[string]any)
	if _, ok := discoverExt["io.modelcontextprotocol/tasks"]; !ok {
		t.Fatalf("server/discover did not declare tasks: %v", discover)
	}

	if stripped := allowlistStatusStripped(gw, "echo"); len(stripped) != 0 {
		t.Fatalf("StrippedClientCapabilities = %v, want empty", stripped)
	}
}

// TestCapabilityAllowlist_TasksScope proves carriage follows the caller's
// view: a profile that cannot see the Tasks server is not offered Tasks
// and does not carry it, and with two visible Tasks servers neither
// receives it and both report the strip through status and REST.
func TestCapabilityAllowlist_TasksScope(t *testing.T) {
	if testing.Short() {
		t.Skip("integration test")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()

	start := func(args ...string) (string, int) {
		port := freePort(t)
		startMockServer(t, mockHTTPServerBin, append([]string{"-port", fmt.Sprintf("%d", port), "-protocol", "2026-07-28"}, args...)...)
		waitForPort(t, ctx, port)
		return fmt.Sprintf("http://127.0.0.1:%d", port), port
	}
	tasksURL, tasksPort := start("-tasks")
	plainURL, plainPort := start()
	otherURL, otherPort := start("-tasks")
	const tasksName = "io.modelcontextprotocol/tasks"
	const stripName = "extensions/" + tasksName

	t.Run("profile that cannot see the Tasks server", func(t *testing.T) {
		gw := mcp.NewGateway()
		t.Cleanup(gw.Close)
		registerAllowlistServer(t, ctx, gw, "tasky", tasksURL)
		registerAllowlistServer(t, ctx, gw, "plain", plainURL)
		gw.SetClientAccessPolicy(mcp.NewClientAccessPolicy(&mcp.ClientAccessSpec{
			Default:  "deny",
			Profiles: map[string]mcp.ClientProfileSpec{"outsider": {Servers: []string{"plain"}}},
		}))
		ts := httptest.NewServer(mcp.NewStreamableHTTPServer(gw, nil))
		t.Cleanup(ts.Close)
		as := map[string]string{mcp.ClientAccessIDHeader: "outsider"}

		discover := postAllowlistAs(t, ts.URL+"/mcp", "server/discover", map[string]any{}, as)
		raw, _ := json.Marshal(discover)
		if bytes.Contains(raw, []byte(tasksName)) {
			t.Fatalf("server/discover declared tasks to a caller who cannot see the server: %s", raw)
		}
		through := postAllowlistAs(t, ts.URL+"/mcp", "tools/call", map[string]any{
			"name": "plain__echo", "arguments": map[string]any{"message": "hello"},
		}, as)
		result, _ := through["result"].(map[string]any)
		if through["error"] != nil || result["resultType"] != "complete" || result["isError"] == true {
			t.Fatalf("ordinary call failed: %v", through)
		}
		caps := getAllowlistJSON(t, plainPort)
		if ext, _ := caps["extensions"].(map[string]any); ext[tasksName] != nil {
			t.Fatalf("a server outside the caller's task route received tasks: %v", caps)
		}
		if _, ok := caps["elicitation"]; !ok {
			t.Fatalf("elicitation dropped: %v", caps)
		}
	})

	t.Run("two visible Tasks servers", func(t *testing.T) {
		gw := mcp.NewGateway()
		t.Cleanup(gw.Close)
		registerAllowlistServer(t, ctx, gw, "a", tasksURL)
		registerAllowlistServer(t, ctx, gw, "b", otherURL)
		ts := httptest.NewServer(mcp.NewStreamableHTTPServer(gw, nil))
		t.Cleanup(ts.Close)

		discover := postAllowlist(t, ts.URL+"/mcp", "server/discover", map[string]any{})
		raw, _ := json.Marshal(discover)
		if bytes.Contains(raw, []byte(tasksName)) {
			t.Fatalf("server/discover declared tasks with two visible servers: %s", raw)
		}
		for _, target := range []struct {
			tool string
			port int
		}{{"a__echo", tasksPort}, {"b__echo", otherPort}} {
			through := postAllowlistCall(t, ts.URL+"/mcp", target.tool, "hello")
			result, _ := through["result"].(map[string]any)
			if through["error"] != nil || result["resultType"] != "complete" {
				t.Fatalf("%s: %v", target.tool, through)
			}
			caps := getAllowlistJSON(t, target.port)
			if ext, _ := caps["extensions"].(map[string]any); ext[tasksName] != nil {
				t.Fatalf("%s received tasks with two visible servers: %v", target.tool, caps)
			}
			if _, ok := caps["elicitation"]; !ok {
				t.Fatalf("%s: elicitation dropped: %v", target.tool, caps)
			}
		}

		want := []string{stripName}
		for _, name := range []string{"a", "b"} {
			if got := allowlistStatusStripped(gw, name); !reflect.DeepEqual(got, want) {
				t.Fatalf("%s StrippedClientCapabilities = %v, want %v", name, got, want)
			}
		}
		apiSrv := httptest.NewServer(api.NewServer(gw, nil).Handler())
		t.Cleanup(apiSrv.Close)
		resp, err := http.Get(apiSrv.URL + "/api/mcp-servers")
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		var rows []map[string]any
		if err := json.NewDecoder(resp.Body).Decode(&rows); err != nil {
			t.Fatal(err)
		}
		for _, name := range []string{"a", "b"} {
			var apiStripped []string
			for _, row := range rows {
				if row["name"] != name {
					continue
				}
				listed, _ := row["strippedClientCapabilities"].([]any)
				for _, item := range listed {
					text, _ := item.(string)
					apiStripped = append(apiStripped, text)
				}
			}
			if !reflect.DeepEqual(apiStripped, want) {
				t.Fatalf("GET /api/mcp-servers %s stripped = %v, want %v (rows %v)", name, apiStripped, want, rows)
			}
		}
	})
}

func registerAllowlistServer(t *testing.T, ctx context.Context, gw *mcp.Gateway, name, url string) {
	t.Helper()
	if err := gw.RegisterMCPServer(ctx, mcp.MCPServerConfig{
		Name:               name,
		Transport:          mcp.TransportHTTP,
		Endpoint:           url + "/mcp",
		External:           true,
		ProtocolGeneration: mcp.GenerationStateless,
		ReadyTimeout:       10 * time.Second,
	}); err != nil {
		t.Fatal(err)
	}
}

func allowlistStatusStripped(gw *mcp.Gateway, name string) []string {
	for _, st := range gw.Status() {
		if st.Name == name {
			return st.StrippedClientCapabilities
		}
	}
	return nil
}

func postAllowlistCall(t *testing.T, url, name, message string) map[string]any {
	t.Helper()
	return postAllowlist(t, url, "tools/call", map[string]any{
		"name":      name,
		"arguments": map[string]any{"message": message},
	})
}

func postAllowlist(t *testing.T, url, method string, params map[string]any) map[string]any {
	t.Helper()
	return postAllowlistAs(t, url, method, params, nil)
}

// postAllowlistAs is postAllowlist with extra request headers.
func postAllowlistAs(t *testing.T, url, method string, params map[string]any, headers map[string]string) map[string]any {
	t.Helper()
	params["_meta"] = map[string]any{
		"io.modelcontextprotocol/protocolVersion": "2026-07-28",
		"io.modelcontextprotocol/clientInfo":      map[string]any{"name": "allowlist", "version": "1"},
		"io.modelcontextprotocol/clientCapabilities": map[string]any{
			"elicitation": map[string]any{},
			"extensions": map[string]any{
				"io.modelcontextprotocol/tasks": map[string]any{},
			},
		},
	}
	body, err := json.Marshal(map[string]any{
		"jsonrpc": "2.0",
		"id":      1,
		"method":  method,
		"params":  params,
	})
	if err != nil {
		t.Fatal(err)
	}
	req, err := http.NewRequest(http.MethodPost, url, bytes.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("MCP-Protocol-Version", "2026-07-28")
	req.Header.Set("Mcp-Method", method)
	if name, ok := params["name"].(string); ok && name != "" {
		req.Header.Set("Mcp-Name", name)
	}
	if taskID, ok := params["taskId"].(string); ok && taskID != "" {
		req.Header.Set("Mcp-Name", taskID)
	}
	for key, value := range headers {
		req.Header.Set(key, value)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatal(err)
	}
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("%s %s: %d %s", method, url, resp.StatusCode, raw)
	}
	var decoded map[string]any
	if err := json.Unmarshal(raw, &decoded); err != nil {
		t.Fatalf("decode %s: %v: %s", method, err, raw)
	}
	return decoded
}

func getAllowlistJSON(t *testing.T, port int) map[string]any {
	t.Helper()
	resp, err := http.Get(fmt.Sprintf("http://127.0.0.1:%d/debug/last-capabilities", port))
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var decoded map[string]any
	if err := json.NewDecoder(resp.Body).Decode(&decoded); err != nil {
		t.Fatal(err)
	}
	return decoded
}
