//go:build integration && !windows

package integration

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"net/http/httputil"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"github.com/gridctl/gridctl/pkg/runtime"
	dockerruntime "github.com/gridctl/gridctl/pkg/runtime/docker"
)

// TestCLIRuntimeDetection_ContextSocket runs status, logs, and destroy
// against a Docker CLI context socket with DOCKER_HOST and GRIDCTL_RUNTIME
// absent. The pass-through counts requests so a child that dials the
// default socket instead of the context fails even when that socket works.
func TestCLIRuntimeDetection_ContextSocket(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Minute)
	defer cancel()

	info, err := runtime.DetectRuntime(runtime.DetectOptions{})
	if err != nil {
		t.Skipf("container runtime not available: %v", err)
	}

	root := repoRoot(t)
	binDir := t.TempDir()
	bin := filepath.Join(binDir, "gridctl")
	buildRaceBinary(t, ctx, filepath.Join(root, "cmd", "gridctl"), bin)

	direct, err := dockerruntime.NewWithInfo(info)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = direct.Close() })
	if err := direct.EnsureImage(ctx, "python:3.13-alpine"); err != nil {
		t.Fatal(err)
	}

	var id [4]byte
	if _, err := rand.Read(id[:]); err != nil {
		t.Fatal(err)
	}
	stackName := "clirt" + hex.EncodeToString(id[:])
	serverName := "fixture"
	t.Cleanup(func() {
		cleanupCtx, cleanupCancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cleanupCancel()
		workloads, listErr := direct.List(cleanupCtx, runtime.WorkloadFilter{Stack: stackName})
		if listErr != nil {
			t.Errorf("cleanup list: %v", listErr)
			return
		}
		for _, workload := range workloads {
			if err := direct.Remove(cleanupCtx, workload.ID); err != nil {
				t.Errorf("cleanup remove %s: %v", workload.ID, err)
			}
		}
		networks, listErr := direct.ListNetworks(cleanupCtx, stackName)
		if listErr != nil {
			t.Errorf("cleanup networks: %v", listErr)
			return
		}
		for _, network := range networks {
			if err := direct.RemoveNetwork(cleanupCtx, network); err != nil {
				t.Errorf("cleanup network %s: %v", network, err)
			}
		}
	})

	sockDir := shortIntegrationSocketDir(t)
	proxySock := filepath.Join(sockDir, "api.sock")
	var hits atomic.Int64
	startContextProxy(t, proxySock, info.SocketPath, &hits)
	if err := pingUnixSocket(proxySock); err != nil {
		t.Fatalf("context proxy: %v", err)
	}

	home := t.TempDir()
	emptyRuntime := t.TempDir()
	dockerCfg := t.TempDir()
	writeContextConfig(t, dockerCfg, "t", "unix://"+proxySock)
	stackPath := filepath.Join(home, "stack.yaml")
	stackBody := fmt.Sprintf("version: \"1\"\nname: %s\nmcp-servers:\n  - name: %s\n    image: python:3.13-alpine\n    transport: stdio\n    command: [\"python\", \"-u\", \"-c\", \"print('ready', flush=True); import time; time.sleep(3600)\"]\n", stackName, serverName)
	if err := os.WriteFile(stackPath, []byte(stackBody), 0o600); err != nil {
		t.Fatal(err)
	}

	port := freePort(t)
	logPath := filepath.Join(home, "daemon.log")
	logFile, err := os.Create(logPath)
	if err != nil {
		t.Fatal(err)
	}
	defer logFile.Close()
	t.Cleanup(func() {
		if !t.Failed() {
			return
		}
		data, readErr := os.ReadFile(logPath)
		if readErr != nil {
			t.Logf("daemon log unreadable: %v", readErr)
			return
		}
		t.Logf("daemon log:\n%s", data)
	})

	apply := exec.CommandContext(ctx, bin, "apply", stackPath, "--foreground", "--port", fmt.Sprint(port))
	apply.Env = []string{
		"PATH=" + os.Getenv("PATH"),
		"HOME=" + home,
		"GRIDCTL_HOME=" + home,
		"XDG_CONFIG_HOME=" + home,
		"XDG_RUNTIME_DIR=" + emptyRuntime,
		"DOCKER_HOST=" + info.DockerHost(),
	}
	apply.Stdout, apply.Stderr = logFile, logFile
	if err := apply.Start(); err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() { done <- apply.Wait() }()
	t.Cleanup(func() {
		// destroy may already have stopped the foreground daemon.
		if apply.Process != nil {
			_ = apply.Process.Signal(syscall.SIGTERM)
		}
		select {
		case <-done:
		case <-time.After(15 * time.Second):
			if apply.Process != nil {
				_ = apply.Process.Kill()
			}
			<-done
		}
	})
	waitForPort(t, ctx, port)

	childEnv := []string{
		"PATH=" + os.Getenv("PATH"),
		"HOME=" + home,
		"GRIDCTL_HOME=" + home,
		"XDG_CONFIG_HOME=" + home,
		"XDG_RUNTIME_DIR=" + emptyRuntime,
		"DOCKER_CONFIG=" + dockerCfg,
	}
	runChild := func(args ...string) (string, string) {
		t.Helper()
		before := hits.Load()
		cmd := exec.CommandContext(ctx, bin, args...)
		cmd.Env = childEnv
		var stdout, stderr strings.Builder
		cmd.Stdout = &stdout
		cmd.Stderr = &stderr
		err := cmd.Run()
		out, errOut := stdout.String(), stderr.String()
		if hits.Load() <= before {
			t.Errorf("%v did not use the context socket (hits %d -> %d)\nstderr:\n%s", args, before, hits.Load(), errOut)
		}
		combined := out + errOut
		if strings.Contains(combined, "/var/run/docker.sock") {
			t.Errorf("%v mentioned the default socket:\n%s", args, combined)
		}
		if err != nil {
			t.Fatalf("%v: %v\nstdout:\n%s\nstderr:\n%s", args, err, out, errOut)
		}
		return out, errOut
	}

	statusOut, _ := runChild("status", "--json")
	var report struct {
		Containers []struct {
			Name string `json:"name"`
		} `json:"containers"`
	}
	if err := json.Unmarshal([]byte(statusOut), &report); err != nil {
		t.Fatalf("status json: %v\n%s", err, statusOut)
	}
	found := false
	for _, container := range report.Containers {
		if container.Name == serverName {
			found = true
		}
	}
	if !found {
		t.Fatalf("status containers missing %q: %s", serverName, statusOut)
	}

	runChild("logs", stackName, "--server", serverName, "--tail", "1")

	// Status runs before Down. If that order flipped, Down would empty the
	// stack and the following Status would warn that no containers were
	// found. printer.Warn writes to stdout, so both streams are checked.
	destroyOut, destroyErr := runChild("destroy", stackName)
	if strings.Contains(destroyOut+destroyErr, "no containers found for stack") {
		t.Fatalf("destroy warned about missing containers:\nstdout:\n%s\nstderr:\n%s", destroyOut, destroyErr)
	}
	checkCtx, checkCancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer checkCancel()
	workloads, err := direct.List(checkCtx, runtime.WorkloadFilter{Stack: stackName})
	if err != nil {
		t.Fatal(err)
	}
	if len(workloads) != 0 {
		t.Fatalf("workloads after destroy = %+v, want none", workloads)
	}
}

