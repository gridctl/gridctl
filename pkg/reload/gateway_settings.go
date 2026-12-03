package reload

import (
	"reflect"
	"slices"

	"github.com/gridctl/gridctl/pkg/config"
)

// restartOnlyGatewayFields returns the restart-only gateway fields that
// differ between the previously accepted config and the candidate. Names
// match the plan details (`gateway.<field>`). nil gateway equals an empty
// one. code_mode empty equals off. schema_pinning.enabled omitted equals
// true. ignoreCodeMode drops gateway.code_mode: the daemon was started
// with --code-mode, so that edit has no effect.
func restartOnlyGatewayFields(old, new *config.Stack, ignoreCodeMode bool) []string {
	prev := gatewayEffective(old)
	next := gatewayEffective(new)
	var fields []string
	if !ignoreCodeMode && prev.codeMode != next.codeMode {
		fields = append(fields, "gateway.code_mode")
	}
	if prev.codeModeTimeout != next.codeModeTimeout {
		fields = append(fields, "gateway.code_mode_timeout")
	}
	if prev.name != next.name {
		fields = append(fields, "gateway.name")
	}
	if prev.description != next.description {
		fields = append(fields, "gateway.description")
	}
	if prev.publicURL != next.publicURL {
		fields = append(fields, "gateway.public_url")
	}
	if !reflect.DeepEqual(prev.tracing, next.tracing) {
		fields = append(fields, "gateway.tracing")
	}
	if !reflect.DeepEqual(prev.metrics, next.metrics) {
		fields = append(fields, "gateway.metrics")
	}
	if prev.tokenizer != next.tokenizer {
		fields = append(fields, "gateway.tokenizer")
	}
	if prev.tokenizerAPIKey != next.tokenizerAPIKey {
		fields = append(fields, "gateway.tokenizer_api_key")
	}
	if prev.pinEnabled != next.pinEnabled {
		fields = append(fields, "gateway.security.schema_pinning.enabled")
	}
	return fields
}

// gatewaySettingsChanged reports whether a live gateway setting differs.
// Omitted pin action is warn, omitted scan is on, and an explicit default
// is not a change. output_format empty equals json.
func gatewaySettingsChanged(old, new *config.Stack) bool {
	prev := gatewayEffective(old)
	next := gatewayEffective(new)
	return prev.outputFormat != next.outputFormat ||
		prev.maxResultBytes != next.maxResultBytes ||
		prev.pinAction != next.pinAction ||
		prev.pinScan != next.pinScan ||
		!slices.Equal(prev.pinIgnore, next.pinIgnore)
}

type gatewayValues struct {
	codeMode        string
	codeModeTimeout int
	name            string
	description     string
	publicURL       string
	tracing         config.TracingConfig
	metrics         config.MetricsConfig
	tokenizer       string
	tokenizerAPIKey string
	pinEnabled      bool
	pinAction       string
	pinScan         bool
	pinIgnore       []string
	outputFormat    string
	maxResultBytes  int
}

func gatewayEffective(stack *config.Stack) gatewayValues {
	out := gatewayValues{
		codeMode:     "off",
		tokenizer:    "embedded",
		pinEnabled:   true,
		pinAction:    "warn",
		pinScan:      true,
		outputFormat: "json",
		tracing:      normalizeTracing(nil),
		metrics:      normalizeMetrics(nil),
	}
	if stack == nil || stack.Gateway == nil {
		return out
	}
	g := stack.Gateway
	if g.CodeMode != "" {
		out.codeMode = g.CodeMode
	}
	out.codeModeTimeout = g.CodeModeTimeout
	out.name = g.Name
	out.description = g.Description
	out.publicURL = g.PublicURL
	out.tracing = normalizeTracing(g.Tracing)
	out.metrics = normalizeMetrics(g.Metrics)
	if g.Tokenizer != "" {
		out.tokenizer = g.Tokenizer
	}
	out.tokenizerAPIKey = g.TokenizerAPIKey
	out.maxResultBytes = g.MaxToolResultBytes
	if g.OutputFormat != "" {
		out.outputFormat = g.OutputFormat
	}
	if g.Security == nil || g.Security.SchemaPinning == nil {
		return out
	}
	sp := g.Security.SchemaPinning
	if sp.Enabled != nil {
		out.pinEnabled = *sp.Enabled
	}
	if sp.Action != "" {
		out.pinAction = sp.Action
	}
	if sp.Scan != nil {
		out.pinScan = *sp.Scan
	}
	if len(sp.ScanIgnore) > 0 {
		out.pinIgnore = append([]string(nil), sp.ScanIgnore...)
		slices.Sort(out.pinIgnore)
	}
	return out
}

func normalizeTracing(in *config.TracingConfig) config.TracingConfig {
	if in == nil {
		return config.TracingConfig{Enabled: pinningBool(true)}
	}
	out := *in
	if out.Enabled == nil {
		out.Enabled = pinningBool(true)
	} else {
		out.Enabled = pinningBool(*out.Enabled)
	}
	if len(out.Headers) == 0 {
		out.Headers = nil
	}
	return out
}

func pinningBool(v bool) *bool {
	return &v
}

func normalizeMetrics(in *config.MetricsConfig) config.MetricsConfig {
	if in == nil || in.OTLP == nil {
		return config.MetricsConfig{}
	}
	otlp := *in.OTLP
	if len(otlp.Headers) == 0 {
		otlp.Headers = nil
	}
	return config.MetricsConfig{OTLP: &otlp}
}
