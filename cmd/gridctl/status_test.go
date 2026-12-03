package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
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

func TestBuildMCPRollup_FailedKind(t *testing.T) {
	unhealthy := false
	rows := buildMCPRollup([]mcpServerAPI{{
		Name:      "ext",
		External:  true,
		Transport: "http",
		Healthy:   &unhealthy,
		RegFailed: true,
	}})
	if rows[0].Type != "external" {
		t.Fatalf("Type = %q, want external", rows[0].Type)
	}
	rows = buildMCPRollup([]mcpServerAPI{{
		Name:      "unknown",
		Healthy:   &unhealthy,
		RegFailed: true,
	}})
	if rows[0].Type != "—" {
		t.Fatalf("Type = %q, want dash", rows[0].Type)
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
	if strings.Contains(stdout, "container runtime") || strings.Contains(stderr, "container runtime") {
		t.Fatalf("no recorded stack should not warn\nstdout=%s\nstderr=%s", stdout, stderr)
	}
	if strings.Contains(stderr, "/var/run/docker.sock") || strings.Contains(stderr, "docker context inspect") {
		t.Fatalf("warning leaked detection detail:\n%s", stderr)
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

func TestRunStatus_RuntimeFlagIgnoresContainerFree(t *testing.T) {
	home := t.TempDir()
	t.Setenv(state.HomeEnv, home)
	path := writeStatusStack(t, home, "free.yaml", statusExternalStack)
	if err := state.Save(&state.DaemonState{
		StackName: "free",
		StackFile: path,
		PID:       os.Getpid(),
		Port:      freeStatusPort(t),
		StartedAt: time.Now(),
	}); err != nil {
		t.Fatal(err)
	}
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
	if stdout != "" || stderr != "" {
		t.Fatalf("flag error printed output stdout=%q stderr=%q", stdout, stderr)
	}
}

func TestRunStatus_ContainerFreeSkipsRuntimeWarning(t *testing.T) {
	for _, mode := range []struct {
		name  string
		json  bool
		plain bool
	}{
		{name: "table"},
		{name: "plain", plain: true},
		{name: "json", json: true},
	} {
		t.Run(mode.name, func(t *testing.T) {
			stdout, stderr, err := runStatusWithRuntimeError(t, []statusFixture{{
				name: "free",
				body: statusExternalStack,
			}}, "", mode.json, mode.plain)
			if err != nil {
				t.Fatal(err)
			}
			if strings.Contains(stderr, "container runtime") {
				t.Fatalf("stderr warned:\n%s", stderr)
			}
			if strings.Contains(stdout, "container runtime unavailable") {
				t.Fatalf("stdout warned:\n%s", stdout)
			}
			if !strings.Contains(stdout, "free") {
				t.Fatalf("stdout missing gateway:\n%s", stdout)
			}
			if mode.json {
				var report statusReport
				if err := json.Unmarshal([]byte(stdout), &report); err != nil {
					t.Fatalf("json: %v\n%s", err, stdout)
				}
				if report.Containers == nil || len(report.Containers) != 0 {
					t.Fatalf("containers = %#v, want empty array", report.Containers)
				}
				if len(report.Gateways) != 1 || report.Gateways[0].Name != "free" {
					t.Fatalf("gateways = %#v", report.Gateways)
				}
			}
		})
	}
}

func TestRunStatus_ContainerStackWarnsOnce(t *testing.T) {
	stdout, stderr, err := runStatusWithRuntimeError(t, []statusFixture{{
		name: "boxed",
		body: statusImageStack,
	}}, "", false, true)
	if err != nil {
		t.Fatal(err)
	}
	assertOneRuntimeWarning(t, stdout, "boxed")
	if strings.Contains(stderr, "container runtime unavailable") {
		t.Fatalf("table warning should stay on stdout, stderr=%s", stderr)
	}
	if strings.Contains(stdout, "docker context inspect") || strings.Contains(stdout, "Sockets checked") {
		t.Fatalf("warning leaked detection detail:\n%s", stdout)
	}

	stdout, stderr, err = runStatusWithRuntimeError(t, []statusFixture{{
		name: "boxed",
		body: statusImageStack,
	}}, "", true, false)
	if err != nil {
		t.Fatal(err)
	}
	assertOneRuntimeWarning(t, stderr, "boxed")
	if strings.Contains(stdout, "container runtime unavailable") {
		t.Fatalf("json warning leaked onto stdout:\n%s", stdout)
	}
	var report statusReport
	if err := json.Unmarshal([]byte(stdout), &report); err != nil {
		t.Fatalf("json: %v\n%s", err, stdout)
	}
	if report.Containers == nil {
		t.Fatal("containers decoded as null")
	}
}

func TestRunStatus_WarningNamesOnlyContainerStack(t *testing.T) {
	stdout, _, err := runStatusWithRuntimeError(t, []statusFixture{
		{name: "free-ext", body: statusExternalStack},
		{name: "boxed", body: statusImageStack},
	}, "", false, true)
	if err != nil {
		t.Fatal(err)
	}
	line := assertOneRuntimeWarning(t, stdout, "boxed")
	if strings.Contains(line, "free-ext") {
		t.Fatalf("warning named the container-free stack: %s", line)
	}
}

func TestRunStatus_MovedStackFileWarns(t *testing.T) {
	home := statusTestHome(t)
	stubStatusRuntimeDown(t)
	if err := state.Save(&state.DaemonState{
		StackName: "moved",
		StackFile: filepath.Join(home, "gone.yaml"),
		PID:       os.Getpid(),
		Port:      freeStatusPort(t),
		StartedAt: time.Now(),
	}); err != nil {
		t.Fatal(err)
	}
	var runErr error
	stdout, _ := captureStdStreams(t, func() {
		runErr = runStatus("", false, false, true)
	})
	if runErr != nil {
		t.Fatal(runErr)
	}
	assertOneRuntimeWarning(t, stdout, "moved")
}

func TestRunStatus_OverrideDisagreementWarns(t *testing.T) {
	home := statusTestHome(t)
	stubStatusRuntimeDown(t)
	dir := filepath.Join(home, "stacks")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	path := writeStatusStack(t, dir, "stack.yaml", statusImageStack)
	writeStatusStack(t, dir, "stack.override.yaml", "mcp-servers:\n  box:\n    enabled: false\n")
	if err := state.Save(&state.DaemonState{
		StackName: "boxed",
		StackFile: path,
		PID:       os.Getpid(),
		Port:      freeStatusPort(t),
		StartedAt: time.Now(),
	}); err != nil {
		t.Fatal(err)
	}
	var runErr error
	stdout, _ := captureStdStreams(t, func() {
		runErr = runStatus("", false, false, true)
	})
	if runErr != nil {
		t.Fatal(runErr)
	}
	assertOneRuntimeWarning(t, stdout, "boxed")
}

func TestRunStatus_DisabledContainerSkipsWarning(t *testing.T) {
	stdout, stderr, err := runStatusWithRuntimeError(t, []statusFixture{{
		name: "parked",
		body: statusParkedStack,
	}}, "", false, true)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(stdout, "container runtime unavailable") || strings.Contains(stderr, "container runtime unavailable") {
		t.Fatalf("disabled container warned\nstdout=%s\nstderr=%s", stdout, stderr)
	}
	if !strings.Contains(stdout, "parked") {
		t.Fatalf("stdout missing gateway:\n%s", stdout)
	}
}

func TestRunStatus_ReachedOverrideEnablesWarning(t *testing.T) {
	home := statusTestHome(t)
	stubStatusRuntimeDown(t)
	dir := filepath.Join(home, "stacks")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	path := writeStatusStack(t, dir, "stack.yaml", statusParkedStack)
	override := writeStatusStack(t, dir, "enable.yaml", "mcp-servers:\n  box:\n    enabled: true\n")
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/status" {
			http.NotFound(w, r)
			return
		}
		fmt.Fprintf(w, `{"override":%q,"mcp-servers":[],"resources":[]}`, override)
	}))
	t.Cleanup(srv.Close)
	if err := state.Save(&state.DaemonState{
		StackName: "parked",
		StackFile: path,
		PID:       os.Getpid(),
		Port:      testServerPort(t, srv),
		StartedAt: time.Now(),
	}); err != nil {
		t.Fatal(err)
	}
	var runErr error
	stdout, _ := captureStdStreams(t, func() {
		runErr = runStatus("", false, false, true)
	})
	if runErr != nil {
		t.Fatal(runErr)
	}
	assertOneRuntimeWarning(t, stdout, "parked")
}

