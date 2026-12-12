//go:build integration && !windows

package integration

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/gridctl/gridctl/internal/api"
	"github.com/gridctl/gridctl/pkg/controller"
	"github.com/gridctl/gridctl/pkg/mcp"
	"github.com/gridctl/gridctl/pkg/pins"
	"github.com/gridctl/gridctl/pkg/state"
)

func TestSchemaPinningAutoscale(t *testing.T) {
	home := t.TempDir()
	ctx, cancel := context.WithTimeout(t.Context(), 4*time.Minute)
	defer cancel()
	bin := buildRaceBinary(t, ctx, filepath.Join(repoRoot(t), "cmd/gridctl"), filepath.Join(home, "gridctl"))
	t.Setenv(state.HomeEnv, home)
	desc := filepath.Join(home, "description")
	if err := os.WriteFile(desc, []byte("original echo"), 0o600); err != nil {
		t.Fatal(err)
	}
	g := mcp.NewGateway()
	t.Cleanup(g.Close)
	store := pins.NewWithPath(home, "autoscale")
	g.SetSchemaVerifier(pins.NewGatewayAdapter(store), "block")
	template := newProcessTemplate("echo")
	template.Command = append(template.Command, "-echo-description-file", desc)
	policy := mcp.AutoscalePolicy{Max: 2, IdleToZero: true, TargetInFlight: 2, ScaleDownAfter: time.Second}
	if err := g.RegisterAutoscaler(ctx, template, "", controller.NewProcessSpawner(g, template), policy); err != nil {
		t.Fatal(err)
	}
	s := api.NewServer(g, nil)
	s.SetPinStore(store)
	apiTS := httptest.NewServer(s.Handler())
	t.Cleanup(apiTS.Close)
	port := apiTS.Listener.Addr().(*net.TCPAddr).Port
	if err := state.Save(&state.DaemonState{StackName: "autoscale", PID: os.Getpid(), Port: port, Home: home}); err != nil {
		t.Fatal(err)
	}
	wire := newStreamableTestServer(t, g)
	session := sessionHeader(t, wire)
	waitZero := func(held bool) time.Time {
		t.Helper()
		var spawned time.Time
		if !waitFor(t, 10*time.Second, func() bool {
			var servers []api.MCPServerStatus
			body := httpGet(t, apiTS.URL+"/api/mcp-servers")
			if err := json.Unmarshal([]byte(body), &servers); err != nil {
				t.Fatal(err)
			}
			if len(servers) != 1 || len(servers[0].Replicas) != 0 || servers[0].PinHeld != held {
				return false
			}
			// Removal precedes drain. Wait for Reap to finish as well.
			a := servers[0].Autoscale
			if a == nil || a.Current != 0 || a.LastScaleUpAt == nil || a.LastScaleDownAt == nil {
				return false
			}
			spawned = *a.LastScaleUpAt
			return a.LastScaleDownAt.After(spawned)
		}) {
			t.Fatalf("expected zero replicas with held=%v: %s", held, httpGet(t, apiTS.URL+"/api/mcp-servers"))
		}
		return spawned
	}
	call := mcp.ToolCallParams{Name: "echo__echo", Arguments: map[string]any{"message": "wake"}}
	if res, err := g.HandleToolsCall(ctx, call); err != nil || res.IsError {
		t.Fatalf("first call: %v %v", res, err)
	}
	if sp, ok := store.GetServer("echo"); !ok || sp.Tools["echo"].Description != "original echo" {
		t.Fatalf("first spawn pins: %+v", sp)
	}
	g.StartAutoscaler(ctx, 100*time.Millisecond)
	waitZero(false)
	if err := os.WriteFile(desc, []byte("changed echo"), 0o600); err != nil {
		t.Fatal(err)
	}
	if res, err := g.HandleToolsCall(ctx, call); err != nil || !res.IsError || !strings.Contains(res.Content[0].Text, "blocked pending schema approval") {
		t.Fatalf("respawn: %v %v", res, err)
	}
	if listed := sessionToolsList(t, wire, session); !strings.Contains(listed, `"tools":[]`) {
		t.Fatalf("held list: %s", listed)
	}
	lastSpawn := waitZero(true)
	run := func(args ...string) ([]byte, error) {
		cmd := exec.CommandContext(ctx, bin, args...)
		cmd.Env = []string{"HOME=" + home, "GRIDCTL_HOME=" + home, "PATH=" + os.Getenv("PATH"), "NO_COLOR=1"}
		return cmd.CombinedOutput()
	}
	out, err := run("pins", "diff", "echo", "--format", "json")
	var exit *exec.ExitError
	if !errors.As(err, &exit) || exit.ExitCode() != 1 || !strings.Contains(string(out), "changed echo") || !strings.Contains(string(out), "original echo") {
		t.Fatalf("pins diff: %v %s", err, out)
	}
	if out, err := run("pins", "approve", "echo", "--reason", "reviewed echo"); err != nil {
		t.Fatalf("pins approve: %v %s", err, out)
	}
	if !waitZero(false).Equal(lastSpawn) {
		t.Fatal("pin review started another replica")
	}
	if listed := sessionToolsList(t, wire, session); !strings.Contains(listed, "changed echo") {
		t.Fatalf("approved cache: %s", listed)
	}
}
