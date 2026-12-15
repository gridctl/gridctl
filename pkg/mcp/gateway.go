package mcp

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"encoding/json"

	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/trace"

	"github.com/gridctl/gridctl/pkg/dockerclient"
	"github.com/gridctl/gridctl/pkg/execution"
	"github.com/gridctl/gridctl/pkg/format"
	"github.com/gridctl/gridctl/pkg/logging"
	"github.com/gridctl/gridctl/pkg/runs"
	"github.com/gridctl/gridctl/pkg/token"
	"github.com/gridctl/gridctl/pkg/tracing"
)

// ErrReadyTimeout indicates that an HTTP/SSE MCP server did not become reachable
// within the configured readiness window. Callers can use errors.Is to distinguish
// this from context cancellation or other registration errors.
var ErrReadyTimeout = errors.New("ready timeout")

// MCPServerConfig contains configuration for connecting to an MCP server.
type MCPServerConfig struct {
	ExecutionRequested   *execution.Report
	ExecutionBeforeStart func(context.Context) error
	ExecutionCheck       func(context.Context) (*execution.Report, error)
	Execution            *execution.ExecutionConfig
	Name                 string
	Transport            Transport
	Endpoint             string               // For HTTP/SSE transport
	ContainerID          string               // For Docker Stdio transport
	External             bool                 // True for external URL servers (no container)
	LocalProcess         bool                 // True for local process servers (no container)
	SSH                  bool                 // True for SSH servers (remote process over SSH)
	OpenAPI              bool                 // True for OpenAPI-based servers
	Command              []string             // For local process or SSH transport
	WorkDir              string               // For local process transport
	Env                  map[string]string    // For local process or SSH transport
	SSHHost              string               // SSH hostname (for SSH servers)
	SSHUser              string               // SSH username (for SSH servers)
	SSHPort              int                  // SSH port (for SSH servers, 0 = default 22)
	SSHIdentityFile      string               // SSH identity file path (for SSH servers)
	SSHKnownHostsFile    string               // SSH known_hosts file path; enables StrictHostKeyChecking=yes
	SSHJumpHost          string               // SSH jump/bastion host ([user@]host[:port])
	OpenAPIConfig        *OpenAPIClientConfig // OpenAPI configuration (for OpenAPI servers)
	Auth                 *ServerAuthConfig    // Downstream auth for external URL servers (nil = none)
	HeaderSource         HeaderSource         // Live auth header source (OAuth broker); overrides Auth's static mapping
	Headers              map[string]string    // Extra downstream headers; auth wins a same-name collision
	Description          string               // Operator note; not a credential and not sent downstream
	Tools                []string             // Tool whitelist (empty = all tools)
	OutputFormat         string               // Output format: "json", "toon", "csv", "text"
	PinSchemas           *bool                // Override gateway schema pinning (nil = inherit gateway default)

	// ReadyTimeout overrides the HTTP/SSE readiness wait. Zero uses DefaultReadyTimeout.
	// Applies only to HTTP and SSE transports; stdio and other paths ignore it.
	ReadyTimeout time.Duration

	// PingTimeout overrides the per-ping deadline used by the health monitor.
	// Zero uses DefaultPingTimeout. Useful for slow upstreams (e.g. HTTP servers
	// with many tools) where the 5s default can flake under autoscale spawn load.
	PingTimeout time.Duration

	// RestartPolicy is the operator's restart: value for a managed stdio
	// container. Empty means always. Other transports accept the value and
	// ignore it.
	RestartPolicy string

	// ProtocolGeneration is the operator's protocol_generation pin
	// ("", "auto", "handshake", "stateless"). Empty and "auto" probe;
	// the others skip the probe and force one generation.
	ProtocolGeneration string

	// ProtocolExtensions is the operator's protocol_extensions list.
	// The only accepted value is the MCP Apps client extension. Empty
	// leaves the downstream initialize unchanged.
	ProtocolExtensions []string

	// CleanupOnReadyFailure runs when waitForHTTPServer returns ErrReadyTimeout.
	// Callers that manage the underlying container populate this with a closure
	// that stops and removes it, so a retry starts from a clean slate. nil means
	// "no cleanup" (e.g. external servers, tests).
	CleanupOnReadyFailure func(ctx context.Context) error
}

// OpenAPIClientConfig contains configuration for an OpenAPI-backed MCP client.
type OpenAPIClientConfig struct {
	Spec       string   // URL or local file path to OpenAPI spec
	BaseURL    string   // Override server URL from spec
	AuthType   string   // "bearer", "header", "query", "oauth2", or "basic"
	AuthToken  string   // Resolved bearer token (from env)
	AuthHeader string   // Header name for header-based auth
	AuthValue  string   // Resolved header value (from env)
	Include    []string // Operation IDs to include
	Exclude    []string // Operation IDs to exclude
	NoExpand   bool     // If true, skip environment variable expansion in spec file

	// Headers are extra headers sent on operation and readiness requests.
	// The spec fetch does not receive them. Auth wins a same-name collision.
	Headers map[string]string

	// Query param auth fields
	AuthQueryParam string // Query parameter name for type: query
	AuthQueryValue string // Resolved query parameter value (from env)

	// OAuth2 client credentials fields
	OAuth2ClientID     string   // Resolved OAuth2 client ID (from env)
	OAuth2ClientSecret string   // Resolved OAuth2 client secret (from env)
	OAuth2TokenURL     string   // OAuth2 token endpoint URL
	OAuth2Scopes       []string // OAuth2 scopes to request

	// Basic auth fields
	BasicUsername string // Resolved username (from env)
	BasicPassword string // Resolved password (from env)

	// TLS/mTLS fields
	TLSCertFile           string // Client certificate file path
	TLSKeyFile            string // Client private key file path
	TLSCAFile             string // Custom CA certificate file path
	TLSInsecureSkipVerify bool   // Skip server certificate verification
}

// HealthStatus tracks the health state of a downstream MCP server.
type HealthStatus struct {
	Healthy     bool           // Whether the server is responding to pings
	LastCheck   time.Time      // When the last health check ran
	LastHealthy time.Time      // When the server was last seen healthy
	Error       string         // Error message if unhealthy (empty when healthy)
	Exit        *ContainerExit // Set when a failed ping can inspect a stopped container
}

// DefaultHealthCheckInterval is the default interval between health checks.
const DefaultHealthCheckInterval = 30 * time.Second

// pendingProbeTimeout bounds the reachability probe that runs before a
// pending-registration retry of an HTTP/SSE server. The probe is a single
// Ping on its own context, so a down endpoint costs about this long per
// retry cycle instead of a full ready window.
const pendingProbeTimeout = 2 * time.Second

// errStaleRegistration aborts a pending-registration retry whose per-name
// generation no longer matches: the server was unregistered or explicitly
// re-registered while the attempt was in flight, and committing would
// resurrect or clobber it.
var errStaleRegistration = errors.New("stale registration attempt")

// pendingRegistration remembers a server whose registration failed with a
// retryable error so the health-monitor cadence can re-attempt it. The full
// per-replica config slice is stored because serverMeta keeps only the
// canonical cfgs[0] and replicas differ in runtime handles.
type pendingRegistration struct {
	policy   string
	cfgs     []MCPServerConfig
	backoff  *backoffState
	inFlight bool
}

// terminalRegistrationError marks a registration failure that fails
// identically on every attempt (a config error, not a network condition),
// so the pending-retry loop must not pick it up. Error text is unchanged;
// only errors.As classification is added.
type terminalRegistrationError struct{ err error }

func (e *terminalRegistrationError) Error() string { return e.err.Error() }
func (e *terminalRegistrationError) Unwrap() error { return e.err }

func terminalRegistration(err error) error { return &terminalRegistrationError{err: err} }

func isTerminalRegistrationError(err error) bool {
	var t *terminalRegistrationError
	return errors.As(err, &t)
}

// registrationKind is the kind recorded when registration is attempted.
// It outlives a failed attempt, including needs-auth, until the server
// is unregistered. The record holds no credentials.
type registrationKind struct {
	ExpectedRegistration
	Endpoint string
}

// Gateway aggregates multiple MCP servers into a single endpoint.
type Gateway struct {
	// registrationKinds retains the kind of a server whose registration
	// was attempted, until UnregisterMCPServerContext. An auth-state row
	// with no serverMeta reads it when no newer declaration is
	// outstanding, and for endpoint and transport when that declaration's
	// kind flags agree. Guarded by pendingMu. Contains no credentials.
	registrationKinds map[string]registrationKind
	router            *Router
	sessions          *SessionManager
	dockerCli         dockerclient.DockerClient
	logger            *slog.Logger
	cancel            context.CancelFunc
	// lifeCtx outlives StartCleanup's cancel. The notifier and downstream
	// refresh timers use it so Close stops them even when those helpers
	// were never started. The parent is Background because NewGateway has
	// no caller context; refresh work derives its deadline from lifeCtx.
	lifeCtx    context.Context
	lifeCancel context.CancelFunc

	mu          sync.RWMutex
	serverInfo  ServerInfo
	serverMeta  map[string]MCPServerConfig // name -> config for status reporting
	codeMode    *CodeMode                  // nil when code mode is off
	codeModeStr string                     // "off", "on" — for status reporting
	// discoveryMode is "full" or "deferred". Empty means full.
	discoveryMode string
	// alwaysExpose is the stack-level pinned set (canonical server__tool names).
	alwaysExpose []string
	// alwaysExposeLint is the last missing-pin set already warned.
	alwaysExposeLint string

	healthMu      sync.RWMutex
	health        map[string]*HealthStatus         // name -> rollup health (public API)
	replicaHealth map[string]map[int]*HealthStatus // name -> replica_id -> health

	regFailMu            sync.RWMutex
	registrationFailures map[string]string // name -> error message for servers that failed to register
	executionFailures    map[string]*execution.Report

	// pendingMu guards the never-connected retry bookkeeping: pending holds
	// servers whose registration failed retryably (they have no serverMeta
	// and no router entry, so the health monitor cannot see them), awaiting
	// holds names declared before registration commits or records an outcome,
	// registrationKinds holds the kind captured at each registration attempt,
	// regGen is the per-name registration generation that in-flight retries
	// must match to commit, and cleanupRan flags names whose ready-failure
	// cleanup removed the backing container (retrying such a config can never
	// converge). Ordering: pendingMu may be held while taking mu or router
	// locks (the commit path), never the reverse. Do not take pendingMu from
	// RecordRegistrationFailure or ClearRegistrationFailure: the first runs
	// mid-attempt, and UnregisterMCPServerContext calls the second while it
	// already holds pendingMu.
	pendingMu  sync.Mutex
	pending    map[string]*pendingRegistration
	awaiting   map[string]ExpectedRegistration
	regGen     map[string]uint64
	cleanupRan map[string]bool

	authStateMu sync.RWMutex
	authState   map[string]ServerAuthState // name -> downstream authorization state

	toolCallObserver  ToolCallObserver  // optional observer for tool call metrics
	dispatchObserver  DispatchObserver  // optional OTel metrics observer; no metric SDK in this package
	promptGetObserver PromptGetObserver // optional observer for prompt-get (skill usage) metrics
	runSink           RunSink           // optional metadata-only dispatch recorder

	defaultOutputFormat   string                // gateway-level default output format
	tokenCounter          token.Counter         // token counter for format savings calculation
	formatSavingsRecorder FormatSavingsRecorder // optional recorder for format savings

	maxToolResultBytes int // maximum tool result size before truncation (0 = default 64KB)

	toolCountWarned bool // whether the tool count hint has been logged

	// schemaVerifier is written by SetSchemaVerifier and read without g.mu on
	// the verification paths. Those reads are safe only while the field stays
	// write-once after startup. A later action change uses SetPinAction.
	schemaVerifier SchemaVerifier
	pinAction      string // "warn" | "block" on drift (default "warn"); guarded by mu
	blockedMu      sync.RWMutex
	blockedServers map[string]bool // servers blocked due to unacknowledged schema drift
	// pinVerifyLocks maps a server name to the *sync.Mutex that serializes its
	// tools read, verification, hold decision, and staged cache commit.
	pinVerifyLocks sync.Map

	autoMu      sync.RWMutex
	autoscalers map[string]*Autoscaler // name -> scaler for autoscaled replica sets

	// clientPolicy is the per-client tool access filter resolved from the
	// stack.yaml `clients:` block. nil means no block was configured and every
	// client sees every tool (legacy behavior). Guarded by mu; replaced
	// wholesale on apply and hot-reload.
	clientPolicy *ClientAccessPolicy

	// callGates are veto-capable pre-call policy checks run in slice order
	// on every tools/call, after the client-scope check and before routing.
	// See the CallGate doc in types.go for the fixed-order-slice design
	// decision. Gates run in their installed order, so a
	// rate-limited caller gets the cheaper check's message. Guarded by mu;
	// replaced wholesale on apply and hot-reload.
	callGates []CallGate

	// groupPolicy is the compiled `groups:` block: the exposure-layer
	// curation axis. nil means no groups are configured and only the
	// default /mcp surface exists. Guarded by mu; replaced wholesale on
	// apply and hot-reload.
	groupPolicy *GroupPolicy

	// skillPolicy is the compiled `skills:` block: the global skill exposure
	// filter for prompts/resources. nil means no block was configured and
	// every active skill is exposed (legacy behavior). Guarded by mu;
	// replaced wholesale on apply and hot-reload.
	skillPolicy    *SkillPolicy
	skillsProvider SkillProvider

	listChanges *listChangeNotifier
	listeners   *listenRegistry

	// listenLoops is the downstream subscriptions/listen loop per logical
	// server. Guarded by pendingMu, same as regGen, so cancel and the
	// generation bump stay in one critical section.
	listenLoops   map[string]*listenLoop
	listenInitial time.Duration
	listenMax     time.Duration

	downstreamMu       sync.Mutex
	downstreamTimers   map[string]*time.Timer
	downstreamClosed   bool
	downstreamDebounce time.Duration
	// downstreamRefreshes counts notification-driven tool refreshes in
	// flight. Add happens under downstreamMu while downstreamClosed is
	// false, so Close can wait for them after it sets the flag.
	downstreamRefreshes sync.WaitGroup

	// stripMu guards stripped and stripEpochs. The transport request path
	// records names here and must not take mu. The entry outlives replica
	// restarts and scale-to-zero. Unregister retires the epoch so a call
	// still inside the stamp cannot recreate the entry.
	stripMu     sync.Mutex
	stripped    map[string]*strippedCapabilitySet
	stripEpochs map[string]uint64
}

// NewGateway creates a new MCP gateway.
func NewGateway() *Gateway {
	lifeCtx, lifeCancel := context.WithCancel(context.Background())
	g := &Gateway{
		router:   NewRouter(),
		sessions: NewSessionManager(),
		logger:   logging.NewDiscardLogger(),
		serverInfo: ServerInfo{
			Name:    "gridctl-gateway",
			Version: "dev",
		},
		serverMeta:           make(map[string]MCPServerConfig),
		health:               make(map[string]*HealthStatus),
		replicaHealth:        make(map[string]map[int]*HealthStatus),
		blockedServers:       make(map[string]bool),
		autoscalers:          make(map[string]*Autoscaler),
		registrationFailures: make(map[string]string),
		authState:            make(map[string]ServerAuthState),
		registrationKinds:    make(map[string]registrationKind),
		pending:              make(map[string]*pendingRegistration),
		awaiting:             make(map[string]ExpectedRegistration),
		regGen:               make(map[string]uint64),
		cleanupRan:           make(map[string]bool),
		lifeCtx:              lifeCtx,
		lifeCancel:           lifeCancel,
		downstreamTimers:     make(map[string]*time.Timer),
		downstreamDebounce:   defaultDownstreamDebounce,
		listenLoops:          make(map[string]*listenLoop),
	}
	g.listeners = newListenRegistry()
	g.listChanges = newListChangeNotifier(g, lifeCtx)
	g.router.SetOnChange(g.listChanges.trigger)
	return g
}

// SetLogger sets the logger for gateway operations.
// If nil is passed, logging is disabled (default).
func (g *Gateway) SetLogger(logger *slog.Logger) {
	if logger != nil {
		g.logger = slog.New(logging.NewRedactingHandler(logger.Handler()))
	}
}

// SetDockerClient sets the Docker client for stdio transport.
func (g *Gateway) SetDockerClient(cli dockerclient.DockerClient) {
	g.dockerCli = cli
}

// SetToolCallObserver sets an observer that is notified after every tool call.
// Used to collect token usage metrics without coupling the gateway to a metrics package.
func (g *Gateway) SetToolCallObserver(obs ToolCallObserver) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.toolCallObserver = obs
}

// SetDispatchObserver sets the observer notified once at the end of every
// tools/call return path. Nil disables it.
func (g *Gateway) SetDispatchObserver(obs DispatchObserver) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.dispatchObserver = obs
}

// SetRunSink installs the metadata-only run recorder. Passing nil disables
// recording without affecting dispatch.
func (g *Gateway) SetRunSink(sink RunSink) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.runSink = sink
}

// SetPromptGetObserver sets an observer that is notified after every
// successful prompts/get. Used to collect per-skill usage metrics without
// coupling the gateway to a metrics package.
func (g *Gateway) SetPromptGetObserver(obs PromptGetObserver) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.promptGetObserver = obs
}

// SetVersion sets the gateway version string.
func (g *Gateway) SetVersion(version string) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.serverInfo.Version = version
}

// SetName overrides the announced serverInfo name. Empty input is a no-op so
// an unset stack field can never blank the identity.
func (g *Gateway) SetName(name string) {
	if name == "" {
		return
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	g.serverInfo.Name = name
}

// SetCodeMode enables code mode with the given timeout.
// When code mode is active, tools/list returns meta-tools instead of individual tools.
func (g *Gateway) SetCodeMode(timeout time.Duration) {
	g.mu.Lock()
	defer g.mu.Unlock()
	cm := NewCodeMode(timeout)
	cm.SetLogger(g.logger)
	g.codeMode = cm
	g.codeModeStr = "on"
}

// SetClientAccessPolicy installs the per-client tool access filter. Passing nil
// disables scoping (every client sees every tool). The gateway re-resolves
// scope from the live policy on every tools/list and tools/call, so a hot
// reload that swaps the policy takes effect on the next request — including for
// already-established sessions.
func (g *Gateway) SetClientAccessPolicy(policy *ClientAccessPolicy) {
	g.mu.Lock()
	g.clientPolicy = policy
	g.mu.Unlock()
	if g.listChanges != nil {
		g.listChanges.trigger()
	}
}

// SetCallGates installs the pre-call policy gates, replacing any previous
// set. Passing nil (or an empty slice) removes all gates, restoring
// unrestricted dispatch. Like SetClientAccessPolicy, the slice is read fresh
// on every call, so a hot-reload swap takes effect on the next request.
func (g *Gateway) SetCallGates(gates []CallGate) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.callGates = gates
}

// SetGroupPolicy installs the compiled tool-group policy. Passing nil
// removes all groups (their endpoints 404 and bound sessions are denied).
// Like the client access policy, the live policy is read fresh on every
// request, so a hot-reload swap takes effect immediately.
func (g *Gateway) SetGroupPolicy(policy *GroupPolicy) {
	g.mu.Lock()
	g.groupPolicy = policy
	g.mu.Unlock()
	if g.listChanges != nil {
		g.listChanges.trigger()
	}
}

// CurrentGroupPolicy returns the current group policy under a read lock.
func (g *Gateway) CurrentGroupPolicy() *GroupPolicy {
	g.mu.RLock()
	defer g.mu.RUnlock()
	return g.groupPolicy
}

// SetSkillPolicy installs the compiled skill exposure policy. Passing nil
// removes it (every active skill is exposed). The live policy is read fresh
// on every prompt/resource request, so a hot-reload swap takes effect
// immediately.
func (g *Gateway) SetSkillPolicy(policy *SkillPolicy) {
	g.mu.Lock()
	g.skillPolicy = policy
	g.mu.Unlock()
	g.NotifyRegistryChanged()
}

// CurrentSkillPolicy returns the current skill policy under a read lock.
// Exported so the API layer can flag policy-denied skills with the rule
// the gateway is actually enforcing.
func (g *Gateway) CurrentSkillPolicy() *SkillPolicy {
	g.mu.RLock()
	defer g.mu.RUnlock()
	return g.skillPolicy
}

// HasGroup reports whether a group with the given name is configured. The
// transport uses it to 404 unknown group endpoints before session creation.
func (g *Gateway) HasGroup(name string) bool {
	return g.CurrentGroupPolicy().Has(name)
}

// GroupsStatus resolves every configured group against the live aggregated
// tool surface, for GET /api/groups and `gridctl groups`.
func (g *Gateway) GroupsStatus() []GroupStatus {
	return g.CurrentGroupPolicy().Status(g.router.AggregatedTools())
}

// clientAccessPolicy returns the current policy under a read lock.
func (g *Gateway) clientAccessPolicy() *ClientAccessPolicy {
	g.mu.RLock()
	defer g.mu.RUnlock()
	return g.clientPolicy
}

// scopeToolsForContext narrows tools to those the connecting client (resolved
// from ctx) is allowed to see. It is the single chokepoint every tool-exposure
// path funnels through so the code-mode universe cannot bypass the filter.
func (g *Gateway) scopeToolsForContext(ctx context.Context, tools []Tool) []Tool {
	policy := g.clientAccessPolicy().forPrincipal(PrincipalFromContext(ctx) != "")
	if policy == nil {
		return tools
	}
	return policy.Filter(ClientAccessIDFromContext(ctx), tools)
}