func TestRunStatus_UnreadableStateFilesWarn(t *testing.T) {
	home := statusTestHome(t)
	stubStatusRuntimeDown(t)
	statePath := filepath.Join(home, ".gridctl", "state")
	if err := os.MkdirAll(filepath.Dir(statePath), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(statePath, []byte("not a directory"), 0o600); err != nil {
		t.Fatal(err)
	}
	var runErr error
	stdout, stderr := captureStdStreams(t, func() {
		runErr = runStatus("", false, false, true)
	})
	if runErr != nil {
		t.Fatal(runErr)
	}
	line := assertOneRuntimeWarning(t, stdout, unreadableStateStacks)
	if !strings.Contains(line, "gridctl doctor") {
		t.Fatalf("warning = %s", line)
	}
	if !strings.Contains(stdout, "could not read state files") {
		t.Fatalf("stdout missing state-read warning:\n%s", stdout)
	}
	if !strings.Contains(stdout, "container runtime not reachable") || !strings.Contains(stdout, "containers not checked") {
		t.Fatalf("empty-state line = %q", stdout)
	}
	if strings.Contains(stderr, "container runtime unavailable") {
		t.Fatalf("table warning should stay on stdout, stderr=%s", stderr)
	}
}

func TestRunStatus_NoStatesMentionsUncheckedContainers(t *testing.T) {
	statusTestHome(t)
	stubStatusRuntimeDown(t)
	var runErr error
	stdout, stderr := captureStdStreams(t, func() {
		runErr = runStatus("", false, false, true)
	})
	if runErr != nil {
		t.Fatal(runErr)
	}
	if strings.Contains(stdout, "container runtime unavailable") || strings.Contains(stderr, "container runtime unavailable") {
		t.Fatalf("empty host warned\nstdout=%s\nstderr=%s", stdout, stderr)
	}
	if !strings.Contains(stdout, "container runtime not reachable") || !strings.Contains(stdout, "containers not checked") {
		t.Fatalf("empty-state line = %q", stdout)
	}
}

func TestRunStatus_StackFilterScopesWarning(t *testing.T) {
	stdout, stderr, err := runStatusWithRuntimeError(t, []statusFixture{
		{name: "free-ext", body: statusExternalStack},
		{name: "boxed", body: statusImageStack},
	}, "free-ext", false, true)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(stdout, "container runtime unavailable") || strings.Contains(stderr, "container runtime unavailable") {
		t.Fatalf("filtered container-free stack warned\nstdout=%s\nstderr=%s", stdout, stderr)
	}
}

func TestRunStatus_ReachableRuntimeStillListsContainers(t *testing.T) {
	home := statusTestHome(t)
	path := writeStatusStack(t, home, "free.yaml", statusExternalStack)
	if err := state.Save(&state.DaemonState{
		StackName: "free",
		StackFile: path,
		PID:       os.Getpid(),
		Port:      freeStatusPort(t),
		StartedAt: time.Now(),
	}); err != nil {
		t.Fatal(err)
	}
	origFn := newCLIRuntimeFn
	origList := statusListContainers
	origClose := closeStatusRuntime
	newCLIRuntimeFn = func() (*runtime.Orchestrator, error) {
		return &runtime.Orchestrator{}, nil
	}
	closeStatusRuntime = func(*runtime.Orchestrator) {}
	statusListContainers = func(context.Context, *runtime.Orchestrator, string) ([]runtime.WorkloadStatus, error) {
		return []runtime.WorkloadStatus{{
			ID:     "abc123456789extra",
			Image:  "alpine:3",
			State:  runtime.WorkloadStateRunning,
			Labels: map[string]string{runtime.LabelMCPServer: "weather"},
		}}, nil
	}
	t.Cleanup(func() {
		newCLIRuntimeFn = origFn
		statusListContainers = origList
		closeStatusRuntime = origClose
	})

	var runErr error
	stdout, stderr := captureStdStreams(t, func() {
		runErr = runStatus("", false, false, true)
	})
	if runErr != nil {
		t.Fatal(runErr)
	}
	if strings.Contains(stdout, "container runtime unavailable") || strings.Contains(stderr, "container runtime unavailable") {
		t.Fatalf("reachable runtime warned\nstdout=%s\nstderr=%s", stdout, stderr)
	}
	if !strings.Contains(stdout, "weather") {
		t.Fatalf("containers table missing weather:\n%s", stdout)
	}
}

func TestRunStatus_ReachableRuntimeKeepsEmptyLine(t *testing.T) {
	statusTestHome(t)
	origFn := newCLIRuntimeFn
	origList := statusListContainers
	origClose := closeStatusRuntime
	newCLIRuntimeFn = func() (*runtime.Orchestrator, error) {
		return &runtime.Orchestrator{}, nil
	}
	closeStatusRuntime = func(*runtime.Orchestrator) {}
	statusListContainers = func(context.Context, *runtime.Orchestrator, string) ([]runtime.WorkloadStatus, error) {
		return nil, nil
	}
	t.Cleanup(func() {
		newCLIRuntimeFn = origFn
		statusListContainers = origList
		closeStatusRuntime = origClose
	})

	var runErr error
	stdout, stderr := captureStdStreams(t, func() {
		runErr = runStatus("", false, false, false)
	})
	if runErr != nil {
		t.Fatal(runErr)
	}
	if !strings.Contains(stdout, "No managed gateways or containers found") {
		t.Fatalf("empty line = %q", stdout)
	}
	if strings.Contains(stdout, "containers not checked") || strings.Contains(stderr, "container runtime unavailable") {
		t.Fatalf("successful query changed the empty state\nstdout=%s\nstderr=%s", stdout, stderr)
	}
}

func TestRunStatus_QueryFailureUsesSameWarning(t *testing.T) {
	home := statusTestHome(t)
	path := writeStatusStack(t, home, "boxed.yaml", statusImageStack)
	if err := state.Save(&state.DaemonState{
		StackName: "boxed",
		StackFile: path,
		PID:       os.Getpid(),
		Port:      freeStatusPort(t),
		StartedAt: time.Now(),
	}); err != nil {
		t.Fatal(err)
	}
	origFn := newCLIRuntimeFn
	origList := statusListContainers
	origClose := closeStatusRuntime
	newCLIRuntimeFn = func() (*runtime.Orchestrator, error) {
		return &runtime.Orchestrator{}, nil
	}
	closeStatusRuntime = func(*runtime.Orchestrator) {}
	statusListContainers = func(context.Context, *runtime.Orchestrator, string) ([]runtime.WorkloadStatus, error) {
		return nil, errors.New("container runtime not accessible\nrun 'docker context inspect'")
	}
	t.Cleanup(func() {
		newCLIRuntimeFn = origFn
		statusListContainers = origList
		closeStatusRuntime = origClose
	})

	var runErr error
	stdout, _ := captureStdStreams(t, func() {
		runErr = runStatus("", false, false, true)
	})
	if runErr != nil {
		t.Fatal(runErr)
	}
	line := assertOneRuntimeWarning(t, stdout, "boxed")
	if strings.Contains(line, "docker context inspect") {
		t.Fatalf("query error attached to warning: %s", line)
	}
}

func TestQueryGatewayStatus_WorkloadCounts(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/status" {
			http.NotFound(w, r)
			return
		}
		fmt.Fprint(w, `{"override":"/tmp/stack.override.yaml","mcp-servers":[{"name":"ext"},{"name":"box","external":true}],"resources":[{"name":"db"}]}`)
	}))
	defer srv.Close()
	port := testServerPort(t, srv)
	gs := queryGatewayStatus(port)
	if !gs.Reached || gs.MCPServers != 2 || gs.Resources != 1 || gs.Override != "/tmp/stack.override.yaml" {
		t.Fatalf("status = %+v", gs)
	}
}

