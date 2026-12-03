package reload

import (
	"context"
	"os"
	"strings"
	"testing"

	"github.com/gridctl/gridctl/pkg/config"
	"github.com/gridctl/gridctl/pkg/mcp"
)

func TestGatewaySettingsChanged_LiveFields(t *testing.T) {
	base := &config.Stack{Name: "demo"}
	tests := []struct {
		name string
		next *config.Stack
	}{
		{name: "output format", next: stackWithGateway(config.GatewayConfig{OutputFormat: "toon"})},
		{name: "result size", next: stackWithGateway(config.GatewayConfig{MaxToolResultBytes: 1024})},
		{name: "pin action", next: stackWithGateway(config.GatewayConfig{Security: pinSecurity("block", nil, nil)})},
		{name: "pin scan", next: stackWithGateway(config.GatewayConfig{Security: pinSecurity("", boolPtr(false), nil)})},
		{name: "pin ignore", next: stackWithGateway(config.GatewayConfig{Security: pinSecurity("", nil, []string{"P004"})})},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			diff := ComputeDiff(base, tt.next)
			if !diff.GatewaySettingsChanged || diff.IsEmpty() {
				t.Fatalf("live field was not a change: %+v", diff)
			}
		})
	}
	if ComputeDiff(base, stackWithGateway(config.GatewayConfig{OutputFormat: "json"})).GatewaySettingsChanged {
		t.Fatal("explicit json default was a change")
	}
	if ComputeDiff(base, stackWithGateway(config.GatewayConfig{Security: pinSecurity("warn", boolPtr(true), nil)})).GatewaySettingsChanged {
		t.Fatal("explicit pin defaults were a change")
	}
}

func TestReload_LiveGatewayFieldApplies(t *testing.T) {
	tests := []struct {
		name string
		yaml string
		want func(*config.Stack) bool
	}{
		{name: "output format", yaml: "  output_format: toon\n", want: func(s *config.Stack) bool {
			return s.Gateway != nil && s.Gateway.OutputFormat == "toon"
		}},
		{name: "result size", yaml: "  maxToolResultBytes: 2048\n", want: func(s *config.Stack) bool {
			return s.Gateway != nil && s.Gateway.MaxToolResultBytes == 2048
		}},
		{name: "pin action", yaml: "  security:\n    schema_pinning:\n      action: block\n", want: func(s *config.Stack) bool {
			return s.Gateway != nil && s.Gateway.Security != nil && s.Gateway.Security.SchemaPinning != nil && s.Gateway.Security.SchemaPinning.Action == "block"
		}},
		{name: "pin scan", yaml: "  security:\n    schema_pinning:\n      scan: false\n", want: func(s *config.Stack) bool {
			sp := s.Gateway.Security.SchemaPinning
			return sp != nil && sp.Scan != nil && !*sp.Scan
		}},
		{name: "pin ignore", yaml: "  security:\n    schema_pinning:\n      scan_ignore: [P004]\n", want: func(s *config.Stack) bool {
			sp := s.Gateway.Security.SchemaPinning
			return sp != nil && len(sp.ScanIgnore) == 1 && sp.ScanIgnore[0] == "P004"
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			path, h, before := newNoSecretHandler(t, noSecretBody("echo"))
			hooked := false
			h.SetOnConfigApplied(func(*config.Stack) { hooked = true })
			body := noSecretBody("echo") + "gateway:\n" + tt.yaml
			if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
				t.Fatal(err)
			}
			result, err := h.Reload(context.Background())
			if err != nil {
				t.Fatal(err)
			}
			if !result.Success || result.Code != "" || result.Message == "no changes detected" {
				t.Fatalf("result = %#v", result)
			}
			if !hooked {
				t.Fatal("onConfigApplied did not fire")
			}
			got := h.CurrentConfig()
			if got == before || !tt.want(got) {
				t.Fatalf("current = %#v", got.Gateway)
			}
		})
	}
}

func TestReload_RestartOnlyGatewayFields(t *testing.T) {
	tests := []struct {
		name  string
		yaml  string
		field string
	}{
		{name: "code mode", yaml: "  code_mode: on\n", field: "gateway.code_mode"},
		{name: "code mode timeout", yaml: "  code_mode_timeout: 5\n", field: "gateway.code_mode_timeout"},
		{name: "name", yaml: "  name: other\n", field: "gateway.name"},
		{name: "description", yaml: "  description: hello\n", field: "gateway.description"},
		{name: "public url", yaml: "  public_url: https://example.com\n", field: "gateway.public_url"},
		{name: "tracing", yaml: "  tracing:\n    enabled: false\n", field: "gateway.tracing"},
		{name: "metrics", yaml: "  metrics:\n    otlp:\n      endpoint: http://127.0.0.1:4318\n", field: "gateway.metrics"},
		{name: "tokenizer", yaml: "  tokenizer: api\n", field: "gateway.tokenizer"},
		{name: "tokenizer key", yaml: "  tokenizer_api_key: secret-value\n", field: "gateway.tokenizer_api_key"},
		{name: "pin enabled", yaml: "  security:\n    schema_pinning:\n      enabled: false\n", field: "gateway.security.schema_pinning.enabled"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			path, h, before := newNoSecretHandler(t, noSecretBody("echo"))
			hooked := false
			h.SetOnConfigApplied(func(*config.Stack) { hooked = true })
			h.SetRegisterServerFunc(func(context.Context, config.MCPServer, []ReplicaRuntime, string) error {
				t.Fatal("restart refusal registered a server")
				return nil
			})
			body := "version: \"1\"\nname: demo\ngateway:\n" + tt.yaml + "mcp-servers:\n  - name: echo\n    command: [\"true\"]\n  - name: extra\n    command: [\"true\"]\n"
			if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
				t.Fatal(err)
			}
			result, err := h.Reload(context.Background())
			if err != nil {
				t.Fatal(err)
			}
			if result.Success || result.Code != "restart_required" || !containsString(result.ChangedFields, tt.field) {
				t.Fatalf("result = %#v", result)
			}
			if !strings.Contains(result.Message, "read at startup") || strings.Contains(result.Message, "startup security") {
				t.Fatalf("message = %q", result.Message)
			}
			if hooked {
				t.Fatal("hook ran on a refused reload")
			}
			if h.CurrentConfig() != before {
				t.Fatal("refused reload replaced CurrentConfig")
			}
		})
	}
}