// clientAllowsToolCall reports whether the connecting client (resolved from
// ctx) may invoke the given prefixed tool. Always true when no policy is set.
func (g *Gateway) clientAllowsToolCall(ctx context.Context, prefixedName string) bool {
	policy := g.clientAccessPolicy().forPrincipal(PrincipalFromContext(ctx) != "")
	if policy == nil {
		return true
	}
	return policy.Allows(ClientAccessIDFromContext(ctx), prefixedName)
}

// ClientAccessConfigured reports whether a `clients:` access block is in effect.
func (g *Gateway) ClientAccessConfigured() bool {
	return g.clientAccessPolicy() != nil
}

// ClientScope returns the backend-computed effective scope for the given access
// identifier: the servers and prefixed tools it can reach after intersecting
// its allow-list with the live tool surface. Used by the stack/clients API
// so the frontend renders the real per-client subgraph.
func (g *Gateway) ClientScope(accessID string) ClientScopeResult {
	return g.clientAccessPolicy().scopeResult(NormalizeClientID(accessID), g.router.CatalogTools())
}

// ClientScopePreview computes the effective scope a client WOULD have under a
// hypothetical server/tool allow-list, intersected with the live tool surface,
// without mutating any installed policy (read-only). It backs the per-client
// "what changes" preview the Stack Access Lens shows before a commit.
//
// servers and tools are tri-state allow-lists matching the PUT /scope contract:
// a nil tools slice preserves the client's currently-configured tool allow-list
// (so a server-only draft never appears to clobber an operator-authored tool
// list), while a non-nil tools slice replaces it. A listed client's scope
// depends only on its own profile, so simulating one profile in isolation is
// faithful to what enforcement would compute after the write.
func (g *Gateway) ClientScopePreview(accessID string, servers, tools []string) ClientScopeResult {
	key := NormalizeClientID(accessID)
	if tools == nil {
		if _, saved, listed := g.clientAccessPolicy().profileAllowLists(key); listed {
			tools = saved
		}
	}
	spec := &ClientAccessSpec{
		Profiles: map[string]ClientProfileSpec{
			key: {Servers: servers, Tools: tools},
		},
	}
	return NewClientAccessPolicy(spec).scopeResult(key, g.router.CatalogTools())
}

// CatalogToolNames returns every prefixed tool name on the live surface,
// unscoped. The scope preview uses its length as the "of N tools" denominator.
func (g *Gateway) CatalogToolNames() []string {
	tools := g.router.CatalogTools()
	names := make([]string, 0, len(tools))
	for _, t := range tools {
		names = append(names, t.Name)
	}
	return names
}

// DefaultOutputFormat returns the gateway-level default output format.
// Empty means the json default.
func (g *Gateway) DefaultOutputFormat() string {
	if g == nil {
		return ""
	}
	g.mu.RLock()
	defer g.mu.RUnlock()
	return g.defaultOutputFormat
}

// MaxToolResultBytes returns the configured result cap. Zero means the default.
func (g *Gateway) MaxToolResultBytes() int {
	if g == nil {
		return 0
	}
	g.mu.RLock()
	defer g.mu.RUnlock()
	return g.maxToolResultBytes
}

// SetDefaultOutputFormat sets the gateway-level default output format.
func (g *Gateway) SetDefaultOutputFormat(format string) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.defaultOutputFormat = format
}

// SetMaxToolResultBytes sets the maximum tool result size in bytes before truncation.
// When set to 0, the default of 65536 (64KB) is used.
func (g *Gateway) SetMaxToolResultBytes(n int) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.maxToolResultBytes = n
}

// SetTokenCounter sets the token counter used for format savings calculation.
func (g *Gateway) SetTokenCounter(counter token.Counter) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.tokenCounter = counter
}

// SetFormatSavingsRecorder sets the recorder for format savings metrics.
func (g *Gateway) SetFormatSavingsRecorder(recorder FormatSavingsRecorder) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.formatSavingsRecorder = recorder
}

// SetSchemaVerifier wires in a SchemaVerifier for TOFU schema pinning.
// action must be "warn" (default) or "block". Leaving block mode, or
// installing a nil verifier, releases every schema-pin hold and starts a
// listen loop for each server whose hold was actually released and that has
// a pickable replica. Notification runs after g.mu is released. Must not be
// called with g.mu or pendingMu held: the listen start takes pendingMu.
//
// Verification paths read schemaVerifier without g.mu. Call this before
// those paths run. A later action change uses SetPinAction, which does not
// replace the verifier.
func (g *Gateway) SetSchemaVerifier(sv SchemaVerifier, action string) {
	g.mu.Lock()
	g.schemaVerifier = sv
	if action == "block" {
		g.pinAction = "block"
	} else {
		g.pinAction = "warn"
	}
	clear := action != "block" || sv == nil
	g.mu.Unlock()
	if clear {
		g.clearAllPinHolds()
	}
}

// SetPinAction changes the drift action without replacing the verifier.
// "block" holds drifted servers. Any other value is warn and releases every
// schema-pin hold, then starts a listen loop for each server whose hold was
// actually released and that has a pickable replica. Notification runs after
// g.mu is released. Must not be called with g.mu or pendingMu held.
func (g *Gateway) SetPinAction(action string) {
	g.mu.Lock()
	if action == "block" {
		g.pinAction = "block"
	} else {
		g.pinAction = "warn"
	}
	clear := g.pinAction != "block"
	g.mu.Unlock()
	if clear {
		g.clearAllPinHolds()
	}
}

// PinAction returns the drift action, "warn" or "block". An unset action is warn.
func (g *Gateway) PinAction() string {
	g.mu.RLock()
	defer g.mu.RUnlock()
	if g.pinAction == "block" {
		return "block"
	}
	return "warn"
}

// SchemaVerifier returns the wired TOFU schema verifier, or nil when schema
// pinning is not installed. Exposed so callers and tests can confirm whether
// the gateway is enforcing pinning.
func (g *Gateway) SchemaVerifier() SchemaVerifier {
	g.mu.RLock()
	defer g.mu.RUnlock()
	return g.schemaVerifier
}

// ResetServerPins clears the stored pin record for serverName, if the wired
// SchemaVerifier also implements PinResetter. Called before re-registering a
// modified server during hot reload so the next VerifyOrPin re-pins from scratch
// rather than flagging config-driven tool changes as drift.
func (g *Gateway) ResetServerPins(serverName string) error {
	g.mu.RLock()
	sv := g.schemaVerifier
	g.mu.RUnlock()
	if sv == nil {
		return nil
	}
	if r, ok := sv.(PinResetter); ok {
		return r.ResetServerPins(serverName)
	}
	return nil
}

// UnblockServer clears the schema-pin hold on serverName. A change notifies
// connected clients.
func (g *Gateway) UnblockServer(serverName string) {
	g.setServerPinHeld(serverName, false)
}

// ServerPinHeld reports whether name is held for schema-pin approval.
func (g *Gateway) ServerPinHeld(name string) bool {
	return g.serverBlocked(name)
}

// setServerPinHeld sets or clears the schema-pin hold for name. It reports
// whether the value changed. A change notifies list-change subscribers after
// blockedMu is released. Safe to call while pendingMu is held: trigger only
// arms a timer. Do not call it while g.mu is held.
func (g *Gateway) setServerPinHeld(name string, held bool) bool {
	if name == "" {
		return false
	}
	g.blockedMu.Lock()
	was := g.blockedServers[name]
	if held == was {
		g.blockedMu.Unlock()
		return false
	}
	if held {
		if g.blockedServers == nil {
			g.blockedServers = make(map[string]bool)
		}
		g.blockedServers[name] = true
	} else {
		delete(g.blockedServers, name)
	}
	g.blockedMu.Unlock()
	g.notifyPinHoldChanged(name)
	return true
}

// notifyPinHoldChanged re-fingerprints tool lists and, when replica 0
// declares them, prompt and resource lists. Those marks share one arm so
// the flush snapshot that carries the tool change also carries the prompt
// and resource changes. Health is not consulted: an unhealthy replica
// still declares capabilities, and this read must not advance the dispatch
// cursor. A server that is not in the router still gets the tool trigger.
func (g *Gateway) notifyPinHoldChanged(name string) {
	if g.listChanges == nil {
		return
	}
	var prompts, resources bool
	if client := surfaceClient(g.router.GetReplicaSet(name)); client != nil {
		prompts = declares(client, wantsPrompts)
		resources = declares(client, wantsResources)
	}
	g.listChanges.triggerSurface(name, prompts, resources)
}

// surfaceClient returns replica 0's client. Client lists and schema-pin
// decisions read this client, matching toolsOf, and do not consult health
// or advance the dispatch cursor. A set with no replicas returns nil.
func surfaceClient(set *ReplicaSet) AgentClient {
	if set == nil {
		return nil
	}
	reps := set.Replicas()
	if len(reps) == 0 || reps[0] == nil {
		return nil
	}
	return reps[0].Client()
}

// hasPickableReplica reports whether any replica would be chosen by Pick.
// It does not advance the dispatch cursor.
func hasPickableReplica(set *ReplicaSet) bool {
	if set == nil {
		return false
	}
	for _, rep := range set.Replicas() {
		if rep != nil && rep.Healthy() && rep.executionEligible() && rep.Client() != nil {
			return true
		}
	}
	return false
}

// clearAllPinHolds releases every schema-pin hold. Names are snapshotted so
// notification does not run under blockedMu. A server whose hold was actually
// released, and that has a pickable replica, gets the listen stream a held
// registration skipped. Must not be called with pendingMu or g.mu held.
func (g *Gateway) clearAllPinHolds() {
	g.blockedMu.RLock()
	names := make([]string, 0, len(g.blockedServers))
	for name := range g.blockedServers {
		names = append(names, name)
	}
	g.blockedMu.RUnlock()
	sort.Strings(names)
	released := make([]string, 0, len(names))
	for _, name := range names {
		if g.setServerPinHeld(name, false) {
			released = append(released, name)
		}
	}
	for _, name := range released {
		g.startListenAfterPinRelease(name, true)
	}
}

// startListenAfterPinRelease opens a listen stream when a hold was actually
// released and a replica can be picked. Must not be called with pendingMu or
// g.mu held.
func (g *Gateway) startListenAfterPinRelease(name string, released bool) {
	if !released || !hasPickableReplica(g.router.GetReplicaSet(name)) {
		return
	}
	g.startListenLoopIfAbsent(name)
}

// pinningEnabledForServer reports whether schema pinning should run for serverName.
// Returns false if schemaVerifier is nil, or if the server's PinSchemas field is explicitly false.
func (g *Gateway) pinningEnabledForServer(serverName string) bool {
	if g.schemaVerifier == nil {
		return false
	}
	g.mu.RLock()
	cfg, ok := g.serverMeta[serverName]
	g.mu.RUnlock()
	if ok && cfg.PinSchemas != nil {
		return *cfg.PinSchemas
	}
	return true
}

// handlePinDrift applies the drift policy for one verification. block is the
// action read once for that verification; this method does not read pinAction.
// verifiedClean is true only when the verifier returned no drifts and no held
// additions. A clean verification clears a hold in either mode and reports
// whether one was actually released. Drifts or held additions set the hold in
// block mode. A removed tool is not an argument here and never holds. A
// verification error must not reach here. Must not refresh the router or
// start a listen loop: registration and replica recovery call this with
// pendingMu held. The caller starts the listen loop after releasing that lock.
func (g *Gateway) handlePinDrift(serverName string, drifts []SchemaDrift, added []SchemaAddition, block bool, verifiedClean bool) bool {
	if len(drifts) == 0 && len(added) == 0 {
		if !verifiedClean {
			return false
		}
		released := g.setServerPinHeld(serverName, false)
		if released {
			g.logger.Info("schema pin hold released", "server", serverName)
		}
		return released
	}
	if len(drifts) > 0 {
		g.logger.Warn("schema drift detected",
			"server", serverName,
			"modified", len(drifts))
		for _, d := range drifts {
			// change_kinds names what moved; without it a schema-only drift
			// logs two identical description strings.
			g.logger.Warn("tool modified",
				"server", serverName,
				"tool", d.Name,
				"change_kinds", strings.Join(d.ChangeKinds, ","),
				"old_description", d.OldDescription,
				"new_description", d.NewDescription)
			logPinFindings(g, serverName, "drifted", d.Name, d.Findings)
		}
	}
	for _, a := range added {
		g.logger.Warn("added tool held pending schema approval",
			"server", serverName,
			"tool", a.Name)
		logPinFindings(g, serverName, "added", a.Name, a.Findings)
	}
	if block {
		g.setServerPinHeld(serverName, true)
		g.logger.Warn("server blocked pending schema approval",
			"server", serverName,
			"hint", "run 'gridctl pins approve "+serverName+"' to resume")
	} else if len(drifts) > 0 {
		g.logger.Warn("run 'gridctl pins approve "+serverName+"' to accept these changes or investigate the server",
			"server", serverName)
	}
	return false
}

// logPinFindings logs warn and critical findings. kind is "drifted" or
// "added" and names the tool in the message.
func logPinFindings(g *Gateway, serverName, kind, tool string, findings []ToolFinding) {
	for _, f := range findings {
		if f.Severity != "warn" && f.Severity != "critical" {
			continue
		}
		g.logger.Warn("poisoning heuristic flagged "+kind+" tool",
			"server", serverName,
			"tool", tool,
			"code", f.Code,
			"severity", f.Severity,
			"field", f.Field,
			"finding", f.Message)
	}
}

// clientVisibleTools returns AggregatedTools minus tools of servers held for
// schema-pin approval. The fast path returns the router snapshot unchanged
// when nothing is held. Operator surfaces keep the full inventory and must
// not call this.
func (g *Gateway) clientVisibleTools() []Tool {
	if !g.anyServerPinHeld() {
		return g.router.AggregatedTools()
	}
	tools := g.router.AggregatedTools()
	out := make([]Tool, 0, len(tools))
	for _, tool := range tools {
		server, _, err := ParsePrefixedTool(tool.Name)
		if err == nil && g.serverBlocked(server) {
			continue
		}
		out = append(out, tool)
	}
	return out
}

func (g *Gateway) anyServerPinHeld() bool {
	g.blockedMu.RLock()
	defer g.blockedMu.RUnlock()
	return len(g.blockedServers) > 0
}

// PinSurfaceTools reads the list clients would see without a hold: replica
// zero regardless of health, or the primed tool cache at zero replicas.
func (g *Gateway) PinSurfaceTools(name string) ([]Tool, bool) {
	set := g.router.GetReplicaSet(name)
	if client := surfaceClient(set); client != nil {
		return client.Tools(), true
	}
	if set == nil || set.Size() != 0 {
		return nil, false
	}
	tools := set.CachedTools()
	return tools, len(tools) > 0
}

// ReverifyServerPins verifies the listed surface, including the cache at
// zero replicas. Disabled pinning, a missing surface, or a verifier error
// leaves the hold unchanged. A release can start a listen loop for a
// pickable replica. Must not be called with pendingMu held.
func (g *Gateway) ReverifyServerPins(ctx context.Context, name string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if !g.pinningEnabledForServer(name) {
		return nil
	}
	unlock := g.lockPinVerification(name)
	tools, ok := g.PinSurfaceTools(name)
	if !ok {
		unlock()
		return nil
	}
	released, err := g.finishPinVerification(name, tools)
	unlock()
	if err != nil {
		return err
	}
	// A failed Pick still advances the cursor and cannot open a stream.
	// Skip that call when no replica is pickable; approve of a later
	// healthy server starts the loop.
	g.startListenAfterPinRelease(name, released)
	return nil
}

// resolveOutputFormat returns the output format for the given server.
// Resolution order: server format > gateway default > "json".
func (g *Gateway) resolveOutputFormat(serverName string) string {
	g.mu.RLock()
	defer g.mu.RUnlock()
	if meta, ok := g.serverMeta[serverName]; ok && meta.OutputFormat != "" {
		return meta.OutputFormat
	}
	if g.defaultOutputFormat != "" {
		return g.defaultOutputFormat
	}
	return "json"
}

// CodeModeStatus returns the code mode status string ("off" or "on").
func (g *Gateway) CodeModeStatus() string {
	g.mu.RLock()
	defer g.mu.RUnlock()
	if g.codeModeStr == "" {
		return "off"
	}
	return g.codeModeStr
}

// Router returns the tool router.
func (g *Gateway) Router() *Router {
	return g.router
}

// Sessions returns the session manager.
func (g *Gateway) Sessions() *SessionManager {
	return g.sessions
}

// SessionCount returns the number of active sessions.
func (g *Gateway) SessionCount() int {
	return g.sessions.Count()
}

// StartCleanup starts periodic session cleanup. Call Close() to stop.
func (g *Gateway) StartCleanup(ctx context.Context) {
	ctx, g.cancel = context.WithCancel(ctx)
	go func() {
		ticker := time.NewTicker(5 * time.Minute)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				removed := g.sessions.Cleanup(30 * time.Minute)
				if removed > 0 {
					g.logger.Info("cleaned up stale sessions", "removed", removed)
				}
			}
		}
	}()
}

// StartHealthMonitor starts periodic health checking for all registered MCP servers.
// It runs alongside StartCleanup and stops when the gateway context is cancelled.
// Pending registrations (servers that failed to register with a retryable
// error) are scanned once immediately — RegisterAll completes before the
// monitor starts, so a server that came up during the initial ready wait
// does not sit out a full ticker interval — and then on every tick.
func (g *Gateway) StartHealthMonitor(ctx context.Context, interval time.Duration) {
	go func() {
		g.retryPendingRegistrations(ctx)
		ticker := time.NewTicker(interval)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				g.checkHealth(ctx)
				g.retryPendingRegistrations(ctx)
			}
		}
	}()
}

// retryPendingRegistrations launches one attempt goroutine per pending
// registration that is not already in flight and whose backoff window has
// elapsed. Attempts run detached so a slow connect cannot starve health
// checks; ctx is the gateway run context (never a per-attempt timeout —
// a deadline here would flow into exec.CommandContext and kill a
// successfully started process/SSH child; see probePendingEndpoint for the
// bounded reachability check).
func (g *Gateway) retryPendingRegistrations(ctx context.Context) {
	if ctx.Err() != nil {
		return
	}
	type job struct {
		name   string
		policy string
		cfgs   []MCPServerConfig
		gen    uint64
	}
	now := time.Now()
	var jobs []job
	g.pendingMu.Lock()
	for name, pe := range g.pending {
		if pe.inFlight || !pe.backoff.ShouldTry(now) {
			continue
		}
		pe.inFlight = true
		jobs = append(jobs, job{name: name, policy: pe.policy, cfgs: pe.cfgs, gen: g.regGen[name]})
	}
	g.pendingMu.Unlock()
	for _, j := range jobs {
		go g.attemptPendingRegistration(ctx, j.name, j.policy, j.cfgs, j.gen)
	}
}

// attemptPendingRegistration runs one retry for a pending server: a short
// reachability probe (HTTP/SSE only), then a full registration attempt
// guarded by the captured generation so it can never resurrect a server
// that was unregistered or replaced while the attempt was in flight.
func (g *Gateway) attemptPendingRegistration(ctx context.Context, name, policy string, cfgs []MCPServerConfig, gen uint64) {
	defer func() {
		g.pendingMu.Lock()
		if pe := g.pending[name]; pe != nil {
			pe.inFlight = false
		}
		g.pendingMu.Unlock()
	}()

	// A pending stdio container (typically a failed docker restart) can
	// only converge if its container is running again; connecting to a
	// stopped container fails forever. Restart it first, best-effort,
	// gated by the same backoff as the connect attempt.
	for i := range cfgs {
		c := cfgs[i]
		if c.Transport != TransportStdio || c.External || c.LocalProcess || c.SSH || c.OpenAPI ||
			c.ContainerID == "" || g.dockerCli == nil {
			continue
		}
		if err := g.restartManagedContainer(ctx, name, c.ContainerID, stdioContainerStopTimeout, c.Execution, c.ExecutionBeforeStart); err != nil {
			g.advancePendingBackoff(name, err)
			return
		}
	}

	if err := g.probePendingEndpoint(ctx, cfgs[0]); err != nil {
		if isAuthError(err) {
			// The endpoint is reachable but wants authorization now: stop
			// retrying (the OAuth flow owns needs-auth recovery) and record
			// the state so status stays truthful.
			g.dropPending(name)
			g.RecordRegistrationFailure(name, err)
			return
		}
		g.advancePendingBackoff(name, err)
		return
	}

	err := g.registerReplicaSet(ctx, name, policy, cfgs, gen)
	if err != nil {
		if errors.Is(err, errStaleRegistration) {
			return
		}
		g.advancePendingBackoff(name, err)
		g.RecordRegistrationFailure(name, err)
		return
	}
	g.logger.Info("MCP server registered after retry", "name", name)
}

// applyDownstreamHeaders installs static headers independently of the auth
// source so brokered servers still receive them. Auth is applied later, on
// the request, and wins a same-name collision.
func applyDownstreamHeaders(client *Client, cfg MCPServerConfig) {
	if len(cfg.Headers) > 0 {
		client.SetExtraHeaders(cfg.Headers)
	}
	if cfg.HeaderSource != nil {
		client.SetHeaderSource(cfg.HeaderSource)
	} else if hs := StaticHeaderSourceFor(cfg.Auth); hs != nil {
		client.SetHeaderSource(hs)
	}
}

