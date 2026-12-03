package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/gridctl/gridctl/pkg/execution"
	"github.com/gridctl/gridctl/pkg/mcp"
	"github.com/gridctl/gridctl/pkg/output"
	"github.com/gridctl/gridctl/pkg/pins"
	"github.com/gridctl/gridctl/pkg/runtime"
	_ "github.com/gridctl/gridctl/pkg/runtime/docker" // Register DockerRuntime factory
	"github.com/gridctl/gridctl/pkg/state"

	"github.com/spf13/cobra"
)

var (
	statusStack        string
	statusShowReplicas bool
	statusJSON         bool
	statusPlain        *bool
)

// statusGatewayJSON is one gateway entry of `gridctl status --json`.
// The schema is backward compatible within 0.x: fields may be added,
// never removed or retyped without a clearly-labeled release.
type statusGatewayJSON struct {
	Name          string    `json:"name"`
	Port          int       `json:"port"`
	PID           int       `json:"pid"`
	Status        string    `json:"status"`
	StartedAt     time.Time `json:"started_at"`
	CodeMode      string    `json:"code_mode,omitempty"`
	ToolDiscovery string    `json:"tool_discovery,omitempty"`
	// Features mirrors /api/status features: each enabled experimental
	// flag mapped to true. Omitted when nothing is enabled.
	Features   map[string]bool `json:"features,omitempty"`
	Extensions []string        `json:"extensions,omitempty"`
	// Override is the override file the daemon merged, when one is active.
	Override string `json:"override,omitempty"`
	// BinaryVersion is the gridctl version the daemon recorded. Empty in
	// state files written before the field existed. Additive (Article VIII).
	BinaryVersion string `json:"binary_version,omitempty"`
	// Variables is the daemon's variable-store state from /api/var/status.
	// Omitted when the gateway is stopped or the read fails. Additive.
	Variables *gatewayVarStatus `json:"variables,omitempty"`
}

// statusContainerJSON is one container entry of `gridctl status --json`.
type statusContainerJSON struct {
	ID        string `json:"id"`
	Name      string `json:"name"`
	Type      string `json:"type"`
	Image     string `json:"image"`
	State     string `json:"state"`
	Message   string `json:"message,omitempty"`
	PinStatus string `json:"pin_status,omitempty"`
}

// statusMCPServerJSON is one MCP server entry of `gridctl status --json`,
// mirroring the gateway API payload plus the owning stack.
type statusMCPServerJSON struct {
	Stack string `json:"stack"`
	mcpServerAPI
}

// statusReport is the machine-readable shape of `gridctl status --json`.
type statusReport struct {
	// Home is the resolved home directory this invocation runs under
	// (add-only field; GRIDCTL_HOME when overridden).
	Home       string                `json:"home,omitempty"`
	Gateways   []statusGatewayJSON   `json:"gateways"`
	Containers []statusContainerJSON `json:"containers"`
	MCPServers []statusMCPServerJSON `json:"mcp_servers"`
}

var statusCmd = &cobra.Command{
	Use:   "status",
	Short: "Show status of gateways and containers",
	Long: `Displays the current status of gridctl-managed gateways and containers.

Shows running gateways with their ports, and container states.
Use --stack to filter by a specific stack.
Use --replicas to expand multi-replica servers to one row per replica.`,
	Example: `  gridctl status               Show all gateways and containers
  gridctl status --replicas    One row per replica
  gridctl status --json        Machine-readable output`,
	RunE: func(cmd *cobra.Command, args []string) error {
		format := ""
		if statusJSON {
			format = "json"
		}
		if err := resolvePlain(*statusPlain, format); err != nil {
			return err
		}
		return runStatus(statusStack, statusShowReplicas, statusJSON, *statusPlain)
	},
}

func init() {
	statusCmd.Flags().StringVarP(&statusStack, "stack", "s", "", "Only show containers from this stack")
	statusCmd.Flags().BoolVar(&statusShowReplicas, "replicas", false, "Expand to one row per replica instead of rolled-up per-server state")
	statusCmd.Flags().BoolVar(&statusJSON, "json", false, "Output status as JSON")
	statusPlain = addPlainFlag(statusCmd)
}