func TestReload_LiveGatewaySettingsHook(t *testing.T) {
	path, h, _ := newNoSecretHandler(t, noSecretBody("echo"))
	var calls int
	var toBlock bool
	h.SetOnLiveGatewaySettings(func(_ *config.Stack, block bool) {
		calls++
		toBlock = block
	})

	if err := os.WriteFile(path, []byte(noSecretBody("echo", "extra")), 0o644); err != nil {
		t.Fatal(err)
	}
	result, err := h.Reload(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if !result.Success || calls != 0 {
		t.Fatalf("server edit applied live settings: calls=%d result=%#v", calls, result)
	}

	if err := os.WriteFile(path, []byte(noSecretBody("echo", "extra")+"gateway:\n  output_format: toon\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := h.Reload(context.Background()); err != nil {
		t.Fatal(err)
	}
	if calls != 1 || toBlock {
		t.Fatalf("format change: calls=%d toBlock=%v", calls, toBlock)
	}

	if err := os.WriteFile(path, []byte(noSecretBody("echo", "extra")+"gateway:\n  output_format: toon\n  security:\n    schema_pinning:\n      action: block\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := h.Reload(context.Background()); err != nil {
		t.Fatal(err)
	}
	if calls != 2 || !toBlock {
		t.Fatalf("transition into block: calls=%d toBlock=%v", calls, toBlock)
	}

	if err := os.WriteFile(path, []byte(noSecretBody("echo", "extra")+"gateway:\n  output_format: csv\n  security:\n    schema_pinning:\n      action: block\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := h.Reload(context.Background()); err != nil {
		t.Fatal(err)
	}
	if calls != 3 || toBlock {
		t.Fatalf("already block: calls=%d toBlock=%v", calls, toBlock)
	}

	if err := os.WriteFile(path, []byte(noSecretBody("echo", "extra")+"gateway:\n  output_format: csv\n  security:\n    schema_pinning:\n      action: warn\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := h.Reload(context.Background()); err != nil {
		t.Fatal(err)
	}
	if calls != 4 || toBlock {
		t.Fatalf("leave block: calls=%d toBlock=%v", calls, toBlock)
	}
}

func TestReload_InitialPassSkipsLiveGatewaySettings(t *testing.T) {
	body := noSecretBody("echo") + "gateway:\n  output_format: toon\n  security:\n    schema_pinning:\n      action: block\n"
	path, _ := writeSecretStack(t, body)
	h := newHandlerForInit(t, path)
	h.SetOnLiveGatewaySettings(func(*config.Stack, bool) {
		t.Fatal("stackless initialize applied live gateway settings")
	})
	result, err := h.Initialize(context.Background(), path)
	if err != nil {
		t.Fatal(err)
	}
	if !result.Success || result.Code == "restart_required" {
		t.Fatalf("result = %#v", result)
	}
}

func TestReload_InitialPassDoesNotRefuseRestartFields(t *testing.T) {
	body := noSecretBody("echo") + "gateway:\n  code_mode: on\n  public_url: https://example.com\n"
	path, loaded := writeSecretStack(t, body)
	h := newHandlerForInit(t, path)
	result, err := h.Initialize(context.Background(), path)
	if err != nil {
		t.Fatal(err)
	}
	if !result.Success || result.Code == "restart_required" {
		t.Fatalf("result = %#v", result)
	}
	if loaded == nil {
		t.Fatal("stack did not load")
	}
}

func TestReload_CodeModeFlagSkipsCodeModeRefusal(t *testing.T) {
	path, h, _ := newNoSecretHandler(t, noSecretBody("echo"))
	h.SetCodeModeFromFlag(true)
	body := noSecretBody("echo") + "gateway:\n  code_mode: on\n"
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	result, err := h.Reload(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if result.Code == "restart_required" || containsString(result.ChangedFields, "gateway.code_mode") {
		t.Fatalf("code mode flag did not suppress the refusal: %#v", result)
	}
}

func stackWithGateway(g config.GatewayConfig) *config.Stack {
	return &config.Stack{Name: "demo", Gateway: &g}
}

func pinSecurity(action string, scan *bool, ignore []string) *config.GatewaySecurityConfig {
	return &config.GatewaySecurityConfig{SchemaPinning: &config.SchemaPinningConfig{Action: action, Scan: scan, ScanIgnore: ignore}}
}

func newHandlerForInit(t *testing.T, path string) *Handler {
	t.Helper()
	return NewHandler(path, nil, mcp.NewGateway(), nil, 0, 0, nil, nil)
}
