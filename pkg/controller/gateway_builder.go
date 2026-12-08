package controller

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"go.opentelemetry.io/otel/exporters/otlp/otlptrace"

	"github.com/gridctl/gridctl/internal/api"
	"github.com/gridctl/gridctl/internal/openapipreview"
	"github.com/gridctl/gridctl/internal/probe"
	"github.com/gridctl/gridctl/pkg/agentsync"
	"github.com/gridctl/gridctl/pkg/config"
	"github.com/gridctl/gridctl/pkg/flags"
	"github.com/gridctl/gridctl/pkg/limits"
	"github.com/gridctl/gridctl/pkg/logging"
	"github.com/gridctl/gridctl/pkg/mcp"
	"github.com/gridctl/gridctl/pkg/mcpauth"
	"github.com/gridctl/gridctl/pkg/metrics"
	"github.com/gridctl/gridctl/pkg/pins"
	"github.com/gridctl/gridctl/pkg/provisioner"
	"github.com/gridctl/gridctl/pkg/registry"
	"github.com/gridctl/gridctl/pkg/reload"
	"github.com/gridctl/gridctl/pkg/resourceauth"
	"github.com/gridctl/gridctl/pkg/runs"
	"github.com/gridctl/gridctl/pkg/runtime"
	"github.com/gridctl/gridctl/pkg/secrets"
	"github.com/gridctl/gridctl/pkg/skillpins"
	"github.com/gridctl/gridctl/pkg/skills"
	"github.com/gridctl/gridctl/pkg/skillsext"
	"github.com/gridctl/gridctl/pkg/skillsync"
	"github.com/gridctl/gridctl/pkg/state"
	"github.com/gridctl/gridctl/pkg/telemetry"
	"github.com/gridctl/gridctl/pkg/token"
	"github.com/gridctl/gridctl/pkg/toolpolicy"
	"github.com/gridctl/gridctl/pkg/tracing"
	"github.com/gridctl/gridctl/pkg/vault"
)

// WebFSFunc is a function that returns embedded web UI files.
// This decouples the controller from the build-tag-conditional embed logic.
type WebFSFunc func() (fs.FS, error)

// GatewayInstance holds all components of a running gateway.
type GatewayInstance struct {
	Gateway        *mcp.Gateway
	APIServer      *api.Server
	HTTPServer     *http.Server
	LogBuffer      *logging.LogBuffer
	Handler        slog.Handler
	RegistryServer *registry.Server // Internal registry MCP server (nil if empty)
	Broker         *mcpauth.Broker  // Downstream OAuth broker (nil when the token store is unavailable)
	SkillPinStore  *skillpins.Store // TOFU pins for registry skill documents (nil when unavailable)

	// Compiled model_preferences scopes from the live stack, swapped on
	// config apply (mirroring SetSkillPolicy) and read by the projection
	// reconcile so a hot-reloaded policy applies on the next pass.
	modelPolicyMu    sync.Mutex
	skillModelPolicy *registry.ModelPolicy
	agentModelPolicy *registry.ModelPolicy
}

// SetModelPolicies swaps the compiled model preference policies.
func (inst *GatewayInstance) SetModelPolicies(skills, agents *registry.ModelPolicy) {
	inst.modelPolicyMu.Lock()
	defer inst.modelPolicyMu.Unlock()
	inst.skillModelPolicy, inst.agentModelPolicy = skills, agents
}

// CurrentModelPolicies reads the compiled model preference policies.
func (inst *GatewayInstance) CurrentModelPolicies() (skills, agents *registry.ModelPolicy) {
	inst.modelPolicyMu.Lock()
	defer inst.modelPolicyMu.Unlock()
	return inst.skillModelPolicy, inst.agentModelPolicy
}

// GatewayBuilder constructs and runs the MCP gateway from a stack config.
type GatewayBuilder struct {
	config   Config
	stack    *config.Stack
	resolved atomic.Pointer[config.Stack]
	// secretValues and secretUnresolved are the startup resolve pass.
	// Values stay in memory. Unresolved names are recorded on the gateway.
	secretValues     map[string]string
	secretUnresolved map[string]error
	stackPath        string
	rt               *runtime.Orchestrator
	result           *runtime.UpResult
	version          string
	webFS            WebFSFunc

	// Pre-created log infrastructure (for foreground mode where orchestrator
	// events should also be captured before gateway starts).
	existingBuffer  *logging.LogBuffer
	existingHandler slog.Handler

	// registryDir overrides the default registry directory for testing.
	registryDir string

	// homeDir overrides the home directory used for skill projection
	// reconciliation. Empty means the real home; tests inject a temp dir
	// so registry refreshes can never touch real client skill
	// directories or the real projection lockfile.
	homeDir string

	// vaultStore for API server injection and log redaction.
	vaultStore *vault.Store

	// pinStore for API server injection (schema pin management).
	pinStore *pins.PinStore

	// skillPinStore for API server injection and registry-refresh TOFU
	// (skill document pin management).
	skillPinStore *skillpins.Store

	// tracingProvider is retained so Shutdown() can be called on gateway exit.
	tracingProvider *tracing.Provider

	// telemetry holds the opt-in disk-persistence writers wired at Build
	// time. Nil when no server in the stack opts in.
	telemetry *telemetryWiring

	// runRecorder is the stack-owned metadata-only dispatch recorder.
	runRecorder *runs.Recorder
	runStack    string

	// limitsPolicy is the compiled rate-limits policy (nil when no
	// limits: block is configured). toolPolicy is the compiled per-tool
	// policy (nil when the key was omitted). Guarded by limitsMu: both are
	// swapped together by the hot-reload hook and read by the status closures.
	limitsMu     sync.Mutex
	limitsPolicy *limits.Policy
	toolPolicy   *toolpolicy.Policy

	// experimentalFlags holds the resolved experimental flag display list
	// (enabled flags only, sorted). Stored behind an atomic pointer so the
	// hot-reload hook can swap it without racing the /api/status features
	// closure.
	experimentalFlags atomic.Pointer[experimentalState]
}

// experimentalState is the resolved experimental flag set derived from a
// stack's `experimental:` map plus GRIDCTL_EXPERIMENTAL_* env overrides.
type experimentalState struct {
	features []api.FeatureStatus
}

// telemetryWiring bundles the three per-signal writers + the otlptrace
// exporter that feeds TracesFileClient. Lifecycle is owned by GatewayBuilder
// (Build/Run/waitForShutdown).
type telemetryWiring struct {
	logRouter      *telemetry.LogRouter
	metricsFlusher *telemetry.MetricsFlusher
	tracesClient   *telemetry.TracesFileClient
	tracesExporter *otlptrace.Exporter // started lazily inside Provider.RegisterExporter
}

// NewGatewayBuilder creates a GatewayBuilder.
func NewGatewayBuilder(cfg Config, stack *config.Stack, stackPath string, rt *runtime.Orchestrator, result *runtime.UpResult) *GatewayBuilder {
	return &GatewayBuilder{
		config:    cfg,
		stack:     stack,
		stackPath: stackPath,
		rt:        rt,
		result:    result,
	}
}

// SetVersion sets the gateway version string.
func (b *GatewayBuilder) SetVersion(v string) {
	b.version = v
}

// SetWebFS sets the function for getting embedded web files.
func (b *GatewayBuilder) SetWebFS(fn WebFSFunc) {
	b.webFS = fn
}

// SetExistingLogInfra allows reusing a log buffer/handler created earlier
// (e.g., in foreground mode where orchestrator events should also be captured).
func (b *GatewayBuilder) SetExistingLogInfra(buffer *logging.LogBuffer, handler slog.Handler) {
	b.existingBuffer = buffer
	b.existingHandler = handler
}

// SetVaultStore sets the vault store for API server injection and log redaction.
func (b *GatewayBuilder) SetVaultStore(v *vault.Store) {
	b.vaultStore = v
}

// SetPinStore sets the pin store for API server injection.
func (b *GatewayBuilder) SetPinStore(ps *pins.PinStore) {
	b.pinStore = ps
}

// SetSkillPinStore sets the skill pin store for API server injection and
// registry-refresh TOFU.
func (b *GatewayBuilder) SetSkillPinStore(ps *skillpins.Store) {
	b.skillPinStore = ps
}

// resolveSchemaPinning returns the effective gateway schema-pinning settings,
// applying the documented defaults (enabled, "warn", scan on) when the stack
// omits the security block or individual fields. Enabled and Scan are *bool
// so omitted fields inherit the default-on behavior rather than YAML's zero
// value.
func resolveSchemaPinning(stack *config.Stack) (enabled bool, action string, scan bool, scanIgnore []string) {
	enabled, action, scan = true, "warn", true
	if stack == nil || stack.Gateway == nil || stack.Gateway.Security == nil {
		return enabled, action, scan, nil
	}
	sp := stack.Gateway.Security.SchemaPinning
	if sp == nil {
		return enabled, action, scan, nil
	}
	if sp.Enabled != nil {
		enabled = *sp.Enabled
	}
	if sp.Action == "block" {
		action = "block"
	}
	if sp.Scan != nil {
		scan = *sp.Scan
	}
	return enabled, action, scan, sp.ScanIgnore
}

// schemaPinningDefaultActionNotice returns the apply notice for a stack that
// pins at least one enabled server and leaves schema_pinning.action unset,
// so drift falls back to warn. It reads the raw Action field: an explicit
// warn is silent. It returns "" when no notice applies.
func schemaPinningDefaultActionNotice(stack *config.Stack) string {
	if stack == nil {
		return ""
	}
	if enabled, _, _, _ := resolveSchemaPinning(stack); !enabled {
		return ""
	}
	if g := stack.Gateway; g != nil && g.Security != nil && g.Security.SchemaPinning != nil && g.Security.SchemaPinning.Action != "" {
		return ""
	}
	for i := range stack.MCPServers {
		srv := &stack.MCPServers[i]
		if srv.IsEnabled() && (srv.PinSchemas == nil || *srv.PinSchemas) {
			return "schema pinning: drift is logged and the changed definitions keep being served (action defaults to warn). " +
				"Set gateway.security.schema_pinning.action: block to hold a drifted server until 'gridctl pins approve', " +
				"or action: warn to silence this notice"
		}
	}
	return ""
}

// applyReloadedGatewaySettings applies live gateway settings after a
// non-initial reload that changed one of them. Stackless initialize does
// not call it. Restart-only fields are refused before this hook runs. The
// installed schema verifier is kept; only its action changes. toBlock is a
// transition into block: that case re-verifies each registered server so an
// existing drift becomes a hold. Leaving block also re-verifies, so warn pins
// additions that block held and their stored status leaves drift. A reload
// that keeps the action unchanged does not re-verify.
func applyReloadedGatewaySettings(gw *mcp.Gateway, toolPins *pins.PinStore, skillPins *skillpins.Store, apiServer *api.Server, cfg *config.Stack, toBlock bool) {
	if gw == nil {
		return
	}
	format := ""
	maxBytes := 0
	action := "warn"
	scan := true
	var ignore []string
	if cfg != nil && cfg.Gateway != nil {
		if cfg.Gateway.OutputFormat != "" && cfg.Gateway.OutputFormat != "json" {
			format = cfg.Gateway.OutputFormat
		}
		maxBytes = cfg.Gateway.MaxToolResultBytes
		if cfg.Gateway.Security != nil && cfg.Gateway.Security.SchemaPinning != nil {
			sp := cfg.Gateway.Security.SchemaPinning
			if sp.Action != "" {
				action = sp.Action
			}
			if sp.Scan != nil {
				scan = *sp.Scan
			}
			ignore = append([]string(nil), sp.ScanIgnore...)
		}
	}
	gw.SetDefaultOutputFormat(format)
	gw.SetMaxToolResultBytes(maxBytes)
	if toolPins != nil {
		toolPins.SetScanConfig(scan, ignore)
	}
	if skillPins != nil {
		skillPins.SetScanConfig(scan, ignore)
	}
	if apiServer != nil {
		apiServer.RefreshContextPinScan()
	}
	sv := gw.SchemaVerifier()
	if sv == nil {
		return
	}
	// Do not call SetSchemaVerifier here. It rewrites the verifier, which
	// verification paths read without the gateway lock.
	fromBlock := action != "block" && gw.PinAction() == "block"
	if toBlock || gw.PinAction() != action {
		gw.SetPinAction(action)
	}
	if !toBlock && !fromBlock {
		return
	}
	for _, set := range gw.Router().ReplicaSets() {
		if set == nil {
			continue
		}
		if err := gw.ReverifyServerPins(context.Background(), set.Name()); err != nil {
			slog.Error("schema pin re-verify failed", "server", set.Name(), "error", err)
		}
	}
}

