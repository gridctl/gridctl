package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/gridctl/gridctl/pkg/mcp"
	"github.com/gridctl/gridctl/pkg/runtime"
	"github.com/gridctl/gridctl/pkg/state"
)

func TestBuildMCPRollup_HealthyServers(t *testing.T) {
	now := time.Now()
	servers := []mcpServerAPI{
		{
			Name:         "junos",
			LocalProcess: true,
			Replicas: []mcpReplicaAPI{
				{ReplicaID: 0, Healthy: true, State: "healthy", StartedAt: now.Add(-12 * time.Minute)},
				{ReplicaID: 1, Healthy: true, State: "healthy", StartedAt: now.Add(-12 * time.Minute)},
				{ReplicaID: 2, Healthy: true, State: "healthy", StartedAt: now.Add(-12 * time.Minute)},
			},
		},
		{
			Name:     "github",
			External: true,
			// external transport shows a single-replica set in phase 2;
			// rollup should render "—" in the replicas column.
			Replicas: []mcpReplicaAPI{
				{ReplicaID: 0, Healthy: true, State: "healthy", StartedAt: now.Add(-20 * time.Minute)},
			},
		},
	}

	rows := buildMCPRollup(servers)
	if len(rows) != 2 {
		t.Fatalf("expected 2 rows, got %d", len(rows))
	}
	if rows[0].Name != "junos" || rows[0].Replicas != "3/3" || rows[0].State != "healthy" {
		t.Errorf("junos row wrong: %+v", rows[0])
	}
	if rows[0].Type != "local-process" {
		t.Errorf("expected local-process type for junos, got %q", rows[0].Type)
	}
	if rows[1].Name != "github" || rows[1].Replicas != "—" || rows[1].State != "healthy" {
		t.Errorf("github row wrong: %+v", rows[1])
	}
	if rows[1].Type != "external" {
		t.Errorf("expected external type for github, got %q", rows[1].Type)
	}
}

func TestBuildMCPRollup_DegradedWithNextRetry(t *testing.T) {
	now := time.Now()
	next := now.Add(4 * time.Second)
	servers := []mcpServerAPI{
		{
			Name:      "docker",
			Transport: "stdio",
			Replicas: []mcpReplicaAPI{
				{ReplicaID: 0, Healthy: true, State: "healthy"},
				{ReplicaID: 1, Healthy: false, State: "restarting", NextRetryAt: &next, RestartAttempts: 1},
				{ReplicaID: 2, Healthy: true, State: "healthy"},
			},
		},
	}
	rows := buildMCPRollup(servers)
	if len(rows) != 1 {
		t.Fatalf("expected 1 row, got %d", len(rows))
	}
	if rows[0].Replicas != "2/3" {
		t.Errorf("replicas column = %q, want 2/3", rows[0].Replicas)
	}
	if !strings.HasPrefix(rows[0].State, "degraded (replica-1 restarting") {
		t.Errorf("state should start with degraded; got %q", rows[0].State)
	}
	if !strings.Contains(rows[0].State, "next in ") {
		t.Errorf("state should include retry window; got %q", rows[0].State)
	}
}

func TestBuildMCPRollup_AllUnhealthy(t *testing.T) {
	servers := []mcpServerAPI{
		{
			Name: "broken",
			Replicas: []mcpReplicaAPI{
				{ReplicaID: 0, Healthy: false, State: "unhealthy"},
				{ReplicaID: 1, Healthy: false, State: "unhealthy"},
			},
		},
	}
	rows := buildMCPRollup(servers)
	if rows[0].State != "unhealthy" {
		t.Errorf("all-down server should render unhealthy; got %q", rows[0].State)
	}
	if rows[0].Replicas != "0/2" {
		t.Errorf("replicas column = %q, want 0/2", rows[0].Replicas)
	}
}

func TestBuildMCPRollup_RegistrationFailed(t *testing.T) {
	failed := false
	servers := []mcpServerAPI{
		{
			Name:        "broken",
			External:    true,
			Healthy:     &failed,
			HealthError: `unsupported protocol version from server: "1999-01-01"`,
		},
	}

	rows := buildMCPRollup(servers)
	if len(rows) != 1 {
		t.Fatalf("expected 1 row, got %d", len(rows))
	}
	if !strings.HasPrefix(rows[0].State, "failed") {
		t.Errorf("expected failed state, got %q", rows[0].State)
	}
	if !strings.Contains(rows[0].State, "1999-01-01") {
		t.Errorf("expected failure reason in state, got %q", rows[0].State)
	}
}

