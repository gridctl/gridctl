//go:build integration

package integration

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/gridctl/gridctl/pkg/format"
	"github.com/gridctl/gridctl/pkg/mcp"
)

type rowKind int

const (
	declaredRewrite rowKind = iota
	expectedDifference
)

// diffRow is one declared rewrite or recorded gap. Claims must check
// values on both sides; a path-only predicate hides regressions.
type diffRow struct {
	ID        string
	Name      string
	Where     string
	Condition string
	Kind      rowKind
	Owner     string
	Pairs     []generationPair
	Uncovered string
	Claims    func(d difference, c caseContext) bool
}

const (
	diffServerLimit = 65536
	mrtrErrorText   = "tool requires additional input via MRTR (2026-07-28), which this session's protocol generation cannot relay; use a client that speaks the stateless generation"
	unknownToolText = "Error: unknown tool"
)

var allPairs = []generationPair{
	{genStateless, genStateless},
	{genHandshake, genHandshake},
	{genStateless, genHandshake},
	{genHandshake, genStateless},
}

var statelessClientLegacyServer = []generationPair{{genStateless, genHandshake}}
var handshakeClientModernServer = []generationPair{{genHandshake, genStateless}}
var statelessServerPairs = []generationPair{{genStateless, genStateless}, {genHandshake, genStateless}}