// installSchemaPinning shares a single pin store between the API server (for
// read-only inspection at /api/pins) and the gateway's TOFU verifier (for drift
// detection and the warn/block policy), so the UI reflects exactly what the
// gateway enforces. Disabling pinning leaves the verifier unset.
func installSchemaPinning(gateway *mcp.Gateway, server *api.Server, stack *config.Stack, ps *pins.PinStore) {
	if ps == nil {
		return
	}
	enabled, action, scan, scanIgnore := resolveSchemaPinning(stack)
	ps.SetScanConfig(scan, scanIgnore)
	if !enabled {
		return
	}
	server.SetPinStore(ps)
	gateway.SetSchemaVerifier(pins.NewGatewayAdapter(ps), action)
}

// installSkillPinning shares the skill pin store with the API server so
// /api/skill-pins reflects exactly what the registry refresh path records.
// Skill pins have no enabled toggle (silent first-pinning is their only
// observable effect, Article IX), but the advisory scanner honors the same
// knobs as tool pins so one scan_ignore list governs both finding sets.
func installSkillPinning(server *api.Server, stack *config.Stack, ps *skillpins.Store) {
	if ps == nil {
		return
	}
	_, _, scan, scanIgnore := resolveSchemaPinning(stack)
	ps.SetScanConfig(scan, scanIgnore)
	server.SetSkillPinStore(ps)
}

// BuildAndRun constructs the gateway and runs it until shutdown.
// This is the main blocking call that replaces the old runGateway() function.
func (b *GatewayBuilder) BuildAndRun(ctx context.Context, verbose bool) error {
	inst, err := b.Build(verbose)
	if err != nil {
		return err
	}
	return b.Run(ctx, inst, verbose)
}

// Build constructs all gateway components without starting the HTTP server.
func (b *GatewayBuilder) Build(verbose bool) (*GatewayInstance, error) {
	inst := &GatewayInstance{}

	// Phase 1: Create MCP Gateway
	inst.Gateway = mcp.NewGateway()
	inst.Gateway.SetDockerClient(b.rt.DockerClient())
	inst.Gateway.SetVersion(b.version)
	if b.stack.Gateway != nil {
		inst.Gateway.SetName(b.stack.Gateway.Name)
	}

	// Phase 1a: Enable code mode if configured
	codeModeEnabled := b.config.CodeMode
	if !codeModeEnabled && b.stack.Gateway != nil && b.stack.Gateway.CodeMode == "on" {
		codeModeEnabled = true
	}
	if codeModeEnabled {
		timeout := 30 * time.Second
		if b.stack.Gateway != nil && b.stack.Gateway.CodeModeTimeout > 0 {
			timeout = time.Duration(b.stack.Gateway.CodeModeTimeout) * time.Second
		}
		inst.Gateway.SetCodeMode(timeout)
	}
	mode, pins := toolDiscoveryFrom(b.stack)
	inst.Gateway.SetToolDiscovery(mode, pins)

	// Phase 1a2: Set default output format if configured
	if b.stack.Gateway != nil && b.stack.Gateway.OutputFormat != "" {
		inst.Gateway.SetDefaultOutputFormat(b.stack.Gateway.OutputFormat)
	}

	// Phase 1a3: Set max tool result bytes if configured
	if b.stack.Gateway != nil && b.stack.Gateway.MaxToolResultBytes != 0 {
		inst.Gateway.SetMaxToolResultBytes(b.stack.Gateway.MaxToolResultBytes)
	}

	// Phase 1a4: Install the per-client access policy (nil when no clients:
	// block is configured, preserving legacy "everyone sees everything").
	inst.Gateway.SetClientAccessPolicy(mcp.NewClientAccessPolicy(clientAccessSpec(b.stack)))

	// Phase 1a5: Install the tool-group policy (nil when no groups: block is
	// configured; group endpoints then 404).
	inst.Gateway.SetGroupPolicy(mcp.NewGroupPolicy(groupsSpec(b.stack)))

	// Phase 1a6: Install the skill exposure policy (nil when no skills:
	// block is configured, preserving "every active skill is exposed").
	inst.Gateway.SetSkillPolicy(mcp.NewSkillPolicy(skillsPolicySpec(b.stack)))

	// Phase 1b: Create registry server (internal MCP server)
	regDir := b.registryDir
	if regDir == "" {
		base, err := state.BaseDir()
		if err != nil {
			return nil, fmt.Errorf("resolving registry directory: %w", err)
		}
		regDir = filepath.Join(base, "registry")
	}
	registryStore := registry.NewStore(regDir)
	registryServer := registry.New(registryStore)
	inst.Gateway.SetSkillProvider(skillsext.New(registryStore))
	inst.RegistryServer = registryServer

	// Phase 2: Configure logging
	var logErr error
	inst.LogBuffer, inst.Handler, logErr = b.buildLogging(verbose)
	if logErr != nil {
		return nil, logErr
	}
	inst.Gateway.SetLogger(slog.New(inst.Handler))

	// Seed the in-memory log buffer from any pre-existing per-server
	// logs.jsonl files BEFORE registry init or any other component starts
	// emitting records. Otherwise live records can interleave with seeded
	// history and scramble ring ordering.
	b.seedLogsFromDisk(inst.LogBuffer, inst.Handler)

	// Initialize registry after logging is configured so warnings are captured
	if err := registryServer.Initialize(context.Background()); err != nil {
		slog.New(inst.Handler).Warn("registry initialization failed", "error", err)
	}

	// TOFU-pin the loaded skills. First sight pins silently; drift persists
	// until a human approves or resets (never auto-cleared by the daemon).
	inst.SkillPinStore = b.skillPinStore
	syncSkillPins(inst, slog.New(inst.Handler))

	// Name policy-denied active skills in the daemon log too: the apply
	// printer pass is skipped in foreground mode (this log line reaches the
	// terminal there), and denial must never be silent in any mode.
	if policy := inst.Gateway.CurrentSkillPolicy(); policy != nil {
		for _, sk := range registryStore.ActiveSkills() {
			if allowed, rule := policy.Evaluate(sk.Name); !allowed {
				slog.New(inst.Handler).Warn("skill denied by skills policy; not exposed or projected",
					"skill", sk.Name, "rule", rule)
			}
		}
	}

	if registryServer.HasContent() {
		inst.Gateway.Router().AddClient(registryServer)
		inst.Gateway.Router().RefreshTools()
	}

	// Lint active skills against group renames: a skill instructing the
	// model to call a tool by its original name will miss the renamed
	// surface. Best-effort warning, never an error.
	lintGroupRenamesAgainstSkills(inst.Gateway.CurrentGroupPolicy(), registryStore, slog.New(inst.Handler))

	// Phase 4: Get embedded web files
	var webFS fs.FS
	if b.webFS != nil {
		var err error
		webFS, err = b.webFS()
		if err != nil && verbose {
			fmt.Printf("Warning: no embedded web UI: %v\n", err)
		}
	}

	// Phase 4c: Downstream OAuth broker. A token-store failure degrades to
	// no brokering (oauth-type servers land in needs-auth with a clear
	// error) rather than blocking startup.
	if store, storeErr := mcpauth.NewTokenStore(""); storeErr != nil {
		slog.New(inst.Handler).Warn("oauth token store unavailable; downstream OAuth brokering disabled",
			"error", storeErr)
	} else {
		// The callback is fixed for this process. gateway.public_url is not
		// in the reload restart-required set, so a later edit needs a restart.
		redirect, insecureHTTP := oauthRedirectURL(b.stack, b.config.Port)
		if insecureHTTP {
			slog.New(inst.Handler).Warn("downstream OAuth redirect is not TLS; providers may refuse it",
				"redirect", redirect)
		}
		broker := mcpauth.NewBroker(store, redirect, slog.New(inst.Handler))
		broker.SetStateSink(inst.Gateway)
		if rh, ok := inst.Handler.(*logging.RedactingHandler); ok {
			broker.SetRedactor(rh.RegisterRedactValues)
		}
		inst.Broker = broker
	}

	// Phase 5: Create API server
	var apiErr error
	inst.APIServer, apiErr = b.buildAPIServer(inst.Gateway, inst.LogBuffer, webFS, inst.RegistryServer, inst.Handler, inst.Broker)
	if apiErr != nil {
		return nil, apiErr
	}
	if inst.Broker != nil {
		inst.APIServer.SetOAuthBroker(inst.Broker)
	}

	// Phase 6: Create HTTP server. JoinHostPort rather than string
	// concatenation so an IPv6 bind address is bracketed correctly.
	inst.HTTPServer = &http.Server{
		Addr:              net.JoinHostPort(b.effectiveBind(), strconv.Itoa(b.config.Port)),
		Handler:           inst.APIServer.Handler(),
		ReadHeaderTimeout: 10 * time.Second,
	}
	if err := b.checkExposure(slog.New(inst.Handler)); err != nil {
		return nil, err
	}

	return inst, nil
}

// telemetrySeedLimit caps the number of pre-restart entries replayed into a
// ring buffer at startup. Leaves room for new live entries and bounds
// startup I/O.
const telemetrySeedLimit = 500

// seedLogsFromDisk replays any existing per-server logs.jsonl into the
// shared in-memory log buffer. Called early in Build (before registry init
// or any other goroutine emits a record) so seeded history precedes live
// records in the ring.
func (b *GatewayBuilder) seedLogsFromDisk(buf *logging.LogBuffer, handler slog.Handler) {
	if b.stack == nil || buf == nil {
		return
	}
	logger := slog.New(handler)
	for i := range b.stack.MCPServers {
		srv := &b.stack.MCPServers[i]
		// Telemetry seeding skips parked servers. They are not registered.
		if srv.Name == "" || !srv.IsEnabled() || !srv.PersistLogs(b.stack) {
			continue
		}
		path, perr := state.TelemetryServerPath(b.stack.Name, srv.Name, "logs")
		if perr != nil {
			logger.Warn("telemetry: cannot resolve path", "server", srv.Name, "error", perr)
			continue
		}
		if err := buf.SeedFromFile(path, telemetrySeedLimit); err != nil {
			logger.Warn("telemetry: seed logs failed", "server", srv.Name, "path", path, "error", err)
		}
	}
}

// seedTracesFromDisk replays any existing per-server traces.jsonl into the
// shared tracing buffer. Called immediately after tracingProvider.Init —
// before the trace file exporter is registered and before registry init —
// so seeded traces don't interleave with live spans.
func (b *GatewayBuilder) seedTracesFromDisk(handler slog.Handler) {
	if b.stack == nil || b.tracingProvider == nil || b.tracingProvider.Buffer == nil {
		return
	}
	logger := slog.New(handler)
	for i := range b.stack.MCPServers {
		srv := &b.stack.MCPServers[i]
		if srv.Name == "" || !srv.IsEnabled() || !srv.PersistTraces(b.stack) {
			continue
		}
		path, perr := state.TelemetryServerPath(b.stack.Name, srv.Name, "traces")
		if perr != nil {
			logger.Warn("telemetry: cannot resolve path", "server", srv.Name, "error", perr)
			continue
		}
		if err := b.tracingProvider.Buffer.SeedFromFile(path, telemetrySeedLimit); err != nil {
			logger.Warn("telemetry: seed traces failed", "server", srv.Name, "path", path, "error", err)
		}
	}
}

