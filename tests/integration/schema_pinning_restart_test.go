//go:build integration && !windows

package integration

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"
)

// TestSchemaPinningBlockRestart stops a block-mode daemon, adds a tool on the
// mock while it is down, and checks the next start re-derives the hold from
// the pin file. No container runtime.
func TestSchemaPinningBlockRestart(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping integration test in short mode")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 6*time.Minute)
	defer cancel()

	root := repoRoot(t)
	home := t.TempDir()
	bin := buildRaceBinary(t, ctx, filepath.Join(root, "cmd/gridctl"), filepath.Join(home, "gridctl"))

	mockPort := freePort(t)
	startMockCmd(t, "-port", fmt.Sprint(mockPort), "-list-changed")
	waitForPort(t, ctx, mockPort)

	gwPort := freePort(t)
	stack := filepath.Join(home, "stack.yaml")
	body := fmt.Sprintf(`version: "1"
name: pin-restart
network:
  name: pin-restart-net
gateway:
  security:
    schema_pinning:
      action: block
mcp-servers:
  - name: echo
    url: http://127.0.0.1:%d/mcp
    transport: http
`, mockPort)
	if err := os.WriteFile(stack, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}

	stop := startForegroundDaemon(t, ctx, bin, home, stack, gwPort)
	defer func() { stop() }()
	waitForPort(t, ctx, gwPort)
	waitForToolListed(t, ctx, gwPort, "echo__echo")
	stop()
	stop = func() {}

	directMutate(t, mockPort, "add")

	stop = startForegroundDaemon(t, ctx, bin, home, stack, gwPort)
	waitForPort(t, ctx, gwPort)
	waitForPinHeld(t, ctx, gwPort)

	listed := daemonToolsList(t, gwPort)
	if strings.Contains(listed, "echo__") || strings.Contains(listed, "added_tool_1") {
		t.Fatalf("restart listed the held server: %s", listed)
	}

	verify := exec.CommandContext(ctx, bin, "pins", "verify")
	verify.Env = []string{"PATH=" + os.Getenv("PATH"), "HOME=" + home, "GRIDCTL_HOME=" + home, "NO_COLOR=1"}
	out, err := verify.CombinedOutput()
	var exitErr *exec.ExitError
	if !errors.As(err, &exitErr) || exitErr.ExitCode() != 1 {
		t.Fatalf("pins verify exit = %v output=%s", err, out)
	}

	approve := exec.CommandContext(ctx, bin, "pins", "approve", "echo", "--reason", "reviewed the addition")
	approve.Env = verify.Env
	approved, err := approve.CombinedOutput()
	if err != nil {
		t.Fatalf("pins approve: %v\n%s", err, approved)
	}
	released := daemonToolsList(t, gwPort)
	if !strings.Contains(released, "echo__added_tool_1") {
		t.Fatalf("approved list = %s", released)
	}
}

func startForegroundDaemon(t *testing.T, ctx context.Context, bin, home, stack string, port int) func() {
	t.Helper()
	logPath := filepath.Join(home, fmt.Sprintf("daemon-%d.log", port))
	logFile, err := os.Create(logPath)
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.CommandContext(ctx, bin, "apply", stack, "--foreground", "--port", fmt.Sprint(port))
	cmd.Env = []string{"PATH=" + os.Getenv("PATH"), "HOME=" + home, "GRIDCTL_HOME=" + home, "NO_COLOR=1"}
	cmd.Stdout = logFile
	cmd.Stderr = logFile
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	return func() {
		if cmd.Process != nil {
			_ = cmd.Process.Signal(syscall.SIGTERM)
			_ = cmd.Wait()
		}
		_ = logFile.Close()
		if t.Failed() {
			data, _ := os.ReadFile(logPath)
			t.Logf("daemon:\n%s", data)
		}
	}
}

func waitForToolListed(t *testing.T, ctx context.Context, port int, name string) {
	t.Helper()
	deadline := time.Now().Add(30 * time.Second)
	for time.Now().Before(deadline) {
		if ctx.Err() != nil {
			t.Fatal(ctx.Err())
		}
		listed := daemonToolsList(t, port)
		if strings.Contains(listed, name) {
			return
		}
		time.Sleep(200 * time.Millisecond)
	}
	t.Fatalf("tool %s was not listed", name)
}

func waitForPinHeld(t *testing.T, ctx context.Context, port int) {
	t.Helper()
	deadline := time.Now().Add(30 * time.Second)
	url := fmt.Sprintf("http://127.0.0.1:%d/api/mcp-servers", port)
	for time.Now().Before(deadline) {
		if ctx.Err() != nil {
			t.Fatal(ctx.Err())
		}
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
		if err != nil {
			t.Fatal(err)
		}
		resp, err := http.DefaultClient.Do(req)
		if err == nil {
			raw, _ := io.ReadAll(resp.Body)
			resp.Body.Close()
			if resp.StatusCode == http.StatusOK && strings.Contains(string(raw), `"pinHeld":true`) {
				return
			}
		}
		time.Sleep(200 * time.Millisecond)
	}
	t.Fatal("restart did not report pinHeld")
}

func daemonToolsList(t *testing.T, port int) string {
	t.Helper()
	base := fmt.Sprintf("http://127.0.0.1:%d/mcp", port)
	initBody := []byte(`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18","clientInfo":{"name":"restart","version":"1"},"capabilities":{}}}`)
	req, err := http.NewRequest(http.MethodPost, base, bytes.NewReader(initBody))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return ""
	}
	_, _ = io.Copy(io.Discard, resp.Body)
	resp.Body.Close()
	session := resp.Header.Get("Mcp-Session-Id")
	if session == "" {
		return ""
	}
	listBody := []byte(`{"jsonrpc":"2.0","id":2,"method":"tools/list"}`)
	req, err = http.NewRequest(http.MethodPost, base, bytes.NewReader(listBody))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Mcp-Session-Id", session)
	resp, err = http.DefaultClient.Do(req)
	if err != nil {
		return ""
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(resp.Body)
	return string(raw)
}