// statusListContainers lists containers for status. Tests replace it so a
// missing socket is not required. Construction stays in newCLIRuntimeFn.
var statusListContainers = func(ctx context.Context, rt *runtime.Orchestrator, stack string) ([]runtime.WorkloadStatus, error) {
	return rt.Status(ctx, stack)
}

// closeStatusRuntime releases the client status built. Tests that return an
// empty orchestrator replace it; Close on that value panics.
var closeStatusRuntime = func(rt *runtime.Orchestrator) {
	if rt != nil {
		_ = rt.Close()
	}
}

func runStatus(stack string, showReplicas, asJSON, plain bool) error {
	// Resolve before any table or JSON so a bad --runtime never emits a
	// partial document. Any other failure still exits 0 with containers: [].
	// The flag error is not gated on stack contents: --runtime bogus exits 1
	// even when every stack in scope is container-free.
	rt, rtErr := newCLIRuntimeFn()
	if errors.Is(rtErr, errRuntimeFlag) {
		return rtErr
	}
	if rt != nil {
		defer closeStatusRuntime(rt)
	}

	// In JSON mode all human chrome (warnings, hints) moves to stderr so
	// stdout carries nothing but the document.
	printer := output.New()
	if asJSON {
		printer = output.NewWithWriter(os.Stderr)
	}
	printer.SetPlain(plain)

	// Show gateway status from state files
	states, statesErr := state.List()
	if statesErr != nil && !os.IsNotExist(statesErr) {
		printer.Warn("could not read state files", "error", statesErr)
	}

	// Filter by stack if specified
	var filteredStates []state.DaemonState
	for _, s := range states {
		if stack == "" || s.StackName == stack {
			filteredStates = append(filteredStates, s)
		}
	}

	// Build gateway summaries (table rows) and their JSON mirror
	var gateways []output.GatewaySummary
	gatewaysJSON := make([]statusGatewayJSON, 0, len(filteredStates))
	probes := make(map[string]runtimeNeedProbe, len(filteredStates))
	for _, s := range filteredStates {
		status := "stopped"
		if state.IsRunning(&s) {
			status = "running"
		}
		gw := output.GatewaySummary{
			Name:    s.StackName,
			Port:    s.Port,
			PID:     s.PID,
			Status:  status,
			Started: formatDuration(time.Since(s.StartedAt)),
			Version: s.BinaryVersion,
		}
		// Query the running gateway for code mode and experimental flag status
		var features map[string]bool
		var extensions []string
		var override string
		var authWarn string
		var toolDiscovery string
		var statusReached bool
		var variables *gatewayVarStatus
		if status == "running" {
			gs := queryGatewayStatus(s.Port)
			gw.CodeMode = gs.CodeMode
			toolDiscovery = gs.ToolDiscovery
			features = gs.Features
			extensions = gs.Extensions
			override = gs.Override
			authWarn = gs.AuthWarn
			statusReached = gs.Reached
			probes[s.StackName] = runtimeNeedProbe{
				Reached:    gs.Reached,
				Override:   gs.Override,
				MCPServers: gs.MCPServers,
				Resources:  gs.Resources,
			}
			if vs, err := readGatewayVarStatus(context.Background(), s); err == nil {
				variables = &vs
				gw.Vars = vs.label()
			}
		}
		if authWarn != "" {
			printer.Warn(authWarn, "stack", s.StackName)
		}
		gateways = append(gateways, gw)
		gatewaysJSON = append(gatewaysJSON, statusGatewayJSON{
			Name:          s.StackName,
			Port:          s.Port,
			PID:           s.PID,
			Status:        status,
			StartedAt:     s.StartedAt,
			CodeMode:      gw.CodeMode,
			ToolDiscovery: toolDiscovery,
			Features:      features,
			Extensions:    extensions,
			Override:      override,
			BinaryVersion: s.BinaryVersion,
			Variables:     variables,
		})
		if !asJSON && status == "running" && s.BinaryVersion != "" && s.BinaryVersion != version {
			line := restartLineForStatus(s, override, !statusReached)
			fmt.Fprintln(os.Stderr, daemonVersionWarning(s.StackName, s.BinaryVersion, version, line))
		}
	}

	// Load pin status for all filtered stacks (best-effort; errors are non-fatal).
	pinLabels := loadPinLabels(filteredStates)

	// Show container status whenever a runtime answers, including on a host
	// whose recorded stacks are container-free. Gate the warning, not the
	// query, so leftover containers stay visible. Classification uses the
	// probes collected above; the client was built before that loop.
	needed, unknown := classifyRuntimeNeed(context.Background(), filteredStates, probes)
	// A list error is unknown, not an empty host. Do not suppress the
	// warning when the runtime query also failed.
	if statesErr != nil && !os.IsNotExist(statesErr) {
		unknown = append(unknown, unreadableStateStacks)
	}
	var containers []output.ContainerSummary
	containersJSON := make([]statusContainerJSON, 0)
	queryFailed := rtErr != nil || rt == nil
	if queryFailed {
		cause := rtErr
		if cause == nil {
			cause = errors.New("container runtime unavailable")
		}
		warnContainerRuntime(printer, needed, unknown, cause)
	} else {
		ctx := context.Background()
		workloadStatuses, statusErr := statusListContainers(ctx, rt, stack)
		if statusErr != nil {
			queryFailed = true
			warnContainerRuntime(printer, needed, unknown, statusErr)
		} else {
			for _, s := range workloadStatuses {
				// Get workload name from labels
				var workloadName string
				if s.Labels != nil {
					if name, ok := s.Labels[runtime.LabelMCPServer]; ok {
						workloadName = name
					} else if name, ok := s.Labels[runtime.LabelResource]; ok {
						workloadName = name
					} else if name, ok := s.Labels[runtime.LabelAgent]; ok {
						workloadName = name
					}
				}
				// Truncate ID for display
				id := string(s.ID)
				if len(id) > 12 {
					id = id[:12]
				}
				containers = append(containers, output.ContainerSummary{
					ID:        id,
					Name:      workloadName,
					Type:      string(s.Type),
					Image:     s.Image,
					State:     string(s.State),
					Message:   s.Message,
					PinStatus: pinLabels[workloadName],
				})
				containersJSON = append(containersJSON, statusContainerJSON{
					ID:        id,
					Name:      workloadName,
					Type:      string(s.Type),
					Image:     s.Image,
					State:     string(s.State),
					Message:   s.Message,
					PinStatus: pinLabels[workloadName],
				})
			}
		}
	}

	resolvedHome, _ := state.Home()

	if asJSON {
		report := statusReport{
			Home:       resolvedHome,
			Gateways:   gatewaysJSON,
			Containers: containersJSON,
			MCPServers: make([]statusMCPServerJSON, 0),
		}
		for _, s := range filteredStates {
			if !state.IsRunning(&s) {
				continue
			}
			for _, srv := range queryMCPServers(s.Port) {
				report.MCPServers = append(report.MCPServers, statusMCPServerJSON{Stack: s.StackName, mcpServerAPI: srv})
			}
		}
		return output.EncodeJSON(os.Stdout, report)
	}

	if state.HomeOverridden() {
		printer.Info("Home", "path", resolvedHome, "source", state.HomeEnv)
	}
	warnDaemonHomeMismatch(printer, resolvedHome, filteredStates)

	if len(containers) == 0 && len(gateways) == 0 {
		if queryFailed {
			printer.Info("No managed gateways found (container runtime not reachable; containers not checked)")
		} else {
			printer.Info("No managed gateways or containers found")
		}
		printer.Hint("Try: gridctl apply <stack.yaml>  or  gridctl serve")
		return nil
	}

	// Print tables
	printer.Gateways(gateways)
	for _, gw := range gatewaysJSON {
		if gw.Override != "" {
			printer.Info("override", "stack", gw.Name, "path", gw.Override)
		}
	}
	printer.Containers(containers)

	// MCP server tables: query each running gateway for replica info. If
	// --replicas is set, render one row per replica instead of a rollup.
	// More than one printed table is labeled with its stack name. One
	// table keeps the untitled heading.
	type serverTable struct {
		name    string
		servers []mcpServerAPI
	}
	var serverTables []serverTable
	for _, s := range filteredStates {
		if !state.IsRunning(&s) {
			continue
		}
		servers := queryMCPServers(s.Port)
		if len(servers) == 0 {
			continue
		}
		serverTables = append(serverTables, serverTable{name: s.StackName, servers: servers})
	}
	for _, table := range serverTables {
		title := ""
		if len(serverTables) > 1 {
			title = table.name
		}
		if showReplicas {
			printer.ReplicasTitled(title, buildReplicaDetails(table.servers))
		} else {
			printer.MCPServersTitled(title, buildMCPRollup(table.servers))
		}
		printStrippedCapabilities(printer, table.servers)
	}

	// Show trace activity summary for each running gateway.
	for _, s := range filteredStates {
		if state.IsRunning(&s) {
			if count := queryTraceCount(s.Port); count >= 0 {
				printer.Info("traces recorded (last 24h)", "stack", s.StackName, "count", count)
			}
		}
	}

	return nil
}

