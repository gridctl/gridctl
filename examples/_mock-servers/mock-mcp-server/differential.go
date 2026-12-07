package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"log"
	"net/http"
	"strconv"
	"strings"
	"sync"
)

// differentialMode is set by -differential. Existing fixtures keep their
// tool counts and response shapes when the flag is absent.
var differentialMode bool

func init() {
	flag.BoolVar(&differentialMode, "differential", false, "Serve differential-suite tools, prompts, resources, and record raw request params")
}

const (
	differentialInstructions = "Mock server instructions for the differential suite."
	differentialTTL          = 60000
	differentialScope        = "public"
	differentialRPCCode      = -32042
	differentialResourceCode = -32099
	largeResultBytes         = 70000
)

type recordedParams struct {
	seq    uint64
	params json.RawMessage
}

var (
	lastReqMu sync.Mutex
	lastReq   = map[string]recordedParams{}
)

// noteDifferentialRequest stores the raw params of the latest request for
// method and advances that method's sequence. Params stay the decoded
// json.RawMessage; they are not parsed. The sequence lets a caller tell a
// new request from a stale recording.
func noteDifferentialRequest(method string, params json.RawMessage) {
	if !differentialMode {
		return
	}
	lastReqMu.Lock()
	rec := lastReq[method]
	rec.seq++
	if params == nil {
		rec.params = nil
	} else {
		rec.params = append(json.RawMessage(nil), params...)
	}
	lastReq[method] = rec
	lastReqMu.Unlock()
}

func handleLastRequest(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}
	method := r.URL.Query().Get("method")
	lastReqMu.Lock()
	rec := lastReq[method]
	raw := append(json.RawMessage(nil), rec.params...)
	seq := rec.seq
	lastReqMu.Unlock()
	if len(raw) == 0 {
		raw = json.RawMessage("null")
	}
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("X-Differential-Request-Seq", strconv.FormatUint(seq, 10))
	_, _ = w.Write(raw)
}

// enableDifferentialSurface prepares the flag's extra surface. The debug
// route is registered by main only when this runs.
func enableDifferentialSurface() {
	log.Printf("differential surface enabled (protocol %s)", mockProtocolVersion())
}

// serveDifferential handles the flag's methods. False lets the existing
// handlers run, including echo, add, get_time, and ask_secret.
func serveDifferential(w http.ResponseWriter, req Request) bool {
	if !differentialMode {
		return false
	}
	switch req.Method {
	case "initialize":
		if modernMode() {
			return false
		}
		writeDifferentialResult(w, req.ID, differentialInitialize())
		return true
	case "server/discover":
		if !modernMode() {
			return false
		}
		writeDifferentialResult(w, req.ID, differentialDiscover())
		return true
	case "tools/list":
		writeDifferentialResult(w, req.ID, withListCache(differentialToolsList()))
		return true
	case "tools/call":
		return serveDifferentialCall(w, req)
	case "prompts/list":
		writeDifferentialResult(w, req.ID, withListCache(differentialPromptsList()))
		return true
	case "prompts/get":
		writeDifferentialResult(w, req.ID, withReadCache(differentialPromptGet(req.Params)))
		return true
	case "resources/list":
		writeDifferentialResult(w, req.ID, withListCache(differentialResourcesList()))
		return true
	case "resources/templates/list":
		writeDifferentialResult(w, req.ID, withListCache(`{"resourceTemplates":[]}`))
		return true
	case "resources/read":
		return serveDifferentialRead(w, req)
	default:
		return false
	}
}

func serveDifferentialCall(w http.ResponseWriter, req Request) bool {
	name := rawStringField(req.Params, "name")
	switch name {
	case "diff_structured":
		writeDifferentialResult(w, req.ID, withResultType(differentialStructured()))
	case "diff_extra_keys":
		writeDifferentialResult(w, req.ID, withResultType(differentialExtraKeys()))
	case "diff_is_error":
		writeDifferentialResult(w, req.ID, withResultType(differentialIsError()))
	case "diff_rpc_error":
		writeDifferentialError(w, req.ID, http.StatusOK, differentialRPCCode, "fixture rpc error", `{"reason":"differential"}`)
	case "diff_json_text":
		writeDifferentialResult(w, req.ID, withResultType(differentialJSONText()))
	case "diff_large_text":
		writeDifferentialResult(w, req.ID, withResultType(differentialLarge(req.Params)))
	case "diff_no_args":
		writeDifferentialResult(w, req.ID, withResultType(`{"content":[{"type":"text","text":"no-args ok"}]}`))
	default:
		return false
	}
	return true
}

