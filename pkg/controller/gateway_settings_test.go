package controller

import (
	"context"
	"testing"

	"github.com/gridctl/gridctl/pkg/config"
	"github.com/gridctl/gridctl/pkg/mcp"
	"github.com/gridctl/gridctl/pkg/pins"
	"github.com/gridctl/gridctl/pkg/skillpins"
)

type settingsDriftVerifier struct {
	drifts []mcp.SchemaDrift
}

func (v settingsDriftVerifier) VerifyOrPin(string, []mcp.Tool) ([]mcp.SchemaDrift, error) {
	return v.drifts, nil
}

type settingsClient struct {
	name  string
	tools []mcp.Tool
}

func (c *settingsClient) Name() string                       { return c.name }
func (c *settingsClient) Initialize(context.Context) error   { return nil }
func (c *settingsClient) RefreshTools(context.Context) error { return nil }
func (c *settingsClient) Tools() []mcp.Tool                  { return c.tools }
func (c *settingsClient) IsInitialized() bool                { return true }
func (c *settingsClient) ServerInfo() mcp.ServerInfo {
	return mcp.ServerInfo{Name: c.name, Version: "1"}
}
func (c *settingsClient) CallTool(context.Context, string, map[string]any) (*mcp.ToolCallResult, error) {
	return &mcp.ToolCallResult{}, nil
}

func TestApplyReloadedGatewaySettings_HoldsAndLimits(t *testing.T) {
	gw := mcp.NewGateway()
	client := &settingsClient{name: "srv", tools: []mcp.Tool{{Name: "echo"}}}
	gw.Router().AddClient(client)
	drift := settingsDriftVerifier{drifts: []mcp.SchemaDrift{{Name: "echo"}}}
	gw.SetSchemaVerifier(drift, "block")
	if err := gw.ReverifyServerPins(t.Context(), "srv"); err != nil {
		t.Fatal(err)
	}
	if !gw.ServerPinHeld("srv") {
		t.Fatal("server was not held")
	}

	toolPins := pins.New("demo")
	skillStore := skillpins.New("demo")
	off := false
	applyReloadedGatewaySettings(gw, toolPins, skillStore, nil, &config.Stack{Gateway: &config.GatewayConfig{
		OutputFormat:       "toon",
		MaxToolResultBytes: 2048,
		Security:           &config.GatewaySecurityConfig{SchemaPinning: &config.SchemaPinningConfig{Action: "warn", Scan: &off, ScanIgnore: []string{"P004"}}},
	}})
	if gw.ServerPinHeld("srv") {
		t.Fatal("warn did not release the hold")
	}
	if gw.DefaultOutputFormat() != "toon" || gw.MaxToolResultBytes() != 2048 {
		t.Fatalf("format=%q bytes=%d", gw.DefaultOutputFormat(), gw.MaxToolResultBytes())
	}
	if toolPins.ScanEnabled() {
		t.Fatal("tool pin scan stayed on")
	}
	if got, ignore := skillStore.ScanConfig(); got || len(ignore) != 1 || ignore[0] != "P004" {
		t.Fatalf("skill scan = %v %v", got, ignore)
	}

	applyReloadedGatewaySettings(gw, toolPins, skillStore, nil, &config.Stack{Gateway: &config.GatewayConfig{
		Security: &config.GatewaySecurityConfig{SchemaPinning: &config.SchemaPinningConfig{Action: "block"}},
	}})
	if !gw.ServerPinHeld("srv") {
		t.Fatal("block did not hold the drifted server")
	}
	if gw.DefaultOutputFormat() != "" || gw.MaxToolResultBytes() != 0 {
		t.Fatal("unset format and result size were not restored")
	}
}
