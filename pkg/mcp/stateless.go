package mcp

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"

	"github.com/gridctl/gridctl/pkg/jsonrpc"
)

// Upstream stateless edge (2026-07-28): the sibling branch to the
// handshake/session paths in handlePost. Classification rule: modern
// per-request _meta selects this path; an initialize method selects the
// handshake path; anything else falls through to session lookup. The
// stateless path bypasses both session maps entirely and populates the
// same context keys (client ID, access ID, group) the session path
// populates, so everything inboard of the edge stays era-free.
//
// Group binding on this path is endpoint-derived by definition: with no
// session to freeze a group onto, the group is whatever the request
// context carries from the /groups/{name}/mcp route wrapper, and a
// request to the default /mcp endpoint is full-surface.

// skillResourceTTLMs is the cache lifetime stamped on the gateway-owned
// skill surfaces (prompts/list, resources/list, resources/templates/list,
// and resources/read): short enough to track registry edits (the disk
// watcher refreshes content underneath cached readers), long enough to
// be worth caching at all.
const skillResourceTTLMs int64 = 60_000

// attachSkillCacheMeta stamps the required stateless result fields for
// gateway-owned skill surfaces. Unlike attachListCacheMeta, this is
// deliberately not the downstream fleet's aggregate: skills are served
// from the local registry, so one legacy tool server must not pin the
// skill list or its content to uncacheable.
func attachSkillCacheMeta(fields *StatelessResultFields) {
	fields.ResultType = ResultTypeComplete
	ttl := skillResourceTTLMs
	fields.TTLMs = &ttl
	fields.CacheScope = CacheScopePrivate
}

// aggregateRawListCacheMeta folds registry skill metadata with the
// downstream lists that actually contributed entries. Handshake-era pages
// and pages that omitted ttlMs pin the aggregate to 0. cacheScope is
// public only when every contributor is public and nothing about the
// caller shaped the result (scoped is false). An empty contributor set
// matches attachSkillCacheMeta so a tool-only fleet stays byte-compatible
// with the registry-owned lists. scoped does not change ttlMs.
func aggregateRawListCacheMeta(scoped, registryContributed bool, pages []RawListPage) StatelessResultFields {
	if len(pages) == 0 {
		var fields StatelessResultFields
		attachSkillCacheMeta(&fields)
		return fields
	}
	allPublic := true
	var ttl int64
	haveTTL := false
	pinZero := false
	if registryContributed {
		allPublic = false
		ttl = skillResourceTTLMs
		haveTTL = true
	}
	for _, page := range pages {
		if page.TTLMs == nil {
			pinZero = true
		} else if !haveTTL || *page.TTLMs < ttl {
			ttl = *page.TTLMs
			haveTTL = true
		}
		if page.CacheScope != CacheScopePublic {
			allPublic = false
		}
	}
	if pinZero || !haveTTL {
		ttl = 0
	}
	scope := CacheScopePrivate
	if allPublic && !scoped {
		scope = CacheScopePublic
	}
	return StatelessResultFields{
		ResultType: ResultTypeComplete,
		TTLMs:      &ttl,
		CacheScope: scope,
	}
}

// mcpParamHeadersKey carries unrecognized Mcp-Param-* headers from the
// upstream request so the downstream HTTP leg can forward them
// untouched, per the transport spec's intermediary rules.
type mcpParamHeadersKey struct{}

func withMcpParamHeaders(ctx context.Context, headers map[string]string) context.Context {
	if len(headers) == 0 {
		return ctx
	}
	return context.WithValue(ctx, mcpParamHeadersKey{}, headers)
}

func mcpParamHeadersFromContext(ctx context.Context) map[string]string {
	v, _ := ctx.Value(mcpParamHeadersKey{}).(map[string]string)
	return v
}

// mrtrRelay carries MRTR retry fields from the stateless edge to the
// downstream chokepoint: the origin server's exact requestState bytes
// (already unwrapped from the gridctl envelope), the client's
// inputResponses, and the envelope's recorded server for the routing
// cross-check.
type mrtrRelay struct {
	ExpectedServer string
	RequestState   string
	InputResponses json.RawMessage
	AttemptID      string
}

type mrtrRelayKey struct{}

func withMRTRRelay(ctx context.Context, relay *mrtrRelay) context.Context {
	if relay == nil {
		return ctx
	}
	return context.WithValue(ctx, mrtrRelayKey{}, relay)
}

func mrtrRelayFromContext(ctx context.Context) *mrtrRelay {
	v, _ := ctx.Value(mrtrRelayKey{}).(*mrtrRelay)
	return v
}