// probePendingEndpoint pings an HTTP/SSE endpoint once with a short deadline
// before a full retry attempt. Non-HTTP transports skip the probe: their
// registration attempts fail fast on their own. The deadline lives on a
// dedicated probe context that never reaches buildAgentClient, so it cannot
// kill a spawned child process.
func (g *Gateway) probePendingEndpoint(ctx context.Context, cfg MCPServerConfig) error {
	if cfg.OpenAPI || cfg.LocalProcess || cfg.SSH || cfg.Transport == TransportStdio {
		return nil
	}
	probeCtx, cancel := context.WithTimeout(ctx, pendingProbeTimeout)
	defer cancel()
	probe := NewClient(cfg.Name, cfg.Endpoint)
	probe.SetLogger(g.logger.With("server", cfg.Name))
	if cfg.Transport == TransportSSE && (cfg.ProtocolGeneration == "" || cfg.ProtocolGeneration == GenerationAuto) {
		probe.SetGenerationPin(GenerationHandshake)
	}
	applyDownstreamHeaders(probe, cfg)
	defer closeAgentClient(probe)
	return probe.Ping(probeCtx)
}

// advancePendingBackoff records a failed retry against the entry's backoff.
func (g *Gateway) advancePendingBackoff(name string, err error) {
	g.pendingMu.Lock()
	pe := g.pending[name]
	var delay time.Duration
	if pe != nil {
		delay = pe.backoff.Advance(time.Now())
	}
	g.pendingMu.Unlock()
	if pe != nil {
		g.logger.Debug("registration retry failed", "name", name, "error", err, "next_retry_in", delay.Round(time.Millisecond))
	}
}

// dropPending removes the pending entry for name without touching the
// registration generation.
func (g *Gateway) dropPending(name string) {
	g.pendingMu.Lock()
	delete(g.pending, name)
	g.pendingMu.Unlock()
}

// pendingSnapshot returns a copy of the pending entry's policy and configs,
// and whether one exists. The entry itself is left in place; an explicit
// registration for the name deletes it and bumps the generation.
func (g *Gateway) pendingSnapshot(name string) (string, []MCPServerConfig, bool) {
	g.pendingMu.Lock()
	defer g.pendingMu.Unlock()
	pe := g.pending[name]
	if pe == nil {
		return "", nil, false
	}
	cfgs := make([]MCPServerConfig, len(pe.cfgs))
	copy(cfgs, pe.cfgs)
	return pe.policy, cfgs, true
}

// notePendingRegistrationFailure records a failed registration for retry.
// Auth failures are excluded (the OAuth OnAuthorized hook re-drives those,
// and retrying without a grant is futile), terminal config errors are
// excluded (they fail identically every time), caller cancellation does
// not create an entry (an aborted apply or shutdown is not a server-down
// condition) but also does not remove one, and a name whose ready-failure
// cleanup removed the backing container is excluded (the stored endpoint
// can never converge). An existing entry keeps its backoff state and takes
// on the caller's configs, so retries always attempt the latest shape.
func (g *Gateway) notePendingRegistrationFailure(name, policy string, cfgs []MCPServerConfig, err error) {
	g.pendingMu.Lock()
	defer g.pendingMu.Unlock()
	if g.cleanupRan[name] {
		delete(g.cleanupRan, name)
		delete(g.pending, name)
		return
	}
	if err == nil || errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return
	}
	if isAuthError(err) || isTerminalRegistrationError(err) {
		// These fail the same way on every attempt; an entry left over from
		// an earlier retryable failure must not keep looping on them.
		delete(g.pending, name)
		return
	}
	if pe, exists := g.pending[name]; exists {
		pe.policy = policy
		pe.cfgs = cfgs
		return
	}
	g.pending[name] = &pendingRegistration{policy: policy, cfgs: cfgs, backoff: &backoffState{}}
	g.logger.Info("MCP server registration will be retried", "name", name)
}

// checkHealth pings every replica of every registered MCP server and updates
// per-replica health state plus a per-server rollup. Replicas that implement
// Reconnectable are restarted on failure, gated by an exponential backoff so
// a crashing replica does not spin.
func (g *Gateway) checkHealth(ctx context.Context) {
	for _, set := range g.router.ReplicaSets() {
		name := set.Name()

		// Only check sets that have server metadata (actual MCP servers,
		// not the registry or other non-MCP routed clients).
		g.mu.RLock()
		_, isMCPServer := g.serverMeta[name]
		g.mu.RUnlock()
		if !isMCPServer {
			continue
		}

		for _, replica := range set.Replicas() {
			g.checkReplicaHealth(ctx, name, set, replica)
		}
		g.recomputeRollup(name, set)
	}
}

// inspectContainerExit records why a container stopped after a failed ping.
// It does not hold healthMu. A running container, a client that cannot
// inspect, or an inspect error leaves the result nil.
func inspectContainerExit(ctx context.Context, logger *slog.Logger, client AgentClient, pingErr error) (*ContainerExit, error) {
	if pingErr == nil {
		return nil, nil
	}
	inspector, ok := client.(containerInspector)
	if !ok {
		return nil, nil
	}
	inspectCtx, cancel := context.WithTimeout(ctx, containerInspectTimeout)
	defer cancel()
	exit, err := inspector.InspectContainer(inspectCtx)
	if err != nil {
		if logger != nil {
			logger.Debug("container inspect failed", "error", err)
		}
		return nil, err
	}
	return exit, nil
}

// checkReplicaHealth runs one health cycle for a single replica: ping, update
// per-replica status, and optionally trigger a backoff-gated Reconnect.
func (g *Gateway) checkReplicaHealth(ctx context.Context, serverName string, set *ReplicaSet, replica *Replica) {
	client := replica.Client()
	pingable, ok := client.(Pingable)
	if !ok {
		// Not pingable (e.g. pure HTTP without ping) — treat as healthy and
		// let tool calls surface real failures. Keep the replica in rotation.
		return
	}

	logger := logging.WithReplicaID(g.logger, replica.ID())
	now := time.Now()
	err := pingable.Ping(ctx)
	exit, inspectErr := inspectContainerExit(ctx, logger, client, err)

	g.healthMu.Lock()
	prev := g.replicaStatusLocked(serverName, replica.ID())
	status := &HealthStatus{
		Healthy:   err == nil,
		LastCheck: now,
	}
	if err == nil {
		status.LastHealthy = now
		if prev != nil && !prev.Healthy {
			logger.Info("MCP server recovered", "name", serverName)
		}
	} else {
		status.Error = err.Error()
		var previous *ContainerExit
		if prev != nil {
			previous = prev.Exit
		}
		status.Exit = retainCreatedExit(previous, exit)
		if prev != nil {
			status.LastHealthy = prev.LastHealthy
		}
		if prev == nil || prev.Healthy {
			logger.Warn("MCP server unhealthy", "name", serverName, "error", err)
		}
	}
	g.setReplicaStatusLocked(serverName, replica.ID(), status)
	g.healthMu.Unlock()

	if err == nil {
		replica.SetHealthy(true)
		replica.Restart().Reset()
		replica.ClearRestartExhausted()
		return
	}

	// A broker-managed auth failure that survived the transport's silent
	// refresh-retry means the authorization itself is gone: surface
	// needs-auth (the actionable state) alongside the unhealthy marker.
	// Raw challenges from non-broker servers stay plain unhealthy.
	var needsAuth *NeedsAuthError
	if errors.As(err, &needsAuth) {
		g.markNeedsAuthIfNew(serverName, "authorization required")
	}

	// Unhealthy: exclude from dispatch and try to restart if eligible.
	replica.SetHealthy(false)

	if replica.RestartExhausted() {
		g.rewriteReplicaError(serverName, replica.ID(), replica.RestartExhaustedReason())
		return
	}
	if missingContainer(inspectErr) {
		g.markRestartTerminal(serverName, replica, removedContainerReason)
		return
	}

	rc, reconnectable := client.(Reconnectable)
	if !reconnectable {
		return
	}
	if !replica.Restart().ShouldTry(now) {
		// Still in backoff window; wait for next check.
		return
	}

	restartedContainer := false
	if g.shouldRestartExitedContainer(serverName, client, exit) {
		cfg := g.serverMetaCopy(serverName)
		if reason, refuse := restartRefusal(cfg.RestartPolicy, serverName, exit, replica.ContainerRestarts()); refuse {
			g.markRestartTerminal(serverName, replica, reason)
			return
		}
		restarts := replica.AddContainerRestart()
		if execClient, ok := client.(*executionClient); ok {
			if execClient.config.ExecutionBeforeStart == nil || execClient.config.ContainerID == "" || g.dockerCli == nil {
				g.noteContainerRestartFailure(logger, serverName, replica, exit, now, fmt.Errorf("execution: replica recovery admission unavailable"))
				return
			}
			g.restartHardenedFromMonitor(ctx, logger, serverName, set, replica, execClient, exit, restarts, now)
			return
		}
		if restartErr := g.restartPlainContainer(ctx, serverName, containerIDOf(client)); restartErr != nil {
			if missingContainer(restartErr) {
				// Inspect saw the container, then ContainerRestart reported
				// it gone. This is the inspect-then-restart race, not a
				// removal observed before the tick.
				g.markRestartTerminal(serverName, replica, removedContainerReason)
				return
			}
			g.noteContainerRestartFailure(logger, serverName, replica, exit, now, restartErr)
			return
		}
		restartedContainer = true
	}

	logger.Info("attempting reconnection", "name", serverName)
	if reconnErr := rc.Reconnect(ctx); reconnErr != nil {
		delay := replica.Restart().Advance(now)
		if exit != nil {
			logger.Warn("reconnection failed", "name", serverName, "error", reconnErr, "next_retry_in", delay, "exit_code", exit.Code, "oom_killed", exit.OOMKilled)
		} else {
			logger.Warn("reconnection failed", "name", serverName, "error", reconnErr, "next_retry_in", delay)
		}
		return
	}

	// Verify tool pins before the reconnected source returns to rotation.
	// A clean verification can release a hold. The listen stream that a held
	// registration skipped starts after the replica is healthy again, on both
	// exits below. Must not run while pendingMu is held.
	released, _ := g.verifyClientPins(ctx, serverName, client)

	if restartedContainer {
		g.recordContainerRestartSuccess(logger, serverName, replica, exit, replica.ContainerRestarts())
		g.startListenAfterPinRelease(serverName, released)
		return
	}

	// Reconnect succeeded — back in rotation.
	replica.Restart().Reset()
	replica.SetHealthy(true)
	replica.MarkStarted(time.Now())

	g.healthMu.Lock()
	g.setReplicaStatusLocked(serverName, replica.ID(), &HealthStatus{
		Healthy:     true,
		LastCheck:   time.Now(),
		LastHealthy: time.Now(),
	})
	g.healthMu.Unlock()

	g.router.RefreshTools()
	g.startListenAfterPinRelease(serverName, released)
	logger.Info("MCP server reconnected", "name", serverName)
}

// replicaStatusLocked returns the stored replica health. Callers must hold
// g.healthMu (read or write).
func (g *Gateway) replicaStatusLocked(serverName string, replicaID int) *HealthStatus {
	if g.replicaHealth == nil {
		return nil
	}
	m := g.replicaHealth[serverName]
	if m == nil {
		return nil
	}
	return m[replicaID]
}

// setReplicaStatusLocked stores replica health. Callers must hold g.healthMu
// (write).
func (g *Gateway) setReplicaStatusLocked(serverName string, replicaID int, status *HealthStatus) {
	m := g.replicaHealth[serverName]
	if m == nil {
		m = make(map[int]*HealthStatus)
		g.replicaHealth[serverName] = m
	}
	m[replicaID] = status
}

// recomputeRollup updates the per-server rollup HealthStatus from the latest
// per-replica statuses. The rollup is healthy when at least one replica is
// healthy; error is the most recent replica error otherwise.
func (g *Gateway) recomputeRollup(serverName string, set *ReplicaSet) {
	g.healthMu.Lock()
	defer g.healthMu.Unlock()

	anyHealthy := false
	sawAny := false
	var lastCheck, lastHealthy time.Time
	var lastErr string
	for _, r := range set.Replicas() {
		s := g.replicaStatusLocked(serverName, r.ID())
		if s == nil {
			continue
		}
		sawAny = true
		if s.LastCheck.After(lastCheck) {
			lastCheck = s.LastCheck
		}
		if s.LastHealthy.After(lastHealthy) {
			lastHealthy = s.LastHealthy
		}
		if s.Healthy {
			anyHealthy = true
		} else if s.Error != "" {
			lastErr = s.Error
		}
	}

	// Non-pingable replicas produce no status; don't fabricate a rollup for them.
	// When the set is empty (scale-to-zero) the prior rollup must be cleared so a
	// stale Unhealthy entry from before the reap does not persist forever.
	if !sawAny {
		delete(g.health, serverName)
		delete(g.replicaHealth, serverName)
		return
	}

	rollup := &HealthStatus{
		Healthy:     anyHealthy,
		LastCheck:   lastCheck,
		LastHealthy: lastHealthy,
	}
	if !anyHealthy {
		rollup.Error = lastErr
	}
	g.health[serverName] = rollup
}

// GetHealthStatus returns the health status for a named MCP server.
// Returns nil if no health data is available.
func (g *Gateway) GetHealthStatus(name string) *HealthStatus {
	g.healthMu.RLock()
	defer g.healthMu.RUnlock()
	return g.health[name]
}

// ReplicaStatuses returns per-replica status for the named server, ordered by
// replica id. Returns nil if the server is not registered.
func (g *Gateway) ReplicaStatuses(serverName string) []ReplicaStatus {
	set := g.router.GetReplicaSet(serverName)
	if set == nil {
		return nil
	}
	replicas := set.Replicas()
	out := make([]ReplicaStatus, 0, len(replicas))

	// Snapshot per-replica health under the lock so later iteration cannot
	// race with the health monitor's concurrent writes to replicaHealth[...].
	replicaHealthSnap := make(map[int]HealthStatus, len(replicas))
	g.healthMu.RLock()
	if m := g.replicaHealth[serverName]; m != nil {
		for id, hs := range m {
			if hs != nil {
				replicaHealthSnap[id] = *hs
			}
		}
	}
	g.healthMu.RUnlock()

	g.mu.RLock()
	meta, hasMeta := g.serverMeta[serverName]
	g.mu.RUnlock()
	policy := ""
	if hasMeta && isManagedStdio(meta) && g.GetAutoscaler(serverName) == nil {
		policy = displayRestartPolicy(meta.RestartPolicy)
	}

	for _, r := range replicas {
		rs := ReplicaStatus{
			ReplicaID:         r.ID(),
			Healthy:           r.Healthy(),
			InFlight:          r.InFlight(),
			StartedAt:         r.StartedAt(),
			RestartPolicy:     policy,
			RestartExhausted:  r.RestartExhausted(),
			ContainerRestarts: r.ContainerRestarts(),
		}
		attempts := r.Restart().Attempts()
		if source, ok := r.Client().(interface{ ExecutionReport() *execution.Report }); ok {
			rs.Execution = source.ExecutionReport()
			if rs.Execution != nil && rs.Execution.Mode == "hardened" {
				rs.ContainerID = rs.Execution.Instance
			}
		}
		rs.RestartAttempts = attempts
		if nextAt := r.Restart().NextAt(); !nextAt.IsZero() {
			t := nextAt
			rs.NextRetryAt = &t
		}
		if hs, ok := replicaHealthSnap[r.ID()]; ok {
			if !hs.LastCheck.IsZero() {
				t := hs.LastCheck
				rs.LastCheck = &t
			}
			if !hs.LastHealthy.IsZero() {
				t := hs.LastHealthy
				rs.LastHealthy = &t
			}
			rs.LastError = hs.Error
			if hs.Exit != nil {
				copied := *hs.Exit
				rs.Exit = &copied
			}
		}
		switch client := r.Client().(type) {
		case *ProcessClient:
			rs.PID = client.PID()
		case *StdioClient:
			rs.ContainerID = client.ContainerID()
		}
		rs.State = replicaStateString(rs.Healthy, rs.RestartExhausted, attempts > 0)
		out = append(out, rs)
	}
	return out
}

// replicaStateString maps a replica's health flag and restart-attempt counter
// to a short state label: "healthy", "restarting" (unhealthy but currently
// backing off a retry), or "unhealthy" (unhealthy with no retry pending).
// An exhausted restart budget stays "unhealthy" even when attempts > 0.
func replicaStateString(healthy, exhausted, hasAttempts bool) string {
	switch {
	case healthy:
		return "healthy"
	case exhausted:
		return "unhealthy"
	case hasAttempts:
		return "restarting"
	default:
		return "unhealthy"
	}
}

// Close stops the cleanup goroutine and closes all agent client connections.
func (g *Gateway) Close() {
	if g.lifeCancel != nil {
		g.lifeCancel()
	}
	if g.listChanges != nil {
		g.listChanges.close()
	}
	g.cancelListenLoops()
	if g.listeners != nil {
		g.listeners.CloseAll()
	}
	g.stopDownstreamRefreshTimers()

	if g.cancel != nil {
		g.cancel()
	}

	for _, client := range g.router.Clients() {
		if closer, ok := client.(io.Closer); ok {
			closer.Close()
		}
	}
	// A refresh already past its context checks can still verify pins and
	// write the pin store. Wait so nothing writes after Close returns.
	g.downstreamRefreshes.Wait()
}

// ServerInfo returns the gateway server info.
func (g *Gateway) ServerInfo() ServerInfo {
	g.mu.RLock()
	defer g.mu.RUnlock()
	return g.serverInfo
}

// RegisterMCPServer registers and initializes a single-replica MCP server.
// Equivalent to RegisterMCPReplicaSet with one config and round-robin policy.
func (g *Gateway) RegisterMCPServer(ctx context.Context, cfg MCPServerConfig) error {
	return g.RegisterMCPReplicaSet(ctx, cfg.Name, ReplicaPolicyRoundRobin, []MCPServerConfig{cfg})
}

// RegisterAutoscaler registers an autoscaled replica set for an MCP server.
// The Spawner owns replica provisioning; the gateway only stores metadata and
// wires the scaler into the router. A synchronous Tick tries to seed Min +
// WarmPool replicas before returning. When IdleToZero is enabled and both
// Min and WarmPool are zero, the first tool call triggers a cold start instead.
func (g *Gateway) RegisterAutoscaler(ctx context.Context, template MCPServerConfig, policy string, spawner Spawner, autoscale AutoscalePolicy) error {
	if template.Name == "" {
		return fmt.Errorf("register autoscaler: empty name")
	}
	if spawner == nil {
		return fmt.Errorf("register autoscaler %s: nil spawner", template.Name)
	}
	if autoscale.Max < 1 {
		return fmt.Errorf("register autoscaler %s: invalid policy (max=%d)", template.Name, autoscale.Max)
	}
	if policy == "" {
		policy = ReplicaPolicyRoundRobin
	}

	// Register metadata up front so pinningEnabledForServer and health
	// check iteration both recognise this as an MCP server.
	func() {
		g.mu.Lock()
		defer g.mu.Unlock()
		g.serverMeta[template.Name] = template
	}()

	set := NewReplicaSet(template.Name, policy, nil)
	g.router.AddReplicaSet(set)

	scaler := NewAutoscaler(template.Name, set, spawner, autoscale, g.logger)
	if g.pinningEnabledForServer(template.Name) {
		scaler.admit = g.admitSpawn
	}
	g.autoMu.Lock()
	g.autoscalers[template.Name] = scaler
	g.autoMu.Unlock()

	// Seed initial replicas synchronously so the set is warm before the
	// first incoming tool call. Idle-to-zero with Min=0 and no warm pool
	// intentionally stays cold until a tool call triggers the cold-start spawn.
	skipInitialTick := autoscale.IdleToZero && autoscale.Min == 0 && autoscale.WarmPool == 0
	if !skipInitialTick {
		if _, err := scaler.Tick(ctx, time.Now()); err != nil {
			g.logger.Warn("initial autoscaler tick failed",
				"server", template.Name, "error", err)
			// Do not fail the whole registration — the next periodic tick
			// will retry; warm_pool ensures the cooldown doesn't block us.
		}
	}

	if len(set.Replicas()) > 0 {
		g.scheduleResourceIndex(template.Name)
	}
	g.logger.Info("registered autoscaled MCP server",
		"name", template.Name,
		"min", autoscale.Min,
		"max", autoscale.Max,
		"target_in_flight", autoscale.TargetInFlight,
		"warm_pool", autoscale.WarmPool,
		"idle_to_zero", autoscale.IdleToZero,
	)
	return nil
}

// GetAutoscaler returns the autoscaler registered for serverName, or nil if
// the server is not autoscaled.
func (g *Gateway) GetAutoscaler(serverName string) *Autoscaler {
	g.autoMu.RLock()
	defer g.autoMu.RUnlock()
	return g.autoscalers[serverName]
}

// Autoscalers returns a snapshot slice of every registered autoscaler, sorted
// by server name for deterministic iteration in the tick loop.
func (g *Gateway) Autoscalers() []*Autoscaler {
	g.autoMu.RLock()
	names := make([]string, 0, len(g.autoscalers))
	for n := range g.autoscalers {
		names = append(names, n)
	}
	g.autoMu.RUnlock()
	sort.Strings(names)

	g.autoMu.RLock()
	defer g.autoMu.RUnlock()
	out := make([]*Autoscaler, 0, len(names))
	for _, n := range names {
		if s, ok := g.autoscalers[n]; ok {
			out = append(out, s)
		}
	}
	return out
}

