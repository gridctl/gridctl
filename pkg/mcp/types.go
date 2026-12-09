package mcp

import (
	"context"
	"encoding/json"
	"strings"
	"time"
)

// Transport represents the type of transport for an MCP connection.
type Transport string

const (
	TransportHTTP  Transport = "http"
	TransportStdio Transport = "stdio"
	TransportSSE   Transport = "sse"
)

//go:generate mockgen -destination=mock_agent_client_test.go -package=mcp . AgentClient

// AgentClient is the interface for communicating with MCP agents.
type AgentClient interface {
	Name() string
	Initialize(ctx context.Context) error
	RefreshTools(ctx context.Context) error
	Tools() []Tool
	CallTool(ctx context.Context, name string, arguments map[string]any) (*ToolCallResult, error)
	IsInitialized() bool
	ServerInfo() ServerInfo
}

// Pingable is an optional interface for AgentClients that support health checks.
// The health monitor uses type assertion to check if a client implements this.
type Pingable interface {
	Ping(ctx context.Context) error
}

// Reconnectable is an optional interface for AgentClients that support reconnection
// after connection failures (e.g., container restart, process crash).
// The health monitor uses type assertion to trigger reconnection on unhealthy clients.
type Reconnectable interface {
	Reconnect(ctx context.Context) error
}

// RunAttempt is one dispatch-bound recording session. Implementations must
// not perform I/O on these methods; Finish enqueues a sanitized record.
type RunAttempt interface {
	Context() context.Context
	SetOutcome(disposition, stage, reason string)
	SetResolved(server, tool string, replicaID int)
	SetDownstreamDuration(d time.Duration)
	SetTraceID(id string)
	SetLabels(client, access string)
	SetPreviousAttemptID(id string)
	Finish()
}

// RunSink starts metadata-only recording for a returning tools/call.
// A nil sink, or a nil Begin result, means recording is disabled.
type RunSink interface {
	Begin(ctx context.Context, requestedName string) RunAttempt
}

// ToolCaller allows calling tools across the gateway's aggregated servers.
// This interface decouples the registry from the gateway to avoid circular dependencies.
// The gateway implements this interface and passes it to components that need
// to call tools without holding a direct reference to the gateway or router.
type ToolCaller interface {
	CallTool(ctx context.Context, name string, arguments map[string]any) (*ToolCallResult, error)
}

// ToolCallObserver receives notifications after tool calls complete.
// Used by the metrics system to count tokens without coupling the gateway
// to the metrics package directly.
type ToolCallObserver interface {
	// ObserveToolCall is called after a tool call completes.
	// serverName is the MCP server that handled the call.
	// replicaID is the zero-indexed replica within that server's set, or -1
	// when the caller did not dispatch through a ReplicaSet.
	// arguments are the tool call arguments (input).
	// result is the tool call response (output). May be nil on error.
	ObserveToolCall(serverName string, replicaID int, arguments map[string]any, result *ToolCallResult)
}

// ToolCallObservation is the additive payload passed to ClientObserver. New
// optional fields land here over time so the ToolCallObserver interface
// stays stable.
type ToolCallObservation struct {
	// ServerName is the MCP server that handled the call.
	ServerName string
	// ReplicaID is the zero-indexed replica within ServerName's replica set,
	// or -1 when the caller did not dispatch through a ReplicaSet.
	ReplicaID int
	// ClientID is the normalized identifier of the originating MCP client
	// (e.g. "claude-code", "cursor"). Empty when no session attribution
	// was available — observers should treat that as anonymous.
	ClientID string
	// ToolName is the unprefixed tool name (no "<server>__" prefix).
	ToolName string
	// Arguments are the tool call arguments (input).
	Arguments map[string]any
	// Result is the tool call response (output). May be nil on error.
	Result *ToolCallResult
}

// ToolCallSummary is the synchronous return value of ObserveToolCallWithClient.
// The gateway uses these values to populate OTel GenAI semantic-convention
// span attributes without re-counting tokens. Cache-token fields are zero
// when the underlying tool result did not report cache usage.
type ToolCallSummary struct {
	InputTokens         int
	OutputTokens        int
	CacheReadTokens     int
	CacheCreationTokens int
}