// stripMRTRRelay removes any relay from the context by shadowing it
// with a nil entry.
func stripMRTRRelay(ctx context.Context) context.Context {
	if mrtrRelayFromContext(ctx) == nil {
		return ctx
	}
	return context.WithValue(ctx, mrtrRelayKey{}, (*mrtrRelay)(nil))
}

// codeModeInnerKey marks a context whose tool calls run inside the
// code-mode sandbox. The sandbox reads decoded results and cannot poll a
// task, so those calls never negotiate Tasks.
type codeModeInnerKey struct{}

func withCodeModeInner(ctx context.Context) context.Context {
	return context.WithValue(ctx, codeModeInnerKey{}, true)
}

func codeModeInnerFromContext(ctx context.Context) bool {
	v, _ := ctx.Value(codeModeInnerKey{}).(bool)
	return v
}

// tasksCarriageKey holds the name of the one server a request may carry
// the upstream Tasks declaration to. An empty name grants nothing and
// shadows any grant an outer context held.
type tasksCarriageKey struct{}

func tasksCarriageFromContext(ctx context.Context) string {
	v, _ := ctx.Value(tasksCarriageKey{}).(string)
	return v
}

// withTasksCarriage returns ctx with a Tasks carriage decision for the
// named target server. Carriage is granted only when the call is not a
// code-mode inner call, the caller's single visible Tasks-declaring
// server (the taskCapableClient rule) is server, and that server has one
// replica. Callers invoke it once the target is known and before the
// downstream request is stamped, so declaration, routing, and carriage
// agree and the target is never reported as stripped for this caller.
//
// The decision never picks a replica. Requests whose caller did not
// declare Tasks, or whose target is not a single-replica Tasks server,
// return before the fleet is walked.
func (g *Gateway) withTasksCarriage(ctx context.Context, server string) context.Context {
	granted := ""
	if server != "" && callerMayCarryTasks(ctx) && g.tasksCarriageCandidate(server) &&
		g.tasksCarriageServer(ctx) == server {
		granted = server
	}
	return withTasksGrant(ctx, granted)
}

// withTasksGrant records granted (possibly empty) as the carriage
// decision, shadowing an inherited grant.
func withTasksGrant(ctx context.Context, granted string) context.Context {
	if granted == "" && tasksCarriageFromContext(ctx) == "" {
		return ctx
	}
	return context.WithValue(ctx, tasksCarriageKey{}, granted)
}

// callerMayCarryTasks reports whether the caller declared Tasks outside
// a code-mode inner call. Without that there is nothing to carry.
func callerMayCarryTasks(ctx context.Context) bool {
	return !codeModeInnerFromContext(ctx) && upstreamDeclaresTasks(upstreamClientCapabilitiesFromContext(ctx))
}

// tasksCarriageCandidate reports whether server could hold the grant:
// a single-replica, stateless server that declares Tasks.
func (g *Gateway) tasksCarriageCandidate(server string) bool {
	set := g.router.GetReplicaSet(server)
	if set == nil || set.Size() != 1 {
		return false
	}
	return declaresTasksExtension(set.peekClient())
}

// tasksCarriageServer returns the server this caller's Tasks declaration
// may be carried to, or "" when there is none. Callers that stamp several
// targets for one request resolve it once.
func (g *Gateway) tasksCarriageServer(ctx context.Context) string {
	if !callerMayCarryTasks(ctx) {
		return ""
	}
	name, err := g.taskCapableClientName(ctx)
	if err != nil || !g.singleReplica(name) {
		return ""
	}
	return name
}

// tasksNegotiated reports whether a call to server negotiated Tasks:
// carriage was granted for that server and the caller declared the
// extension.
func (g *Gateway) tasksNegotiated(ctx context.Context, server string) bool {
	if server == "" || tasksCarriageFromContext(ctx) != server {
		return false
	}
	return upstreamDeclaresTasks(upstreamClientCapabilitiesFromContext(ctx))
}

// upstreamDeclaresTasks reports whether a clientCapabilities object
// declares the Tasks extension. Duplicate keys resolve to the last
// value, as the capability filter resolves them.
func upstreamDeclaresTasks(caps json.RawMessage) bool {
	obj, ok := jsonObject(caps)
	if !ok {
		return false
	}
	ext, ok := jsonObject(obj["extensions"])
	if !ok {
		return false
	}
	_, declared := ext[TasksExtensionID]
	return declared
}

