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
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gridctl/gridctl/pkg/mcp"
)

const (
	diffServerName    = "fixture"
	diffClientName    = "diff-client"
	diffRequestedVer  = "2025-06-18"
	diffTraceKey      = "com.example/trace"
	diffTraceValue    = "abc"
	diffProgressToken = "tok-1"
	diffGroupName     = "lab"
	diffAlias         = "shout"
	diffOverrideText  = "Override description for add."
	diffUnknownTool   = "not-a-tool"
)

func TestDifferential(t *testing.T) {
	if testing.Short() {
		t.Skip("integration test")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()

	seen := newExpectationSet()
	stateless := startDifferential(t, ctx, genStateless)
	handshake := startDifferential(t, ctx, genHandshake)
	stateless.coverage = seen
	handshake.coverage = seen

	for _, env := range []*diffEnv{stateless, handshake} {
		env := env
		t.Run(env.pair.String(), func(t *testing.T) {
			runSameGeneration(t, ctx, env)
		})
	}

	t.Run("stateless->handshake", func(t *testing.T) {
		runCrossLegacyServer(t, ctx, handshake)
	})
	t.Run("handshake->stateless", func(t *testing.T) {
		runCrossModernServer(t, ctx, stateless)
	})
	t.Run("output-format", func(t *testing.T) {
		runOutputFormat(t, ctx, stateless.port, seen)
	})
	t.Run("group", func(t *testing.T) {
		runGroup(t, ctx, stateless.port, seen)
	})
	t.Run("deferred", func(t *testing.T) {
		runDeferred(t, ctx, stateless.port, seen)
	})
	t.Run("code-mode", func(t *testing.T) {
		runCodeMode(t, ctx, stateless.port, seen)
	})
	t.Run("tasks", func(t *testing.T) {
		runTasks(t, ctx, seen)
	})
	t.Run("row coverage", func(t *testing.T) {
		assertDifferentialCoverage(t, seen)
	})
}

// expectationSet records the row IDs cases actually pass to the comparator.
// Coverage is derived from that set, not from a second hand-written list.
type expectationSet struct {
	mu   sync.Mutex
	seen map[string]bool
}

func newExpectationSet() *expectationSet {
	return &expectationSet{seen: map[string]bool{}}
}

func (s *expectationSet) add(ids []string) {
	if s == nil {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, id := range ids {
		if id != "" {
			s.seen[id] = true
		}
	}
}

func (s *expectationSet) has(id string) bool {
	if s == nil {
		return false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.seen[id]
}

func assertDifferentialCoverage(t *testing.T, seen *expectationSet) {
	t.Helper()
	if seen == nil {
		t.Fatal("coverage set is nil")
	}
	for _, row := range differentialRows {
		if row.Uncovered != "" {
			t.Logf("%s uncovered: %s", row.ID, row.Uncovered)
			continue
		}
		if !seen.has(row.ID) {
			t.Errorf("row %s is not expected by any case", row.ID)
		}
	}
}

type diffEnv struct {
	pair     generationPair
	port     int
	direct   *diffClient
	gw       *diffClient
	coverage *expectationSet
}

func startDifferential(t *testing.T, ctx context.Context, server generation) *diffEnv {
	t.Helper()
	port := freePort(t)
	args := []string{"-port", fmt.Sprintf("%d", port), "-differential"}
	if server == genStateless {
		args = append(args, "-protocol", statelessVersion)
	}
	startMockServer(t, mockHTTPServerBin, args...)
	waitForPort(t, ctx, port)

	gw := mcp.NewGateway()
	t.Cleanup(gw.Close)
	if err := registerServer(ctx, gw, diffServerName, port); err != nil {
		t.Fatalf("register %s server: %v", server, err)
	}
	ts := serveGateway(t, gw)
	return &diffEnv{
		pair:   generationPair{Client: server, Server: server},
		port:   port,
		direct: newDiffClient(fmt.Sprintf("http://127.0.0.1:%d/mcp", port), server),
		gw:     newDiffClient(ts.URL+"/mcp", server),
	}
}

func serveGateway(t *testing.T, gw *mcp.Gateway) *httptest.Server {
	t.Helper()
	mux := http.NewServeMux()
	stream := mcp.NewStreamableHTTPServer(gw, nil)
	mux.Handle("/mcp", stream)
	mux.HandleFunc("/groups/{name}/mcp", func(w http.ResponseWriter, r *http.Request) {
		name := r.PathValue("name")
		if !gw.HasGroup(name) {
			http.NotFound(w, r)
			return
		}
		stream.ServeHTTP(w, r.WithContext(mcp.WithGroup(r.Context(), name)))
	})
	ts := httptest.NewServer(mux)
	t.Cleanup(ts.Close)
	return ts
}

func newGatewayOn(t *testing.T, ctx context.Context, port int, configure func(*mcp.Gateway)) (*mcp.Gateway, *httptest.Server) {
	t.Helper()
	gw := mcp.NewGateway()
	t.Cleanup(gw.Close)
	if configure != nil {
		configure(gw)
	}
	if err := registerServer(ctx, gw, diffServerName, port); err != nil {
		t.Fatalf("register: %v", err)
	}
	return gw, serveGateway(t, gw)
}

type diffClient struct {
	url     string
	gen     generation
	session string
	http    *http.Client
}

func newDiffClient(url string, gen generation) *diffClient {
	return &diffClient{url: url, gen: gen, http: &http.Client{}}
}

func (c *diffClient) handshake(t *testing.T, ctx context.Context) []byte {
	t.Helper()
	if c.gen != genHandshake {
		t.Fatal("handshake on a stateless client")
	}
	params := fmt.Sprintf(`{"protocolVersion":%q,"clientInfo":{"name":%q,"version":"1"},"capabilities":{"elicitation":{}}}`, diffRequestedVer, diffClientName)
	status, body, hdr := c.post(t, ctx, "initialize", json.RawMessage(params), false)
	if status != http.StatusOK {
		t.Fatalf("initialize: %d %s", status, body)
	}
	c.session = hdr.Get("Mcp-Session-Id")
	if c.session == "" {
		t.Fatal("initialize returned no session id")
	}
	c.post(t, ctx, "notifications/initialized", json.RawMessage(`{}`), false)
	return body
}

func (c *diffClient) post(t *testing.T, ctx context.Context, method string, params json.RawMessage, fatalStatus bool) (int, []byte, http.Header) {
	t.Helper()
	payload := map[string]any{
		"jsonrpc": "2.0",
		"id":      1,
		"method":  method,
	}
	if method == "notifications/initialized" {
		delete(payload, "id")
	}
	if len(params) > 0 {
		payload["params"] = json.RawMessage(params)
	}
	raw, err := json.Marshal(payload)
	if err != nil {
		t.Fatal(err)
	}
	// Marshal of json.RawMessage preserves number literals inside params.
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.url, bytes.NewReader(raw))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/json")
	if c.gen == genStateless {
		req.Header.Set("MCP-Protocol-Version", statelessVersion)
		req.Header.Set("Mcp-Method", method)
		if name := mcpHeaderName(method, params); name != "" {
			req.Header.Set("Mcp-Name", name)
		}
	}
	if c.session != "" {
		req.Header.Set("Mcp-Session-Id", c.session)
	}
	resp, err := c.http.Do(req)
	if err != nil {
		t.Fatalf("%s %s: %v", method, c.url, err)
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatal(err)
	}
	if fatalStatus && resp.StatusCode != http.StatusOK && resp.StatusCode != http.StatusAccepted {
		t.Fatalf("%s %s: %d %s", method, c.url, resp.StatusCode, body)
	}
	return resp.StatusCode, responseBytes(resp.Header.Get("Content-Type"), body), resp.Header
}

func responseBytes(contentType string, raw []byte) []byte {
	if !strings.Contains(contentType, "text/event-stream") {
		return raw
	}
	var last []byte
	for _, line := range bytes.Split(raw, []byte("\n")) {
		line = bytes.TrimSpace(line)
		if bytes.HasPrefix(line, []byte("data:")) {
			data := bytes.TrimSpace(line[len("data:"):])
			if len(data) > 0 && data[0] == '{' {
				last = data
			}
		}
	}
	if last == nil {
		return raw
	}
	return last
}

func mcpHeaderName(method string, params json.RawMessage) string {
	key := ""
	switch method {
	case "tools/call", "prompts/get":
		key = "name"
	case "resources/read":
		key = "uri"
	case "tasks/get", "tasks/update", "tasks/cancel":
		key = "taskId"
	default:
		return ""
	}
	var obj map[string]json.RawMessage
	if json.Unmarshal(params, &obj) != nil {
		return ""
	}
	var name string
	_ = json.Unmarshal(obj[key], &name)
	return name
}

func (env *diffEnv) compareResponses(t *testing.T, ctx context.Context, name, method string, directParams, gatewayParams json.RawMessage, expected []string, ctxExtra func(*caseContext)) {
	t.Helper()
	_, directBody, _ := env.direct.post(t, ctx, method, directParams, false)
	_, gatewayBody, _ := env.gw.post(t, ctx, method, gatewayParams, false)
	checkCompare(t, name, method, env.pair, directBody, gatewayBody, true, expected, ctxExtra, env.coverage)
}

func (env *diffEnv) compareRecorded(t *testing.T, ctx context.Context, name, method string, directParams, gatewayParams json.RawMessage, expected []string, ctxExtra func(*caseContext)) (directRaw, gatewayRaw []byte) {
	t.Helper()
	_, directBody, _ := env.direct.post(t, ctx, method, directParams, true)
	directRaw, directSeq := readLastRequest(t, ctx, env.port, method)
	_, gatewayBody, _ := env.gw.post(t, ctx, method, gatewayParams, true)
	gatewayRaw, gatewaySeq := readLastRequest(t, ctx, env.port, method)
	if directSeq == 0 || gatewaySeq != directSeq+1 {
		t.Fatalf("%s: recorded request did not advance once per leg (direct seq %d, gateway seq %d)\ndirect response=%s\ngateway response=%s",
			name, directSeq, gatewaySeq, directBody, gatewayBody)
	}
	if !jsonRPCResult(directBody) || !jsonRPCResult(gatewayBody) {
		t.Fatalf("%s: a leg did not return a JSON-RPC result\ndirect=%s\ngateway=%s", name, directBody, gatewayBody)
	}
	checkCompare(t, name, method, env.pair, directRaw, gatewayRaw, false, expected, ctxExtra, env.coverage)
	return directRaw, gatewayRaw
}

func jsonRPCResult(body []byte) bool {
	var env struct {
		Result json.RawMessage `json:"result"`
		Error  json.RawMessage `json:"error"`
	}
	if json.Unmarshal(body, &env) != nil {
		return false
	}
	return len(env.Result) > 0 && string(env.Result) != "null" && len(env.Error) == 0
}

func checkCompare(t *testing.T, name, method string, pair generationPair, direct, gateway []byte, envelope bool, expected []string, ctxExtra func(*caseContext), coverage *expectationSet) {
	t.Helper()
	if coverage != nil {
		coverage.add(expected)
	}
	ctx := caseContext{
		Name: name, Method: method, Pair: pair, Server: diffServerName, Expected: expected,
		RequestedVersion: diffRequestedVer,
	}
	if ctxExtra != nil {
		ctxExtra(&ctx)
	}
	keys := defaultArrayKeys(diffServerName, invertMap(ctx.Rename))
	rep := &recordingReporter{}
	if err := compareJSON(direct, gateway, compareSpec{Context: ctx, Keys: keys, Envelope: envelope}, rep); err != nil {
		t.Fatalf("%s: %v\ndirect=%s\ngateway=%s", name, err, direct, gateway)
	}
	if len(rep.lines) > 0 {
		t.Fatalf("%s\n%s", name, strings.Join(rep.lines, "\n"))
	}
}

func readLastRequest(t *testing.T, ctx context.Context, port int, method string) ([]byte, uint64) {
	t.Helper()
	url := fmt.Sprintf("http://127.0.0.1:%d/debug/last-request?method=%s", port, method)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		t.Fatal(err)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatal(err)
	}
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("last-request %s: %d %s", method, resp.StatusCode, body)
	}
	seq, err := strconv.ParseUint(resp.Header.Get("X-Differential-Request-Seq"), 10, 64)
	if err != nil {
		t.Fatalf("last-request %s: bad sequence header %q", method, resp.Header.Get("X-Differential-Request-Seq"))
	}
	return body, seq
}

