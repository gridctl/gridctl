package reload

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"path/filepath"
	"sync"
	"time"

	"github.com/gridctl/gridctl/pkg/config"
	"github.com/gridctl/gridctl/pkg/execution"
	"github.com/gridctl/gridctl/pkg/logging"
	"github.com/gridctl/gridctl/pkg/mcp"
	"github.com/gridctl/gridctl/pkg/runtime"
	"github.com/gridctl/gridctl/pkg/secrets"
)

// ReloadResult contains the result of a reload operation.
type ReloadResult struct {
	Code          string   `json:"code,omitempty"`
	ChangedFields []string `json:"changed_fields,omitempty"`
	Success       bool     `json:"success"`
	Message       string   `json:"message"`
	Added         []string `json:"added,omitempty"`
	Removed       []string `json:"removed,omitempty"`
	Modified      []string `json:"modified,omitempty"`
	// Disabled and Enabled name servers and resources whose enabled flag
	// flipped. Dormant edits are applied to currentCfg only and are not listed.
	Disabled []string `json:"disabled,omitempty"`
	Enabled  []string `json:"enabled,omitempty"`
	// NeedsAuth names servers that were added, enabled, or modified and are
	// waiting on authorization. They are not failures.
	NeedsAuth []string `json:"needs_auth,omitempty"`
	Errors    []string `json:"errors,omitempty"`
}

// Handler manages hot reload for a running stack.
type Handler struct {
	mu                sync.Mutex
	stackPath         string
	currentCfg        *config.Stack
	gateway           *mcp.Gateway
	runtime           *runtime.Orchestrator
	port              int
	basePort          int
	logger            *slog.Logger
	noExpand          bool
	vault             config.VaultLookup
	vaultSet          config.VaultSetLookup
	overridePath      string
	noOverride        bool
	securityPreflight func(*config.Stack) []string
	secretFactory     func(*config.Stack) secrets.StackResolver
	resolvedValues    map[string]string
	resolvedAt        map[string]time.Time
	unresolved        map[string]error
	onResolvedApplied func(*config.Stack)
	resolvedStack     *config.Stack

	// Callback for registering new MCP servers with gateway. replicas carries
	// one entry per replica in replica-id order (ContainerID and HostPort per
	// replica, empty for non-container replicas). stackPath is the live active
	// stack path; passed through to the registrar so the gateway_builder closure
	// does not need to re-enter the Handler mutex to look it up.
	registerServer func(ctx context.Context, server config.MCPServer, replicas []ReplicaRuntime, stackPath string) error

	// onConfigApplied fires after currentCfg has been swapped to newCfg and
	// per-server diffs have applied. Used by gateway_builder to refresh
	// telemetry persistence wiring without rebuilding the gateway.
	onConfigApplied func(*config.Stack)

	// onLiveGatewaySettings fires under h.mu after a non-initial reload
	// changed a live gateway field. The bool is a transition into block.
	// Stackless initialize does not call it. The callback must not re-enter
	// the handler.
	onLiveGatewaySettings func(*config.Stack, bool)

	// codeModeFromFlag is set when the daemon was started with --code-mode.
	// A gateway.code_mode edit then has no effect and is not refused.
	codeModeFromFlag bool
}

// ReplicaRuntime carries runtime handles for one replica that the reload
// handler has provisioned. Container replicas populate both fields; local-
// process, SSH, external, and OpenAPI replicas pass zero-valued entries.
type ReplicaRuntime struct {
	HostPort    int
	ContainerID string
}

// NewHandler creates a reload handler.
func NewHandler(stackPath string, currentCfg *config.Stack, gateway *mcp.Gateway, rt *runtime.Orchestrator, port, basePort int, v config.VaultLookup, vs config.VaultSetLookup) *Handler {
	return &Handler{
		stackPath:  stackPath,
		currentCfg: currentCfg,
		gateway:    gateway,
		runtime:    rt,
		port:       port,
		basePort:   basePort,
		logger:     logging.NewDiscardLogger(),
		vault:      v,
		vaultSet:   vs,
	}
}

// SetLogger sets the logger.
func (h *Handler) SetLogger(logger *slog.Logger) {
	if logger != nil {
		h.logger = logger
	}
}

// SetNoExpand sets whether to skip OpenAPI env var expansion.
func (h *Handler) SetNoExpand(noExpand bool) {
	h.noExpand = noExpand
}

