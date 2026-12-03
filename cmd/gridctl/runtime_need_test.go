package main

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/gridctl/gridctl/pkg/config"
	"github.com/gridctl/gridctl/pkg/state"
)

const (
	runtimeNeedExternal = "version: \"1\"\nname: demo\nmcp-servers:\n  - name: ext\n    url: https://example.test\n"
	runtimeNeedImage    = "version: \"1\"\nname: demo\nmcp-servers:\n  - name: box\n    image: alpine:3\n"
	runtimeNeedParked   = "version: \"1\"\nname: demo\nmcp-servers:\n  - name: box\n    image: alpine:3\n    enabled: false\n"
)

func TestRuntimeOverrideSelection(t *testing.T) {
	sel, known := runtimeOverrideSelection(runtimeNeedProbe{})
	if known || sel != (config.OverrideSelection{}) {
		t.Fatalf("unreached selection = %+v known=%v, want zero and unknown", sel, known)
	}

	sel, known = runtimeOverrideSelection(runtimeNeedProbe{Reached: true, Override: "/tmp/enable.yaml"})
	if !known || sel.Path != "/tmp/enable.yaml" || sel.Suppress || !sel.Required {
		t.Fatalf("explicit selection = %+v known=%v", sel, known)
	}

	sel, known = runtimeOverrideSelection(runtimeNeedProbe{Reached: true})
	if !known || !sel.Suppress || sel.Path != "" {
		t.Fatalf("empty override selection = %+v known=%v, want suppress", sel, known)
	}
}

