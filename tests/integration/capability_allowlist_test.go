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

// TestCapabilityAllowlist_TasksStripped proves a stateless downstream
// server is not told the client supports Tasks. The direct call is the
// control: the fixture returns a task when asked itself, so a complete
// result through the gateway is the filter, not an idle fixture.
func TestCapabilityAllowlist_TasksStripped(t *testing.T) {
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

	gw := mcp.NewGateway()
	t.Cleanup(gw.Close)
	if err := gw.RegisterMCPServer(ctx, mcp.MCPServerConfig{
		Name:               "echo",
		Transport:          mcp.TransportHTTP,
		Endpoint:           mockURL + "/mcp",
		External:           true,
		ProtocolGeneration: mcp.GenerationStateless,
		ReadyTimeout:       10 * time.Second,
	}); err != nil {
		t.Fatal(err)
	}
	ts := httptest.NewServer(mcp.NewStreamableHTTPServer(gw, nil))
	t.Cleanup(ts.Close)

	// The raw-relay item replaces steps 5 to 8 with a round-trip
	// assertion on the same fixture. This complete result is the
	// fixture's behavior when Tasks is not declared, not a guarantee
	// about every server: one that cannot answer without a task
	// returns -32021.
	through := postAllowlistCall(t, ts.URL+"/mcp", "echo__echo", "hello")
	if through["error"] != nil {
		t.Fatalf("gateway tools/call: %v", through["error"])
	}
	result, _ := through["result"].(map[string]any)
	if result["resultType"] != "complete" {
		t.Fatalf("resultType = %v, want complete: %v", result["resultType"], through)
	}
	if _, ok := result["taskId"]; ok {
		t.Fatalf("gateway result carried taskId: %v", result)
	}
	content, _ := result["content"].([]any)
	if len(content) == 0 {
		t.Fatalf("content empty: %v", result)
	}
	rawContent, _ := json.Marshal(content)
	if !bytes.Contains(rawContent, []byte("Echo: hello")) {
		t.Fatalf("content = %s, want echoed text", rawContent)
	}

	caps := getAllowlistJSON(t, port)
	if _, ok := caps["elicitation"]; !ok {
		t.Fatalf("downstream capabilities dropped elicitation: %v", caps)
	}
	ext, _ := caps["extensions"].(map[string]any)
	if _, ok := ext["io.modelcontextprotocol/tasks"]; ok {
		t.Fatalf("downstream capabilities still declare tasks: %v", caps)
	}

	discover := postAllowlist(t, ts.URL+"/mcp", "server/discover", map[string]any{})
	discoverRaw, _ := json.Marshal(discover)
	if bytes.Contains(discoverRaw, []byte("io.modelcontextprotocol/tasks")) {
		t.Fatalf("server/discover declared tasks: %s", discoverRaw)
	}

	var stripped []string
	for _, st := range gw.Status() {
		if st.Name == "echo" {
			stripped = st.StrippedClientCapabilities
		}
	}
	want := []string{"extensions/io.modelcontextprotocol/tasks"}
	if !reflect.DeepEqual(stripped, want) {
		t.Fatalf("StrippedClientCapabilities = %v, want %v", stripped, want)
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
	var apiStripped []string
	for _, row := range rows {
		if row["name"] != "echo" {
			continue
		}
		listed, _ := row["strippedClientCapabilities"].([]any)
		for _, item := range listed {
			text, _ := item.(string)
			apiStripped = append(apiStripped, text)
		}
	}
	if !reflect.DeepEqual(apiStripped, want) {
		t.Fatalf("GET /api/mcp-servers stripped = %v, want %v (rows %v)", apiStripped, want, rows)
	}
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
