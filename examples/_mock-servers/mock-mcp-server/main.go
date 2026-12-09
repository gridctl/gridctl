// Mock MCP Server for testing external HTTP/SSE MCP server support.
// This simple server responds to MCP protocol requests with dummy data.
//
// Usage:
//
//	go run main.go                   # HTTP mode on :8080
//	go run main.go -port 9000        # Custom port
//	go run main.go -sse              # Enable SSE response format
//
// Supports:
//   - initialize - MCP handshake
//   - tools/list - Returns sample tools
//   - tools/call - Echo tool that returns arguments
package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"log"
	"net/http"
	"os"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

var (
	port             int
	sseMode          bool
	protocol         string
	sseServerRequest bool
	listChanged      bool
	serverCard       bool
	serverCardOrigin string
	destructiveTool  bool
	tasksMode        bool
	requiredHeaders  headerFlags
	callMu           sync.Mutex
	callCounts       = map[string]int{}
	lastHeaderMu     sync.Mutex
	lastHeaderNames  []string
	lastCapsMu       sync.Mutex
	lastCapabilities json.RawMessage
	addedSeq         int
	toolsMu          sync.Mutex
	listenMu         sync.Mutex
	parked           []*parkedListener
	listenAttempts   atomic.Int32
	pongMu           sync.Mutex
	pongWaiters      = map[string]chan struct{}{}
	ssePingSeq       atomic.Int64
)

const ssePongWait = 5 * time.Second

// modernMode reports whether the mock speaks the stateless 2026-07-28
// generation instead of the legacy handshake generation.
func modernMode() bool { return protocol == "2026-07-28" }

func init() {
	flag.IntVar(&port, "port", 8080, "Port to listen on")
	flag.BoolVar(&sseMode, "sse", false, "Enable SSE response format")
	flag.StringVar(&protocol, "protocol", "", "Protocol generation: empty for legacy handshake, 2026-07-28 for stateless")
	flag.BoolVar(&sseServerRequest, "sse-server-request", false, "In SSE mode, emit a ping and a notification before tools/call and wait for the pong")
	flag.BoolVar(&listChanged, "list-changed", false, "Declare tools.listChanged and add mutate_tools; handshake mode emits the notification on the POST SSE stream, modern mode serves subscriptions/listen")
	flag.BoolVar(&serverCard, "server-card", false, "Serve /mcp/server-card and /.well-known/ai-catalog.json without the bearer check")
	flag.BoolVar(&destructiveTool, "destructive-tool", false, "Append a purge tool with destructiveHint true; existing fixtures keep their tool counts without this flag")
	flag.BoolVar(&tasksMode, "tasks", false, "In stateless mode, declare the tasks extension and return a task from tools/call when the client declares it")
	flag.StringVar(&serverCardOrigin, "server-card-origin", "", "Emit this URL as the card remote instead of this process's /mcp URL")
	flag.Var(&requiredHeaders, "require-header", "Require NAME=VALUE on /mcp (repeatable); 401 when missing or wrong")
}

// serverRequestMode is the opt-in SSE preamble. MOCK_SSE_SERVER_REQUEST
// matches the MOCK_ECHO_DESC style; the flag is the integration-test path.
func serverRequestMode() bool {
	return sseServerRequest || os.Getenv("MOCK_SSE_SERVER_REQUEST") != ""
}

// JSON-RPC types
type Request struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id,omitempty"`
	Method  string          `json:"method"`
	Params  json.RawMessage `json:"params,omitempty"`
}

type Response struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id,omitempty"`
	Result  any             `json:"result,omitempty"`
	Error   *Error          `json:"error,omitempty"`
}

type Error struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

// MCP types
type InitializeResult struct {
	ProtocolVersion string       `json:"protocolVersion"`
	ServerInfo      ServerInfo   `json:"serverInfo"`
	Capabilities    Capabilities `json:"capabilities"`
}

type ServerInfo struct {
	Name    string `json:"name"`
	Version string `json:"version"`
}

type Capabilities struct {
	Tools      *ToolsCapability           `json:"tools,omitempty"`
	Extensions map[string]json.RawMessage `json:"extensions,omitempty"`
}

type ToolsCapability struct {
	ListChanged bool `json:"listChanged,omitempty"`
}