func TestBuildMCPRollup_NeedsAuthKind(t *testing.T) {
	rows := buildMCPRollup([]mcpServerAPI{{
		Name:       "whimsical",
		External:   true,
		Transport:  "http",
		AuthStatus: "needs_auth",
	}})
	if len(rows) != 1 {
		t.Fatalf("expected 1 row, got %d", len(rows))
	}
	if rows[0].Type != "external" {
		t.Errorf("Type = %q, want external", rows[0].Type)
	}
	wantState := "needs auth (run 'gridctl auth login whimsical')"
	if rows[0].State != wantState {
		t.Errorf("State = %q, want %q", rows[0].State, wantState)
	}

	rows = buildMCPRollup([]mcpServerAPI{{
		Name:       "whimsical",
		External:   true,
		AuthStatus: "needs_auth",
	}})
	if rows[0].Type != "external" {
		t.Errorf("apply-window Type = %q, want external", rows[0].Type)
	}
	if rows[0].State != wantState {
		t.Errorf("apply-window State = %q, want %q", rows[0].State, wantState)
	}
}

func TestBuildMCPRollup_NeedsAuthUnknownKind(t *testing.T) {
	rows := buildMCPRollup([]mcpServerAPI{{
		Name:       "whimsical",
		AuthStatus: "needs_auth",
	}})
	if len(rows) != 1 {
		t.Fatalf("expected 1 row, got %d", len(rows))
	}
	if rows[0].Type != "—" {
		t.Errorf("Type = %q, want dash", rows[0].Type)
	}
	wantState := "needs auth (run 'gridctl auth login whimsical')"
	if rows[0].State != wantState {
		t.Errorf("State = %q, want %q", rows[0].State, wantState)
	}

	// A transport with no kind flag is already labeled. The dash is only
	// for a row that would otherwise fall through to container.
	rows = buildMCPRollup([]mcpServerAPI{{
		Name:       "legacy",
		Transport:  "http",
		AuthStatus: "needs_auth",
	}})
	if rows[0].Type != "http" {
		t.Errorf("typed needs-auth row Type = %q, want http", rows[0].Type)
	}
}

func TestFormatFailedState_TruncatesLongErrors(t *testing.T) {
	long := strings.Repeat("x", 200)
	got := formatFailedState(long)
	if len(got) > 80 {
		t.Errorf("expected truncated state cell, got %d chars", len(got))
	}
	if formatFailedState("") != "failed" {
		t.Errorf("expected bare 'failed' for empty error, got %q", formatFailedState(""))
	}
}

func TestBuildReplicaDetails(t *testing.T) {
	now := time.Now()
	servers := []mcpServerAPI{
		{
			Name: "junos",
			Replicas: []mcpReplicaAPI{
				{ReplicaID: 0, Healthy: true, State: "healthy", StartedAt: now.Add(-12 * time.Minute), PID: 82341, InFlight: 2},
				{ReplicaID: 1, Healthy: true, State: "healthy", StartedAt: now.Add(-12 * time.Minute), PID: 82342, InFlight: 0},
			},
		},
		{
			Name: "db",
			Replicas: []mcpReplicaAPI{
				{ReplicaID: 0, Healthy: true, State: "healthy", ContainerID: "abc123def456789", StartedAt: now.Add(-1 * time.Hour)},
			},
		},
	}
	rows := buildReplicaDetails(servers)
	if len(rows) != 3 {
		t.Fatalf("expected 3 rows, got %d", len(rows))
	}
	if rows[0].Handle != "82341" {
		t.Errorf("expected PID as handle, got %q", rows[0].Handle)
	}
	if rows[0].Uptime != "12m" {
		t.Errorf("uptime = %q, want 12m", rows[0].Uptime)
	}
	if rows[2].Handle != "abc123def456" {
		t.Errorf("container id should be truncated to 12 chars; got %q", rows[2].Handle)
	}
}

func TestBuildReplicaDetails_ExitAnnotation(t *testing.T) {
	servers := []mcpServerAPI{
		{Name: "crash", Replicas: []mcpReplicaAPI{{ReplicaID: 0, State: "restarting", Exit: &mcp.ContainerExit{Code: 3}}}},
		{Name: "oom", Replicas: []mcpReplicaAPI{{ReplicaID: 0, State: "restarting", Exit: &mcp.ContainerExit{Code: 137, OOMKilled: true}}}},
	}
	rows := buildReplicaDetails(servers)
	if rows[0].State != "restarting; exited 3" {
		t.Fatalf("state = %q", rows[0].State)
	}
	if rows[1].State != "restarting; exited 137 (OOM)" {
		t.Fatalf("oom state = %q", rows[1].State)
	}
}