// singleReplica reports whether server's replica set has exactly one
// replica now. A task created on one replica cannot be polled through
// another: tools/call picks its replica per call and the task methods
// pick their own, so carriage and declaration require one replica.
func (g *Gateway) singleReplica(server string) bool {
	set := g.router.GetReplicaSet(server)
	return set != nil && set.Size() == 1
}

// writeStatelessResponse writes a JSON-RPC response with the given HTTP
// status. The stateless era, unlike the handshake era, uses HTTP status
// codes to distinguish rejection classes (400 validation, 404 unknown
// method), always with a JSON-RPC body.
func writeStatelessResponse(w http.ResponseWriter, status int, resp jsonrpc.Response) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(resp)
}

// handleStateless serves one stateless-era request. Validation order is
// spec-driven: _meta completeness first (-32602 Invalid params, so a
// missing-field rejection is never misread as a version problem), then
// the header mirror (-32020 HeaderMismatch: a header/_meta version
// disagreement wins even when one side is also unsupported), then
// supported-set membership (-32022), all at HTTP 400. server/discover
// is not exempt: a modern prober always stamps full _meta (gridctl's
// own downstream probe does), so leniency here would only mask
// non-compliant callers.
func (s *StreamableHTTPServer) handleStateless(w http.ResponseWriter, r *http.Request, req *jsonrpc.Request, meta RequestMeta) {
	if missing := missingMetaField(meta); missing != "" {
		writeStatelessResponse(w, http.StatusBadRequest, jsonrpc.NewErrorResponse(
			req.ID, jsonrpc.InvalidParams, "missing required "+missing))
		return
	}
	if msg := validateStatelessHeaders(r, req, meta); msg != "" {
		writeStatelessResponse(w, http.StatusBadRequest, jsonrpc.NewErrorResponse(req.ID, ErrCodeHeaderMismatch, msg))
		return
	}
	if EraOfVersion(meta.ProtocolVersion) != EraStateless || !IsSupportedProtocolVersion(meta.ProtocolVersion) {
		writeStatelessResponse(w, http.StatusBadRequest, jsonrpc.NewErrorResponseWithData(
			req.ID, ErrCodeUnsupportedProtocolVersion, "Unsupported protocol version",
			UnsupportedVersionErrorData{Supported: SupportedProtocolVersions, Requested: meta.ProtocolVersion}))
		return
	}
	if discovery := discoveryFromRequest(r); discoveryValueRejected(discovery) {
		writeStatelessResponse(w, http.StatusBadRequest, jsonrpc.NewErrorResponse(
			req.ID, jsonrpc.InvalidParams, unsupportedDiscoveryMessage(discovery)))
		return
	}

	// Per-request identity, feeding the same context keys the session
	// path populates so access scoping, call gates, telemetry, cost
	// attribution, and tracing behave identically on both paths. The
	// explicit ?client= / X-Gridctl-Client-Id identifier wins, then the
	// normalized _meta clientInfo name.
	ctx := r.Context()
	clientID := NormalizeClientID(meta.ClientInfo.Name)
	principal := PrincipalFromContext(r.Context())
	var accessID string
	if principal != "" {
		accessID = principal
		if declared := NormalizeClientID(declaredClientAccessID(r)); declared != "" {
			clientID = declared
		}
	} else {
		accessID = NormalizeClientID(declaredClientAccessID(r))
		if accessID == "" {
			accessID = clientID
		}
	}
	ctx = WithClientID(ctx, clientID)
	ctx = WithClientAccessID(ctx, accessID)
	ctx = withDiscovery(ctx, discoveryFromRequest(r))
	if principal != "" {
		ctx = WithPrincipal(ctx, principal)
	}
	ctx = withMcpParamHeaders(ctx, collectMcpParamHeaders(r))
	// Relay the client's declared capabilities to the downstream leg so
	// modern servers know which input requests the far end can fulfill.
	ctx = withUpstreamClientCapabilities(ctx, meta.ClientCapabilities)
	ctx = WithUpstreamProtocolVersion(ctx, meta.ProtocolVersion)
	if req.Method == "tools/call" {
		ctx = parentContextFromRequest(ctx, req.Params, r.Header)
	}

	// Notifications are acknowledged with 202 and no body. The core
	// protocol defines no client-to-server notifications over this
	// transport, so acceptance is the only defined behavior.
	if req.ID == nil {
		w.WriteHeader(http.StatusAccepted)
		return
	}

	switch req.Method {
	case "server/discover":
		result := s.gateway.HandleServerDiscover(ctx)
		writeStatelessResponse(w, http.StatusOK, jsonrpc.NewSuccessResponse(req.ID, result))
	case "tools/list":
		result, err := s.gateway.HandleToolsList(ctx)
		if err != nil {
			writeStatelessResponse(w, http.StatusOK, jsonrpc.NewErrorResponse(req.ID, jsonrpc.InternalError, err.Error()))
			return
		}
		s.gateway.attachListCacheMeta(ctx, &result.StatelessResultFields)
		writeStatelessResponse(w, http.StatusOK, jsonrpc.NewSuccessResponse(req.ID, result))
	case "tools/call":
		s.handleStatelessToolsCall(ctx, w, req, meta)
	case "skills/list", "skills/get", "resources/directory/read":
		response := s.handleSkillsRequest(ctx, req, false)
		status := http.StatusOK
		if response.Error != nil && response.Error.Code == jsonrpc.MethodNotFound {
			status = http.StatusNotFound
		}
		writeStatelessResponse(w, status, response)
	case "prompts/list":
		result, err := s.gateway.HandlePromptsList(ctx)
		if err != nil {
			writeStatelessResponse(w, http.StatusOK, jsonrpc.NewErrorResponse(req.ID, jsonrpc.InternalError, err.Error()))
			return
		}
		writeStatelessResponse(w, http.StatusOK, jsonrpc.NewSuccessResponse(req.ID, result))
	case "prompts/get":
		if req.Params == nil {
			writeStatelessResponse(w, http.StatusOK, jsonrpc.NewErrorResponse(req.ID, jsonrpc.InvalidParams, "params required for prompts/get"))
			return
		}
		var params PromptsGetParams
		if err := json.Unmarshal(req.Params, &params); err != nil {
			writeStatelessResponse(w, http.StatusOK, jsonrpc.NewErrorResponse(req.ID, jsonrpc.InvalidParams, "Invalid prompts/get params"))
			return
		}
		outcome, err := s.gateway.relayPromptsGet(ctx, params, req.Params)
		if err != nil {
			writeStatelessRelayError(w, req, err)
			return
		}
		if outcome.inputRequired {
			if missing := missingInputCapability(outcome.inputRequests, meta.ClientCapabilities); missing != "" {
				writeStatelessMissingInputCapability(w, req, "prompt", missing)
				return
			}
		}
		writeStatelessResponse(w, http.StatusOK, jsonrpc.NewSuccessResponse(req.ID, statelessRelayRaw(outcome)))
	case "resources/list":
		result, err := s.gateway.HandleResourcesList(ctx)
		if err != nil {
			writeStatelessResponse(w, http.StatusOK, jsonrpc.NewErrorResponse(req.ID, jsonrpc.InternalError, err.Error()))
			return
		}
		writeStatelessResponse(w, http.StatusOK, jsonrpc.NewSuccessResponse(req.ID, result))
	case "resources/templates/list":
		result := s.gateway.HandleResourceTemplatesList(ctx)
		writeStatelessResponse(w, http.StatusOK, jsonrpc.NewSuccessResponse(req.ID, result))
	case "resources/read":
		if req.Params == nil {
			writeStatelessResponse(w, http.StatusOK, jsonrpc.NewErrorResponse(req.ID, jsonrpc.InvalidParams, "params required for resources/read"))
			return
		}
		var params ResourcesReadParams
		if err := json.Unmarshal(req.Params, &params); err != nil {
			writeStatelessResponse(w, http.StatusOK, jsonrpc.NewErrorResponse(req.ID, jsonrpc.InvalidParams, "Invalid resources/read params"))
			return
		}
		outcome, err := s.gateway.relayResourcesRead(ctx, params, req.Params)
		if err != nil {
			writeStatelessResourceError(w, req, params.URI, err)
			return
		}
		if outcome.inputRequired {
			if missing := missingInputCapability(outcome.inputRequests, meta.ClientCapabilities); missing != "" {
				writeStatelessMissingInputCapability(w, req, "resource", missing)
				return
			}
		}
		writeStatelessResponse(w, http.StatusOK, jsonrpc.NewSuccessResponse(req.ID, statelessRelayRaw(outcome)))
	case "tasks/get", "tasks/update", "tasks/cancel":
		s.handleStatelessTask(ctx, w, req)
	case MethodSubscriptionsListen:
		s.handleStatelessListen(ctx, w, r, req)
	default:
		// Removed handshake-era methods (ping, logging/setLevel,
		// initialize, notifications/*) and anything else unknown get
		// the modern unknown-method shape: HTTP 404 with -32601, which
		// distinguishes a modern server from a legacy endpoint that
		// does not host /mcp at all.
		writeStatelessResponse(w, http.StatusNotFound, jsonrpc.NewErrorResponse(req.ID, jsonrpc.MethodNotFound, fmt.Sprintf("Unknown method: %s", req.Method)))
	}
}