// StartAutoscaler launches a background goroutine that ticks every registered
// autoscaler on the given interval. Cancelling ctx stops the loop. Safe to
// call alongside StartHealthMonitor and StartCleanup.
func (g *Gateway) StartAutoscaler(ctx context.Context, interval time.Duration) {
	if interval <= 0 {
		interval = DefaultAutoscalerInterval
	}
	go func() {
		ticker := time.NewTicker(interval)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case now := <-ticker.C:
				for _, a := range g.Autoscalers() {
					if _, err := a.Tick(ctx, now); err != nil {
						g.logger.Debug("autoscaler tick error",
							"server", a.Name(), "error", err)
					}
				}
			}
		}
	}()
}

// RegisterMCPReplicaSet initializes one AgentClient per config and registers
// them as a single replica set under the given server name. All configs must
// be for the same logical server (same Name, same transport, same tool list);
// only the per-replica runtime handles (ContainerID / Endpoint) should differ.
// For len(cfgs) == 1 this is byte-identical to the old single-client path.
//
// Partial-startup tolerance: if some replicas fail to initialize, the server
// is still registered with the successful ones. The call only returns an
// error when every replica failed, or when the single-replica case fails
// (in which case the caller sees the same error shape as before).
func (g *Gateway) RegisterMCPReplicaSet(ctx context.Context, name, policy string, cfgs []MCPServerConfig) error {
	// An explicit registration takes ownership of the name: bump the
	// generation so any in-flight pending retry aborts before committing.
	// An existing pending entry is deliberately left in place — it is
	// deleted on successful commit, and kept (with refreshed configs) on
	// failure so a cancelled caller (e.g. a restart whose request context
	// died mid-wait) does not permanently exit the retry loop.
	g.pendingMu.Lock()
	g.regGen[name]++
	g.cancelListenLoopLocked(name)
	// Record the kind before the attempt. A failed or needs-auth server
	// has no serverMeta, and ResolveExpectedRegistration drops the
	// declaration, so this is what Status reads until unregister.
	// registerReplicaSet must not rewrite it: a stale retry would
	// otherwise replace a newer explicit registration's record.
	if len(cfgs) > 0 {
		if g.registrationKinds == nil {
			g.registrationKinds = make(map[string]registrationKind)
		}
		g.registrationKinds[name] = registrationKindFromConfig(name, cfgs[0])
	} else {
		delete(g.registrationKinds, name)
	}
	g.pendingMu.Unlock()
	return g.registerReplicaSet(ctx, name, policy, cfgs, 0)
}

// registrationKindFromConfig copies the kind fields Status uses for a
// server that has not committed.
func registrationKindFromConfig(name string, cfg MCPServerConfig) registrationKind {
	return registrationKind{
		ExpectedRegistration: ExpectedRegistration{
			Name:         name,
			Transport:    cfg.Transport,
			External:     cfg.External,
			LocalProcess: cfg.LocalProcess,
			SSH:          cfg.SSH,
			OpenAPI:      cfg.OpenAPI,
		},
		Endpoint: cfg.Endpoint,
	}
}

// registerReplicaSet is the shared registration body. gen == 0 marks an
// explicit registration; a non-zero gen marks a pending-registration retry,
// which only commits while the per-name generation still matches the value
// captured at launch (errStaleRegistration otherwise).
func (g *Gateway) registerReplicaSet(ctx context.Context, name, policy string, cfgs []MCPServerConfig, gen uint64) error {
	if len(cfgs) == 0 {
		return fmt.Errorf("register %s: no replica configs", name)
	}
	if gen != 0 && !g.registrationGenIs(name, gen) {
		return errStaleRegistration
	}
	start := time.Now()
	clients := make([]AgentClient, 0, len(cfgs))
	var firstErr error
	for i := range cfgs {
		client, err := g.buildAgentClient(ctx, cfgs[i])
		if err != nil {
			if firstErr == nil {
				firstErr = err
			}
			if len(cfgs) > 1 {
				g.logger.Warn("replica registration failed; skipping", "name", name, "replica", i, "error", err)
				continue
			}
			g.notePendingRegistrationFailure(name, policy, cfgs, err)
			return err
		}
		clients = append(clients, client)
	}
	if len(clients) == 0 {
		err := fmt.Errorf("register %s: all %d replicas failed: %w", name, len(cfgs), firstErr)
		g.notePendingRegistrationFailure(name, policy, cfgs, err)
		return err
	}

	// Commit. For retry attempts the generation check must be atomic with
	// the meta/router writes, so the whole section runs under pendingMu: a
	// concurrent unregister or explicit re-registration bumps the generation
	// first and the stale attempt closes its clients instead of committing.
	g.pendingMu.Lock()
	if gen != 0 && g.regGen[name] != gen {
		g.pendingMu.Unlock()
		for _, c := range clients {
			closeAgentClient(c)
		}
		return errStaleRegistration
	}
	delete(g.pending, name)
	delete(g.cleanupRan, name)

	// Store metadata before pin check so pinningEnabledForServer can read PinSchemas.
	// For a replica set, we store cfgs[0] as canonical — all replicas share the
	// same logical config modulo per-replica runtime handles.
	canonical := cfgs[0]
	canonical.Name = name
	func() {
		g.mu.Lock()
		defer g.mu.Unlock()
		g.serverMeta[name] = canonical
	}()

	// Schema pinning: verify or pin on first registration. Pins are per-server
	// (not per-replica); all replicas should expose the same tools.
	_, _ = g.verifyClientPins(ctx, name, clients[0])

	// A concurrent commit for the same name can land between a caller's
	// decision to register and this point (a manual restart of a pending
	// server racing the background retry). AddReplicaSet replaces silently,
	// so collect the replaced set's clients and close them instead of
	// leaking them — for process transports an orphaned set means an
	// orphaned child. Closing happens after the unlock: a process close can
	// block for seconds and must not extend the pendingMu critical section.
	var replaced []*Replica
	if old := g.router.GetReplicaSet(name); old != nil {
		replaced = old.Replicas()
	}
	g.router.AddReplicaSet(NewReplicaSet(name, policy, clients))
	g.router.RefreshTools()
	regGen := g.regGen[name]
	g.pendingMu.Unlock()
	g.lintAlwaysExpose()
	for _, r := range replaced {
		closeAgentClient(r.Client())
	}

	// Success clears the pre-listen declaration, any recorded failure, and
	// stale needs-auth state gateway-side. Resolving here, after the commit
	// unlock, keeps /ready at 503 between the serverMeta write and
	// AddReplicaSet. recordOutcome only covers controller callers; the retry
	// path has no controller in the loop.
	g.resolveExpected(name)
	g.ClearRegistrationFailure(name)
	if st, ok := g.ServerAuthState(name); ok && st.Status == AuthStatusNeedsAuth {
		g.ClearServerAuthState(name)
	}

	g.logger.Info("registered MCP server", "name", name, "transport", cfgs[0].Transport, "replicas", len(clients), "tools", len(clients[0].Tools()), "duration", time.Since(start))
	g.scheduleResourceIndex(name)
	if g.listChanges != nil {
		if declares(clients[0], wantsPrompts) {
			g.listChanges.triggerPrompts(name)
		}
		if declares(clients[0], wantsResources) {
			g.listChanges.triggerResources(name)
		}
	}
	// Block mode holds the server before this point and withholds its tools,
	// prompts, and resources from client lists. A drifted registration stays
	// registered so calls fail closed, but it must not open a listen stream
	// that would deliver the unapproved list. Approve, reset, a clean
	// verification on reconnect or replica recovery, and leaving block mode
	// start the loop when they release the hold.
	if !g.serverBlocked(name) {
		g.startListenLoop(name, regGen)
	}
	return nil
}

func (g *Gateway) serverBlocked(name string) bool {
	g.blockedMu.RLock()
	defer g.blockedMu.RUnlock()
	return g.blockedServers[name]
}

// registrationGenIs reports whether the per-name registration generation
// currently equals gen.
func (g *Gateway) registrationGenIs(name string, gen uint64) bool {
	g.pendingMu.Lock()
	defer g.pendingMu.Unlock()
	return g.regGen[name] == gen
}

// BuildAgentClient creates, connects, and initializes an AgentClient from a
// single MCPServerConfig. Callers compose server metadata, health, and routing
// separately. Exported so Spawner implementations
// in pkg/controller can reuse the transport switch rather than duplicating it.
// Successful process clients outlive the operation context and must be closed
// by their owner. Cancellation during construction terminates the child.
func (g *Gateway) BuildAgentClient(ctx context.Context, cfg MCPServerConfig) (AgentClient, error) {
	return g.buildAgentClient(ctx, cfg)
}

// buildAgentClient creates, connects, and initializes an AgentClient from a
// single MCPServerConfig. It does NOT touch serverMeta, pins, health, or the
// router — callers compose that separately.
func (g *Gateway) buildAgentClient(ctx context.Context, cfg MCPServerConfig) (result AgentClient, buildErr error) {
	defer func() {
		if buildErr != nil && cfg.Execution != nil {
			g.RecordExecutionFailure(cfg.Name, cfg.ExecutionRequested, buildErr)
		}
	}()
	var ownedProcess *ProcessClient
	var stopProcessCancellation func() bool
	defer func() {
		if ownedProcess == nil {
			return
		}
		if stopProcessCancellation != nil && !stopProcessCancellation() && buildErr == nil {
			buildErr = ctx.Err()
		}
		if buildErr != nil {
			buildErr = errors.Join(buildErr, ownedProcess.Close())
			result = nil
		}
	}()
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if cfg.Execution != nil && !cfg.LocalProcess {
		if cfg.External || cfg.SSH || cfg.OpenAPI || cfg.ExecutionCheck == nil {
			return nil, terminalRegistration(fmt.Errorf("execution: required admission unavailable"))
		}
		if _, err := cfg.ExecutionCheck(ctx); err != nil {
			return nil, err
		}
	}
	g.logger.Info("connecting to MCP server", "name", cfg.Name, "transport", cfg.Transport)

	var agentClient AgentClient
	clientLogger := g.logger.With("server", cfg.Name)

	// Handle OpenAPI servers
	if cfg.OpenAPI {
		if cfg.OpenAPIConfig == nil {
			return nil, terminalRegistration(fmt.Errorf("OpenAPI config required for OpenAPI server %s", cfg.Name))
		}
		openAPIClient, err := NewOpenAPIClient(cfg.Name, cfg.OpenAPIConfig)
		if err != nil {
			return nil, terminalRegistration(fmt.Errorf("creating OpenAPI client %s: %w", cfg.Name, err))
		}
		openAPIClient.SetLogger(clientLogger)
		openAPIClient.SetPingTimeout(cfg.PingTimeout)
		if len(cfg.Tools) > 0 {
			openAPIClient.SetToolWhitelist(cfg.Tools)
		}
		agentClient = openAPIClient
	} else if cfg.SSH {
		// Handle SSH servers (they use stdio over SSH)
		sshCommand := buildSSHCommand(cfg)
		processClient := NewProcessClient(cfg.Name, sshCommand, cfg.WorkDir, cfg.Env)
		processClient.remote = true
		processClient.SetLogger(clientLogger)
		processClient.SetPingTimeout(cfg.PingTimeout)
		if len(cfg.Tools) > 0 {
			processClient.SetToolWhitelist(cfg.Tools)
		}
		ownedProcess = processClient
		var connectErr error
		stopProcessCancellation, connectErr = processClient.connectOwned(ctx)
		if err := connectErr; err != nil {
			return nil, fmt.Errorf("starting SSH process %s: %w", cfg.Name, err)
		}
		agentClient = processClient
	} else if cfg.LocalProcess {
		// Handle local process servers (they use stdio but not Docker)
		contract, err := execution.ResolveExecution(execution.Server{Command: cfg.Command, Local: true, Execution: cfg.Execution})
		if err != nil {
			return nil, err
		}
		processClient := newProcessClient(cfg.Name, cfg.Command, cfg.WorkDir, cfg.Env, contract)
		processClient.SetLogger(clientLogger)
		processClient.SetPingTimeout(cfg.PingTimeout)
		if len(cfg.Tools) > 0 {
			processClient.SetToolWhitelist(cfg.Tools)
		}
		ownedProcess = processClient
		var connectErr error
		stopProcessCancellation, connectErr = processClient.connectOwned(ctx)
		if err := connectErr; err != nil {
			return nil, fmt.Errorf("starting process %s: %w", cfg.Name, err)
		}
		agentClient = processClient
	} else {
		switch cfg.Transport {
		case TransportStdio:
			if g.dockerCli == nil {
				return nil, terminalRegistration(fmt.Errorf("docker client not set for stdio transport"))
			}
			stdioClient := NewStdioClient(cfg.Name, cfg.ContainerID, g.dockerCli)
			stdioClient.SetLogger(clientLogger)
			stdioClient.SetPingTimeout(cfg.PingTimeout)
			if len(cfg.Tools) > 0 {
				stdioClient.SetToolWhitelist(cfg.Tools)
			}
			if err := stdioClient.Connect(ctx); err != nil {
				return nil, fmt.Errorf("connecting to container: %w", err)
			}
			agentClient = stdioClient
		case TransportSSE:
			// SSE transport - uses same HTTP client which handles text/event-stream responses
			httpClient := NewClient(cfg.Name, cfg.Endpoint)
			httpClient.SetLogger(clientLogger)
			httpClient.SetPingTimeout(cfg.PingTimeout)
			// The stateless generation removed the SSE shape entirely, so
			// an SSE endpoint can never answer the discover probe; skip
			// straight to the handshake unless the operator pinned
			// otherwise.
			if cfg.ProtocolGeneration == "" || cfg.ProtocolGeneration == GenerationAuto {
				httpClient.SetGenerationPin(GenerationHandshake)
			}
			applyDownstreamHeaders(httpClient, cfg)
			if len(cfg.Tools) > 0 {
				httpClient.SetToolWhitelist(cfg.Tools)
			}
			// Wait for MCP server to be ready with retries
			if err := g.waitForHTTPServer(ctx, httpClient, cfg.ReadyTimeout); err != nil {
				g.handleReadyFailure(ctx, cfg, err)
				return nil, fmt.Errorf("MCP server %s not ready: %w", cfg.Name, err)
			}
			agentClient = httpClient
		case TransportHTTP, "": // Default to HTTP
			httpClient := NewClient(cfg.Name, cfg.Endpoint)
			httpClient.SetLogger(clientLogger)
			httpClient.SetPingTimeout(cfg.PingTimeout)
			applyDownstreamHeaders(httpClient, cfg)
			if len(cfg.Tools) > 0 {
				httpClient.SetToolWhitelist(cfg.Tools)
			}
			// Wait for MCP server to be ready with retries
			if err := g.waitForHTTPServer(ctx, httpClient, cfg.ReadyTimeout); err != nil {
				g.handleReadyFailure(ctx, cfg, err)
				return nil, fmt.Errorf("MCP server %s not ready: %w", cfg.Name, err)
			}
			agentClient = httpClient
		default:
			return nil, terminalRegistration(fmt.Errorf("unknown transport: %s", cfg.Transport))
		}
	}

	// Apply the operator's protocol_generation pin before era
	// resolution. The OpenAPI adapter speaks no MCP wire protocol and
	// has no pin to honor.
	if cfg.ProtocolGeneration != "" {
		if pinner, ok := agentClient.(interface{ SetGenerationPin(string) }); ok {
			pinner.SetGenerationPin(cfg.ProtocolGeneration)
		}
	}
	if len(cfg.ProtocolExtensions) > 0 {
		if setter, ok := agentClient.(interface{ SetProtocolExtensions([]string) }); ok {
			setter.SetProtocolExtensions(cfg.ProtocolExtensions)
		}
	}

	// Initialize MCP connection. Close the client on failure: for stdio,
	// process, and SSH transports Connect() has already spawned a child that
	// would otherwise be orphaned (a downstream server rejected for an
	// unsupported protocol version fails here deterministically on every
	// retry).
	if err := agentClient.Initialize(ctx); err != nil {
		closeAgentClient(agentClient)
		if cfg.Execution != nil {
			return nil, &executionPhaseError{phase: "initialize", cause: err}
		}
		return nil, fmt.Errorf("initializing MCP server %s: %w", cfg.Name, err)
	}

	// Fetch tools (will be filtered by whitelist if set)
	if err := agentClient.RefreshTools(ctx); err != nil {
		closeAgentClient(agentClient)
		if cfg.Execution != nil {
			return nil, &executionPhaseError{phase: "discovery", cause: err}
		}
		return nil, fmt.Errorf("fetching tools from %s: %w", cfg.Name, err)
	}

	if hook, ok := agentClient.(interface{ setListChangedHandler(func()) }); ok {
		name := cfg.Name
		hook.setListChangedHandler(func() {
			g.scheduleDownstreamToolRefresh(name)
		})
	}
	// Install before the executionClient wrap. That wrapper embeds
	// AgentClient and does not forward this unexported setter. The
	// epoch is this registration. A later retire bumps it, so a call
	// still inside the stamp cannot recreate the entry, including
	// after the name is registered again.
	if hook, ok := agentClient.(interface{ setCapabilityStripHandler(func([]string)) }); ok {
		name := cfg.Name
		epoch := g.stripEpochFor(name)
		hook.setCapabilityStripHandler(func(stripped []string) {
			g.recordStrippedForEpoch(name, epoch, stripped)
		})
	}
	if hook, ok := agentClient.(interface{ setPromptsChangedHandler(func()) }); ok {
		name := cfg.Name
		hook.setPromptsChangedHandler(func() {
			if g.listChanges != nil {
				g.listChanges.triggerPrompts(name)
			}
		})
	}
	if hook, ok := agentClient.(interface{ setResourcesChangedHandler(func()) }); ok {
		name := cfg.Name
		hook.setResourcesChangedHandler(func() {
			g.reindexResources(name)
		})
	}
	if cfg.ExecutionCheck != nil {
		guarded := &executionClient{AgentClient: agentClient, check: cfg.ExecutionCheck, config: cfg}
		if err := guarded.admit(ctx); err != nil {
			closeAgentClient(agentClient)
			return nil, err
		}
		return guarded, nil
	}
	return agentClient, nil
}

// closeAgentClient releases a client's transport resources when registration
// fails partway. Best-effort: not every transport implements Close.
func closeAgentClient(client AgentClient) {
	if closer, ok := client.(interface{ Close() error }); ok {
		_ = closer.Close()
	}
}

// SetServerMeta stores metadata for an MCP server without connecting to it.
// This is used by tests and by internal registration paths that manage
// their own client connections.
func (g *Gateway) SetServerMeta(cfg MCPServerConfig) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.serverMeta[cfg.Name] = cfg
}

// UnregisterMCPServer removes an MCP server from the gateway.
func (g *Gateway) UnregisterMCPServer(name string) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	if err := g.UnregisterMCPServerContext(ctx, name); err != nil {
		g.logger.Warn("MCP server cleanup failed", "server", name, "error", err)
	}
}

// UnregisterMCPServerContext withdraws routing, retires scaling, and closes every
// owned client. A retired process client cannot be revived by stale recovery.
func (g *Gateway) UnregisterMCPServerContext(ctx context.Context, name string) error {
	// Take ownership before any teardown: bump the generation and drop
	// retry state under pendingMu first. In this order an in-flight retry
	// commit either finishes before this blocks on pendingMu (and its
	// registration is torn down just below), or observes the bumped
	// generation and aborts. The reverse order lets a commit re-add the
	// server between the teardown and the bump.
	g.pendingMu.Lock()
	g.regGen[name]++
	g.cancelListenLoopLocked(name)
	delete(g.registrationKinds, name)
	delete(g.pending, name)
	delete(g.awaiting, name)
	delete(g.cleanupRan, name)
	set := g.router.GetReplicaSet(name)
	var promptDecl, resourceDecl bool
	var memberTools []string
	if client := surfaceClient(set); client != nil {
		promptDecl = declares(client, wantsPrompts)
		resourceDecl = declares(client, wantsResources)
		if promptDecl || resourceDecl {
			memberTools = g.router.ServerToolNames(name)
		}
	}
	// Remove the client before clearing the hold. Lists do not take
	// pendingMu, so clearing first would serve unapproved definitions until
	// RemoveClient. Prompt and resource removal is notified from the
	// declarations captured above. Both calls finish before pendingMu is
	// released, so a reused name does not inherit the hold.
	g.router.RemoveClient(name)
	g.setServerPinHeld(name, false)
	if set != nil {
		set.retire()
	}
	g.autoMu.Lock()
	scaler := g.autoscalers[name]
	delete(g.autoscalers, name)
	g.autoMu.Unlock()
	g.mu.Lock()
	delete(g.serverMeta, name)
	g.mu.Unlock()
	g.retireStripEpoch(name)
	g.ClearRegistrationFailure(name)
	// Auth state follows the same lifecycle as registration failures:
	// without this, a removed server would keep a ghost needs-auth row in
	// Status() (stored grants are unaffected; they are keyed by resource
	// URL, not server name).
	g.ClearServerAuthState(name)
	g.pendingMu.Unlock()
	g.router.RefreshTools()
	if g.listChanges != nil {
		if promptDecl {
			g.listChanges.noteRemoved(name, true, false, memberTools)
		}
		if resourceDecl {
			g.listChanges.noteRemoved(name, false, true, memberTools)
		}
	}
	var cleanupErrors []error
	if scaler != nil {
		if err := scaler.retire(ctx); err != nil {
			cleanupErrors = append(cleanupErrors, fmt.Errorf("autoscaler retirement: %w", err))
		}
		if set == nil {
			set = scaler.Set()
		}
	}
	if set != nil {
		replicas := set.Replicas()
		closed := make(chan error, len(replicas))
		for _, replica := range replicas {
			go func(client AgentClient) {
				if retireable, ok := client.(interface{ retire() error }); ok {
					closed <- retireable.retire()
					return
				}
				if closer, ok := client.(io.Closer); ok {
					closed <- closer.Close()
					return
				}
				closed <- nil
			}(replica.Client())
		}
		for range replicas {
			select {
			case err := <-closed:
				if err != nil {
					cleanupErrors = append(cleanupErrors, err)
				}
			case <-ctx.Done():
				g.clearStrippedCapabilities(name)
				return errors.Join(append(cleanupErrors, ctx.Err())...)
			}
		}
	}
	g.clearStrippedCapabilities(name)
	return errors.Join(cleanupErrors...)
}

