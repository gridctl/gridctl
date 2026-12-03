package config

import (
	"fmt"
	"reflect"
	"slices"
	"strings"
)

// DiffAction describes what changed.
type DiffAction string

const (
	DiffAdd    DiffAction = "add"
	DiffRemove DiffAction = "remove"
	DiffChange DiffAction = "change"
)

// DiffItem represents a single change in the plan.
type DiffItem struct {
	Action  DiffAction `json:"action"`
	Kind    string     `json:"kind"` // "mcp-server", "resource", "gateway", "network"
	Name    string     `json:"name"`
	Details []string   `json:"details,omitempty"` // human-readable change descriptions
	// Override is true when a changed detail comes from an override file.
	Override bool `json:"override,omitempty"`
}

// BuildAction describes the resolved image work associated with a source
// server. CLI and API planners may populate these after resolving external
// source identity; ComputePlan itself remains a pure config comparison.
type BuildAction struct {
	Server              string        `json:"server"`
	SourceType          string        `json:"sourceType"`
	DeclaredIdentity    BuildIdentity `json:"declaredIdentity"`
	ResolvedIdentity    BuildIdentity `json:"resolvedIdentity,omitempty"`
	ImageTag            string        `json:"imageTag"`
	Cached              bool          `json:"cached"`
	CacheState          string        `json:"cacheState"`
	Error               string        `json:"error,omitempty"`
	MutableRef          bool          `json:"mutableRef,omitempty"`
	GeneratedDockerfile string        `json:"generatedDockerfile,omitempty"`
}

// BuildIdentity is the non-secret source identity exposed by stack plans.
type BuildIdentity struct {
	Type           string `json:"type"`
	URL            string `json:"url,omitempty"`
	Ref            string `json:"ref,omitempty"`
	Path           string `json:"path,omitempty"`
	ProjectPath    string `json:"projectPath,omitempty"`
	Dockerfile     string `json:"dockerfile,omitempty"`
	Commit         string `json:"commit,omitempty"`
	Package        string `json:"package,omitempty"`
	Version        string `json:"version,omitempty"`
	Artifact       string `json:"artifact,omitempty"`
	ArtifactSHA256 string `json:"artifactSha256,omitempty"`
}

// PlanDiff is the complete diff between two stack specs.
type PlanDiff struct {
	HasChanges          bool                    `json:"hasChanges"`
	Items               []DiffItem              `json:"items"`
	Summary             string                  `json:"summary"`
	VariableDiagnostics []DeclarationDiagnostic `json:"variableDiagnostics,omitempty"`
	Builds              []BuildAction           `json:"builds,omitempty"`
	// Override is the override file merged into the proposed stack.
	Override string `json:"override,omitempty"`
}

// ComputePlan compares a new spec against the currently running spec and returns a structured diff.
func ComputePlan(proposed, current *Stack) *PlanDiff {
	diff := &PlanDiff{}

	if proposed == nil {
		proposed = &Stack{}
	}
	if current == nil {
		current = &Stack{}
	}

	// Compare MCP servers
	diffNamedItems(diff, "mcp-server", mcpServerMap(proposed), mcpServerMap(current), compareMCPServers)

	// Compare resources
	diffNamedItems(diff, "resource", resourceMap(proposed), resourceMap(current), compareResources)

	// Compare gateway config
	diffGateway(diff, proposed.Gateway, current.Gateway)

	// Compare network config
	diffNetworks(diff, proposed, current)

	diff.HasChanges = len(diff.Items) > 0
	diff.Summary = buildSummary(diff.Items)
	AnnotatePlanOverride(diff, proposed)

	return diff
}

// diffNamedItems compares two maps of named items and produces diff items.
func diffNamedItems[T any](diff *PlanDiff, kind string, proposed, current map[string]T, compare func(a, b T) []string) {
	// Find added items
	for name := range proposed {
		if _, exists := current[name]; !exists {
			diff.Items = append(diff.Items, DiffItem{
				Action: DiffAdd,
				Kind:   kind,
				Name:   name,
			})
		}
	}

	// Find removed items
	for name := range current {
		if _, exists := proposed[name]; !exists {
			diff.Items = append(diff.Items, DiffItem{
				Action: DiffRemove,
				Kind:   kind,
				Name:   name,
			})
		}
	}

	// Find changed items
	for name, p := range proposed {
		if c, exists := current[name]; exists {
			if details := compare(p, c); len(details) > 0 {
				diff.Items = append(diff.Items, DiffItem{
					Action:  DiffChange,
					Kind:    kind,
					Name:    name,
					Details: details,
				})
			}
		}
	}
}

// Map builders

func mcpServerMap(s *Stack) map[string]MCPServer {
	m := make(map[string]MCPServer, len(s.MCPServers))
	for _, srv := range s.MCPServers {
		m[srv.Name] = srv
	}
	return m
}