type Tool struct {
	Name         string           `json:"name"`
	Description  string           `json:"description,omitempty"`
	InputSchema  map[string]any   `json:"inputSchema"`
	OutputSchema map[string]any   `json:"outputSchema,omitempty"`
	Annotations  *ToolAnnotations `json:"annotations,omitempty"`
}

// ToolAnnotations carries the MCP hint fields this mock advertises.
type ToolAnnotations struct {
	DestructiveHint *bool `json:"destructiveHint,omitempty"`
	ReadOnlyHint    *bool `json:"readOnlyHint,omitempty"`
}

type ToolsListResult struct {
	Tools []Tool `json:"tools"`
}

type ToolCallParams struct {
	Name           string          `json:"name"`
	Arguments      map[string]any  `json:"arguments,omitempty"`
	RequestState   string          `json:"requestState,omitempty"`
	InputResponses json.RawMessage `json:"inputResponses,omitempty"`
}

type ToolCallResult struct {
	Content       []Content       `json:"content"`
	IsError       bool            `json:"isError,omitempty"`
	ResultType    string          `json:"resultType,omitempty"`
	InputRequests json.RawMessage `json:"inputRequests,omitempty"`
	RequestState  string          `json:"requestState,omitempty"`
}

// DiscoverResult is the 2026-07-28 server/discover response.
type DiscoverResult struct {
	ResultType        string         `json:"resultType"`
	SupportedVersions []string       `json:"supportedVersions"`
	Capabilities      Capabilities   `json:"capabilities"`
	TTLMs             int64          `json:"ttlMs"`
	CacheScope        string         `json:"cacheScope"`
	Meta              map[string]any `json:"_meta,omitempty"`
}

// cacheableToolsListResult is ToolsListResult plus the CacheableResult
// fields the stateless generation requires on list results.
type cacheableToolsListResult struct {
	ResultType string `json:"resultType"`
	TTLMs      int64  `json:"ttlMs"`
	CacheScope string `json:"cacheScope"`
	Tools      []Tool `json:"tools"`
}

type Content struct {
	Type string `json:"type"`
	Text string `json:"text,omitempty"`
}

// Sample tools provided by this mock server
var sampleTools = []Tool{
	{
		Name:        "echo",
		Description: "Echoes back the input message",
		InputSchema: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"message": map[string]any{
					"type":        "string",
					"description": "The message to echo back",
				},
			},
			"required": []string{"message"},
		},
	},
	{
		Name:        "add",
		Description: "Adds two numbers together",
		InputSchema: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"a": map[string]any{
					"type":        "number",
					"description": "First number",
				},
				"b": map[string]any{
					"type":        "number",
					"description": "Second number",
				},
			},
			"required": []string{"a", "b"},
		},
	},
	{
		Name:        "get_time",
		Description: "Returns the current server time",
		InputSchema: map[string]any{
			"type":       "object",
			"properties": map[string]any{},
		},
	},
}

func handleMCP(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}

	var req Request
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		sendError(w, nil, -32700, "Parse error")
		return
	}

	log.Printf("Received request: method=%s", req.Method)
	noteDifferentialRequest(req.Method, req.Params)
	if !modernMode() && serveDifferential(w, req) {
		return
	}

	// A body with an id and no method is the client's response to a
	// server request. Answer 202 and do not treat it as a new call.
	if req.Method == "" && len(req.ID) > 0 {
		notePong(req.ID)
		w.WriteHeader(http.StatusAccepted)
		return
	}

	if modernMode() {
		if req.Method == "subscriptions/listen" {
			handleSubscriptionsListen(w, r, req)
			return
		}
		handleModernMCP(w, req)
		return
	}

	var result any
	var rpcErr *Error
	var notifyListChanged bool

	switch req.Method {
	case "initialize":
		result = InitializeResult{
			ProtocolVersion: "2024-11-05",
			ServerInfo: ServerInfo{
				Name:    "mock-mcp-server",
				Version: "1.0.0",
			},
			Capabilities: Capabilities{
				Tools: &ToolsCapability{ListChanged: listChanged},
			},
		}

	case "notifications/initialized":
		// Notification, no response needed
		w.WriteHeader(http.StatusOK)
		return

	case "tools/list":
		result = ToolsListResult{Tools: snapshotTools()}

	case "tools/call":
		var params ToolCallParams
		if err := json.Unmarshal(req.Params, &params); err != nil {
			rpcErr = &Error{Code: -32602, Message: "Invalid params"}
		} else {
			recordToolCall(params.Name)
			callResult, mutated := handleToolCall(params)
			result = callResult
			notifyListChanged = mutated && listChanged && sseMode
		}

	case "ping":
		result = map[string]string{"status": "ok"}

	default:
		rpcErr = &Error{Code: -32601, Message: "Method not found"}
	}

	if rpcErr != nil {
		sendError(w, req.ID, rpcErr.Code, rpcErr.Message)
		return
	}

	if req.Method == "tools/call" && sseMode && serverRequestMode() {
		if callResult, ok := result.(ToolCallResult); ok {
			if notifyListChanged {
				writeListChangedSSE(w)
			}
			sendToolCallWithServerRequest(w, req.ID, callResult)
			return
		}
	}

	if notifyListChanged {
		writeListChangedSSE(w)
	}
	sendResult(w, req.ID, result)
}