// missingMetaField names the first missing required piece of the
// per-request _meta envelope, or "" when it is complete. clientInfo is
// deliberately not required (a SHOULD since spec PR #3002).
func missingMetaField(meta RequestMeta) string {
	switch {
	case !meta.HasMeta:
		return "_meta"
	case !meta.HasProtocolVersion:
		return "_meta field " + metaKeyProtocolVersion
	case len(meta.ClientCapabilities) == 0:
		return "_meta field " + metaKeyClientCapabilities
	}
	return ""
}

// validateStatelessHeaders enforces the request-metadata header mirror:
// MCP-Protocol-Version must match _meta, Mcp-Method must match the
// body method, and Mcp-Name must match params.name, params.uri, or
// params.taskId for the methods that require it. Returns a rejection
// message, or "" when the headers validate.
func validateStatelessHeaders(r *http.Request, req *jsonrpc.Request, meta RequestMeta) string {
	headerVersion := r.Header.Get("MCP-Protocol-Version")
	if headerVersion == "" {
		return "missing required MCP-Protocol-Version header"
	}
	if headerVersion != meta.ProtocolVersion {
		return fmt.Sprintf("Header mismatch: MCP-Protocol-Version header value %q does not match _meta value %q", headerVersion, meta.ProtocolVersion)
	}
	headerMethod := r.Header.Get(headerMcpMethod)
	if headerMethod == "" {
		return "missing required Mcp-Method header"
	}
	if headerMethod != req.Method {
		return fmt.Sprintf("Header mismatch: Mcp-Method header value %q does not match body value %q", headerMethod, req.Method)
	}
	bodyName := mcpNameForRequest(req.Method, req.Params)
	if bodyName == "" {
		return ""
	}
	rawName := r.Header.Get(headerMcpName)
	if rawName == "" {
		return "missing required Mcp-Name header"
	}
	headerName, ok := decodeHeaderValue(rawName)
	if !ok {
		return "malformed Mcp-Name header encoding"
	}
	if headerName != bodyName {
		return fmt.Sprintf("Header mismatch: Mcp-Name header value %q does not match body value %q", headerName, bodyName)
	}
	return ""
}