// differentialRows is the suite's claim table. R01-R15 are declared
// rewrites. G01 onward are gaps the current relay has and a later item
// is expected to close.
var differentialRows = []diffRow{
	{
		ID: "R01", Name: "prefixed tool and prompt names",
		Where:     "pkg/mcp/router.go AggregatedTools; pkg/mcp/prompts.go prefixPromptName",
		Condition: "tools/list, tools/call, prompts/list, and prompts/get, unless a group rename replaces the name",
		Kind:      declaredRewrite, Pairs: allPairs, Claims: claimsR01,
	},
	{
		ID: "R02", Name: "MRTR requestState envelope",
		Where:     "pkg/mcp/mrtr.go wrapRequestState; pkg/mcp/stateless.go handleStatelessToolsCall",
		Condition: "stateless pair, interim results and retries; gateway requestState is a non-empty gridctl envelope and not the origin bytes",
		Kind:      declaredRewrite, Pairs: []generationPair{{genStateless, genStateless}}, Claims: claimsR02,
	},
	{
		ID: "R03", Name: "gateway instructions",
		Where:     "pkg/mcp/gateway.go buildInstructions",
		Condition: "initialize and server/discover; the instructions string is gridctl's own text",
		Kind:      declaredRewrite, Pairs: allPairs, Claims: claimsR03,
	},
	{
		ID: "R04", Name: "legacy resultType synthesis",
		Where:     "pkg/mcp/stateless.go handleStatelessToolsCall; pkg/mcp/resources.go classifyRelay",
		Condition: "stateless client and handshake server; resultType is complete when the direct side lacks it, and prompts/get and resources/read also gain ttlMs 0 and cacheScope private",
		Kind:      declaredRewrite, Pairs: statelessClientLegacyServer, Claims: claimsR04,
	},
	{
		ID: "R05", Name: "aggregated list cache metadata",
		Where:     "pkg/mcp/stateless.go aggregateListCacheMeta; pkg/mcp/resources.go withoutCacheFields",
		Condition: "list results and server/discover; the handshake edge drops ttlMs and cacheScope, and a group, deferred mode, or code mode forces cacheScope private",
		Kind:      declaredRewrite, Pairs: allPairs, Claims: claimsR05,
	},
	{
		ID: "R06", Name: "group rename and description override",
		Where:     "pkg/mcp/groups.go filterAndRewrite",
		Condition: "group endpoints; a rename replaces the exposed name, patches the quoted name in the routing wrapper, and retitles a synthesized title to the alias",
		Kind:      declaredRewrite, Pairs: allPairs, Claims: claimsR06,
	},
	{
		ID: "R07", Name: "injected meta-tools",
		Where:     "pkg/mcp/discovery_mode.go SearchToolsTool; pkg/mcp/codemode.go ToolsList",
		Condition: "deferred mode replaces the list with search_tools and call_tool; code mode replaces it with search and execute",
		Kind:      declaredRewrite, Pairs: allPairs, Claims: claimsR07,
	},
	{
		ID: "R08", Name: "output format conversion",
		Where:     "pkg/mcp/gateway.go applyFormatConversion",
		Condition: "tools/call when an output format other than json or text is set, and only for a text block whose text is JSON",
		Kind:      declaredRewrite, Pairs: allPairs, Claims: claimsR08,
	},
	{
		ID: "R09", Name: "downstream capability filter",
		Where:     "pkg/mcp/capability_allowlist.go filterClientCapabilities",
		Condition: "stateless downstream requests; a non-carried client capability other than Tasks is removed",
		Kind:      declaredRewrite, Pairs: statelessServerPairs, Claims: claimsR09,
	},
	{
		ID: "R10", Name: "tool result truncation",
		Where:     "pkg/mcp/gateway.go applyTruncation; pkg/format/truncate.go TruncateResult",
		Condition: "every tools/call; text above maxToolResultBytes is a prefix plus the truncation marker, and oversized structuredContent is dropped with a text notice",
		Kind:      declaredRewrite, Pairs: allPairs, Claims: claimsR10,
	},
	{
		ID: "R11", Name: "gateway identity",
		Where:     "pkg/mcp/gateway.go finishInitialize; pkg/mcp/stateless.go HandleServerDiscover",
		Condition: "initialize and server/discover; serverInfo, the capability object, protocolVersion, and supportedVersions are the gateway's, and a group endpoint suffixes the name",
		Kind:      declaredRewrite, Pairs: allPairs, Claims: claimsR11,
	},
	{
		ID: "R12", Name: "unknown tool shape",
		Where:     "pkg/mcp/stateless.go handleStatelessToolsCall; pkg/mcp/gateway.go dispatchToolsCall",
		Condition: "a name that routes nowhere; the stateless edge returns error -32602 and the handshake edge returns an isError result",
		Kind:      declaredRewrite, Pairs: allPairs, Claims: claimsR12,
	},
	{
		ID: "R13", Name: "cross-generation MRTR refusal",
		Where:     "pkg/mcp/streamable.go handleToolsCall",
		Condition: "handshake client and stateless server; input_required is replaced with an isError result",
		Kind:      declaredRewrite, Pairs: handshakeClientModernServer, Claims: claimsR13,
	},
	{
		ID: "R14", Name: "gateway request meta",
		Where:     "pkg/mcp/era_probe.go stampStatelessMeta; pkg/mcp/meta_inject.go injectMetaTraceparent",
		Condition: "every stateless downstream request; protocol version, clientInfo gridctl-gateway, and client capabilities are gateway-owned. Trace keys need a sampled span and are not required to fire",
		Kind:      declaredRewrite, Pairs: statelessServerPairs, Claims: claimsR14,
	},
	{
		ID: "R15", Name: "empty arguments object",
		Where:     "pkg/mcp/client_base.go CallTool",
		Condition: "every tools/call; a call with no arguments reaches the server as arguments {}",
		Kind:      declaredRewrite, Pairs: allPairs, Claims: claimsR15,
	},
	{
		ID: "G01", Name: "closed tools/call result drops unknown keys",
		Where:     "pkg/mcp/types.go ToolCallResult; pkg/mcp/client_base.go CallTool",
		Condition: "top-level tools/call result keys the closed struct does not model are dropped. The task-field half is unobservable until item 14 lifts the Tasks strip; G02 covers that replaced result",
		Kind:      expectedDifference, Owner: "item 14", Pairs: allPairs, Claims: claimsG01,
	},
	{
		ID: "G02", Name: "Tasks stripped before the server sees it",
		Where:     "pkg/mcp/capability_allowlist.go; pkg/mcp/stateless.go HandleServerDiscover",
		Condition: "stateless pair when the client declares Tasks; the server answers with an ordinary result, and the tasks extension is absent from the capabilities it saw",
		Kind:      expectedDifference, Owner: "item 14", Pairs: []generationPair{{genStateless, genStateless}}, Claims: claimsG02,
	},
	{
		ID: "G03", Name: "tools/call drops client request meta",
		Where:     "pkg/mcp/types.go ToolCallParams; pkg/mcp/client_base.go CallTool",
		Condition: "tools/call; the client's request _meta does not reach the server",
		Kind:      expectedDifference, Owner: "item 15", Pairs: allPairs, Claims: claimsG03,
	},
	{
		ID: "G04", Name: "large integer argument rounded",
		Where:     "pkg/mcp/tool_call_decode.go decodeUpstreamToolCall",
		Condition: "tools/call arguments; an integer above 2^53 reaches the server rounded through float64",
		Kind:      expectedDifference, Owner: "item 15 (proposed)", Pairs: allPairs, Claims: claimsG04,
	},
	{
		ID: "G05", Name: "tools/call JSON-RPC error becomes isError",
		Where:     "pkg/mcp/gateway.go dispatchToolsCall",
		Condition: "tools/call; a downstream JSON-RPC error comes back as an isError result whose text starts with Error calling tool:. prompts/get and resources/read relay code, message, and data",
		Kind:      expectedDifference, Owner: "item 14 (proposed)", Pairs: allPairs, Claims: claimsG05,
	},
	{
		ID: "G06", Name: "result meta number re-encoded",
		Where:     "pkg/mcp/types.go ToolCallResult.Meta",
		Condition: "tools/call result _meta is map[string]any, so an integer above 2^53 is rounded. Content-block _meta stays raw and is not this row",
		Kind:      expectedDifference, Owner: "item 14", Pairs: allPairs, Claims: claimsG06,
	},
}