// queryTraceCount queries a running gateway for the number of recorded traces.
// Returns -1 if the gateway is unreachable or tracing is unavailable.
func queryTraceCount(port int) int {
	api := newDaemonAPI(port, 2*time.Second)
	resp, err := api.Get(api.URL("/api/traces"))
	if err != nil {
		return -1
	}
	defer resp.Body.Close()
	if api.describeUnauthorized(resp) != nil {
		return -1
	}
	var traces []struct{}
	if json.NewDecoder(resp.Body).Decode(&traces) == nil {
		return len(traces)
	}
	return -1
}

// mcpServerAPI mirrors the subset of internal/api.MCPServerStatus the CLI needs
// to render rolled-up and per-replica views. Defined locally so the CLI does
// not pull in the internal/api package.
type mcpServerAPI struct {
	Execution    *execution.Report `json:"execution,omitempty"`
	Name         string            `json:"name"`
	Transport    string            `json:"transport"`
	External     bool              `json:"external"`
	LocalProcess bool              `json:"localProcess"`
	SSH          bool              `json:"ssh"`
	OpenAPI      bool              `json:"openapi"`
	A2A          bool              `json:"a2a,omitempty"`
	Healthy      *bool             `json:"healthy,omitempty"`
	HealthError  string            `json:"healthError,omitempty"`
	RegFailed    bool              `json:"registrationFailed,omitempty"`
	// ProtocolGeneration is the resolved MCP protocol era ("handshake"
	// or "stateless"); empty for OpenAPI adapters.
	ProtocolGeneration    string           `json:"protocolGeneration,omitempty"`
	PromptCount           int              `json:"promptCount"`
	MCPResourceCount      int              `json:"mcpResourceCount"`
	ResourceTemplateCount int              `json:"resourceTemplateCount"`
	Capabilities          mcpCapabilityAPI `json:"capabilities"`
	ResourceCollisions    int              `json:"resourceCollisions"`
	ResourceListError     string           `json:"resourceListError,omitempty"`
	AuthStatus            string           `json:"authStatus,omitempty"`
	AuthIssuer            string           `json:"authIssuer,omitempty"`
	AuthExpiry            *time.Time       `json:"authExpiry,omitempty"`
	Replicas              []mcpReplicaAPI  `json:"replicas,omitempty"`
	Autoscale             *autoscaleAPI    `json:"autoscale,omitempty"`
	StderrTail            []string         `json:"stderrTail,omitempty"`
	Description           string           `json:"description,omitempty"`
	Enabled               *bool            `json:"enabled,omitempty"`
	Overrides             []string         `json:"overrides,omitempty"`
	SubscriptionStream    string           `json:"subscriptionStream,omitempty"`
	// PinHeld is true while block mode is withholding this server. Omitted
	// when false. The human table has no new column; the STATE cell and the
	// --replicas suffix carry it.
	PinHeld bool `json:"pinHeld,omitempty"`

	// StrippedClientCapabilities lists client capabilities withheld from
	// this server. Omitted when empty. The human table has no new column;
	// a line after the table names the server and the list.
	StrippedClientCapabilities []string `json:"strippedClientCapabilities,omitempty"`

	// NotCarried lists known protocol features this server does not get
	// through the gateway. Omitted when empty, including on an older daemon.
	NotCarried []mcpNotCarriedAPI `json:"notCarried,omitempty"`
}

