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
	"strings"
	"testing"
	"time"

	"github.com/gridctl/gridctl/internal/api"
	"github.com/gridctl/gridctl/pkg/mcp"
	"github.com/gridctl/gridctl/pkg/pins"
)

// TestSchemaPinningBlockHold is the regression for a drifted server staying
// visible on every list path, and for approval leaving the in-memory hold in
// place. It drives a real mock server and the approve REST handler.
func TestSchemaPinningBlockHold(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping integration test in short mode")
	}
	for _, tc := range []struct {
		name     string
		protocol string
	}{
		{name: "stateless", protocol: "2026-07-28"},
		{name: "handshake", protocol: ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			runSchemaPinBlockHold(t, tc.protocol)
		})
	}
	t.Run("warn", func(t *testing.T) {
		runSchemaPinWarn(t)
	})
	t.Run("registration hold starts listen on approve", func(t *testing.T) {
		runSchemaPinRegistrationHold(t)
	})
	t.Run("add", func(t *testing.T) {
		runSchemaPinBlockAdd(t)
	})
	t.Run("rename", func(t *testing.T) {
		runSchemaPinBlockRename(t)
	})
	t.Run("warn add", func(t *testing.T) {
		runSchemaPinWarnAdd(t)
	})
	t.Run("annotation hint flip", func(t *testing.T) {
		runSchemaPinAnnotationHold(t)
	})
	t.Run("upgrade from version 2", func(t *testing.T) {
		runSchemaPinBlockUpgradeFromV2(t)
	})
}