// ClientObserver is the optional richer interface that observers implement to
// receive context-aware, client-attributed observations. Implementations are
// invoked synchronously by the gateway so they can read the active span
// from ctx and return precomputed values for span attribution. Observers
// that only implement the legacy ToolCallObserver continue to work via
// the asynchronous fan-out path.
type ClientObserver interface {
	// ObserveToolCallWithClient records a tool-call observation. The returned
	// summary carries the values the gateway needs to set OTel GenAI span
	// attributes on the call's child span.
	ObserveToolCallWithClient(ctx context.Context, obs ToolCallObservation) ToolCallSummary
}

// GateCall is the identity of one tool call as seen by a CallGate: enough to
// key policy decisions, nothing more. ServerName is parsed from the prefixed
// tool name and may be empty when the name is unparseable (gates that key on
// server scope simply will not match). ClientAccessID is the enforcement
// identity from the session (see clientAccessIDKey), the same key the
// per-client access policy and stack.yaml `clients:` block use.
type GateCall struct {
	PrefixedTool   string
	ServerName     string
	ClientAccessID string
	// ClientProfileKey is the resolved profile for an authenticated principal.
	// Empty means no configured profile matched. ClientAccessID stays raw.
	ClientProfileKey string
	// Annotations are the downstream server's own hints for this prefixed
	// name, as indexed at the last Router.RefreshTools. Nil when the tool
	// has no annotations or is not in the dispatch index. Group override
	// hints are not included. Hidden tools are rejected before gates, so
	// they are absent here.
	Annotations *ToolAnnotations
}

// GateDecision is a CallGate verdict. A denied call short-circuits dispatch
// with Message as an IsError tool result, so Message must be written for the
// model that reads it: state the limit, the current consumption, and whether
// retrying can ever help.
type GateDecision struct {
	Allow   bool
	Message string
	// Reason, when non-empty, overrides the run-record and CallOutcome
	// reason for a denial. Empty keeps the historical gate_denied reason
	// so existing gates are unchanged.
	Reason string
	// Rule identifies the denying rule for logs. It never includes
	// arguments. Empty for gates that do not name a rule.
	Rule string
}

// GateAllow is the affirmative decision.
func GateAllow() GateDecision { return GateDecision{Allow: true} }

// GateDeny denies the call with a model-readable message. Reason and Rule
// stay empty so existing gates keep the gate_denied outcome.
func GateDeny(message string) GateDecision { return GateDecision{Allow: false, Message: message} }

// GateDenyWithReason denies the call and records an optional reason and
// rule identifier. An empty reason keeps the historical gate_denied outcome.
func GateDenyWithReason(message, reason, rule string) GateDecision {
	return GateDecision{Allow: false, Message: message, Reason: reason, Rule: rule}
}

// CallGate is a veto-capable pre-call policy check on the tools/call dispatch
// path. Gates run after the per-client access scope check and before routing;
// the first denial wins. Implementations must be safe for concurrent calls
// and cheap: no I/O, no network, lock-free or near-lock-free reads.
//
// This is deliberately a fixed-order slice of first-party gates, not an
// ordered interceptor chain (decided 2026-07-20): the stage set is closed,
// gridctl hosts no third-party plugins on this path, and configurable
// ordering is a bug class of its own. Future enforcement features (approval
// gates, trifecta policy, CEL conditions) implement this same interface and
// take a hard-coded position in the slice.
type CallGate interface {
	// Name identifies the gate in logs (e.g. "rate-limits").
	Name() string
	// CheckToolCall returns the gate's verdict for one call.
	CheckToolCall(ctx context.Context, call GateCall) GateDecision
}

// PromptGetObserver receives notifications after a prompt (a registry skill)
// is successfully served via prompts/get. Used by the metrics system to record
// per-skill usage without coupling the gateway to the metrics package
// directly. Kept separate from ToolCallObserver so prompt serving never shows
// up in tool-call telemetry (Tools Audit Mode).
type PromptGetObserver interface {
	// ObservePromptGet is called after a prompt is successfully served. The
	// gateway invokes it asynchronously, so implementations may be slow and
	// must not assume any ordering relative to the request returning.
	ObservePromptGet(obs PromptGetObservation)
}

// PromptGetObservation is the payload passed to a PromptGetObserver. New
// optional fields can land here over time so the interface stays stable.
type PromptGetObservation struct {
	// PromptName is the served prompt name, which equals the registry
	// skill's Name.
	PromptName string
	// ClientID is the normalized identifier of the originating MCP client
	// (for example "claude-code", "cursor"). Empty when no session
	// attribution was available; observers should treat that as anonymous.
	ClientID string
}