type parkedListener struct {
	id     json.RawMessage
	notify chan struct{}
}

func handleSubscriptionsListen(w http.ResponseWriter, r *http.Request, req Request) {
	listenAttempts.Add(1)
	if !listChanged {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusNotFound)
		_ = json.NewEncoder(w).Encode(Response{
			JSONRPC: "2.0",
			ID:      req.ID,
			Error:   &Error{Code: -32601, Message: "Method not found"},
		})
		return
	}
	flusher, ok := w.(http.Flusher)
	if !ok {
		http.Error(w, "SSE not supported", http.StatusInternalServerError)
		return
	}
	id := req.ID
	if len(id) == 0 {
		id = json.RawMessage("null")
	}
	// Writes stay on this handler. notifyParkedListeners only signals, so
	// a mutate call cannot use the ResponseWriter after this handler
	// returns or race a second mutate on the same writer.
	listener := &parkedListener{id: append(json.RawMessage(nil), id...), notify: make(chan struct{}, 1)}
	listenMu.Lock()
	parked = append(parked, listener)
	listenMu.Unlock()
	defer func() {
		listenMu.Lock()
		next := parked[:0]
		for _, item := range parked {
			if item != listener {
				next = append(next, item)
			}
		}
		parked = next
		listenMu.Unlock()
	}()

	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.WriteHeader(http.StatusOK)
	fmt.Fprintf(w, "event: message\ndata: {\"jsonrpc\":\"2.0\",\"method\":\"notifications/subscriptions/acknowledged\",\"params\":{\"_meta\":{\"io.modelcontextprotocol/subscriptionId\":%s},\"notifications\":{\"toolsListChanged\":true}}}\n\n", id)
	flusher.Flush()
	for {
		select {
		case <-r.Context().Done():
			return
		case <-listener.notify:
			fmt.Fprintf(w, "event: message\ndata: {\"jsonrpc\":\"2.0\",\"method\":\"notifications/tools/list_changed\",\"params\":{\"_meta\":{\"io.modelcontextprotocol/subscriptionId\":%s}}}\n\n", id)
			flusher.Flush()
		}
	}
}

func notifyParkedListeners() {
	listenMu.Lock()
	current := append([]*parkedListener(nil), parked...)
	listenMu.Unlock()
	for _, listener := range current {
		select {
		case listener.notify <- struct{}{}:
		default:
		}
	}
}

func handleListeners(w http.ResponseWriter, r *http.Request) {
	listenMu.Lock()
	n := len(parked)
	listenMu.Unlock()
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]int{"parked": n, "attempts": int(listenAttempts.Load())})
}

func snapshotTools() []Tool {
	toolsMu.Lock()
	defer toolsMu.Unlock()
	return append([]Tool(nil), sampleTools...)
}

func writeListChangedSSE(w http.ResponseWriter) {
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Connection", "keep-alive")
	fmt.Fprintf(w, "data: {\"jsonrpc\":\"2.0\",\"method\":\"notifications/tools/list_changed\"}\n\n")
	if f, ok := w.(http.Flusher); ok {
		f.Flush()
	}
}

func armPong(id string) <-chan struct{} {
	ch := make(chan struct{}, 1)
	pongMu.Lock()
	pongWaiters[id] = ch
	pongMu.Unlock()
	return ch
}