func runSchemaPinBlockHold(t *testing.T, protocol string) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()

	port := freePort(t)
	args := []string{"-port", fmt.Sprintf("%d", port), "-list-changed"}
	if protocol != "" {
		args = append(args, "-protocol", protocol)
	} else {
		// Handshake list_changed is emitted on the POST SSE stream.
		args = append(args, "-sse")
	}
	startMockCmd(t, args...)
	waitForPort(t, ctx, port)

	gw := mcp.NewGateway()
	t.Cleanup(gw.Close)
	store := pins.NewWithPath(t.TempDir(), "block-hold")
	gw.SetSchemaVerifier(pins.NewGatewayAdapter(store), "block")
	gw.SetListChangeTiming(40*time.Millisecond, time.Second)
	gw.SetDownstreamRefreshDebounce(20 * time.Millisecond)

	cfg := mcp.MCPServerConfig{
		Name:         "echo",
		Transport:    mcp.TransportHTTP,
		Endpoint:     fmt.Sprintf("http://127.0.0.1:%d/mcp", port),
		External:     true,
		ReadyTimeout: 10 * time.Second,
	}
	if protocol != "" {
		cfg.ProtocolGeneration = mcp.GenerationStateless
	}
	if err := gw.RegisterMCPServer(ctx, cfg); err != nil {
		t.Fatal(err)
	}

	apiSrv := api.NewServer(gw, nil)
	apiSrv.SetPinStore(store)
	apiTS := httptest.NewServer(apiSrv.Handler())
	t.Cleanup(apiTS.Close)
	mcpTS := httptest.NewServer(mcp.NewStreamableHTTPServer(gw, nil))
	t.Cleanup(mcpTS.Close)

	_, _, stream := startListChangedUpstream(t, gw)
	listen, listenBuf := openIntegrationListen(t, mcpTS.URL, 1, true, false, false, "alice")
	defer listen.Body.Close()
	waitSSE(t, listenBuf, "notifications/subscriptions/acknowledged", 1, 3*time.Second)

	time.Sleep(150 * time.Millisecond)
	beforeHandshake := strings.Count(stream.body.String(), "notifications/tools/list_changed")
	beforeListen := strings.Count(listenBuf.String(), "notifications/tools/list_changed")

	listSession := sessionHeader(t, mcpTS.URL)
	listed := sessionToolsList(t, mcpTS.URL, listSession)
	if !strings.Contains(listed, "echo__echo") || !strings.Contains(listed, "Echoes back the input message") {
		t.Fatalf("baseline list = %s", listed)
	}
	if strings.Contains(listed, "modified by mutate_tools") {
		t.Fatalf("baseline already modified: %s", listed)
	}

	if _, err := gw.HandleToolsCall(ctx, mcp.ToolCallParams{
		Name:      "echo__mutate_tools",
		Arguments: map[string]any{"action": "modify"},
	}); err != nil {
		t.Fatal(err)
	}
	waitForPinRefusal(t, ctx, gw)
	waitSSE(t, stream.body, "notifications/tools/list_changed", beforeHandshake+1, 5*time.Second)
	waitSSE(t, listenBuf, "notifications/tools/list_changed", beforeListen+1, 5*time.Second)

	heldList := sessionToolsList(t, mcpTS.URL, listSession)
	if !strings.Contains(heldList, `"tools"`) {
		t.Fatalf("tools/list failed: %s", heldList)
	}
	assertNoHeldEcho(t, heldList)
	searchBody := deferredSearch(t, mcpTS.URL)
	if !strings.Contains(searchBody, `"total_visible"`) {
		t.Fatalf("search_tools did not return a page: %s", searchBody)
	}
	assertNoHeldEcho(t, searchBody)
	discover := httpGet(t, apiTS.URL+"/api/tools/discover?query=echo")
	if !strings.Contains(discover, `"schema_version"`) {
		t.Fatalf("discover failed: %s", discover)
	}
	assertNoHeldEcho(t, discover)
	exact := httpStatus(t, apiTS.URL+"/api/tools/discover?name=echo__echo")
	if exact != http.StatusNotFound {
		t.Fatalf("discover name status = %d", exact)
	}
	if !statusHasPinHeld(t, apiTS.URL, true) {
		t.Fatal("status omitted pinHeld while the server was held")
	}

	approve := httpPost(t, apiTS.URL+"/api/pins/echo/approve", `{}`)
	if approve.code != http.StatusOK || !strings.Contains(approve.body, `"status":"approved"`) {
		t.Fatalf("approve = %d %s", approve.code, approve.body)
	}
	waitSSE(t, stream.body, "notifications/tools/list_changed", beforeHandshake+2, 5*time.Second)
	waitSSE(t, listenBuf, "notifications/tools/list_changed", beforeListen+2, 5*time.Second)

	released := sessionToolsList(t, mcpTS.URL, sessionHeader(t, mcpTS.URL))
	if !strings.Contains(released, "echo__echo") || !strings.Contains(released, "modified by mutate_tools") {
		t.Fatalf("released list = %s", released)
	}
	result, err := gw.HandleToolsCall(ctx, mcp.ToolCallParams{
		Name:      "echo__echo",
		Arguments: map[string]any{"message": "hi"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if result == nil || result.IsError {
		t.Fatalf("call after approve = %#v", result)
	}
	if statusHasPinHeld(t, apiTS.URL, true) {
		t.Fatal("pinHeld remained after approve")
	}
}

func runSchemaPinWarn(t *testing.T) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()
	port := freePort(t)
	startMockCmd(t, "-port", fmt.Sprintf("%d", port), "-protocol", "2026-07-28", "-list-changed")
	waitForPort(t, ctx, port)

	gw := mcp.NewGateway()
	t.Cleanup(gw.Close)
	store := pins.NewWithPath(t.TempDir(), "warn-hold")
	gw.SetSchemaVerifier(pins.NewGatewayAdapter(store), "warn")
	gw.SetListChangeTiming(40*time.Millisecond, time.Second)
	gw.SetDownstreamRefreshDebounce(20 * time.Millisecond)
	if err := gw.RegisterMCPServer(ctx, mcp.MCPServerConfig{
		Name:               "echo",
		Transport:          mcp.TransportHTTP,
		Endpoint:           fmt.Sprintf("http://127.0.0.1:%d/mcp", port),
		External:           true,
		ProtocolGeneration: mcp.GenerationStateless,
		ReadyTimeout:       10 * time.Second,
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := gw.HandleToolsCall(ctx, mcp.ToolCallParams{
		Name:      "echo__mutate_tools",
		Arguments: map[string]any{"action": "modify"},
	}); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(5 * time.Second)
	var listed *mcp.ToolsListResult
	for time.Now().Before(deadline) {
		got, err := gw.HandleToolsList(ctx)
		if err != nil {
			t.Fatal(err)
		}
		for _, tool := range got.Tools {
			if tool.Name == "echo__echo" && strings.Contains(tool.Description, "modified by mutate_tools") {
				listed = got
			}
		}
		if listed != nil {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if listed == nil {
		t.Fatal("warn mode did not keep the changed tool listed")
	}
	result, err := gw.HandleToolsCall(ctx, mcp.ToolCallParams{
		Name:      "echo__echo",
		Arguments: map[string]any{"message": "hi"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if result == nil || result.IsError {
		t.Fatalf("warn call = %#v", result)
	}
	for _, st := range gw.Status() {
		if st.PinHeld {
			t.Fatalf("warn status reported pinHeld: %+v", st)
		}
	}
	raw, err := json.Marshal(gw.Status())
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(raw), "pinHeld") {
		t.Fatalf("warn status JSON included pinHeld: %s", raw)
	}
}

func runSchemaPinRegistrationHold(t *testing.T) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()
	port := freePort(t)
	startMockCmd(t, "-port", fmt.Sprintf("%d", port), "-protocol", "2026-07-28", "-list-changed")
	waitForPort(t, ctx, port)
	store := pins.NewWithPath(t.TempDir(), "reg-hold")
	if _, err := store.VerifyOrPin("echo", []mcp.Tool{{Name: "echo", Description: "baseline"}}); err != nil {
		t.Fatal(err)
	}
	gw := mcp.NewGateway()
	t.Cleanup(gw.Close)
	gw.SetSchemaVerifier(pins.NewGatewayAdapter(store), "block")
	if err := gw.RegisterMCPServer(ctx, mcp.MCPServerConfig{
		Name:               "echo",
		Transport:          mcp.TransportHTTP,
		Endpoint:           fmt.Sprintf("http://127.0.0.1:%d/mcp", port),
		External:           true,
		ProtocolGeneration: mcp.GenerationStateless,
		ReadyTimeout:       10 * time.Second,
	}); err != nil {
		t.Fatal(err)
	}
	time.Sleep(300 * time.Millisecond)
	if got := listenerStats(t, port).Attempts; got != 0 {
		t.Fatalf("held registration opened a listen stream: attempts %d", got)
	}
	if !gw.ServerPinHeld("echo") {
		t.Fatal("drifted registration was not held")
	}
	apiSrv := api.NewServer(gw, nil)
	apiSrv.SetPinStore(store)
	apiTS := httptest.NewServer(apiSrv.Handler())
	t.Cleanup(apiTS.Close)
	approve := httpPost(t, apiTS.URL+"/api/pins/echo/approve", `{}`)
	if approve.code != http.StatusOK {
		t.Fatalf("approve = %d %s", approve.code, approve.body)
	}
	if gw.ServerPinHeld("echo") {
		t.Fatal("approve left the registration hold")
	}
	waitListeners(t, port, 1, 5*time.Second)
}

func runSchemaPinBlockAdd(t *testing.T) {
	t.Helper()
	ctx, gw, apiTS, mcpTS := startPinHoldFixture(t, "block")
	if _, err := gw.HandleToolsCall(ctx, mcp.ToolCallParams{
		Name:      "echo__mutate_tools",
		Arguments: map[string]any{"action": "add"},
	}); err != nil {
		t.Fatal(err)
	}
	waitForPinRefusal(t, ctx, gw)
	listSession := sessionHeader(t, mcpTS.URL)
	assertNoHeldEcho(t, sessionToolsList(t, mcpTS.URL, listSession))
	assertNoHeldEcho(t, deferredSearch(t, mcpTS.URL))
	discover := httpGet(t, apiTS.URL+"/api/tools/discover?query=added")
	assertNoHeldEcho(t, discover)
	if strings.Contains(discover, "added_tool_1") {
		t.Fatalf("discover listed the addition: %s", discover)
	}
	refused, err := gw.HandleToolsCall(ctx, mcp.ToolCallParams{Name: "echo__added_tool_1"})
	if err != nil {
		t.Fatal(err)
	}
	if refused == nil || !refused.IsError || !strings.Contains(refused.Content[0].Text, "blocked pending schema approval") {
		t.Fatalf("added call = %#v", refused)
	}
	diff := httpGet(t, apiTS.URL+"/api/pins/echo/diff")
	if !strings.Contains(diff, `"added_tools"`) || !strings.Contains(diff, "Added by mutate_tools") || !strings.Contains(diff, `"status":"drift"`) {
		t.Fatalf("diff = %s", diff)
	}
	var parsed struct {
		LiveServerHash string   `json:"live_server_hash"`
		NewTools       []string `json:"new_tools"`
	}
	if err := json.Unmarshal([]byte(diff), &parsed); err != nil {
		t.Fatal(err)
	}
	if len(parsed.NewTools) == 0 || parsed.NewTools[0] != "added_tool_1" || parsed.LiveServerHash == "" {
		t.Fatalf("diff fields = %+v", parsed)
	}
	approve := httpPost(t, apiTS.URL+"/api/pins/echo/approve", fmt.Sprintf(`{"expected_server_hash":%q,"reason":"reviewed the addition"}`, parsed.LiveServerHash))
	if approve.code != http.StatusOK {
		t.Fatalf("approve = %d %s", approve.code, approve.body)
	}
	if gw.ServerPinHeld("echo") {
		t.Fatal("approve left the addition hold")
	}
	released := sessionToolsList(t, mcpTS.URL, sessionHeader(t, mcpTS.URL))
	if !strings.Contains(released, "echo__added_tool_1") || !strings.Contains(released, "Added by mutate_tools") {
		t.Fatalf("released list = %s", released)
	}
}

func runSchemaPinBlockRename(t *testing.T) {
	t.Helper()
	ctx, gw, apiTS, mcpTS := startPinHoldFixture(t, "block")
	if _, err := gw.HandleToolsCall(ctx, mcp.ToolCallParams{
		Name:      "echo__mutate_tools",
		Arguments: map[string]any{"action": "rename"},
	}); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) && !gw.ServerPinHeld("echo") {
		time.Sleep(20 * time.Millisecond)
	}
	if !gw.ServerPinHeld("echo") {
		t.Fatal("rename did not hold the server")
	}
	held := sessionToolsList(t, mcpTS.URL, sessionHeader(t, mcpTS.URL))
	if strings.Contains(held, "echo_renamed") || strings.Contains(held, "echo__echo") {
		t.Fatalf("rename still listed: %s", held)
	}
	diff := httpGet(t, apiTS.URL+"/api/pins/echo/diff")
	var parsed struct {
		LiveServerHash string `json:"live_server_hash"`
	}
	if err := json.Unmarshal([]byte(diff), &parsed); err != nil {
		t.Fatal(err)
	}
	approve := httpPost(t, apiTS.URL+"/api/pins/echo/approve", fmt.Sprintf(`{"expected_server_hash":%q,"reason":"reviewed the rename"}`, parsed.LiveServerHash))
	if approve.code != http.StatusOK {
		t.Fatalf("approve = %d %s", approve.code, approve.body)
	}
	if gw.ServerPinHeld("echo") {
		t.Fatal("approve left the rename hold")
	}
	released := sessionToolsList(t, mcpTS.URL, sessionHeader(t, mcpTS.URL))
	if !strings.Contains(released, "echo__echo_renamed") {
		t.Fatalf("released list = %s", released)
	}
}

func runSchemaPinWarnAdd(t *testing.T) {
	t.Helper()
	ctx, gw, _, mcpTS := startPinHoldFixture(t, "warn")
	if _, err := gw.HandleToolsCall(ctx, mcp.ToolCallParams{
		Name:      "echo__mutate_tools",
		Arguments: map[string]any{"action": "add"},
	}); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		listed := sessionToolsList(t, mcpTS.URL, sessionHeader(t, mcpTS.URL))
		if strings.Contains(listed, "echo__added_tool_1") && strings.Contains(listed, "Added by mutate_tools") {
			if gw.ServerPinHeld("echo") {
				t.Fatal("warn mode held an addition")
			}
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatal("warn mode did not list the added tool")
}

func startPinHoldFixture(t *testing.T, action string, env ...string) (context.Context, *mcp.Gateway, *httptest.Server, *httptest.Server) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	t.Cleanup(cancel)
	port := freePort(t)
	startMockCmdEnv(t, env, "-port", fmt.Sprintf("%d", port), "-protocol", "2026-07-28", "-list-changed")
	waitForPort(t, ctx, port)
	gw := mcp.NewGateway()
	t.Cleanup(gw.Close)
	store := pins.NewWithPath(t.TempDir(), "block-"+action)
	gw.SetSchemaVerifier(pins.NewGatewayAdapter(store), action)
	gw.SetListChangeTiming(40*time.Millisecond, time.Second)
	gw.SetDownstreamRefreshDebounce(20 * time.Millisecond)
	if err := gw.RegisterMCPServer(ctx, mcp.MCPServerConfig{
		Name:               "echo",
		Transport:          mcp.TransportHTTP,
		Endpoint:           fmt.Sprintf("http://127.0.0.1:%d/mcp", port),
		External:           true,
		ProtocolGeneration: mcp.GenerationStateless,
		ReadyTimeout:       10 * time.Second,
	}); err != nil {
		t.Fatal(err)
	}
	apiSrv := api.NewServer(gw, nil)
	apiSrv.SetPinStore(store)
	apiTS := httptest.NewServer(apiSrv.Handler())
	t.Cleanup(apiTS.Close)
	mcpTS := httptest.NewServer(mcp.NewStreamableHTTPServer(gw, nil))
	t.Cleanup(mcpTS.Close)
	return ctx, gw, apiTS, mcpTS
}

func sessionHeader(t *testing.T, base string) string {
	t.Helper()
	req, err := http.NewRequest(http.MethodPost, base+"/mcp", strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18","clientInfo":{"name":"lister","version":"1"}}}`))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, resp.Body)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("initialize status %d", resp.StatusCode)
	}
	session := resp.Header.Get("Mcp-Session-Id")
	if session == "" {
		t.Fatal("missing session")
	}
	return session
}

func sessionToolsList(t *testing.T, base, session string) string {
	t.Helper()
	req, err := http.NewRequest(http.MethodPost, base+"/mcp", strings.NewReader(`{"jsonrpc":"2.0","id":2,"method":"tools/list"}`))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Mcp-Session-Id", session)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("tools/list %d: %s", resp.StatusCode, raw)
	}
	return string(raw)
}

func deferredSearch(t *testing.T, base string) string {
	t.Helper()
	body := `{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"search_tools","arguments":{"query":"echo"},"_meta":{"io.modelcontextprotocol/protocolVersion":"2026-07-28","io.modelcontextprotocol/clientInfo":{"name":"deferred","version":"1"},"io.modelcontextprotocol/clientCapabilities":{}}}}`
	req, err := http.NewRequest(http.MethodPost, base+"/mcp?discovery=deferred", strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json, text/event-stream")
	req.Header.Set("MCP-Protocol-Version", "2026-07-28")
	req.Header.Set("Mcp-Method", "tools/call")
	req.Header.Set("Mcp-Name", "search_tools")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("search_tools %d: %s", resp.StatusCode, raw)
	}
	return string(raw)
}

func waitForPinRefusal(t *testing.T, ctx context.Context, gw *mcp.Gateway) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		result, err := gw.HandleToolsCall(ctx, mcp.ToolCallParams{
			Name:      "echo__echo",
			Arguments: map[string]any{"message": "hi"},
		})
		if err != nil {
			t.Fatal(err)
		}
		if result != nil && result.IsError && len(result.Content) > 0 && strings.Contains(result.Content[0].Text, "blocked pending schema approval") {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatal("call was not blocked")
}

func assertNoHeldEcho(t *testing.T, body string) {
	t.Helper()
	if strings.Contains(body, "echo__") || strings.Contains(body, "modified by mutate_tools") {
		t.Fatalf("held server leaked: %s", body)
	}
}

func statusHasPinHeld(t *testing.T, base string, want bool) bool {
	t.Helper()
	body := httpGet(t, base+"/api/mcp-servers")
	var servers []struct {
		Name    string `json:"name"`
		PinHeld bool   `json:"pinHeld"`
	}
	if err := json.Unmarshal([]byte(body), &servers); err != nil {
		t.Fatal(err)
	}
	for _, srv := range servers {
		if srv.Name == "echo" {
			return srv.PinHeld == want
		}
	}
	t.Fatal("echo missing from /api/mcp-servers")
	return false
}

type httpResult struct {
	code int
	body string
}

func httpGet(t *testing.T, url string) string {
	t.Helper()
	req, err := http.NewRequest(http.MethodGet, url, nil)
	if err != nil {
		t.Fatal(err)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("GET %s = %d %s", url, resp.StatusCode, raw)
	}
	return string(raw)
}

func httpStatus(t *testing.T, url string) int {
	t.Helper()
	req, err := http.NewRequest(http.MethodGet, url, nil)
	if err != nil {
		t.Fatal(err)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, resp.Body)
	return resp.StatusCode
}

func httpPost(t *testing.T, url, body string) httpResult {
	t.Helper()
	req, err := http.NewRequest(http.MethodPost, url, bytes.NewReader([]byte(body)))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(resp.Body)
	return httpResult{code: resp.StatusCode, body: string(raw)}
}