func invertMap(in map[string]string) map[string]string {
	if len(in) == 0 {
		return nil
	}
	out := make(map[string]string, len(in))
	for k, v := range in {
		out[v] = k
	}
	return out
}

func metaObject(gen generation, caps, extra string) string {
	var b strings.Builder
	b.WriteByte('{')
	empty := true
	write := func(s string) {
		if !empty {
			b.WriteByte(',')
		}
		empty = false
		b.WriteString(s)
	}
	if gen == genStateless {
		write(`"io.modelcontextprotocol/protocolVersion":"2026-07-28"`)
		write(`"io.modelcontextprotocol/clientInfo":{"name":"` + diffClientName + `","version":"1"}`)
		if caps == "" {
			caps = `{"elicitation":{}}`
		}
		write(`"io.modelcontextprotocol/clientCapabilities":` + caps)
	}
	if extra != "" {
		write(extra)
	}
	b.WriteByte('}')
	if empty {
		return ""
	}
	return b.String()
}

func withMeta(object, meta string) json.RawMessage {
	object = strings.TrimSpace(object)
	if meta == "" {
		return json.RawMessage(object)
	}
	if object == "{}" || object == "" {
		return json.RawMessage(`{"_meta":` + meta + `}`)
	}
	return json.RawMessage(`{"_meta":` + meta + "," + object[1:])
}