func serveDifferentialRead(w http.ResponseWriter, req Request) bool {
	uri := rawStringField(req.Params, "uri")
	switch uri {
	case "file:///diff/error":
		writeDifferentialError(w, req.ID, http.StatusOK, differentialResourceCode, "fixture resource error", `{"uri":"file:///diff/error","reason":"differential"}`)
	case "file:///diff/note":
		writeDifferentialResult(w, req.ID, withReadCache(`{"contents":[{"uri":"file:///diff/note","mimeType":"text/plain","text":"differential note"}]}`))
	default:
		return false
	}
	return true
}

func differentialInitialize() string {
	return `{` +
		`"protocolVersion":"2024-11-05",` +
		`"serverInfo":{"name":"mock-mcp-server","version":"1.0.0"},` +
		`"capabilities":` + differentialCapabilities() + `,` +
		`"instructions":` + jsonQuote(differentialInstructions) +
		`}`
}

func differentialDiscover() string {
	return `{` +
		`"resultType":"complete",` +
		`"supportedVersions":["2026-07-28"],` +
		`"capabilities":` + differentialCapabilities() + `,` +
		`"instructions":` + jsonQuote(differentialInstructions) + `,` +
		`"ttlMs":` + fmt.Sprintf("%d", differentialTTL) + `,` +
		`"cacheScope":"` + differentialScope + `",` +
		`"_meta":{"io.modelcontextprotocol/serverInfo":{"name":"mock-mcp-server","version":"2.0.0"}}` +
		`}`
}

// differentialCapabilities replaces the discover and initialize capability
// object. -tasks and -list-changed still apply; the tool list itself does not.
func differentialCapabilities() string {
	tools := `{}`
	if listChanged {
		tools = `{"listChanged":true}`
	}
	base := `{"tools":` + tools + `,"prompts":{},"resources":{}}`
	if tasksMode && modernMode() {
		return mergeRawKeys(base, `"extensions":{"io.modelcontextprotocol/tasks":{}}`)
	}
	return base
}

func differentialToolsList() string {
	tools := []string{
		`{"name":"echo","description":"Echoes back the input message","inputSchema":{"type":"object","properties":{"message":{"type":"string","description":"The message to echo back"}},"required":["message"]}}`,
		`{"name":"add","description":"Adds two numbers together","inputSchema":{"type":"object","properties":{"a":{"type":"number","description":"First number"},"b":{"type":"number","description":"Second number"}},"required":["a","b"]}}`,
		`{"name":"get_time","description":"Returns the current server time","inputSchema":{"type":"object","properties":{}}}`,
	}
	if modernMode() {
		tools = append(tools, `{"name":"ask_secret","description":"Requires additional input via MRTR before answering","inputSchema":{"type":"object","properties":{}}}`)
	}
	tools = append(tools,
		`{"name":"diff_structured","description":"Returns structuredContent with a large integer and a 1.0 float","inputSchema":{"type":"object","properties":{}}}`,
		`{"name":"diff_extra_keys","description":"Returns unknown keys on the result and on a content block","inputSchema":{"type":"object","properties":{}}}`,
		`{"name":"diff_is_error","description":"Returns an isError result","inputSchema":{"type":"object","properties":{}}}`,
		`{"name":"diff_rpc_error","description":"Returns a JSON-RPC error","inputSchema":{"type":"object","properties":{}}}`,
		`{"name":"diff_json_text","description":"Returns one text block whose text is a JSON array","inputSchema":{"type":"object","properties":{}}}`,
		`{"name":"diff_large_text","description":"Returns an oversized text block or structuredContent","inputSchema":{"type":"object","properties":{"mode":{"type":"string","description":"text or structured"}}}}`,
		`{"name":"diff_no_args","description":"Takes no arguments","inputSchema":{"type":"object","properties":{}}}`,
		`{"name":"diff_rich","title":"Rich fixture","description":"Carries title, annotations, outputSchema, meta, and an unknown key","inputSchema":{"type":"object","properties":{}},"outputSchema":{"type":"object","properties":{"ok":{"type":"boolean"}}},"annotations":{"readOnlyHint":true,"x-fixture-ann":"kept"},"_meta":{"x-fixture":"tool-meta"},"x-fixture-tool":"kept"}`,
	)
	return `{"tools":[` + strings.Join(tools, ",") + `]}`
}

func differentialPromptsList() string {
	return `{"prompts":[{"name":"greet","description":"Greets someone","arguments":[{"name":"who","description":"Who to greet","required":true}]}]}`
}