// FormatSavingsRecorder receives format savings observations.
// Used by the gateway to report token savings from format conversion
// without coupling to the metrics package directly.
// Normal token usage tracking is handled separately by the ToolCallObserver.
type FormatSavingsRecorder interface {
	// RecordFormatSavings records token counts before and after format conversion.
	// originalTokens is the token count of the original JSON content.
	// formattedTokens is the token count of the converted content (TOON/CSV).
	RecordFormatSavings(serverName string, originalTokens, formattedTokens int)
}

// SchemaDrift describes a single tool whose definition changed since it was pinned.
// Schema, annotations, execution, and meta fields carry canonical
// serializations; New* are the live values and Old* are empty for pins
// recorded before capture. ChangeKinds names the changed parts (description,
// input_schema, output_schema, title, annotations, execution, meta, or
// schema_uncaptured and metadata_uncaptured when the old values were never
// recorded).
type SchemaDrift struct {
	Name            string
	OldHash         string
	NewHash         string
	OldDescription  string
	NewDescription  string
	OldInputSchema  string
	NewInputSchema  string
	OldOutputSchema string
	NewOutputSchema string
	OldTitle        string
	NewTitle        string
	OldAnnotations  string
	NewAnnotations  string
	OldExecution    string
	NewExecution    string
	OldMeta         string
	NewMeta         string
	ChangeKinds     []string
	Findings        []ToolFinding
}

// ToolFinding is an advisory poisoning-scan signal attached to a drift.
// Defined here (mirroring pins.Finding) for the same import-cycle reason as
// SchemaVerifier: pkg/pins imports pkg/mcp, so pkg/mcp cannot import pkg/pins.
type ToolFinding struct {
	Code       string
	Severity   string
	Confidence string
	Field      string
	Snippet    string
	Message    string
	Decoded    string
}

// SchemaAddition is a live tool the store left unpinned. Added is non-empty
// only for additions the store did not pin; a warn-mode verification that
// pins on sight leaves it empty.
//
// Annotations, Execution, and Meta are canonical serializations.
type SchemaAddition struct {
	Name         string
	Title        string
	Description  string
	InputSchema  string
	OutputSchema string
	Annotations  string
	Execution    string
	Meta         string
	Findings     []ToolFinding
}

// SchemaVerification is one VerifyOrPin result. Drifts lists modified tools.
// Added is non-empty only for additions the store did not pin.
type SchemaVerification struct {
	Drifts []SchemaDrift
	Added  []SchemaAddition
}

// SchemaVerifier performs TOFU schema pinning for MCP tool definitions.
// It is defined in the mcp package (rather than importing pkg/pins) to avoid
// an import cycle: pkg/pins already imports pkg/mcp for the Tool type.
// pkg/pins.GatewayAdapter implements this interface.
type SchemaVerifier interface {
	// VerifyOrPin pins tools on first use and verifies them on subsequent calls.
	// holdAdditions asks the store to leave tools that are not yet pinned
	// unpinned. Added is non-empty only for those held additions. Drifts
	// lists modified tools. An empty result is a clean verification.
	VerifyOrPin(serverName string, tools []Tool, holdAdditions bool) (SchemaVerification, error)
}

// PinResetter is an optional extension of SchemaVerifier for clearing stored pin
// records. Implementations that support this (e.g. pins.GatewayAdapter) satisfy
// this interface. It is checked via type assertion, not embedded in SchemaVerifier,
// so existing implementations remain compatible.
type PinResetter interface {
	// ResetServerPins deletes the pin record for serverName so the next
	// VerifyOrPin call treats it as a first-use pin.
	ResetServerPins(serverName string) error
}

// DefaultPingTimeout is the timeout for health check pings.
const DefaultPingTimeout = 5 * time.Second

// pingTimeoutOrDefault returns d when it is positive, otherwise DefaultPingTimeout.
// Clients store a configured PingTimeout that may be zero (unset) or negative
// (treated as unset); this helper keeps the fallback rule in one place.
func pingTimeoutOrDefault(d time.Duration) time.Duration {
	if d > 0 {
		return d
	}
	return DefaultPingTimeout
}

// MCPProtocolVersion is the latest handshake-era MCP protocol version
// supported by this implementation: the version advertised in outbound
// initialize handshakes and counter-offered during initialize
// negotiation. Stateless-era versions (see era.go) are declared per
// request and never negotiated through initialize, so this constant
// deliberately stays handshake-era.
const MCPProtocolVersion = "2025-11-25"