func toolParams(name, arguments, meta string) json.RawMessage {
	body := `{"name":` + jsonString(name)
	if arguments != "" {
		body += `,"arguments":` + arguments
	}
	body += "}"
	return withMeta(body, meta)
}

func runSameGeneration(t *testing.T, ctx context.Context, env *diffEnv) {
	if env.pair.Client == genHandshake {
		env.gw.handshake(t, ctx)
	}
	meta := metaObject(env.pair.Client, `{"elicitation":{}}`, "")
	gwName := func(name string) string {
		return diffServerName + "__" + name
	}

	t.Run("tools/list", func(t *testing.T) {
		env.compareResponses(t, ctx, "tools/list", "tools/list", withMeta(`{}`, meta), withMeta(`{}`, meta), []string{"R01"}, nil)
	})
	t.Run("tools/call echo", func(t *testing.T) {
		args := `{"message":"hi"}`
		env.compareResponses(t, ctx, "echo", "tools/call", toolParams("echo", args, meta), toolParams(gwName("echo"), args, meta), nil, nil)
	})
	t.Run("diff_structured", func(t *testing.T) {
		env.compareResponses(t, ctx, "diff_structured", "tools/call", toolParams("diff_structured", `{}`, meta), toolParams(gwName("diff_structured"), `{}`, meta), nil, nil)
	})
	t.Run("diff_extra_keys", func(t *testing.T) {
		env.compareResponses(t, ctx, "diff_extra_keys", "tools/call", toolParams("diff_extra_keys", `{}`, meta), toolParams(gwName("diff_extra_keys"), `{}`, meta), nil, nil)
	})
	t.Run("diff_is_error", func(t *testing.T) {
		env.compareResponses(t, ctx, "diff_is_error", "tools/call", toolParams("diff_is_error", `{}`, meta), toolParams(gwName("diff_is_error"), `{}`, meta), nil, nil)
	})
	t.Run("diff_rpc_error", func(t *testing.T) {
		env.compareResponses(t, ctx, "diff_rpc_error", "tools/call", toolParams("diff_rpc_error", `{}`, meta), toolParams(gwName("diff_rpc_error"), `{}`, meta), []string{"G05"}, nil)
	})
	t.Run("diff_no_args", func(t *testing.T) {
		expected := []string{"R15"}
		if env.pair.Server == genStateless {
			expected = append(expected, "R14")
		}
		env.compareRecorded(t, ctx, "diff_no_args", "tools/call", toolParams("diff_no_args", "", meta), toolParams(gwName("diff_no_args"), "", meta), expected, nil)
	})
	t.Run("unknown tool", func(t *testing.T) {
		env.compareResponses(t, ctx, "unknown", "tools/call", toolParams(diffUnknownTool, `{}`, meta), toolParams(diffUnknownTool, `{}`, meta), []string{"R12"}, func(c *caseContext) {
			c.Features = map[string]bool{"unknownTool": true}
		})
	})
	if env.pair.Client == genHandshake {
		t.Run("initialize", func(t *testing.T) {
			direct := json.RawMessage(fmt.Sprintf(`{"protocolVersion":%q,"clientInfo":{"name":%q,"version":"1"},"capabilities":{"elicitation":{}}}`, diffRequestedVer, diffClientName))
			_, directBody, _ := env.direct.post(t, ctx, "initialize", direct, false)
			gatewayBody := env.gw.handshake(t, ctx)
			checkCompare(t, "initialize", "initialize", env.pair, directBody, gatewayBody, true, []string{"R03", "R11"}, nil, env.coverage)
		})
	} else {
		t.Run("server/discover", func(t *testing.T) {
			env.compareResponses(t, ctx, "discover", "server/discover", withMeta(`{}`, meta), withMeta(`{}`, meta), []string{"R03", "R11"}, nil)
		})
		t.Run("mrtr", func(t *testing.T) {
			runMRTR(t, ctx, env, meta)
		})
	}
	t.Run("prompts/list", func(t *testing.T) {
		env.compareResponses(t, ctx, "prompts/list", "prompts/list", withMeta(`{}`, meta), withMeta(`{}`, meta), []string{"R01"}, nil)
	})
	t.Run("prompts/get", func(t *testing.T) {
		params := withMeta(`{"name":"greet","arguments":{"who":"Ada"}}`, meta)
		gw := withMeta(`{"name":"`+gwName("greet")+`","arguments":{"who":"Ada"}}`, meta)
		env.compareResponses(t, ctx, "prompts/get", "prompts/get", params, gw, nil, nil)
	})
	t.Run("resources/list", func(t *testing.T) {
		env.compareResponses(t, ctx, "resources/list", "resources/list", withMeta(`{}`, meta), withMeta(`{}`, meta), nil, nil)
	})
	t.Run("resources/read", func(t *testing.T) {
		params := withMeta(`{"uri":"file:///diff/note"}`, meta)
		env.compareResponses(t, ctx, "resources/read", "resources/read", params, params, nil, nil)
	})
	t.Run("resource error", func(t *testing.T) {
		params := withMeta(`{"uri":"file:///diff/error"}`, meta)
		env.compareResponses(t, ctx, "resource error", "resources/read", params, params, nil, nil)
	})
	t.Run("request meta tools/call", func(t *testing.T) {
		caps := `{"elicitation":{},"experimental":{"diff":true}}`
		extra := `"` + diffTraceKey + `":"` + diffTraceValue + `","progressToken":"` + diffProgressToken + `"`
		callMeta := metaObject(env.pair.Client, caps, extra)
		var expected []string
		if env.pair.Server == genStateless {
			expected = []string{"R14", "R09"}
		}
		env.compareRecorded(t, ctx, "_meta", "tools/call", toolParams("echo", `{"message":"hi"}`, callMeta), toolParams(gwName("echo"), `{"message":"hi"}`, callMeta), expected, func(c *caseContext) {
			c.Features = map[string]bool{"experimental": true}
		})
	})
	t.Run("request meta prompts/get", func(t *testing.T) {
		extra := `"` + diffTraceKey + `":"` + diffTraceValue + `","progressToken":"` + diffProgressToken + `"`
		callMeta := metaObject(env.pair.Client, `{"elicitation":{}}`, extra)
		params := withMeta(`{"name":"greet","arguments":{"who":"Ada"}}`, callMeta)
		gw := withMeta(`{"name":"`+gwName("greet")+`","arguments":{"who":"Ada"}}`, callMeta)
		expected := []string{}
		if env.pair.Server == genStateless {
			expected = []string{"R14"}
		}
		env.compareRecorded(t, ctx, "prompts/get _meta", "prompts/get", params, gw, expected, nil)
	})
	t.Run("request meta resources/read", func(t *testing.T) {
		extra := `"` + diffTraceKey + `":"` + diffTraceValue + `","progressToken":"` + diffProgressToken + `"`
		callMeta := metaObject(env.pair.Client, `{"elicitation":{}}`, extra)
		params := withMeta(`{"uri":"file:///diff/note"}`, callMeta)
		expected := []string{}
		if env.pair.Server == genStateless {
			expected = []string{"R14"}
		}
		env.compareRecorded(t, ctx, "resources/read _meta", "resources/read", params, params, expected, nil)
	})
	t.Run("large integer", func(t *testing.T) {
		var expected []string
		if env.pair.Server == genStateless {
			expected = []string{"R14"}
		}
		args := `{"n":9007199254740993}`
		env.compareRecorded(t, ctx, "large integer", "tools/call", toolParams("echo", args, meta), toolParams(gwName("echo"), args, meta), expected, nil)
	})
	t.Run("truncation text", func(t *testing.T) {
		args := `{"mode":"text"}`
		env.compareResponses(t, ctx, "diff_large_text", "tools/call", toolParams("diff_large_text", args, meta), toolParams(gwName("diff_large_text"), args, meta), []string{"R10"}, nil)
	})
	t.Run("truncation structured", func(t *testing.T) {
		args := `{"mode":"structured"}`
		env.compareResponses(t, ctx, "diff_large_structured", "tools/call", toolParams("diff_large_text", args, meta), toolParams(gwName("diff_large_text"), args, meta), []string{"R10"}, nil)
	})
}