// seedMetricsFromDisk replays any existing per-server metrics.jsonl into the
// accumulator's per-server totals AND the flusher's previous-snapshot map.
// Called from buildAPIServer after the flusher is constructed but before any
// Build phase can drive live tool calls — so seeded counters precede live
// observations and the first post-restart flush computes a real diff against
// the seeded baseline.
func (b *GatewayBuilder) seedMetricsFromDisk(handler slog.Handler) {
	if b.stack == nil || b.telemetry == nil || b.telemetry.metricsFlusher == nil {
		return
	}
	logger := slog.New(handler)
	for i := range b.stack.MCPServers {
		srv := &b.stack.MCPServers[i]
		if srv.Name == "" || !srv.IsEnabled() || !srv.PersistMetrics(b.stack) {
			continue
		}
		path, perr := state.TelemetryServerPath(b.stack.Name, srv.Name, "metrics")
		if perr != nil {
			logger.Warn("telemetry: cannot resolve path", "server", srv.Name, "error", perr)
			continue
		}
		if err := b.telemetry.metricsFlusher.SeedFromFile(path, telemetrySeedLimit); err != nil {
			logger.Warn("telemetry: seed metrics failed", "server", srv.Name, "path", path, "error", err)
		}
	}

	// Seed global prompt (skill) usage from the reserved namespace, persisted
	// off the stack-global metrics toggle (the registry is not a stack server).
	if b.stack.Telemetry != nil && b.stack.Telemetry.Persist.Metrics {
		ppath, perr := state.TelemetryServerPath(b.stack.Name, telemetry.PromptUsageNamespace, "metrics")
		if perr != nil {
			logger.Warn("telemetry: cannot resolve prompt-usage path", "error", perr)
		} else if err := b.telemetry.metricsFlusher.SeedPromptUsageFromFile(ppath, telemetrySeedLimit); err != nil {
			logger.Warn("telemetry: seed prompt usage failed", "path", ppath, "error", err)
		}
	}
}

// Run starts the HTTP server, registers MCP servers, and blocks until shutdown.
func (b *GatewayBuilder) Run(ctx context.Context, inst *GatewayInstance, verbose bool) error {
	gateway := inst.Gateway
	bufferHandler := inst.Handler

	// Declare before the listener accepts connections. Status() has no row
	// for a server until registration commits, so an empty list would
	// otherwise make /ready return 200. Nil only in test constructors;
	// stackless serve passes an empty UpResult. listenerStack is the stack
	// RegisterAll will read, which is b.stack until a resolved copy exists.
	if b.result != nil {
		stack := b.listenerStack()
		decls := make([]mcp.ExpectedRegistration, 0, len(b.result.MCPServers))
		for _, server := range b.result.MCPServers {
			decls = append(decls, expectedFromResult(server, stack))
		}
		gateway.ExpectRegistration(decls...)
	}

	// Start periodic session cleanup
	gateway.StartCleanup(ctx)
	defer gateway.Close()

	// Start HTTP server
	serverErr := make(chan error, 1)
	go func() {
		if err := inst.HTTPServer.ListenAndServe(); err != nil && err != http.ErrServerClosed {
			serverErr <- err
		}
	}()

	// Give the server a moment to fail if port is in use
	select {
	case err := <-serverErr:
		_ = state.Delete(b.stack.Name)
		return fmt.Errorf("failed to start server on port %d: %w", b.config.Port, err)
	case <-time.After(100 * time.Millisecond):
		// Server started successfully
	}

	// Register MCP servers (after HTTP server is running for health checks)
	registrar := NewServerRegistrar(gateway, b.config.NoExpand)
	registrar.SetLogger(slog.New(bufferHandler))
	if rh, ok := bufferHandler.(*logging.RedactingHandler); ok {
		registrar.SetRedactor(rh.RegisterRedactValues)
	}
	if b.rt != nil {
		registrar.SetRuntime(b.rt.Runtime())
	}
	registrar.SetBasePort(b.config.BasePort)
	if inst.Broker != nil {
		registrar.SetAuthBroker(inst.Broker)
		// After a successful login, register the server from the applied
		// stack so it comes live without a restart or another reload.
		// Detached from the login request's context: registration outlives it.
		inst.Broker.SetOnAuthorized(func(name string) {
			go b.registerAuthorized(context.WithoutCancel(ctx), name, slog.New(bufferHandler), registrar.RegisterOne)
		})
	}
	registrar.RegisterAll(ctx, b.result, b.listenerStack(), b.stackPath)
	b.recordStartupSecretFailures(gateway)
	lintPolicyRules(b.stack, gateway.Router(), slog.New(bufferHandler))

	// Start periodic health monitoring and autoscaler tick loop.
	gateway.StartHealthMonitor(ctx, mcp.DefaultHealthCheckInterval)
	gateway.StartAutoscaler(ctx, mcp.DefaultAutoscalerInterval)

	// Start background skill update check (non-blocking)
	if base, err := state.BaseDir(); err == nil {
		skills.CheckUpdatesBackground(
			filepath.Join(base, "registry"),
			slog.New(bufferHandler),
		)
	}

	// Start the telemetry metrics flusher (no-op when no server opts in).
	if b.telemetry != nil && b.telemetry.metricsFlusher != nil {
		b.telemetry.metricsFlusher.Start()
	}

	// Set up hot reload
	b.setupHotReload(ctx, inst, registrar, bufferHandler, verbose)

	if verbose {
		b.printEndpoints(inst)
	}

	// Foreground readiness callback: listener serving + servers registered,
	// mirroring what /ready reports to the daemon parent's health-wait.
	if b.config.OnReady != nil {
		b.config.OnReady(b.config.Port)
	}

	// Wait for shutdown signal or server error
	return b.waitForShutdown(ctx, inst, bufferHandler, serverErr, verbose)
}

// registerAuthorized registers one enabled server from the applied stack
// after a successful login. It reads only that published stack, never
// b.stack. A nil pointer means no stack has been applied. The stack is
// read-only. A missing or disabled server logs one warning and returns.
func (b *GatewayBuilder) registerAuthorized(ctx context.Context, name string, logger *slog.Logger, register func(context.Context, config.MCPServer, []ReplicaRuntime, string) error) {
	if logger == nil {
		logger = logging.NewDiscardLogger()
	}
	srv, ok := enabledAppliedServer(b.appliedStack(), name)
	if !ok {
		logger.Warn("authorized server is not an enabled server in the applied stack; not registering", "server", name)
		return
	}
	if register == nil {
		logger.Warn("re-registration after authorization failed", "server", name, "error", errors.New("nil register function"))
		return
	}
	if err := register(ctx, srv, nil, b.stackPath); err != nil {
		logger.Warn("re-registration after authorization failed", "server", name, "error", err)
	}
}

func enabledAppliedServer(stack *config.Stack, name string) (config.MCPServer, bool) {
	if stack == nil || name == "" {
		return config.MCPServer{}, false
	}
	for _, srv := range stack.MCPServers {
		if srv.Name == name && srv.IsEnabled() {
			return srv, true
		}
	}
	return config.MCPServer{}, false
}

// buildLogging creates or reuses the log buffer and handler.
// The returned handler chain is: RedactingHandler → BufferHandler → inner (JSON/Text [+ file]).
func (b *GatewayBuilder) buildLogging(verbose bool) (*logging.LogBuffer, slog.Handler, error) {
	if b.existingBuffer != nil && b.existingHandler != nil {
		return b.existingBuffer, b.existingHandler, nil
	}

	logBuffer := logging.NewLogBuffer(1000)

	logLevel := effectiveLogLevel(b.config)

	var innerHandler slog.Handler
	if verbose {
		innerHandler = slog.NewJSONHandler(os.Stderr, &slog.HandlerOptions{Level: logLevel})
	} else if b.config.DaemonChild {
		innerHandler = slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: logLevel})
	}

	// Wire file output: CLI flag takes precedence over stack.yaml logging.file.
	logFilePath := b.config.LogFile
	if logFilePath == "" && b.stack.Logging != nil {
		logFilePath = b.stack.Logging.File
	}
	if logFilePath != "" {
		fileOpts := logging.FileOpts{}
		if b.stack.Logging != nil {
			fileOpts.MaxSizeMB = b.stack.Logging.MaxSizeMB
			fileOpts.MaxAgeDays = b.stack.Logging.MaxAgeDays
			fileOpts.MaxBackups = b.stack.Logging.MaxBackups
		}
		fileHandler, err := logging.NewFileHandler(logFilePath, fileOpts)
		if err != nil {
			return nil, nil, err
		}
		if innerHandler != nil {
			innerHandler = logging.NewMultiHandler(innerHandler, fileHandler)
		} else {
			innerHandler = fileHandler
		}
	}

	bufferHandler := logging.NewBufferHandler(logBuffer, innerHandler)
	redactHandler := logging.NewRedactingHandler(bufferHandler)

	// Register vault values for redaction
	if b.vaultStore != nil {
		redactHandler.RegisterRedactValues(b.vaultStore.Values())
		logging.RegisterSensitiveValues(b.vaultStore.Values()...)
	}
	registerOTLPHeaderValues(b.stack)

	// Log startup entry when writing to a file
	if logFilePath != "" {
		maxSizeMB := 100
		if b.stack.Logging != nil && b.stack.Logging.MaxSizeMB > 0 {
			maxSizeMB = b.stack.Logging.MaxSizeMB
		}
		slog.New(redactHandler).Info("log file opened",
			"path", logFilePath,
			"rotation", fmt.Sprintf("%dMB", maxSizeMB))
	}

	// Wrap the existing chain with the telemetry log router. The router is
	// always installed; per-server file fan-out only kicks in when
	// AddServer is called for a given component. This keeps the install
	// cost zero for stacks that don't opt in.
	router := telemetry.NewLogRouter(redactHandler)
	if b.telemetry == nil {
		b.telemetry = &telemetryWiring{}
	}
	b.telemetry.logRouter = router
	router.SetSelfLogger(slog.New(redactHandler))

	return logBuffer, router, nil
}

func installGatewayOAuth(server *api.Server, auth *config.AuthConfig) {
	if server == nil || auth == nil {
		return
	}
	cfg := resourceauth.Config{
		Issuer:         auth.Issuer,
		Audience:       auth.Audience,
		JWKSURL:        auth.JWKSURL,
		RequiredScopes: append([]string(nil), auth.RequiredScopes...),
		IdentityClaim:  auth.IdentityClaimOrDefault(),
	}
	client := &http.Client{Timeout: 10 * time.Second}
	verifier, err := resourceauth.New(context.Background(), cfg, client)
	if err != nil {
		slog.Warn("oauth discovery failed; protected routes answer 503 until the issuer is reachable",
			"issuer_host", auth.IssuerHost(), "category", resourceauth.CategoryDiscoveryUnavailable)
	}
	server.SetOAuth(verifier, cfg)
}

// effectiveBind resolves the listen address across both sources: the CLI
// flag wins, then the stack's gateway.bind, then the loopback default.
func (b *GatewayBuilder) effectiveBind() string {
	return reload.EffectiveBind(b.listenerStack(), b.config.Bind)
}

// ErrUnauthenticatedExposure is returned when the gateway would listen
// beyond loopback with no authentication configured.
var ErrUnauthenticatedExposure = errors.New("refusing to start: unauthenticated gateway on a non-loopback address")

// ErrUnrestrictedOrigins is returned when a non-loopback bind has no
// explicit origin allowlist and the insecure override is not set.
var ErrUnrestrictedOrigins = errors.New("refusing to start: unrestricted CORS origins on a non-loopback address")

