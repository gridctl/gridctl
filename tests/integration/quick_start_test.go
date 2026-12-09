//go:build integration && !windows

package integration

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"gopkg.in/yaml.v3"
)

// TestQuickStart_ReadmeCommands runs the README Quick Start command lines
// verbatim against a race-built binary and compares their output with the
// README's output blocks. It proves that those commands exit 0 with the
// output the README shows and that the quick-start stack runs as a local
// process. It does not prove behavior on a host with no container engine
// installed: CI runners have one.
//
// The whole package also runs, undesignated, in the podman-integration
// lane on the runner image's own Node. That is intended: no Node setup is
// added there and the test does not skip on Podman. apply prints
// runtime=podman in that lane, which the engine-line exception allows.
func TestQuickStart_ReadmeCommands(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping integration test in short mode")
	}
	if _, err := exec.LookPath("npx"); err != nil {
		t.Skip("npx not available; the quick start needs Node.js")
	}
	if major := nodeMajorVersion(t); major < 22 {
		t.Skipf("quick start needs Node 22 or later to run here, found major version %d", major)
	}

	root := repoRoot(t)
	readme, err := os.ReadFile(filepath.Join(root, "README.md"))
	if err != nil {
		t.Fatal(err)
	}
	doc := string(readme)
	stackLine, _ := quickStartBlock(t, doc, "<!-- quick-start:stack ")
	stackRel := strings.TrimSpace(strings.TrimSuffix(strings.TrimPrefix(stackLine, "<!-- quick-start:stack "), "-->"))
	_, commandBlock := quickStartBlock(t, doc, "<!-- quick-start:commands -->")
	_, statusBlock := quickStartBlock(t, doc, "<!-- quick-start:status-output -->")
	_, searchBlock := quickStartBlock(t, doc, "<!-- quick-start:search-output -->")
	_, callBlock := quickStartBlock(t, doc, "<!-- quick-start:call-output -->")
	_, pinsBlock := quickStartBlock(t, doc, "<!-- quick-start:pins-output -->")
	commands := strings.Split(strings.TrimSpace(commandBlock), "\n")
	destroyLine := commands[len(commands)-1]
	if !strings.HasPrefix(destroyLine, "gridctl destroy ") {
		t.Fatalf("last README command is not a destroy: %q", destroyLine)
	}

	// Build before redirecting HOME so `go build` uses the real module cache.
	buildCtx, cancelBuild := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancelBuild()
	dir := t.TempDir()
	bin := buildRaceBinary(t, buildCtx, filepath.Join(root, "cmd", "gridctl"), filepath.Join(dir, "gridctl-race"))
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv(gridctlHomeEnv, home)

	// A wrapper named gridctl lets the README lines run verbatim on a host
	// where the default port 8180 is busy.
	port := freePort(t)
	shim := filepath.Join(dir, "shim")
	if err := os.MkdirAll(shim, 0o755); err != nil {
		t.Fatal(err)
	}
	script := fmt.Sprintf("#!/bin/sh\nif [ \"$1\" = apply ]; then exec %q \"$@\" --port %d; fi\nexec %q \"$@\"\n", bin, port, bin)
	if err := os.WriteFile(filepath.Join(shim, "gridctl"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", shim+string(os.PathListSeparator)+os.Getenv("PATH"))

	// Reachability probe and cache warm-up. npx keys its cache by package
	// spec under $HOME/.npm, and HOME is already the test home, so this
	// fetches the same package the stack's npx command runs. A registry
	// outage skips here only; after this, every failure is fatal.
	version := quickStartServerVersion(t, filepath.Join(root, filepath.FromSlash(stackRel)))
	warmCtx, cancelWarm := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancelWarm()
	warm := exec.CommandContext(warmCtx, "npx", "-y", "-p", "@modelcontextprotocol/server-everything@"+version, "node", "-e", "")
	warm.Dir = root
	if out, err := warm.CombinedOutput(); err != nil {
		t.Skipf("npm registry not reachable for server-everything@%s: %v\n%s", version, err, out)
	}

	// The status --json line is not logged: its execution report lists
	// the names of the gateway's inherited environment variables.
	run := func(line string, timeout time.Duration) (string, string) {
		t.Helper()
		ctx, cancel := context.WithTimeout(context.Background(), timeout)
		defer cancel()
		cmd := exec.CommandContext(ctx, "sh", "-c", line)
		cmd.Dir = root
		var stdout, stderr bytes.Buffer
		cmd.Stdout = &stdout
		cmd.Stderr = &stderr
		err := cmd.Run()
		if strings.HasSuffix(line, "--json") {
			if err != nil {
				t.Fatalf("%q: %v\nstderr:\n%s", line, err, stderr.String())
			}
			return stdout.String(), stderr.String()
		}
		t.Logf("$ %s\n%s%s", line, stdout.String(), stderr.String())
		if err != nil {
			t.Fatalf("%q: %v\nstdout:\n%s\nstderr:\n%s", line, err, stdout.String(), stderr.String())
		}
		return stdout.String(), stderr.String()
	}

	destroyed := false
	t.Cleanup(func() {
		if destroyed {
			return
		}
		ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
		defer cancel()
		cmd := exec.CommandContext(ctx, "sh", "-c", destroyLine)
		cmd.Dir = root
		_ = cmd.Run()
	})

	for _, line := range commands {
		switch {
		case strings.HasPrefix(line, "gridctl apply "):
			stdout, stderr := run(line, 3*time.Minute)
			assertQuickStartApplyQuiet(t, stdout+stderr, root, home)
		case line == "gridctl status":
			stdout, _ := run(line, 45*time.Second)
			assertContainsLines(t, "status", stdout, statusBlock, false)
			assertQuickStartLocalProcess(t, run)
		case strings.HasPrefix(line, "gridctl tools search "):
			stdout, _ := run(line, 45*time.Second)
			if got, want := strings.TrimSpace(stdout), strings.TrimSpace(searchBlock); got != want {
				t.Errorf("tools search output differs from README:\ngot:\n%s\nwant:\n%s", got, want)
			}
		case strings.HasPrefix(line, "gridctl call "):
			stdout, _ := run(line, 45*time.Second)
			if got, want := strings.TrimSpace(stdout), strings.TrimSpace(callBlock); got != want {
				t.Errorf("call output differs from README:\ngot:\n%s\nwant:\n%s", got, want)
			}
		case line == "gridctl pins list":
			stdout, _ := run(line, 45*time.Second)
			assertContainsLines(t, "pins list", stdout, pinsBlock, true)
		case strings.HasPrefix(line, "gridctl destroy "):
			run(line, 45*time.Second)
			destroyed = true
		default:
			t.Fatalf("README command %q has no assertion in this test; add one", line)
		}
	}
	if !destroyed {
		t.Fatal("README commands did not destroy the stack")
	}
}

var (
	quickStartLevel   = regexp.MustCompile(`(^|\s)(WARN|ERROR)(\s|$)|level=(WARN|ERROR)`)
	quickStartEngine  = regexp.MustCompile(`(?i)podman|docker|container runtime`)
	quickStartRuntime = regexp.MustCompile(`^\d{2}:\d{2}:\d{2} INFO Runtime detected runtime=(docker|podman)$`)
	ansiEscape        = regexp.MustCompile("\x1b\\[[0-9;]*m")
)

// assertQuickStartApplyQuiet checks that apply printed no WARN or ERROR line
// and did not mention a container engine. The repository root and the test
// home are replaced first: they are host paths that apply echoes and are
// not output about an engine.
func assertQuickStartApplyQuiet(t *testing.T, out, root, home string) {
	t.Helper()
	out = strings.ReplaceAll(out, root, "<repo>")
	out = strings.ReplaceAll(out, home, "<home>")
	runtimeLines := 0
	for _, raw := range strings.Split(out, "\n") {
		line := strings.TrimRight(ansiEscape.ReplaceAllString(raw, ""), " \t\r")
		if quickStartLevel.MatchString(line) {
			t.Errorf("apply printed a warning or error: %q", line)
		}
		if !quickStartEngine.MatchString(line) {
			continue
		}
		// Exception: Deploy in pkg/controller/controller.go calls
		// sc.createRuntime() for every stack, including one that needs no
		// container runtime, and prints this INFO line when detection
		// succeeds. It is expected on any host with an engine, including
		// CI, and absent on a host without one, so it is allowed once and
		// never required.
		if quickStartRuntime.MatchString(line) {
			runtimeLines++
			if runtimeLines > 1 {
				t.Errorf("apply printed the runtime line more than once: %q", line)
			}
			continue
		}
		t.Errorf("apply mentioned a container engine: %q", line)
	}
}

// assertContainsLines checks that every line of want appears in got, with
// trailing whitespace trimmed. With prefix, a want line may be the start of
// a got line (pins list prints a timestamp column after it).
func assertContainsLines(t *testing.T, label, got, want string, prefix bool) {
	t.Helper()
	var gotLines []string
	for _, line := range strings.Split(ansiEscape.ReplaceAllString(got, ""), "\n") {
		gotLines = append(gotLines, strings.TrimRight(line, " \t\r"))
	}
	for _, w := range strings.Split(strings.TrimSpace(want), "\n") {
		w = strings.TrimRight(w, " \t\r")
		found := false
		for _, g := range gotLines {
			if g == w || (prefix && strings.HasPrefix(g, w)) {
				found = true
				break
			}
		}
		if !found {
			t.Errorf("%s output is missing README line %q:\n%s", label, w, got)
		}
	}
}

// assertQuickStartLocalProcess runs `gridctl status --json` (not a README
// line) and checks that the server runs as a local process.
func assertQuickStartLocalProcess(t *testing.T, run func(string, time.Duration) (string, string)) {
	t.Helper()
	stdout, _ := run("gridctl status --json", 45*time.Second)
	var status struct {
		MCPServers []struct {
			Name         string `json:"name"`
			LocalProcess bool   `json:"localProcess"`
			Replicas     []struct {
				Execution *struct {
					Runtime string `json:"runtime"`
				} `json:"execution"`
			} `json:"replicas"`
		} `json:"mcp_servers"`
	}
	if err := json.Unmarshal([]byte(stdout), &status); err != nil {
		t.Fatalf("status --json: %v", err)
	}
	for _, server := range status.MCPServers {
		if server.Name != "everything" {
			continue
		}
		if !server.LocalProcess {
			t.Error("everything is not reported as a local process")
		}
		if len(server.Replicas) == 0 || server.Replicas[0].Execution == nil || server.Replicas[0].Execution.Runtime != "process" {
			runtime := ""
			if len(server.Replicas) > 0 && server.Replicas[0].Execution != nil {
				runtime = server.Replicas[0].Execution.Runtime
			}
			t.Errorf("everything first replica runtime = %q, want process", runtime)
		}
		return
	}
	t.Fatal("status --json has no everything server")
}

// quickStartBlock returns the README line starting with marker and the body
// of the fenced block on the following line.
func quickStartBlock(t *testing.T, readme, marker string) (string, string) {
	t.Helper()
	start := strings.Index(readme, marker)
	if start < 0 {
		t.Fatalf("README marker %q not found", marker)
	}
	markerLine, rest, _ := strings.Cut(readme[start:], "\n")
	fence, rest, ok := strings.Cut(rest, "\n")
	if !ok || !strings.HasPrefix(fence, "```") {
		t.Fatalf("README marker %q is not followed by a fenced block", marker)
	}
	end := strings.Index(rest, "\n```")
	if end < 0 {
		t.Fatalf("README block after %q is not closed", marker)
	}
	return markerLine, rest[:end+1]
}

// quickStartServerVersion reads the server-everything version pinned in
// the example's npx command.
func quickStartServerVersion(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var stack struct {
		Servers []struct {
			Command []string `yaml:"command"`
		} `yaml:"mcp-servers"`
	}
	if err := yaml.Unmarshal(data, &stack); err != nil {
		t.Fatal(err)
	}
	const pkg = "@modelcontextprotocol/server-everything@"
	for _, server := range stack.Servers {
		for _, arg := range server.Command {
			if v, ok := strings.CutPrefix(arg, pkg); ok && v != "" {
				return v
			}
		}
	}
	t.Fatalf("no pinned server-everything selector in %s", path)
	return ""
}