func runMRTR(t *testing.T, ctx context.Context, env *diffEnv, meta string) {
	t.Helper()
	directParams := toolParams("ask_secret", `{}`, meta)
	gwParams := toolParams(diffServerName+"__ask_secret", `{}`, meta)
	_, directBody, _ := env.direct.post(t, ctx, "tools/call", directParams, false)
	_, gatewayBody, _ := env.gw.post(t, ctx, "tools/call", gwParams, false)
	checkCompare(t, "ask_secret interim", "tools/call", env.pair, directBody, gatewayBody, true, []string{"R02"}, nil, env.coverage)

	directState := resultString(t, directBody, "requestState")
	gatewayState := resultString(t, gatewayBody, "requestState")
	responses := `{"secret_word":{"word":"xyzzy"}}`
	retry := func(name, state string) json.RawMessage {
		return withMeta(`{"name":`+jsonString(name)+`,"arguments":{},"requestState":`+jsonString(state)+`,"inputResponses":`+responses+`}`, meta)
	}
	_, directRetry, _ := env.direct.post(t, ctx, "tools/call", retry("ask_secret", directState), false)
	_, gatewayRetry, _ := env.gw.post(t, ctx, "tools/call", retry(diffServerName+"__ask_secret", gatewayState), false)
	checkCompare(t, "ask_secret retry", "tools/call", env.pair, directRetry, gatewayRetry, true, nil, nil, env.coverage)
}