// checkExposure refuses a listener reachable beyond loopback unless
// authentication and an explicit origin allowlist are configured, or the
// named insecure override is set. Loopback is unchanged.
//
// Auth is checked first. The origins check runs whenever auth did not
// return, including when the override let an unauthenticated widened bind
// continue. Appending the origins check after an early success return
// would never see that configuration.
func (b *GatewayBuilder) checkExposure(log *slog.Logger) error {
	if bindIsLoopback(b.effectiveBind()) {
		return nil
	}
	authStack := b.listenerStack()
	authConfigured := authStack != nil && authStack.Gateway != nil &&
		authStack.Gateway.Auth.Configured()
	if !authConfigured {
		if b.allowUnauthenticated() {
			// The override is deliberately noisy on every start: a one-time
			// acknowledgement that goes silent is one the operator forgets.
			log.Warn("gateway is reachable from other hosts with no authentication; continuing because the insecure override is set",
				"bind", b.effectiveBind(), "port", b.config.Port)
		} else {
			return fmt.Errorf("%w (bind %s, port %d)\n"+
				"  The API, web UI, and gateway would accept unauthenticated requests from any host that can reach this machine.\n"+
				"  Choose one:\n"+
				"    1. Configure authentication: set gateway.auth in stack.yaml (type: bearer, token: \"${YOUR_TOKEN}\")\n"+
				"    2. Listen on loopback only: drop --bind/--bind-all and gateway.bind\n"+
				"    3. Accept the risk: pass --insecure-allow-unauthenticated, or set gateway.insecure_allow_unauthenticated: true",
				ErrUnauthenticatedExposure, b.effectiveBind(), b.config.Port)
		}
	}
	if originsUnrestricted(b.listenerStack()) {
		if b.allowUnauthenticated() {
			log.Warn("gateway is reachable from other hosts with unrestricted CORS origins; continuing because --insecure-allow-unauthenticated is set",
				"bind", b.effectiveBind(), "port", b.config.Port)
		} else {
			return fmt.Errorf("%w (bind %s, port %d)\n"+
				"  Cross-origin browser requests would be accepted from any website that can reach this listener.\n"+
				"  Choose one:\n"+
				"    1. Set gateway.allowed_origins in stack.yaml to the origins that will load the UI\n"+
				"    2. Listen on loopback only: drop --bind/--bind-all and gateway.bind\n"+
				"    3. Accept the risk: pass --insecure-allow-unauthenticated, or set gateway.insecure_allow_unauthenticated: true",
				ErrUnrestrictedOrigins, b.effectiveBind(), b.config.Port)
		}
	}
	if b.stack == nil || b.stack.Gateway == nil || b.stack.Gateway.PublicURL == "" {
		log.Warn("server card will advertise an endpoint only for Hosts in gateway.allowed_hosts",
			"bind", b.effectiveBind(), "port", b.config.Port)
	}
	return nil
}

func originsUnrestricted(stack *config.Stack) bool {
	if stack == nil || stack.Gateway == nil || len(stack.Gateway.AllowedOrigins) == 0 {
		return true
	}
	for _, origin := range stack.Gateway.AllowedOrigins {
		if origin == "*" {
			return true
		}
	}
	return false
}

// oauthRedirectURL returns the downstream OAuth callback. A configured
// gateway.public_url is the base, trailing slash trimmed and any path
// prefix kept, plus the callback path. Otherwise the callback is the
// loopback listener, byte-identical to the historical default. insecureHTTP
// is true only when that public URL uses http on a non-loopback host.
// Callers warn and still use the value; startup does not refuse it.
func oauthRedirectURL(stack *config.Stack, port int) (redirect string, insecureHTTP bool) {
	redirect = fmt.Sprintf("http://localhost:%d%s", port, mcpauth.CallbackPath)
	if stack == nil || stack.Gateway == nil || stack.Gateway.PublicURL == "" {
		return redirect, false
	}
	base := strings.TrimRight(stack.Gateway.PublicURL, "/")
	redirect = base + mcpauth.CallbackPath
	u, err := url.Parse(stack.Gateway.PublicURL)
	if err != nil || u.Scheme != "http" || mcp.HostIsLoopback(u.Hostname()) {
		return redirect, false
	}
	return redirect, true
}

// startupOriginsMode classifies the effective bind and allowlist for the
// security report. It must not be derived from the hardcoded localhost
// gateway address.
func startupOriginsMode(bind string, origins []string) (string, int) {
	unrestricted := len(origins) == 0
	for _, origin := range origins {
		if origin == "*" {
			unrestricted = true
			break
		}
	}
	switch {
	case bindIsLoopback(bind) && unrestricted:
		return "loopback-wildcard", len(origins)
	case bindIsLoopback(bind):
		return "loopback-allowlist", len(origins)
	case unrestricted:
		return "wildcard-override", len(origins)
	default:
		return "allowlist", len(origins)
	}
}

// allowUnauthenticated resolves the escape hatch across both sources. The
// stack field exists alongside the flag on purpose: a flag can be dropped by
// whatever wraps the process (launchd, a Homebrew service, a Dockerfile CMD
// whose arguments a user replaces), and losing the override silently turns
// into a daemon that will not start.
func (b *GatewayBuilder) allowUnauthenticated() bool {
	return reload.AllowUnauthenticated(b.listenerStack(), b.config.AllowUnauthenticated)
}

// buildAPIServer creates and configures the API server.
func (b *GatewayBuilder) buildAPIServer(gateway *mcp.Gateway, logBuffer *logging.LogBuffer, webFS fs.FS, registryServer *registry.Server, handler slog.Handler, broker *mcpauth.Broker) (*api.Server, error) {
	server := api.NewServer(gateway, webFS)
	server.SetDockerClient(b.rt.DockerClient())
	if b.rt != nil {
		// Container teardown for POST /api/reset; the reset engine's
		// other managers are lazily built inside the API server.
		server.SetResetRuntime(b.rt)
	}
	server.SetStackName(b.stack.Name)
	server.SetStackFile(b.config.StackPath)
	server.SetOverrideSelection(b.config.OverridePath, b.config.NoOverride)
	server.SetLogBuffer(logBuffer)
	server.SetProvisionerRegistry(provisioner.NewRegistry(), "gridctl")
	server.SetGatewayAddr(fmt.Sprintf("http://localhost:%d", b.config.Port))

	runtimeStack := b.listenerStack()
	var configuredOrigins []string
	if runtimeStack != nil && runtimeStack.Gateway != nil {
		configuredOrigins = runtimeStack.Gateway.AllowedOrigins
	}
	if len(configuredOrigins) > 0 {
		server.SetAllowedOrigins(configuredOrigins)
	} else {
		// Reachable only on loopback or under the insecure override.
		// checkExposure refuses this fallback on a widened bind otherwise.
		server.SetAllowedOrigins([]string{"*"})
	}
	mode, count := startupOriginsMode(b.effectiveBind(), configuredOrigins)
	server.SetStartupOrigins(mode, count)
	if b.stack.Gateway != nil {
		server.SetServerCard(b.stack.Gateway.Description, b.stack.Gateway.PublicURL)
	}

	// Unset means loopback-only, so an absent Gateway block needs no branch.
	if runtimeStack != nil && runtimeStack.Gateway != nil {
		server.SetAllowedHosts(runtimeStack.Gateway.AllowedHosts)
	}

	if runtimeStack != nil && runtimeStack.Gateway != nil && runtimeStack.Gateway.Auth != nil && runtimeStack.Gateway.Auth.Type == "oauth" {
		installGatewayOAuth(server, runtimeStack.Gateway.Auth)
	} else {
		applyGatewayAuth(runtimeStack, server.SetAuth)
	}

	if registryServer != nil {
		server.SetRegistryServer(registryServer)
	}

	if b.vaultStore != nil {
		server.SetVaultStore(b.vaultStore)
	}

	installSchemaPinning(gateway, server, b.stack, b.pinStore)
	installSkillPinning(server, b.stack, b.skillPinStore)

	// Wire token usage metrics
	counter, err := b.buildTokenCounter()
	if err != nil {
		return nil, err
	}
	accumulator := metrics.NewAccumulator(10000)
	observer := metrics.NewObserver(counter, accumulator)
	b.wireExperimentalFlags(server, handler)
	gateway.SetToolCallObserver(observer)
	gateway.SetPromptGetObserver(observer)
	b.applyRuns(gateway, server, b.stack, slog.New(handler))
	gateway.SetTokenCounter(counter)
	gateway.SetFormatSavingsRecorder(accumulator)
	server.SetMetricsAccumulator(accumulator)
	server.SetTokenizerName(b.tokenizerName())

	// Telemetry persistence: wire the metrics flusher. Adding per-server
	// outputs happens in wireTelemetryPersistence after the tracing
	// provider is initialized below — keeps all opt-in writers grouped.
	if b.telemetry == nil {
		b.telemetry = &telemetryWiring{}
	}
	b.telemetry.metricsFlusher = telemetry.NewMetricsFlusher(accumulator, 0)
	if handler != nil {
		b.telemetry.metricsFlusher.SetLogger(slog.New(handler))
	}

	// Rate limits: compile the limits: block, install the pre-call gates
	// on the gateway, and expose the state snapshot to GET /api/limits.
	// The status closure re-reads the live policy so hot-reload swaps are
	// reflected immediately.
	limitsLogger := slog.Default()
	if handler != nil {
		limitsLogger = slog.New(handler)
	}
	b.applyCallGates(gateway, b.stack, limitsLogger)
	server.SetLimitsStatusFunc(func() limits.StatusReport {
		return b.currentLimitsPolicy().Status()
	})
	server.SetPolicyStatusFunc(func() toolpolicy.StatusReport {
		return b.policyStatus(gateway)
	})

	// Wire the wizard's "Discover tools" probe. Scope: external URL
	// servers only — container / stdio / local-process / SSH / OpenAPI are
	// curated post-deploy from the Stack sidebar.
	probeCache := probe.NewCache(probe.DefaultTTL)
	prober := probe.NewProber(probeCache)
	if handler != nil {
		prober.SetLogger(slog.New(handler).With("subsystem", "probe"))
	}
	if broker != nil {
		prober.SetOAuthSource(broker.HeaderSourceForResource)
	}
	server.SetProber(prober)

	// Wire the wizard's OpenAPI spec preview. Separate from the probe above,
	// which deliberately refuses OpenAPI: the probe speaks MCP and yields
	// tools, while curating a spec needs the method, path, and tags that tool
	// conversion discards.
	var previewLogger *slog.Logger
	if handler != nil {
		previewLogger = slog.New(handler).With("subsystem", "openapi-preview")
	}
	server.SetOpenAPIPreviewer(openapipreview.New(
		openapipreview.NewCache(openapipreview.DefaultTTL), previewLogger))

	// Wire distributed tracing and optional OTLP metrics. Both are read at
	// startup; a later edit requires a restart, matching the existing tracing
	// block.
	tracingCfg := buildTracingConfig(b.stack.Gateway)
	tracingCfg.Metrics = buildMetricsConfig(b.stack.Gateway)
	tracingProvider := tracing.NewProvider(tracingCfg)
	serviceName := ""
	if b.stack != nil {
		serviceName = b.stack.Name
	}
	tracingProvider.SetResourceIdentity(serviceName, b.version)
	if handler != nil {
		tracingProvider.SetLogger(slog.New(handler))
	}
	if err := tracingProvider.Init(context.Background()); err != nil {
		slog.New(handler).Warn("tracing init failed", "error", err)
	}
	otelObserver := metrics.NewOTelObserver(func() []metrics.ReplicaSample {
		return replicaSamples(gateway)
	}, runsDropCallback(b.runRecorder))
	if eh := tracingProvider.ErrorHandler(); eh != nil {
		eh.SetRecorder(otelObserver.NoteExportFailure)
	}
	gateway.SetDispatchObserver(otelObserver)
	b.tracingProvider = tracingProvider
	server.SetTraceBuffer(tracingProvider.Buffer)

	// Seed the trace buffer from disk before live spans land in it. Done
	// here (not later in Build) because registry init and other Build
	// stages can begin emitting spans the moment the provider is live.
	b.seedTracesFromDisk(handler)

	// Telemetry persistence: register the trace file client as an extra
	// span exporter alongside the in-memory buffer and the optional OTLP
	// exporter. The exporter is started during otlptrace.NewUnstarted ->
	// exporter.Start; failure is logged and the in-memory tracing path
	// continues unaffected.
	if tracingCfg.Enabled && b.telemetry != nil {
		client := telemetry.NewTracesFileClient()
		if handler != nil {
			client.SetLogger(slog.New(handler))
		}
		exporter, err := otlptrace.New(context.Background(), client)
		if err != nil {
			slog.New(handler).Warn("telemetry trace exporter init failed; per-server traces.jsonl disabled",
				"error", err)
		} else {
			b.telemetry.tracesClient = client
			b.telemetry.tracesExporter = exporter
			tracingProvider.RegisterExporter(exporter)
		}
	}

	// Apply the current stack's per-server persistence settings.
	b.applyTelemetryConfig(server, handler)

	// Seed the metrics accumulator from disk after writers are registered
	// (so per-server directories exist) and before the flusher goroutine
	// starts in Run. The seed updates both the accumulator's per-server
	// totals and the flusher's prev map atomically — so the first post-
	// restart flush emits a real diff against the seeded baseline rather
	// than a fresh reset.
	b.seedMetricsFromDisk(handler)

	return server, nil
}