// collectMcpParamHeaders gathers Mcp-Param-* headers for opaque
// forwarding. gridctl recognizes none of them (recognition would
// require x-mcp-header schema interpretation), so per the transport
// spec they are forwarded untouched and otherwise ignored.
func collectMcpParamHeaders(r *http.Request) map[string]string {
	var params map[string]string
	for name, values := range r.Header {
		if strings.HasPrefix(strings.ToLower(name), "mcp-param-") && len(values) > 0 {
			if params == nil {
				params = make(map[string]string)
			}
			params[name] = values[0]
		}
	}
	return params
}

// handleStatelessToolsCall serves tools/call on the stateless path,
// including the MRTR relay legs.
func (s *StreamableHTTPServer) handleStatelessToolsCall(ctx context.Context, w http.ResponseWriter, req *jsonrpc.Request, meta RequestMeta) {
	var params ToolCallParams
	if err := decodeUpstreamToolCall(req.Params, &params); err != nil {
		writeStatelessResponse(w, http.StatusOK, jsonrpc.NewErrorResponse(req.ID, jsonrpc.InvalidParams, "Invalid tools/call params"))
		return
	}

	// MRTR retry: recover the origin server's exact requestState bytes
	// from the gridctl envelope. A value gridctl did not mint cannot be
	// routed and is rejected rather than guessed at.
	if params.RequestState != "" {
		server, originState, attemptID, ok := unwrapRequestStateFull(params.RequestState)
		if !ok {
			writeStatelessResponse(w, http.StatusOK, jsonrpc.NewErrorResponse(req.ID, jsonrpc.InvalidParams, "requestState was not issued by this gateway"))
			return
		}
		ctx = withMRTRRelay(ctx, &mrtrRelay{
			ExpectedServer: server,
			RequestState:   originState,
			InputResponses: params.InputResponses,
			AttemptID:      attemptID,
		})
		params.RequestState = ""
		params.InputResponses = nil
	} else if len(params.InputResponses) > 0 {
		ctx = withMRTRRelay(ctx, &mrtrRelay{InputResponses: params.InputResponses})
	}

	result, err := s.gateway.HandleToolsCall(ctx, params)
	if err != nil {
		writeStatelessResponse(w, http.StatusOK, jsonrpc.NewErrorResponse(req.ID, jsonrpc.InternalError, err.Error()))
		return
	}
	if result.unknownTool {
		// The modern spec shapes an unknown tool as a protocol error,
		// not an executed-with-error result.
		writeStatelessResponse(w, http.StatusOK, jsonrpc.NewErrorResponse(
			req.ID, jsonrpc.InvalidParams, fmt.Sprintf("Unknown tool: %s", params.Name)))
		return
	}

	if result.ResultType == ResultTypeInputRequired {
		// Servers MUST NOT send input requests the client has not
		// declared capabilities for; gridctl enforces that on behalf of
		// origin servers it relays for.
		if missing := missingInputCapability(result.InputRequests, meta.ClientCapabilities); missing != "" {
			writeStatelessResponse(w, http.StatusBadRequest, jsonrpc.NewErrorResponse(
				req.ID, ErrCodeMissingRequiredClientCapability,
				fmt.Sprintf("tool requires the %q client capability, which the request did not declare", missing)))
			return
		}
	}
	// A legacy downstream's result has no resultType; the wire function
	// synthesizes the required field as a key-level merge, so the decoded
	// view is never the source of the response. Any other resultType
	// passed the same gates, bound, observation, and run classification
	// as complete and is relayed as the server sent it.
	wire, err := statelessToolResultWire(result)
	if err != nil {
		writeStatelessResponse(w, http.StatusOK, jsonrpc.NewErrorResponse(req.ID, jsonrpc.InternalError, err.Error()))
		return
	}
	writeStatelessResponse(w, http.StatusOK, jsonrpc.NewSuccessResponse(req.ID, wire))
}