// ExpectedRegistration is a server the gateway must attempt before /ready
// can return 200. Kind flags are copied onto the transient Status row so a
// client labels the server correctly while the handshake is in flight.
// Healthy and RegistrationFailed stay unset on that row.
type ExpectedRegistration struct {
	Name         string
	Transport    Transport
	External     bool
	LocalProcess bool
	SSH          bool
	OpenAPI      bool
}

// ExpectRegistration records servers that must be attempted before /ready
// returns 200. A later declaration for the same name replaces the earlier
// one. Empty names are ignored.
func (g *Gateway) ExpectRegistration(decls ...ExpectedRegistration) {
	g.pendingMu.Lock()
	defer g.pendingMu.Unlock()
	if g.awaiting == nil {
		g.awaiting = make(map[string]ExpectedRegistration)
	}
	for _, decl := range decls {
		if decl.Name == "" {
			continue
		}
		g.awaiting[decl.Name] = decl
	}
}

// AwaitingRegistration returns the sorted names still awaiting registration.
// The slice is empty, never nil, when none are outstanding.
func (g *Gateway) AwaitingRegistration() []string {
	g.pendingMu.Lock()
	defer g.pendingMu.Unlock()
	names := make([]string, 0, len(g.awaiting))
	for name := range g.awaiting {
		names = append(names, name)
	}
	sort.Strings(names)
	return names
}

// ResolveExpectedRegistration marks a declared registration as attempted.
// It is a no-op when the name was never declared. Callers must not hold
// pendingMu, regFailMu, or mu.
func (g *Gateway) ResolveExpectedRegistration(name string) {
	g.resolveExpected(name)
}

// resolveExpected drops one declaration. The caller must not hold pendingMu,
// regFailMu, or mu: this takes pendingMu itself. UnregisterMCPServerContext
// deletes inline instead, because it already holds pendingMu.
func (g *Gateway) resolveExpected(name string) {
	g.pendingMu.Lock()
	delete(g.awaiting, name)
	g.pendingMu.Unlock()
}

// RecordRegistrationFailure records why a server could not be registered so
// Status() surfaces it instead of silently omitting the server. A later
// attempt overwrites the entry; success or unregistration clears it.
//
// Broker-managed auth failures (NeedsAuthError: the server has an OAuth
// auth block and no usable grant) are routed to the needs-auth state
// instead: a server waiting on user authorization is actionable, not
// broken, and 'gridctl auth login' fixes it. A raw challenge from a server
// the broker does not manage (wrong static bearer token, or a server with
// no auth block at all) stays a registration failure — pointing such users
// at auth login would dead-end, since the broker has no configuration for
// the server — with a hint naming the stack.yaml fix.
func (g *Gateway) RecordRegistrationFailure(name string, err error) {
	if name == "" || err == nil {
		return
	}
	var needsAuth *NeedsAuthError
	if errors.As(err, &needsAuth) {
		g.markNeedsAuthIfNew(name, "authorization required")
		g.ClearRegistrationFailure(name)
		return
	}
	msg := err.Error()
	var authErr *AuthRequiredError
	if errors.As(err, &authErr) {
		if _, managed := g.ServerAuthState(name); managed {
			msg = managedChallenge(authErr.Status).Error()
		} else {
			msg += "; if this server requires OAuth, add 'auth: {type: oauth}' to it in stack.yaml"
		}
	}
	g.regFailMu.Lock()
	g.registrationFailures[name] = msg
	g.regFailMu.Unlock()
}

// ExecutionFailure returns the desired execution report retained after a
// failed replacement, including a replacement that landed in needs-auth.
// Nil means no report was recorded.
func (g *Gateway) ExecutionFailure(name string) *execution.Report {
	if g == nil {
		return nil
	}
	g.regFailMu.RLock()
	defer g.regFailMu.RUnlock()
	return g.executionFailures[name]
}

// RecordExecutionFailure retains accepted desired intent after failed replacement.
func (g *Gateway) RecordExecutionFailure(name string, desired *execution.Report, err error) {
	g.RecordRegistrationFailure(name, err)
	g.regFailMu.Lock()
	defer g.regFailMu.Unlock()
	if g.executionFailures == nil {
		g.executionFailures = map[string]*execution.Report{}
	}
	g.executionFailures[name] = desired
}

// isAuthError reports whether err (anywhere in its chain) is an auth
// challenge from the transport or a missing-grant error from the broker.
// Both mean "reachable but unauthorized", which readiness waits abort on.
func isAuthError(err error) bool {
	var authErr *AuthRequiredError
	var needsAuth *NeedsAuthError
	return errors.As(err, &authErr) || errors.As(err, &needsAuth)
}

// markNeedsAuthIfNew transitions a server to needs-auth unless it is
// already there; an existing entry usually carries a more specific reason
// from the broker (e.g. "authorization expired") that must not be
// overwritten with a generic one.
func (g *Gateway) markNeedsAuthIfNew(name, reason string) {
	if st, ok := g.ServerAuthState(name); ok && st.Status == AuthStatusNeedsAuth {
		return
	}
	g.SetServerAuthState(name, ServerAuthState{Status: AuthStatusNeedsAuth, Error: reason})
}

// SetServerAuthState records downstream authorization state for a server.
func (g *Gateway) SetServerAuthState(name string, st ServerAuthState) {
	if name == "" {
		return
	}
	g.authStateMu.Lock()
	g.authState[name] = st
	g.authStateMu.Unlock()
}

// ServerAuthState returns the recorded downstream authorization state for a
// server and whether one exists.
func (g *Gateway) ServerAuthState(name string) (ServerAuthState, bool) {
	g.authStateMu.RLock()
	st, ok := g.authState[name]
	g.authStateMu.RUnlock()
	return st, ok
}

// ClearServerAuthState removes the recorded downstream authorization state.
func (g *Gateway) ClearServerAuthState(name string) {
	g.authStateMu.Lock()
	delete(g.authState, name)
	g.authStateMu.Unlock()
}

// ClearRegistrationFailure removes any recorded registration failure for name.
func (g *Gateway) ClearRegistrationFailure(name string) {
	g.regFailMu.Lock()
	delete(g.registrationFailures, name)
	delete(g.executionFailures, name)
	g.regFailMu.Unlock()
}

// ErrUnknownMCPServer is returned by RestartMCPServer for a name the gateway
// has no state for. Wrapped as fmt.Errorf("%w: %s", ErrUnknownMCPServer, name),
// the text stays "unknown MCP server: <name>".
var ErrUnknownMCPServer = errors.New("unknown MCP server")

// NotRegisteredReason classifies a declared server Restart cannot act on.
type NotRegisteredReason string

const (
	NotRegisteredNeedsAuthorization NotRegisteredReason = "needs_authorization"
	NotRegisteredRegistrationFailed NotRegisteredReason = "registration_failed"
	NotRegisteredAuthorized         NotRegisteredReason = "authorized_not_registered"
	NotRegisteredRegistering        NotRegisteredReason = "registering"
)

// defaultNeedsAuthReason is the reason markNeedsAuthIfNew records when the
// broker has no more specific one. Repeating it next to "waiting on
// authorization" stutters, so that message omits it.
const defaultNeedsAuthReason = "authorization required"

// ServerNotRegisteredError is a declared server that is not registered and
// not being retried. Restart leaves it unchanged. Error is one sentence
// naming the state and the next step, and never says the server is unknown
// or that registration will follow.
type ServerNotRegisteredError struct {
	Server string
	Reason NotRegisteredReason
	Detail string
}

func (e *ServerNotRegisteredError) Error() string {
	if e == nil {
		return "MCP server is not registered"
	}
	name := e.Server
	switch e.Reason {
	case NotRegisteredNeedsAuthorization:
		remedy := fmt.Sprintf("run 'gridctl auth login %s' or open the Authorization section in the gridctl UI", name)
		if reason := e.Detail; reason != "" && reason != defaultNeedsAuthReason {
			return fmt.Sprintf("%s is waiting on authorization (%s), and Restart cannot authorize it: %s.", name, reason, remedy)
		}
		return fmt.Sprintf("%s is waiting on authorization, and Restart cannot authorize it: %s.", name, remedy)
	case NotRegisteredRegistrationFailed:
		if e.Detail != "" {
			return fmt.Sprintf("%s failed to register and is not being retried (%s): fix the cause in the stack file and reload, or re-apply the stack.", name, e.Detail)
		}
		return fmt.Sprintf("%s failed to register and is not being retried: fix the cause in the stack file and reload, or re-apply the stack.", name)
	case NotRegisteredAuthorized:
		return fmt.Sprintf("%s is authorized and not registered with the gateway, Restart cannot register it, and if it stays unregistered the recovery is 'gridctl destroy' followed by 'gridctl apply'.", name)
	case NotRegisteredRegistering:
		return fmt.Sprintf("The first registration attempt for %s has not finished, so try again when it has.", name)
	default:
		return fmt.Sprintf("%s is declared but not registered, and Restart cannot register it.", name)
	}
}

// notRegisteredError classifies a name that is declared but not registered,
// in the same order Status builds those rows: recorded failure, then auth
// state, then a first attempt still in flight. Each map is read under its
// own lock, released before the next. A miss returns nil.
func (g *Gateway) notRegisteredError(name string) *ServerNotRegisteredError {
	g.regFailMu.RLock()
	msg, failed := g.registrationFailures[name]
	g.regFailMu.RUnlock()
	if failed {
		return &ServerNotRegisteredError{
			Server: name,
			Reason: NotRegisteredRegistrationFailed,
			Detail: msg,
		}
	}

	if st, ok := g.ServerAuthState(name); ok {
		if st.Status == AuthStatusNeedsAuth {
			return &ServerNotRegisteredError{
				Server: name,
				Reason: NotRegisteredNeedsAuthorization,
				Detail: st.Error,
			}
		}
		return &ServerNotRegisteredError{
			Server: name,
			Reason: NotRegisteredAuthorized,
			Detail: st.Error,
		}
	}

	g.pendingMu.Lock()
	_, waiting := g.awaiting[name]
	g.pendingMu.Unlock()
	if waiting {
		return &ServerNotRegisteredError{
			Server: name,
			Reason: NotRegisteredRegistering,
		}
	}
	return nil
}

// RestartMCPServer restarts an individual MCP server by name.
// It tears down the existing connection, optionally restarts the container
// (for stdio transport), and re-registers the server using its stored config.
// A name the gateway has no state for returns ErrUnknownMCPServer. A declared
// server that is not registered and not being retried returns
// *ServerNotRegisteredError and is left unchanged.
func (g *Gateway) RestartMCPServer(ctx context.Context, name string) error {
	g.mu.RLock()
	cfg, ok := g.serverMeta[name]
	g.mu.RUnlock()
	if !ok {
		// A server whose registration failed retryably has no serverMeta but
		// does have a pending entry; a manual restart is an explicit "try
		// now" and must not 404. A declared server that is not registered
		// and is not being retried returns a typed error naming that state.
		// A name in none of these maps is unknown.
		if policy, cfgs, isPending := g.pendingSnapshot(name); isPending {
			g.logger.Info("restarting pending MCP server", "name", name)
			if err := g.RegisterMCPReplicaSet(ctx, name, policy, cfgs); err != nil {
				err = fmt.Errorf("re-registering MCP server %s: %w", name, err)
				g.RecordRegistrationFailure(name, err)
				return err
			}
			g.logger.Info("MCP server restarted", "name", name)
			return nil
		}
		if notReg := g.notRegisteredError(name); notReg != nil {
			return notReg
		}
		return fmt.Errorf("%w: %s", ErrUnknownMCPServer, name)
	}

	g.logger.Info("restarting MCP server", "name", name, "transport", cfg.Transport)
	if cfg.LocalProcess || cfg.SSH {
		if set := g.router.GetReplicaSet(name); set != nil {
			return g.restartProcessReplicas(ctx, name, set)
		}
		return fmt.Errorf("execution: no current process revision to restart")
	}
	if cfg.Execution != nil && !cfg.LocalProcess {
		if set := g.router.GetReplicaSet(name); set != nil {
			return g.restartExecutionReplicas(ctx, name, set)
		}
		return fmt.Errorf("execution: no current replica revision to restart")
	}

	// Close the existing client connection
	if client := g.router.GetClient(name); client != nil {
		if closer, ok := client.(io.Closer); ok {
			if err := closer.Close(); err != nil {
				g.logger.Warn("error closing MCP server connection", "name", name, "error", err)
			}
		}
	}

	// Unregister from router (removes client + cleans tool registry)
	g.UnregisterMCPServer(name)

	// For stdio (container) transport, restart the Docker container.
	if cfg.Transport == TransportStdio && !cfg.External && !cfg.LocalProcess && !cfg.SSH && !cfg.OpenAPI {
		if err := g.restartManagedContainer(ctx, name, cfg.ContainerID, stdioContainerStopTimeout, cfg.Execution, cfg.ExecutionBeforeStart); err != nil {
			if cfg.Execution != nil && cfg.ExecutionBeforeStart == nil {
				return err
			}
			if isContainerRestartError(err) {
				// The server was already unregistered; record the failure so
				// it does not silently vanish from status and the UI, and
				// keep it retryable so a failed restart is not permanent.
				g.RecordRegistrationFailure(name, err)
				g.notePendingRegistrationFailure(name, ReplicaPolicyRoundRobin, []MCPServerConfig{cfg}, err)
				return err
			}
			g.RecordRegistrationFailure(name, err)
			return err
		}
	}

	// Re-register using stored config (creates new client, initializes MCP, fetches tools)
	if err := g.RegisterMCPServer(ctx, cfg); err != nil {
		err = fmt.Errorf("re-registering MCP server %s: %w", name, err)
		g.RecordRegistrationFailure(name, err)
		return err
	}
	g.clearServerRestartState(name)

	// Update health status to healthy
	g.healthMu.Lock()
	g.health[name] = &HealthStatus{
		Healthy:     true,
		LastCheck:   time.Now(),
		LastHealthy: time.Now(),
	}
	g.healthMu.Unlock()

	g.logger.Info("MCP server restarted", "name", name)
	return nil
}

// logToolCountHint logs an INFO message suggesting code_mode when tool count exceeds 50.
func (g *Gateway) logToolCountHint(toolCount int) {
	if g.toolCountWarned || toolCount <= 50 {
		return
	}
	g.toolCountWarned = true
	g.logger.Info("large tool count detected — consider enabling gateway code_mode to reduce context usage",
		"tool_count", toolCount,
		"hint", "add 'code_mode: on' to gateway config or use --code-mode flag",
	)
}

// handleReadyFailure invokes the configured cleanup callback when the readiness
// wait failed with ErrReadyTimeout. It intentionally runs only on a true
// ready-timeout — context cancellation and other error paths leave the workload
// alone so the caller can decide what to do.
func (g *Gateway) handleReadyFailure(ctx context.Context, cfg MCPServerConfig, waitErr error) {
	if !errors.Is(waitErr, ErrReadyTimeout) || cfg.CleanupOnReadyFailure == nil {
		return
	}
	g.logger.Warn("MCP server failed readiness wait; removing container",
		"name", cfg.Name,
		"ready_timeout", effectiveReadyTimeout(cfg.ReadyTimeout),
	)
	if err := cfg.CleanupOnReadyFailure(ctx); err != nil {
		g.logger.Warn("cleanup after ready timeout failed; orphan may remain",
			"name", cfg.Name, "error", err)
	}
	// The backing container is gone (or at least stopped), so a pending
	// retry of the stored endpoint can never converge. Flag the name so the
	// failure site drops it from retry consideration. The flag, not the
	// closure's presence, is the discriminator: every container HTTP/SSE
	// config carries the closure, including initialize-after-ready failures
	// where the container is still up and retry is worthwhile.
	g.pendingMu.Lock()
	g.cleanupRan[cfg.Name] = true
	g.pendingMu.Unlock()
}

// effectiveReadyTimeout reports the duration waitForHTTPServer will actually use
// for the given config value. Centralised so logs and errors stay consistent.
func effectiveReadyTimeout(configured time.Duration) time.Duration {
	if configured <= 0 {
		return DefaultReadyTimeout
	}
	return configured
}

// waitForHTTPServer waits for an HTTP MCP server to become available.
// timeout <= 0 falls back to DefaultReadyTimeout so callers can pass the
// per-server override straight through without a nil check.
// Returns an error wrapping ErrReadyTimeout on the ready-poll deadline so
// callers can distinguish it from context cancellation.
func (g *Gateway) waitForHTTPServer(ctx context.Context, client *Client, timeout time.Duration) error {
	timeout = effectiveReadyTimeout(timeout)
	start := time.Now()
	ticker := time.NewTicker(DefaultReadyPollInterval)
	defer ticker.Stop()

	timeoutCh := time.After(timeout)

	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-timeoutCh:
			return fmt.Errorf("%w after %s (ready_timeout=%s); set ready_timeout on the server config to wait longer",
				ErrReadyTimeout, time.Since(start).Round(time.Millisecond), timeout)
		case <-ticker.C:
			err := client.Ping(ctx)
			if err == nil {
				g.logger.Debug("MCP server ready", "name", client.Name(), "wait", time.Since(start))
				return nil
			}
			// Polling until the ready timeout would mask an auth challenge
			// or a credential-source failure.
			var source *AuthSourceError
			if isAuthError(err) || errors.As(err, &source) {
				return err
			}
		}
	}
}

// buildInstructions returns the instructions string for the MCP initialize
// response. The string is built from current server metadata and reflects
// whether code mode is active. mode is the already-resolved effective
// discovery mode of the session or request. Returns "" if no MCP servers
// are registered. Full mode returns the historical text byte for byte.
func (g *Gateway) buildInstructions(mode string) string {
	// Get live client data from router first (acquires router lock).
	clients := g.router.Clients()
	toolCounts := make(map[string]int, len(clients))
	for _, c := range clients {
		toolCounts[c.Name()] = len(c.Tools())
	}

	// Read serverMeta and codeModeStr under gateway lock.
	g.mu.RLock()
	isCodeMode := g.codeModeStr == "on"
	mcpServers := make([]string, 0, len(g.serverMeta))
	for name := range g.serverMeta {
		mcpServers = append(mcpServers, name)
	}
	g.mu.RUnlock()

	if len(mcpServers) == 0 {
		return ""
	}

	sort.Strings(mcpServers)
	deferred := mode == DiscoveryDeferred

	if isCodeMode && deferred {
		totalTools := 0
		for _, name := range mcpServers {
			totalTools += toolCounts[name]
		}
		names := strings.Join(mcpServers, ", ")
		return fmt.Sprintf(
			"gridctl is an MCP gateway running in code mode with deferred tool discovery, aggregating tools from %d downstream MCP servers: %s (%d tools total, hidden behind meta-tools to save context). Four meta-tools are exposed: `search` and `execute` for JavaScript composition, and `search_tools` and `call_tool` for direct discovery. Call `search` or `search_tools` first (an empty query lists everything; `search_tools` is paged) before attempting any other operation. Call tools by the exact `name` a search returned, through `execute`, `call_tool`, or directly.",
			len(mcpServers), names, totalTools,
		)
	}

	if isCodeMode {
		totalTools := 0
		for _, name := range mcpServers {
			totalTools += toolCounts[name]
		}
		names := strings.Join(mcpServers, ", ")
		return fmt.Sprintf(
			"gridctl is an MCP gateway running in code mode, aggregating tools from %d downstream MCP servers: %s (%d tools total, hidden behind meta-tools to save context). Two meta-tools are exposed: `search` to discover tools by keyword and `execute` to run JavaScript that calls them via `mcp.callTool(serverName, toolName, args)`. ALWAYS call `search` first (with an empty query to list everything, or a keyword to filter) before attempting any other operation.",
			len(mcpServers), names, totalTools,
		)
	}

	parts := make([]string, len(mcpServers))
	for i, name := range mcpServers {
		parts[i] = fmt.Sprintf("`%s` (%d tools)", name, toolCounts[name])
	}
	if deferred {
		return fmt.Sprintf(
			"gridctl is an MCP gateway aggregating tools from %d downstream MCP servers: %s. Tool discovery is deferred. Two meta-tools are exposed: `search_tools` to find tools and `call_tool` to invoke one. Call `search_tools` first (an empty query lists everything, paged) before attempting any other operation. Call tools by the exact `name` a search returned, through `call_tool` or directly.",
			len(mcpServers), strings.Join(parts, ", "),
		)
	}
	return fmt.Sprintf(
		"gridctl is an MCP gateway aggregating tools from %d downstream MCP servers: %s. Use these tools as the primary way to interact with the underlying systems in this session. Tool names are namespaced as `<server>__<tool>` — always invoke them by their full prefixed name (e.g. `%s__example_tool`). Call `tools/list` to see the full inventory.",
		len(mcpServers), strings.Join(parts, ", "), mcpServers[0],
	)
}