// mcpNotCarriedAPI is one notCarried entry. Extension is set only when
// the daemon included a printable extension identifier.
type mcpNotCarriedAPI struct {
	ID        string `json:"id"`
	Label     string `json:"label"`
	Basis     string `json:"basis"`
	Extension string `json:"extension,omitempty"`
}

// mcpCapabilityAPI is the downstream capability projection on status JSON.
type mcpCapabilityAPI struct {
	Prompts              bool `json:"prompts"`
	Resources            bool `json:"resources"`
	ResourcesSubscribe   bool `json:"resourcesSubscribe"`
	ResourcesListChanged bool `json:"resourcesListChanged"`
	ToolsListChanged     bool `json:"toolsListChanged"`
}

// autoscaleAPI mirrors the subset of mcp.AutoscaleStatus the CLI renders in
// the AUTOSCALE column.
type autoscaleAPI struct {
	Min            int `json:"min"`
	Max            int `json:"max"`
	Current        int `json:"current"`
	Target         int `json:"target"`
	TargetInFlight int `json:"targetInFlight"`
}

// mcpReplicaAPI is the per-replica slice of mcpServerAPI.
type mcpReplicaAPI struct {
	Execution         *execution.Report  `json:"execution,omitempty"`
	ReplicaID         int                `json:"replicaId"`
	State             string             `json:"state"`
	Healthy           bool               `json:"healthy"`
	InFlight          int64              `json:"inFlight"`
	StartedAt         time.Time          `json:"startedAt,omitempty"`
	LastCheck         *time.Time         `json:"lastCheck,omitempty"`
	LastHealthy       *time.Time         `json:"lastHealthy,omitempty"`
	LastError         string             `json:"lastError,omitempty"`
	Exit              *mcp.ContainerExit `json:"exit,omitempty"`
	RestartAttempts   uint32             `json:"restartAttempts,omitempty"`
	NextRetryAt       *time.Time         `json:"nextRetryAt,omitempty"`
	PID               int                `json:"pid,omitempty"`
	ContainerID       string             `json:"containerId,omitempty"`
	RestartPolicy     string             `json:"restartPolicy,omitempty"`
	RestartExhausted  bool               `json:"restartExhausted,omitempty"`
	ContainerRestarts uint32             `json:"containerRestarts,omitempty"`
}

