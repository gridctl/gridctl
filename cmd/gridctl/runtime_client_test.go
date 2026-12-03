package main

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestNewCLIRuntime_UnknownFlag(t *testing.T) {
	orig := runtimeFlag
	runtimeFlag = "unavailable-test-runtime"
	t.Cleanup(func() { runtimeFlag = orig })
	t.Setenv("GRIDCTL_RUNTIME", "docker")

	_, err := newCLIRuntime()
	if !errors.Is(err, errRuntimeFlag) {
		t.Fatalf("errors.Is(errRuntimeFlag) = false, err = %v", err)
	}
	if err == nil || !strings.Contains(err.Error(), "unknown runtime") {
		t.Fatalf("err = %v, want unknown runtime", err)
	}
}

func TestNewCLIRuntime_ContextSocket(t *testing.T) {
	sockDir := shortSocketDir(t)
	sock := filepath.Join(sockDir, "rt.sock")
	serveRuntimeSocket(t, sock)

	cfgDir := t.TempDir()
	writeDockerContextFixture(t, cfgDir, "t", "unix://"+sock)
	t.Setenv("DOCKER_CONFIG", cfgDir)
	t.Setenv("DOCKER_HOST", "")
	t.Setenv("GRIDCTL_RUNTIME", "")
	t.Setenv("XDG_RUNTIME_DIR", t.TempDir())
	orig := runtimeFlag
	runtimeFlag = ""
	t.Cleanup(func() { runtimeFlag = orig })

	rt, err := newCLIRuntime()
	if err != nil {
		t.Fatalf("newCLIRuntime: %v", err)
	}
	t.Cleanup(func() { _ = rt.Close() })
	info := rt.RuntimeInfo()
	if info == nil {
		t.Fatal("RuntimeInfo() = nil, want the context socket")
	}
	if info.SocketPath != sock {
		t.Fatalf("SocketPath = %q, want %q", info.SocketPath, sock)
	}
}

func TestNewCLIRuntime_GridctlRuntimeFallsBack(t *testing.T) {
	orig := runtimeFlag
	runtimeFlag = ""
	t.Cleanup(func() { runtimeFlag = orig })
	t.Setenv("GRIDCTL_RUNTIME", "unavailable-test-runtime")

	rt, err := newCLIRuntime()
	if err != nil {
		t.Fatalf("newCLIRuntime: %v", err)
	}
	t.Cleanup(func() { _ = rt.Close() })
	if rt == nil {
		t.Fatal("orchestrator is nil")
	}
	if rt.RuntimeInfo() != nil {
		t.Fatalf("RuntimeInfo() = %#v, want nil (runtime.New fallback)", rt.RuntimeInfo())
	}
}

func TestCLIRuntimeFallback(t *testing.T) {
	tests := []struct {
		name           string
		flag           string
		gridctlRuntime string
		dockerHost     string
		goos           string
		want           fallbackChoice
	}{
		{name: "flag beats variables", flag: "bogus", gridctlRuntime: "podman", dockerHost: "tcp://127.0.0.1:1", goos: "linux", want: fallbackFlagError},
		{name: "flag alone", flag: "docker", goos: "linux", want: fallbackFlagError},
		{name: "flag on windows", flag: "nope", goos: "windows", want: fallbackFlagError},
		{name: "GRIDCTL_RUNTIME", gridctlRuntime: "podman", goos: "linux", want: fallbackUseNew},
		{name: "GRIDCTL_RUNTIME with unix host", gridctlRuntime: "podman", dockerHost: "unix:///var/run/docker.sock", goos: "darwin", want: fallbackUseNew},
		{name: "tcp host", dockerHost: "tcp://127.0.0.1:2375", goos: "linux", want: fallbackUseNew},
		{name: "ssh host", dockerHost: "ssh://user@host", goos: "darwin", want: fallbackUseNew},
		{name: "npipe host", dockerHost: "npipe:////./pipe/docker_engine", goos: "linux", want: fallbackUseNew},
		{name: "windows named pipe default", goos: "windows", want: fallbackUseNew},
		{name: "windows with empty unix host", dockerHost: "", goos: "windows", want: fallbackUseNew},
		{name: "linux empty", goos: "linux", want: fallbackDetectionError},
		{name: "darwin empty", goos: "darwin", want: fallbackDetectionError},
		{name: "linux unix host", dockerHost: "unix:///var/run/docker.sock", goos: "linux", want: fallbackDetectionError},
		{name: "darwin unix host", dockerHost: "unix:///var/run/docker.sock", goos: "darwin", want: fallbackDetectionError},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := cliRuntimeFallback(tt.flag, tt.gridctlRuntime, tt.dockerHost, tt.goos)
			if got != tt.want {
				t.Fatalf("cliRuntimeFallback(%q, %q, %q, %q) = %s, want %s", tt.flag, tt.gridctlRuntime, tt.dockerHost, tt.goos, got, tt.want)
			}
		})
	}
}