// clientAccessSpec translates the stack's optional `clients:` block into the
// config-agnostic spec the gateway consumes. Returns nil when no block is
// configured, which the gateway treats as "every client sees every tool".
func clientAccessSpec(stack *config.Stack) *mcp.ClientAccessSpec {
	if stack == nil || stack.Clients == nil {
		return nil
	}
	spec := &mcp.ClientAccessSpec{
		Default:  stack.Clients.Default,
		Profiles: make(map[string]mcp.ClientProfileSpec, len(stack.Clients.Profiles)),
	}
	for name, profile := range stack.Clients.Profiles {
		spec.Profiles[name] = mcp.ClientProfileSpec{
			Aliases: profile.Aliases,
			Servers: profile.Servers,
			Tools:   profile.Tools,
		}
	}
	return spec
}

// skillsPolicySpec translates the stack's optional `skills:` block into the
// config-agnostic spec the gateway consumes. Returns nil when no block is
// configured, which the gateway treats as "every active skill is exposed".
func skillsPolicySpec(stack *config.Stack) *mcp.SkillPolicySpec {
	if stack == nil || stack.Skills == nil {
		return nil
	}
	return &mcp.SkillPolicySpec{
		Default: stack.Skills.Default,
		Allow:   stack.Skills.Allow,
		Deny:    stack.Skills.Deny,
	}
}

// groupsSpec translates the stack's optional `groups:` block into the
// config-agnostic spec the gateway consumes. Returns nil when no block is
// configured, which compiles to a nil policy (no group endpoints).
func groupsSpec(stack *config.Stack) mcp.GroupsSpec {
	if stack == nil || len(stack.Groups) == 0 {
		return nil
	}
	spec := make(mcp.GroupsSpec, len(stack.Groups))
	for name, g := range stack.Groups {
		overrides := make(map[string]mcp.GroupOverrideSpec, len(g.Overrides))
		for canonical, ov := range g.Overrides {
			overrides[canonical] = mcp.GroupOverrideSpec{
				Name:            ov.Name,
				Description:     ov.Description,
				ReadOnlyHint:    ov.ReadOnlyHint,
				DestructiveHint: ov.DestructiveHint,
				IdempotentHint:  ov.IdempotentHint,
				OpenWorldHint:   ov.OpenWorldHint,
			}
		}
		spec[name] = mcp.GroupSpec{
			Description: g.Description,
			Servers:     g.Servers,
			Tools:       g.Tools,
			Exclude:     g.Exclude,
			Overrides:   overrides,
		}
	}
	return spec
}

// applyReloadedToolDiscovery installs the stack discovery mode after a
// reload. SetToolDiscovery re-fingerprints sessions and subscribers, so a
// discovery-only edit notifies affected views without container work.
func applyReloadedToolDiscovery(gw *mcp.Gateway, cfg *config.Stack) {
	if gw == nil {
		return
	}
	mode, pins := toolDiscoveryFrom(cfg)
	gw.SetToolDiscovery(mode, pins)
}

// toolDiscoveryFrom returns the stack discovery mode and pinned set.
// A nil block, an empty mode, and mode full all mean full. Stackless
// startup (nil gateway) defaults to full.
func toolDiscoveryFrom(stack *config.Stack) (string, []string) {
	if stack == nil || stack.Gateway == nil || stack.Gateway.ToolDiscovery == nil {
		return mcp.DiscoveryFull, nil
	}
	td := stack.Gateway.ToolDiscovery
	mode := td.Mode
	if mode == "" {
		mode = mcp.DiscoveryFull
	}
	return mode, append([]string(nil), td.AlwaysExpose...)
}

// lintGroupRenamesAgainstSkills warns when an active skill's SKILL.md still
// references the ORIGINAL unprefixed name of a tool a group renames: agents
// following the skill would call a name the group no longer exposes. A
// best-effort substring scan; renames stay valid regardless.
func lintGroupRenamesAgainstSkills(policy *mcp.GroupPolicy, store *registry.Store, logger *slog.Logger) {
	renames := policy.RenamedOriginals()
	if len(renames) == 0 || store == nil {
		return
	}
	for _, skill := range store.ActiveSkills() {
		for group, byCanonical := range renames {
			for canonical, exposed := range byCanonical {
				_, original, err := mcp.ParsePrefixedTool(canonical)
				if err != nil || original == exposed {
					continue
				}
				if skillMentionsTool(skill.Body, original) {
					logger.Warn("active skill references a tool renamed by a group",
						"skill", skill.Name, "group", group,
						"original", original, "renamed_to", exposed,
						"hint", "clients linked to the group see only the renamed tool")
				}
			}
		}
	}
}

// skillMentionsTool reports whether body references toolName as a whole
// word. Word-boundary matching keeps short tool names ("get", "run") from
// flagging nearly every skill the way a bare substring scan would.
func skillMentionsTool(body, toolName string) bool {
	re, err := regexp.Compile(`(^|[^a-zA-Z0-9_-])` + regexp.QuoteMeta(toolName) + `($|[^a-zA-Z0-9_-])`)
	if err != nil {
		return strings.Contains(body, toolName)
	}
	return re.MatchString(body)
}

// applyCallGates compiles the stack's policy: and limits: blocks and
// installs them as one slice, policy ahead of rate limits. CarryOver adopts
// live rate buckets so enforcement survives hot reloads. Both absent
// installs nil gates, the zero-cost legacy path. An empty policy: block
// still installs its gate.
func (b *GatewayBuilder) applyCallGates(gateway *mcp.Gateway, stack *config.Stack, logger *slog.Logger) {
	b.limitsMu.Lock()
	old := b.limitsPolicy
	b.limitsMu.Unlock()

	newLimits, newPolicy := ApplyCallGates(gateway, stack, logger, old)

	b.limitsMu.Lock()
	b.limitsPolicy = newLimits
	b.toolPolicy = newPolicy
	b.limitsMu.Unlock()
}

// ApplyCallGates is the production gate installer. Policy runs before rate
// limits so a blocked call does not consume a token. A nil result means that
// block was omitted. Integration tests call this so they share the daemon's
// order instead of assembling the slice by hand.
func ApplyCallGates(gateway *mcp.Gateway, stack *config.Stack, logger *slog.Logger, previousLimits *limits.Policy) (*limits.Policy, *toolpolicy.Policy) {
	if stack == nil {
		if gateway != nil {
			gateway.SetCallGates(nil)
		}
		return nil, nil
	}
	newLimits := limits.NewPolicy(stack.Limits, logger)
	newLimits.CarryOver(previousLimits)
	newPolicy := toolpolicy.NewPolicy(stack.Policy, logger)
	var gates []mcp.CallGate
	if g := newPolicy.Gates(); len(g) > 0 {
		gates = append(gates, g...)
	}
	if g := newLimits.Gates(); len(g) > 0 {
		gates = append(gates, g...)
	}
	if gateway != nil {
		if len(gates) == 0 {
			gateway.SetCallGates(nil)
		} else {
			gateway.SetCallGates(gates)
		}
	}
	return newLimits, newPolicy
}

// policyStatus evaluates the pre-whitelist catalog with the live policy.
// Hidden tools appear with the verdict dispatch would apply if they were
// exposed, and exposed is false. Dispatch itself rejects those names before
// any gate.
func (b *GatewayBuilder) policyStatus(gateway *mcp.Gateway) toolpolicy.StatusReport {
	pol := b.currentToolPolicy()
	if pol == nil || gateway == nil || gateway.Router() == nil {
		return toolpolicy.EmptyStatus()
	}
	exposed := map[string]bool{}
	for _, tool := range gateway.Router().AggregatedTools() {
		exposed[tool.Name] = true
	}
	catalog := gateway.Router().AllCatalogTools()
	entries := make([]toolpolicy.CatalogEntry, 0, len(catalog))
	for _, tool := range catalog {
		entries = append(entries, toolpolicy.CatalogEntry{
			Name:        tool.Name,
			Annotations: tool.Annotations,
			Exposed:     exposed[tool.Name],
		})
	}
	return pol.StatusWithCatalog(entries)
}

// lintPolicyRules warns once per literal rule whose name is absent from the
// pre-whitelist catalog. It never lints AggregatedTools: a rule naming a
// whitelist-hidden tool is defense in depth and must not warn. A
// never-started or scaled-to-zero server can still warn because the catalog
// falls back to the filtered cache. Never an error.
func lintPolicyRules(stack *config.Stack, router *mcp.Router, logger *slog.Logger) {
	if stack == nil || stack.Policy == nil || router == nil || logger == nil {
		return
	}
	known := map[string]struct{}{}
	for _, tool := range router.AllCatalogTools() {
		known[tool.Name] = struct{}{}
	}
	for i, rule := range stack.Policy.Rules {
		if !config.PolicyMatchLiteral(rule.Match) {
			continue
		}
		if _, ok := known[rule.Match]; ok {
			continue
		}
		logger.Warn("policy rule matches no known tool",
			"rule", i+1,
			"match", rule.Match,
			"hint", "the tool may arrive when its server starts; a never-started or scaled-to-zero server may only have its filtered cache")
	}
}

// currentLimitsPolicy returns the live policy under the swap lock.
func (b *GatewayBuilder) currentLimitsPolicy() *limits.Policy {
	b.limitsMu.Lock()
	defer b.limitsMu.Unlock()
	return b.limitsPolicy
}

// currentToolPolicy returns the live per-tool policy under the swap lock.
func (b *GatewayBuilder) currentToolPolicy() *toolpolicy.Policy {
	b.limitsMu.Lock()
	defer b.limitsMu.Unlock()
	return b.toolPolicy
}