func notePong(id json.RawMessage) {
	var key string
	if err := json.Unmarshal(id, &key); err != nil {
		return
	}
	pongMu.Lock()
	ch := pongWaiters[key]
	pongMu.Unlock()
	if ch == nil {
		return
	}
	select {
	case ch <- struct{}{}:
	default:
	}
}

func disarmPong(id string) {
	pongMu.Lock()
	delete(pongWaiters, id)
	pongMu.Unlock()
}

// sendToolCallWithServerRequest writes a ping and a notification, waits
// for the matching client response, then writes the tool result. A missing
// pong becomes an isError result instead of leaving the stream open.
func sendToolCallWithServerRequest(w http.ResponseWriter, id json.RawMessage, result ToolCallResult) {
	flusher, _ := w.(http.Flusher)
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Connection", "keep-alive")

	pingID := fmt.Sprintf("srv-%d", ssePingSeq.Add(1))
	ch := armPong(pingID)
	defer disarmPong(pingID)

	fmt.Fprintf(w, "data: {\"jsonrpc\":\"2.0\",\"id\":%q,\"method\":\"ping\"}\n\n", pingID)
	fmt.Fprintf(w, "data: {\"jsonrpc\":\"2.0\",\"method\":\"notifications/message\",\"params\":{\"level\":\"info\"}}\n\n")
	if flusher != nil {
		flusher.Flush()
	}

	select {
	case <-ch:
	case <-time.After(ssePongWait):
		log.Printf("missing pong for ping %s", pingID)
		result = ToolCallResult{
			Content: []Content{{Type: "text", Text: "missing pong for ping " + pingID}},
			IsError: true,
		}
	}

	data, _ := json.Marshal(Response{JSONRPC: "2.0", ID: id, Result: result})
	fmt.Fprintf(w, "data: %s\n\n", data)
	if flusher != nil {
		flusher.Flush()
	}
}

// handleModernMCP serves the stateless 2026-07-28 generation: no
// handshake, server/discover, resultType on every result, cache
// metadata on list results, and an MRTR tool that verifies the
// requestState round trip byte-exact.
func handleModernMCP(w http.ResponseWriter, req Request) {
	// Notifications are acknowledged with 202 and no body.
	if len(req.ID) == 0 {
		w.WriteHeader(http.StatusAccepted)
		return
	}
	if serveDifferential(w, req) {
		return
	}

	switch req.Method {
	case "server/discover":
		sendResult(w, req.ID, DiscoverResult{
			ResultType:        "complete",
			SupportedVersions: []string{"2026-07-28"},
			Capabilities:      discoverCapabilities(),
			TTLMs:             60000,
			CacheScope:        "public",
			Meta: map[string]any{
				"io.modelcontextprotocol/serverInfo": ServerInfo{Name: "mock-mcp-server", Version: "2.0.0"},
			},
		})

	case "tools/list":
		sendResult(w, req.ID, cacheableToolsListResult{
			ResultType: "complete",
			TTLMs:      60000,
			CacheScope: "public",
			Tools:      snapshotTools(),
		})

	case "tools/call":
		caps := noteLastCapabilities(req.Params)
		var params ToolCallParams
		if err := json.Unmarshal(req.Params, &params); err != nil {
			sendError(w, req.ID, -32602, "Invalid params")
			return
		}
		recordToolCall(params.Name)
		if tasksMode && declaresTasks(caps) {
			sendResult(w, req.ID, mockTask("task"))
			return
		}
		if params.Name == "ask_secret" {
			sendResult(w, req.ID, handleAskSecret(params))
			return
		}
		result, mutated := handleToolCall(params)
		result.ResultType = "complete"
		if mutated && listChanged {
			notifyParkedListeners()
		}
		sendResult(w, req.ID, result)

	case "tasks/get":
		if tasksMode {
			handleTasksGet(w, req)
			return
		}
		sendModernMethodNotFound(w, req)

	case "initialize":
		// A modern-only server SHOULD name its supported versions in
		// any error it returns to initialize; this may be the only
		// diagnostic a legacy client can surface.
		sendError(w, req.ID, -32601, "initialize is not supported; this server speaks protocol versions: 2026-07-28")

	default:
		// The modern generation removed ping and logging/setLevel;
		// unknown methods get 404 with -32601.
		sendModernMethodNotFound(w, req)
	}
}