func TestDifferential_RowTable(t *testing.T) {
	want := []string{
		"R01", "R02", "R03", "R04", "R05", "R06", "R07", "R08", "R09", "R10", "R11", "R12", "R13", "R14", "R15",
		"G01", "G02", "G03", "G04", "G05", "G06",
	}
	got := map[string]diffRow{}
	for _, row := range differentialRows {
		if _, dup := got[row.ID]; dup {
			t.Errorf("duplicate row %s", row.ID)
		}
		got[row.ID] = row
		if row.Claims == nil && row.Uncovered == "" {
			t.Errorf("%s has no claim predicate", row.ID)
		}
		if row.Kind == expectedDifference && row.Owner == "" {
			t.Errorf("%s is an expected difference without an owner", row.ID)
		}
	}
	for _, id := range want {
		if _, ok := got[id]; !ok {
			t.Errorf("missing row %s", id)
		}
	}
}

func claimsR01(d difference, c caseContext) bool {
	if !strings.HasSuffix(d.Path, ".name") && !strings.HasSuffix(d.Path, ".description") && !strings.HasSuffix(d.Path, ".title") {
		return false
	}
	key := elementKey(d.Path)
	if key == "" || c.Server == "" {
		return false
	}
	switch {
	case strings.HasSuffix(d.Path, ".name"):
		direct, ok1 := d.Direct.(string)
		gateway, ok2 := d.Gateway.(string)
		return ok1 && ok2 && direct == key && gateway == c.Server+"__"+direct
	case strings.HasSuffix(d.Path, ".description"):
		direct, ok1 := d.Direct.(string)
		gateway, ok2 := d.Gateway.(string)
		if !ok1 || !ok2 {
			return false
		}
		want := fmt.Sprintf("MCP server: %s. Call using the exact tool name %q. %s", c.Server, c.Server+"__"+key, direct)
		return gateway == want
	default:
		gateway, ok := d.Gateway.(string)
		if !ok || gateway != c.Server+"__"+key {
			return false
		}
		if !d.DirectPresent {
			return true
		}
		direct, ok := d.Direct.(string)
		return ok && direct == key
	}
}

func claimsR02(d difference, _ caseContext) bool {
	if !strings.HasSuffix(d.Path, "requestState") || !d.GatewayPresent {
		return false
	}
	gateway, ok := d.Gateway.(string)
	if !ok || gateway == "" || !strings.HasPrefix(gateway, "gridctl-mrtr-v1:") {
		return false
	}
	direct, _ := d.Direct.(string)
	return gateway != direct
}