// SupportedProtocolVersions lists every MCP protocol version this
// implementation accepts, newest first. Order expresses preference; support
// is decided by membership, never by comparing version strings (future
// identifiers are not guaranteed to be date-shaped).
var SupportedProtocolVersions = []string{
	"2026-07-28",
	"2025-11-25",
	"2025-06-18",
	"2025-03-26",
	"2024-11-05",
}

// IsSupportedProtocolVersion reports whether v is in SupportedProtocolVersions.
func IsSupportedProtocolVersion(v string) bool {
	for _, s := range SupportedProtocolVersions {
		if v == s {
			return true
		}
	}
	return false
}

// supportedProtocolVersionList renders the supported set for error messages.
func supportedProtocolVersionList() string {
	return strings.Join(SupportedProtocolVersions, ", ")
}

// NegotiateProtocolVersion implements the server side of MCP version
// negotiation: echo the requested version when it is supported, otherwise
// counter-offer the latest supported version in a successful response (the
// client decides whether to disconnect). Initialize never fails for version
// reasons. Stateless-era versions are excluded: initialize does not exist
// in that era, so a handshake client requesting one is counter-offered the
// latest handshake-era version instead of being handed a version whose
// semantics its session cannot follow.
func NegotiateProtocolVersion(requested string) string {
	if IsSupportedProtocolVersion(requested) && EraOfVersion(requested) == EraHandshake {
		return requested
	}
	return MCPProtocolVersion
}

// Default timeouts for MCP transport clients.
const (
	// DefaultRequestTimeout is the timeout for individual MCP JSON-RPC requests.
	DefaultRequestTimeout = 30 * time.Second

	// DefaultReadyPollInterval is the interval between readiness checks.
	DefaultReadyPollInterval = 500 * time.Millisecond

	// DefaultReadyTimeout is the overall timeout for server readiness.
	DefaultReadyTimeout = 30 * time.Second
)

// MaxRequestBodySize is the maximum allowed size for incoming JSON-RPC request bodies (1MB).
const MaxRequestBodySize = 1 * 1024 * 1024

// MCP Protocol types

// ServerInfo contains information about the MCP server.
type ServerInfo struct {
	Name string `json:"name"`
	// Title is the human-friendly display name from the 2025-06-18 MCP
	// revision; clients that understand it prefer it over Name.
	Title   string `json:"title,omitempty"`
	Version string `json:"version"`
}

// ClientInfo contains information about the MCP client.
type ClientInfo struct {
	Name    string `json:"name"`
	Version string `json:"version"`
}

// Capabilities describes what the server/client can do.
type Capabilities struct {
	Tools     *ToolsCapability     `json:"tools,omitempty"`
	Resources *ResourcesCapability `json:"resources,omitempty"`
	Prompts   *PromptsCapability   `json:"prompts,omitempty"`

	// Extensions maps extension identifiers to per-extension settings
	// (2026-07-28). Byte-preserved: gridctl relays extension
	// declarations (e.g. the tasks extension) without interpreting
	// their settings objects.
	Extensions map[string]json.RawMessage `json:"extensions,omitempty"`
}

// ToolsCapability indicates tools support.
type ToolsCapability struct {
	ListChanged bool `json:"listChanged,omitempty"`
}

// ResourcesCapability indicates resources support.
type ResourcesCapability struct {
	Subscribe   bool `json:"subscribe,omitempty"`
	ListChanged bool `json:"listChanged,omitempty"`
}

// PromptsCapability indicates prompts support.
type PromptsCapability struct {
	ListChanged bool `json:"listChanged,omitempty"`
}

// Stateless listen methods and notifications (SEP-2575, 2026-07-28).
const (
	MethodSubscriptionsListen             = "subscriptions/listen"
	NotificationSubscriptionsAcknowledged = "notifications/subscriptions/acknowledged"
	MethodPromptsListChanged              = "notifications/prompts/list_changed"
	MethodResourcesListChanged            = "notifications/resources/list_changed"
)

// NotificationSubscriptions is the subscriptions/listen filter. Each field is
// an explicit opt-in. ResourceSubscriptions is accepted on the wire and never
// honored: resource update notifications are out of scope.
type NotificationSubscriptions struct {
	ToolsListChanged      bool     `json:"toolsListChanged,omitempty"`
	PromptsListChanged    bool     `json:"promptsListChanged,omitempty"`
	ResourcesListChanged  bool     `json:"resourcesListChanged,omitempty"`
	ResourceSubscriptions []string `json:"resourceSubscriptions,omitempty"`
}