// queryMCPServers fetches the /api/mcp-servers payload from a running
// gateway. Returns nil if the gateway is unreachable or the response is
// malformed — the CLI renders whatever it can.
func queryMCPServers(port int) []mcpServerAPI {
	api := newDaemonAPI(port, 2*time.Second)
	resp, err := api.Get(api.URL("/api/mcp-servers"))
	if err != nil {
		return nil
	}
	defer resp.Body.Close()
	if api.describeUnauthorized(resp) != nil {
		return nil
	}

	var servers []mcpServerAPI
	if err := json.NewDecoder(resp.Body).Decode(&servers); err != nil {
		return nil
	}
	return servers
}

// printStrippedCapabilities prints one line per server whose stateless
// downstream requests withheld a client capability. The rollup and
// --replicas views both call it after the table. A server with an empty
// list prints nothing. No table column is added.
func printStrippedCapabilities(printer *output.Printer, servers []mcpServerAPI) {
	if printer == nil {
		return
	}
	for _, srv := range servers {
		if len(srv.StrippedClientCapabilities) == 0 {
			continue
		}
		printer.Info("client capabilities not relayed",
			"server", srv.Name,
			"capabilities", strings.Join(srv.StrippedClientCapabilities, ", "))
	}
}

// buildMCPRollup converts API statuses into the rolled-up table rows shown
// by `gridctl status`.
func buildMCPRollup(servers []mcpServerAPI) []output.MCPServerRollup {
	rows := make([]output.MCPServerRollup, 0, len(servers))
	now := time.Now()
	for _, srv := range servers {
		row := output.MCPServerRollup{
			Name:      srv.Name,
			Type:      mcpServerType(srv),
			Replicas:  "—",
			State:     "healthy",
			Autoscale: formatAutoscaleCell(srv.Autoscale),
			Prompts:   srv.PromptCount,
			Resources: srv.MCPResourceCount,
		}
		if srv.Enabled != nil && !*srv.Enabled {
			row.State = "disabled"
			rows = append(rows, row)
			continue
		}
		n := len(srv.Replicas)
		healthy := 0
		var firstRestarting *mcpReplicaAPI
		if n > 0 {
			for i := range srv.Replicas {
				r := &srv.Replicas[i]
				if r.Healthy {
					healthy++
				} else if firstRestarting == nil && r.State == "restarting" {
					firstRestarting = r
				}
			}
			if n > 1 {
				row.Replicas = fmt.Sprintf("%d/%d", healthy, n)
			}
		}
		// A schema-pin hold wins over every replica state, including idle,
		// needs auth, failed, and unknown. disabled above still wins.
		if srv.PinHeld {
			row.State = fmt.Sprintf("held (run 'gridctl pins approve %s')", srv.Name)
			rows = append(rows, row)
			continue
		}
		if n == 0 {
			// Autoscaled servers can legitimately report 0 replicas (scale-
			// to-zero): show the autoscale stats. Checked before the failed
			// branch because a stale unhealthy rollup can linger for one
			// health interval after the last replica is reaped.
			if srv.Autoscale != nil {
				row.State = "idle"
				rows = append(rows, row)
				continue
			}
			// A server waiting on downstream authorization is actionable,
			// not failed: point at the fix instead of an error. A row
			// with no kind flag and no transport is an older daemon;
			// show the same dash as a registration failure instead of
			// container.
			if srv.AuthStatus == "needs_auth" {
				if !srv.External && !srv.LocalProcess && !srv.SSH && !srv.OpenAPI && !srv.A2A && srv.Transport == "" {
					row.Type = "—"
				}
				row.State = fmt.Sprintf("needs auth (run 'gridctl auth login %s')", srv.Name)
				rows = append(rows, row)
				continue
			}
			// A server that failed gateway registration reports healthy=false
			// with the failure reason and no replicas; show it as failed
			// rather than omitting the row.
			if srv.Healthy != nil && !*srv.Healthy {
				if srv.RegFailed && !srv.External && !srv.LocalProcess && !srv.SSH && !srv.OpenAPI && !srv.A2A && srv.Transport == "" {
					row.Type = "—"
				}
				row.State = formatFailedState(srv.HealthError)
				rows = append(rows, row)
				continue
			}
			// No replica info (e.g. pre-phase-3 daemon, or external transport).
			row.State = "unknown"
			rows = append(rows, row)
			continue
		}
		switch healthy {
		case n:
			row.State = "healthy"
		case 0:
			row.State = "unhealthy"
		default:
			row.State = formatDegradedState(firstRestarting, now)
		}
		rows = append(rows, row)
	}
	return rows
}

