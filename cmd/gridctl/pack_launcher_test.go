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

func TestPackStop_UnknownRuntimeLeavesState(t *testing.T) {
	t.Setenv(state.HomeEnv, t.TempDir())
	orig := runtimeFlag
	runtimeFlag = "unavailable-test-runtime"
	t.Cleanup(func() { runtimeFlag = orig })

	if err := state.Save(&state.DaemonState{StackName: "keep", StackFile: "/moved.yaml", PID: 0, Port: 9, StartedAt: time.Now()}); err != nil {
		t.Fatal(err)
	}
	err := (packStackLauncher{}).Stop(context.Background(), "keep")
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

func TestPackStop_NonFlagErrorStillDeletesState(t *testing.T) {
	rtErr := errors.New("engine not found")
	orig := newCLIRuntimeFn
	newCLIRuntimeFn = func() (*runtime.Orchestrator, error) {
		return nil, rtErr
	}
	t.Cleanup(func() { newCLIRuntimeFn = orig })

	t.Run("container-free", func(t *testing.T) {
		home := t.TempDir()
		t.Setenv(state.HomeEnv, home)
		stackPath := writePackStack(t, home, "free", false)
		if err := state.Save(&state.DaemonState{StackName: "free", StackFile: stackPath, PID: 0, Port: 9, StartedAt: time.Now()}); err != nil {
			t.Fatal(err)
		}
		err := (packStackLauncher{}).Stop(context.Background(), "free")
		if err != nil {
			t.Fatalf("Stop err = %v, want nil", err)
		}
		if _, loadErr := state.Load("free"); !os.IsNotExist(loadErr) {
			t.Fatalf("state file still present: %v", loadErr)
		}
	})

	t.Run("container", func(t *testing.T) {
		home := t.TempDir()
		t.Setenv(state.HomeEnv, home)
		stackPath := writePackStack(t, home, "boxed", true)
		if err := state.Save(&state.DaemonState{StackName: "boxed", StackFile: stackPath, PID: 0, Port: 9, StartedAt: time.Now()}); err != nil {
			t.Fatal(err)
		}
		err := (packStackLauncher{}).Stop(context.Background(), "boxed")
		if !errors.Is(err, rtErr) {
			t.Fatalf("Stop err = %v, want engine not found", err)
		}
		if _, loadErr := state.Load("boxed"); !os.IsNotExist(loadErr) {
			t.Fatalf("state file still present: %v", loadErr)
		}
	})
}

func writePackStack(t *testing.T, dir, name string, container bool) string {
	t.Helper()
	var body string
	if container {
		body = "version: \"1\"\nname: " + name + "\nmcp-servers:\n  - name: srv\n    image: alpine:3\n    command: [\"sleep\", \"1\"]\n"
	} else {
		body = "version: \"1\"\nname: " + name + "\nmcp-servers:\n  - name: local\n    command: [\"echo\", \"hi\"]\n"
	}
	path := filepath.Join(dir, "stack.yaml")
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}