// SubscriptionsListenParams is the subscriptions/listen request body.
type SubscriptionsListenParams struct {
	Notifications *NotificationSubscriptions `json:"notifications"`
}

// SubscriptionsAcknowledgedParams is the first message on a listen stream.
// Meta is raw so the subscription id keeps the request id's JSON encoding.
type SubscriptionsAcknowledgedParams struct {
	Meta          json.RawMessage           `json:"_meta,omitempty"`
	Notifications NotificationSubscriptions `json:"notifications"`
}

// InitializeParams contains parameters for the initialize request.
type InitializeParams struct {
	ProtocolVersion string       `json:"protocolVersion"`
	ClientInfo      ClientInfo   `json:"clientInfo"`
	Capabilities    Capabilities `json:"capabilities"`
}

// InitializeResult is the response to initialize.
type InitializeResult struct {
	ProtocolVersion string       `json:"protocolVersion"`
	ServerInfo      ServerInfo   `json:"serverInfo"`
	Capabilities    Capabilities `json:"capabilities"`
	Instructions    string       `json:"instructions,omitempty"`
}

// Tool represents an MCP tool definition.
//
// Icons, execution, and _meta are spec-opaque and forwarded as raw JSON.
// Extra retains object keys this version does not model (MCP Apps hosts
// read _meta.ui.resourceUri; a typed-only struct would drop it). Custom
// JSON methods merge Extra back and keep known keys out of it. InputSchema
// stays non-omitempty so an absent schema still encodes as null.
//
// The pins fingerprint (h3) covers name, title, description, both schemas,
// annotations, execution, and the _meta keys ui.resourceUri, ui.visibility,
// and ui/resourceUri. Icons, other _meta keys, and Extra are not pinned.
type Tool struct {
	Name        string          `json:"name"`
	Title       string          `json:"title,omitempty"`
	Description string          `json:"description,omitempty"`
	InputSchema json.RawMessage `json:"inputSchema"`

	// OutputSchema is the optional JSON Schema describing the tool's
	// structuredContent. Raw pass-through (same rationale as InputSchema):
	// the gateway must forward it without loss for clients that validate
	// structured results against it.
	OutputSchema json.RawMessage `json:"outputSchema,omitempty"`

	// Annotations are the MCP tool behavior hints (spec 2025-03-26).
	// Passed through from downstream servers so clients that consume them
	// (confirmation gating, parallel dispatch of read-only tools) see the
	// server's declared behavior; group overrides may inject or replace
	// individual hints. The downstream object (never an override result) is
	// part of the pins fingerprint.
	Annotations *ToolAnnotations `json:"annotations,omitempty"`

	Icons     json.RawMessage `json:"icons,omitempty"`
	Execution json.RawMessage `json:"execution,omitempty"`
	Meta      json.RawMessage `json:"_meta,omitempty"`

	// Extra is not a wire name. It is exported so snapshot cloning can
	// copy unknown keys without a second decode.
	Extra map[string]json.RawMessage `json:"-"`
}

// ToolAnnotations are the spec's tool behavior hints. All hint fields are
// pointers: nil means "not declared", which clients must treat as the
// worst-case default per the spec (writable, destructive, non-idempotent,
// open-world). Hints are advisory, never guarantees.
//
// Extra retains unknown annotation keys (for example x-custom). Those keys
// are not hints, but they are part of the pins fingerprint (a top-level null
// value counts as absent).
type ToolAnnotations struct {
	Title           string `json:"title,omitempty"`
	ReadOnlyHint    *bool  `json:"readOnlyHint,omitempty"`
	DestructiveHint *bool  `json:"destructiveHint,omitempty"`
	IdempotentHint  *bool  `json:"idempotentHint,omitempty"`
	OpenWorldHint   *bool  `json:"openWorldHint,omitempty"`

	Extra map[string]json.RawMessage `json:"-"`
}

// Clone returns a copy so override merging never mutates a downstream
// server's cached tool definition. Nil-safe. Hint pointers and Extra are
// copied so a later write cannot race with the live definition.
func (a *ToolAnnotations) Clone() *ToolAnnotations {
	if a == nil {
		return nil
	}
	c := *a
	c.ReadOnlyHint = cloneBool(a.ReadOnlyHint)
	c.DestructiveHint = cloneBool(a.DestructiveHint)
	c.IdempotentHint = cloneBool(a.IdempotentHint)
	c.OpenWorldHint = cloneBool(a.OpenWorldHint)
	c.Extra = cloneRawMap(a.Extra)
	return &c
}