func TestMCPReplicaAPI_JSONPreservesDiagnostics(t *testing.T) {
	payload := []byte(`{"replicaId":0,"state":"restarting","healthy":false,"lastError":"not connected","lastCheck":"2026-10-06T12:00:00Z","exit":{"code":3,"oomKilled":false,"status":"exited"}}`)
	var replica mcpReplicaAPI
	if err := json.Unmarshal(payload, &replica); err != nil {
		t.Fatal(err)
	}
	if replica.LastError != "not connected" || replica.Exit == nil || replica.Exit.Code != 3 || replica.LastCheck == nil {
		t.Fatalf("replica = %#v", replica)
	}
	encoded, err := json.Marshal(replica)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Contains(encoded, []byte(`"lastError"`)) || !bytes.Contains(encoded, []byte(`"exit"`)) {
		t.Fatalf("encoded = %s", encoded)
	}
}

func TestBuildReplicaDetails_UnhealthyShowsDash(t *testing.T) {
	servers := []mcpServerAPI{
		{
			Name: "x",
			Replicas: []mcpReplicaAPI{
				{ReplicaID: 0, Healthy: false, State: "restarting"},
			},
		},
	}
	rows := buildReplicaDetails(servers)
	if rows[0].Uptime != "—" {
		t.Errorf("unhealthy replica uptime = %q, want —", rows[0].Uptime)
	}
}

func TestRunStatus_UnknownRuntime(t *testing.T) {
	orig := runtimeFlag
	runtimeFlag = "unavailable-test-runtime"
	t.Cleanup(func() { runtimeFlag = orig })
	t.Setenv("GRIDCTL_RUNTIME", "docker")

	var runErr error
	stdout, stderr := captureStdStreams(t, func() {
		runErr = runStatus("", false, true, false)
	})
	if !errors.Is(runErr, errRuntimeFlag) {
		t.Fatalf("err = %v, want errRuntimeFlag", runErr)
	}
	if runErr == nil || !strings.Contains(runErr.Error(), "unknown runtime") {
		t.Fatalf("err = %v, want unknown runtime", runErr)
	}
	if stdout != "" || stderr != "" {
		t.Fatalf("flag error printed output stdout=%q stderr=%q", stdout, stderr)
	}
}

func TestRunStatus_NoRuntimeKeepsJSONShape(t *testing.T) {
	t.Setenv(state.HomeEnv, t.TempDir())
	origFn := newCLIRuntimeFn
	newCLIRuntimeFn = func() (*runtime.Orchestrator, error) {
		return nil, errors.New("no container runtime available\n\nSockets checked:\n  - /var/run/docker.sock\n\nrun 'docker context inspect'")
	}
	t.Cleanup(func() { newCLIRuntimeFn = origFn })
	orig := runtimeFlag
	runtimeFlag = ""
	t.Cleanup(func() { runtimeFlag = orig })

	var runErr error
	stdout, stderr := captureStdStreams(t, func() {
		runErr = runStatus("", false, true, false)
	})
	if runErr != nil {
		t.Fatalf("runStatus err = %v, want nil", runErr)
	}
	trimmed := strings.TrimSpace(stderr)
	if trimmed == "" || strings.Contains(trimmed, "\n") {
		t.Fatalf("warning is not one line:\n%s", stderr)
	}
	if strings.Contains(stderr, "/var/run/docker.sock") || strings.Contains(stderr, "docker context inspect") {
		t.Fatalf("warning leaked detection detail:\n%s", stderr)
	}
	if !strings.Contains(stderr, "container runtime unavailable") || !strings.Contains(stderr, "gridctl info") {
		t.Fatalf("warning = %q", stderr)
	}

	var raw map[string]json.RawMessage
	if err := json.Unmarshal([]byte(stdout), &raw); err != nil {
		t.Fatalf("json: %v\n%s", err, stdout)
	}
	for _, key := range []string{"gateways", "containers", "mcp_servers"} {
		if _, ok := raw[key]; !ok {
			t.Errorf("missing %q in %s", key, stdout)
		}
	}
	if string(raw["containers"]) != "[]" {
		t.Fatalf("containers = %s, want []", raw["containers"])
	}
}