// HandleInitialize handles the initialize request. It creates a new session and
// returns both the result and the session so callers can use the session ID.
//
// accessID is the explicit, link-time-assigned client identifier resolved from
// the connection (the `client` query parameter or X-Gridctl-Client-Id header);
// pass "" when the client declared none so the gateway falls back to the
// normalized clientInfo.name for access scoping.
//
// group is the tool group of the endpoint the client connected through
// (/groups/{name}/mcp); "" for the default /mcp endpoint. The transport
// validates the group exists before calling this.
func (g *Gateway) HandleInitialize(params InitializeParams, accessID, group, discovery string) (*InitializeResult, *Session, error) {
	// Echo the client's requested protocol version when supported, otherwise
	// counter-offer the latest supported version (per the MCP lifecycle spec,
	// the client decides whether to disconnect). Never fail for version reasons.
	protocolVersion := NegotiateProtocolVersion(params.ProtocolVersion)
	session := g.sessions.Create(params.ClientInfo, accessID, group, protocolVersion, discovery)
	_, declared := params.Capabilities.Extensions[SkillsExtensionID]
	return g.finishInitialize(session, protocolVersion, group, declared)
}

// HandleInitializePrincipal is HandleInitialize for a verified OAuth principal.
// declared is the display label. principal is stored verbatim as AccessID.
func (g *Gateway) HandleInitializePrincipal(params InitializeParams, declared, principal, group, discovery string) (*InitializeResult, *Session, error) {
	protocolVersion := NegotiateProtocolVersion(params.ProtocolVersion)
	session := g.sessions.CreatePrincipal(params.ClientInfo, declared, principal, group, protocolVersion, discovery)
	_, skillsDeclared := params.Capabilities.Extensions[SkillsExtensionID]
	return g.finishInitialize(session, protocolVersion, group, skillsDeclared)
}

func (g *Gateway) finishInitialize(session *Session, protocolVersion, group string, skillsDeclared bool) (*InitializeResult, *Session, error) {
	g.sessions.setSkillsExtension(session.ID, skillsDeclared)
	g.sessions.SetToolFingerprint(session.ID, fingerprintTools(g.visibleToolsFor(session.AccessID, session.Group, session.Principal != "", g.effectiveDiscovery(session.Discovery))))

	caps := g.advertisedCapabilities(EraHandshake)
	if skillsDeclared && g.skillProvider() != nil {
		caps.Extensions = map[string]json.RawMessage{SkillsExtensionID: json.RawMessage(`{"directoryRead":true}`)}
	}

	// Group endpoints announce a group-suffixed identity so several linked
	// endpoints of the same gateway are distinguishable in clients that
	// display the server-reported name instead of their own config key.
	info := g.ServerInfo()
	if group != "" {
		info.Name = info.Name + "/" + group
	}
	info.Title = info.Name

	return &InitializeResult{
		ProtocolVersion: protocolVersion,
		ServerInfo:      info,
		Capabilities:    caps,
		Instructions:    g.buildInstructions(g.effectiveDiscovery(session.Discovery)),
	}, session, nil
}

// HandleToolsList returns the composed client-visible list from
// visibleToolsFor: the scoped catalog in full mode, the code-mode pair when
// code mode is on, and search_tools, call_tool, and the pinned set when the
// effective discovery mode is deferred. Servers held for schema-pin approval
// are excluded from the catalog and the pinned set.
func (g *Gateway) HandleToolsList(ctx context.Context) (*ToolsListResult, error) {
	tools := g.visibleToolsFor(
		ClientAccessIDFromContext(ctx),
		GroupFromContext(ctx),
		PrincipalFromContext(ctx) != "",
		g.effectiveDiscovery(discoveryFromContext(ctx)),
	)
	g.logToolCountHint(len(tools))
	if tools == nil {
		// The spec requires an array; a nil slice would marshal as
		// JSON null, which conformance reads as a failed call.
		tools = []Tool{}
	}
	return &ToolsListResult{Tools: tools}, nil
}

// HandleToolsListUnscoped returns the full aggregated tool surface, ignoring
// any per-client access scope and any discovery mode. It backs operator-facing
// informational paths (the web console tool list and the optimize schema-token
// measurement) that must see every tool regardless of client scoping or
// deferred discovery. When code mode is active it returns the code-mode pair.
func (g *Gateway) HandleToolsListUnscoped() (*ToolsListResult, error) {
	g.mu.RLock()
	cm := g.codeMode
	g.mu.RUnlock()

	if cm != nil {
		return cm.ToolsList(), nil
	}
	tools := g.router.AggregatedTools()
	if tools == nil {
		tools = []Tool{}
	}
	return &ToolsListResult{Tools: tools}, nil
}

// HandleToolsCatalog returns the full downstream tool inventory with each
// tool's raw description and input schema, regardless of code mode. It is
// informational only (served to the web console for tool detail); it never
// affects what tools/list exposes to MCP clients — code mode still hides
// downstream tools behind the meta-tools there.
func (g *Gateway) HandleToolsCatalog() (*ToolsListResult, error) {
	return &ToolsListResult{Tools: g.router.CatalogTools()}, nil
}

// HandleToolsCatalogAll is HandleToolsCatalog over the pre-whitelist tool
// set, so the management UI keeps descriptions, schemas, and annotations for
// whitelist-disabled tools. Informational only, same as the filtered catalog.
func (g *Gateway) HandleToolsCatalogAll() (*ToolsListResult, error) {
	return &ToolsListResult{Tools: g.router.AllCatalogTools()}, nil
}

// HandleToolsCall routes a tool call to the appropriate MCP server.
// When code mode is active and the tool is a meta-tool, delegates to code mode.
func (g *Gateway) HandleToolsCall(ctx context.Context, params ToolCallParams) (*ToolCallResult, error) {
	result, _, err := g.dispatchToolsCall(ctx, params, dispatchOptions{})
	return result, err
}

// CallCanonicalTool dispatches a strict canonical-only tool call for the
// management REST/CLI surface. Membership, meta-tools, and aliases are
// enforced inside dispatch after the run attempt starts.
func (g *Gateway) CallCanonicalTool(ctx context.Context, params ToolCallParams) (*ToolCallResult, CallOutcome, error) {
	return g.dispatchToolsCall(ctx, params, dispatchOptions{CanonicalOnly: true})
}

func (g *Gateway) dispatchToolsCall(ctx context.Context, params ToolCallParams, opts dispatchOptions) (*ToolCallResult, CallOutcome, error) {
	// Root span for the whole tool-call handle. Routing, cold start, the
	// downstream client call, and format conversion all nest under it so the
	// buffer finalises one multi-span trace per call. Code-mode inner calls
	// re-enter this function and nest their own root under the outer context.
	tracer := otel.Tracer("gridctl.gateway")
	links := traceLinksFromContext(ctx)
	ctx, rootSpan := tracer.Start(ctx, tracing.SpanNameToolsCall,
		trace.WithSpanKind(trace.SpanKindServer),
		trace.WithLinks(links...))
	// The header link belongs to this request's root only. Code-mode inner
	// calls re-enter dispatch with this context and must not inherit it.
	ctx = withoutTraceLinks(ctx)
	defer rootSpan.End()
	started := time.Now()
	attempt := g.startRunAttempt(ctx, params.Name)
	ctx = attempt.Context()
	defer attempt.Finish()
	state := callState{attempt: attempt}
	if sc := rootSpan.SpanContext(); sc.IsValid() && sc.IsSampled() {
		state.outcome.TraceID = sc.TraceID().String()
	}
	// Strip the server prefix for the tool attribute so early-exit paths
	// (denials, routing failures) still surface the bare tool name; the
	// post-routing re-stamp below uses the resolved name.
	bareTool := params.Name
	if _, tool, err := ParsePrefixedTool(params.Name); err == nil {
		bareTool = tool
	}
	var (
		rpcCode             *int
		downstreamIsError   bool
		resolvedServer      string
		resolvedTool        string
		replicaID           int
		hasReplica          bool
		downstreamAttempted bool
		transport           transportAttrs
		downstreamDur       time.Duration
		usage               ToolCallSummary
		hasUsage            bool
	)
	defer func() {
		g.finishToolCallSpan(ctx, rootSpan, &state, toolCallFinish{
			started:             started,
			requestedName:       params.Name,
			bareTool:            bareTool,
			rpcCode:             rpcCode,
			downstreamIsError:   downstreamIsError,
			resolvedServer:      resolvedServer,
			resolvedTool:        resolvedTool,
			replicaID:           replicaID,
			hasReplica:          hasReplica,
			downstreamAttempted: downstreamAttempted,
			transport:           transport,
			downstreamDur:       downstreamDur,
			usage:               usage,
			hasUsage:            hasUsage,
		})
	}()
	rootAttrs := []attribute.KeyValue{
		attribute.String(string(tracing.AttrMethodName), tracing.MethodToolsCall),
		attribute.String(string(tracing.AttrGenAIOperationName), tracing.OperationExecuteTool),
		attribute.String(string(tracing.AttrGenAIToolName), logging.RedactString(bareTool)),
	}
	if version := upstreamProtocolVersion(ctx); version != "" {
		rootAttrs = append(rootAttrs, attribute.String(string(tracing.AttrProtocolVersion), version))
	}
	tracing.SetAttributesWithAliases(rootSpan, rootAttrs...)

	g.mu.RLock()
	cm := g.codeMode
	g.mu.RUnlock()
	effectiveMode := g.effectiveDiscovery(discoveryFromContext(ctx))
	deferredMeta := effectiveMode == DiscoveryDeferred && isDeferredMetaTool(params.Name)

	// Group sessions resolve exposure-layer names to canonical ones at the
	// dispatch boundary, before anything else runs: everything downstream
	// (scoping, gates, routing, telemetry) sees only canonical names. The
	// code-mode and deferred meta-tools are exempt from membership (they
	// are the group's window, not members of it); sandboxed inner calls
	// re-enter here with the group still on ctx and are enforced normally.
	// Canonical-only callers never establish a group and reject aliases by
	// skipping resolution.
	if !opts.CanonicalOnly {
		if group := GroupFromContext(ctx); group != "" && (cm == nil || !cm.IsMetaTool(params.Name)) && !deferredMeta {
			canonical, ok := g.CurrentGroupPolicy().ResolveAlias(group, params.Name, g.router.HasTool)
			if !ok {
				g.logger.Debug("tool call denied by group membership",
					"group", group, "tool", params.Name)
				state.set(runs.DispositionDenied, runs.StageGroup, runs.ReasonGroupMembership, CompletionNotStarted)
				return &ToolCallResult{
					Content: []Content{NewTextContent(g.groupDenialMessage(ctx, group, params.Name))},
					IsError: true,
				}, state.outcome, nil
			}
			params.Name = canonical
		}
	}

	if !opts.CanonicalOnly && ((cm != nil && cm.IsMetaTool(params.Name)) || deferredMeta) {
		if deferredMeta && (cm == nil || !cm.IsMetaTool(params.Name)) {
			var (
				result *ToolCallResult
				err    error
				reason string
			)
			if params.Name == MetaToolCallTool {
				reason = runs.ReasonCallTool
				result, err = g.handleCallTool(ctx, params)
			} else {
				reason = runs.ReasonSearchTools
				result, err = g.handleSearchTools(ctx, params)
			}
			setDiscoveryOutcome(&state, result, err, reason)
			return result, state.outcome, err
		}
		// Never let an MRTR retry relay leak into sandbox inner calls: the
		// envelope was minted for one specific origin call, not for
		// whatever tools the sandboxed code happens to invoke.
		ctx = stripMRTRRelay(ctx)
		// Inner calls hand decoded results to the sandbox, which cannot
		// poll a task, so they never negotiate Tasks.
		ctx = withCodeModeInner(ctx)
		// Scope the code-mode tool universe to the connecting client. Code mode
		// sources its search/execute surface from the same aggregated tool set
		// as the direct path, so without this filter a scoped client could
		// discover and call denied tools via code mode. Held servers are
		// excluded so a poisoned definition never enters the sandbox.
		allTools := g.scopeToolsForContext(ctx, g.clientVisibleTools())
		// A group session's code-mode universe is the curated, rewritten
		// surface. Renames stay server-prefixed here: the sandbox ACL and
		// its callTool(server, tool) construction both need names that
		// split into a server half.
		if group := GroupFromContext(ctx); group != "" {
			allTools = g.CurrentGroupPolicy().FilterAndRewritePrefixed(group, allTools)
		}
		result, err := cm.HandleCall(ctx, params, g, allTools)
		if err != nil {
			state.set(runs.DispositionToolError, runs.StageCodeMode, runs.ReasonToolError, CompletionUnknown)
		} else if result != nil && (result.RequestState != "" || result.ResultType == ResultTypeInputRequired) {
			state.set(runs.DispositionInputRequired, runs.StageCodeMode, runs.ReasonInputRequired, CompletionInputRequired)
		} else if result != nil && result.IsError {
			state.set(runs.DispositionToolError, runs.StageCodeMode, runs.ReasonToolError, CompletionComplete)
		} else {
			state.set(runs.DispositionCompleted, runs.StageCodeMode, runs.ReasonCodeMode, CompletionComplete)
		}
		return result, state.outcome, err
	}

	// Enforce the per-client access scope before the inventory check, gates,
	// and routing. An out-of-scope caller gets the scope denial, not an
	// unknown-tool error, so a later inventory miss cannot disclose whether
	// a hidden name exists. Denials are logged at debug.
	if !g.clientAllowsToolCall(ctx, params.Name) {
		g.logger.Debug("tool call denied by client access policy",
			"client", ClientAccessIDFromContext(ctx), "tool", params.Name)
		state.set(runs.DispositionDenied, runs.StageScope, runs.ReasonClientScope, CompletionNotStarted)
		return &ToolCallResult{
			Content: []Content{NewTextContent(fmt.Sprintf("Error: tool %q is not in this client's access scope", params.Name))},
			IsError: true,
		}, state.outcome, nil
	}

	// Inventory check for every caller, after scope and before gates.
	// A hidden or unknown name is rejected here so it does not consume a
	// rate-limit token or reach routing, which would cold-start a
	// scaled-to-zero server whose cache already holds the filtered surface.
	// Meta-tools are rejected only for canonical callers. A server with no
	// observed surface yet is not rejected unless its configured tools:
	// whitelist already excludes the bare name, so a visible tool on a
	// never-started idle-to-zero server can still cold-start.
	if g.rejectsUnexposedTool(params.Name, opts.CanonicalOnly) {
		g.logger.Debug("tool call rejected: unknown or hidden by whitelist",
			"tool", params.Name)
		state.set(runs.DispositionRoutingFailed, runs.StageRouting, runs.ReasonUnknownTool, CompletionNotStarted)
		return &ToolCallResult{
			Content:     []Content{NewTextContent("Error: unknown tool")},
			IsError:     true,
			unknownTool: true,
		}, state.outcome, nil
	}

	// Run the pre-call policy gates (policy, then rate limits; see callGates).
	// The first denial short-circuits with the gate's model-readable message.
	// Code-mode inner calls re-enter this function per callTool, so gates
	// cover the sandboxed path without extra wiring. A denial never reaches
	// routing, so it does not cold-start a scaled-to-zero server.
	if gateCall, gate, decision := g.checkCallGates(ctx, params.Name); gate != "" {
		reason := runs.ReasonGateDenied
		if decision.Reason != "" {
			reason = decision.Reason
		}
		if reason == runs.ReasonPolicyBlocked {
			g.logger.Info("tool call blocked by policy",
				"tool", params.Name, "rule", decision.Rule)
		} else {
			g.logger.Debug("tool call denied by gate",
				"gate", gate, "client", gateCall.ClientAccessID, "tool", params.Name)
		}
		state.setGate(gate)
		state.set(runs.DispositionDenied, runs.StageGate, reason, CompletionNotStarted)
		return &ToolCallResult{
			Content: []Content{NewTextContent(decision.Message)},
			IsError: true,
		}, state.outcome, nil
	}

	// Child span: routing decision.
	_, routeSpan := tracer.Start(ctx, "mcp.routing")
	tracing.SetAttributesWithAliases(routeSpan, attribute.String(string(tracing.AttrGenAIToolName), logging.RedactString(params.Name)))
	replica, toolName, err := g.router.RouteToolCallReplica(params.Name)
	if err != nil {
		// Cold-start trigger: if the target server is autoscaled and currently
		// at zero healthy replicas, synchronously spawn one before retrying.
		// Bounded here by the caller's context (tool-call timeout) rather than
		// by a hard-coded deadline so long-spin containers can complete.
		coldStartFailed := false
		if serverName, _, parseErr := ParsePrefixedTool(params.Name); parseErr == nil {
			if scaler := g.GetAutoscaler(serverName); scaler != nil {
				if cs := scaler.TriggerColdStart(ctx); cs == nil {
					replica, toolName, err = g.router.RouteToolCallReplica(params.Name)
				} else {
					err = cs
					coldStartFailed = true
				}
			}
		}
		if err != nil {
			routeSpan.SetStatus(codes.Error, logging.RedactString(err.Error()))
			routeSpan.End()
			// Record whether the name can map to any server at all, as
			// opposed to a known server with no pickable replica. The
			// stateless edge turns the former into the spec's -32602
			// unknown-tool error; the handshake path keeps the in-band
			// isError result either way.
			serverName, _, parseErr := ParsePrefixedTool(params.Name)
			unknown := parseErr != nil || g.router.GetReplicaSet(serverName) == nil
			switch {
			case coldStartFailed:
				state.set(runs.DispositionRoutingFailed, runs.StageColdStart, runs.ReasonColdStart, CompletionNotStarted)
			case unknown:
				state.set(runs.DispositionRoutingFailed, runs.StageRouting, runs.ReasonUnknownTool, CompletionNotStarted)
			default:
				state.set(runs.DispositionRoutingFailed, runs.StageRouting, runs.ReasonNoReplica, CompletionNotStarted)
			}
			return &ToolCallResult{
				Content:     []Content{NewTextContent(fmt.Sprintf("Error: %v", err))},
				IsError:     true,
				unknownTool: unknown,
			}, state.outcome, nil
		}
	}
	// Recheck the picked replica's filtered Tools() for every caller. The
	// index is one snapshot; a later pick can be a replica that does not
	// advertise the name, including a cold start that just spawned.
	if !replicaAdvertisesTool(replica, toolName) {
		routeSpan.SetStatus(codes.Error, "replica does not advertise tool")
		routeSpan.End()
		state.set(runs.DispositionRoutingFailed, runs.StageRouting, runs.ReasonUnknownTool, CompletionNotStarted)
		return &ToolCallResult{
			Content:     []Content{NewTextContent("Error: unknown tool")},
			IsError:     true,
			unknownTool: true,
		}, state.outcome, nil
	}
	client := replica.Client()
	replicaID = replica.ID()
	hasReplica = true
	resolvedServer = client.Name()
	resolvedTool = toolName
	tracing.SetAttributesWithAliases(routeSpan,
		attribute.String(string(tracing.AttrServerName), logging.RedactString(client.Name())),
		attribute.Int(string(tracing.AttrReplicaID), replicaID),
	)

	// Reject calls to servers blocked due to schema drift.
	if g.serverBlocked(client.Name()) {
		routeSpan.End()
		attempt.SetResolved(client.Name(), toolName, replicaID)
		state.set(runs.DispositionDenied, runs.StagePin, runs.ReasonSchemaPin, CompletionNotStarted)
		return &ToolCallResult{
			Content: []Content{NewTextContent(fmt.Sprintf(
				"server %q is blocked pending schema approval; run 'gridctl pins approve %s' to resume",
				client.Name(), client.Name(),
			))},
			IsError: true,
		}, state.outcome, nil
	}

	// MRTR retry cross-check: the requestState envelope recorded which
	// server minted the state. If group or alias changes re-routed the
	// tool name elsewhere between round trips, forwarding the state
	// would hand one server another server's opaque blob; fail loudly
	// instead.
	if relay := mrtrRelayFromContext(ctx); relay != nil && relay.ExpectedServer != "" && relay.ExpectedServer != client.Name() {
		routeSpan.End()
		attempt.SetResolved(client.Name(), toolName, replicaID)
		state.set(runs.DispositionRetryRejected, runs.StageMRTR, runs.ReasonMRTRMismatch, CompletionNotStarted)
		return &ToolCallResult{
			Content: []Content{NewTextContent(fmt.Sprintf(
				"MRTR retry routed to server %q but its requestState originates from %q; re-issue the original call",
				client.Name(), relay.ExpectedServer,
			))},
			IsError: true,
		}, state.outcome, nil
	}

	// Tasks is carried only to the caller's single visible, single-replica
	// Tasks server, decided now that the target and its pin hold are known.
	ctx = g.withTasksCarriage(ctx, client.Name())

	// Propagate the resolved server and tool to the root span so the
	// trace-level record (built from root span attrs) carries them for UI
	// filtering, and rename the root to tools/call <tool>.
	if rootSpan.IsRecording() {
		rootSpan.SetName(toolsCallSpanName(toolName))
		tracing.SetAttributesWithAliases(rootSpan,
			attribute.String(string(tracing.AttrServerName), logging.RedactString(client.Name())),
			attribute.String(string(tracing.AttrGenAIToolName), logging.RedactString(toolName)),
			attribute.Int(string(tracing.AttrReplicaID), replicaID),
		)
	}

	// Populate trace ID, replica id, and client on the logger so structured
	// logs are correlated. Client is omitted (not logged empty) when the
	// context carries no client identity.
	logger := logging.WithReplicaID(g.logger, replicaID)
	if sc := trace.SpanFromContext(ctx).SpanContext(); sc.IsValid() {
		logger = logging.WithTraceID(logger, sc.TraceID().String())
	}
	if principal := PrincipalFromContext(ctx); principal != "" {
		logger.Debug("authenticated tool call", "principal", principal)
	} else if clientID := ClientIDFromContext(ctx); clientID != "" {
		logger = logger.With("client", clientID)
	}

	// Resolve actual transport type from server metadata.
	g.mu.RLock()
	serverCfg, hasMeta := g.serverMeta[client.Name()]
	g.mu.RUnlock()
	routeSpan.End()
	transport = resolveTransportAttrs(serverCfg, hasMeta)
	if rootSpan.IsRecording() {
		rootAttrs := []attribute.KeyValue{
			attribute.String(string(tracing.AttrTransport), transport.Gridctl),
			attribute.String(string(tracing.AttrNetworkTransport), transport.Network),
		}
		if transport.Address != "" {
			rootAttrs = append(rootAttrs, attribute.String(string(tracing.AttrServerAddress), transport.Address))
		}
		if transport.HasPort {
			rootAttrs = append(rootAttrs, attribute.Int(string(tracing.AttrServerPort), transport.Port))
		}
		tracing.SetAttributesWithAliases(rootSpan, rootAttrs...)
	}

	toolLabel := toolName
	// Child span: downstream client call.
	ctx, span := tracer.Start(ctx, toolsCallSpanName(toolLabel), trace.WithSpanKind(trace.SpanKindClient))
	defer span.End()
	downAttrs := []attribute.KeyValue{
		attribute.String(string(tracing.AttrMethodName), tracing.MethodToolsCall),
		attribute.String(string(tracing.AttrGenAIOperationName), tracing.OperationExecuteTool),
		attribute.String(string(tracing.AttrGenAIToolName), logging.RedactString(toolLabel)),
		attribute.String(string(tracing.AttrServerName), logging.RedactString(client.Name())),
		attribute.Int(string(tracing.AttrReplicaID), replicaID),
		attribute.String(string(tracing.AttrTransport), transport.Gridctl),
		attribute.String(string(tracing.AttrNetworkTransport), transport.Network),
	}
	if transport.Address != "" {
		downAttrs = append(downAttrs, attribute.String(string(tracing.AttrServerAddress), transport.Address))
	}
	if transport.HasPort {
		downAttrs = append(downAttrs, attribute.Int(string(tracing.AttrServerPort), transport.Port))
	}
	if version := protocolVersionOf(client); version != "" {
		downAttrs = append(downAttrs, attribute.String(string(tracing.AttrProtocolVersion), version))
	}
	if generation := protocolGenerationOf(client); generation != "" {
		downAttrs = append(downAttrs, attribute.String(string(tracing.AttrProtocolGeneration), generation))
	}
	tracing.SetAttributesWithAliases(span, downAttrs...)

	logger.Info("tool call started", "server", client.Name(), "tool", toolName)
	start := time.Now()

	replica.IncInFlight()
	result, err := client.CallTool(withCarriedMeta(ctx, params.meta), toolName, params.Arguments)
	replica.DecInFlight()
	duration := time.Since(start)
	downstreamDur = duration
	downstreamAttempted = true
	attempt.SetResolved(client.Name(), toolName, replicaID)
	attempt.SetDownstreamDuration(duration)

	if err != nil {
		diagnosticErr := sanitizedCallError(err)
		rpcCode = jsonRPCCode(err)
		span.RecordError(diagnosticErr)
		span.SetStatus(codes.Error, diagnosticErr.Error())
		logger.Warn("tool call failed", "server", client.Name(), "tool", toolName, "duration", duration, "error", diagnosticErr)
		state.classifyDownstream(nil, err, ctx)
		stampCallError(span, ErrorTypeInput{RPCCode: rpcCode, Disposition: state.outcome.Disposition, Reason: state.outcome.Reason})
		return &ToolCallResult{
			Content: []Content{NewTextContent(fmt.Sprintf("Error calling tool: %v", err))},
			IsError: true,
		}, state.outcome, nil
	}

	// A task result needs the caller to poll it through this gateway.
	// Without negotiation the handle is unusable, so the result is refused
	// on the transport-error branch before anything reads or rewrites it.
	// The server already accepted the work and the gateway cannot stop it.
	if result.ResultType == resultTypeTask {
		if !g.tasksNegotiated(ctx, client.Name()) {
			refusal := taskNotNegotiatedError{}
			span.RecordError(refusal)
			span.SetStatus(codes.Error, refusal.Error())
			logger.Warn("tool call returned a task result that was not negotiated", "server", client.Name(), "tool", toolName)
			state.classifyDownstream(nil, refusal, ctx)
			stampCallError(span, ErrorTypeInput{Disposition: state.outcome.Disposition, Reason: state.outcome.Reason})
			return &ToolCallResult{
				Content: []Content{NewTextContent(fmt.Sprintf("Error calling tool: %v", refusal))},
				IsError: true,
			}, state.outcome, nil
		}
		if result.relay != nil {
			result.relay.tasksNegotiated = true
		}
	}

	if result.IsError {
		downstreamIsError = true
		span.SetStatus(codes.Error, "tool returned error result")
		stampCallError(span, ErrorTypeInput{ToolIsError: true, Disposition: runs.DispositionToolError, Reason: runs.ReasonToolError})
	}
	logger.Info("tool call finished", "server", client.Name(), "tool", toolName, "duration", duration, "is_error", result.IsError)

	// Wrap an MRTR interim result's requestState in the routing
	// envelope so the client's retry can be routed back to this exact
	// server with the origin bytes intact. The state itself is never
	// inspected. MRTR interim results are not cacheable and carry no
	// cache metadata.
	if result.RequestState != "" {
		result.RequestState = wrapRequestState(client.Name(), result.RequestState, runs.ParentAttemptID(attempt.Context()))
		result.markPatched("requestState")
	}

	// Truncation: clamp oversized results before logging or format conversion
	result.markPatched(g.applyTruncation(client.Name(), toolName, result)...)

	// Format conversion: convert JSON content to the configured output format
	result.markPatched(g.applyFormatConversion(ctx, client.Name(), result)...)

	// Notify the tool-call observer. Observers that implement ClientObserver
	// receive the call synchronously (with ctx + client attribution) so they
	// can return a summary the gateway uses to populate OTel GenAI semantic
	// span attributes; legacy observers fall back to the original async path.
	g.mu.RLock()
	obs := g.toolCallObserver
	g.mu.RUnlock()
	if obs != nil {
		clientID := logging.RedactString(attributionID(ctx))
		if co, ok := obs.(ClientObserver); ok {
			summary := co.ObserveToolCallWithClient(ctx, ToolCallObservation{
				ServerName: logging.RedactString(client.Name()),
				ReplicaID:  replicaID,
				ClientID:   clientID,
				ToolName:   logging.RedactString(toolName),
				Arguments:  params.Arguments,
				Result:     result,
			})
			usage = summary
			hasUsage = true
			setGenAISpanAttributes(span, client.Name(), toolName, clientID, summary, result)
		} else {
			go obs.ObserveToolCall(logging.RedactString(client.Name()), replicaID, params.Arguments, result)
		}
	}

	state.classifyDownstream(result, nil, ctx)
	return result, state.outcome, nil
}