// applyTelemetryConfig walks the stack's MCP servers and registers per-
// server file writers for every signal a server opts into. Idempotent:
// re-running with a changed stack adds new writers and removes ones that
// flipped to off. Used both at initial Build time and from the hot-reload
// callback so a YAML change takes effect without restarting the daemon.
func (b *GatewayBuilder) applyTelemetryConfig(apiServer *api.Server, handler slog.Handler) {
	_ = apiServer // reserved for Phase 3 (inventory hookup); keeps callers stable
	if b.telemetry == nil || b.stack == nil {
		return
	}

	logger := slog.New(handler)
	stack := b.stack

	// Prompt (skill) usage persists globally off the stack-global metrics
	// toggle, independent of per-server opt-in: the skills registry is not a
	// stack.MCPServers entry, so it has no per-server PersistMetrics switch.
	// Run this before the early-return below so a stack that flips metrics off
	// still tears the writer down on hot-reload.
	if flusher := b.telemetry.metricsFlusher; flusher != nil {
		if stack.Telemetry != nil && stack.Telemetry.Persist.Metrics {
			if err := state.EnsureTelemetryServerDir(stack.Name, telemetry.PromptUsageNamespace); err != nil {
				logger.Warn("telemetry: cannot ensure prompt-usage dir", "error", err)
			} else {
				path, perr := state.TelemetryServerPath(stack.Name, telemetry.PromptUsageNamespace, "metrics")
				if perr != nil {
					logger.Warn("telemetry: cannot resolve prompt-usage path", "error", perr)
				} else if err := flusher.SetPromptUsageWriter(path, telemetryRotationOpts(stack)); err != nil {
					logger.Warn("telemetry: prompt-usage writer install failed", "path", path, "error", err)
				}
			}
		} else {
			flusher.RemovePromptUsageWriter()
		}
	}

	// Compute desired set per signal.
	wantLogs := map[string]bool{}
	wantMetrics := map[string]bool{}
	wantTraces := map[string]bool{}
	for i := range stack.MCPServers {
		srv := &stack.MCPServers[i]
		// Runtime telemetry writers follow registration. Disabled servers
		// are not registered, so they do not get writers.
		if srv.Name == "" || !srv.IsEnabled() {
			continue
		}
		if srv.PersistLogs(stack) {
			wantLogs[srv.Name] = true
		}
		if srv.PersistMetrics(stack) {
			wantMetrics[srv.Name] = true
		}
		if srv.PersistTraces(stack) {
			wantTraces[srv.Name] = true
		}
	}

	if len(wantLogs)+len(wantMetrics)+len(wantTraces) == 0 {
		// Nothing to persist; ensure any previously-registered writers
		// are torn down (handles hot-reload "off").
		if b.telemetry.logRouter != nil {
			for _, n := range b.telemetry.logRouter.ConfiguredServers() {
				b.telemetry.logRouter.RemoveServer(n)
			}
		}
		if b.telemetry.metricsFlusher != nil {
			for _, n := range b.telemetry.metricsFlusher.ConfiguredServers() {
				b.telemetry.metricsFlusher.RemoveServer(n)
			}
		}
		if b.telemetry.tracesClient != nil {
			for _, n := range b.telemetry.tracesClient.ConfiguredServers() {
				b.telemetry.tracesClient.RemoveServer(n)
			}
		}
		return
	}

	opts := telemetryRotationOpts(stack)

	// Logs.
	if router := b.telemetry.logRouter; router != nil {
		current := stringSet(router.ConfiguredServers())
		for name := range wantLogs {
			if err := state.EnsureTelemetryServerDir(stack.Name, name); err != nil {
				logger.Warn("telemetry: cannot ensure dir", "server", name, "error", err)
				continue
			}
			path, perr := state.TelemetryServerPath(stack.Name, name, "logs")
			if perr != nil {
				logger.Warn("telemetry: cannot resolve path", "server", name, "error", perr)
				continue
			}
			if err := router.AddServer(name, path, opts); err != nil {
				logger.Warn("telemetry: log writer install failed", "server", name, "path", path, "error", err)
			}
		}
		for name := range current {
			if !wantLogs[name] {
				router.RemoveServer(name)
			}
		}
	}

	// Metrics.
	if flusher := b.telemetry.metricsFlusher; flusher != nil {
		current := stringSet(flusher.ConfiguredServers())
		for name := range wantMetrics {
			if err := state.EnsureTelemetryServerDir(stack.Name, name); err != nil {
				logger.Warn("telemetry: cannot ensure dir", "server", name, "error", err)
				continue
			}
			path, perr := state.TelemetryServerPath(stack.Name, name, "metrics")
			if perr != nil {
				logger.Warn("telemetry: cannot resolve path", "server", name, "error", perr)
				continue
			}
			if err := flusher.AddServer(name, path, opts); err != nil {
				logger.Warn("telemetry: metrics writer install failed", "server", name, "path", path, "error", err)
			}
		}
		for name := range current {
			if !wantMetrics[name] {
				flusher.RemoveServer(name)
			}
		}
	}

	// Traces.
	if tc := b.telemetry.tracesClient; tc != nil {
		current := stringSet(tc.ConfiguredServers())
		for name := range wantTraces {
			if err := state.EnsureTelemetryServerDir(stack.Name, name); err != nil {
				logger.Warn("telemetry: cannot ensure dir", "server", name, "error", err)
				continue
			}
			path, perr := state.TelemetryServerPath(stack.Name, name, "traces")
			if perr != nil {
				logger.Warn("telemetry: cannot resolve path", "server", name, "error", perr)
				continue
			}
			if err := tc.AddServer(name, path, opts); err != nil {
				logger.Warn("telemetry: traces writer install failed", "server", name, "path", path, "error", err)
			}
		}
		for name := range current {
			if !wantTraces[name] {
				tc.RemoveServer(name)
			}
		}
	}
}

// telemetryRotationOpts pulls retention from stack config or falls back to
// the lumberjack defaults. Phase 1's SetDefaults already fills retention
// when telemetry is set, so the zero-value fallbacks are belt-and-braces.
func telemetryRotationOpts(stack *config.Stack) telemetry.LogOpts {
	if stack == nil || stack.Telemetry == nil || stack.Telemetry.Retention == nil {
		return telemetry.LogOpts{}
	}
	r := stack.Telemetry.Retention
	return telemetry.LogOpts{
		MaxSizeMB:  r.MaxSizeMB,
		MaxBackups: r.MaxBackups,
		MaxAgeDays: r.MaxAgeDays,
	}
}

type recorderSink struct {
	rec *runs.Recorder
}

func (s recorderSink) Begin(ctx context.Context, name string) mcp.RunAttempt {
	if s.rec == nil {
		return nil
	}
	return s.rec.Begin(ctx, name)
}

func runsRuntimeConfig(stack *config.Stack) runs.Config {
	cfg := runs.Config{Enabled: false}
	if stack == nil || stack.Runs == nil || !stack.Runs.Enabled {
		if stack != nil {
			cfg.StackName = stack.Name
		}
		return cfg
	}
	cfg.Enabled = true
	cfg.OmitLabels = stack.Runs.OmitLabels
	cfg.StackName = stack.Name
	cfg.MaxBytes = runs.DefaultMaxBytes
	cfg.MaxAge = runs.DefaultMaxAge
	if stack.Runs.Retention != nil {
		if stack.Runs.Retention.MaxSizeMB > 0 {
			cfg.MaxBytes = int64(stack.Runs.Retention.MaxSizeMB) * 1024 * 1024
		}
		if stack.Runs.Retention.MaxAgeDays > 0 {
			cfg.MaxAge = time.Duration(stack.Runs.Retention.MaxAgeDays) * 24 * time.Hour
		}
	}
	return cfg
}

func (b *GatewayBuilder) applyRuns(gateway *mcp.Gateway, server *api.Server, stack *config.Stack, logger *slog.Logger) {
	if logger == nil {
		logger = slog.Default()
	}
	cfg := runsRuntimeConfig(stack)
	if b.runRecorder == nil && cfg.Enabled {
		rec, err := runs.NewActiveRecorder(cfg, logger)
		if err != nil {
			logger.Warn("run recorder failed to start; dispatch continues without recording", "error", err)
		} else {
			b.runRecorder = rec
			b.runStack = cfg.StackName
		}
	} else if b.runRecorder != nil {
		if b.runStack != cfg.StackName && b.runStack != "" {
			runs.UnregisterActive(b.runStack)
			b.runStack = cfg.StackName
			if cfg.StackName != "" {
				runs.RegisterActive(cfg.StackName, b.runRecorder)
			}
		}
		if err := b.runRecorder.Apply(cfg); err != nil {
			logger.Warn("run recorder apply failed; recording remains enabled and degraded", "error", err)
		}
	}
	if gateway != nil {
		if b.runRecorder != nil && cfg.Enabled {
			gateway.SetRunSink(recorderSink{rec: b.runRecorder})
		} else {
			gateway.SetRunSink(nil)
		}
	}
	if server != nil {
		server.SetRunRecorder(b.runRecorder)
	}
}

func stringSet(in []string) map[string]bool {
	out := make(map[string]bool, len(in))
	for _, s := range in {
		out[s] = true
	}
	return out
}

// tokenizerName returns the configured tokenizer mode, defaulting to "embedded".
func (b *GatewayBuilder) tokenizerName() string {
	if b.stack.Gateway != nil && b.stack.Gateway.Tokenizer != "" {
		return b.stack.Gateway.Tokenizer
	}
	return "embedded"
}

// buildTokenCounter creates the token counter based on the stack gateway config.
// "embedded" (default): cl100k_base BPE vocabulary, pure Go, no network.
// "api": Anthropic count_tokens endpoint — Anthropic-specific, requires a key.
func (b *GatewayBuilder) buildTokenCounter() (token.Counter, error) {
	switch b.tokenizerName() {
	case "api":
		apiKey := ""
		if b.stack.Gateway != nil {
			apiKey = b.stack.Gateway.TokenizerAPIKey
		}
		if apiKey == "" {
			apiKey = os.Getenv("ANTHROPIC_API_KEY")
		}
		if apiKey == "" {
			return nil, fmt.Errorf("gateway.tokenizer is \"api\" but no API key is configured: set ANTHROPIC_API_KEY or add tokenizer_api_key to stack.yaml")
		}
		return token.NewAPICounter(apiKey)
	case "embedded", "":
		c, err := token.NewTiktokenCounter()
		if err != nil {
			return nil, fmt.Errorf("failed to initialize embedded tokenizer: %w", err)
		}
		return c, nil
	default:
		// Unknown values fall back to embedded rather than failing.
		c, err := token.NewTiktokenCounter()
		if err != nil {
			return nil, fmt.Errorf("failed to initialize embedded tokenizer: %w", err)
		}
		return c, nil
	}
}

// wireExperimentalFlags resolves the stack's experimental flag map and
// exposes the enabled set to /api/status as the features payload. The getter
// closure reads through an atomic pointer so hot reloads of `experimental:`
// (via refreshExperimentalFlags in the onConfigApplied hook) are reflected
// without re-wiring.
func (b *GatewayBuilder) wireExperimentalFlags(apiServer *api.Server, handler slog.Handler) {
	logger := slog.Default()
	if handler != nil {
		logger = slog.New(handler)
	}
	b.refreshExperimentalFlags(flags.Default(), b.stack, logger)
	apiServer.SetFeatures(func() []api.FeatureStatus {
		state := b.experimentalFlags.Load()
		if state == nil {
			return nil
		}
		return state.features
	})
}

// refreshExperimentalFlags re-resolves the experimental flag set from the
// given stack (YAML map plus env overrides). Called at build time and from
// the hot-reload hook so `experimental:` edits take effect without restart.
// Resolution warnings (unknown names, concluded flags, malformed env
// overrides) are logged; they never block anything.
func (b *GatewayBuilder) refreshExperimentalFlags(reg *flags.Registry, cfg *config.Stack, logger *slog.Logger) {
	res := flags.Resolve(reg, cfg.Experimental)
	for _, w := range res.Warnings {
		logger.Warn("experimental flag issue", "flag", w.Name, "detail", w.Message)
	}
	names := make([]string, 0, len(res.Enabled))
	for name := range res.Enabled {
		names = append(names, name)
	}
	sort.Strings(names)
	features := make([]api.FeatureStatus, 0, len(names))
	for _, name := range names {
		f, ok := reg.Lookup(name)
		if !ok {
			continue
		}
		features = append(features, api.FeatureStatus{
			Name:        f.Name,
			Stage:       string(f.Stage),
			Description: f.Description,
		})
	}
	b.experimentalFlags.Store(&experimentalState{features: features})
}