func resourceMap(s *Stack) map[string]Resource {
	m := make(map[string]Resource, len(s.Resources))
	for _, r := range s.Resources {
		m[r.Name] = r
	}
	return m
}

// Comparison functions

func compareMCPServers(a, b MCPServer) []string {
	if MCPServerEqual(a, b) {
		return nil
	}
	var details []string
	if a.IsEnabled() != b.IsEnabled() {
		details = append(details, fmt.Sprintf("enabled: %t → %t", b.IsEnabled(), a.IsEnabled()))
	}
	if !ExecutionEqual(a, b) {
		details = append(details, "execution changed: recreate; review resolved restrictions and relaxations")
	}
	if a.Image != b.Image {
		details = append(details, fmt.Sprintf("image: %s → %s", b.Image, a.Image))
	}
	if a.URL != b.URL {
		details = append(details, fmt.Sprintf("url: %s → %s", b.URL, a.URL))
	}
	if a.Port != b.Port {
		details = append(details, fmt.Sprintf("port: %d → %d", b.Port, a.Port))
	}
	if a.Transport != b.Transport {
		details = append(details, fmt.Sprintf("transport: %s → %s", b.Transport, a.Transport))
	}
	if a.Network != b.Network {
		details = append(details, fmt.Sprintf("network: %s → %s", b.Network, a.Network))
	}
	if a.OutputFormat != b.OutputFormat {
		details = append(details, fmt.Sprintf("output_format: %s → %s", b.OutputFormat, a.OutputFormat))
	}
	if envChanged, secretChanged := classifyEnvChange(a.Env, b.Env); envChanged || secretChanged {
		if secretChanged {
			details = append(details, "secret changed")
		}
		if envChanged {
			details = append(details, "env changed")
		}
	}
	if !envEqual(a.Headers, b.Headers) {
		details = append(details, "headers changed")
	}
	if !stringSliceEqual(a.Volumes, b.Volumes) {
		details = append(details, "volumes changed")
	}
	if !configFilesEqual(a.Configs, b.Configs) {
		details = append(details, "configs changed")
	}
	if !SourceEqual(a.Source, b.Source) {
		details = append(details, "source changed")
	}
	if compareSSH(a.SSH, b.SSH) {
		details = append(details, "ssh config changed")
	}
	if len(details) == 0 {
		details = append(details, "configuration changed")
	}
	return details
}

func compareResources(a, b Resource) []string {
	var details []string
	if a.IsEnabled() != b.IsEnabled() {
		details = append(details, fmt.Sprintf("enabled: %t → %t", b.IsEnabled(), a.IsEnabled()))
	}
	if a.Image != b.Image {
		details = append(details, fmt.Sprintf("image: %s → %s", b.Image, a.Image))
	}
	if a.Network != b.Network {
		details = append(details, fmt.Sprintf("network: %s → %s", b.Network, a.Network))
	}
	if envChanged, secretChanged := classifyEnvChange(a.Env, b.Env); envChanged || secretChanged {
		if secretChanged {
			details = append(details, "secret changed")
		}
		if envChanged {
			details = append(details, "env changed")
		}
	}
	if !stringSliceEqual(a.Ports, b.Ports) {
		details = append(details, "ports changed")
	}
	if !stringSliceEqual(a.Volumes, b.Volumes) {
		details = append(details, "volumes changed")
	}
	return details
}

func diffGateway(diff *PlanDiff, proposed, current *GatewayConfig) {
	if proposed == nil && current == nil {
		return
	}
	cur, prop := current, proposed
	if cur == nil {
		cur = &GatewayConfig{}
	}
	if prop == nil {
		prop = &GatewayConfig{}
	}
	details := gatewayFieldDetails(cur, prop)
	if toolDiscoveryMode(proposed) != toolDiscoveryMode(current) {
		details = append(details, fmt.Sprintf("tool_discovery.mode: %s → %s", toolDiscoveryMode(current), toolDiscoveryMode(proposed)))
	}
	if !slices.Equal(toolDiscoveryPins(proposed), toolDiscoveryPins(current)) {
		details = append(details, "tool_discovery.always_expose changed")
	}
	switch {
	case proposed == nil:
		diff.Items = append(diff.Items, DiffItem{Action: DiffRemove, Kind: "gateway", Name: "gateway", Details: details})
	case current == nil:
		diff.Items = append(diff.Items, DiffItem{Action: DiffAdd, Kind: "gateway", Name: "gateway", Details: details})
	case len(details) > 0:
		diff.Items = append(diff.Items, DiffItem{Action: DiffChange, Kind: "gateway", Name: "gateway", Details: details})
	}
}