// groupDenialMessage builds the model-readable rejection for a call outside
// a group's surface. It names the group and its current tool count (or the
// group's removal) so an agent stops retrying instead of burning tokens.
func (g *Gateway) groupDenialMessage(ctx context.Context, group, toolName string) string {
	policy := g.CurrentGroupPolicy()
	if !policy.Has(group) {
		return fmt.Sprintf("Group %q no longer exists on this gateway. Reconnect or ask the operator which endpoint to use.", group)
	}
	exposed := policy.FilterAndRewrite(group, g.scopeToolsForContext(ctx, g.clientVisibleTools()))
	return fmt.Sprintf("Tool %q is not in group %q. The group exposes %d tools; list them with tools/list.",
		toolName, group, len(exposed))
}

// checkCallGates runs the installed gates in order against one call. It
// returns the resolved GateCall, the name of the denying gate, and its
// decision; gate == "" means every gate allowed (or none are installed).
func (g *Gateway) checkCallGates(ctx context.Context, prefixedName string) (GateCall, string, GateDecision) {
	g.mu.RLock()
	gates := g.callGates
	g.mu.RUnlock()
	if len(gates) == 0 {
		return GateCall{}, "", GateDecision{Allow: true}
	}
	serverName, _, err := ParsePrefixedTool(prefixedName)
	if err != nil {
		serverName = ""
	}
	call := GateCall{
		PrefixedTool:   prefixedName,
		ServerName:     serverName,
		ClientAccessID: ClientAccessIDFromContext(ctx),
		Annotations:    g.router.ToolAnnotations(prefixedName),
	}
	if PrincipalFromContext(ctx) != "" {
		if policy := g.clientAccessPolicy().forPrincipal(true); policy != nil {
			if key, listed := policy.resolveKey(call.ClientAccessID); listed {
				call.ClientProfileKey = key
			}
		}
	}
	for _, gate := range gates {
		if decision := gate.CheckToolCall(ctx, call); !decision.Allow {
			return call, gate.Name(), decision
		}
	}
	return call, "", GateDecision{Allow: true}
}

// setGenAISpanAttributes attaches OpenTelemetry GenAI semantic-convention
// attributes to a tool-call span using the values returned by the observer.
// Cache-token attributes are emitted only when the underlying tool result
// reported cache usage; otherwise they are omitted entirely (per the
// March 2026 GenAI spec, zero-valued counters convey "not reported").
func setGenAISpanAttributes(span trace.Span, serverName, toolName, clientID string, summary ToolCallSummary, result *ToolCallResult) {
	if span == nil || !span.IsRecording() {
		return
	}
	attrs := []attribute.KeyValue{
		attribute.String(string(tracing.AttrServerName), logging.RedactString(serverName)),
		attribute.String(string(tracing.AttrGenAIToolName), logging.RedactString(toolName)),
	}
	if clientID != "" {
		attrs = append(attrs, attribute.String(string(tracing.AttrClientName), logging.RedactString(clientID)))
	}
	if summary.InputTokens > 0 {
		attrs = append(attrs, attribute.Int64(string(tracing.AttrUsageInputTokens), int64(summary.InputTokens)))
	}
	if summary.OutputTokens > 0 {
		attrs = append(attrs, attribute.Int64(string(tracing.AttrUsageOutputTokens), int64(summary.OutputTokens)))
	}
	if result != nil && result.Usage != nil {
		if result.Usage.CacheReadTokens > 0 {
			attrs = append(attrs, attribute.Int64(string(tracing.AttrUsageCacheRead), int64(result.Usage.CacheReadTokens)))
		}
		if result.Usage.CacheCreationTokens > 0 {
			attrs = append(attrs, attribute.Int64(string(tracing.AttrUsageCacheCreation), int64(result.Usage.CacheCreationTokens)))
		}
	}
	tracing.SetAttributesWithAliases(span, attrs...)
}

// maxFormatPayloadSize is the maximum text size for format conversion (1MB).
// Payloads larger than this are skipped to prevent excessive memory allocation.
const maxFormatPayloadSize = 1 << 20

// applyFormatConversion converts tool result content to the configured output format.
// It modifies result.Content in place. On any failure, content is left unchanged.
// It returns the top-level keys it changed: content when a block was converted.
func (g *Gateway) applyFormatConversion(ctx context.Context, serverName string, result *ToolCallResult) (patched []string) {
	if result == nil || result.IsError {
		return nil
	}

	outputFormat := g.resolveOutputFormat(serverName)
	if outputFormat == "" || outputFormat == "json" || outputFormat == "text" {
		return nil
	}

	// Child span: format conversion.
	_, fmtSpan := otel.Tracer("gridctl.gateway").Start(ctx, "mcp.format_conversion")
	tracing.SetAttributesWithAliases(fmtSpan,
		attribute.String(string(tracing.AttrServerName), logging.RedactString(serverName)),
		attribute.String(string(tracing.AttrOutputFormat), outputFormat),
	)
	defer fmtSpan.End()

	g.mu.RLock()
	counter := g.tokenCounter
	recorder := g.formatSavingsRecorder
	g.mu.RUnlock()

	var totalOriginalTokens, totalFormattedTokens int
	converted := false

	for i, c := range result.Content {
		if c.Type != "text" || c.Text == "" {
			continue
		}

		if len(c.Text) > maxFormatPayloadSize {
			g.logger.Debug("skipping format conversion for large payload",
				"server", serverName, "size", len(c.Text))
			continue
		}

		var data any
		if err := json.Unmarshal([]byte(c.Text), &data); err != nil {
			continue // Not JSON, leave unchanged
		}

		formatted, err := format.Format(data, outputFormat)
		if err != nil {
			g.logger.Warn("format conversion failed",
				"server", serverName, "format", outputFormat, "error", err)
			continue // Leave unchanged
		}

		// Count tokens before and after
		if counter != nil {
			originalTokens := counter.Count(c.Text)
			formattedTokens := counter.Count(formatted)
			totalOriginalTokens += originalTokens
			totalFormattedTokens += formattedTokens
		}

		// Assign Text only. Replacing the block would drop image data, annotations, and _meta.
		result.Content[i].Text = formatted
		converted = true

		g.logger.Info("format conversion applied",
			"server", serverName, "format", outputFormat,
			"original_size", len(c.Text), "formatted_size", len(formatted))
	}

	// Record format savings if any conversion happened
	if recorder != nil && totalOriginalTokens > 0 {
		recorder.RecordFormatSavings(serverName, totalOriginalTokens, totalFormattedTokens)
	}
	if converted {
		return []string{"content"}
	}
	return nil
}

// defaultMaxToolResultBytes is the default maximum tool result size (64KB).
const defaultMaxToolResultBytes = 65536

// applyTruncation truncates oversized tool results before they enter the log buffer.
// It modifies result.Content in place. Results at or under the limit are unchanged.
// Only text blocks are clipped. Image, audio, resource link, and embedded resource
// blocks are exempt; a debug log notes when one exceeds the limit so a large result
// is not silent. Oversized structuredContent is dropped rather than clipped: a
// byte-clipped JSON document is invalid, and clients fall back to Content per the
// MCP spec. The drop is surfaced as a text notice so it is never silent.
// It returns the top-level keys it changed: content when a text block was
// clamped, and content and structuredContent when structuredContent was dropped.
func (g *Gateway) applyTruncation(serverName, toolName string, result *ToolCallResult) (patched []string) {
	if result == nil {
		return nil
	}

	g.mu.RLock()
	limit := g.maxToolResultBytes
	g.mu.RUnlock()

	if limit == 0 {
		limit = defaultMaxToolResultBytes
	}

	for i, c := range result.Content {
		if c.Type != "text" {
			g.noteOversizedNonText(serverName, toolName, c, limit)
			continue
		}
		if c.Text == "" {
			continue
		}
		truncated, wasTruncated := format.TruncateResult(c.Text, limit)
		if wasTruncated {
			g.logger.Warn("tool result truncated",
				"tool", toolName, "server", serverName,
				"original_bytes", len(c.Text), "limit_bytes", limit)
			result.Content[i].Text = truncated
			patched = []string{"content"}
		}
	}

	if limit > 0 && len(result.StructuredContent) > limit {
		g.logger.Warn("structured content dropped: exceeds result size limit",
			"tool", toolName, "server", serverName,
			"original_bytes", len(result.StructuredContent), "limit_bytes", limit)
		result.Content = append(result.Content, NewTextContent(fmt.Sprintf(
			"[structuredContent dropped: %d bytes exceeds the %d-byte result limit]",
			len(result.StructuredContent), limit)))
		result.StructuredContent = nil
		patched = []string{"content", "structuredContent"}
	}
	return patched
}

// noteOversizedNonText records that a non-text block exceeded the text limit.
// The block is left intact. The log carries size and type, not the payload.
// Encoding is skipped unless debug is enabled: the size exists only for this
// line, and the default logger discards every record.
func (g *Gateway) noteOversizedNonText(serverName, toolName string, block Content, limit int) {
	if g.logger == nil || limit <= 0 || !g.logger.Enabled(context.Background(), slog.LevelDebug) {
		return
	}
	n, err := nonTextBlockSize(block)
	if err != nil || n <= limit {
		return
	}
	g.logger.Debug("non-text content block exceeds result size limit",
		"tool", toolName,
		"server", serverName,
		"type", block.Type,
		"bytes", n,
		"limit_bytes", limit)
}

// nonTextBlockSize is the encoded size for the oversized-block debug note.
// Tests replace it to prove a debug-disabled logger does not encode the block.
var nonTextBlockSize = contentBlockSize

// CallTool implements the ToolCaller interface, allowing components to call
// tools through the gateway without a direct reference to the router.
func (g *Gateway) CallTool(ctx context.Context, name string, arguments map[string]any) (*ToolCallResult, error) {
	return g.HandleToolsCall(ctx, ToolCallParams{
		Name:      name,
		Arguments: arguments,
	})
}

// promptProvider returns the PromptProvider from the router, if registered.
func (g *Gateway) promptProvider() PromptProvider {
	client := g.router.GetClient("registry")
	if client == nil {
		return nil
	}
	if pp, ok := client.(PromptProvider); ok {
		return pp
	}
	return nil
}

// RefreshAllTools refreshes tools from all registered MCP servers.
func (g *Gateway) RefreshAllTools(ctx context.Context) error {
	for _, client := range g.router.Clients() {
		if err := client.RefreshTools(ctx); err != nil {
			g.logger.Warn("failed to refresh tools", "server", client.Name(), "error", err)
		}
	}
	g.router.RefreshTools()
	return nil
}

// MCPServerStatus returns status information about registered MCP servers.
type MCPServerStatus struct {
	Execution   *execution.Report `json:"execution,omitempty"`
	Name        string            `json:"name"`
	Transport   Transport         `json:"transport"`
	Endpoint    string            `json:"endpoint,omitempty"`
	ContainerID string            `json:"containerId,omitempty"`
	Initialized bool              `json:"initialized"`
	ToolCount   int               `json:"toolCount"`
	Tools       []string          `json:"tools"`

	// PromptCount, MCPResourceCount, and ResourceTemplateCount come from
	// the last successful fan-out. MCPResourceCount is not the gateway
	// node's infrastructure resource count.
	PromptCount           int                        `json:"promptCount"`
	MCPResourceCount      int                        `json:"mcpResourceCount"`
	ResourceTemplateCount int                        `json:"resourceTemplateCount"`
	Capabilities          DownstreamCapabilityStatus `json:"capabilities"`
	ResourceCollisions    int                        `json:"resourceCollisions"`
	ResourceListError     string                     `json:"resourceListError,omitempty"`
	Description           string                     `json:"description,omitempty"`
	External              bool                       `json:"external"`               // True for external URL servers
	LocalProcess          bool                       `json:"localProcess"`           // True for local process servers
	SSH                   bool                       `json:"ssh"`                    // True for SSH servers
	SSHHost               string                     `json:"sshHost,omitempty"`      // SSH hostname
	OpenAPI               bool                       `json:"openapi"`                // True for OpenAPI servers
	OpenAPISpec           string                     `json:"openapiSpec,omitempty"`  // OpenAPI spec location
	OutputFormat          string                     `json:"outputFormat,omitempty"` // Configured output format (empty = json default)
	Healthy               *bool                      `json:"healthy,omitempty"`      // Health check result (nil if not yet checked)
	LastCheck             *time.Time                 `json:"lastCheck,omitempty"`    // When last health check ran
	HealthError           string                     `json:"healthError,omitempty"`  // Error message if unhealthy

	// ProtocolVersion is the MCP protocol version the downstream server
	// reported at initialize. Empty for servers that omit it (lax pre-header
	// implementations), OpenAPI adapters (no MCP handshake), and servers that
	// have not completed a handshake.
	ProtocolVersion string `json:"protocolVersion,omitempty"`

	// ProtocolGeneration is the resolved protocol era ("handshake" or
	// "stateless"). Empty for OpenAPI adapters (no MCP wire protocol)
	// and servers that have not completed era resolution.
	ProtocolGeneration string `json:"protocolGeneration,omitempty"`

	// RegistrationFailed marks a server that never registered with the
	// gateway (initialize failure, unsupported protocol version, unreachable
	// endpoint). Such entries carry only Name, Healthy=false, and HealthError;
	// they are surfaced so a declared server is never silently absent, and
	// they do not gate readiness.
	RegistrationFailed bool `json:"registrationFailed,omitempty"`

	// ToolWhitelist is the tools: field from the stack YAML for this server.
	// Empty (nil) means no whitelist is configured and the server is exposing
	// every tool it advertises. The UI uses this to distinguish "curated" from
	// "full-list" without needing to diff tools against a hidden pre-filter
	// set that the gateway doesn't retain.
	ToolWhitelist []string `json:"toolWhitelist,omitempty"`

	Replicas []ReplicaStatus `json:"replicas,omitempty"` // Per-replica status; always populated

	// Autoscale is non-nil only for servers with an autoscale block in
	// their stack YAML. Reports current min/max/target/median and the
	// last scaler decision so operators can reason about scale events.
	Autoscale *AutoscaleStatus `json:"autoscale,omitempty"`

	// AuthStatus reports downstream authorization state for external servers
	// with OAuth brokering: "authorized" or "needs_auth". Empty for servers
	// without tracked auth state. A needs_auth server is actionable (run
	// 'gridctl auth login <name>'), not failed, and carries neither
	// RegistrationFailed nor Healthy=false on that account.
	AuthStatus string `json:"authStatus,omitempty"`

	// SubscriptionStream reports the downstream subscriptions/listen loop:
	// "open", "closed", or "unsupported". Omitted for handshake-era,
	// OpenAPI, stdio, and process servers.
	SubscriptionStream string     `json:"subscriptionStream,omitempty"`
	AuthIssuer         string     `json:"authIssuer,omitempty"` // authorization server issuer, when known
	AuthExpiry         *time.Time `json:"authExpiry,omitempty"` // access token expiry, when known

	// PinHeld is true while block mode is withholding this server's tools,
	// prompts, and resources pending schema approval. Omitted when false.
	// toolCount and tools stay the full inventory.
	PinHeld bool `json:"pinHeld,omitempty"`

	// StrippedClientCapabilities lists client capabilities withheld from
	// this server because the gateway cannot relay them. Sorted. Omitted
	// when empty. The list survives a replica restart and is removed
	// with the server.
	StrippedClientCapabilities []string `json:"strippedClientCapabilities,omitempty"`

	// NotCarried lists known protocol features this server does not get
	// through the gateway. Omitted when empty, including when no live
	// client exists. An empty list is not a claim that nothing is missing.
	NotCarried []NotCarriedItem `json:"notCarried,omitempty"`
}

