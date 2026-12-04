package main

import (
	"context"
	"errors"
	"os"
	"os/exec"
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
	deadPID := deadDestroyPID(t)
	if err := state.Save(&state.DaemonState{
		StackName:  name,
		StackFile:  path,
		PID:        deadPID,
		Port:       9,
		AuthToken:  "secret-token",
		AuthHeader: "X-Gateway",
		AuthType:   "bearer",
		StartedAt:  time.Now(),
	}); err != nil {
		t.Fatal(err)
	}
	fake := &destroyFakeRuntime{}
	swapDestroyRuntime(t, fake)

	var runErr error
	stdout, _ := captureStdStreams(t, func() {
		runErr = runDestroy(path)
	})
	if runErr != nil {
		t.Fatalf("runDestroy err = %v, want nil", runErr)
	}
	kept, err := state.Load(name)
	if err != nil {
		t.Fatalf("state file was removed or unreadable: %v", err)
	}
	if kept.PID != 0 {
		t.Fatalf("PID = %d, want 0", kept.PID)
	}
	if kept.AuthToken != "" || kept.AuthHeader != "" {
		t.Fatalf("kept record still has credentials: token=%q header=%q", kept.AuthToken, kept.AuthHeader)
	}
	if kept.StackFile != path || kept.Port != 9 || kept.AuthType != "bearer" {
		t.Fatalf("kept record changed other fields: %+v", kept)
	}
	for _, want := range []string{
		"the state file was kept",
		"--runtime <docker|podman>",
		"before applying \"kept\" again",
		"apply clears the kept state file",
		"docker (/var/run/docker.sock)",
		"gridctl --runtime <docker|podman> destroy " + path,
	} {
		if !strings.Contains(stdout, want) {
			t.Errorf("warning missing %q\nstdout=%s", want, stdout)
		}
	}
	if strings.Contains(stdout, "service uninstall") {
		t.Errorf("warning included the unit sentence\nstdout=%s", stdout)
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

func TestKeptStateRecord(t *testing.T) {
	started := time.Now().UTC().Truncate(time.Second)
	in := &state.DaemonState{
		SchemaVersion:  1,
		StackName:      "n",
		StackFile:      "/x.yaml",
		PID:            42,
		Port:           9,
		StartedAt:      started,
		Home:           "/home",
		AuthToken:      "tok",
		AuthHeader:     "X-Token",
		AuthType:       "bearer",
		AuthIssuerHost: "issuer.example",
		BinaryVersion:  "dev",
	}
	got := keptStateRecord(in)
	if got == in {
		t.Fatal("keptStateRecord returned its argument")
	}
	if got.PID != 0 || got.AuthToken != "" || got.AuthHeader != "" {
		t.Fatalf("kept = %+v, want cleared pid and credentials", got)
	}
	if got.StackName != "n" || got.StackFile != "/x.yaml" || got.Port != 9 || got.AuthType != "bearer" ||
		got.AuthIssuerHost != "issuer.example" || got.Home != "/home" || got.BinaryVersion != "dev" ||
		!got.StartedAt.Equal(started) || got.SchemaVersion != 1 {
		t.Fatalf("kept changed other fields: %+v", got)
	}
	if in.PID != 42 || in.AuthToken != "tok" || in.AuthHeader != "X-Token" {
		t.Fatalf("argument was mutated: %+v", in)
	}
}

func TestDestroyKeptStateWarning(t *testing.T) {
	info := &runtime.RuntimeInfo{Type: runtime.RuntimeDocker, SocketPath: "/var/run/docker.sock"}
	withFile := destroyKeptStateWarning("demo", info, "/tmp/stack.yaml", false)
	for _, want := range []string{
		"the state file was kept",
		"--runtime <docker|podman>",
		"before applying \"demo\" again",
		"apply clears the kept state file",
		"gridctl --runtime <docker|podman> destroy /tmp/stack.yaml",
	} {
		if !strings.Contains(withFile, want) {
			t.Errorf("warning missing %q\n%s", want, withFile)
		}
	}
	if strings.Contains(withFile, "service uninstall") {
		t.Fatalf("unit sentence present without a stopped unit: %s", withFile)
	}
	if !strings.Contains(withFile, "Rerun 'gridctl --runtime <docker|podman> destroy /tmp/stack.yaml'.") {
		t.Fatalf("rerun command is not quoted before the period: %s", withFile)
	}

	spaced := destroyKeptStateWarning("demo", info, "/tmp/my stack.yaml", false)
	if !strings.Contains(spaced, `Rerun 'gridctl --runtime <docker|podman> destroy "/tmp/my stack.yaml"'.`) {
		t.Fatalf("spaced path is not one quoted argument: %s", spaced)
	}

	withUnit := destroyKeptStateWarning("demo", info, "/tmp/stack.yaml", true)
	if !strings.Contains(withUnit, "gridctl service uninstall demo") || !strings.Contains(withUnit, "also clears the kept state file") {
		t.Fatalf("unit sentence missing: %s", withUnit)
	}
	if !strings.Contains(withUnit, "still enabled") || !strings.Contains(withUnit, "linger is enabled") {
		t.Fatalf("unit sentence incomplete: %s", withUnit)
	}

	noFile := destroyKeptStateWarning("demo", nil, "", false)
	if strings.Contains(noFile, "gridctl --runtime <docker|podman> destroy") {
		t.Fatalf("by-path form present without a stack file: %s", noFile)
	}
	if !strings.Contains(noFile, "--runtime <docker|podman>") || !strings.Contains(noFile, "the default Docker endpoint") {
		t.Fatalf("fallback warning = %s", noFile)
	}
}

func TestWaitDaemonGone(t *testing.T) {
	if !waitDaemonGone(&state.DaemonState{PID: 0}, time.Second) {
		t.Fatal("pid 0 should be gone")
	}
	if !waitDaemonGone(nil, time.Second) {
		t.Fatal("nil state should be gone")
	}
	dead := deadDestroyPID(t)
	start := time.Now()
	if !waitDaemonGone(&state.DaemonState{PID: dead}, time.Second) {
		t.Fatal("dead pid should be gone")
	}
	if time.Since(start) > 200*time.Millisecond {
		t.Fatalf("dead pid waited %s", time.Since(start))
	}

	bound := 80 * time.Millisecond
	start = time.Now()
	if waitDaemonGone(&state.DaemonState{PID: os.Getpid()}, bound) {
		t.Fatal("live pid returned true")
	}
	if elapsed := time.Since(start); elapsed > bound+500*time.Millisecond {
		t.Fatalf("live pid waited %s, bound %s", elapsed, bound)
	}

	t.Run("exits during wait", func(t *testing.T) {
		cmd := exec.Command("sleep", "30")
		if err := cmd.Start(); err != nil {
			t.Fatal(err)
		}
		pid := cmd.Process.Pid
		exited := make(chan struct{})
		go func() {
			defer close(exited)
			time.Sleep(100 * time.Millisecond)
			_ = cmd.Process.Kill()
			_ = cmd.Wait()
		}()
		t.Cleanup(func() {
			if cmd.Process != nil {
				_ = cmd.Process.Kill()
			}
			<-exited
		})
		if !state.IsRunning(&state.DaemonState{PID: pid}) {
			t.Fatal("sleep exited before the wait")
		}
		bound := 3 * time.Second
		start := time.Now()
		if !waitDaemonGone(&state.DaemonState{PID: pid}, bound) {
			t.Fatal("process that exited during the wait was reported running")
		}
		if elapsed := time.Since(start); elapsed > 2*time.Second {
			t.Fatalf("transition wait took %s, want well inside %s", elapsed, bound)
		}
	})
}

func TestRunDestroy_LivePIDLeavesStateUnchanged(t *testing.T) {
	t.Setenv(state.HomeEnv, t.TempDir())
	t.Setenv("GRIDCTL_RUNTIME", "")
	origFlag := runtimeFlag
	runtimeFlag = ""
	t.Cleanup(func() { runtimeFlag = origFlag })
	origTimeout := destroyDaemonGoneTimeout
	destroyDaemonGoneTimeout = 40 * time.Millisecond
	t.Cleanup(func() { destroyDaemonGoneTimeout = origTimeout })

	origStop := stopSupervisedService
	stopSupervisedService = func(context.Context, string) (supervisedStop, error) {
		return supervisedStop{}, nil
	}
	t.Cleanup(func() { stopSupervisedService = origStop })
	origKill := killDaemonForDestroy
	killDaemonForDestroy = func(*state.DaemonState) error {
		return errors.New("kill refused")
	}
	t.Cleanup(func() { killDaemonForDestroy = origKill })

	const name = "alive"
	path := writeDestroyContainerStack(t, name)
	if err := state.Save(&state.DaemonState{
		StackName:  name,
		StackFile:  path,
		PID:        os.Getpid(),
		Port:       9,
		AuthToken:  "secret-token",
		AuthHeader: "X-Gateway",
		StartedAt:  time.Now(),
	}); err != nil {
		t.Fatal(err)
	}
	statePath, err := state.StatePath(name)
	if err != nil {
		t.Fatal(err)
	}
	before, err := os.ReadFile(statePath)
	if err != nil {
		t.Fatal(err)
	}
	swapDestroyRuntime(t, &destroyFakeRuntime{})

	var runErr error
	stdout, _ := captureStdStreams(t, func() {
		runErr = runDestroy(path)
	})
	if runErr != nil {
		t.Fatalf("runDestroy err = %v, want nil", runErr)
	}
	after, err := os.ReadFile(statePath)
	if err != nil {
		t.Fatal(err)
	}
	if string(before) != string(after) {
		t.Fatalf("state file changed:\nbefore=%s\nafter=%s", before, after)
	}
	loaded, err := state.Load(name)
	if err != nil {
		t.Fatal(err)
	}
	if loaded.PID != os.Getpid() {
		t.Fatalf("PID = %d, want %d", loaded.PID, os.Getpid())
	}
	if strings.Contains(stdout, "the state file was kept") {
		t.Fatalf("output claimed the state file was kept:\n%s", stdout)
	}
	if !strings.Contains(stdout, "the state file was left as is") {
		t.Fatalf("output missing still-running warning:\n%s", stdout)
	}
}

func TestRunDestroy_SupervisedLivePIDFileAlreadyGone(t *testing.T) {
	t.Setenv(state.HomeEnv, t.TempDir())
	t.Setenv("GRIDCTL_RUNTIME", "")
	origFlag := runtimeFlag
	runtimeFlag = ""
	t.Cleanup(func() { runtimeFlag = origFlag })
	origTimeout := destroyDaemonGoneTimeout
	destroyDaemonGoneTimeout = 40 * time.Millisecond
	t.Cleanup(func() { destroyDaemonGoneTimeout = origTimeout })

	const name = "snapalive"
	path := writeDestroyContainerStack(t, name)
	if err := state.Save(&state.DaemonState{
		StackName:  name,
		StackFile:  path,
		PID:        os.Getpid(),
		Port:       9,
		AuthToken:  "secret-token",
		AuthHeader: "X-Gateway",
		StartedAt:  time.Now(),
	}); err != nil {
		t.Fatal(err)
	}
	origKill := killDaemonForDestroy
	killDaemonForDestroy = func(*state.DaemonState) error {
		t.Error("killDaemonForDestroy called for a supervised gateway")
		return nil
	}
	t.Cleanup(func() { killDaemonForDestroy = origKill })
	origStop := stopSupervisedService
	stopSupervisedService = func(context.Context, string) (supervisedStop, error) {
		if err := state.Delete(name); err != nil {
			t.Error(err)
		}
		return supervisedStop{present: true, kind: "systemd unit", path: "/unit", ownedPID: os.Getpid(), stoppedUnit: true}, nil
	}
	t.Cleanup(func() { stopSupervisedService = origStop })
	swapDestroyRuntime(t, &destroyFakeRuntime{})

	var runErr error
	stdout, _ := captureStdStreams(t, func() {
		runErr = runDestroy(name)
	})
	if runErr != nil {
		t.Fatalf("runDestroy err = %v, want nil", runErr)
	}
	if _, err := state.Load(name); !os.IsNotExist(err) {
		t.Fatalf("live snapshot was rewritten: %v", err)
	}
	if strings.Contains(stdout, "the state file was kept") || strings.Contains(stdout, "the state file was left as is") {
		t.Fatalf("output claimed the missing file was kept or left as is:\n%s", stdout)
	}
	if strings.Contains(stdout, "rerun with --runtime") {
		t.Fatalf("advised a by-name rerun for a missing file:\n%s", stdout)
	}
	want := "Rerun 'gridctl --runtime <docker|podman> destroy " + path + "' after it exits."
	if !strings.Contains(stdout, "its state file is already gone") || !strings.Contains(stdout, want) {
		t.Fatalf("output missing gone-file warning %q:\n%s", want, stdout)
	}
}

func TestDestroySnapshotGoneWarning(t *testing.T) {
	info := &runtime.RuntimeInfo{Type: runtime.RuntimeDocker, SocketPath: "/var/run/docker.sock"}
	got := destroySnapshotGoneWarning("demo", info, "/tmp/stack.yaml")
	if !strings.Contains(got, "its state file is already gone") || !strings.Contains(got, "docker (/var/run/docker.sock)") {
		t.Fatalf("warning = %s", got)
	}
	if !strings.Contains(got, "Rerun 'gridctl --runtime <docker|podman> destroy /tmp/stack.yaml' after it exits.") {
		t.Fatalf("by-path rerun missing: %s", got)
	}
	spaced := destroySnapshotGoneWarning("demo", info, "/tmp/my stack.yaml")
	if !strings.Contains(spaced, `destroy "/tmp/my stack.yaml"`) {
		t.Fatalf("spaced path not quoted: %s", spaced)
	}
	noFile := destroySnapshotGoneWarning("demo", nil, "")
	if strings.Contains(noFile, "gridctl --runtime <docker|podman> destroy") {
		t.Fatalf("by-path form present without a stack file: %s", noFile)
	}
	if !strings.Contains(noFile, "A rerun by name will not find this stack.") || !strings.Contains(noFile, "the default Docker endpoint") {
		t.Fatalf("empty-path warning = %s", noFile)
	}
}

func TestRunDestroy_SupervisedMissingFileUsesSnapshot(t *testing.T) {
	t.Setenv(state.HomeEnv, t.TempDir())
	t.Setenv("GRIDCTL_RUNTIME", "")
	origFlag := runtimeFlag
	runtimeFlag = ""
	t.Cleanup(func() { runtimeFlag = origFlag })

	const name = "snap"
	path := writeDestroyContainerStack(t, name)
	pid := deadDestroyPID(t)
	if err := state.Save(&state.DaemonState{
		StackName:  name,
		StackFile:  path,
		PID:        pid,
		Port:       11,
		AuthToken:  "secret-token",
		AuthHeader: "X-Gateway",
		StartedAt:  time.Now(),
	}); err != nil {
		t.Fatal(err)
	}
	origKill := killDaemonForDestroy
	killDaemonForDestroy = func(*state.DaemonState) error {
		t.Error("killDaemonForDestroy called for a supervised gateway")
		return nil
	}
	t.Cleanup(func() { killDaemonForDestroy = origKill })
	origStop := stopSupervisedService
	stopSupervisedService = func(context.Context, string) (supervisedStop, error) {
		if err := state.Delete(name); err != nil {
			t.Error(err)
		}
		return supervisedStop{present: true, kind: "systemd unit", path: "/unit", ownedPID: pid, stoppedUnit: true}, nil
	}
	t.Cleanup(func() { stopSupervisedService = origStop })
	swapDestroyRuntime(t, &destroyFakeRuntime{})

	var runErr error
	stdout, _ := captureStdStreams(t, func() {
		runErr = runDestroy(name)
	})
	if runErr != nil {
		t.Fatalf("runDestroy err = %v, want nil", runErr)
	}
	kept, err := state.Load(name)
	if err != nil {
		t.Fatalf("snapshot was not rewritten: %v\n%s", err, stdout)
	}
	if kept.PID != 0 || kept.AuthToken != "" || kept.AuthHeader != "" {
		t.Fatalf("kept = %+v, want cleared pid and credentials", kept)
	}
	if kept.StackFile != path || kept.Port != 11 {
		t.Fatalf("kept = %+v, want original stack file and port", kept)
	}
	if !strings.Contains(stdout, "the state file was kept") || !strings.Contains(stdout, "gridctl service uninstall "+name) {
		t.Fatalf("warning missing keep or unit sentence:\n%s", stdout)
	}
}

func TestRunDestroy_SupervisedMismatchDoesNotRestore(t *testing.T) {
	t.Setenv(state.HomeEnv, t.TempDir())
	t.Setenv("GRIDCTL_RUNTIME", "")
	origFlag := runtimeFlag
	runtimeFlag = ""
	t.Cleanup(func() { runtimeFlag = origFlag })

	const name = "mismatch"
	path := writeDestroyContainerStack(t, name)
	pid := deadDestroyPID(t)
	if err := state.Save(&state.DaemonState{StackName: name, StackFile: path, PID: pid, Port: 9, StartedAt: time.Now()}); err != nil {
		t.Fatal(err)
	}
	stubDestroyStops(t)
	origStop := stopSupervisedService
	stopSupervisedService = func(context.Context, string) (supervisedStop, error) {
		if err := state.Delete(name); err != nil {
			t.Error(err)
		}
		return supervisedStop{present: true, kind: "systemd unit", path: "/unit", ownedPID: pid + 1, stoppedUnit: true}, nil
	}
	t.Cleanup(func() { stopSupervisedService = origStop })
	swapDestroyRuntime(t, &destroyFakeRuntime{})

	var runErr error
	stdout, _ := captureStdStreams(t, func() {
		runErr = runDestroy(name)
	})
	if runErr != nil {
		t.Fatalf("runDestroy err = %v, want nil", runErr)
	}
	if _, err := state.Load(name); !os.IsNotExist(err) {
		t.Fatalf("mismatched snapshot was restored: %v", err)
	}
	if strings.Contains(stdout, "the state file was kept") {
		t.Fatalf("mismatch claimed the state file was kept:\n%s", stdout)
	}
}

func TestRunDestroy_NewerSchemaLeftAlone(t *testing.T) {
	home := t.TempDir()
	t.Setenv(state.HomeEnv, home)
	t.Setenv("GRIDCTL_RUNTIME", "")
	origFlag := runtimeFlag
	runtimeFlag = ""
	t.Cleanup(func() { runtimeFlag = origFlag })
	stubDestroyStops(t)

	const name = "newer"
	path := writeDestroyContainerStack(t, name)
	dir := filepath.Join(home, ".gridctl", "state")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	body := []byte("{\n  \"schema_version\": 99,\n  \"stack_name\": \"newer\",\n  \"stack_file\": \"" + path + "\",\n  \"pid\": 0,\n  \"port\": 9\n}\n")
	statePath := filepath.Join(dir, name+".json")
	if err := os.WriteFile(statePath, body, 0o600); err != nil {
		t.Fatal(err)
	}
	swapDestroyRuntime(t, &destroyFakeRuntime{})

	if err := runDestroy(path); err != nil {
		t.Fatalf("runDestroy err = %v, want nil", err)
	}
	after, err := os.ReadFile(statePath)
	if err != nil {
		t.Fatalf("newer schema file was removed: %v", err)
	}
	if string(after) != string(body) {
		t.Fatalf("newer schema file changed:\n%s", after)
	}
}

func TestRunDestroy_RuntimeEnvDeletesStateWhenNoContainers(t *testing.T) {
	t.Setenv(state.HomeEnv, t.TempDir())
	t.Setenv("GRIDCTL_RUNTIME", "podman")
	origFlag := runtimeFlag
	runtimeFlag = ""
	t.Cleanup(func() { runtimeFlag = origFlag })
	stubDestroyStops(t)

	const name = "envruntime"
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
		t.Fatal("GRIDCTL_RUNTIME left the state file")
	}
	if strings.Contains(stdout, "the state file was kept") {
		t.Fatalf("GRIDCTL_RUNTIME claimed the state file was kept:\n%s", stdout)
	}
}

func TestDestroyCanUseSnapshot(t *testing.T) {
	snap := &state.DaemonState{PID: 7}
	stop := supervisedStop{stoppedUnit: true, ownedPID: 7}
	if !destroyCanUseSnapshot(snap, stop, os.ErrNotExist) {
		t.Fatal("matching supervised snapshot should be usable")
	}
	cases := []struct {
		name string
		snap *state.DaemonState
		stop supervisedStop
		err  error
	}{
		{name: "nil snapshot", stop: stop, err: os.ErrNotExist},
		{name: "other error", snap: snap, stop: stop, err: errors.New("parse")},
		{name: "nil error", snap: snap, stop: stop},
		{name: "unit not stopped", snap: snap, stop: supervisedStop{ownedPID: 7}, err: os.ErrNotExist},
		{name: "zero owned pid", snap: snap, stop: supervisedStop{stoppedUnit: true}, err: os.ErrNotExist},
		{name: "pid mismatch", snap: snap, stop: supervisedStop{stoppedUnit: true, ownedPID: 8}, err: os.ErrNotExist},
	}
	for _, tt := range cases {
		t.Run(tt.name, func(t *testing.T) {
			if destroyCanUseSnapshot(tt.snap, tt.stop, tt.err) {
				t.Fatal("snapshot should not be usable")
			}
		})
	}
}

func deadDestroyPID(t *testing.T) int {
	t.Helper()
	cmd := exec.Command("sleep", "30")
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	pid := cmd.Process.Pid
	if err := cmd.Process.Kill(); err != nil {
		t.Fatal(err)
	}
	err := cmd.Wait()
	var exitErr *exec.ExitError
	if err != nil && !errors.As(err, &exitErr) {
		t.Fatal(err)
	}
	if state.VerifyPID(pid) {
		t.Fatalf("pid %d still running", pid)
	}
	return pid
}