func sendModernMethodNotFound(w http.ResponseWriter, req Request) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusNotFound)
	json.NewEncoder(w).Encode(Response{
		JSONRPC: "2.0",
		ID:      req.ID,
		Error:   &Error{Code: -32601, Message: "Method not found"},
	})
}

// askSecretState is the exact requestState the ask_secret tool issues;
// the retry must echo it byte-for-byte or the tool reports tampering.
// The value deliberately looks sentinel-shaped to catch double-encoding.
const askSecretState = "mock-ask-secret-state:=?base64?not-actually?=:é世"

// handleAskSecret implements the MRTR round trip: the first call
// returns input_required with an elicitation request and opaque state;
// the retry is verified byte-exact.
func handleAskSecret(params ToolCallParams) ToolCallResult {
	if params.RequestState == "" {
		return ToolCallResult{
			ResultType: "input_required",
			InputRequests: json.RawMessage(`{
				"secret_word": {"method": "elicitation/create", "params": {"mode": "form", "message": "What is the secret word?",
					"requestedSchema": {"type": "object", "properties": {"word": {"type": "string"}}, "required": ["word"]}}}
			}`),
			RequestState: askSecretState,
		}
	}
	if params.RequestState != askSecretState {
		return ToolCallResult{
			ResultType: "complete",
			Content:    []Content{{Type: "text", Text: fmt.Sprintf("requestState corrupted in transit: got %q", params.RequestState)}},
			IsError:    true,
		}
	}
	if len(params.InputResponses) == 0 {
		return ToolCallResult{
			ResultType: "complete",
			Content:    []Content{{Type: "text", Text: "retry carried no inputResponses"}},
			IsError:    true,
		}
	}
	return ToolCallResult{
		ResultType: "complete",
		Content:    []Content{{Type: "text", Text: "secret accepted"}},
	}
}

func handleToolCall(params ToolCallParams) (ToolCallResult, bool) {
	switch params.Name {
	case "echo":
		msg, _ := params.Arguments["message"].(string)
		return ToolCallResult{
			Content: []Content{{Type: "text", Text: fmt.Sprintf("Echo: %s", msg)}},
		}, false

	case "add":
		a, _ := params.Arguments["a"].(float64)
		b, _ := params.Arguments["b"].(float64)
		return ToolCallResult{
			Content: []Content{{Type: "text", Text: fmt.Sprintf("Result: %v", a+b)}},
		}, false

	case "get_time":
		return ToolCallResult{
			Content: []Content{{Type: "text", Text: "Current time: 2024-01-15T10:30:00Z (mock)"}},
		}, false

	case "purge":
		return ToolCallResult{
			Content: []Content{{Type: "text", Text: "purged"}},
		}, false

	case "mutate_tools":
		return mutateTools(params)

	default:
		return ToolCallResult{
			Content: []Content{{Type: "text", Text: fmt.Sprintf("Unknown tool: %s", params.Name)}},
			IsError: true,
		}, false
	}
}