func resultString(t *testing.T, body []byte, key string) string {
	t.Helper()
	var env struct {
		Result map[string]any `json:"result"`
	}
	if err := json.Unmarshal(body, &env); err != nil {
		t.Fatalf("result %s: %v (%s)", key, err, body)
	}
	s, _ := env.Result[key].(string)
	if s == "" {
		t.Fatalf("result %s empty: %s", key, body)
	}
	return s
}

func runCrossLegacyServer(t *testing.T, ctx context.Context, handshake *diffEnv) {
	meta := metaObject(genStateless, `{"elicitation":{}}`, "")
	client := newDiffClient(handshake.gw.url, genStateless)
	env := &diffEnv{pair: generationPair{genStateless, genHandshake}, port: handshake.port, direct: handshake.direct, gw: client, coverage: handshake.coverage}
	gwName := diffServerName + "__"
	t.Run("tools/call", func(t *testing.T) {
		args := `{"message":"hi"}`
		env.compareResponses(t, ctx, "echo", "tools/call", toolParams("echo", args, meta), toolParams(gwName+"echo", args, meta), []string{"R04"}, nil)
	})
	t.Run("tools/list", func(t *testing.T) {
		env.compareResponses(t, ctx, "tools/list", "tools/list", withMeta(`{}`, meta), withMeta(`{}`, meta), []string{"R01", "R04", "R05"}, nil)
	})
	t.Run("prompts/get", func(t *testing.T) {
		params := withMeta(`{"name":"greet","arguments":{"who":"Ada"}}`, meta)
		gw := withMeta(`{"name":"`+gwName+`greet","arguments":{"who":"Ada"}}`, meta)
		env.compareResponses(t, ctx, "prompts/get", "prompts/get", params, gw, []string{"R04"}, nil)
	})
	t.Run("resources/read", func(t *testing.T) {
		params := withMeta(`{"uri":"file:///diff/note"}`, meta)
		env.compareResponses(t, ctx, "resources/read", "resources/read", params, params, []string{"R04"}, nil)
	})
	t.Run("unknown tool", func(t *testing.T) {
		env.compareResponses(t, ctx, "unknown", "tools/call", toolParams(diffUnknownTool, `{}`, meta), toolParams(diffUnknownTool, `{}`, meta), []string{"R12"}, func(c *caseContext) {
			c.Features = map[string]bool{"unknownTool": true}
		})
	})

	// The direct leg hands the fixture the client's protocol and trace
	// keys. Propagation is pinned off, so the gateway leg carries none of
	// them, and the client's other keys arrive unchanged. Comparing legs
	// alone would not catch trace keys relayed verbatim, so each case also
	// checks them by name.
	withoutTracePropagation(t)
	traceMeta := `"traceparent":"00-0af7651916cd43dd8448eb211c80319c-b7ad6b7169203331-01","tracestate":"client=1","baggage":"k=v"`
	extra := `"` + diffTraceKey + `":"` + diffTraceValue + `","progressToken":"` + diffProgressToken + `",` + traceMeta
	callMeta := metaObject(genStateless, `{"elicitation":{}}`, extra)
	t.Run("request meta tools/call", func(t *testing.T) {
		args := `{"message":"hi"}`
		direct, gateway := env.compareRecorded(t, ctx, "_meta", "tools/call", toolParams("echo", args, callMeta), toolParams(gwName+"echo", args, callMeta), []string{"R14"}, nil)
		assertTraceKeysStripped(t, "tools/call", direct, gateway)
	})
	t.Run("request meta prompts/get", func(t *testing.T) {
		params := withMeta(`{"name":"greet","arguments":{"who":"Ada"}}`, callMeta)
		gw := withMeta(`{"name":"`+gwName+`greet","arguments":{"who":"Ada"}}`, callMeta)
		direct, gateway := env.compareRecorded(t, ctx, "prompts/get _meta", "prompts/get", params, gw, []string{"R14"}, nil)
		assertTraceKeysStripped(t, "prompts/get", direct, gateway)
	})
	t.Run("request meta resources/read", func(t *testing.T) {
		params := withMeta(`{"uri":"file:///diff/note"}`, callMeta)
		direct, gateway := env.compareRecorded(t, ctx, "resources/read _meta", "resources/read", params, params, []string{"R14"}, nil)
		assertTraceKeysStripped(t, "resources/read", direct, gateway)
	})
}