// buildTracingConfig extracts tracing config from gateway config with defaults.
func buildTracingConfig(gw *config.GatewayConfig) *tracing.Config {
	cfg := tracing.DefaultConfig()
	if gw == nil || gw.Tracing == nil {
		return cfg
	}
	t := gw.Tracing
	if t.Enabled != nil {
		cfg.Enabled = *t.Enabled
	}
	if t.Sampling > 0 {
		cfg.Sampling = t.Sampling
	}
	if t.Retention != "" {
		cfg.Retention = t.Retention
	}
	cfg.Export = t.Export
	cfg.Endpoint = t.Endpoint
	cfg.Headers = copyStringMap(t.Headers)
	if t.MaxTraces > 0 {
		cfg.MaxTraces = t.MaxTraces
	}
	cfg.IncludeInfra = t.IncludeInfra
	return cfg
}

func buildMetricsConfig(gw *config.GatewayConfig) *tracing.MetricsConfig {
	if gw == nil || gw.Metrics == nil || gw.Metrics.OTLP == nil {
		return nil
	}
	otlp := gw.Metrics.OTLP
	cfg := &tracing.MetricsConfig{
		Endpoint: otlp.Endpoint,
		Headers:  copyStringMap(otlp.Headers),
		Interval: tracing.DefaultMetricsInterval,
		Timeout:  tracing.DefaultMetricsTimeout,
	}
	if otlp.Interval != "" {
		if d, err := time.ParseDuration(otlp.Interval); err == nil {
			cfg.Interval = d
		}
	}
	if otlp.Timeout != "" {
		if d, err := time.ParseDuration(otlp.Timeout); err == nil {
			cfg.Timeout = d
		}
	}
	return cfg
}

func copyStringMap(in map[string]string) map[string]string {
	if len(in) == 0 {
		return nil
	}
	out := make(map[string]string, len(in))
	for k, v := range in {
		out[k] = v
	}
	return out
}

func replicaSamples(g *mcp.Gateway) []metrics.ReplicaSample {
	if g == nil {
		return nil
	}
	statuses := g.Status()
	var out []metrics.ReplicaSample
	for _, st := range statuses {
		for _, replica := range st.Replicas {
			out = append(out, metrics.ReplicaSample{Server: st.Name, State: replica.State})
		}
	}
	return out
}

func runsDropCallback(rec *runs.Recorder) func() map[string]uint64 {
	if rec == nil {
		return nil
	}
	return func() map[string]uint64 {
		st := rec.Status()
		if !st.Enabled && !st.Effective {
			return nil
		}
		if st.Drops == nil {
			return map[string]uint64{}
		}
		return st.Drops
	}
}

func registerOTLPHeaderValues(stack *config.Stack) {
	if stack == nil || stack.Gateway == nil {
		return
	}
	var values []string
	if stack.Gateway.Tracing != nil {
		for _, v := range stack.Gateway.Tracing.Headers {
			values = append(values, v)
		}
	}
	if stack.Gateway.Metrics != nil && stack.Gateway.Metrics.OTLP != nil {
		for _, v := range stack.Gateway.Metrics.OTLP.Headers {
			values = append(values, v)
		}
	}
	logging.RegisterSensitiveValues(values...)
}

// setupHotReload configures file watching and reload for the stack.
func (b *GatewayBuilder) setupHotReload(ctx context.Context, inst *GatewayInstance, registrar *ServerRegistrar, handler slog.Handler, verbose bool) {
	var vaultLookup config.VaultLookup
	var vaultSetLookup config.VaultSetLookup
	if b.vaultStore != nil {
		vaultLookup = b.vaultStore
		vaultSetLookup = newVaultSetAdapter(b.vaultStore)
	}
	// Seed the compiled model preference policies from the stack the
	// daemon started with; the config-applied callback below keeps them
	// current across hot reloads. The API reads them live so REST
	// responses carry resolved values exactly when a stack is loaded.
	inst.SetModelPolicies(b.stack.ModelPolicies())
	inst.APIServer.SetModelPolicyProvider(inst.CurrentModelPolicies)

	// Resolve the projection home once, at the composition boundary, so
	// every refresh path below (including the config-applied callback)
	// reconciles against an explicit home instead of resolving the real
	// one deep inside library code (which is how tests once deleted real
	// skill projections). Empty on resolution failure; reconcile then
	// skips with a warning.
	projectionHome := b.homeDir
	if projectionHome == "" {
		if h, err := state.Home(); err == nil {
			projectionHome = h
		} else {
			slog.New(handler).Warn("home directory unavailable; skill projection reconcile disabled", "error", err)
		}
	}

	reloadHandler := reload.NewHandler(b.stackPath, b.stack, inst.Gateway, b.rt, b.config.Port, b.config.BasePort, vaultLookup, vaultSetLookup)
	reloadHandler.SetOverride(b.config.OverridePath, b.config.NoOverride)
	reloadHandler.SetSecretResolverFactory(func(stack *config.Stack) secrets.StackResolver {
		var providers []config.SecretProvider
		if stack != nil && stack.Secrets != nil {
			providers = stack.Secrets.Providers
		}
		return secrets.NewResolver(providers, os.Environ())
	})
	reloadHandler.SeedResolved(b.secretValues, b.secretUnresolved)
	reloadHandler.SeedResolvedStack(b.listenerStack())
	reloadHandler.SetSecurityPreflight(reload.NewSecurityPreflight(b.listenerStack(), b.config.Bind, b.config.AllowUnauthenticated))
	reloadHandler.SetLogger(slog.New(handler))
	reloadHandler.SetNoExpand(b.config.NoExpand)
	reloadHandler.SetCodeModeFromFlag(b.config.CodeMode)
	// stackPath is threaded through the callback by the reload handler rather
	// than captured from b.stackPath: in stackless mode b.stackPath starts
	// empty and is only populated once POST /api/stack/initialize runs, which
	// updates reloadHandler.stackPath. The handler already holds its mutex
	// when invoking this callback, so reading h.stackPath there is safe and
	// avoids a reentrant-lock deadlock a getter-based approach would cause.
	reloadHandler.SetRegisterServerFunc(func(ctx context.Context, server config.MCPServer, replicas []reload.ReplicaRuntime, stackPath string) error {
		runtimes := make([]ReplicaRuntime, 0, len(replicas))
		for _, rep := range replicas {
			runtimes = append(runtimes, ReplicaRuntime{HostPort: rep.HostPort, ContainerID: rep.ContainerID})
		}
		return registrar.RegisterOne(ctx, server, runtimes, stackPath)
	})
	// After a successful reload, refresh per-server telemetry writers so a
	// YAML-toggled persist setting takes effect without restart. The
	// callback fires under reload.Handler.mu — keep it allocation-light.
	reloadHandler.SetOnResolvedApplied(func(resolved *config.Stack) {
		b.storeResolved(resolved)
	})
	reloadHandler.SetOnConfigApplied(func(newCfg *config.Stack) {
		b.stack = newCfg
		// Re-resolve the per-client access policy from the reloaded config so a
		// `clients:` change takes effect on the next tools/list and tools/call.
		inst.Gateway.SetClientAccessPolicy(mcp.NewClientAccessPolicy(clientAccessSpec(newCfg)))
		applyReloadedToolDiscovery(inst.Gateway, newCfg)
		// Re-resolve experimental flags so `experimental:` edits reach
		// /api/status (and everything gated on a flag) without restart.
		b.refreshExperimentalFlags(flags.Default(), newCfg, slog.New(handler))
		// Rebuild policy and rate-limit gates so edits enforce on the next
		// call. Policy stays ahead of rate limits. Live rate buckets carry
		// over for unchanged entries.
		b.applyCallGates(inst.Gateway, newCfg, slog.New(handler))
		lintPolicyRules(newCfg, inst.Gateway.Router(), slog.New(handler))
		// Rebuild the group policy so `groups:` edits change endpoint
		// surfaces on the next request. Stateless recompile, no carry-over.
		// Re-lint skills afterward: a reload can introduce renames whose
		// originals live skills still reference.
		inst.Gateway.SetGroupPolicy(mcp.NewGroupPolicy(groupsSpec(newCfg)))
		if inst.RegistryServer != nil {
			lintGroupRenamesAgainstSkills(inst.Gateway.CurrentGroupPolicy(), inst.RegistryServer.Store(), slog.New(handler))
		}
		// Rebuild the skill exposure policy so `skills:` edits filter the
		// prompt/resource surface (and projection reconcile) on the next
		// request. Stateless recompile, no carry-over.
		inst.Gateway.SetSkillPolicy(mcp.NewSkillPolicy(skillsPolicySpec(newCfg)))
		// Swap the compiled model preference policies. Stateless
		// recompile, no carry-over.
		inst.SetModelPolicies(newCfg.ModelPolicies())
		b.applyTelemetryConfig(inst.APIServer, handler)
		b.applyRuns(inst.Gateway, inst.APIServer, newCfg, slog.New(handler))
		// Re-stamp projections so a `model_preferences:` edit reaches
		// disk on EVERY successful reload path, not only under --watch:
		// manual `gridctl reload` and POST /api/reload end here without
		// ever passing through refreshRegistry. The --watch path also
		// refreshes the registry right after this callback; the engine's
		// cross-process lock serializes the two passes and the second is
		// an idempotent no-op. Reload already does container work, so a
		// projection reconcile adds negligible time under the handler's
		// lock, and its failures are logged, never propagated.
		if inst.RegistryServer != nil {
			reconcileSkillProjections(ctx, inst, projectionHome, slog.New(handler))
		}
	})
	// Live gateway settings are not part of the general applied-config hook.
	// The handler calls this only when a non-initial reload changed one, and
	// only a transition into block re-verifies.
	reloadHandler.SetOnLiveGatewaySettings(func(newCfg *config.Stack, toBlock bool) {
		applyReloadedGatewaySettings(inst.Gateway, b.pinStore, b.skillPinStore, inst.APIServer, newCfg, toBlock)
	})

	// startWatcher starts a file watcher for the given stack path.
	// It is called immediately when --watch is active, and exposed via SetStartWatcher
	// so POST /api/stack/initialize can activate watching after cold-loading.
	var overrideWatchMu sync.Mutex
	overrideWatched := map[string]bool{}
	// stackWatchers counts running stack-path watchers so the API's watching
	// flag stays true while any of them runs. Override-directory watchers
	// pass trackStack false and never touch it.
	var (
		stackWatchMu  sync.Mutex
		stackWatchers int
	)
	trackStackWatcher := func(delta int) {
		stackWatchMu.Lock()
		defer stackWatchMu.Unlock()
		stackWatchers += delta
		inst.APIServer.SetStackWatching(stackWatchers > 0)
	}
	startOne := func(watchPath string, trackStack bool, extra ...string) {
		watchCtx, watchCancel := context.WithCancel(ctx)
		watcher := reload.NewWatcher(watchPath, func() error {
			result, err := reloadHandler.Reload(watchCtx)
			if err != nil {
				return err
			}
			if !result.Success {
				if result.Code != "" {
					slog.New(handler).Warn("reload preflight rejected", "code", result.Code, "changed_fields", result.ChangedFields)
				}
				return fmt.Errorf("%s", result.Message)
			}
			refreshRegistry(watchCtx, inst, projectionHome, slog.New(handler))
			return nil
		})
		for _, name := range extra {
			watcher.AddBasename(name)
		}
		watcher.SetLogger(slog.New(handler))
		if trackStack {
			trackStackWatcher(1)
		}
		go func() {
			defer watchCancel()
			err := watcher.Watch(watchCtx)
			if trackStack {
				trackStackWatcher(-1)
			}
			if err != nil && err != context.Canceled {
				slog.New(handler).Error("file watcher error", "error", err)
			}
		}()
	}
	startWatcher := func(stackPath string) {
		extra, separate := overrideWatchTargets(b.config, stackPath)
		startOne(stackPath, true, extra...)
		if separate == "" {
			return
		}
		overrideWatchMu.Lock()
		if overrideWatched[separate] {
			overrideWatchMu.Unlock()
			return
		}
		overrideWatched[separate] = true
		overrideWatchMu.Unlock()
		dir := filepath.Dir(separate)
		if err := os.MkdirAll(dir, 0o700); err != nil {
			slog.New(handler).Warn("could not create override directory for watching", "path", dir, "error", err)
			return
		}
		startOne(separate, false)
	}

	// Expose the watcher starter so initialize can activate it on demand.
	inst.APIServer.SetStartWatcher(startWatcher)
	// Publish only after the initialization callback is configured. The API's
	// synchronized getter permits requests while startup registration runs.
	inst.APIServer.SetReloadHandler(reloadHandler)
	go func() {
		ticker := time.NewTicker(mcp.DefaultHealthCheckInterval)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				if !reloadHandler.HasUnresolved() {
					continue
				}
				recovered, still := reloadHandler.RetrySecrets(ctx)
				slog.New(handler).Info("secret resolution retried", "recovered", len(recovered), "still", len(still))
			}
		}
	}()

	// Watch the registry skills directory so skills added to disk out-of-band
	// (hand-authored, or written by `gridctl skill add/update/remove` while the
	// daemon runs) are reflected in the running gateway — activation, the UI
	// listing, and the MCP prompt set — without a restart. This is independent
	// of --watch, which only governs the stack.yaml watcher.
	if inst.RegistryServer != nil {
		regLogger := slog.New(handler)
		skillsDir := filepath.Join(inst.RegistryServer.Store().Dir(), "skills")
		// Create the directory synchronously so the watcher arms on the tight
		// skills subtree rather than a busier ancestor like ~/.gridctl. The
		// watcher itself is write-free and tolerates a missing directory, so a
		// failure here is non-fatal.
		if err := os.MkdirAll(skillsDir, 0o755); err != nil {
			regLogger.Warn("could not create registry skills directory for watching", "path", skillsDir, "error", err)
		}
		regWatcher := reload.NewDirWatcher(skillsDir, func() error {
			refreshRegistry(ctx, inst, projectionHome, regLogger)
			return nil
		})
		regWatcher.SetLogger(regLogger)
		go func() {
			if err := regWatcher.Watch(ctx); err != nil && err != context.Canceled {
				regLogger.Error("registry watcher error", "error", err)
			}
		}()
	}

	if b.config.Watch {
		startWatcher(b.stackPath)

		if verbose {
			fmt.Printf("\nFile watcher enabled for: %s\n", b.stackPath)
		}
	}
}