func mutateTools(params ToolCallParams) (ToolCallResult, bool) {
	action, _ := params.Arguments["action"].(string)
	toolsMu.Lock()
	defer toolsMu.Unlock()
	switch action {
	case "add":
		addedSeq++
		added := Tool{
			Name:        fmt.Sprintf("added_tool_%d", addedSeq),
			Description: "Added by mutate_tools",
			InputSchema: map[string]any{"type": "object", "properties": map[string]any{}},
		}
		// An optional boolean destructive argument declares that hint on the
		// added tool, for tests that review an added tool's annotations.
		if d, ok := params.Arguments["destructive"].(bool); ok && !differentialMode {
			added.Annotations = &ToolAnnotations{DestructiveHint: &d}
		}
		sampleTools = append(sampleTools, added)
		return ToolCallResult{Content: []Content{{Type: "text", Text: "added"}}}, true
	case "annotate":
		if differentialMode {
			return ToolCallResult{Content: []Content{{Type: "text", Text: "action must be add, modify, or rename"}}, IsError: true}, false
		}
		// Flip echo's destructiveHint: undeclared or false becomes true, true
		// becomes false. The description and schemas stay as they were.
		for i := range sampleTools {
			if sampleTools[i].Name != "echo" {
				continue
			}
			next := true
			if a := sampleTools[i].Annotations; a != nil && a.DestructiveHint != nil && *a.DestructiveHint {
				next = false
			}
			sampleTools[i].Annotations = &ToolAnnotations{DestructiveHint: &next}
			return ToolCallResult{Content: []Content{{Type: "text", Text: fmt.Sprintf("annotated destructiveHint=%t", next)}}}, true
		}
		return ToolCallResult{Content: []Content{{Type: "text", Text: "no echo tool"}}, IsError: true}, false
	case "modify":
		if len(sampleTools) == 0 {
			return ToolCallResult{Content: []Content{{Type: "text", Text: "no tools"}}, IsError: true}, false
		}
		sampleTools[0].Description = "modified by mutate_tools"
		return ToolCallResult{Content: []Content{{Type: "text", Text: "modified"}}}, true
	case "rename":
		if len(sampleTools) == 0 {
			return ToolCallResult{Content: []Content{{Type: "text", Text: "no tools"}}, IsError: true}, false
		}
		sampleTools[0].Name = sampleTools[0].Name + "_renamed"
		sampleTools[0].Description = "renamed by mutate_tools"
		return ToolCallResult{Content: []Content{{Type: "text", Text: "renamed"}}}, true
	default:
		msg := "action must be add, annotate, modify, or rename"
		if differentialMode {
			msg = "action must be add, modify, or rename"
		}
		return ToolCallResult{Content: []Content{{Type: "text", Text: msg}}, IsError: true}, false
	}
}

func sendResult(w http.ResponseWriter, id json.RawMessage, result any) {
	resp := Response{
		JSONRPC: "2.0",
		ID:      id,
		Result:  result,
	}

	if sseMode {
		sendSSE(w, resp)
	} else {
		sendJSON(w, resp)
	}
}

func sendError(w http.ResponseWriter, id json.RawMessage, code int, message string) {
	resp := Response{
		JSONRPC: "2.0",
		ID:      id,
		Error:   &Error{Code: code, Message: message},
	}

	if sseMode {
		sendSSE(w, resp)
	} else {
		sendJSON(w, resp)
	}
}

func sendJSON(w http.ResponseWriter, resp Response) {
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(resp)
}

func sendSSE(w http.ResponseWriter, resp Response) {
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Connection", "keep-alive")

	data, _ := json.Marshal(resp)
	fmt.Fprintf(w, "data: %s\n\n", data)
}

// createTaskResult is the SEP-2663 shape returned when -tasks is set
// and the request declares the tasks extension. An ordinary tools/call
// result is returned otherwise. tasks/get returns the same task with
// resultType complete.
type createTaskResult struct {
	ResultType     string `json:"resultType"`
	TaskID         string `json:"taskId"`
	Status         string `json:"status"`
	CreatedAt      string `json:"createdAt"`
	LastUpdatedAt  string `json:"lastUpdatedAt"`
	TTLMs          int64  `json:"ttlMs"`
	PollIntervalMs int64  `json:"pollIntervalMs"`
}

// mockTaskID is the one task the -tasks fixture creates.
const mockTaskID = "task-1"

func mockTask(resultType string) createTaskResult {
	return createTaskResult{
		ResultType:     resultType,
		TaskID:         mockTaskID,
		Status:         "working",
		CreatedAt:      "2026-12-02T00:00:00Z",
		LastUpdatedAt:  "2026-12-02T00:00:00Z",
		TTLMs:          60000,
		PollIntervalMs: 1000,
	}
}

// handleTasksGet answers tasks/get for the created task. SEP-2663
// requires -32021 when the request did not declare the extension.
func handleTasksGet(w http.ResponseWriter, req Request) {
	caps := noteLastCapabilities(req.Params)
	if !declaresTasks(caps) {
		sendError(w, req.ID, -32021, "the request did not declare the io.modelcontextprotocol/tasks extension")
		return
	}
	var params struct {
		TaskID string `json:"taskId"`
	}
	if err := json.Unmarshal(req.Params, &params); err != nil || params.TaskID != mockTaskID {
		sendError(w, req.ID, -32602, "Unknown task")
		return
	}
	sendResult(w, req.ID, mockTask("complete"))
}