func runCrossModernServer(t *testing.T, ctx context.Context, stateless *diffEnv) {
	client := newDiffClient(stateless.gw.url, genHandshake)
	client.handshake(t, ctx)
	env := &diffEnv{pair: generationPair{genHandshake, genStateless}, port: stateless.port, direct: stateless.direct, gw: client, coverage: stateless.coverage}
	t.Run("tools/call", func(t *testing.T) {
		args := `{"message":"hi"}`
		env.compareResponses(t, ctx, "echo", "tools/call", toolParams("echo", args, ""), toolParams(diffServerName+"__echo", args, ""), nil, nil)
	})
	t.Run("tools/list", func(t *testing.T) {
		env.compareResponses(t, ctx, "tools/list", "tools/list", json.RawMessage(`{}`), json.RawMessage(`{}`), []string{"R01", "R05"}, nil)
	})
	t.Run("ask_secret", func(t *testing.T) {
		_, directBody, _ := env.direct.post(t, ctx, "tools/call", toolParams("ask_secret", `{}`, metaObject(genStateless, `{"elicitation":{}}`, "")), false)
		_, gatewayBody, _ := env.gw.post(t, ctx, "tools/call", toolParams(diffServerName+"__ask_secret", `{}`, ""), false)
		checkCompare(t, "ask_secret", "tools/call", env.pair, directBody, gatewayBody, true, []string{"R13"}, func(c *caseContext) {
			c.Features = map[string]bool{"mrtr": true}
		}, env.coverage)
	})
	t.Run("unknown tool", func(t *testing.T) {
		env.compareResponses(t, ctx, "unknown", "tools/call", toolParams(diffUnknownTool, `{}`, ""), toolParams(diffUnknownTool, `{}`, ""), []string{"R12"}, func(c *caseContext) {
			c.Features = map[string]bool{"unknownTool": true}
		})
	})
}