func differentialPromptGet(params json.RawMessage) string {
	who := rawStringField(rawObjectField(params, "arguments"), "who")
	if who == "" {
		who = "stranger"
	}
	text := jsonQuote("Hello, " + who)
	return `{"description":"Greets someone","messages":[{"role":"user","content":{"type":"text","text":` + text + `}}]}`
}

func differentialResourcesList() string {
	return `{"resources":[{"uri":"file:///diff/note","name":"note","description":"A text note","mimeType":"text/plain"},{"uri":"file:///diff/error","name":"error","description":"A read that returns an error","mimeType":"text/plain"}]}`
}

// differentialStructured keeps the integer above 2^53 and the 1.0 literal
// as text so encoding/json cannot round them before they leave the process.
func differentialStructured() string {
	return `{"content":[{"type":"text","text":"structured"}],"structuredContent":{"n":9007199254740993,"f":1.0}}`
}

func differentialExtraKeys() string {
	return `{"content":[{"type":"text","text":"extra","x-fixture-block":"kept"},{"type":"text","text":"meta-block","_meta":{"count":9007199254740993}}],"_meta":{"count":9007199254740993,"label":"fixture"},"x-fixture-extra":{"kept":true}}`
}

func differentialIsError() string {
	return `{"content":[{"type":"text","text":"fixture error"}],"isError":true}`
}

func differentialJSONText() string {
	text := jsonQuote(`[{"id":1,"name":"a"},{"id":2,"name":"b"}]`)
	return `{"content":[{"type":"text","text":` + text + `}]}`
}

func differentialLarge(params json.RawMessage) string {
	mode := rawStringField(rawObjectField(params, "arguments"), "mode")
	if mode == "structured" {
		blob := strings.Repeat("b", largeResultBytes)
		return `{"content":[{"type":"text","text":"short"}],"structuredContent":{"blob":"` + blob + `"}}`
	}
	return `{"content":[{"type":"text","text":"` + strings.Repeat("a", largeResultBytes) + `"}]}`
}

func withResultType(result string) string {
	if !modernMode() {
		return result
	}
	return mergeRawKeys(result, `"resultType":"complete"`)
}

func withListCache(result string) string {
	if !modernMode() {
		return result
	}
	return mergeRawKeys(result, fmt.Sprintf(`"resultType":"complete","ttlMs":%d,"cacheScope":"%s"`, differentialTTL, differentialScope))
}

func withReadCache(result string) string {
	if !modernMode() {
		return result
	}
	return mergeRawKeys(result, fmt.Sprintf(`"resultType":"complete","ttlMs":%d,"cacheScope":"%s"`, differentialTTL, differentialScope))
}

// mergeRawKeys inserts fields into a JSON object without re-encoding the
// existing values, so number literals in those values stay intact.
func mergeRawKeys(object, fields string) string {
	object = strings.TrimSpace(object)
	if len(object) < 2 || object[0] != '{' {
		return object
	}
	if object == "{}" {
		return "{" + fields + "}"
	}
	return "{" + fields + "," + object[1:]
}

func writeDifferentialResult(w http.ResponseWriter, id json.RawMessage, result string) {
	if len(id) == 0 {
		id = json.RawMessage("null")
	}
	body := `{"jsonrpc":"2.0","id":` + string(id) + `,"result":` + result + `}`
	w.Header().Set("Content-Type", "application/json")
	_, _ = w.Write([]byte(body))
}

func writeDifferentialError(w http.ResponseWriter, id json.RawMessage, status, code int, message, data string) {
	if len(id) == 0 {
		id = json.RawMessage("null")
	}
	msg, _ := json.Marshal(message)
	body := fmt.Sprintf(`{"jsonrpc":"2.0","id":%s,"error":{"code":%d,"message":%s,"data":%s}}`, string(id), code, msg, data)
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_, _ = w.Write([]byte(body))
}

func rawStringField(raw json.RawMessage, key string) string {
	field := rawObjectField(raw, key)
	if len(field) == 0 {
		return ""
	}
	var s string
	if err := json.Unmarshal(field, &s); err != nil {
		return ""
	}
	return s
}

func rawObjectField(raw json.RawMessage, key string) json.RawMessage {
	if len(raw) == 0 {
		return nil
	}
	var obj map[string]json.RawMessage
	if err := json.Unmarshal(raw, &obj); err != nil || obj == nil {
		return nil
	}
	return obj[key]
}

func jsonQuote(s string) string {
	b, _ := json.Marshal(s)
	return string(b)
}