func discoverCapabilities() Capabilities {
	caps := Capabilities{Tools: &ToolsCapability{ListChanged: listChanged}}
	if tasksMode {
		caps.Extensions = map[string]json.RawMessage{
			"io.modelcontextprotocol/tasks": json.RawMessage(`{}`),
		}
	}
	return caps
}

// noteLastCapabilities stores the raw clientCapabilities object from a
// tools/call and returns those bytes. Missing or malformed meta becomes {}.
func noteLastCapabilities(params json.RawMessage) json.RawMessage {
	caps := json.RawMessage(`{}`)
	var envelope struct {
		Meta map[string]json.RawMessage `json:"_meta"`
	}
	if err := json.Unmarshal(params, &envelope); err == nil && envelope.Meta != nil {
		if raw := envelope.Meta["io.modelcontextprotocol/clientCapabilities"]; len(raw) > 0 {
			caps = append(json.RawMessage(nil), raw...)
		}
	}
	lastCapsMu.Lock()
	lastCapabilities = append(json.RawMessage(nil), caps...)
	lastCapsMu.Unlock()
	return caps
}

func declaresTasks(caps json.RawMessage) bool {
	var obj map[string]json.RawMessage
	if err := json.Unmarshal(caps, &obj); err != nil || obj == nil {
		return false
	}
	ext, ok := obj["extensions"]
	if !ok {
		return false
	}
	var extensions map[string]json.RawMessage
	if err := json.Unmarshal(ext, &extensions); err != nil || extensions == nil {
		return false
	}
	_, ok = extensions["io.modelcontextprotocol/tasks"]
	return ok
}

func handleLastCapabilities(w http.ResponseWriter, _ *http.Request) {
	lastCapsMu.Lock()
	raw := append(json.RawMessage(nil), lastCapabilities...)
	lastCapsMu.Unlock()
	if len(raw) == 0 {
		raw = json.RawMessage(`{}`)
	}
	w.Header().Set("Content-Type", "application/json")
	_, _ = w.Write(raw)
}

func recordToolCall(name string) {
	callMu.Lock()
	callCounts[name]++
	callMu.Unlock()
}

func handleCalls(w http.ResponseWriter, r *http.Request) {
	callMu.Lock()
	defer callMu.Unlock()
	out := make(map[string]int, len(callCounts))
	for name, n := range callCounts {
		out[name] = n
	}
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(out)
}

func handleHealth(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(map[string]string{"status": "healthy"})
}