func gatewayFieldDetails(current, proposed *GatewayConfig) []string {
	var details []string
	if gatewayOutput(current) != gatewayOutput(proposed) {
		details = append(details, fmt.Sprintf("output_format: %s → %s", gatewayOutput(current), gatewayOutput(proposed)))
	}
	if current.MaxToolResultBytes != proposed.MaxToolResultBytes {
		details = append(details, "maxToolResultBytes changed")
	}
	if gatewayPinAction(current) != gatewayPinAction(proposed) {
		details = append(details, fmt.Sprintf("security.schema_pinning.action: %s → %s", gatewayPinAction(current), gatewayPinAction(proposed)))
	}
	if gatewayPinScan(current) != gatewayPinScan(proposed) {
		details = append(details, fmt.Sprintf("security.schema_pinning.scan: %t → %t", gatewayPinScan(current), gatewayPinScan(proposed)))
	}
	if !slices.Equal(gatewayPinIgnore(current), gatewayPinIgnore(proposed)) {
		details = append(details, "security.schema_pinning.scan_ignore changed")
	}
	if gatewayCodeMode(current) != gatewayCodeMode(proposed) {
		details = append(details, fmt.Sprintf("code_mode: %s → %s", gatewayCodeMode(current), gatewayCodeMode(proposed)))
		details = append(details, "restart required: gateway.code_mode")
	}
	if current.CodeModeTimeout != proposed.CodeModeTimeout {
		details = append(details, "code_mode_timeout changed")
		details = append(details, "restart required: gateway.code_mode_timeout")
	}
	if current.Name != proposed.Name {
		details = append(details, "name changed")
		details = append(details, "restart required: gateway.name")
	}
	if current.Description != proposed.Description {
		details = append(details, "description changed")
		details = append(details, "restart required: gateway.description")
	}
	if current.PublicURL != proposed.PublicURL {
		details = append(details, "public_url changed")
		details = append(details, "restart required: gateway.public_url")
	}
	if !gatewayTracingEqual(current.Tracing, proposed.Tracing) {
		details = append(details, "tracing changed")
		details = append(details, "restart required: gateway.tracing")
	}
	if !gatewayMetricsEqual(current.Metrics, proposed.Metrics) {
		details = append(details, "metrics changed")
		details = append(details, "restart required: gateway.metrics")
	}
	if gatewayTokenizer(current) != gatewayTokenizer(proposed) {
		details = append(details, "tokenizer changed")
		details = append(details, "restart required: gateway.tokenizer")
	}
	if current.TokenizerAPIKey != proposed.TokenizerAPIKey {
		details = append(details, "tokenizer_api_key changed")
		details = append(details, "restart required: gateway.tokenizer_api_key")
	}
	if gatewayPinEnabled(current) != gatewayPinEnabled(proposed) {
		details = append(details, "security.schema_pinning.enabled changed")
		details = append(details, "restart required: gateway.security.schema_pinning.enabled")
	}
	return details
}

func gatewayOutput(g *GatewayConfig) string {
	if g == nil || g.OutputFormat == "" {
		return "json"
	}
	return g.OutputFormat
}

func gatewayCodeMode(g *GatewayConfig) string {
	if g == nil || g.CodeMode == "" {
		return "off"
	}
	return g.CodeMode
}

func gatewayTokenizer(g *GatewayConfig) string {
	if g == nil || g.Tokenizer == "" {
		return "embedded"
	}
	return g.Tokenizer
}

func gatewayPin(g *GatewayConfig) *SchemaPinningConfig {
	if g == nil || g.Security == nil {
		return nil
	}
	return g.Security.SchemaPinning
}

func gatewayPinAction(g *GatewayConfig) string {
	sp := gatewayPin(g)
	if sp == nil || sp.Action == "" {
		return "warn"
	}
	return sp.Action
}

func gatewayPinScan(g *GatewayConfig) bool {
	sp := gatewayPin(g)
	if sp == nil || sp.Scan == nil {
		return true
	}
	return *sp.Scan
}

func gatewayPinEnabled(g *GatewayConfig) bool {
	sp := gatewayPin(g)
	if sp == nil || sp.Enabled == nil {
		return true
	}
	return *sp.Enabled
}

func gatewayPinIgnore(g *GatewayConfig) []string {
	sp := gatewayPin(g)
	if sp == nil || len(sp.ScanIgnore) == 0 {
		return nil
	}
	out := append([]string(nil), sp.ScanIgnore...)
	slices.Sort(out)
	return out
}

func gatewayTracingEqual(a, b *TracingConfig) bool {
	return reflect.DeepEqual(normalizePlanTracing(a), normalizePlanTracing(b))
}

