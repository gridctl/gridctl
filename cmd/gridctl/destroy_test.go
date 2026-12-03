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

func TestDestroyKeepsState(t *testing.T) {
	pingErr := errors.New("ping failed")
	tests := []struct {
		name             string
		hadState         bool
		specNeedsRuntime bool
		workloads        int
		statusErr        error
		autoDetected     bool
		want             bool
	}{
		{name: "auto detected empty", hadState: true, specNeedsRuntime: true, autoDetected: true, want: true},
		{name: "explicit runtime deletes", hadState: true, specNeedsRuntime: true, want: false},
		{name: "workloads found", hadState: true, specNeedsRuntime: true, workloads: 1, autoDetected: true, want: false},
		{name: "no state", specNeedsRuntime: true, autoDetected: true, want: false},
		{name: "spec does not need runtime", hadState: true, autoDetected: true, want: false},
		{name: "status error", hadState: true, specNeedsRuntime: true, statusErr: pingErr, autoDetected: true, want: false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := destroyKeepsState(tt.hadState, tt.specNeedsRuntime, tt.workloads, tt.statusErr, tt.autoDetected)
			if got != tt.want {
				t.Fatalf("destroyKeepsState() = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestDestroyRuntimeAutoDetected(t *testing.T) {
	if !destroyRuntimeAutoDetected("", "") {
		t.Fatal("empty flag and env should be auto-detected")
	}
	if destroyRuntimeAutoDetected("podman", "") || destroyRuntimeAutoDetected("", "docker") {
		t.Fatal("an explicit runtime is not auto-detected")
	}
}

type destroyFakeRuntime struct {
	workloads []runtime.WorkloadStatus
	stops     int
	downs     int
}

func (f *destroyFakeRuntime) Start(context.Context, runtime.WorkloadConfig) (*runtime.WorkloadStatus, error) {
	return nil, nil
}
func (f *destroyFakeRuntime) Stop(context.Context, runtime.WorkloadID) error {
	f.stops++
	return nil
}
func (f *destroyFakeRuntime) Remove(context.Context, runtime.WorkloadID) error { return nil }
func (f *destroyFakeRuntime) Status(context.Context, runtime.WorkloadID) (*runtime.WorkloadStatus, error) {
	return nil, nil
}
func (f *destroyFakeRuntime) Exists(context.Context, string) (bool, runtime.WorkloadID, error) {
	return false, "", nil
}
func (f *destroyFakeRuntime) List(context.Context, runtime.WorkloadFilter) ([]runtime.WorkloadStatus, error) {
	f.downs++
	return f.workloads, nil
}
func (f *destroyFakeRuntime) GetHostPort(context.Context, runtime.WorkloadID, int) (int, error) {
	return 0, nil
}
func (f *destroyFakeRuntime) EnsureNetwork(context.Context, string, runtime.NetworkOptions) error {
	return nil
}
func (f *destroyFakeRuntime) ListNetworks(context.Context, string) ([]string, error) { return nil, nil }
func (f *destroyFakeRuntime) RemoveNetwork(context.Context, string) error            { return nil }
func (f *destroyFakeRuntime) EnsureImage(context.Context, string) error              { return nil }
func (f *destroyFakeRuntime) Ping(context.Context) error                             { return nil }
func (f *destroyFakeRuntime) Close() error                                           { return nil }

func writeDestroyContainerStack(t *testing.T, name string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "stack.yaml")
	body := "version: \"1\"\nname: " + name + "\nmcp-servers:\n  - name: box\n    image: alpine:3\n    port: 3000\n"
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func saveDestroyState(t *testing.T, name, stackFile string) {
	t.Helper()
	st := &state.DaemonState{
		StackName: name,
		StackFile: stackFile,
		PID:       0,
		Port:      9,
		StartedAt: time.Now(),
	}
	if err := state.Save(st); err != nil {
		t.Fatal(err)
	}
}

func stubDestroyStops(t *testing.T) {
	t.Helper()
	origStop := stopSupervisedService
	origKill := killDaemonForDestroy
	stopSupervisedService = func(context.Context, string) (supervisedStop, error) {
		return supervisedStop{}, nil
	}
	killDaemonForDestroy = func(*state.DaemonState) error {
		t.Error("killDaemonForDestroy called for a dead recorded PID")
		return nil
	}
	t.Cleanup(func() {
		stopSupervisedService = origStop
		killDaemonForDestroy = origKill
	})
}

func swapDestroyRuntime(t *testing.T, fake *destroyFakeRuntime) {
	t.Helper()
	origFn := newCLIRuntimeFn
	newCLIRuntimeFn = func() (*runtime.Orchestrator, error) {
		orch := runtime.NewOrchestrator(fake, nil)
		orch.SetRuntimeInfo(&runtime.RuntimeInfo{
			Type:       runtime.RuntimeDocker,
			SocketPath: "/var/run/docker.sock",
		})
		return orch, nil
	}
	t.Cleanup(func() { newCLIRuntimeFn = origFn })
}

func TestRunDestroy_AutoDetectKeepsStateWhenNoContainers(t *testing.T) {
	t.Setenv(state.HomeEnv, t.TempDir())
	t.Setenv("GRIDCTL_RUNTIME", "")
	origFlag := runtimeFlag
	runtimeFlag = ""
	t.Cleanup(func() { runtimeFlag = origFlag })
	stubDestroyStops(t)

	const name = "kept"
	path := writeDestroyContainerStack(t, name)
	saveDestroyState(t, name, path)
	fake := &destroyFakeRuntime{}
	swapDestroyRuntime(t, fake)

	var runErr error
	stdout, _ := captureStdStreams(t, func() {
		runErr = runDestroy(path)
	})
	if runErr != nil {
		t.Fatalf("runDestroy err = %v, want nil", runErr)
	}
	if _, err := state.Load(name); err != nil {
		t.Fatalf("state file was removed or unreadable: %v", err)
	}
	for _, want := range []string{
		"the state file was kept",
		"--runtime <docker|podman>",
		"before applying \"kept\" again",
		"apply clears the kept state file",
		"docker (/var/run/docker.sock)",
	} {
		if !strings.Contains(stdout, want) {
			t.Errorf("warning missing %q\nstdout=%s", want, stdout)
		}
	}

	// Recovery is another destroy with an explicit runtime, not apply.
	runtimeFlag = "podman"
	fake.workloads = nil
	stdout, _ = captureStdStreams(t, func() {
		runErr = runDestroy(path)
	})
	if runErr != nil {
		t.Fatalf("explicit rerun err = %v, want nil", runErr)
	}
	if _, err := state.Load(name); err == nil {
		t.Fatal("explicit-runtime destroy left the kept state file")
	}
	if strings.Contains(stdout, "the state file was kept") {
		t.Fatalf("explicit rerun claimed the state file was kept:\n%s", stdout)
	}
}

func TestRunDestroy_ExplicitRuntimeDeletesStateWhenNoContainers(t *testing.T) {
	t.Setenv(state.HomeEnv, t.TempDir())
	t.Setenv("GRIDCTL_RUNTIME", "")
	origFlag := runtimeFlag
	runtimeFlag = "podman"
	t.Cleanup(func() { runtimeFlag = origFlag })
	stubDestroyStops(t)

	const name = "explicit"
	path := writeDestroyContainerStack(t, name)
	saveDestroyState(t, name, path)
	swapDestroyRuntime(t, &destroyFakeRuntime{})

	var runErr error
	stdout, _ := captureStdStreams(t, func() {
		runErr = runDestroy(path)
	})
	if runErr != nil {
		t.Fatalf("runDestroy err = %v, want nil", runErr)
	}
	if _, err := state.Load(name); err == nil {
		t.Fatal("explicit runtime left the state file")
	}
	if strings.Contains(stdout, "the state file was kept") {
		t.Fatalf("explicit runtime claimed the state file was kept:\n%s", stdout)
	}
	if !strings.Contains(stdout, "no containers found") || !strings.Contains(stdout, "--runtime <docker|podman>") {
		t.Fatalf("stdout = %s, want the existing no-containers warning", stdout)
	}
}

func TestRunDestroy_ContainersFoundDeletesState(t *testing.T) {
	t.Setenv(state.HomeEnv, t.TempDir())
	t.Setenv("GRIDCTL_RUNTIME", "")
	origFlag := runtimeFlag
	runtimeFlag = ""
	t.Cleanup(func() { runtimeFlag = origFlag })
	stubDestroyStops(t)

	const name = "found"
	path := writeDestroyContainerStack(t, name)
	saveDestroyState(t, name, path)
	fake := &destroyFakeRuntime{workloads: []runtime.WorkloadStatus{{
		ID:    "abc",
		Name:  "box",
		State: runtime.WorkloadStateRunning,
	}}}
	swapDestroyRuntime(t, fake)

	var runErr error
	if err := runDestroy(path); err != nil {
		runErr = err
	}
	if runErr != nil {
		t.Fatalf("runDestroy err = %v, want nil", runErr)
	}
	if _, err := state.Load(name); err == nil {
		t.Fatal("state file survived a destroy that found containers")
	}
	if fake.stops != 1 {
		t.Fatalf("Down stops = %d, want 1", fake.stops)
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