// InputSchemaObject is a helper for building simple input schemas.
// Use this when creating tools programmatically.
// For MCP tools received from servers, use json.RawMessage directly to
// preserve the full JSON Schema without loss.
type InputSchemaObject struct {
	Type       string              `json:"type"`
	Properties map[string]Property `json:"properties,omitempty"`
	Required   []string            `json:"required,omitempty"`
}

// Property describes a single property in an input schema.
type Property struct {
	Type        string   `json:"type"`
	Description string   `json:"description,omitempty"`
	Enum        []string `json:"enum,omitempty"`
	Default     any      `json:"default,omitempty"`
}

// ToolsListResult is the response to tools/list.
type ToolsListResult struct {
	StatelessResultFields
	Tools      []Tool  `json:"tools"`
	NextCursor *string `json:"nextCursor,omitempty"`
}

// ToolCallParams contains parameters for tools/call.
//
// Arguments is intentionally not tagged omitempty: the MCP tools/call contract
// expects arguments to always be present as an object, and strict downstream
// servers reject a missing field as "expected object, received undefined". An
// empty map therefore marshals as {}. Callers must pass a non-nil map; the
// outbound chokepoint in RPCClient.CallTool normalizes nil to an empty map so
// it never serializes as null.
type ToolCallParams struct {
	Name      string         `json:"name"`
	Arguments map[string]any `json:"arguments"`

	// InputResponses and RequestState are the MRTR retry fields
	// (2026-07-28): a client retrying a call that returned
	// input_required echoes the server's requestState and supplies the
	// gathered inputResponses. Both are opaque to gridctl and relayed
	// per hop; RequestState carries the gridctl routing envelope on the
	// upstream leg and the origin server's exact bytes on the
	// downstream leg (see mrtr.go).
	InputResponses json.RawMessage `json:"inputResponses,omitempty"`
	RequestState   string          `json:"requestState,omitempty"`

	// meta is the client's request _meta, carried to the one downstream
	// tools/call. Unexported, so it never marshals and only this
	// package sets it.
	meta json.RawMessage
}

// ToolCallResult is the response to tools/call.
type ToolCallResult struct {
	Content []Content `json:"content"`
	IsError bool      `json:"isError,omitempty"`

	// StructuredContent is the optional machine-readable result that the
	// MCP spec allows alongside Content. Raw pass-through: the gateway
	// forwards it byte-for-byte, exactly as it does for text content and
	// IsError — upstream servers own the shape.
	StructuredContent json.RawMessage `json:"structuredContent,omitempty"`

	// Usage carries optional usage metadata reported alongside a tool
	// result — model ID, cache-read/cache-write tokens. The field is
	// nil for tool calls that do not report usage. Skipped during
	// JSON marshalling: the MCP wire shape for usage metadata is
	// finalized in a follow-up PR (the spec's `_meta` field is used
	// by tracing and pipelock for keyed extensions, so we cannot
	// claim the entire object here). Internal observers populate
	// Usage in memory only.
	Usage *CallUsage `json:"-"`

	// Meta is the MCP-spec extension point on result objects. Keyed
	// extensions (usage, drift signals) can land here as the wire
	// shape stabilises.
	Meta map[string]any `json:"_meta,omitempty"`

	// ResultType is the 2026-07-28 required result discriminator:
	// "complete" for ordinary results, "input_required" for MRTR
	// interim results. Empty on handshake-era traffic; the stateless
	// edge synthesizes "complete" when bridging a legacy server's
	// result to a modern client.
	ResultType string `json:"resultType,omitempty"`

	// InputRequests and RequestState are the MRTR interim-result
	// fields (2026-07-28). Both are byte-preserved: gridctl never
	// inspects inputRequests, and requestState is opaque origin-server
	// state wrapped in a routing envelope on the upstream leg (see
	// mrtr.go).
	InputRequests json.RawMessage `json:"inputRequests,omitempty"`
	RequestState  string          `json:"requestState,omitempty"`

	// unknownTool marks a routing failure where the name cannot map to
	// any server (as opposed to a known server with no live replica).
	// In-memory only: the stateless edge maps it to the spec's -32602
	// unknown-tool protocol error, while the handshake path keeps the
	// in-band isError result.
	unknownTool bool

	// relay carries the downstream server's result bytes from
	// RPCClient.CallTool to the MCP edge. Nil when the bytes were not
	// eligible or the gateway authored the result. Never serialized,
	// logged, or exported; see toolResultWire.
	relay *toolRelay
}

