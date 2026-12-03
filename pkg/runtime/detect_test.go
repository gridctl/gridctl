package runtime

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestCompareSemver(t *testing.T) {
	tests := []struct {
		a, b string
		want int
	}{
		{"4.7.0", "4.7.0", 0},
		{"4.8.0", "4.7.0", 1},
		{"4.6.0", "4.7.0", -1},
		{"5.0.0", "4.7.0", 1},
		{"4.7.1", "4.7.0", 1},
		{"v4.7.0", "4.7.0", 0},
		{"4.7", "4.7.0", 0},
		{"", "4.7.0", -1},
	}
	for _, tt := range tests {
		got := compareSemver(tt.a, tt.b)
		if got != tt.want {
			t.Errorf("compareSemver(%q, %q) = %d, want %d", tt.a, tt.b, got, tt.want)
		}
	}
}

func TestParseSemver(t *testing.T) {
	tests := []struct {
		input string
		want  [3]int
	}{
		{"4.7.2", [3]int{4, 7, 2}},
		{"v5.0.1", [3]int{5, 0, 1}},
		{"4.7", [3]int{4, 7, 0}},
		{"27.3.1", [3]int{27, 3, 1}},
		{"", [3]int{0, 0, 0}},
	}
	for _, tt := range tests {
		got := parseSemver(tt.input)
		if got != tt.want {
			t.Errorf("parseSemver(%q) = %v, want %v", tt.input, got, tt.want)
		}
	}
}

func TestResolveHostAlias(t *testing.T) {
	tests := []struct {
		rt      RuntimeType
		version string
		want    string
	}{
		{RuntimeDocker, "27.3.1", "host.docker.internal"},
		{RuntimePodman, "5.0.0", "host.containers.internal"},
		{RuntimePodman, "4.7.0", "host.containers.internal"},
		{RuntimePodman, "4.6.0", "host.docker.internal"},
		{RuntimePodman, "4.4.0", "host.docker.internal"},
		{RuntimePodman, "", "host.docker.internal"},
	}
	for _, tt := range tests {
		got := resolveHostAlias(tt.rt, tt.version)
		if got != tt.want {
			t.Errorf("resolveHostAlias(%s, %q) = %q, want %q", tt.rt, tt.version, got, tt.want)
		}
	}
}

func TestApplyVolumeLabels(t *testing.T) {
	// No change for Docker
	dockerInfo := &RuntimeInfo{Type: RuntimeDocker, SELinux: true}
	vols := []string{"/host:/container", "/a:/b:rw"}
	got := ApplyVolumeLabels(vols, dockerInfo)
	if len(got) != 2 || got[0] != "/host:/container" || got[1] != "/a:/b:rw" {
		t.Errorf("Docker should not modify volumes, got %v", got)
	}

	// No change for Podman without SELinux
	podmanNoSE := &RuntimeInfo{Type: RuntimePodman, SELinux: false}
	got = ApplyVolumeLabels(vols, podmanNoSE)
	if got[0] != "/host:/container" {
		t.Errorf("Podman without SELinux should not modify volumes, got %v", got)
	}

	// Add :Z for Podman + SELinux
	podmanSE := &RuntimeInfo{Type: RuntimePodman, SELinux: true}
	got = ApplyVolumeLabels(vols, podmanSE)
	if got[0] != "/host:/container:Z" {
		t.Errorf("expected /host:/container:Z, got %s", got[0])
	}
	if got[1] != "/a:/b:rw,Z" {
		t.Errorf("expected /a:/b:rw,Z, got %s", got[1])
	}

	// Nil info should not modify
	got = ApplyVolumeLabels(vols, nil)
	if got[0] != "/host:/container" {
		t.Errorf("nil info should not modify volumes, got %v", got)
	}
}