func TestClassifyRuntimeNeed(t *testing.T) {
	running := state.DaemonState{PID: os.Getpid(), Port: 9}
	stopped := state.DaemonState{PID: 0, Port: 9}

	t.Run("mix of free, container, and moved", func(t *testing.T) {
		dir := t.TempDir()
		free := writeRuntimeStack(t, dir, "free.yaml", runtimeNeedExternal)
		boxed := writeRuntimeStack(t, dir, "boxed.yaml", runtimeNeedImage)
		states := []state.DaemonState{
			{StackName: "zeta", StackFile: boxed},
			{StackName: "alpha", StackFile: free},
			{StackName: "moved", StackFile: filepath.Join(dir, "gone.yaml")},
		}
		needed, unknown := classifyRuntimeNeed(context.Background(), states, nil)
		if joinNames(needed) != "zeta" || joinNames(unknown) != "moved" {
			t.Fatalf("needed=%v unknown=%v", needed, unknown)
		}
	})

	t.Run("sorts needed and unknown independently", func(t *testing.T) {
		dir := t.TempDir()
		first := writeRuntimeStack(t, dir, "a.yaml", runtimeNeedImage)
		second := writeRuntimeStack(t, dir, "b.yaml", runtimeNeedImage)
		states := []state.DaemonState{
			{StackName: "yard", StackFile: second},
			{StackName: "boxed", StackFile: first},
			{StackName: "zeta-missing", StackFile: filepath.Join(dir, "nope.yaml")},
			{StackName: "alpha-missing", StackFile: filepath.Join(dir, "also.yaml")},
		}
		needed, unknown := classifyRuntimeNeed(context.Background(), states, nil)
		if joinNames(needed) != "boxed,yard" || joinNames(unknown) != "alpha-missing,zeta-missing" {
			t.Fatalf("needed=%v unknown=%v", needed, unknown)
		}
	})

	t.Run("reached explicit path", func(t *testing.T) {
		dir := t.TempDir()
		stack := writeRuntimeStack(t, dir, "stack.yaml", runtimeNeedImage)
		// A discovered sibling would drop the only container. The reached
		// probe names a different file, so that sibling must not apply.
		writeRuntimeStack(t, dir, config.OverrideFileName, "mcp-servers:\n  box:\n    enabled: false\n")
		enable := writeRuntimeStack(t, dir, "enable.yaml", "mcp-servers:\n  box:\n    enabled: true\n")
		states := []state.DaemonState{{StackName: "boxed", StackFile: stack}}
		probes := map[string]runtimeNeedProbe{"boxed": {Reached: true, Override: enable}}
		needed, unknown := classifyRuntimeNeed(context.Background(), states, probes)
		if joinNames(needed) != "boxed" || len(unknown) != 0 {
			t.Fatalf("needed=%v unknown=%v", needed, unknown)
		}
	})

	t.Run("reached empty override suppresses sibling", func(t *testing.T) {
		dir := t.TempDir()
		stack := writeRuntimeStack(t, dir, "stack.yaml", runtimeNeedImage)
		writeRuntimeStack(t, dir, config.OverrideFileName, "mcp-servers:\n  box:\n    enabled: false\n")
		states := []state.DaemonState{{StackName: "boxed", StackFile: stack}}
		probes := map[string]runtimeNeedProbe{"boxed": {Reached: true}}
		needed, unknown := classifyRuntimeNeed(context.Background(), states, probes)
		if joinNames(needed) != "boxed" || len(unknown) != 0 {
			t.Fatalf("needed=%v unknown=%v, want sibling suppressed", needed, unknown)
		}
	})

	t.Run("reached override disables container", func(t *testing.T) {
		dir := t.TempDir()
		stack := writeRuntimeStack(t, dir, "stack.yaml", runtimeNeedImage)
		ov := writeRuntimeStack(t, dir, "off.yaml", "mcp-servers:\n  box:\n    enabled: false\n")
		states := []state.DaemonState{{StackName: "boxed", StackFile: stack}}
		probes := map[string]runtimeNeedProbe{"boxed": {Reached: true, Override: ov}}
		needed, unknown := classifyRuntimeNeed(context.Background(), states, probes)
		if len(needed) != 0 || len(unknown) != 0 {
			t.Fatalf("needed=%v unknown=%v, want neither", needed, unknown)
		}
	})

	t.Run("reached missing override path is unknown", func(t *testing.T) {
		dir := t.TempDir()
		stack := writeRuntimeStack(t, dir, "stack.yaml", runtimeNeedParked)
		states := []state.DaemonState{{StackName: "parked", StackFile: stack}}
		probes := map[string]runtimeNeedProbe{
			"parked": {Reached: true, Override: filepath.Join(dir, "missing-override.yaml")},
		}
		needed, unknown := classifyRuntimeNeed(context.Background(), states, probes)
		if len(needed) != 0 || joinNames(unknown) != "parked" {
			t.Fatalf("needed=%v unknown=%v", needed, unknown)
		}
	})

	t.Run("unreached sibling that disables is unknown", func(t *testing.T) {
		dir := t.TempDir()
		stack := writeRuntimeStack(t, dir, "stack.yaml", runtimeNeedImage)
		writeRuntimeStack(t, dir, config.OverrideFileName, "mcp-servers:\n  box:\n    enabled: false\n")
		needed, unknown := classifyRuntimeNeed(context.Background(), []state.DaemonState{{StackName: "boxed", StackFile: stack}}, nil)
		if len(needed) != 0 || joinNames(unknown) != "boxed" {
			t.Fatalf("needed=%v unknown=%v", needed, unknown)
		}
	})

	t.Run("unreached sibling that enables is unknown", func(t *testing.T) {
		dir := t.TempDir()
		stack := writeRuntimeStack(t, dir, "stack.yaml", runtimeNeedParked)
		writeRuntimeStack(t, dir, config.OverrideFileName, "mcp-servers:\n  box:\n    enabled: true\n")
		needed, unknown := classifyRuntimeNeed(context.Background(), []state.DaemonState{{StackName: "parked", StackFile: stack}}, nil)
		if len(needed) != 0 || joinNames(unknown) != "parked" {
			t.Fatalf("needed=%v unknown=%v", needed, unknown)
		}
	})

	t.Run("unreached sibling that leaves the answer is that answer", func(t *testing.T) {
		dir := t.TempDir()
		stack := writeRuntimeStack(t, dir, "stack.yaml", runtimeNeedImage)
		writeRuntimeStack(t, dir, config.OverrideFileName, "mcp-servers:\n  box:\n    env:\n      FOO: bar\n")
		needed, unknown := classifyRuntimeNeed(context.Background(), []state.DaemonState{{StackName: "boxed", StackFile: stack}}, nil)
		if joinNames(needed) != "boxed" || len(unknown) != 0 {
			t.Fatalf("needed=%v unknown=%v", needed, unknown)
		}
	})

	t.Run("stackless", func(t *testing.T) {
		cases := []struct {
			name    string
			state   state.DaemonState
			probe   runtimeNeedProbe
			unknown bool
		}{
			{name: "reached zero workloads", state: running, probe: runtimeNeedProbe{Reached: true}},
			{name: "reached one server", state: running, probe: runtimeNeedProbe{Reached: true, MCPServers: 1}, unknown: true},
			{name: "reached one resource", state: running, probe: runtimeNeedProbe{Reached: true, Resources: 1}, unknown: true},
			{name: "not reached", state: running, unknown: true},
			{name: "stopped", state: stopped, probe: runtimeNeedProbe{Reached: true}, unknown: true},
		}
		for _, tt := range cases {
			t.Run(tt.name, func(t *testing.T) {
				tt.state.StackName = "gridctl"
				probes := map[string]runtimeNeedProbe{"gridctl": tt.probe}
				needed, unknown := classifyRuntimeNeed(context.Background(), []state.DaemonState{tt.state}, probes)
				if len(needed) != 0 {
					t.Fatalf("needed=%v, want none", needed)
				}
				if (joinNames(unknown) == "gridctl") != tt.unknown {
					t.Fatalf("unknown=%v, want unknown=%v", unknown, tt.unknown)
				}
			})
		}
	})
}

func writeRuntimeStack(t *testing.T, dir, name, body string) string {
	t.Helper()
	path := filepath.Join(dir, name)
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func joinNames(names []string) string {
	out := ""
	for i, name := range names {
		if i > 0 {
			out += ","
		}
		out += name
	}
	return out
}