func startContextProxy(t *testing.T, listenPath, backendPath string, hits *atomic.Int64) {
	t.Helper()
	ln, err := net.Listen("unix", listenPath)
	if err != nil {
		t.Fatalf("listen %s: %v", listenPath, err)
	}
	proxy := &httputil.ReverseProxy{
		Rewrite: func(pr *httputil.ProxyRequest) {
			pr.SetURL(&url.URL{Scheme: "http", Host: "localhost"})
		},
		FlushInterval: -1,
		ErrorLog:      log.New(io.Discard, "", 0),
		Transport: &http.Transport{
			DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
				var dialer net.Dialer
				return dialer.DialContext(ctx, "unix", backendPath)
			},
			DisableCompression: true,
		},
	}
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		proxy.ServeHTTP(w, r)
	})
	srv := &http.Server{Handler: handler, ReadHeaderTimeout: 5 * time.Second, ErrorLog: log.New(io.Discard, "", 0)}
	t.Cleanup(func() { _ = srv.Close() })
	go func() { _ = srv.Serve(ln) }()
}

func pingUnixSocket(path string) error {
	client := &http.Client{
		Timeout: 2 * time.Second,
		Transport: &http.Transport{
			DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
				var dialer net.Dialer
				return dialer.DialContext(ctx, "unix", path)
			},
		},
	}
	resp, err := client.Get("http://localhost/_ping")
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, resp.Body)
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("proxy /_ping status %d", resp.StatusCode)
	}
	return nil
}

func writeContextConfig(t *testing.T, dockerCfgDir, contextName, host string) {
	t.Helper()
	if err := os.MkdirAll(dockerCfgDir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dockerCfgDir, "config.json"), []byte(`{"currentContext":"`+contextName+`"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256([]byte(contextName))
	metaDir := filepath.Join(dockerCfgDir, "contexts", "meta", hex.EncodeToString(sum[:]))
	if err := os.MkdirAll(metaDir, 0o700); err != nil {
		t.Fatal(err)
	}
	meta := []byte(`{"Endpoints":{"docker":{"Host":"` + host + `"}}}`)
	if err := os.WriteFile(filepath.Join(metaDir, "meta.json"), meta, 0o600); err != nil {
		t.Fatal(err)
	}
}

func shortIntegrationSocketDir(t *testing.T) string {
	t.Helper()
	bases := []string{"/tmp/opencode", "/tmp", os.TempDir()} //nolint:usetesting // socket paths must stay short; t.TempDir embeds the test name
	var dir string
	var err error
	for _, base := range bases {
		info, statErr := os.Stat(base)
		if statErr != nil || !info.IsDir() {
			continue
		}
		dir, err = os.MkdirTemp(base, "gc") //nolint:usetesting // socket paths must stay under the OS unix-socket limit
		if err == nil {
			break
		}
	}
	if dir == "" {
		t.Fatalf("short socket dir: %v", err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	return dir
}