// ReplicaStatus reports the live state of a single replica within a
// ReplicaSet. Uptime is derived from StartedAt at read time by the consumer.
type ReplicaStatus struct {
	Execution         *execution.Report `json:"execution,omitempty"`
	ReplicaID         int               `json:"replicaId"`
	State             string            `json:"state"` // "healthy" | "unhealthy" | "restarting"
	Healthy           bool              `json:"healthy"`
	InFlight          int64             `json:"inFlight"`
	StartedAt         time.Time         `json:"startedAt,omitempty"`
	LastCheck         *time.Time        `json:"lastCheck,omitempty"`
	LastHealthy       *time.Time        `json:"lastHealthy,omitempty"`
	LastError         string            `json:"lastError,omitempty"`
	Exit              *ContainerExit    `json:"exit,omitempty"`
	RestartAttempts   uint32            `json:"restartAttempts,omitempty"`
	NextRetryAt       *time.Time        `json:"nextRetryAt,omitempty"`
	PID               int               `json:"pid,omitempty"`
	ContainerID       string            `json:"containerId,omitempty"`
	RestartPolicy     string            `json:"restartPolicy,omitempty"`
	RestartExhausted  bool              `json:"restartExhausted,omitempty"`
	ContainerRestarts uint32            `json:"containerRestarts,omitempty"`
}

// buildSSHCommand constructs the ssh command with all options.
func buildSSHCommand(cfg MCPServerConfig) []string {
	args := []string{"ssh", "-o", "BatchMode=yes"}

	// Use strict host key checking when a known_hosts file is provided; otherwise TOFU.
	if cfg.SSHKnownHostsFile != "" {
		args = append(args, "-o", "StrictHostKeyChecking=yes", "-o", "UserKnownHostsFile="+cfg.SSHKnownHostsFile)
	} else {
		args = append(args, "-o", "StrictHostKeyChecking=accept-new")
	}

	// Add identity file if specified
	if cfg.SSHIdentityFile != "" {
		args = append(args, "-i", cfg.SSHIdentityFile)
	}

	// Add port if non-default
	if cfg.SSHPort > 0 && cfg.SSHPort != 22 {
		args = append(args, "-p", strconv.Itoa(cfg.SSHPort))
	}

	// Add jump host (bastion) if specified
	if cfg.SSHJumpHost != "" {
		args = append(args, "-J", cfg.SSHJumpHost)
	}

	// Add user@host
	args = append(args, cfg.SSHUser+"@"+cfg.SSHHost)

	// Add the remote command (as a single argument to be executed remotely)
	args = append(args, cfg.Command...)

	return args
}

// allToolsSource is implemented by clients that can report their full
// pre-whitelist tool set. Every built-in client embeds ClientBase which
// satisfies this interface; mocks or future clients that don't are handled
// by falling back to the filtered Tools().
type allToolsSource interface {
	AllTools() []Tool
}

// allToolsOf returns the downstream server's full tool inventory when the
// client exposes it, or the filtered view as a fallback.
func allToolsOf(client AgentClient) []Tool {
	if ats, ok := client.(allToolsSource); ok {
		return ats.AllTools()
	}
	return client.Tools()
}

// protocolVersionOf returns the protocol version a client's downstream server
// reported at initialize, or "" for clients that do not track one. Type
// assertion (like allToolsSource) keeps this off the AgentClient interface so
// mocks and future clients are not forced to implement it.
func protocolVersionOf(client AgentClient) string {
	if pv, ok := client.(interface{ ProtocolVersion() string }); ok {
		return pv.ProtocolVersion()
	}
	return ""
}

// protocolGenerationOf returns the resolved era of a client's
// downstream server, or "" for clients that do not resolve one. The
// OpenAPI adapter satisfies the interface but reports an empty era,
// which is correct: it speaks no MCP wire protocol, so a bare
// era == "" must never be read as "legacy".
func downstreamCapabilityStatus(client AgentClient) DownstreamCapabilityStatus {
	src, ok := client.(interface{ DownstreamCapabilities() Capabilities })
	if !ok {
		return DownstreamCapabilityStatus{}
	}
	caps := src.DownstreamCapabilities()
	status := DownstreamCapabilityStatus{
		Prompts:          caps.Prompts != nil,
		Resources:        caps.Resources != nil,
		ToolsListChanged: caps.Tools != nil && caps.Tools.ListChanged,
	}
	if caps.Resources != nil {
		status.ResourcesSubscribe = caps.Resources.Subscribe
		status.ResourcesListChanged = caps.Resources.ListChanged
	}
	return status
}

func protocolGenerationOf(client AgentClient) string {
	if e, ok := client.(interface{ Era() ProtocolEra }); ok {
		return string(e.Era())
	}
	return ""
}

// Status returns status of all registered MCP servers.
// Clients added directly to the router without server metadata are excluded.
func (g *Gateway) Status() []MCPServerStatus {
	// Gather names from both the router (live replica sets) and the serverMeta
	// map so autoscaled servers without any live replicas still appear.
	g.mu.RLock()
	metaSnapshot := make(map[string]MCPServerConfig, len(g.serverMeta))
	for k, v := range g.serverMeta {
		metaSnapshot[k] = v
	}
	defaultFormat := g.defaultOutputFormat
	g.mu.RUnlock()

	// Build a name set combining router-registered clients and autoscaled
	// metadata entries (which may have empty ReplicaSets at scale-to-zero).
	routerClients := g.router.Clients()
	seen := make(map[string]bool, len(routerClients)+len(metaSnapshot))
	namesOrder := make([]string, 0, len(routerClients)+len(metaSnapshot))
	clientByName := make(map[string]AgentClient, len(routerClients))
	for _, c := range routerClients {
		name := c.Name()
		if _, ok := metaSnapshot[name]; !ok {
			continue
		}
		if seen[name] {
			continue
		}
		seen[name] = true
		namesOrder = append(namesOrder, name)
		clientByName[name] = c
	}
	for name := range metaSnapshot {
		if seen[name] {
			continue
		}
		seen[name] = true
		namesOrder = append(namesOrder, name)
	}

	statuses := make([]MCPServerStatus, 0, len(namesOrder))

	for _, name := range namesOrder {
		meta := metaSnapshot[name]
		client := clientByName[name] // may be nil for autoscaled servers at zero replicas

		// Report every tool the downstream server advertises. When every
		// replica has been reaped (scale-to-zero), client is nil and we
		// fall back to the set's tool cache so the Status surface keeps
		// its shape.
		var tools []Tool
		if client != nil {
			tools = allToolsOf(client)
		} else if set := g.router.GetReplicaSet(name); set != nil {
			tools = set.CachedTools()
		}
		toolNames := make([]string, len(tools))
		for i, t := range tools {
			toolNames[i] = t.Name
		}

		// Resolve effective output format: server override > gateway default
		outputFormat := meta.OutputFormat
		if outputFormat == "" && defaultFormat != "" {
			outputFormat = defaultFormat
		}

		status := MCPServerStatus{
			Execution:     meta.ExecutionRequested,
			Name:          name,
			Transport:     meta.Transport,
			Endpoint:      meta.Endpoint,
			ContainerID:   meta.ContainerID,
			Initialized:   client != nil && client.IsInitialized(),
			ToolCount:     len(tools),
			Tools:         toolNames,
			External:      meta.External,
			LocalProcess:  meta.LocalProcess,
			SSH:           meta.SSH,
			SSHHost:       meta.SSHHost,
			OpenAPI:       meta.OpenAPI,
			OutputFormat:  outputFormat,
			ToolWhitelist: meta.Tools,
			Description:   meta.Description,
			PinHeld:       g.serverBlocked(name),
		}
		if client != nil {
			status.ProtocolVersion = protocolVersionOf(client)
			status.ProtocolGeneration = protocolGenerationOf(client)
			status.Capabilities = downstreamCapabilityStatus(client)
			status.NotCarried = notCarriedFor(client, g.strippedClientCapabilities(name))
			status.SubscriptionStream = g.subscriptionStreamFor(name, client)
		}
		cached := g.router.ResourceStatus(name)
		status.PromptCount = cached.PromptCount
		status.MCPResourceCount = cached.ResourceCount
		status.ResourceTemplateCount = cached.TemplateCount
		status.ResourceCollisions = cached.Collisions
		status.ResourceListError = cached.ListError
		if meta.OpenAPIConfig != nil {
			status.OpenAPISpec = meta.OpenAPIConfig.Spec
		}

		// Include health status if available
		g.healthMu.RLock()
		if hs, ok := g.health[name]; ok {
			status.Healthy = &hs.Healthy
			status.LastCheck = &hs.LastCheck
			status.HealthError = hs.Error
		}
		g.healthMu.RUnlock()

		g.authStateMu.RLock()
		if st, ok := g.authState[name]; ok {
			status.AuthStatus = st.Status
			status.AuthIssuer = st.Issuer
			status.AuthExpiry = st.Expiry
		}
		g.authStateMu.RUnlock()

		status.Replicas = g.ReplicaStatuses(name)
		if status.Execution != nil {
			copy := *status.Execution
			copy.Outcome = "pending"
			if copy.Mode == "local" {
				copy.Outcome = "configured"
			} else if len(status.Replicas) > 0 {
				copy.Outcome = "mixed"
				eligible := 0
				for _, replica := range status.Replicas {
					if replica.Execution != nil && replica.Execution.Eligible {
						eligible++
					}
				}
				if eligible == len(status.Replicas) {
					copy.Outcome = "observed"
					copy.Eligible = true
				}
			}
			status.Execution = &copy
		}

		if scaler := g.GetAutoscaler(name); scaler != nil {
			st := scaler.Status()
			status.Autoscale = &st
		}

		statuses = append(statuses, status)
	}

	// Servers that failed registration entirely have no router client and no
	// serverMeta entry; surface them as unhealthy rows so they are never a
	// silent absence in the CLI or the UI. Names with a pending retry carry
	// a short hint so the row reads as recovering, not terminal. The hint is
	// snapshotted before regFailMu so the two locks never nest.
	retryHints := make(map[string]string)
	var kindRecords map[string]registrationKind
	awaiting := make(map[string]ExpectedRegistration)
	g.pendingMu.Lock()
	// Length is a read of the map. Take it under pendingMu with the copy.
	kindRecords = make(map[string]registrationKind, len(g.registrationKinds))
	for name, decl := range g.awaiting {
		awaiting[name] = decl
	}
	for name, rec := range g.registrationKinds {
		kindRecords[name] = rec
	}
	for name, pe := range g.pending {
		wait := time.Until(pe.backoff.NextAt()).Round(time.Second)
		if wait <= 0 {
			retryHints[name] = "; retrying now"
		} else {
			retryHints[name] = fmt.Sprintf("; retrying in %s", wait)
		}
	}
	g.pendingMu.Unlock()
	g.regFailMu.RLock()
	for name, msg := range g.registrationFailures {
		if seen[name] {
			continue
		}
		seen[name] = true
		failed := false
		// Kind fields come from the retained registration record the same
		// way a needs-auth row does. A failure before that record is
		// written has no kind and stays unlabeled.
		row := MCPServerStatus{
			Name:               name,
			Execution:          g.executionFailures[name],
			Tools:              []string{},
			Healthy:            &failed,
			HealthError:        msg + retryHints[name],
			RegistrationFailed: true,
		}
		decl, hasDecl := awaiting[name]
		rec, hasRec := kindRecords[name]
		applyAuthRowKind(&row, decl, hasDecl, rec, hasRec)
		statuses = append(statuses, row)
	}
	g.regFailMu.RUnlock()

	// Servers waiting on authorization have no router client and no
	// serverMeta. Surface them as actionable rows, never as errors.
	// A pending declaration wins on the five kind flags and on a
	// non-empty transport. A retained record supplies the endpoint, and
	// the transport when the declaration left it empty, only when those
	// flags agree. With no declaration, the record supplies all seven
	// fields. With neither, the row stays unlabeled. Healthy stays nil.
	g.authStateMu.RLock()
	for name, st := range g.authState {
		if seen[name] {
			continue
		}
		seen[name] = true
		row := MCPServerStatus{
			Name:       name,
			Tools:      []string{},
			AuthStatus: st.Status,
			AuthIssuer: st.Issuer,
			AuthExpiry: st.Expiry,
		}
		decl, hasDecl := awaiting[name]
		rec, hasRec := kindRecords[name]
		applyAuthRowKind(&row, decl, hasDecl, rec, hasRec)
		statuses = append(statuses, row)
	}
	g.authStateMu.RUnlock()

	// Declared, not yet committed, and not yet recorded as a failure or
	// needs-auth row. Kind flags come from the declaration. The retained
	// record is written only when RegisterMCPReplicaSet runs, which is
	// after this pre-listen declaration, so it must not override the
	// declaration here. Healthy stays nil so the UI renders initializing
	// rather than error.
	for name, decl := range awaiting {
		if seen[name] {
			continue
		}
		seen[name] = true
		statuses = append(statuses, MCPServerStatus{
			Name:         name,
			Transport:    decl.Transport,
			External:     decl.External,
			LocalProcess: decl.LocalProcess,
			SSH:          decl.SSH,
			OpenAPI:      decl.OpenAPI,
			Initialized:  false,
			Tools:        []string{},
		})
	}

	for i := range statuses {
		statuses[i].StrippedClientCapabilities = g.strippedClientCapabilities(statuses[i].Name)
	}
	sort.Slice(statuses, func(i, j int) bool { return statuses[i].Name < statuses[j].Name })
	return statuses
}

// strippedCapabilitySet is the bounded per-server record of client
// capabilities the gateway did not relay. names holds at most
// maxStrippedCapabilityNames bounded names. more is the overflow
// marker, stored separately so it does not consume one of those slots.
type strippedCapabilitySet struct {
	names map[string]struct{}
	more  bool
}

// recordStrippedCapabilities stores newly seen names for the current
// registration of server. It does not take mu. A name longer than the
// bound, or outside printable ASCII, is stored as invalidStripName.
// Once the set is full, further new names set more and are not stored.
func (g *Gateway) recordStrippedCapabilities(server string, names []string) {
	g.recordStrippedForEpoch(server, g.stripEpochFor(server), names)
}

// recordStrippedForEpoch is the request-path entry. A report whose
// epoch was retired is ignored, so a call still inside the stamp after
// unregister cannot recreate the entry for a later registration of the
// same name. The check and the store update share stripMu.
func (g *Gateway) recordStrippedForEpoch(server string, epoch uint64, names []string) {
	if g == nil || server == "" || epoch == 0 || len(names) == 0 {
		return
	}
	var fresh []string
	g.stripMu.Lock()
	if g.stripEpochs[server] != epoch {
		g.stripMu.Unlock()
		return
	}
	if g.stripped == nil {
		g.stripped = make(map[string]*strippedCapabilitySet)
	}
	set := g.stripped[server]
	if set == nil {
		set = &strippedCapabilitySet{names: make(map[string]struct{})}
		g.stripped[server] = set
	}
	for _, raw := range names {
		bounded := boundStripName(raw)
		if _, ok := set.names[bounded]; ok {
			continue
		}
		if len(set.names) >= maxStrippedCapabilityNames {
			if !set.more {
				set.more = true
				fresh = append(fresh, moreStripName)
			}
			continue
		}
		set.names[bounded] = struct{}{}
		fresh = append(fresh, bounded)
	}
	g.stripMu.Unlock()
	if g.logger == nil {
		return
	}
	for _, name := range fresh {
		g.logger.Warn(strippedCapabilityLogMessage, "server", server, "capability", name)
	}
}

// stripEpochFor returns the epoch for server, allocating one when the
// name has none. Replica rebuilds reuse it, so the strip list survives
// a restart. retireStripEpoch bumps it; the counter is not reused.
func (g *Gateway) stripEpochFor(server string) uint64 {
	if g == nil || server == "" {
		return 0
	}
	g.stripMu.Lock()
	defer g.stripMu.Unlock()
	if g.stripEpochs == nil {
		g.stripEpochs = make(map[string]uint64)
	}
	epoch := g.stripEpochs[server]
	if epoch == 0 {
		epoch = 1
		g.stripEpochs[server] = epoch
	}
	return epoch
}

// retireStripEpoch drops server's strip list and bumps its epoch so
// hooks from the retired registration cannot record again. The later
// name-only clears in unregister do not bump: pendingMu is already
// released, and a new registration may own the epoch by then.
func (g *Gateway) retireStripEpoch(server string) {
	if g == nil || server == "" {
		return
	}
	g.stripMu.Lock()
	delete(g.stripped, server)
	if g.stripEpochs == nil {
		g.stripEpochs = make(map[string]uint64)
	}
	next := g.stripEpochs[server] + 1
	if next == 0 {
		next = 1
	}
	g.stripEpochs[server] = next
	g.stripMu.Unlock()
}

// clearStrippedCapabilities drops server's strip list without retiring
// the epoch. Unregister calls it after close, which can overlap a new
// registration of the same name.
func (g *Gateway) clearStrippedCapabilities(server string) {
	if g == nil || server == "" {
		return
	}
	g.stripMu.Lock()
	delete(g.stripped, server)
	g.stripMu.Unlock()
}

func (g *Gateway) strippedClientCapabilities(server string) []string {
	if g == nil || server == "" {
		return nil
	}
	g.stripMu.Lock()
	defer g.stripMu.Unlock()
	set := g.stripped[server]
	if set == nil || (len(set.names) == 0 && !set.more) {
		return nil
	}
	out := make([]string, 0, len(set.names)+1)
	for name := range set.names {
		out = append(out, name)
	}
	if set.more {
		if _, ok := set.names[moreStripName]; !ok {
			out = append(out, moreStripName)
		}
	}
	sort.Strings(out)
	return out
}

// applyAuthRowKind fills kind fields on an auth-state row that has no
// serverMeta. A pending declaration wins on the four kind flags and on a
// non-empty transport. A retained record supplies the endpoint, and the
// transport when the declaration left it empty, only when those flags
// agree. With no declaration, the record supplies all six fields. With
// neither, the row is unchanged.
func applyAuthRowKind(row *MCPServerStatus, decl ExpectedRegistration, hasDecl bool, rec registrationKind, hasRec bool) {
	if hasDecl {
		row.External = decl.External
		row.LocalProcess = decl.LocalProcess
		row.SSH = decl.SSH
		row.OpenAPI = decl.OpenAPI
		if decl.Transport != "" {
			row.Transport = decl.Transport
		}
		if hasRec && authKindFlagsEqual(rec.ExpectedRegistration, decl) {
			row.Endpoint = rec.Endpoint
			if decl.Transport == "" {
				row.Transport = rec.Transport
			}
		}
		return
	}
	if !hasRec {
		return
	}
	row.Transport = rec.Transport
	row.Endpoint = rec.Endpoint
	row.External = rec.External
	row.LocalProcess = rec.LocalProcess
	row.SSH = rec.SSH
	row.OpenAPI = rec.OpenAPI
}

// authKindFlagsEqual reports whether two declarations name the same kind.
// Transport is not part of the comparison.
func authKindFlagsEqual(a, b ExpectedRegistration) bool {
	return a.External == b.External &&
		a.LocalProcess == b.LocalProcess &&
		a.SSH == b.SSH &&
		a.OpenAPI == b.OpenAPI
}