// overrideWatchTargets returns basenames to add to the stack watcher and,
// when the override lives in another directory, that path. A missing pack
// override directory is created by the caller before the second watcher starts.
func overrideWatchTargets(cfg Config, stackPath string) (extra []string, separate string) {
	if cfg.NoOverride || stackPath == "" {
		return nil, ""
	}
	overridePath := cfg.OverridePath
	if overridePath == "" {
		overridePath = filepath.Join(filepath.Dir(stackPath), config.OverrideFileName)
	}
	if filepath.Clean(filepath.Dir(overridePath)) == filepath.Clean(filepath.Dir(stackPath)) {
		name := filepath.Base(overridePath)
		if name != filepath.Base(stackPath) {
			extra = append(extra, name)
		}
		return extra, ""
	}
	return nil, overridePath
}

// refreshRegistry reloads the registry store from disk and re-syncs the
// gateway router with the result. It is shared by the stack-reload callback
// and the registry directory watcher so the two paths cannot drift: the
// store is reloaded, the registry client is added or removed from the router
// depending on whether any skills remain, and the router's tool set is
// refreshed. A failed reload is logged and tolerated rather than fatal.
func refreshRegistry(ctx context.Context, inst *GatewayInstance, home string, logger *slog.Logger) {
	if inst.RegistryServer == nil {
		return
	}
	if err := inst.RegistryServer.RefreshTools(ctx); err != nil {
		logger.Warn("registry refresh failed", "error", err)
	}
	if inst.RegistryServer.HasContent() {
		inst.Gateway.Router().AddClient(inst.RegistryServer)
	} else {
		inst.Gateway.Router().RemoveClient("registry")
	}
	inst.Gateway.Router().RefreshTools()
	inst.Gateway.NotifyRegistryChanged()
	syncSkillPins(inst, logger)
	reconcileSkillProjections(ctx, inst, home, logger)
}

// syncSkillPins runs the skill-pin TOFU/verify pass after a registry
// (re)load. The pin store writes only under ~/.gridctl/pins/, never into
// the watched registry tree, so this can never feed back into the disk
// watcher. Failures are logged and tolerated: pinning is an observation
// layer and must not break the refresh path.
func syncSkillPins(inst *GatewayInstance, logger *slog.Logger) {
	if inst.SkillPinStore == nil || inst.RegistryServer == nil {
		return
	}
	res, err := inst.SkillPinStore.Sync(inst.RegistryServer.Store())
	if err != nil {
		logger.Warn("skill pin sync failed", "error", err)
		return
	}
	if len(res.Drifted) > 0 {
		logger.Warn("skill pin drift detected", "skills", res.Drifted,
			"hint", "review with 'gridctl skill pins diff' or the Pins workspace")
	}
}

// reconcileSkillProjections keeps native-client skill projections in
// step with the registry after a refresh: deactivated or deleted skills
// leave client directories, repaired links and refreshed copies follow
// edits. Failures are logged and never propagate — a projection problem
// must not break the registry/prompt refresh path. Writes go only to
// client skill directories, never into the watched registry tree, so
// the disk watcher cannot feed back on itself. The home is resolved by
// the caller (setupHotReload) so tests always reconcile against an
// injected sandbox, never the real home.
func reconcileSkillProjections(ctx context.Context, inst *GatewayInstance, home string, logger *slog.Logger) {
	if home == "" {
		logger.Warn("skill projection reconcile skipped: home directory unavailable")
		return
	}
	// A skill reconcile failure deliberately does not abort the agent
	// pass below: the two kinds are independent tenants of the engine.
	// The wiring kind (pkg/wiring) is deliberately NOT reconciled here:
	// client config endpoints change only on explicit user action, and a
	// daemon silently rewriting them would be the exact failure mode
	// wiring ownership exists to prevent. Keep it out of this loop.
	// The hook kind (pkg/hooksync) is deliberately NOT reconciled here
	// for the same reason: a daemon must not patch client settings or
	// rewrite hook scripts. A registry change surfaces as stale until an
	// explicit sync or pack apply.
	skillModelPolicy, agentModelPolicy := inst.CurrentModelPolicies()
	mgr := skillsync.NewManagerWithHome(home, inst.RegistryServer.Store())
	// The reconcile enforces the stack's skill exposure policy: denied
	// recorded projections are skipped (visible, never silently removed).
	mgr.SetPolicy(func(name string) (bool, string) {
		return inst.Gateway.CurrentSkillPolicy().Evaluate(name)
	})
	// And the stack's model preference policy: the daemon is the
	// authoritative policy-aware sync path, so rewrite, reconcile-back,
	// and channel restoration all happen here.
	mgr.SetModelPolicy(skillModelPolicy)
	results, err := mgr.Reconcile(ctx)
	if err != nil {
		logger.Warn("skill projection reconcile failed", "error", err)
	}
	for _, r := range results {
		logReconcileAction(logger, "skill", r.Skill, r.Client, r.Action, r.Target, r.Error)
	}

	// Agent projections reconcile with the same posture: recorded set
	// only, drift never forced, failures logged and tolerated.
	agentMgr := agentsync.NewManagerWithHome(home, inst.RegistryServer.Store().Dir())
	agentMgr.SetModelPolicy(agentModelPolicy)
	agentResults, err := agentMgr.Reconcile(ctx)
	if err != nil {
		logger.Warn("agent projection reconcile failed", "error", err)
	}
	for _, r := range agentResults {
		logReconcileAction(logger, "agent", r.Agent, r.Client, r.Action, r.Target, r.Error)
	}
}

// logReconcileAction logs one projection reconcile result at the level
// its action deserves. The action vocabulary is shared across the skill
// and agent kinds, so one mapping serves both.
func logReconcileAction(logger *slog.Logger, kind, name, client, action, target, errMsg string) {
	switch action {
	case skillsync.ActionUnchanged:
	case skillsync.ActionError:
		logger.Warn(kind+" projection reconcile error", kind, name, "client", client, "error", errMsg)
	case skillsync.ActionSkippedDrift, skillsync.ActionSkippedUnmanaged:
		// Unresolved drift the operator must decide on; reconcile never
		// forces.
		logger.Warn(kind+" projection needs attention", kind, name, "client", client, "action", action, "target", target)
	case skillsync.ActionSkippedPolicy:
		// Policy denial stays visible on every pass; removal is an explicit
		// unsync decision, never the daemon's.
		logger.Warn(kind+" projection denied by skills policy", kind, name, "client", client, "detail", errMsg)
	case skillsync.ActionSkippedEmptyStore:
		// The guard against mass-removal: an empty store with recorded
		// projections is refused, not reconciled.
		logger.Warn(kind+" projection reconcile refused", "reason", errMsg)
	default:
		logger.Info(kind+" projection reconciled", kind, name, "client", client, "action", action, "target", target)
	}
}

// printEndpoints prints the gateway endpoint information.
func (b *GatewayBuilder) printEndpoints(inst *GatewayInstance) {
	addr := fmt.Sprintf(":%d", b.config.Port)

	fmt.Printf("\nMCP Gateway running:\n")
	fmt.Printf("  POST /mcp         - JSON-RPC endpoint\n")
	fmt.Printf("  GET  /sse         - Legacy negotiation hint (points clients at POST /mcp)\n")
	fmt.Printf("\nWeb UI available at http://localhost%s/\n", addr)
	fmt.Printf("API endpoints:\n")
	fmt.Printf("  GET  /api/status      - Gateway status (includes unified agents)\n")
	fmt.Printf("  GET  /api/mcp-servers - List MCP servers\n")
	fmt.Printf("  GET  /api/tools       - List tools\n")
	fmt.Printf("  POST /api/reload      - Trigger configuration reload\n")
	fmt.Printf("  GET  /health          - Liveness check (daemon is alive)\n")
	fmt.Printf("  GET  /ready           - Readiness check (all MCP servers initialized)\n")
	fmt.Println("\nPress Ctrl+C to stop...")
}

// waitForShutdown blocks until ctx is canceled (signal-driven) or the server
// errors, then cleans up. Listening on ctx.Done() rather than a local signal
// channel ensures all ctx-bound goroutines in the gateway see the same
// cancellation and exit cleanly.
func (b *GatewayBuilder) waitForShutdown(ctx context.Context, inst *GatewayInstance, handler slog.Handler, serverErr <-chan error, verbose bool) error {
	select {
	case <-ctx.Done():
		logger := slog.New(handler)
		logger.Info("received shutdown signal")

		if verbose {
			fmt.Println("\nShutting down...")
		}

		// Close API server resources: broadcasts SSE close event while
		// HTTP connections are still alive, then closes gateway clients.
		inst.APIServer.Close()

		// Graceful HTTP shutdown with timeout. Parent is Background, not
		// ctx — ctx is already canceled at this point, so a child of it
		// would expire immediately.
		shutdownCtx, shutdownCancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer shutdownCancel()

		if err := inst.HTTPServer.Shutdown(shutdownCtx); err != nil {
			logger.Error("HTTP server shutdown error", "error", err)
		}

		if b.telemetry != nil && b.telemetry.metricsFlusher != nil {
			b.telemetry.metricsFlusher.Stop()
		}

		if b.tracingProvider != nil {
			if err := b.tracingProvider.Shutdown(shutdownCtx); err != nil {
				logger.Error("tracing shutdown error", "error", err)
			}
		}

		if b.telemetry != nil && b.telemetry.logRouter != nil {
			b.telemetry.logRouter.Close()
		}

		if b.runRecorder != nil {
			runs.UnregisterActive(b.runStack)
			b.runRecorder.Close()
			b.runRecorder = nil
		}
	case err := <-serverErr:
		return fmt.Errorf("server error: %w", err)
	}

	return nil
}
