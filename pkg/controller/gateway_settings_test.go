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

func (v settingsDriftVerifier) VerifyOrPin(string, []mcp.Tool, bool) (mcp.SchemaVerification, error) {
	return mcp.SchemaVerification{Drifts: v.drifts}, nil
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
	}}, false)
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
	}}, true)
	if !gw.ServerPinHeld("srv") {
		t.Fatal("block did not hold the drifted server")
	}
	if gw.DefaultOutputFormat() != "" || gw.MaxToolResultBytes() != 0 {
		t.Fatal("unset format and result size were not restored")
	}
}

func TestApplyReloadedGatewaySettings_LeavingBlockPinsHeldAdditions(t *testing.T) {
	gw := mcp.NewGateway()
	client := &settingsClient{name: "srv", tools: []mcp.Tool{{Name: "echo", Description: "echo"}}}
	gw.Router().AddClient(client)
	ps := pins.NewWithPath(t.TempDir(), "demo")
	gw.SetSchemaVerifier(pins.NewGatewayAdapter(ps), "block")
	if err := gw.ReverifyServerPins(t.Context(), "srv"); err != nil {
		t.Fatal(err)
	}
	client.tools = append(client.tools, mcp.Tool{Name: "added", Description: "added"})
	if err := gw.ReverifyServerPins(t.Context(), "srv"); err != nil {
		t.Fatal(err)
	}
	sp, ok := ps.GetServer("srv")
	if !gw.ServerPinHeld("srv") || !ok || sp.Status != pins.StatusDrift || sp.Tools["added"] != nil {
		t.Fatalf("block did not hold the addition: held=%v record=%+v", gw.ServerPinHeld("srv"), sp)
	}

	applyReloadedGatewaySettings(gw, ps, nil, nil, &config.Stack{Gateway: &config.GatewayConfig{
		Security: &config.GatewaySecurityConfig{SchemaPinning: &config.SchemaPinningConfig{Action: "warn"}},
	}}, false)
	if gw.ServerPinHeld("srv") {
		t.Fatal("warn did not release the hold")
	}
	sp, _ = ps.GetServer("srv")
	if sp.Status != pins.StatusPinned || sp.Tools["added"] == nil || sp.ToolCount != 2 {
		t.Fatalf("leaving block did not re-verify: %+v", sp)
	}
}

type countingDriftVerifier struct {
	drifts []mcp.SchemaDrift
	calls  int
}

func (v *countingDriftVerifier) VerifyOrPin(string, []mcp.Tool, bool) (mcp.SchemaVerification, error) {
	v.calls++
	return mcp.SchemaVerification{Drifts: append([]mcp.SchemaDrift(nil), v.drifts...)}, nil
}

func TestApplyReloadedGatewaySettings_KeepsVerifierAndSkipsReverify(t *testing.T) {
	gw := mcp.NewGateway()
	client := &settingsClient{name: "srv", tools: []mcp.Tool{{Name: "echo"}}}
	gw.Router().AddClient(client)
	drift := &countingDriftVerifier{drifts: []mcp.SchemaDrift{{Name: "echo"}}}
	gw.SetSchemaVerifier(drift, "warn")
	before := gw.SchemaVerifier()

	applyReloadedGatewaySettings(gw, nil, nil, nil, &config.Stack{Gateway: &config.GatewayConfig{
		Security: &config.GatewaySecurityConfig{SchemaPinning: &config.SchemaPinningConfig{Action: "block"}},
	}}, false)
	if gw.SchemaVerifier() != before {
		t.Fatal("reload replaced the schema verifier")
	}
	if drift.calls != 0 {
		t.Fatalf("re-verified without a transition into block: %d", drift.calls)
	}
	if gw.ServerPinHeld("srv") {
		t.Fatal("block without re-verify held the server")
	}
	if gw.PinAction() != "block" {
		t.Fatalf("action = %q", gw.PinAction())
	}

	applyReloadedGatewaySettings(gw, nil, nil, nil, &config.Stack{Gateway: &config.GatewayConfig{
		OutputFormat: "toon",
		Security:     &config.GatewaySecurityConfig{SchemaPinning: &config.SchemaPinningConfig{Action: "block"}},
	}}, false)
	if drift.calls != 0 {
		t.Fatalf("already-block reload re-verified: %d", drift.calls)
	}
	if gw.SchemaVerifier() != before {
		t.Fatal("second reload replaced the schema verifier")
	}

	applyReloadedGatewaySettings(gw, nil, nil, nil, &config.Stack{Gateway: &config.GatewayConfig{
		Security: &config.GatewaySecurityConfig{SchemaPinning: &config.SchemaPinningConfig{Action: "block"}},
	}}, true)
	if drift.calls == 0 {
		t.Fatal("transition into block did not re-verify")
	}
	if !gw.ServerPinHeld("srv") {
		t.Fatal("transition into block did not hold the drifted server")
	}
}