func main() {
	flag.Parse()
	if differentialMode {
		enableDifferentialSurface()
	}

	// MOCK_ECHO_DESC overrides the echo tool's description so tests can simulate
	// a downstream server silently changing its tool schema between connects
	// (a "rug pull"), exercising schema-pinning drift detection.
	if desc := os.Getenv("MOCK_ECHO_DESC"); desc != "" {
		sampleTools[0].Description = desc
	}

	// MOCK_ECHO_OUTPUT_SCHEMA sets the echo tool's outputSchema from raw JSON so
	// tests can simulate a server changing its output contract between connects.
	if raw := os.Getenv("MOCK_ECHO_OUTPUT_SCHEMA"); raw != "" {
		var schema map[string]any
		if err := json.Unmarshal([]byte(raw), &schema); err != nil {
			log.Fatalf("invalid MOCK_ECHO_OUTPUT_SCHEMA: %v", err)
		}
		sampleTools[0].OutputSchema = schema
	}

	// MOCK_ECHO_DESTRUCTIVE sets annotations.destructiveHint on echo ("true" or
	// "false") so tests can simulate a server flipping a behavior hint between
	// connects. Ignored under -differential, whose output must not change.
	if raw := os.Getenv("MOCK_ECHO_DESTRUCTIVE"); raw != "" && !differentialMode {
		d, err := strconv.ParseBool(raw)
		if err != nil {
			log.Fatalf("invalid MOCK_ECHO_DESTRUCTIVE: %v", err)
		}
		sampleTools[0].Annotations = &ToolAnnotations{DestructiveHint: &d}
	}

	// The modern generation carries an MRTR-exercising tool so tests
	// can verify the requestState round trip through the gateway.
	if listChanged {
		sampleTools = append(sampleTools, Tool{
			Name:        "mutate_tools",
			Description: "Adds, modifies, or renames a tool and emits notifications/tools/list_changed",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"action": map[string]any{"type": "string", "description": "add, modify, or rename"},
				},
				"required": []string{"action"},
			},
		})
	}

	if destructiveTool {
		destr := true
		sampleTools = append(sampleTools, Tool{
			Name:        "purge",
			Description: "Purges stored data",
			InputSchema: map[string]any{"type": "object", "properties": map[string]any{}},
			Annotations: &ToolAnnotations{DestructiveHint: &destr},
		})
	}

	if modernMode() {
		sampleTools = append(sampleTools, Tool{
			Name:        "ask_secret",
			Description: "Requires additional input via MRTR before answering",
			InputSchema: map[string]any{"type": "object", "properties": map[string]any{}},
		})
	}

	if oauthBaseURL == "" {
		oauthBaseURL = fmt.Sprintf("http://127.0.0.1:%d", port)
	}

	mux := http.NewServeMux()
	if serverCard {
		mux.HandleFunc("/mcp/server-card", handleServerCard)
		mux.HandleFunc("/.well-known/ai-catalog.json", handleAICatalog)
	}
	mux.HandleFunc("/mcp", requireBearer(requireHeaders(handleMCP)))
	mux.HandleFunc("/debug/last-headers", handleLastHeaders)
	mux.HandleFunc("/debug/last-capabilities", handleLastCapabilities)
	if differentialMode {
		mux.HandleFunc("/debug/last-request", handleLastRequest)
	}
	mux.HandleFunc("/debug/calls", handleCalls)
	mux.HandleFunc("/debug/listeners", handleListeners)
	mux.HandleFunc("/health", handleHealth)
	mux.HandleFunc("/", requireBearer(handleHealth)) // Root returns health for ping
	if oauthMode {
		registerOAuthRoutes(mux)
	}
	maybeLogOAuthMode()

	mode := "HTTP"
	if sseMode {
		mode = "SSE"
	}

	addr := fmt.Sprintf(":%d", port)
	log.Printf("Mock MCP Server starting on %s (%s mode)", addr, mode)
	log.Printf("Endpoints:")
	log.Printf("  POST /mcp    - MCP JSON-RPC endpoint")
	log.Printf("  GET  /health - Health check")
	log.Printf("Tools available: %s", strings.Join(toolNames(), ", "))

	if err := http.ListenAndServe(addr, mux); err != nil {
		log.Fatal(err)
	}
}

func mockProtocolVersion() string {
	if modernMode() {
		return "2026-07-28"
	}
	return "2024-11-05"
}

func mockMCPURL() string {
	if serverCardOrigin != "" {
		return serverCardOrigin
	}
	return fmt.Sprintf("http://127.0.0.1:%d/mcp", port)
}

func handleServerCard(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}
	card := map[string]any{
		"$schema":     "https://static.modelcontextprotocol.io/schemas/v1/server-card.schema.json",
		"name":        "io.example/mock",
		"title":       "Mock MCP",
		"description": "Mock MCP server for card discovery",
		"version":     "2.0.0",
		"remotes": []map[string]any{{
			"type":                      "streamable-http",
			"url":                       mockMCPURL(),
			"supportedProtocolVersions": []string{mockProtocolVersion()},
			"headers": []map[string]any{{
				"name":       "Authorization",
				"value":      "Bearer {token}",
				"isRequired": true,
				"isSecret":   true,
				"variables": map[string]any{
					"token": map[string]any{
						"description": "Gateway bearer token",
						"isRequired":  true,
						"isSecret":    true,
					},
				},
			}},
		}},
	}
	w.Header().Set("Content-Type", "application/mcp-server-card+json")
	_ = json.NewEncoder(w).Encode(card)
}

func handleAICatalog(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}
	origin := fmt.Sprintf("http://127.0.0.1:%d", port)
	body := map[string]any{
		"specVersion": "1.0",
		"entries": []map[string]any{{
			"identifier": "urn:air:127.0.0.1:mcp:mock",
			"type":       "application/mcp-server-card+json",
			"url":        origin + "/mcp/server-card",
		}},
	}
	w.Header().Set("Content-Type", "application/ai-catalog+json")
	_ = json.NewEncoder(w).Encode(body)
}

func toolNames() []string {
	names := make([]string, len(sampleTools))
	for i, t := range sampleTools {
		names[i] = t.Name
	}
	return names
}