func runOutputFormat(t *testing.T, ctx context.Context, port int, seen *expectationSet) {
	_, ts := newGatewayOn(t, ctx, port, func(gw *mcp.Gateway) {
		gw.SetDefaultOutputFormat("toon")
	})
	env := &diffEnv{
		pair:     generationPair{genStateless, genStateless},
		port:     port,
		direct:   newDiffClient(fmt.Sprintf("http://127.0.0.1:%d/mcp", port), genStateless),
		gw:       newDiffClient(ts.URL+"/mcp", genStateless),
		coverage: seen,
	}
	meta := metaObject(genStateless, `{"elicitation":{}}`, "")
	t.Run("json text", func(t *testing.T) {
		env.compareResponses(t, ctx, "diff_json_text", "tools/call", toolParams("diff_json_text", `{}`, meta), toolParams(diffServerName+"__diff_json_text", `{}`, meta), []string{"R08"}, func(c *caseContext) {
			c.OutputFormat = "toon"
		})
	})
	t.Run("plain text unchanged", func(t *testing.T) {
		args := `{"message":"hi"}`
		env.compareResponses(t, ctx, "echo", "tools/call", toolParams("echo", args, meta), toolParams(diffServerName+"__echo", args, meta), nil, func(c *caseContext) {
			c.OutputFormat = "toon"
		})
	})
}

func runGroup(t *testing.T, ctx context.Context, port int, seen *expectationSet) {
	_, ts := newGatewayOn(t, ctx, port, func(gw *mcp.Gateway) {
		gw.SetGroupPolicy(mcp.NewGroupPolicy(mcp.GroupsSpec{
			diffGroupName: {
				Servers: []string{diffServerName},
				Overrides: map[string]mcp.GroupOverrideSpec{
					diffServerName + "__echo": {Name: diffAlias},
					diffServerName + "__add":  {Description: diffOverrideText},
				},
			},
		}))
	})
	meta := metaObject(genStateless, `{"elicitation":{}}`, "")
	env := &diffEnv{
		pair:     generationPair{genStateless, genStateless},
		port:     port,
		direct:   newDiffClient(fmt.Sprintf("http://127.0.0.1:%d/mcp", port), genStateless),
		gw:       newDiffClient(ts.URL+"/groups/"+diffGroupName+"/mcp", genStateless),
		coverage: seen,
	}
	groupCtx := func(c *caseContext) {
		c.Group = diffGroupName
		c.Rename = map[string]string{"echo": diffAlias}
		c.DescOverride = map[string]string{"add": diffOverrideText}
	}
	t.Run("tools/list", func(t *testing.T) {
		env.compareResponses(t, ctx, "group list", "tools/list", withMeta(`{}`, meta), withMeta(`{}`, meta), []string{"R01", "R05", "R06"}, groupCtx)
	})
	t.Run("tools/call", func(t *testing.T) {
		args := `{"message":"hi"}`
		env.compareResponses(t, ctx, "group call", "tools/call", toolParams("echo", args, meta), toolParams(diffAlias, args, meta), nil, groupCtx)
	})
	t.Run("discover", func(t *testing.T) {
		env.compareResponses(t, ctx, "group discover", "server/discover", withMeta(`{}`, meta), withMeta(`{}`, meta), []string{"R03", "R05", "R11"}, func(c *caseContext) {
			c.Group = diffGroupName
		})
	})
}