func normalizePlanTracing(in *TracingConfig) TracingConfig {
	if in == nil {
		return TracingConfig{Enabled: planBool(true)}
	}
	out := *in
	if out.Enabled == nil {
		out.Enabled = planBool(true)
	} else {
		out.Enabled = planBool(*out.Enabled)
	}
	if len(out.Headers) == 0 {
		out.Headers = nil
	}
	return out
}

func gatewayMetricsEqual(a, b *MetricsConfig) bool {
	return reflect.DeepEqual(normalizePlanMetrics(a), normalizePlanMetrics(b))
}

func normalizePlanMetrics(in *MetricsConfig) MetricsConfig {
	if in == nil || in.OTLP == nil {
		return MetricsConfig{}
	}
	otlp := *in.OTLP
	if len(otlp.Headers) == 0 {
		otlp.Headers = nil
	}
	return MetricsConfig{OTLP: &otlp}
}

func planBool(v bool) *bool {
	return &v
}

func toolDiscoveryMode(g *GatewayConfig) string {
	if g == nil || g.ToolDiscovery == nil || g.ToolDiscovery.Mode == "" || g.ToolDiscovery.Mode == "full" {
		return "full"
	}
	return g.ToolDiscovery.Mode
}

func toolDiscoveryPins(g *GatewayConfig) []string {
	if g == nil || g.ToolDiscovery == nil {
		return nil
	}
	return g.ToolDiscovery.AlwaysExpose
}

func diffNetworks(diff *PlanDiff, proposed, current *Stack) {
	// Simple mode comparison
	if len(proposed.Networks) == 0 && len(current.Networks) == 0 {
		if proposed.Network.Name != current.Network.Name || proposed.Network.Driver != current.Network.Driver {
			diff.Items = append(diff.Items, DiffItem{
				Action:  DiffChange,
				Kind:    "network",
				Name:    proposed.Network.Name,
				Details: []string{fmt.Sprintf("driver: %s → %s", current.Network.Driver, proposed.Network.Driver)},
			})
		}
		return
	}

	// Advanced mode comparison
	pNets := make(map[string]Network, len(proposed.Networks))
	for _, n := range proposed.Networks {
		pNets[n.Name] = n
	}
	cNets := make(map[string]Network, len(current.Networks))
	for _, n := range current.Networks {
		cNets[n.Name] = n
	}

	for name, pNet := range pNets {
		cNet, exists := cNets[name]
		if !exists {
			diff.Items = append(diff.Items, DiffItem{Action: DiffAdd, Kind: "network", Name: name})
		} else if pNet.Driver != cNet.Driver {
			diff.Items = append(diff.Items, DiffItem{
				Action:  DiffChange,
				Kind:    "network",
				Name:    name,
				Details: []string{fmt.Sprintf("driver: %s → %s", cNet.Driver, pNet.Driver)},
			})
		}
	}
	for name := range cNets {
		if _, exists := pNets[name]; !exists {
			diff.Items = append(diff.Items, DiffItem{Action: DiffRemove, Kind: "network", Name: name})
		}
	}
}

// Helper comparison functions

// classifyEnvChange reports whether differing env entries are ordinary
// values, secret references, or both. Values are never included in the
// detail strings the caller prints.
func classifyEnvChange(a, b map[string]string) (envChanged, secretChanged bool) {
	keys := make(map[string]struct{}, len(a)+len(b))
	for k := range a {
		keys[k] = struct{}{}
	}
	for k := range b {
		keys[k] = struct{}{}
	}
	for k := range keys {
		if a[k] == b[k] {
			continue
		}
		if containsSecretRef(a[k]) || containsSecretRef(b[k]) {
			secretChanged = true
		} else {
			envChanged = true
		}
	}
	return envChanged, secretChanged
}

func envEqual(a, b map[string]string) bool {
	if len(a) != len(b) {
		return false
	}
	for k, v := range a {
		if b[k] != v {
			return false
		}
	}
	return true
}

func stringSliceEqual(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

func compareSSH(a, b *SSHConfig) bool {
	if a == nil && b == nil {
		return false
	}
	if a == nil || b == nil {
		return true
	}
	return a.Host != b.Host || a.User != b.User || a.Port != b.Port || a.IdentityFile != b.IdentityFile
}

func buildSummary(items []DiffItem) string {
	if len(items) == 0 {
		return "No changes detected."
	}

	adds, removes, changes := 0, 0, 0
	for _, item := range items {
		switch item.Action {
		case DiffAdd:
			adds++
		case DiffRemove:
			removes++
		case DiffChange:
			changes++
		}
	}

	var parts []string
	if adds > 0 {
		parts = append(parts, fmt.Sprintf("%d to add", adds))
	}
	if changes > 0 {
		parts = append(parts, fmt.Sprintf("%d to change", changes))
	}
	if removes > 0 {
		parts = append(parts, fmt.Sprintf("%d to remove", removes))
	}
	return strings.Join(parts, ", ")
}