func claimsR03(d difference, c caseContext) bool {
	if !strings.HasSuffix(d.Path, "instructions") || !d.GatewayPresent {
		return false
	}
	gateway, ok := d.Gateway.(string)
	if !ok || !strings.HasPrefix(gateway, "gridctl is an MCP gateway") {
		return false
	}
	if c.Server != "" && !strings.Contains(gateway, "`"+c.Server+"`") && !strings.Contains(gateway, c.Server) {
		return false
	}
	direct, _ := d.Direct.(string)
	return gateway != direct
}

func claimsR04(d difference, c caseContext) bool {
	if c.Pair.Client != genStateless || c.Pair.Server != genHandshake {
		return false
	}
	if strings.HasSuffix(d.Path, "resultType") {
		return !d.DirectPresent && d.Gateway == "complete"
	}
	if c.Method != "prompts/get" && c.Method != "resources/read" {
		return false
	}
	if strings.HasSuffix(d.Path, "ttlMs") {
		return !d.DirectPresent && numberText(d.Gateway) == "0"
	}
	if strings.HasSuffix(d.Path, "cacheScope") {
		return !d.DirectPresent && d.Gateway == "private"
	}
	return false
}

func claimsR05(d difference, c caseContext) bool {
	switch c.Method {
	case "tools/list", "prompts/list", "resources/list", "server/discover":
	default:
		return false
	}
	if c.Pair.Client == genHandshake && d.DirectPresent && !d.GatewayPresent &&
		(strings.HasSuffix(d.Path, "ttlMs") || strings.HasSuffix(d.Path, "cacheScope") || strings.HasSuffix(d.Path, "resultType")) {
		return true
	}
	if strings.HasSuffix(d.Path, "ttlMs") && !d.DirectPresent && numberText(d.Gateway) == "0" && c.Pair.Server == genHandshake {
		return true
	}
	if strings.HasSuffix(d.Path, "cacheScope") && d.Gateway == "private" {
		direct, _ := d.Direct.(string)
		if direct == "public" {
			return c.Group != "" || c.feature("deferred") || c.feature("codeMode")
		}
		if !d.DirectPresent && c.Pair.Server == genHandshake {
			return true
		}
	}
	return false
}

func claimsR06(d difference, c caseContext) bool {
	key := elementKey(d.Path)
	if key == "" {
		return false
	}
	if strings.HasSuffix(d.Path, ".name") {
		alias, ok := c.Rename[key]
		direct, _ := d.Direct.(string)
		gateway, _ := d.Gateway.(string)
		return ok && direct == key && gateway == alias
	}
	if strings.HasSuffix(d.Path, ".description") {
		direct, _ := d.Direct.(string)
		gateway, _ := d.Gateway.(string)
		if override, ok := c.DescOverride[key]; ok && gateway == override {
			return true
		}
		if alias, ok := c.Rename[key]; ok {
			want := fmt.Sprintf("MCP server: %s. Call using the exact tool name %q. %s", c.Server, alias, direct)
			return gateway == want
		}
	}
	if strings.HasSuffix(d.Path, ".title") {
		alias, ok := c.Rename[key]
		gateway, _ := d.Gateway.(string)
		if !ok || gateway != alias {
			return false
		}
		if !d.DirectPresent {
			return true
		}
		direct, _ := d.Direct.(string)
		return direct == key || direct == c.Server+"__"+key
	}
	return false
}

func claimsR07(d difference, c caseContext) bool {
	if !c.feature("deferred") && !c.feature("codeMode") {
		return false
	}
	// The replaced list has a different element order. Nothing else in
	// this suite reorders a tool list.
	if d.Path == "result.tools.$order" {
		return true
	}
	if !strings.HasPrefix(d.Path, "result.tools[") || strings.Contains(d.Path, "].") {
		return false
	}
	if d.DirectPresent && !d.GatewayPresent {
		return true
	}
	if !d.DirectPresent && d.GatewayPresent {
		switch elementKey(d.Path) {
		case "search", "execute", "search_tools", "call_tool":
			return true
		}
	}
	return false
}