func TestRuntimeInfo_IsRootless(t *testing.T) {
	tests := []struct {
		rt     RuntimeType
		socket string
		want   bool
	}{
		{RuntimeDocker, "/var/run/docker.sock", false},
		{RuntimePodman, "/run/podman/podman.sock", false},
		{RuntimePodman, "/run/user/1000/podman/podman.sock", true},
		{RuntimePodman, "/tmp/podman.sock", true},
	}
	for _, tt := range tests {
		info := &RuntimeInfo{Type: tt.rt, SocketPath: tt.socket}
		if got := info.IsRootless(); got != tt.want {
			t.Errorf("IsRootless() for %s at %s = %v, want %v", tt.rt, tt.socket, got, tt.want)
		}
	}
}

func TestRuntimeInfo_DisplayName(t *testing.T) {
	docker := &RuntimeInfo{Type: RuntimeDocker}
	if docker.DisplayName() != "docker" {
		t.Errorf("expected 'docker', got %q", docker.DisplayName())
	}

	podman := &RuntimeInfo{Type: RuntimePodman}
	if podman.DisplayName() != "podman" {
		t.Errorf("expected 'podman', got %q", podman.DisplayName())
	}
}

func TestRuntimeInfo_DockerHost(t *testing.T) {
	info := &RuntimeInfo{SocketPath: "/run/podman/podman.sock"}
	if info.DockerHost() != "unix:///run/podman/podman.sock" {
		t.Errorf("expected unix:///run/podman/podman.sock, got %q", info.DockerHost())
	}
}

func TestExtractSocketPath(t *testing.T) {
	tests := []struct {
		input string
		want  string
	}{
		{"unix:///var/run/docker.sock", "/var/run/docker.sock"},
		{"unix:///run/podman/podman.sock", "/run/podman/podman.sock"},
		{"unix:///Users/foo/.orbstack/run/docker.sock", "/Users/foo/.orbstack/run/docker.sock"},
		{"tcp://localhost:2375", ""},
		{"ssh://user@host", ""},
		{"", ""},
	}
	for _, tt := range tests {
		got := extractSocketPath(tt.input)
		if got != tt.want {
			t.Errorf("extractSocketPath(%q) = %q, want %q", tt.input, got, tt.want)
		}
	}
}

// writeDockerContext writes a fake Docker CLI config + per-context meta file
// under dockerCfgDir so resolveDockerContext can resolve a unix:// endpoint.
func writeDockerContext(t *testing.T, dockerCfgDir, contextName, host string) {
	t.Helper()
	if err := os.MkdirAll(dockerCfgDir, 0o755); err != nil {
		t.Fatalf("mkdir docker cfg dir: %v", err)
	}
	cfg := []byte(`{"currentContext":"` + contextName + `"}`)
	if err := os.WriteFile(filepath.Join(dockerCfgDir, "config.json"), cfg, 0o600); err != nil {
		t.Fatalf("write config.json: %v", err)
	}
	sum := sha256.Sum256([]byte(contextName))
	metaDir := filepath.Join(dockerCfgDir, "contexts", "meta", hex.EncodeToString(sum[:]))
	if err := os.MkdirAll(metaDir, 0o755); err != nil {
		t.Fatalf("mkdir meta dir: %v", err)
	}
	meta := []byte(`{"Endpoints":{"docker":{"Host":"` + host + `"}}}`)
	if err := os.WriteFile(filepath.Join(metaDir, "meta.json"), meta, 0o600); err != nil {
		t.Fatalf("write meta.json: %v", err)
	}
}