// formatFailedState renders the State cell for a server that failed gateway
// registration, truncating long error messages so the table stays readable.
// The full message is available via --json and /api/mcp-servers.
func formatFailedState(healthError string) string {
	if healthError == "" {
		return "failed"
	}
	const maxErrLen = 60
	if len(healthError) > maxErrLen {
		cut := maxErrLen - 1
		for cut > 0 && !utf8.RuneStart(healthError[cut]) {
			cut--
		}
		healthError = healthError[:cut] + "…"
	}
	return fmt.Sprintf("failed (%s)", healthError)
}

// formatAutoscaleCell produces the "min/current/max (target=N)" render used
// in the AUTOSCALE column. Returns "" when the server is not autoscaled so
// the column renderer can suppress it for static-only stacks.
func formatAutoscaleCell(a *autoscaleAPI) string {
	if a == nil {
		return ""
	}
	return fmt.Sprintf("%d/%d/%d (target=%d)", a.Min, a.Current, a.Max, a.TargetInFlight)
}

// buildReplicaDetails converts API statuses into the per-replica rows for
// `gridctl status --replicas`. Autoscaled servers with zero replicas still
// produce one synthetic row so scale-to-zero state is visible.
func buildReplicaDetails(servers []mcpServerAPI) []output.ReplicaDetail {
	var rows []output.ReplicaDetail
	now := time.Now()
	for _, srv := range servers {
		autoCell := formatAutoscaleCell(srv.Autoscale)
		if len(srv.Replicas) == 0 && srv.Autoscale != nil {
			state := "idle"
			if srv.PinHeld {
				state += "; held"
			}
			rows = append(rows, output.ReplicaDetail{
				Server:    srv.Name,
				Replica:   0,
				Handle:    "—",
				State:     state,
				Uptime:    "—",
				InFlight:  0,
				Autoscale: autoCell,
			})
			continue
		}
		for _, r := range srv.Replicas {
			state := r.State
			if srv.PinHeld {
				state += "; held"
			}
			row := output.ReplicaDetail{
				Server:    srv.Name,
				Replica:   r.ReplicaID,
				Handle:    replicaHandle(r),
				State:     state,
				InFlight:  r.InFlight,
				Autoscale: autoCell,
			}
			if r.Healthy && !r.StartedAt.IsZero() {
				row.Uptime = formatUptime(now.Sub(r.StartedAt))
			} else {
				row.Uptime = "—"
			}
			if r.Execution != nil {
				row.State += "; execution " + r.Execution.Outcome + " (" + r.Execution.Mode + ")"
			}
			if r.Exit != nil {
				row.State += fmt.Sprintf("; exited %d", r.Exit.Code)
				if r.Exit.OOMKilled {
					row.State += " (OOM)"
				}
			}
			rows = append(rows, row)
		}
	}
	return rows
}