func claimsR08(d difference, c caseContext) bool {
	if c.OutputFormat == "" || c.OutputFormat == "json" || c.OutputFormat == "text" {
		return false
	}
	if !strings.HasSuffix(d.Path, ".text") || !d.DirectPresent || !d.GatewayPresent {
		return false
	}
	direct, ok1 := d.Direct.(string)
	gateway, ok2 := d.Gateway.(string)
	if !ok1 || !ok2 || gateway == direct {
		return false
	}
	var parsed any
	if json.Unmarshal([]byte(direct), &parsed) != nil {
		return false
	}
	want, err := format.Format(parsed, c.OutputFormat)
	return err == nil && gateway == want
}

func claimsR09(d difference, c caseContext) bool {
	if c.Pair.Server != genStateless || !d.DirectPresent || d.GatewayPresent {
		return false
	}
	capsIdx := segmentIndex(d.Segments, "io.modelcontextprotocol/clientCapabilities")
	if capsIdx < 0 || len(d.Segments) == 0 {
		return false
	}
	key := d.Segments[len(d.Segments)-1]
	switch key {
	case "experimental":
		return true
	case "elicitation", "sampling", "roots", "extensions",
		"io.modelcontextprotocol/ui", "io.modelcontextprotocol/tasks":
		return false
	}
	if strings.Contains(key, "tasks") {
		return false
	}
	extIdx := segmentIndex(d.Segments, "extensions")
	return extIdx > capsIdx && extIdx == len(d.Segments)-2
}

func claimsR10(d difference, _ caseContext) bool {
	if strings.HasSuffix(d.Path, ".text") && d.DirectPresent && d.GatewayPresent {
		direct, ok1 := d.Direct.(string)
		gateway, ok2 := d.Gateway.(string)
		if !ok1 || !ok2 {
			return false
		}
		truncated, ok := format.TruncateResult(direct, diffServerLimit)
		return ok && gateway == truncated
	}
	if strings.HasSuffix(d.Path, "structuredContent") && d.DirectPresent && !d.GatewayPresent {
		raw, err := json.Marshal(d.Direct)
		return err == nil && len(raw) > diffServerLimit
	}
	if strings.Contains(d.Path, "content[") && !d.DirectPresent && d.GatewayPresent {
		text := contentText(d.Gateway)
		var n, limit int
		if _, err := fmt.Sscanf(text, "[structuredContent dropped: %d bytes exceeds the %d-byte result limit]", &n, &limit); err != nil {
			return false
		}
		return limit == diffServerLimit && n > limit && text == fmt.Sprintf("[structuredContent dropped: %d bytes exceeds the %d-byte result limit]", n, limit)
	}
	return false
}

func claimsR11(d difference, c caseContext) bool {
	if c.Method != "initialize" && c.Method != "server/discover" {
		return false
	}
	gatewayName := "gridctl-gateway"
	if c.Group != "" {
		gatewayName += "/" + c.Group
	}
	if strings.HasSuffix(d.Path, "protocolVersion") && !strings.Contains(d.Path, "_meta") {
		direct, _ := d.Direct.(string)
		gateway, _ := d.Gateway.(string)
		want := c.RequestedVersion
		if want == "" {
			want = "2025-06-18"
		}
		return direct == "2024-11-05" && gateway == want
	}
	if strings.Contains(d.Path, "supportedVersions") {
		if strings.HasSuffix(d.Path, "supportedVersions") {
			return versionListIs(d.Gateway, mcp.SupportedProtocolVersions) && !versionListIs(d.Direct, mcp.SupportedProtocolVersions)
		}
		// The walker compares the array by index. Extra gateway versions
		// are presence differences whose value is one supported version.
		gateway, _ := d.Gateway.(string)
		return !d.DirectPresent && d.GatewayPresent && isProtocolVersion(gateway)
	}
	if strings.Contains(d.Path, "serverInfo") && strings.HasSuffix(d.Path, ".name") {
		direct, _ := d.Direct.(string)
		return d.Gateway == gatewayName && direct == "mock-mcp-server"
	}
	if strings.Contains(d.Path, "serverInfo") && strings.HasSuffix(d.Path, ".version") {
		return d.Gateway == "dev" && d.Direct != d.Gateway
	}
	if strings.Contains(d.Path, "serverInfo") && strings.HasSuffix(d.Path, ".title") {
		return d.Gateway == gatewayName && (!d.DirectPresent || d.Direct != d.Gateway)
	}
	if strings.Contains(d.Path, "capabilities") && strings.HasSuffix(d.Path, "listChanged") {
		return d.Gateway == true && d.Direct != true
	}
	return false
}