// missingInputCapability shallow-inspects the method of each relayed
// input request (the only field gridctl reads; requestState opacity is
// untouched) and returns the alphabetically first capability the
// client did not declare, or "". Sorted so the reported capability is
// deterministic across identical requests.
func missingInputCapability(inputRequests, clientCapabilities json.RawMessage) string {
	if len(inputRequests) == 0 {
		return ""
	}
	var requests map[string]struct {
		Method string `json:"method"`
	}
	if err := json.Unmarshal(inputRequests, &requests); err != nil {
		return ""
	}
	var declared map[string]json.RawMessage
	_ = json.Unmarshal(clientCapabilities, &declared)
	missing := ""
	for _, r := range requests {
		var capability string
		switch r.Method {
		case "elicitation/create":
			capability = "elicitation"
		case "sampling/createMessage":
			capability = "sampling"
		case "roots/list":
			capability = "roots"
		default:
			continue
		}
		if _, ok := declared[capability]; !ok {
			if missing == "" || capability < missing {
				missing = capability
			}
		}
	}
	return missing
}

// handleStatelessTask proxies a tasks-extension method. gridctl does no
// task bookkeeping: the request is relayed verbatim to the one stateless
// downstream server visible to the caller that declares the tasks
// extension, with the caller's Tasks declaration carried when that
// server has one replica. A multi-replica server receives the request
// without the declaration and answers as the extension requires. A
// caller who cannot see that server gets the same error as a gateway
// with no declaring server, and nothing is sent downstream. With several
// visible declaring servers a bare task handle is not routable without
// gateway-side state, which the extension proxy deliberately does not
// keep, so that configuration is rejected. The result is not truncated,
// converted, metered, or recorded as a run.
func (s *StreamableHTTPServer) handleStatelessTask(ctx context.Context, w http.ResponseWriter, req *jsonrpc.Request) {
	name, client, err := s.gateway.taskCapableClient(ctx)
	if err != nil {
		writeStatelessResponse(w, http.StatusOK, jsonrpc.NewErrorResponse(req.ID, jsonrpc.InvalidParams, err.Error()))
		return
	}
	// Resolution inspects the fleet without picking; the dispatch itself
	// takes one pick, as every other relayed request does.
	if replica, perr := s.gateway.router.PickServer(name); perr == nil {
		if picked, ok := replica.Client().(rawRelayer); ok {
			client = picked
		}
	}
	ctx = s.gateway.withTasksCarriage(ctx, name)
	result, err := client.RelayRaw(ctx, req.Method, req.Params)
	if err != nil {
		if rpcErr := rpcErrorFrom(err); rpcErr != nil {
			writeStatelessResponse(w, http.StatusOK, jsonrpc.Response{
				JSONRPC: "2.0", ID: req.ID,
				Error: &jsonrpc.Error{Code: rpcErr.Code, Message: rpcErr.Message, Data: rpcErr.Data},
			})
			return
		}
		writeStatelessResponse(w, http.StatusOK, jsonrpc.NewErrorResponse(req.ID, jsonrpc.InternalError, err.Error()))
		return
	}
	writeStatelessResponse(w, http.StatusOK, jsonrpc.Response{JSONRPC: "2.0", ID: req.ID, Result: result})
}