func TestRuntimeErrSummary(t *testing.T) {
	if got := runtimeErrSummary(nil); got != "" {
		t.Fatalf("nil summary = %q", got)
	}
	err := errors.New("no container runtime available\n\nSockets checked:\n  - /var/run/docker.sock")
	if got := runtimeErrSummary(err); got != "no container runtime available" {
		t.Fatalf("summary = %q", got)
	}
	if got := runtimeErrSummary(errors.New("one line")); got != "one line" {
		t.Fatalf("summary = %q", got)
	}
}

func TestRuntimeNewOnlyInHelper(t *testing.T) {
	entries, err := os.ReadDir(".")
	if err != nil {
		t.Fatal(err)
	}
	foundHelper := false
	for _, entry := range entries {
		name := entry.Name()
		if entry.IsDir() || !strings.HasSuffix(name, ".go") || strings.HasSuffix(name, "_test.go") {
			continue
		}
		data, err := os.ReadFile(name)
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(string(data), "runtime.New()") {
			continue
		}
		if name != "runtime_client.go" {
			t.Errorf("%s calls runtime.New(); only runtime_client.go may", name)
		}
		foundHelper = true
	}
	if !foundHelper {
		t.Fatal("runtime_client.go does not call runtime.New()")
	}
}

func shortSocketDir(t *testing.T) string {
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

func serveRuntimeSocket(t *testing.T, path string) {
	t.Helper()
	ln, err := net.Listen("unix", path)
	if err != nil {
		t.Fatalf("listen %s: %v", path, err)
	}
	mux := http.NewServeMux()
	mux.HandleFunc("/_ping", func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
	})
	mux.HandleFunc("/version", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"Version":"27.0.0"}`))
	})
	srv := &http.Server{Handler: mux, ReadHeaderTimeout: 2 * time.Second}
	t.Cleanup(func() { _ = srv.Close() })
	go func() { _ = srv.Serve(ln) }()

	deadline := time.Now().Add(2 * time.Second)
	for {
		conn, dialErr := net.DialTimeout("unix", path, 50*time.Millisecond)
		if dialErr == nil {
			_ = conn.Close()
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("socket %s did not accept: %v", path, dialErr)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func writeDockerContextFixture(t *testing.T, dockerCfgDir, contextName, host string) {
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

func captureStdStreams(t *testing.T, fn func()) (stdout, stderr string) {
	t.Helper()
	outR, outW, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	errR, errW, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	origOut, origErr := os.Stdout, os.Stderr
	os.Stdout, os.Stderr = outW, errW
	defer func() {
		os.Stdout, os.Stderr = origOut, origErr
	}()

	outDone := make(chan string, 1)
	errDone := make(chan string, 1)
	go func() {
		var buf bytes.Buffer
		_, _ = buf.ReadFrom(outR)
		outDone <- buf.String()
	}()
	go func() {
		var buf bytes.Buffer
		_, _ = buf.ReadFrom(errR)
		errDone <- buf.String()
	}()

	fn()
	_ = outW.Close()
	_ = errW.Close()
	os.Stdout, os.Stderr = origOut, origErr
	return <-outDone, <-errDone
}