func claimsR12(d difference, c caseContext) bool {
	if !c.feature("unknownTool") {
		return false
	}
	if c.Pair.Client == genStateless {
		if d.Path == "result" && d.DirectPresent && !d.GatewayPresent {
			return objectBool(d.Direct, "isError")
		}
		if d.Path == "error" && !d.DirectPresent && d.GatewayPresent {
			return numberText(objectField(d.Gateway, "code")) == "-32602"
		}
		return false
	}
	if strings.HasSuffix(d.Path, ".text") && d.Gateway == unknownToolText {
		direct, _ := d.Direct.(string)
		return strings.HasPrefix(direct, "Unknown tool: ")
	}
	if c.Pair.Server == genStateless && strings.HasSuffix(d.Path, "resultType") && d.Direct == "complete" && !d.GatewayPresent {
		return true
	}
	return false
}

func claimsR13(d difference, c caseContext) bool {
	if c.Pair.Client != genHandshake || c.Pair.Server != genStateless || !c.feature("mrtr") {
		return false
	}
	if strings.HasSuffix(d.Path, "resultType") && d.Direct == "input_required" && !d.GatewayPresent {
		return true
	}
	if (strings.HasSuffix(d.Path, "requestState") || strings.HasSuffix(d.Path, "inputRequests")) && d.DirectPresent && !d.GatewayPresent {
		return true
	}
	if strings.HasSuffix(d.Path, "isError") && d.Gateway == true && !d.DirectPresent {
		return true
	}
	if strings.HasSuffix(d.Path, "content") && contentText(d.Gateway) == mrtrErrorText && (d.Direct == nil || !d.DirectPresent) {
		return true
	}
	if strings.HasSuffix(d.Path, ".text") && d.Gateway == mrtrErrorText {
		return true
	}
	return false
}

func claimsR14(d difference, c caseContext) bool {
	if c.Pair.Server != genStateless || !strings.Contains(d.Path, "_meta") || !d.GatewayPresent {
		return false
	}
	if strings.Contains(d.Path, "protocolVersion") && strings.HasSuffix(d.Path, "protocolVersion") {
		gateway, _ := d.Gateway.(string)
		return gateway != "" && gateway != fmt.Sprint(d.Direct) && isProtocolVersion(gateway)
	}
	if strings.Contains(d.Path, "clientInfo") && strings.HasSuffix(d.Path, ".name") {
		return d.Gateway == "gridctl-gateway" && d.Direct != d.Gateway
	}
	if strings.Contains(d.Path, "clientInfo") && strings.HasSuffix(d.Path, ".version") {
		return d.Gateway == "1.0.0" && d.Direct != d.Gateway
	}
	if strings.HasSuffix(d.Path, "traceparent") || strings.HasSuffix(d.Path, "tracestate") {
		return !d.DirectPresent
	}
	return false
}

func claimsR15(d difference, c caseContext) bool {
	if c.Method != "tools/call" {
		return false
	}
	if d.Path != "arguments" && !strings.HasSuffix(d.Path, ".arguments") {
		return false
	}
	if d.DirectPresent || !d.GatewayPresent {
		return false
	}
	obj, ok := d.Gateway.(map[string]any)
	return ok && len(obj) == 0
}

func claimsG01(d difference, _ caseContext) bool {
	if !strings.HasPrefix(d.Path, "result.") || !d.DirectPresent || d.GatewayPresent {
		return false
	}
	rest := strings.TrimPrefix(d.Path, "result.")
	if strings.ContainsAny(rest, ".[") {
		return false
	}
	switch rest {
	case "content", "isError", "structuredContent", "_meta", "resultType", "inputRequests", "requestState":
		return false
	}
	return true
}