// HandleServerDiscover builds the gateway's server/discover response.
// The identity and capability shape mirrors HandleInitialize (including
// the group-suffixed name), with the stateless-era additions: supported
// versions, extension declarations, and cache metadata aggregated from
// the downstream fleet.
func (g *Gateway) HandleServerDiscover(ctx context.Context) *DiscoverResult {
	caps := g.advertisedCapabilities(EraStateless)
	// Tasks is declared per caller, under the same rule as routing and
	// carriage: exactly one visible declaring server, with one replica.
	if name, _, err := g.taskCapableClient(ctx); err == nil && g.singleReplica(name) {
		if caps.Extensions == nil {
			caps.Extensions = make(map[string]json.RawMessage, 1)
		}
		caps.Extensions[TasksExtensionID] = json.RawMessage(`{}`)
	}

	info := g.ServerInfo()
	if group := GroupFromContext(ctx); group != "" {
		info.Name = info.Name + "/" + group
	}
	info.Title = info.Name

	ttl, scope := g.aggregateListCacheMeta(ctx)
	return &DiscoverResult{
		ResultType:        ResultTypeComplete,
		SupportedVersions: SupportedProtocolVersions,
		Capabilities:      caps,
		Instructions:      g.buildInstructions(g.effectiveDiscovery(discoveryFromContext(ctx))),
		TTLMs:             ttl,
		CacheScope:        scope,
		Meta: map[string]any{
			metaKeyServerInfo: info,
		},
	}
}

// listCacheMetaSource is the duck-typed slice of a downstream client
// the cache aggregation reads. RPCClient satisfies it; OpenAPIClient
// satisfies it too but always reports a nil TTL (unknowable), which is
// exactly right for an adapter with no MCP wire protocol.
type listCacheMetaSource interface {
	Era() ProtocolEra
	ListCacheMeta() (*int64, string)
}

// listScopedToCaller reports whether this request's group, or a configured
// client access policy, shaped who can see the list. A configured policy
// forces private for every caller, including one the policy does not
// narrow, so a public stamp cannot carry the unscoped list across callers.
func (g *Gateway) listScopedToCaller(ctx context.Context) bool {
	return GroupFromContext(ctx) != "" || g.clientAccessPolicy() != nil
}

// toolListComposed reports whether the gateway authored the tool list, or
// a per-request discovery override is present. The override is checked on
// its own so a full override on a deferred stack still counts.
func (g *Gateway) toolListComposed(ctx context.Context) bool {
	return g.codeModeOn() || discoveryFromContext(ctx) != "" || g.effectiveDiscovery("") == DiscoveryDeferred
}

// aggregateListCacheMeta folds the fleet's cache metadata into the
// gateway's own: ttlMs is the minimum across servers and 0 when any
// server is legacy or unknowable. cacheScope is public only when every
// server declares public and nothing about the caller or the gateway's
// composition shaped the result. An empty fleet is 0/private: nothing
// may be cached on the say-so of nobody. Caller and composition checks
// do not change ttlMs.
func (g *Gateway) aggregateListCacheMeta(ctx context.Context) (int64, string) {
	clients := g.router.Clients()
	ttl := int64(0)
	scope := CacheScopePrivate
	if len(clients) == 0 {
		return 0, CacheScopePrivate
	}
	allPublic := true
	first := true
	for _, c := range clients {
		src, ok := c.(listCacheMetaSource)
		if !ok || src.Era() != EraStateless {
			return 0, CacheScopePrivate
		}
		srvTTL, srvScope := src.ListCacheMeta()
		if srvTTL == nil {
			return 0, CacheScopePrivate
		}
		if first || *srvTTL < ttl {
			ttl = *srvTTL
		}
		first = false
		if srvScope != CacheScopePublic {
			allPublic = false
		}
	}
	if allPublic && !g.listScopedToCaller(ctx) && !g.toolListComposed(ctx) {
		scope = CacheScopePublic
	}
	return ttl, scope
}

// attachListCacheMeta stamps the required stateless result fields onto
// a list-shaped result: resultType complete plus the aggregated cache
// metadata. Callers pass the derived request context so a discovery
// override is visible.
func (g *Gateway) attachListCacheMeta(ctx context.Context, fields *StatelessResultFields) {
	ttl, scope := g.aggregateListCacheMeta(ctx)
	fields.ResultType = ResultTypeComplete
	fields.TTLMs = &ttl
	fields.CacheScope = scope
}