// mcpServerType returns the transport label shown in the rollup view.
func mcpServerType(srv mcpServerAPI) string {
	switch {
	case srv.External:
		return "external"
	case srv.OpenAPI:
		return "openapi"
	case srv.A2A:
		return "a2a"
	case srv.LocalProcess:
		return "local-process"
	case srv.SSH:
		return "ssh"
	case srv.Transport != "":
		return srv.Transport
	default:
		return "container"
	}
}

// replicaHandle returns a short handle for the replica row's PID/container
// column. Prefers PID for local-process replicas, a truncated container id
// otherwise, or "—" when neither is known.
func replicaHandle(r mcpReplicaAPI) string {
	if r.PID > 0 {
		return fmt.Sprintf("%d", r.PID)
	}
	if r.ContainerID != "" {
		if len(r.ContainerID) > 12 {
			return r.ContainerID[:12]
		}
		return r.ContainerID
	}
	return "—"
}

// formatDegradedState composes the "degraded" annotation including next-retry
// info for the first restarting replica, matching the UX spec.
func formatDegradedState(r *mcpReplicaAPI, now time.Time) string {
	if r == nil {
		return "degraded"
	}
	if r.NextRetryAt != nil && !r.NextRetryAt.IsZero() {
		d := r.NextRetryAt.Sub(now)
		if d > 0 {
			return fmt.Sprintf("degraded (replica-%d restarting, next in %s)", r.ReplicaID, formatRetry(d))
		}
	}
	return fmt.Sprintf("degraded (replica-%d restarting)", r.ReplicaID)
}

// formatRetry formats a retry delay compactly ("4s" / "1m20s").
func formatRetry(d time.Duration) string {
	d = d.Round(time.Second)
	if d < time.Minute {
		return fmt.Sprintf("%ds", int(d.Seconds()))
	}
	return d.String()
}

// formatUptime formats a duration as human-readable uptime ("12m", "3h", "2d").
func formatUptime(d time.Duration) string {
	switch {
	case d < time.Minute:
		return fmt.Sprintf("%ds", int(d.Seconds()))
	case d < time.Hour:
		return fmt.Sprintf("%dm", int(d.Minutes()))
	case d < 24*time.Hour:
		return fmt.Sprintf("%dh", int(d.Hours()))
	default:
		return fmt.Sprintf("%dd", int(d.Hours()/24))
	}
}

// warnDaemonHomeMismatch probes the default gateway port when none of our
// state files claims it, and warns when a daemon there reports a different
// resolved home. With two homes there are two state directories, so the
// other daemon is invisible to state.List(); without this probe the user
// sees a confusing empty status while a gateway is plainly running.
func warnDaemonHomeMismatch(printer *output.Printer, resolvedHome string, states []state.DaemonState) {
	const defaultPort = 8180
	for _, s := range states {
		if s.Port == defaultPort {
			return // that port is ours; nothing to disambiguate
		}
	}
	api := newDaemonAPI(defaultPort, 1*time.Second)
	resp, err := api.Get(api.URL("/api/status"))
	if err != nil {
		return
	}
	defer resp.Body.Close()
	if err := api.describeUnauthorized(resp); err != nil {
		printer.Warn(err.Error())
		return
	}
	var st struct {
		Home string `json:"home"`
	}
	if json.NewDecoder(resp.Body).Decode(&st) != nil || st.Home == "" {
		return
	}
	if st.Home != resolvedHome {
		printer.Warn("a gridctl daemon on the default port uses a different home",
			"daemon_home", st.Home, "this_home", resolvedHome,
			"hint", "set "+state.HomeEnv+"="+st.Home+" (or unset it) to address that daemon")
	}
}