func claimsG02(d difference, c caseContext) bool {
	if !c.feature("tasks") {
		return false
	}
	directResult, _ := objectField(c.DirectRoot, "result").(map[string]any)
	directType, _ := directResult["resultType"].(string)
	_, directHasTaskID := directResult["taskId"]
	if d.Path == "result.resultType" && d.Direct == "task" && d.Gateway == "complete" {
		return true
	}
	if strings.HasPrefix(d.Path, "result.") && !strings.Contains(d.Path, "[") {
		rest := strings.TrimPrefix(d.Path, "result.")
		switch rest {
		case "taskId", "status", "createdAt", "lastUpdatedAt", "ttlMs", "pollIntervalMs":
			return d.DirectPresent && !d.GatewayPresent && directType == "task"
		}
		if rest == "content" && !d.DirectPresent && d.GatewayPresent {
			return directHasTaskID
		}
	}
	if strings.Contains(d.Path, "io.modelcontextprotocol/tasks") && d.DirectPresent && !d.GatewayPresent {
		return true
	}
	if (d.Path == "extensions" || strings.HasSuffix(d.Path, ".extensions")) && d.DirectPresent && !d.GatewayPresent {
		obj, ok := d.Direct.(map[string]any)
		if !ok || len(obj) != 1 {
			return false
		}
		_, only := obj["io.modelcontextprotocol/tasks"]
		return only
	}
	return false
}

func claimsG03(d difference, c caseContext) bool {
	if c.Method != "tools/call" || !d.DirectPresent || d.GatewayPresent {
		return false
	}
	if segmentContains(d.Segments, "io.modelcontextprotocol/clientCapabilities") {
		return false
	}
	// The whole params _meta is a client-key loss only when it holds no
	// protocol key. A dropped protocol key belongs to R14, not here.
	if len(d.Segments) == 1 && d.Segments[0] == "_meta" {
		return !metaHasProtocolKey(d.Direct)
	}
	if len(d.Segments) != 2 || d.Segments[0] != "_meta" {
		return false
	}
	key := d.Segments[1]
	if strings.HasPrefix(key, "io.modelcontextprotocol/") || key == "traceparent" || key == "tracestate" || key == "baggage" {
		return false
	}
	return true
}

func metaHasProtocolKey(v any) bool {
	obj, ok := v.(map[string]any)
	if !ok {
		return false
	}
	for key := range obj {
		if strings.HasPrefix(key, "io.modelcontextprotocol/") {
			return true
		}
	}
	return false
}

func claimsG04(d difference, _ caseContext) bool {
	if !strings.Contains(d.Path, "arguments") {
		return false
	}
	return roundedLargeInteger(d)
}

func roundedLargeInteger(d difference) bool {
	direct, ok1 := d.Direct.(json.Number)
	gateway, ok2 := d.Gateway.(json.Number)
	if !ok1 || !ok2 || direct.String() == gateway.String() {
		return false
	}
	n, err := direct.Int64()
	if err != nil {
		return false
	}
	const safe = int64(1) << 53
	if n <= safe && n >= -safe {
		return false
	}
	got, err := gateway.Float64()
	if err != nil {
		return false
	}
	return got == float64(n)
}

func claimsG06(d difference, _ caseContext) bool {
	if !strings.Contains(d.Path, "result._meta") {
		return false
	}
	return roundedLargeInteger(d)
}

func claimsG05(d difference, c caseContext) bool {
	if c.Method != "tools/call" {
		return false
	}
	if d.Path == "error" && d.DirectPresent && !d.GatewayPresent {
		obj, ok := d.Direct.(map[string]any)
		if !ok || obj["data"] == nil || obj["message"] == nil || obj["code"] == nil {
			return false
		}
		return true
	}
	if d.Path == "result" && !d.DirectPresent && d.GatewayPresent {
		return strings.HasPrefix(contentText(objectField(d.Gateway, "content")), "Error calling tool:")
	}
	return false
}

func versionListIs(v any, want []string) bool {
	arr, ok := v.([]any)
	if !ok || len(arr) != len(want) {
		return false
	}
	for i, item := range arr {
		s, _ := item.(string)
		if s != want[i] {
			return false
		}
	}
	return true
}

func isProtocolVersion(v string) bool {
	for _, supported := range mcp.SupportedProtocolVersions {
		if v == supported {
			return true
		}
	}
	return false
}

func truncateForTest(text string) (string, bool) {
	return format.TruncateResult(text, diffServerLimit)
}