// shortTempDir returns a tempdir under /tmp with a short prefix. macOS limits
// unix socket paths to 104 bytes, and t.TempDir() includes the test name —
// long names easily blow the budget.
func shortTempDir(t *testing.T) string {
	t.Helper()
	base := "/tmp"
	if _, err := os.Stat(base); err != nil {
		base = os.TempDir() //nolint:usetesting // deliberately short: t.TempDir embeds the test name and blows the 104-byte socket budget
	}
	dir, err := os.MkdirTemp(base, "gctl") //nolint:usetesting // see above
	if err != nil {
		t.Fatalf("mktemp: %v", err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	return dir
}

// serveUnixSocket binds a unix listener at path and serves /_ping (200) plus
// a stub /version response so probeSocket and queryVersion both succeed.
func serveUnixSocket(t *testing.T, path string) {
	t.Helper()
	l, err := net.Listen("unix", path)
	if err != nil {
		t.Fatalf("listen unix %q: %v (path may exceed OS socket length limit)", path, err)
	}
	t.Cleanup(func() { _ = l.Close() })
	mux := http.NewServeMux()
	mux.HandleFunc("/_ping", func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
	})
	mux.HandleFunc("/version", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"Version":"27.0.0","Components":[{"Name":"Engine"}]}`))
	})
	srv := &http.Server{Handler: mux, ReadHeaderTimeout: 2 * time.Second}
	t.Cleanup(func() { _ = srv.Close() })
	go func() { _ = srv.Serve(l) }()
}

func TestProbeSocket_DanglingSymlink(t *testing.T) {
	dir := t.TempDir()
	link := filepath.Join(dir, "s")
	if err := os.Symlink(filepath.Join(dir, "missing"), link); err != nil {
		t.Fatalf("symlink: %v", err)
	}
	if probeSocket(link) {
		t.Fatalf("probeSocket on dangling symlink should be false")
	}
}

func TestProbeSocket_RealSocket(t *testing.T) {
	sock := filepath.Join(shortTempDir(t), "s")
	serveUnixSocket(t, sock)
	if !probeSocket(sock) {
		t.Fatalf("probeSocket on live unix socket should be true")
	}
}

func TestProbeSocket_NonSocket(t *testing.T) {
	f := filepath.Join(t.TempDir(), "s")
	if err := os.WriteFile(f, []byte("not a socket"), 0o600); err != nil {
		t.Fatalf("write file: %v", err)
	}
	if probeSocket(f) {
		t.Fatalf("probeSocket on regular file should be false")
	}
}

func TestResolveDockerContext_MissingConfig(t *testing.T) {
	t.Setenv("DOCKER_CONFIG", t.TempDir())
	got, err := resolveDockerContext()
	if err != nil || got != "" {
		t.Fatalf("missing config: got (%q, %v), want (\"\", nil)", got, err)
	}
}

func TestResolveDockerContext_EmptyCurrentContext(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("DOCKER_CONFIG", dir)
	if err := os.WriteFile(filepath.Join(dir, "config.json"), []byte(`{}`), 0o600); err != nil {
		t.Fatalf("write: %v", err)
	}
	got, err := resolveDockerContext()
	if err != nil || got != "" {
		t.Fatalf("empty currentContext: got (%q, %v), want (\"\", nil)", got, err)
	}
}

func TestResolveDockerContext_DefaultContext(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("DOCKER_CONFIG", dir)
	if err := os.WriteFile(filepath.Join(dir, "config.json"), []byte(`{"currentContext":"default"}`), 0o600); err != nil {
		t.Fatalf("write: %v", err)
	}
	got, err := resolveDockerContext()
	if err != nil || got != "" {
		t.Fatalf("default context: got (%q, %v), want (\"\", nil)", got, err)
	}
}

func TestResolveDockerContext_MissingMeta(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("DOCKER_CONFIG", dir)
	if err := os.WriteFile(filepath.Join(dir, "config.json"), []byte(`{"currentContext":"ghost"}`), 0o600); err != nil {
		t.Fatalf("write: %v", err)
	}
	got, err := resolveDockerContext()
	if err != nil || got != "" {
		t.Fatalf("missing meta: got (%q, %v), want (\"\", nil)", got, err)
	}
}

func TestResolveDockerContext_TcpEndpointSkipped(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("DOCKER_CONFIG", dir)
	writeDockerContext(t, dir, "remote", "tcp://example.com:2375")
	got, err := resolveDockerContext()
	if err != nil || got != "" {
		t.Fatalf("tcp endpoint: got (%q, %v), want (\"\", nil)", got, err)
	}
}

func TestResolveDockerContext_UnixEndpoint(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("DOCKER_CONFIG", dir)
	writeDockerContext(t, dir, "orbstack", "unix:///Users/foo/.orbstack/run/docker.sock")
	got, err := resolveDockerContext()
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if got != "/Users/foo/.orbstack/run/docker.sock" {
		t.Fatalf("got %q, want /Users/foo/.orbstack/run/docker.sock", got)
	}
}

// TestAutoDetect_ContextWinsOverDanglingDefault reproduces the OrbStack /
// Colima / Rancher Desktop failure: DOCKER_HOST unset, the system default
// socket is a dangling symlink, but the active Docker context points at a
// live unix socket. autoDetect must use the context endpoint.
func TestAutoDetect_ContextWinsOverDanglingDefault(t *testing.T) {
	t.Setenv("DOCKER_HOST", "")
	t.Setenv("CONTAINER_HOST", "")

	// Live unix socket serving /_ping and /version.
	sock := filepath.Join(shortTempDir(t), "s")
	serveUnixSocket(t, sock)

	// Docker config + meta pointing at the live socket.
	dockerCfg := filepath.Join(t.TempDir(), ".docker")
	t.Setenv("DOCKER_CONFIG", dockerCfg)
	writeDockerContext(t, dockerCfg, "test-orb", "unix://"+sock)

	// Default socket path becomes a dangling symlink.
	danglingDir := shortTempDir(t)
	dangling := filepath.Join(danglingDir, "s")
	if err := os.Symlink(filepath.Join(danglingDir, "missing"), dangling); err != nil {
		t.Fatalf("symlink: %v", err)
	}
	prev := defaultDockerSocketPath
	defaultDockerSocketPath = dangling
	t.Cleanup(func() { defaultDockerSocketPath = prev })

	info, err := autoDetect()
	if err != nil {
		t.Fatalf("autoDetect: %v", err)
	}
	if info.SocketPath != sock {
		t.Fatalf("SocketPath = %q, want %q", info.SocketPath, sock)
	}
	if info.Type != RuntimeDocker {
		t.Fatalf("Type = %q, want %q", info.Type, RuntimeDocker)
	}
}

// setHostOS overrides the OS detection consults. The caller must not use t.Parallel.
func setHostOS(t *testing.T, goos string) {
	t.Helper()
	prev := hostOS
	hostOS = goos
	t.Cleanup(func() { hostOS = prev })
}

// neutralizeDetection clears ambient runtime selection so a test reaches the
// probe it cares about. The caller must not use t.Parallel.
func neutralizeDetection(t *testing.T) {
	t.Helper()
	t.Setenv("DOCKER_HOST", "")
	t.Setenv("CONTAINER_HOST", "")
	t.Setenv("GRIDCTL_RUNTIME", "")
	t.Setenv("DOCKER_CONFIG", t.TempDir())
	t.Setenv("XDG_RUNTIME_DIR", shortTempDir(t))
	prevDocker := defaultDockerSocketPath
	prevRootful := rootfulPodmanSocketPath
	missing := shortTempDir(t)
	defaultDockerSocketPath = filepath.Join(missing, "docker.sock")
	rootfulPodmanSocketPath = filepath.Join(missing, "podman.sock")
	t.Cleanup(func() {
		defaultDockerSocketPath = prevDocker
		rootfulPodmanSocketPath = prevRootful
	})
}

func assertStringSlice(t *testing.T, got, want []string) {
	t.Helper()
	if len(got) != len(want) {
		t.Fatalf("len = %d, want %d\ngot  %q\nwant %q", len(got), len(want), got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("socket[%d] = %q, want %q\ngot  %q\nwant %q", i, got[i], want[i], got, want)
		}
	}
}

func writeExecutable(t *testing.T, dir, name string) {
	t.Helper()
	path := filepath.Join(dir, name)
	if err := os.WriteFile(path, []byte("#!/bin/sh\nexit 0\n"), 0o755); err != nil {
		t.Fatalf("write %s: %v", name, err)
	}
}

func TestPodmanSockets_DarwinMachineSocket(t *testing.T) {
	setHostOS(t, "darwin")
	dir := shortTempDir(t)
	// A trailing slash is what macOS TMPDIR looks like. Join must still match.
	t.Setenv("TMPDIR", dir+"/")
	podmanDir := filepath.Join(dir, "podman")
	if err := os.MkdirAll(podmanDir, 0o755); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"zeta-api.sock", "podman-machine-default-api.sock", "ignore.sock"} {
		if err := os.WriteFile(filepath.Join(podmanDir, name), nil, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	xdg := shortTempDir(t)
	t.Setenv("XDG_RUNTIME_DIR", xdg)

	got := podmanSockets()
	want := []string{
		filepath.Join(dir, "podman", "podman-machine-default-api.sock"),
		filepath.Join(dir, "podman", "zeta-api.sock"),
		"/run/podman/podman.sock",
		xdg + "/podman/podman.sock",
	}
	assertStringSlice(t, got, want)
}

func TestPodmanSockets_LinuxUnchanged(t *testing.T) {
	setHostOS(t, "linux")
	dir := shortTempDir(t)
	t.Setenv("TMPDIR", dir)
	podmanDir := filepath.Join(dir, "podman")
	if err := os.MkdirAll(podmanDir, 0o755); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"zeta-api.sock", "podman-machine-default-api.sock"} {
		if err := os.WriteFile(filepath.Join(podmanDir, name), nil, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	xdg := shortTempDir(t)
	t.Setenv("XDG_RUNTIME_DIR", xdg)

	got := podmanSockets()
	want := []string{"/run/podman/podman.sock", xdg + "/podman/podman.sock"}
	assertStringSlice(t, got, want)

	t.Setenv("XDG_RUNTIME_DIR", "")
	got = podmanSockets()
	want = []string{
		"/run/podman/podman.sock",
		fmt.Sprintf("/run/user/%d/podman/podman.sock", os.Getuid()),
	}
	assertStringSlice(t, got, want)
}

func TestAutoDetect_DarwinPodmanMachine(t *testing.T) {
	neutralizeDetection(t)
	setHostOS(t, "darwin")
	dir := shortTempDir(t)
	t.Setenv("TMPDIR", dir)
	sock := filepath.Join(dir, "podman", "podman-machine-default-api.sock")
	if err := os.MkdirAll(filepath.Dir(sock), 0o755); err != nil {
		t.Fatal(err)
	}
	serveUnixSocket(t, sock)

	assertPodmanSocket := func(t *testing.T, info *RuntimeInfo, err error) {
		t.Helper()
		if err != nil {
			t.Fatalf("detect: %v", err)
		}
		if info.SocketPath != sock {
			t.Fatalf("SocketPath = %q, want %q", info.SocketPath, sock)
		}
		if info.Type != RuntimePodman {
			t.Fatalf("Type = %q, want %q", info.Type, RuntimePodman)
		}
		if !info.VMBacked {
			t.Fatal("VMBacked = false, want true")
		}
		if info.HasNetavark {
			t.Fatal("HasNetavark = true, want false")
		}
	}

	info, err := autoDetect()
	assertPodmanSocket(t, info, err)

	info, err = resolveExplicit("podman")
	assertPodmanSocket(t, info, err)

	info, err = DetectRuntime(DetectOptions{Explicit: "podman"})
	assertPodmanSocket(t, info, err)

	t.Setenv("GRIDCTL_RUNTIME", "podman")
	info, err = DetectRuntime(DetectOptions{})
	assertPodmanSocket(t, info, err)
}

func TestAutoDetect_ContainerHost(t *testing.T) {
	neutralizeDetection(t)
	setHostOS(t, "linux")
	dir := shortTempDir(t)
	podmanSock := filepath.Join(dir, "podman.sock")
	dockerSock := filepath.Join(dir, "docker.sock")
	ctxSock := filepath.Join(dir, "ctx.sock")
	serveUnixSocket(t, podmanSock)
	serveUnixSocket(t, dockerSock)
	serveUnixSocket(t, ctxSock)

	t.Setenv("CONTAINER_HOST", "unix://"+podmanSock)
	info, err := autoDetect()
	if err != nil {
		t.Fatalf("CONTAINER_HOST: %v", err)
	}
	if info.Type != RuntimePodman || info.SocketPath != podmanSock {
		t.Fatalf("CONTAINER_HOST selected %+v, want podman at %s", info, podmanSock)
	}
	// Linux must not set VMBacked. An inverted hostOS check, or setting the
	// flag for every Podman result, would silence the Linux netavark warnings.
	if info.VMBacked {
		t.Fatal("VMBacked = true on linux, want false")
	}

	t.Setenv("DOCKER_HOST", "unix://"+dockerSock)
	info, err = autoDetect()
	if err != nil {
		t.Fatalf("DOCKER_HOST: %v", err)
	}
	if info.SocketPath != dockerSock {
		t.Fatalf("DOCKER_HOST SocketPath = %q, want %q", info.SocketPath, dockerSock)
	}

	t.Setenv("DOCKER_HOST", "")
	dockerCfg := filepath.Join(t.TempDir(), ".docker")
	t.Setenv("DOCKER_CONFIG", dockerCfg)
	writeDockerContext(t, dockerCfg, "orb", "unix://"+ctxSock)
	info, err = autoDetect()
	if err != nil {
		t.Fatalf("CONTAINER_HOST over context: %v", err)
	}
	if info.Type != RuntimePodman || info.SocketPath != podmanSock {
		t.Fatalf("context beat CONTAINER_HOST: %+v", info)
	}

	t.Setenv("CONTAINER_HOST", "ssh://core@127.0.0.1:1/run/user/501/podman/podman.sock")
	t.Setenv("DOCKER_CONFIG", t.TempDir())
	info, err = autoDetect()
	if err == nil {
		t.Fatalf("ssh CONTAINER_HOST selected a runtime: %+v", info)
	}
	if !strings.Contains(err.Error(), "no container runtime available") {
		t.Fatalf("ssh CONTAINER_HOST should fall through, got %v", err)
	}
}

func TestResolveExplicit_PodmanContainerHost(t *testing.T) {
	neutralizeDetection(t)
	dir := shortTempDir(t)
	hostSock := filepath.Join(dir, "host.sock")
	machineSock := filepath.Join(dir, "podman", "podman-machine-default-api.sock")
	serveUnixSocket(t, hostSock)
	if err := os.MkdirAll(filepath.Dir(machineSock), 0o755); err != nil {
		t.Fatal(err)
	}
	serveUnixSocket(t, machineSock)
	setHostOS(t, "darwin")
	t.Setenv("TMPDIR", dir)
	t.Setenv("CONTAINER_HOST", "unix://"+hostSock)

	info, err := resolveExplicit("podman")
	if err != nil {
		t.Fatalf("resolveExplicit podman: %v", err)
	}
	if info.Type != RuntimePodman || info.SocketPath != hostSock {
		t.Fatalf("podman selected %+v, want %s", info, hostSock)
	}

	info, err = resolveExplicit("docker")
	if err == nil {
		t.Fatalf("docker resolved %s; CONTAINER_HOST must be ignored", info.SocketPath)
	}
	if strings.Contains(err.Error(), hostSock) || strings.Contains(err.Error(), "CONTAINER_HOST") {
		t.Fatalf("docker error mentions CONTAINER_HOST: %v", err)
	}
}

func TestBuildNoRuntimeError_Darwin(t *testing.T) {
	setHostOS(t, "darwin")
	tmp := shortTempDir(t)
	t.Setenv("TMPDIR", tmp)
	t.Setenv("DOCKER_HOST", "")
	t.Setenv("CONTAINER_HOST", "")
	t.Setenv("DOCKER_CONFIG", t.TempDir())
	t.Setenv("XDG_RUNTIME_DIR", shortTempDir(t))
	prevDocker := defaultDockerSocketPath
	prevRootful := rootfulPodmanSocketPath
	missing := shortTempDir(t)
	defaultDockerSocketPath = filepath.Join(missing, "docker.sock")
	rootfulPodmanSocketPath = filepath.Join(missing, "podman.sock")
	t.Cleanup(func() {
		defaultDockerSocketPath = prevDocker
		rootfulPodmanSocketPath = prevRootful
	})

	binDir := t.TempDir()
	writeExecutable(t, binDir, "podman")
	writeExecutable(t, binDir, "docker")
	t.Setenv("PATH", binDir)

	err := buildNoRuntimeError()
	if err == nil {
		t.Fatal("expected error")
	}
	msg := err.Error()
	if !strings.HasPrefix(msg, "no container runtime available\n") {
		t.Fatalf("first line changed: %q", msg)
	}
	if !strings.Contains(msg, filepath.Join(tmp, "podman")) {
		t.Fatalf("missing machine location: %s", msg)
	}
	if !strings.Contains(msg, "no Podman machine socket found") {
		t.Fatalf("missing empty-glob status: %s", msg)
	}
	if !strings.Contains(msg, "podman machine start") {
		t.Fatalf("missing machine hint: %s", msg)
	}
	if !strings.Contains(msg, "'podman' found in PATH but no API socket found at the checked locations") {
		t.Fatalf("missing absent-socket podman hint: %s", msg)
	}
	if strings.Contains(msg, "'podman' found in PATH but socket not responding") {
		t.Fatalf("absent podman socket reported as not responding: %s", msg)
	}
	if !strings.Contains(msg, "'docker' found in PATH but no API socket found at the checked locations") {
		t.Fatalf("missing absent-socket docker hint: %s", msg)
	}

	// A present file, even one that is not a socket, is "not responding".
	if err := os.WriteFile(rootfulPodmanSocketPath, []byte("stale"), 0o600); err != nil {
		t.Fatal(err)
	}
	msg = buildNoRuntimeError().Error()
	if !strings.Contains(msg, "'podman' found in PATH but socket not responding") {
		t.Fatalf("present podman socket should be not responding: %s", msg)
	}
	if strings.Contains(msg, "'podman' found in PATH but no API socket found") {
		t.Fatalf("present podman socket reported as absent: %s", msg)
	}
}

func TestBuildNoRuntimeError_LinuxNoMachineHint(t *testing.T) {
	setHostOS(t, "linux")
	t.Setenv("CONTAINER_HOST", "")
	t.Setenv("DOCKER_HOST", "")
	msg := buildNoRuntimeError().Error()
	if strings.Contains(msg, "podman machine start") {
		t.Fatalf("linux error includes macOS hint: %s", msg)
	}
	if strings.Contains(msg, "no Podman machine socket found") {
		t.Fatalf("linux error names a machine socket: %s", msg)
	}
	if !strings.HasPrefix(msg, "no container runtime available\n") {
		t.Fatalf("first line changed: %q", msg)
	}

	t.Setenv("DOCKER_HOST", "unix:///tmp/docker.sock")
	t.Setenv("CONTAINER_HOST", "unix:///tmp/podman.sock")
	msg = buildNoRuntimeError().Error()
	dockerAt := strings.Index(msg, "from DOCKER_HOST:")
	containerAt := strings.Index(msg, "from CONTAINER_HOST:")
	if dockerAt < 0 || containerAt < 0 || dockerAt > containerAt {
		t.Fatalf("CONTAINER_HOST should follow DOCKER_HOST:\n%s", msg)
	}
	if !strings.Contains(msg, "  - /tmp/podman.sock (from CONTAINER_HOST:") {
		t.Fatalf("missing CONTAINER_HOST line: %s", msg)
	}
	if strings.Contains(msg, "podman machine start") {
		t.Fatalf("linux error includes macOS hint: %s", msg)
	}

	t.Setenv("CONTAINER_HOST", "ssh://core@127.0.0.1:1/run/user/501/podman/podman.sock")
	msg = buildNoRuntimeError().Error()
	if !strings.Contains(msg, "ssh://core@127.0.0.1:1/run/user/501/podman/podman.sock (from CONTAINER_HOST: non-unix scheme, unsupported)") {
		t.Fatalf("missing non-unix CONTAINER_HOST line: %s", msg)
	}
}

func TestResolveExplicit_PodmanDarwinError(t *testing.T) {
	setHostOS(t, "darwin")
	tmp := shortTempDir(t)
	t.Setenv("TMPDIR", tmp)
	t.Setenv("CONTAINER_HOST", "ssh://core@127.0.0.1:1/run/user/501/podman/podman.sock")
	t.Setenv("XDG_RUNTIME_DIR", shortTempDir(t))
	prev := rootfulPodmanSocketPath
	rootfulPodmanSocketPath = filepath.Join(shortTempDir(t), "missing.sock")
	t.Cleanup(func() { rootfulPodmanSocketPath = prev })

	_, err := resolveExplicit("podman")
	if err == nil {
		t.Fatal("expected error")
	}
	msg := err.Error()
	if !strings.HasPrefix(msg, "podman runtime requested but Podman socket not found or not responding\n") {
		t.Fatalf("first line changed: %q", msg)
	}
	if !strings.Contains(msg, filepath.Join(tmp, "podman")) {
		t.Fatalf("missing machine location: %s", msg)
	}
	if !strings.Contains(msg, "podman machine start") {
		t.Fatalf("missing machine hint: %s", msg)
	}
	if !strings.Contains(msg, "from CONTAINER_HOST: non-unix scheme, unsupported") {
		t.Fatalf("missing CONTAINER_HOST line: %s", msg)
	}
}

func TestResolveExplicit_PodmanLinuxErrorUnchanged(t *testing.T) {
	setHostOS(t, "linux")
	t.Setenv("CONTAINER_HOST", "")
	xdg := shortTempDir(t)
	t.Setenv("XDG_RUNTIME_DIR", xdg)
	prev := rootfulPodmanSocketPath
	rootfulPodmanSocketPath = filepath.Join(shortTempDir(t), "missing.sock")
	t.Cleanup(func() { rootfulPodmanSocketPath = prev })

	_, err := resolveExplicit("podman")
	want := "podman runtime requested but Podman socket not found or not responding\n\nChecked:\n  - " +
		rootfulPodmanSocketPath + "\n  - " + xdg + "/podman/podman.sock\n\nInstall Podman: https://podman.io/getting-started/installation"
	if err == nil || err.Error() != want {
		t.Fatalf("got %v\nwant %s", err, want)
	}
}

func TestAutoDetect_DarwinStaleDefaultMachineSocket(t *testing.T) {
	neutralizeDetection(t)
	setHostOS(t, "darwin")
	dir := shortTempDir(t)
	t.Setenv("TMPDIR", dir)
	podmanDir := filepath.Join(dir, "podman")
	if err := os.MkdirAll(podmanDir, 0o755); err != nil {
		t.Fatal(err)
	}
	stale := filepath.Join(podmanDir, "podman-machine-default-api.sock")
	leaveUnresponsiveSocket(t, stale)
	if probeSocket(stale) {
		t.Fatal("stale default socket answered /_ping")
	}
	zeta := filepath.Join(podmanDir, "zeta-api.sock")
	serveUnixSocket(t, zeta)

	info, err := autoDetect()
	if err != nil {
		t.Fatalf("autoDetect: %v", err)
	}
	if info.SocketPath != zeta || info.Type != RuntimePodman {
		t.Fatalf("autoDetect = %+v, want podman at %s", info, zeta)
	}
	info, err = resolveExplicit("podman")
	if err != nil {
		t.Fatalf("resolveExplicit: %v", err)
	}
	if info.SocketPath != zeta || info.Type != RuntimePodman {
		t.Fatalf("resolveExplicit = %+v, want podman at %s", info, zeta)
	}
}

// leaveUnresponsiveSocket leaves a socket file that does not answer /_ping.
// If closing the listener removes the file, a regular file is left instead.
func leaveUnresponsiveSocket(t *testing.T, path string) {
	t.Helper()
	ln, err := net.Listen("unix", path)
	if err != nil {
		t.Fatalf("listen %s: %v", path, err)
	}
	if err := ln.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(path); err != nil {
		if err := os.WriteFile(path, []byte("stale"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
}