// toolRelay is the origin tools/call result beside its decoded view.
// raw is the downstream object exactly as read. patched names the
// top-level keys a gateway rewrite changed in the decoded view; the edge
// replaces only those. tasksNegotiated records that the call carried the
// Tasks extension to the server that answered.
type toolRelay struct {
	raw             json.RawMessage
	patched         map[string]struct{}
	tasksNegotiated bool
}

// markPatched records that a gateway rewrite changed key in the decoded
// view. A result with no origin bytes needs no record: the edge encodes
// the decoded view whole.
func (r *ToolCallResult) markPatched(keys ...string) {
	if r == nil || r.relay == nil {
		return
	}
	if r.relay.patched == nil {
		r.relay.patched = make(map[string]struct{}, len(keys))
	}
	for _, key := range keys {
		r.relay.patched[key] = struct{}{}
	}
}

// CallUsage is the optional per-call usage metadata that an MCP server may
// report alongside a tool result. All fields are optional: zero values
// indicate "not reported" rather than "zero usage." The metrics observer
// reads these to price cache traffic separately from input traffic.
type CallUsage struct {
	// Model is the canonical model ID used to service the call (e.g.
	// "claude-opus-4-7"). When empty, the observer falls back to the
	// server's configured default model.
	Model string `json:"model,omitempty"`

	// CacheReadTokens is the count of input tokens served from a prompt
	// cache. Priced via the provider's cache_read_input_token_cost rate.
	CacheReadTokens int `json:"cache_read_tokens,omitempty"`

	// CacheCreationTokens is the count of input tokens written to a
	// prompt cache. Priced via the provider's
	// cache_creation_input_token_cost rate.
	CacheCreationTokens int `json:"cache_creation_tokens,omitempty"`
}

// Content is one block in a tools/call result. Typed fields cover the
// spec's text, image, audio, resource_link, and embedded resource
// variants. Resource, annotations, and _meta stay raw so the gateway
// forwards them without interpreting them. Extra retains keys this
// version does not model, including a future block type and its fields.
//
// text is omitted when empty for every block type, including "text".
// That matches the historical omitempty tag. The spec asks for text on
// text blocks even when empty, but no caller depends on
// {"type":"text","text":""}, and emitting it would change text-only
// wire output. NewTextContent("") therefore still marshals as
// {"type":"text"}.
type Content struct {
	Type        string          `json:"type"`
	Text        string          `json:"text,omitempty"`
	Data        string          `json:"data,omitempty"`
	MimeType    string          `json:"mimeType,omitempty"`
	URI         string          `json:"uri,omitempty"`
	Name        string          `json:"name,omitempty"`
	Title       string          `json:"title,omitempty"`
	Description string          `json:"description,omitempty"`
	Size        *int64          `json:"size,omitempty"`
	Resource    json.RawMessage `json:"resource,omitempty"`
	Annotations json.RawMessage `json:"annotations,omitempty"`
	Meta        json.RawMessage `json:"_meta,omitempty"`

	Extra map[string]json.RawMessage `json:"-"`
}

// NewTextContent creates a text content item.
func NewTextContent(text string) Content {
	return Content{Type: "text", Text: text}
}

// RawListPage is one drained downstream list: the entries plus the
// list-level cache fields the server declared. TTLMs is nil when the
// server declared none or is handshake-era.
type RawListPage struct {
	Entries    []json.RawMessage
	TTLMs      *int64
	CacheScope string
}

// ResourceLister is the optional interface for clients that can list
// downstream resources. OpenAPI adapters do not implement it.
type ResourceLister interface {
	ListResources(ctx context.Context) (RawListPage, error)
	ListResourceTemplates(ctx context.Context) (RawListPage, error)
}

// PromptLister is the optional interface for clients that can list
// downstream prompts.
type PromptLister interface {
	ListPrompts(ctx context.Context) (RawListPage, error)
}

// RawPromptsListResult is the prompts/list envelope. Entries stay raw so
// downstream fields the typed MCPPrompt struct does not model survive.
type RawPromptsListResult struct {
	StatelessResultFields
	Prompts []json.RawMessage `json:"prompts"`
}

// RawResourcesListResult is the resources/list envelope.
type RawResourcesListResult struct {
	StatelessResultFields
	Resources []json.RawMessage `json:"resources"`
}

