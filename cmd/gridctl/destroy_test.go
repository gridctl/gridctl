package main

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/gridctl/gridctl/pkg/runtime"
	"github.com/gridctl/gridctl/pkg/state"
)

func TestResolveDestroyTargetByFile(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "stack.yaml")
	if err := os.WriteFile(path, []byte("name: filestack\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	name, stack, err := resolveDestroyTarget(path)
	if err != nil {
		t.Fatalf("resolveDestroyTarget(file): %v", err)
	}
	if name != "filestack" {
		t.Errorf("name = %q, want filestack", name)
	}
	if stack == nil {
		t.Error("expected the loaded spec for a file target")
	}
}

func TestResolveDestroyTargetByName(t *testing.T) {
	t.Setenv("HOME", t.TempDir())

	st := &state.DaemonState{
		StackName: "namedstack",
		StackFile: "/moved/away.yaml",
		PID:       os.Getpid(),
		Port:      8181,
		StartedAt: time.Now(),
	}
	if err := state.Save(st); err != nil {
		t.Fatal(err)
	}

	name, stack, err := resolveDestroyTarget("namedstack")
	if err != nil {
		t.Fatalf("resolveDestroyTarget(name): %v", err)
	}
	if name != "namedstack" {
		t.Errorf("name = %q, want namedstack", name)
	}
	if stack != nil {
		t.Error("expected nil spec when the recorded stack file is gone")
	}
}

func TestResolveDestroyTargetNameShadowedByDirectory(t *testing.T) {
	t.Setenv("HOME", t.TempDir())

	st := &state.DaemonState{StackName: "examples", StackFile: "/moved.yaml", PID: os.Getpid(), Port: 8181, StartedAt: time.Now()}
	if err := state.Save(st); err != nil {
		t.Fatal(err)
	}

	// A directory named like the stack in cwd must not block by-name teardown.
	dir := t.TempDir()
	if err := os.Mkdir(filepath.Join(dir, "examples"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Chdir(dir)

	name, _, err := resolveDestroyTarget("examples")
	if err != nil {
		t.Fatalf("resolveDestroyTarget: %v", err)
	}
	if name != "examples" {
		t.Errorf("name = %q, want examples", name)
	}
}

func TestResolveDestroyTargetUnknownListsKnown(t *testing.T) {
	t.Setenv("HOME", t.TempDir())

	st := &state.DaemonState{StackName: "known", StackFile: "/x.yaml", PID: os.Getpid(), Port: 8181, StartedAt: time.Now()}
	if err := state.Save(st); err != nil {
		t.Fatal(err)
	}

	_, _, err := resolveDestroyTarget("nope")
	if err == nil {
		t.Fatal("expected an error for an unknown stack")
	}
	if !strings.Contains(err.Error(), "not found") || !strings.Contains(err.Error(), "known") {
		t.Errorf("error should mention known stacks, got %q", err)
	}
}

func TestRunDestroy_UnknownRuntimeLeavesState(t *testing.T) {
	t.Setenv(state.HomeEnv, t.TempDir())
	orig := runtimeFlag
	runtimeFlag = "unavailable-test-runtime"
	t.Cleanup(func() { runtimeFlag = orig })

	st := &state.DaemonState{StackName: "keep", StackFile: "/moved.yaml", PID: 0, Port: 9, StartedAt: time.Now()}
	if err := state.Save(st); err != nil {
		t.Fatal(err)
	}
	origStop := stopSupervisedService
	stopSupervisedService = func(context.Context, string) (supervisedStop, error) {
		t.Error("stopSupervisedService called before the flag error returned")
		return supervisedStop{}, nil
	}
	t.Cleanup(func() { stopSupervisedService = origStop })
	origKill := killDaemonForDestroy
	killDaemonForDestroy = func(*state.DaemonState) error {
		t.Error("killDaemonForDestroy called before the flag error returned")
		return nil
	}
	t.Cleanup(func() { killDaemonForDestroy = origKill })

	err := runDestroy("keep")
	if !errors.Is(err, errRuntimeFlag) {
		t.Fatalf("err = %v, want errRuntimeFlag", err)
	}
	if err == nil || !strings.Contains(err.Error(), "unknown runtime") {
		t.Fatalf("err = %v, want unknown runtime", err)
	}
	if _, loadErr := state.Load("keep"); loadErr != nil {
		t.Fatalf("state file was removed or unreadable: %v", loadErr)
	}
}

func TestDestroyWarnsNoWorkloads(t *testing.T) {
	pingErr := errors.New("ping failed")
	tests := []struct {
		name             string
		hadState         bool
		specNeedsRuntime bool
		workloads        int
		statusErr        error
		want             bool
	}{
		{name: "state spec empty", hadState: true, specNeedsRuntime: true, workloads: 0, want: true},
		{name: "workloads present", hadState: true, specNeedsRuntime: true, workloads: 2, want: false},
		{name: "no state", hadState: false, specNeedsRuntime: true, workloads: 0, want: false},
		{name: "spec does not need runtime", hadState: true, specNeedsRuntime: false, workloads: 0, want: false},
		{name: "status error", hadState: true, specNeedsRuntime: true, workloads: 0, statusErr: pingErr, want: false},
		{name: "status error with workloads", hadState: true, specNeedsRuntime: true, workloads: 1, statusErr: pingErr, want: false},
		{name: "nothing", want: false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := destroyWarnsNoWorkloads(tt.hadState, tt.specNeedsRuntime, tt.workloads, tt.statusErr)
			if got != tt.want {
				t.Fatalf("destroyWarnsNoWorkloads() = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestDestroyNoContainersWarning(t *testing.T) {
	named := destroyNoContainersWarning("demo", &runtime.RuntimeInfo{Type: runtime.RuntimePodman, SocketPath: "/run/podman/podman.sock"})
	if !strings.Contains(named, "podman") || !strings.Contains(named, "/run/podman/podman.sock") {
		t.Fatalf("warning = %q, want runtime and socket", named)
	}
	if !strings.Contains(named, "no containers found") || !strings.Contains(named, "if the stack was applied with a different runtime") {
		t.Fatalf("warning = %q, want conditional wording", named)
	}
	if !strings.Contains(named, "--runtime <docker|podman>") {
		t.Fatalf("warning = %q, want rerun hint", named)
	}
	if strings.Contains(strings.ToLower(named), "leak") {
		t.Fatalf("warning claims a leak: %q", named)
	}

	fallback := destroyNoContainersWarning("demo", nil)
	if !strings.Contains(fallback, "the default Docker endpoint") {
		t.Fatalf("nil info warning = %q", fallback)
	}
}