func runDeferred(t *testing.T, ctx context.Context, port int, seen *expectationSet) {
	_, ts := newGatewayOn(t, ctx, port, func(gw *mcp.Gateway) {
		gw.SetToolDiscovery(mcp.DiscoveryDeferred, nil)
	})
	meta := metaObject(genStateless, `{"elicitation":{}}`, "")
	env := &diffEnv{
		pair:     generationPair{genStateless, genStateless},
		port:     port,
		direct:   newDiffClient(fmt.Sprintf("http://127.0.0.1:%d/mcp", port), genStateless),
		gw:       newDiffClient(ts.URL+"/mcp", genStateless),
		coverage: seen,
	}
	flag := func(c *caseContext) { c.Features = map[string]bool{"deferred": true} }
	t.Run("tools/list", func(t *testing.T) {
		env.compareResponses(t, ctx, "deferred list", "tools/list", withMeta(`{}`, meta), withMeta(`{}`, meta), []string{"R05", "R07"}, flag)
	})
	t.Run("call_tool", func(t *testing.T) {
		args := `{"message":"hi"}`
		gwArgs := `{"name":"` + diffServerName + `__echo","arguments":{"message":"hi"}}`
		env.compareResponses(t, ctx, "call_tool", "tools/call", toolParams("echo", args, meta), toolParams("call_tool", gwArgs, meta), nil, flag)
	})
}

func runCodeMode(t *testing.T, ctx context.Context, port int, seen *expectationSet) {
	_, ts := newGatewayOn(t, ctx, port, func(gw *mcp.Gateway) {
		gw.SetCodeMode(5 * time.Second)
	})
	meta := metaObject(genStateless, `{"elicitation":{}}`, "")
	env := &diffEnv{
		pair:     generationPair{genStateless, genStateless},
		port:     port,
		direct:   newDiffClient(fmt.Sprintf("http://127.0.0.1:%d/mcp", port), genStateless),
		gw:       newDiffClient(ts.URL+"/mcp", genStateless),
		coverage: seen,
	}
	env.compareResponses(t, ctx, "code mode list", "tools/list", withMeta(`{}`, meta), withMeta(`{}`, meta), []string{"R05", "R07"}, func(c *caseContext) {
		c.Features = map[string]bool{"codeMode": true}
	})
}

func runTasks(t *testing.T, ctx context.Context, seen *expectationSet) {
	port := freePort(t)
	startMockServer(t, mockHTTPServerBin, "-port", fmt.Sprintf("%d", port), "-protocol", statelessVersion, "-differential", "-tasks")
	waitForPort(t, ctx, port)
	_, ts := newGatewayOn(t, ctx, port, nil)
	metaTasks := metaObject(genStateless, `{"elicitation":{},"extensions":{"io.modelcontextprotocol/tasks":{}}}`, "")
	env := &diffEnv{
		pair:     generationPair{genStateless, genStateless},
		port:     port,
		direct:   newDiffClient(fmt.Sprintf("http://127.0.0.1:%d/mcp", port), genStateless),
		gw:       newDiffClient(ts.URL+"/mcp", genStateless),
		coverage: seen,
	}
	args := `{"message":"hello"}`
	_, gatewayBody, _ := env.gw.post(t, ctx, "tools/call", toolParams(diffServerName+"__echo", args, metaTasks), false)
	_, tasked, _ := env.direct.post(t, ctx, "tools/call", toolParams("echo", args, metaTasks), false)
	if !bytes.Contains(tasked, []byte(`"resultType":"task"`)) {
		t.Fatalf("fixture did not create a task directly: %s", tasked)
	}
	checkCompare(t, "tasks result", "tools/call", env.pair, tasked, gatewayBody, true, nil, func(c *caseContext) {
		c.Features = map[string]bool{"tasks": true}
	}, env.coverage)

	env.direct.post(t, ctx, "tools/call", toolParams("echo", args, metaTasks), false)
	directCaps := readLastCapabilities(t, ctx, port)
	env.gw.post(t, ctx, "tools/call", toolParams(diffServerName+"__echo", args, metaTasks), false)
	gatewayCaps := readLastCapabilities(t, ctx, port)
	checkCompare(t, "tasks capabilities", "tools/call", env.pair, directCaps, gatewayCaps, false, nil, func(c *caseContext) {
		c.Features = map[string]bool{"tasks": true}
	}, env.coverage)

	taskID := resultString(t, tasked, "taskId")
	getParams := withMeta(`{"taskId":`+jsonString(taskID)+`}`, metaTasks)
	_, directGet, _ := env.direct.post(t, ctx, "tasks/get", getParams, false)
	_, gatewayGet, _ := env.gw.post(t, ctx, "tasks/get", getParams, false)
	if !jsonRPCResult(directGet) {
		t.Fatalf("fixture did not answer tasks/get directly: %s", directGet)
	}
	checkCompare(t, "tasks/get", "tasks/get", env.pair, directGet, gatewayGet, true, nil, func(c *caseContext) {
		c.Features = map[string]bool{"tasks": true}
	}, env.coverage)
}

func readLastCapabilities(t *testing.T, ctx context.Context, port int) []byte {
	t.Helper()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, fmt.Sprintf("http://127.0.0.1:%d/debug/last-capabilities", port), nil)
	if err != nil {
		t.Fatal(err)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatal(err)
	}
	return body
}