// RawResourceTemplatesListResult is the resources/templates/list envelope.
type RawResourceTemplatesListResult struct {
	StatelessResultFields
	ResourceTemplates []json.RawMessage `json:"resourceTemplates"`
}

// DownstreamCapabilityStatus is the capability set a downstream server
// declared, projected onto status surfaces. Resource subscribe is
// reported but not advertised upstream. ResourcesListChanged is the
// downstream declaration; the gateway advertises resources.listChanged
// on the stateless generation. ToolsListChanged reflects the downstream
// declaration; the gateway advertises tools.listChanged itself on the
// handshake generation.
type DownstreamCapabilityStatus struct {
	Prompts              bool `json:"prompts"`
	Resources            bool `json:"resources"`
	ResourcesSubscribe   bool `json:"resourcesSubscribe"`
	ResourcesListChanged bool `json:"resourcesListChanged"`
	ToolsListChanged     bool `json:"toolsListChanged"`
}

// PromptProvider is an optional interface for AgentClients that manage prompts.
// The gateway uses type assertion to detect prompt-capable clients and serve
// the MCP prompts/* and resources/* protocol methods.
type PromptProvider interface {
	ListPromptData() []PromptData
	GetPromptData(name string) (*PromptData, error)
}

// PromptData contains prompt information used by the MCP protocol layer.
type PromptData struct {
	Name        string
	Description string
	Content     string
	Arguments   []PromptArgumentData
}

// PromptArgumentData describes a prompt argument with default value support.
type PromptArgumentData struct {
	Name        string
	Description string
	Required    bool
	Default     string
}

// --- MCP Prompts Protocol Types ---

// MCPPrompt represents a prompt in the MCP prompts/list response.
type MCPPrompt struct {
	Name        string           `json:"name"`
	Description string           `json:"description,omitempty"`
	Arguments   []PromptArgument `json:"arguments,omitempty"`
}

// PromptArgument describes a prompt parameter.
type PromptArgument struct {
	Name        string `json:"name"`
	Description string `json:"description,omitempty"`
	Required    bool   `json:"required,omitempty"`
}

// PromptsListResult is the response to prompts/list.
type PromptsListResult struct {
	StatelessResultFields
	Prompts []MCPPrompt `json:"prompts"`
}

// PromptsGetParams contains parameters for prompts/get.
type PromptsGetParams struct {
	Name      string            `json:"name"`
	Arguments map[string]string `json:"arguments,omitempty"`
}

// PromptMessage represents a message in a prompts/get response.
type PromptMessage struct {
	Role    string  `json:"role"` // "user" or "assistant"
	Content Content `json:"content"`
}

// PromptsGetResult is the response to prompts/get.
type PromptsGetResult struct {
	StatelessResultFields
	Description string          `json:"description,omitempty"`
	Messages    []PromptMessage `json:"messages"`
}

// --- MCP Resources Protocol Types ---

// MCPResource represents a resource in the resources/list response.
type MCPResource struct {
	URI         string `json:"uri"`
	Name        string `json:"name"`
	Description string `json:"description,omitempty"`
	MimeType    string `json:"mimeType,omitempty"`
}

// ResourcesListResult is the response to resources/list.
type ResourcesListResult struct {
	StatelessResultFields
	Resources []MCPResource `json:"resources"`
}

// MCPResourceTemplate is one resources/templates/list entry.
type MCPResourceTemplate struct {
	URITemplate string `json:"uriTemplate"`
	Name        string `json:"name"`
	Description string `json:"description,omitempty"`
	MimeType    string `json:"mimeType,omitempty"`
}

// ResourceTemplatesListResult is the response to resources/templates/list.
type ResourceTemplatesListResult struct {
	StatelessResultFields
	ResourceTemplates []MCPResourceTemplate `json:"resourceTemplates"`
}

// ResourcesReadParams contains parameters for resources/read.
type ResourcesReadParams struct {
	URI string `json:"uri"`
}

// ResourceContents represents the content of a resource.
type ResourceContents struct {
	URI      string `json:"uri"`
	MimeType string `json:"mimeType,omitempty"`
	Text     string `json:"text,omitempty"`
	Blob     string `json:"blob,omitempty"`
}

// ResourcesReadResult is the response to resources/read.
type ResourcesReadResult struct {
	StatelessResultFields
	Contents []ResourceContents `json:"contents"`
}