// SetOverride records the override selection shared by Plan, Reload, and
// Initialize. An empty path with noOverride false discovers
// stack.override.yaml beside the stack file. A path whose file is absent
// is not an error; the merge is skipped until the file appears.
func (h *Handler) SetOverride(path string, noOverride bool) {
	if path != "" {
		if abs, err := filepath.Abs(path); err == nil {
			path = abs
		}
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	h.overridePath = path
	h.noOverride = noOverride
}

// OverridePath returns the selected override path, which may not exist yet.
func (h *Handler) OverridePath() string {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.overridePath
}

// SetRegisterServerFunc sets the callback for registering MCP servers.
func (h *Handler) SetRegisterServerFunc(fn func(ctx context.Context, server config.MCPServer, replicas []ReplicaRuntime, stackPath string) error) {
	h.registerServer = fn
}

// SetCodeModeFromFlag records that --code-mode selected code mode at startup.
// A later gateway.code_mode edit is not a restart refusal.
func (h *Handler) SetCodeModeFromFlag(on bool) {
	h.codeModeFromFlag = on
}

// SetOnConfigApplied registers a hook fired after a successful reload swaps
// currentCfg. Today only the telemetry persistence layer hooks this. It
// uses the new stack to refresh per-server file writers without restarting
// the gateway. The hook runs while the handler still holds its mutex, so
// callbacks must be quick and must not call back into Handler.
func (h *Handler) SetOnConfigApplied(fn func(*config.Stack)) {
	h.onConfigApplied = fn
}

// SetOnLiveGatewaySettings registers a hook fired after a non-initial reload
// changes a live gateway field. toBlock is true when the pin action
// transitioned into block. The initial pass, including stackless Initialize,
// does not call it. The hook runs under the handler mutex.
func (h *Handler) SetOnLiveGatewaySettings(fn func(*config.Stack, bool)) {
	h.onLiveGatewaySettings = fn
}

// CurrentConfig returns the current stack configuration.
func (h *Handler) CurrentConfig() *config.Stack {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.currentCfg
}

// SetSecurityPreflight installs the startup-owned static security comparison.
func (h *Handler) SetSecurityPreflight(fn func(*config.Stack) []string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.securityPreflight = fn
}

// Initialize cold-loads a stack into a running stackless daemon.
// Candidate preparation and preflight preserve accepted state on rejection.
func (h *Handler) Initialize(ctx context.Context, stackPath string) (*ReloadResult, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.reload(ctx, stackPath, true)
}

// Reload reloads the configuration from disk and applies changes.
func (h *Handler) Reload(ctx context.Context) (*ReloadResult, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.reload(ctx, h.stackPath, false)
}

func (h *Handler) reload(ctx context.Context, stackPath string, initialize bool) (*ReloadResult, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}

	h.logger.Info("reloading configuration", "path", h.stackPath)

	// Load new config with the same options Plan uses. The loaded stack stays
	// reference-literal. A resolved copy is used only for preflight and apply.
	literal, err := config.LoadStack(stackPath, h.loadOptions()...)
	if err != nil {
		return invalidCandidate(err), nil
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	pass := h.resolveCandidate(ctx, literal)
	if pass.err != nil {
		return &ReloadResult{
			Success: false,
			Code:    "invalid_candidate",
			Message: pass.err.Error(),
		}, nil
	}
	resolved := pass.resolved
	if h.securityPreflight != nil {
		if fields := h.securityPreflight(resolved); len(fields) != 0 {
			return &ReloadResult{
				Code:          "restart_required",
				ChangedFields: fields,
				Message:       "restart required: saved configuration differs from active startup security; restart the gateway with the original startup options to activate it; the saved file is retained and running workloads are unchanged",
			}, nil
		}
	}

	// Restart-only gateway fields are read at startup. Refuse after the
	// security preflight and before any apply. The initial pass, including
	// stackless Initialize, keeps today's behavior.
	isInitial := initialize || h.currentCfg == nil
	if !isInitial {
		if fields := restartOnlyGatewayFields(h.currentCfg, literal, h.codeModeFromFlag); len(fields) != 0 {
			return &ReloadResult{
				Success:       false,
				Code:          "restart_required",
				ChangedFields: fields,
				Message:       "restart required: these gateway settings are read at startup; restart the gateway to apply them; the saved file is retained and running workloads are unchanged",
			}, nil
		}
	}

	// Compute diff; treat a nil currentCfg as an empty stack (initial load).
	// Diff uses the literal stacks. Rotation and recovery run before the
	// empty return so an unchanged file with a new provider value still applies.
	prevCfg := h.currentCfg
	if isInitial {
		prevCfg = &config.Stack{}
	}
	diff := ComputeDiff(prevCfg, literal)
	rotated := h.noteRotation(diff, literal, resolved, pass.byRef)
	h.noteRecovery(diff, literal, resolved, pass.failures)
	h.dropFailed(diff, pass.failures)
	h.rewriteResolved(diff, resolved)
	if isInitial {
		// A disabled server that was never running lands in no list. It is
		// carried into currentCfg by the swap below, including the empty-diff
		// path when the stack contains only parked servers.
		stripInitialDisabled(diff)
	}

	if diff.IsEmpty() {
		if isInitial {
			h.stackPath = stackPath
			h.currentCfg = literal
		}
		h.commitSecretPass(pass.byRef, pass.failures)
		result := &ReloadResult{Success: true, Message: "no changes detected"}
		h.recordSecretFailures(literal, result, pass.failures)
		if len(result.Errors) > 0 {
			result.Success = false
			if len(result.Errors) == 1 {
				result.Message = result.Errors[0]
			} else {
				result.Message = fmt.Sprintf("%d errors during reload", len(result.Errors))
			}
		} else {
			h.logger.Info("no configuration changes detected")
		}
		h.publishResolved(resolved, literal)
		return result, nil
	}

	// Network changes require full restart — skip this check on initial load
	// because there is no previous network config to compare against.
	if diff.NetworkChanged && !isInitial {
		return &ReloadResult{
			Success: false,
			Message: "network configuration changed - full restart required (run gridctl destroy && gridctl apply)",
		}, nil
	}

	result := &ReloadResult{Success: true}
	// Preparation and security validation have completed before accepting the
	// initialization path needed by server registration. Ordinary apply failures
	// retain the existing partial-application semantics.
	if initialize {
		h.stackPath = stackPath
		h.currentCfg = nil
	}

	// On initial load (stackless serve → /api/stack/initialize), the daemon
	// started without running orchestrator.Up, so the stack's network(s) have
	// never been created. Ensure them now before applyMCPServerChanges tries
	// to start any container — otherwise Docker rejects ContainerCreate with
	// "network X not found".
	if isInitial && resolved.NeedsContainerRuntime() {
		if err := h.ensureNetworks(ctx, resolved); err != nil {
			return &ReloadResult{
				Success: false,
				Message: fmt.Sprintf("failed to ensure network: %v", err),
			}, nil
		}
	}

	// Apply MCP server changes
	if err := h.applyMCPServerChanges(ctx, diff.MCPServers, resolved, result); err != nil {
		result.Success = false
		result.Message = fmt.Sprintf("failed to apply MCP server changes: %v", err)
		return result, nil
	}

	// Apply autoscale policy-only updates in place — no restart required.
	h.applyAutoscalePolicyUpdates(diff.MCPServers, result)

	// Apply resource changes
	if err := h.applyResourceChanges(ctx, diff.Resources, resolved, result); err != nil {
		result.Success = false
		result.Message = fmt.Sprintf("failed to apply resource changes: %v", err)
		return result, nil
	}

	// Update current config. Policies and the applied-config hook see the
	// literal stack. Registration already consumed the resolved copy.
	h.currentCfg = literal
	h.commitSecretPass(pass.byRef, pass.failures)
	h.recordSecretFailures(literal, result, pass.failures)
	labelRotated(result, rotated)

	// Notify any registered post-reload hook (telemetry writer refresh).
	// Runs under h.mu — hooks must not re-enter the handler.
	if h.onConfigApplied != nil {
		h.onConfigApplied(literal)
	}
	// Live gateway settings apply only when they changed, and not on the
	// initial pass. Stackless initialize keeps the startup values.
	if !isInitial && diff.GatewaySettingsChanged && h.onLiveGatewaySettings != nil {
		prevAction := gatewayEffective(prevCfg).pinAction
		nextAction := gatewayEffective(literal).pinAction
		h.onLiveGatewaySettings(literal, prevAction != "block" && nextAction == "block")
	}
	h.publishResolved(resolved, literal)

	// Per-item failures collected during applyMCPServerChanges /
	// applyResourceChanges must flip Success so callers (HTTP handler, file
	// watcher) see the reload as failed instead of a silent green 200.
	if len(result.Errors) > 0 {
		result.Success = false
		if result.Message == "" {
			if len(result.Errors) == 1 {
				result.Message = result.Errors[0]
			} else {
				result.Message = fmt.Sprintf("%d errors during reload", len(result.Errors))
			}
		}
	} else if result.Message == "" {
		result.Message = "configuration reloaded successfully"
	}

	h.logger.Info("reload complete",
		"added", len(result.Added),
		"removed", len(result.Removed),
		"modified", len(result.Modified),
		"disabled", len(result.Disabled),
		"enabled", len(result.Enabled),
		"errors", len(result.Errors))
	for _, e := range result.Errors {
		h.logger.Warn("reload: per-item error", "error", e)
	}

	return result, nil
}

// applyAutoscalePolicyUpdates swaps the live scaler policy for each affected
// server without restarting. In-flight tool calls are not disrupted.
func (h *Handler) applyAutoscalePolicyUpdates(diff MCPServerDiff, result *ReloadResult) {
	for _, change := range diff.AutoscalePolicyChanges {
		h.logger.Info("updating autoscale policy", "name", change.Name)
		scaler := h.gateway.GetAutoscaler(change.Name)
		if scaler == nil || change.New.Autoscale == nil {
			h.logger.Warn("autoscale policy change requested but no scaler registered",
				"name", change.Name)
			result.Errors = append(result.Errors, fmt.Sprintf("no autoscaler for %s", change.Name))
			continue
		}
		scaler.UpdatePolicy(mcp.AutoscalePolicy{
			Min:            change.New.Autoscale.Min,
			Max:            change.New.Autoscale.Max,
			TargetInFlight: change.New.Autoscale.TargetInFlight,
			ScaleUpAfter:   change.New.Autoscale.ResolvedScaleUpAfter(),
			ScaleDownAfter: change.New.Autoscale.ResolvedScaleDownAfter(),
			WarmPool:       change.New.Autoscale.WarmPool,
			IdleToZero:     change.New.Autoscale.IdleToZero,
		})
		result.Modified = append(result.Modified, "mcp-server:"+change.Name+" (autoscale policy)")
	}
}

func (h *Handler) applyMCPServerChanges(ctx context.Context, diff MCPServerDiff, newCfg *config.Stack, result *ReloadResult) error {
	// Remove old servers
	for _, server := range diff.Removed {
		h.logger.Info("removing MCP server", "name", server.Name)

		// Unregister from gateway
		if err := h.gateway.UnregisterMCPServerContext(ctx, server.Name); err != nil {
			result.Errors = append(result.Errors, fmt.Sprintf("failed to retire %s: %v", server.Name, err))
		}

		// Card trust survives removal; re-addition must compare the stored identity.
		if server.A2A == nil {
			if err := h.gateway.ResetServerPins(server.Name); err != nil {
				h.logger.Warn("failed to reset schema pins for removed server", "name", server.Name, "error", err)
			}
		}

		// Stop and remove container(s) if the server was container-based. For
		// multi-replica servers we iterate replica containers; single-replica
		// preserves the pre-replicas naming (no suffix).
		if server.IsContainerBased() {
			for _, name := range replicaContainerNames(h.currentCfg.Name, &server) {
				if err := h.stopAndRemoveContainer(ctx, name); err != nil {
					h.logger.Warn("failed to remove container", "name", name, "error", err)
					result.Errors = append(result.Errors, fmt.Sprintf("failed to remove container %s: %v", name, err))
				}
			}
		}

		result.Removed = append(result.Removed, "mcp-server:"+server.Name)
	}

	// Disable retires the server without resetting pins. Other field edits
	// that arrived with the flip are stored in currentCfg and applied if the
	// server is enabled again.
	for _, server := range diff.Disabled {
		h.logger.Info("disabling MCP server", "name", server.Name)
		if err := h.gateway.UnregisterMCPServerContext(ctx, server.Name); err != nil {
			result.Errors = append(result.Errors, fmt.Sprintf("failed to retire %s: %v", server.Name, err))
		}
		if server.IsContainerBased() && h.currentCfg != nil {
			for _, name := range replicaContainerNames(h.currentCfg.Name, &server) {
				if err := h.stopAndRemoveContainer(ctx, name); err != nil {
					h.logger.Warn("failed to remove container", "name", name, "error", err)
					result.Errors = append(result.Errors, fmt.Sprintf("failed to remove container %s: %v", name, err))
				}
			}
		}
		result.Disabled = append(result.Disabled, "mcp-server:"+server.Name)
	}

	// Handle modified servers (stop old, start new)
	for _, change := range diff.Modified {
		h.logger.Info("reloading MCP server", "name", change.Name)
		executionChanged := !config.ExecutionEqual(change.Old, change.New)
		if executionChanged {
			contract, preflightErr := config.ResolveExecution(change.New)
			if preflightErr == nil && contract != nil && change.New.IsContainerBased() {
				if h.runtime == nil {
					preflightErr = fmt.Errorf("execution: runtime unavailable")
				} else if checker, ok := h.runtime.Runtime().(interface {
					PreflightExecution(context.Context, *config.ExecutionContract) error
				}); ok {
					preflightErr = checker.PreflightExecution(ctx, contract)
				} else {
					preflightErr = fmt.Errorf("execution: runtime preflight unavailable")
				}
			}
			if preflightErr != nil {
				result.Errors = append(result.Errors, fmt.Sprintf("execution preflight failed for %s: %v", change.Name, preflightErr))
				replaceMCPServer(newCfg, change.Old)
				continue
			}
			// Acceptance withdraws the old route before image preparation. A
			// failed replacement must not restore weaker serving intent.
			retireErr := h.gateway.UnregisterMCPServerContext(ctx, change.Name)
			if retireErr != nil {
				result.Errors = append(result.Errors, fmt.Sprintf("execution retirement failed for %s: %v", change.Name, retireErr))
				h.recordExecutionFailure(change.New, retireErr)
			}
			if change.Old.IsContainerBased() && h.runtime != nil && h.runtime.Runtime() != nil {
				workloads, cleanupErr := h.runtime.Runtime().List(ctx, runtime.WorkloadFilter{Stack: h.currentCfg.Name})
				if cleanupErr == nil {
					for _, workload := range workloads {
						if workload.Labels[runtime.LabelMCPServer] != change.Name {
							continue
						}
						if err := h.runtime.Runtime().Stop(ctx, workload.ID); err != nil {
							cleanupErr = fmt.Errorf("execution.cleanup: superseded replica stop failed")
							break
						}
						if err := h.runtime.Runtime().Remove(ctx, workload.ID); err != nil {
							cleanupErr = fmt.Errorf("execution.cleanup: superseded replica removal failed")
							break
						}
					}
				}
				if cleanupErr != nil {
					failure := fmt.Errorf("execution.cleanup: accepted revision cannot replace superseded replicas")
					result.Errors = append(result.Errors, failure.Error())
					h.recordExecutionFailure(change.New, failure)
					continue
				}
			}
			if retireErr != nil {
				continue
			}
		}
		desiredImage, err := h.prepareMCPServer(ctx, change.New, newCfg)
		if err != nil {
			result.Errors = append(result.Errors, fmt.Sprintf("failed to reload %s: %v", change.Name, err))
			// Preparation happens before replacement. Keep the old declaration
			// applied so the unchanged desired file is diffed and retried later.
			if executionChanged {
				h.recordExecutionFailure(change.New, fmt.Errorf("execution replacement preparation failed"))
			} else {
				replaceMCPServer(newCfg, change.Old)
			}
			continue
		}

		// Unregister from gateway
		if !executionChanged {
			if err := h.gateway.UnregisterMCPServerContext(ctx, change.Name); err != nil {
				result.Errors = append(result.Errors, fmt.Sprintf("failed to retire %s: %v", change.Name, err))
				h.recordExecutionFailure(change.New, err)
				continue
			}
		}

		// Stop old container(s) if it was container-based.
		if change.Old.IsContainerBased() {
			for _, name := range replicaContainerNames(h.currentCfg.Name, &change.Old) {
				if err := h.stopAndRemoveContainer(ctx, name); err != nil {
					h.logger.Warn("failed to stop container", "name", name, "error", err)
				}
			}
		}

		// Card trust survives edits and is reconciled by configured identity.
		// Legacy sources re-pin changed tool launch inputs on registration.
		if change.Old.A2A == nil && change.New.A2A == nil && !config.ExecutionOnlyChange(change.Old, change.New) {
			if err := h.gateway.ResetServerPins(change.Name); err != nil {
				h.logger.Warn("failed to reset schema pins for modified server", "name", change.Name, "error", err)
			}
		}

		// Start new server
		if err := h.startMCPServer(ctx, change.New, newCfg, desiredImage); err != nil {
			if needsAuth(err) {
				// Keep the execution report. RecordRegistrationFailure would
				// drop it, and a later enable of the same server would not
				// restore the desired intent recorded here.
				h.recordExecutionFailure(change.New, err)
				result.Modified = append(result.Modified, "mcp-server:"+change.Name)
				noteNeedsAuth(result, change.Name)
				continue
			}
			result.Errors = append(result.Errors, fmt.Sprintf("failed to reload %s: %v", change.Name, err))
			// The old server was already unregistered; record the failure so
			// the server surfaces as failed instead of silently vanishing.
			h.recordExecutionFailure(change.New, err)
			continue
		}

		result.Modified = append(result.Modified, "mcp-server:"+change.Name)
	}

	// Add new servers
	for _, server := range diff.Added {
		h.logger.Info("adding MCP server", "name", server.Name)
		desiredImage, err := h.prepareMCPServer(ctx, server, newCfg)
		if err != nil {
			result.Errors = append(result.Errors, fmt.Sprintf("failed to add %s: %v", server.Name, err))
			h.gateway.RecordRegistrationFailure(server.Name, err)
			removeMCPServer(newCfg, server.Name)
			continue
		}

		if err := h.startMCPServer(ctx, server, newCfg, desiredImage); err != nil {
			if needsAuth(err) {
				h.gateway.RecordRegistrationFailure(server.Name, err)
				result.Added = append(result.Added, "mcp-server:"+server.Name)
				noteNeedsAuth(result, server.Name)
				continue
			}
			result.Errors = append(result.Errors, fmt.Sprintf("failed to add %s: %v", server.Name, err))
			h.gateway.RecordRegistrationFailure(server.Name, err)
			continue
		}

		result.Added = append(result.Added, "mcp-server:"+server.Name)
	}

	// Enable follows the Added path: prepare, start, register. Pins are not
	// reset here; registration reconciles them.
	for _, server := range diff.Enabled {
		h.logger.Info("enabling MCP server", "name", server.Name)
		desiredImage, err := h.prepareMCPServer(ctx, server, newCfg)
		if err != nil {
			result.Errors = append(result.Errors, fmt.Sprintf("failed to enable %s: %v", server.Name, err))
			h.gateway.RecordRegistrationFailure(server.Name, err)
			// Leave the server disabled in the swapped config. The next
			// reload classifies it as Enabled and tries again. Added does
			// the same by removing the server; restoring the disabled copy
			// keeps the transition on the enable path, including pins.
			restoreDisabledMCPServer(newCfg, h.currentCfg, server.Name)
			continue
		}
		if err := h.startMCPServer(ctx, server, newCfg, desiredImage); err != nil {
			if needsAuth(err) {
				h.gateway.RecordRegistrationFailure(server.Name, err)
				result.Enabled = append(result.Enabled, "mcp-server:"+server.Name)
				noteNeedsAuth(result, server.Name)
				continue
			}
			result.Errors = append(result.Errors, fmt.Sprintf("failed to enable %s: %v", server.Name, err))
			h.gateway.RecordRegistrationFailure(server.Name, err)
			continue
		}
		result.Enabled = append(result.Enabled, "mcp-server:"+server.Name)
	}

	return nil
}

// stripInitialDisabled removes disabled servers and resources that were not
// in the previous config. Initial load carries them into currentCfg only.
func stripInitialDisabled(diff *ConfigDiff) {
	diff.MCPServers.Dormant = keepNamedChanges(diff.MCPServers.Dormant)
	diff.Resources.Dormant = keepNamedResourceChanges(diff.Resources.Dormant)
}

func keepNamedChanges(changes []MCPServerChange) []MCPServerChange {
	var out []MCPServerChange
	for _, change := range changes {
		if change.Old.Name != "" {
			out = append(out, change)
		}
	}
	return out
}

func keepNamedResourceChanges(changes []ResourceChange) []ResourceChange {
	var out []ResourceChange
	for _, change := range changes {
		if change.Old.Name != "" {
			out = append(out, change)
		}
	}
	return out
}

func replaceMCPServer(stack *config.Stack, server config.MCPServer) {
	for i := range stack.MCPServers {
		if stack.MCPServers[i].Name == server.Name {
			stack.MCPServers[i] = server
			return
		}
	}
}

func removeMCPServer(stack *config.Stack, name string) {
	for i := range stack.MCPServers {
		if stack.MCPServers[i].Name == name {
			stack.MCPServers = append(stack.MCPServers[:i], stack.MCPServers[i+1:]...)
			return
		}
	}
}

// restoreDisabledMCPServer puts the previous disabled copy back so a later
// reload classifies the server as Enabled again. A missing disabled copy is
// removed so the next reload treats the server as Added and still retries.
func restoreDisabledMCPServer(stack, previous *config.Stack, name string) {
	if previous != nil {
		for i := range previous.MCPServers {
			if previous.MCPServers[i].Name == name && !previous.MCPServers[i].IsEnabled() {
				replaceMCPServer(stack, previous.MCPServers[i])
				return
			}
		}
	}
	removeMCPServer(stack, name)
}

func (h *Handler) applyResourceChanges(ctx context.Context, diff ResourceDiff, newCfg *config.Stack, result *ReloadResult) error {
	// Remove old resources
	for _, res := range diff.Removed {
		h.logger.Info("removing resource", "name", res.Name)

		containerName := containerName(h.currentCfg.Name, res.Name)
		if err := h.stopAndRemoveContainer(ctx, containerName); err != nil {
			h.logger.Warn("failed to remove container", "name", res.Name, "error", err)
			result.Errors = append(result.Errors, fmt.Sprintf("failed to remove resource %s: %v", res.Name, err))
		}

		result.Removed = append(result.Removed, "resource:"+res.Name)
	}

	for _, res := range diff.Disabled {
		h.logger.Info("disabling resource", "name", res.Name)
		if h.currentCfg != nil {
			name := containerName(h.currentCfg.Name, res.Name)
			if err := h.stopAndRemoveContainer(ctx, name); err != nil {
				h.logger.Warn("failed to remove container", "name", res.Name, "error", err)
				result.Errors = append(result.Errors, fmt.Sprintf("failed to remove resource %s: %v", res.Name, err))
			}
		}
		result.Disabled = append(result.Disabled, "resource:"+res.Name)
	}

	// Handle modified resources
	for _, change := range diff.Modified {
		h.logger.Info("reloading resource", "name", change.Name)

		containerName := containerName(h.currentCfg.Name, change.Name)
		if err := h.stopAndRemoveContainer(ctx, containerName); err != nil {
			h.logger.Warn("failed to stop container", "name", change.Name, "error", err)
		}

		if err := h.startResource(ctx, change.New, newCfg); err != nil {
			result.Errors = append(result.Errors, fmt.Sprintf("failed to reload %s: %v", change.Name, err))
			continue
		}

		result.Modified = append(result.Modified, "resource:"+change.Name)
	}

	// Add new resources
	for _, res := range diff.Added {
		h.logger.Info("adding resource", "name", res.Name)

		if err := h.startResource(ctx, res, newCfg); err != nil {
			result.Errors = append(result.Errors, fmt.Sprintf("failed to add %s: %v", res.Name, err))
			continue
		}

		result.Added = append(result.Added, "resource:"+res.Name)
	}

	for _, res := range diff.Enabled {
		h.logger.Info("enabling resource", "name", res.Name)
		if err := h.startResource(ctx, res, newCfg); err != nil {
			result.Errors = append(result.Errors, fmt.Sprintf("failed to enable %s: %v", res.Name, err))
			continue
		}
		result.Enabled = append(result.Enabled, "resource:"+res.Name)
	}

	return nil
}

// ensureNetworks creates the stack's network(s) if they do not already exist.
// Mirrors the network setup in pkg/runtime/orchestrator.go Up, but is only
// invoked during the stackless initial-load path where Up was never called.
func (h *Handler) ensureNetworks(ctx context.Context, stack *config.Stack) error {
	if h.runtime == nil {
		return fmt.Errorf("container runtime unavailable (Docker/Podman not detected); load the stack via 'gridctl apply' instead")
	}
	rt := h.runtime.Runtime()
	if rt == nil {
		return fmt.Errorf("container runtime unavailable (Docker/Podman not detected); load the stack via 'gridctl apply' instead")
	}

	if len(stack.Networks) > 0 {
		for _, net := range stack.Networks {
			h.logger.Info("creating network", "name", net.Name)
			if err := rt.EnsureNetwork(ctx, net.Name, runtime.NetworkOptions{
				Driver: net.Driver,
				Stack:  stack.Name,
			}); err != nil {
				return fmt.Errorf("ensuring network %s: %w", net.Name, err)
			}
		}
		return nil
	}

	h.logger.Info("creating network", "name", stack.Network.Name)
	if err := rt.EnsureNetwork(ctx, stack.Network.Name, runtime.NetworkOptions{
		Driver: stack.Network.Driver,
		Stack:  stack.Name,
	}); err != nil {
		return fmt.Errorf("ensuring network: %w", err)
	}
	return nil
}

func (h *Handler) stopAndRemoveContainer(ctx context.Context, containerName string) error {
	rt := h.runtime.Runtime()

	exists, id, err := rt.Exists(ctx, containerName)
	if err != nil {
		return err
	}
	if !exists {
		return nil
	}

	if err := rt.Stop(ctx, id); err != nil {
		h.logger.Warn("failed to stop container", "name", containerName, "error", err)
	}

	return rt.Remove(ctx, id)
}

func (h *Handler) prepareMCPServer(ctx context.Context, server config.MCPServer, stack *config.Stack) (string, error) {
	if !server.IsContainerBased() {
		return "", nil
	}
	if h.runtime == nil {
		return "", fmt.Errorf("container runtime unavailable (Docker/Podman not detected); load the stack via 'gridctl apply' instead")
	}
	return h.runtime.PrepareMCPServer(ctx, stack.Name, &server, false)
}

func needsAuth(err error) bool {
	var needs *mcp.NeedsAuthError
	return errors.As(err, &needs)
}

func noteNeedsAuth(result *ReloadResult, name string) {
	result.NeedsAuth = append(result.NeedsAuth, "mcp-server:"+name)
}

func (h *Handler) recordExecutionFailure(server config.MCPServer, failure error) {
	contract, err := config.ResolveExecution(server)
	if err != nil {
		h.gateway.RecordRegistrationFailure(server.Name, err)
		return
	}
	h.gateway.RecordExecutionFailure(server.Name, execution.RequestedReport(contract), failure)
}

func (h *Handler) startMCPServer(ctx context.Context, server config.MCPServer, stack *config.Stack, desiredImage string) error {
	contract, err := config.ResolveExecution(server)
	if err != nil {
		return err
	}
	replicas := effectiveReplicas(&server)

	// Skip container creation for non-container servers. Still produce N
	// placeholder ReplicaRuntime entries so the registrar creates N clients.
	if !server.IsContainerBased() {
		if h.registerServer != nil {
			return h.registerServer(ctx, server, make([]ReplicaRuntime, replicas), h.stackPath)
		}
		return nil
	}

	// Start container
	if h.runtime == nil {
		return fmt.Errorf("container runtime unavailable (Docker/Podman not detected); load the stack via 'gridctl apply' instead")
	}
	rt := h.runtime.Runtime()
	if rt == nil {
		return fmt.Errorf("container runtime unavailable (Docker/Podman not detected); load the stack via 'gridctl apply' instead")
	}
	configsRevision, err := config.ConfigsRevision(ctx, server.Configs)
	if err != nil {
		return fmt.Errorf("reading configs for %s: %w", server.Name, err)
	}
	if server.Source == nil {
		if err := rt.EnsureImage(ctx, desiredImage); err != nil {
			return fmt.Errorf("ensuring image: %w", err)
		}
	}

	// Determine network name
	networkName := stack.Network.Name
	if len(stack.Networks) > 0 && server.Network != "" {
		networkName = server.Network
	}

	// Start one container per replica. Each replica gets its own host port;
	// for multi-replica servers the workload name gets a "-replica-<id>"
	// suffix so container names don't collide.
	runtimes := make([]ReplicaRuntime, 0, replicas)
	for replicaID := 0; replicaID < replicas; replicaID++ {
		hostPort := 0
		if server.Transport != "stdio" {
			hostPort = h.allocatePort(ctx)
		}
		workloadName := server.Name
		if replicas > 1 {
			workloadName = fmt.Sprintf("%s-replica-%d", server.Name, replicaID)
		}
		cfg := runtime.WorkloadConfig{
			Execution:   contract,
			Name:        workloadName,
			Stack:       stack.Name,
			Type:        runtime.WorkloadTypeMCPServer,
			Image:       desiredImage,
			Command:     server.Command,
			Env:         server.Env,
			NetworkName: networkName,
			ExposedPort: server.Port,
			HostPort:    hostPort,
			Volumes:     server.Volumes,
			Configs:     server.Configs,
			Transport:   server.Transport,
			Labels: runtime.WithConfigsRevision(map[string]string{
				"gridctl.managed":    "true",
				"gridctl.stack":      stack.Name,
				"gridctl.mcp-server": server.Name,
			}, configsRevision),
		}

		status, err := rt.Start(ctx, cfg)
		if err != nil {
			return fmt.Errorf("starting container replica %d: %w", replicaID, err)
		}

		actualHostPort := status.HostPort
		if actualHostPort == 0 && server.Transport != "stdio" {
			actualHostPort = hostPort
		}
		runtimes = append(runtimes, ReplicaRuntime{HostPort: actualHostPort, ContainerID: string(status.ID)})
	}

	if h.registerServer != nil {
		server.Image = desiredImage
		return h.registerServer(ctx, server, runtimes, h.stackPath)
	}

	return nil
}

// effectiveReplicas returns the replica count, treating zero/negative as 1.
func effectiveReplicas(server *config.MCPServer) int {
	if server.Replicas <= 0 {
		return 1
	}
	return server.Replicas
}

func (h *Handler) startResource(ctx context.Context, res config.Resource, stack *config.Stack) error {
	if h.runtime == nil {
		return fmt.Errorf("container runtime unavailable (Docker/Podman not detected); load the stack via 'gridctl apply' instead")
	}
	rt := h.runtime.Runtime()
	if rt == nil {
		return fmt.Errorf("container runtime unavailable (Docker/Podman not detected); load the stack via 'gridctl apply' instead")
	}

	// Pull image
	if err := rt.EnsureImage(ctx, res.Image); err != nil {
		return fmt.Errorf("ensuring image: %w", err)
	}

	// Determine network name
	networkName := stack.Network.Name
	if len(stack.Networks) > 0 && res.Network != "" {
		networkName = res.Network
	}

	cfg := runtime.WorkloadConfig{
		Name:        res.Name,
		Stack:       stack.Name,
		Type:        runtime.WorkloadTypeResource,
		Image:       res.Image,
		Env:         res.Env,
		NetworkName: networkName,
		Volumes:     res.Volumes,
		Labels: map[string]string{
			"gridctl.managed":  "true",
			"gridctl.stack":    stack.Name,
			"gridctl.resource": res.Name,
		},
	}

	_, err := rt.Start(ctx, cfg)
	return err
}

func (h *Handler) allocatePort(ctx context.Context) int {
	// Get current servers to find next available port
	statuses := h.gateway.Status()
	maxPort := h.basePort - 1

	for _, s := range statuses {
		// Extract port from endpoint if available
		if s.Endpoint != "" {
			var port int
			if _, err := fmt.Sscanf(s.Endpoint, "http://localhost:%d", &port); err == nil {
				if port > maxPort {
					maxPort = port
				}
			}
		}
	}

	return maxPort + 1
}

func containerName(stack, name string) string {
	return "gridctl-" + stack + "-" + name
}

// replicaContainerNames returns the container names for each replica of a
// server. Single-replica servers keep the pre-replicas name (no suffix) so
// backward-compatible stacks see no change.
func replicaContainerNames(stack string, server *config.MCPServer) []string {
	n := effectiveReplicas(server)
	if n <= 1 {
		return []string{containerName(stack, server.Name)}
	}
	names := make([]string, 0, n)
	base := containerName(stack, server.Name)
	for i := 0; i < n; i++ {
		names = append(names, fmt.Sprintf("%s-replica-%d", base, i))
	}
	return names
}