// gatewayStatusResult is the subset of GET /api/status that status and
// doctor read. MCPServers and Resources are lengths only. Type flags are
// not decoded: a needs-auth server must not be classified from them.
type gatewayStatusResult struct {
	CodeMode      string
	ToolDiscovery string
	Features      map[string]bool
	Extensions    []string
	Override      string
	AuthWarn      string
	Reached       bool
	MCPServers    int
	Resources     int
}

// queryGatewayStatus queries a running gateway's API for code mode status
// ("on" if active, empty otherwise), the enabled experimental flag map
// (nil when nothing is enabled), and workload counts for the stackless rule.
func queryGatewayStatus(port int) gatewayStatusResult {
	api := newDaemonAPI(port, 2*time.Second)
	resp, err := api.Get(api.URL("/api/status"))
	if err != nil {
		return gatewayStatusResult{}
	}
	defer resp.Body.Close()
	if authErr := api.describeUnauthorized(resp); authErr != nil {
		return gatewayStatusResult{AuthWarn: authErr.Error()}
	}

	var status struct {
		CodeMode      string            `json:"code_mode"`
		ToolDiscovery string            `json:"tool_discovery"`
		Features      map[string]bool   `json:"features"`
		Extensions    []string          `json:"extensions"`
		Override      string            `json:"override"`
		MCPServers    []json.RawMessage `json:"mcp-servers"`
		Resources     []json.RawMessage `json:"resources"`
	}
	if json.NewDecoder(resp.Body).Decode(&status) != nil {
		return gatewayStatusResult{}
	}
	return gatewayStatusResult{
		CodeMode:      status.CodeMode,
		ToolDiscovery: status.ToolDiscovery,
		Features:      status.Features,
		Extensions:    status.Extensions,
		Override:      status.Override,
		Reached:       true,
		MCPServers:    len(status.MCPServers),
		Resources:     len(status.Resources),
	}
}

// unreadableStateStacks is the stacks value when state files could not be
// listed. An empty classification is not evidence that no runtime is needed.
const unreadableStateStacks = "unknown (state files unreadable)"

// warnContainerRuntime prints the one-line runtime warning when a stack in
// scope needs a runtime or could not be classified. The client error stays
// at debug: it is multi-line and names sockets that do not belong in the
// warning.
func warnContainerRuntime(printer *output.Printer, needed, unknown []string, cause error) {
	if cause != nil {
		slog.Debug("container runtime unavailable", "error", cause)
	}
	if len(needed) == 0 && len(unknown) == 0 {
		return
	}
	names := make([]string, 0, len(needed)+len(unknown))
	names = append(names, needed...)
	names = append(names, unknown...)
	printer.Warn("container runtime unavailable; container status not shown",
		"stacks", strings.Join(names, ", "),
		"hint", "run 'gridctl doctor' for details")
}

// loadPinLabels loads pin status for all provided stacks and returns a map
// from server name to display label. Errors are logged and silently ignored
// so pin status is always best-effort and never blocks the status command.
func loadPinLabels(states []state.DaemonState) map[string]string {
	labels := make(map[string]string)
	for _, s := range states {
		ps := pins.New(s.StackName)
		if err := ps.Load(); err != nil {
			slog.Debug("status: could not load pins", "stack", s.StackName, "error", err)
			continue
		}
		for name, sp := range ps.GetAll() {
			labels[name] = pinStatusLabel(sp.Status)
		}
	}
	return labels
}

// formatDuration formats a duration in human-readable form
func formatDuration(d time.Duration) string {
	if d < time.Minute {
		return fmt.Sprintf("%d seconds ago", int(d.Seconds()))
	}
	if d < time.Hour {
		return fmt.Sprintf("%d minutes ago", int(d.Minutes()))
	}
	if d < 24*time.Hour {
		return fmt.Sprintf("%d hours ago", int(d.Hours()))
	}
	return fmt.Sprintf("%d days ago", int(d.Hours()/24))
}