// advertisedCapabilities is the single source for what the gateway
// declares to upstream clients. A list-changed capability is advertised
// only on a generation that emits it. Both generations emit
// notifications/tools/list_changed (the handshake GET stream, and
// subscriptions/listen on the stateless generation). Prompt and resource
// listChanged are advertised only on the stateless generation, and only
// when those capabilities are advertised at all, because only that
// generation emits the matching notifications. resources.subscribe stays
// false on both eras.
func (g *Gateway) advertisedCapabilities(era ProtocolEra) Capabilities {
	caps := Capabilities{
		Tools: &ToolsCapability{ListChanged: true},
	}
	if g.promptProvider() != nil || g.downstreamDeclares(wantsPrompts) {
		caps.Prompts = &PromptsCapability{ListChanged: era == EraStateless}
	}
	if g.promptProvider() != nil || g.downstreamDeclares(wantsResources) {
		caps.Resources = &ResourcesCapability{ListChanged: era == EraStateless}
	}
	if era == EraStateless && g.skillProvider() != nil {
		caps.Extensions = map[string]json.RawMessage{SkillsExtensionID: json.RawMessage(`{"directoryRead":true}`)}
	}
	return caps
}

func (g *Gateway) downstreamDeclares(want func(Capabilities) bool) bool {
	for _, set := range g.router.ReplicaSets() {
		for _, rep := range set.Replicas() {
			if declares(rep.Client(), want) {
				return true
			}
		}
	}
	return false
}

// rawRelayer is the optional client interface the tasks proxy needs: a
// verbatim JSON-RPC relay that preserves raw params and result bytes.
type rawRelayer interface {
	RelayRaw(ctx context.Context, method string, params json.RawMessage) (json.RawMessage, error)
}

// resolveTaskCapableServer finds the stateless-era servers declaring the
// tasks extension. visible, when non-nil, drops servers the caller cannot
// see before they are counted, so a hidden server neither routes nor
// changes which error the caller sees. A nil visible counts every
// declaring server. The proxy is only routable when exactly one counted
// server exists: task handles are opaque, so with several declaring
// servers a bare handle cannot be routed without gateway-side task state,
// which gridctl deliberately does not keep. name and relay are set only
// when that server implements rawRelayer; a declaring server that cannot
// relay still counts, and a count of one with no relay is the no-server
// error.
//
// Each set is inspected without a Pick, so resolution never advances a
// round-robin cursor; the relay returned is the set's first pickable
// replica, and a multi-replica server never receives carriage.
func (g *Gateway) resolveTaskCapableServer(visible func(server string) bool) (name string, relay rawRelayer, count int) {
	for _, set := range g.router.ReplicaSets() {
		c := set.peekClient()
		if !declaresTasksExtension(c) {
			continue
		}
		if visible != nil && !visible(c.Name()) {
			continue
		}
		count++
		if r, ok := c.(rawRelayer); ok {
			name, relay = c.Name(), r
		}
	}
	return name, relay, count
}

// declaresTasksExtension reports whether c is a stateless-era client
// whose downstream server declares the Tasks extension.
func declaresTasksExtension(c AgentClient) bool {
	if c == nil {
		return false
	}
	src, ok := c.(interface {
		Era() ProtocolEra
		DownstreamCapabilities() Capabilities
	})
	if !ok || src.Era() != EraStateless {
		return false
	}
	_, declared := src.DownstreamCapabilities().Extensions[TasksExtensionID]
	return declared
}

// taskCapableClient resolves the single downstream client visible to the
// caller that the tasks proxy can relay to, and its server name.
func (g *Gateway) taskCapableClient(ctx context.Context) (string, rawRelayer, error) {
	name, relay, count := g.resolveTaskCapableServer(func(n string) bool {
		return g.serverVisible(ctx, n)
	})
	switch {
	case count > 1:
		return "", nil, fmt.Errorf("multiple servers declare the %s extension; task handles cannot be routed without gateway-side task state, which gridctl does not keep", TasksExtensionID)
	case count == 0 || relay == nil:
		return "", nil, fmt.Errorf("no connected server declares the %s extension", TasksExtensionID)
	}
	return name, relay, nil
}

// taskCapableClientName is taskCapableClient without the relay.
func (g *Gateway) taskCapableClientName(ctx context.Context) (string, error) {
	name, _, err := g.taskCapableClient(ctx)
	return name, err
}