const (
	statusExternalStack = "version: \"1\"\nname: demo\nmcp-servers:\n  - name: ext\n    url: https://example.test\n"
	statusImageStack    = "version: \"1\"\nname: demo\nmcp-servers:\n  - name: box\n    image: alpine:3\n"
	statusParkedStack   = "version: \"1\"\nname: demo\nmcp-servers:\n  - name: box\n    image: alpine:3\n    enabled: false\n"
)

type statusFixture struct {
	name string
	body string
}

func statusTestHome(t *testing.T) string {
	t.Helper()
	home := t.TempDir()
	t.Setenv(state.HomeEnv, home)
	return home
}

func stubStatusRuntimeDown(t *testing.T) {
	t.Helper()
	orig := newCLIRuntimeFn
	newCLIRuntimeFn = func() (*runtime.Orchestrator, error) {
		return nil, errors.New("no container runtime available\n\nSockets checked:\n  - /var/run/docker.sock\n\nrun 'docker context inspect'")
	}
	t.Cleanup(func() { newCLIRuntimeFn = orig })
}

func writeStatusStack(t *testing.T, dir, name, body string) string {
	t.Helper()
	path := filepath.Join(dir, name)
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func freeStatusPort(t *testing.T) int {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := ln.Addr().(*net.TCPAddr).Port
	if err := ln.Close(); err != nil {
		t.Fatal(err)
	}
	return port
}

func testServerPort(t *testing.T, srv *httptest.Server) int {
	t.Helper()
	addr, ok := srv.Listener.Addr().(*net.TCPAddr)
	if !ok {
		t.Fatalf("listener addr type %T", srv.Listener.Addr())
	}
	return addr.Port
}

func runStatusWithRuntimeError(t *testing.T, fixtures []statusFixture, filter string, asJSON, plain bool) (string, string, error) {
	t.Helper()
	home := statusTestHome(t)
	stubStatusRuntimeDown(t)
	for _, fx := range fixtures {
		path := writeStatusStack(t, home, fx.name+".yaml", fx.body)
		if err := state.Save(&state.DaemonState{
			StackName: fx.name,
			StackFile: path,
			PID:       os.Getpid(),
			Port:      freeStatusPort(t),
			StartedAt: time.Now(),
		}); err != nil {
			t.Fatal(err)
		}
	}
	var runErr error
	stdout, stderr := captureStdStreams(t, func() {
		runErr = runStatus(filter, false, asJSON, plain)
	})
	return stdout, stderr, runErr
}

func assertOneRuntimeWarning(t *testing.T, out, stackName string) string {
	t.Helper()
	var lines []string
	for _, line := range strings.Split(out, "\n") {
		if strings.Contains(line, "container runtime unavailable") {
			lines = append(lines, line)
		}
	}
	if len(lines) != 1 {
		t.Fatalf("warning lines = %d, want 1:\n%s", len(lines), out)
	}
	line := lines[0]
	if strings.Contains(line, "\n") {
		t.Fatalf("warning is not one line: %q", line)
	}
	if !strings.Contains(line, stackName) || !strings.Contains(line, "gridctl doctor") {
		t.Fatalf("warning = %s", line)
	}
	if strings.Contains(line, "docker context inspect") {
		t.Fatalf("warning names docker context inspect: %s", line)
	}
	return line
}
