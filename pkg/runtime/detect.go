package runtime

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"time"
)

// defaultDockerSocketPath is the canonical Unix-domain socket path probed when
// no DOCKER_HOST is set and no Docker CLI context resolves. Exposed as a var
// only so the regression test can simulate a dangling default symlink without
// touching the real /var/run/docker.sock.
var defaultDockerSocketPath = "/var/run/docker.sock"

// hostOS is the operating system runtime detection runs on. Exposed as a var
// only so tests can simulate a macOS Podman machine without a Darwin host.
var hostOS = runtime.GOOS

// rootfulPodmanSocketPath is the rootful Podman socket. Exposed as a var only
// so tests can point it at a missing path without touching the host socket.
var rootfulPodmanSocketPath = "/run/podman/podman.sock"

const (
	defaultPodmanMachineSocket = "podman-machine-default-api.sock"
	podmanMachineStartHint     = "On macOS, start the Podman machine with 'podman machine start', or set CONTAINER_HOST=unix://$(podman machine inspect --format '{{.ConnectionInfo.PodmanSocket.Path}}')."
)

// RuntimeType identifies the container runtime.
type RuntimeType string

const (
	RuntimeDocker RuntimeType = "docker"
	RuntimePodman RuntimeType = "podman"
)

// RuntimeInfo holds detected runtime configuration.
type RuntimeInfo struct {
	Type           RuntimeType
	SocketPath     string
	HostAlias      string // "host.docker.internal" or "host.containers.internal"
	Version        string // Runtime version for feature gating
	SELinux        bool   // Whether SELinux is enforcing
	HasNetavark    bool   // Whether netavark is available (rootless inter-container networking)
	HasAardvarkDNS bool   // Whether aardvark-dns is available (inter-container DNS resolution)
	VMBacked       bool   // Podman reached through a machine VM; host-side networking binaries are not observable
}

// DetectOptions configures runtime detection.
type DetectOptions struct {
	Explicit string // Value from --runtime flag or GRIDCTL_RUNTIME env var
}

// DetectRuntime probes for an available container runtime.
// An explicit selection (--runtime or GRIDCTL_RUNTIME) wins. Otherwise the
// order is DOCKER_HOST, CONTAINER_HOST, the active Docker CLI context, the
// default Docker socket, and Podman sockets. Explicit Podman tries
// CONTAINER_HOST first, then the Podman sockets.
func DetectRuntime(opts DetectOptions) (*RuntimeInfo, error) {
	// Explicit selection via --runtime flag or GRIDCTL_RUNTIME env var
	if opts.Explicit != "" {
		return resolveExplicit(opts.Explicit)
	}

	// Check GRIDCTL_RUNTIME env var
	if envRT := os.Getenv("GRIDCTL_RUNTIME"); envRT != "" {
		return resolveExplicit(envRT)
	}

	// Auto-detect
	return autoDetect()
}

// resolveExplicit resolves an explicitly requested runtime.
func resolveExplicit(requested string) (*RuntimeInfo, error) {
	rt := RuntimeType(strings.ToLower(requested))
	switch rt {
	case RuntimeDocker:
		// Try DOCKER_HOST, then the active Docker CLI context, then the default socket
		if host := os.Getenv("DOCKER_HOST"); host != "" {
			socketPath := extractSocketPath(host)
			if socketPath != "" && probeSocket(socketPath) {
				return buildRuntimeInfo(RuntimeDocker, socketPath)
			}
		}
		if ctxSocket, _ := resolveDockerContext(); ctxSocket != "" && probeSocket(ctxSocket) {
			return buildRuntimeInfo(RuntimeDocker, ctxSocket)
		}
		if probeSocket(defaultDockerSocketPath) {
			return buildRuntimeInfo(RuntimeDocker, defaultDockerSocketPath)
		}
		return nil, fmt.Errorf("docker runtime requested but Docker socket not found or not responding\n\nChecked:\n  - %s\n\nInstall Docker: https://docs.docker.com/get-docker/", defaultDockerSocketPath)

	case RuntimePodman:
		// CONTAINER_HOST first. Non-unix schemes and dead sockets fall through.
		if socketPath := containerHostSocket(); socketPath != "" {
			return buildRuntimeInfo(RuntimePodman, socketPath)
		}
		sockets := podmanSockets()
		for _, s := range sockets {
			if probeSocket(s) {
				return buildRuntimeInfo(RuntimePodman, s)
			}
		}
		return nil, explicitPodmanError()

	default:
		return nil, fmt.Errorf("unknown runtime %q: must be 'docker' or 'podman'", requested)
	}
}

// autoDetect probes sockets in priority order:
//  1. DOCKER_HOST env var (if set)
//  2. CONTAINER_HOST env var (unix endpoint only, treated as Podman)
//  3. Active Docker CLI context (unix endpoint only)
//  4. Default Docker socket (/var/run/docker.sock)
//  5. Podman sockets (on macOS, machine API sockets under the temp directory first)
//
// Step three mirrors the Docker CLI's own resolution order so gridctl works on
// context-based setups like OrbStack, Colima, and Rancher Desktop without the
// user having to export DOCKER_HOST.
func autoDetect() (*RuntimeInfo, error) {
	// 1. DOCKER_HOST (if set)
	if host := os.Getenv("DOCKER_HOST"); host != "" {
		socketPath := extractSocketPath(host)
		if socketPath != "" && probeSocket(socketPath) {
			rt := detectTypeFromSocket(socketPath)
			return buildRuntimeInfo(rt, socketPath)
		}
	}

	// 2. CONTAINER_HOST (unix endpoint only). Non-unix schemes and dead
	// sockets fall through, as DOCKER_HOST does. The endpoint is Podman
	// by source; the version response is not inspected.
	if socketPath := containerHostSocket(); socketPath != "" {
		return buildRuntimeInfo(RuntimePodman, socketPath)
	}

	// 3. Active Docker CLI context
	if ctxSocket, _ := resolveDockerContext(); ctxSocket != "" && probeSocket(ctxSocket) {
		rt := detectTypeFromSocket(ctxSocket)
		return buildRuntimeInfo(rt, ctxSocket)
	}

	// 4. Docker default socket
	if probeSocket(defaultDockerSocketPath) {
		return buildRuntimeInfo(RuntimeDocker, defaultDockerSocketPath)
	}

	// 5. Podman sockets
	for _, s := range podmanSockets() {
		if probeSocket(s) {
			return buildRuntimeInfo(RuntimePodman, s)
		}
	}

	return nil, buildNoRuntimeError()
}

// containerHostSocket returns a live unix socket from CONTAINER_HOST.
// Non-unix schemes and dead sockets return "" so detection falls through.
func containerHostSocket() string {
	host := os.Getenv("CONTAINER_HOST")
	if host == "" {
		return ""
	}
	socketPath := extractSocketPath(host)
	if socketPath != "" && probeSocket(socketPath) {
		return socketPath
	}
	return ""
}

// podmanSockets returns Podman socket paths to check.
func podmanSockets() []string {
	var sockets []string
	if hostOS == "darwin" {
		sockets = append(sockets, podmanMachineSockets()...)
	}
	// Rootful Podman
	sockets = append(sockets, rootfulPodmanSocketPath)
	// Rootless Podman (user socket)
	if xdg := os.Getenv("XDG_RUNTIME_DIR"); xdg != "" {
		sockets = append(sockets, xdg+"/podman/podman.sock")
	} else {
		// Common default for rootless
		sockets = append(sockets, fmt.Sprintf("/run/user/%d/podman/podman.sock", os.Getuid()))
	}
	return sockets
}

// podmanMachineSocketPattern is the macOS Podman machine API socket glob.
// filepath.Join cleans a trailing slash on TMPDIR.
func podmanMachineSocketPattern() string {
	return filepath.Join(os.TempDir(), "podman", "*-api.sock")
}

// podmanMachineSockets returns Podman machine API sockets in the temp
// directory on darwin, and nil on every other OS. A glob error is treated
// as no candidates. The default machine is ordered first; the rest stay sorted.
func podmanMachineSockets() []string {
	if hostOS != "darwin" {
		return nil
	}
	matches, err := filepath.Glob(podmanMachineSocketPattern())
	if err != nil || len(matches) == 0 {
		return nil
	}
	sort.Strings(matches)
	for i, match := range matches {
		if filepath.Base(match) != defaultPodmanMachineSocket {
			continue
		}
		if i == 0 {
			return matches
		}
		ordered := make([]string, 0, len(matches))
		ordered = append(ordered, match)
		ordered = append(ordered, matches[:i]...)
		ordered = append(ordered, matches[i+1:]...)
		return ordered
	}
	return matches
}

// probeSocket checks if a Unix socket exists and responds to HTTP pings.
func probeSocket(socketPath string) bool {
	// Check socket file exists
	fi, err := os.Stat(socketPath)
	if err != nil || fi.Mode()&os.ModeSocket == 0 {
		return false
	}

	// Ping the API
	client := &http.Client{
		Timeout: 2 * time.Second,
		Transport: &http.Transport{
			DialContext: func(_ context.Context, _, _ string) (net.Conn, error) {
				return net.DialTimeout("unix", socketPath, 2*time.Second)
			},
		},
	}
	resp, err := client.Get("http://localhost/_ping")
	if err != nil {
		return false
	}
	resp.Body.Close()
	return resp.StatusCode == http.StatusOK
}

// extractSocketPath extracts a Unix socket path from a DOCKER_HOST value.
func extractSocketPath(host string) string {
	if strings.HasPrefix(host, "unix://") {
		return strings.TrimPrefix(host, "unix://")
	}
	return ""
}

// resolveDockerContext returns the unix socket path of the active Docker CLI
// context, or "" if no context is active or its endpoint is not a unix socket.
// It reads $DOCKER_CONFIG (or ~/.docker) for config.json and the SHA-256-keyed
// meta.json that Docker stores per context.
//
// The function fails closed: any error reading or parsing user files returns
// ("", nil) so detection falls through to the next probe rather than aborting
// because of an unrelated config glitch. The (string, error) signature is
// retained for future callers that want to distinguish failure modes.
func resolveDockerContext() (string, error) {
	dir := os.Getenv("DOCKER_CONFIG")
	if dir == "" {
		// Deliberately the real OS home, not state.Home(): ~/.docker is
		// machine-level Docker state, not gridctl state, and must not
		// move under GRIDCTL_HOME (see pkg/state/homeguard_test.go).
		home, err := os.UserHomeDir()
		if err != nil {
			return "", nil
		}
		dir = filepath.Join(home, ".docker")
	}

	cfgBytes, err := os.ReadFile(filepath.Join(dir, "config.json"))
	if err != nil {
		return "", nil
	}
	var cfg struct {
		CurrentContext string `json:"currentContext"`
	}
	if err := json.Unmarshal(cfgBytes, &cfg); err != nil {
		return "", nil
	}
	// "default" is Docker's builtin context (always /var/run/docker.sock); it
	// has no meta file. Empty means no context selected.
	if cfg.CurrentContext == "" || cfg.CurrentContext == "default" {
		return "", nil
	}

	sum := sha256.Sum256([]byte(cfg.CurrentContext))
	metaPath := filepath.Join(dir, "contexts", "meta", hex.EncodeToString(sum[:]), "meta.json")
	metaBytes, err := os.ReadFile(metaPath)
	if err != nil {
		return "", nil
	}
	var meta struct {
		Endpoints struct {
			Docker struct {
				Host string `json:"Host"`
			} `json:"docker"`
		} `json:"Endpoints"`
	}
	if err := json.Unmarshal(metaBytes, &meta); err != nil {
		return "", nil
	}
	// extractSocketPath returns "" for non-unix schemes (tcp://, ssh://, npipe://),
	// which intentionally skips them — supporting those is out of scope here.
	return extractSocketPath(meta.Endpoints.Docker.Host), nil
}

// socketStatus classifies why a socket path is unusable, for richer error
// messages. Distinguishes "not present", "dangling symlink (target missing)",
// "not a socket", and "present but not responding".
func socketStatus(path string) string {
	li, err := os.Lstat(path)
	if err != nil {
		return "not present"
	}
	if li.Mode()&os.ModeSymlink != 0 {
		if _, err := os.Stat(path); err != nil {
			return "dangling symlink (target missing)"
		}
	}
	fi, err := os.Stat(path)
	if err != nil {
		return "not present"
	}
	if fi.Mode()&os.ModeSocket == 0 {
		return "not a socket"
	}
	return "present but not responding"
}

// detectTypeFromSocket queries the version endpoint to determine runtime type.
func detectTypeFromSocket(socketPath string) RuntimeType {
	client := &http.Client{
		Timeout: 2 * time.Second,
		Transport: &http.Transport{
			DialContext: func(_ context.Context, _, _ string) (net.Conn, error) {
				return net.DialTimeout("unix", socketPath, 2*time.Second)
			},
		},
	}
	resp, err := client.Get("http://localhost/version")
	if err != nil {
		return RuntimeDocker // Default assumption
	}
	defer resp.Body.Close()

	buf := make([]byte, 4096)
	n, _ := resp.Body.Read(buf)
	body := string(buf[:n])

	if strings.Contains(strings.ToLower(body), "podman") {
		return RuntimePodman
	}
	return RuntimeDocker
}

// buildRuntimeInfo constructs RuntimeInfo with version and platform details.
func buildRuntimeInfo(rt RuntimeType, socketPath string) (*RuntimeInfo, error) {
	info := &RuntimeInfo{
		Type:       rt,
		SocketPath: socketPath,
	}

	// Query version
	info.Version = queryVersion(socketPath)

	// Resolve host alias
	info.HostAlias = resolveHostAlias(rt, info.Version)

	// Detect SELinux (Linux only)
	if runtime.GOOS == "linux" {
		info.SELinux = detectSELinux()
	}

	// A non-Linux Podman socket is a machine VM. The networking binaries
	// live in the guest, so a host probe would report them missing.
	if rt == RuntimePodman && hostOS != "linux" {
		info.VMBacked = true
	} else if rt == RuntimePodman && info.IsRootless() {
		info.HasNetavark = detectNetavark()
		info.HasAardvarkDNS = detectAardvarkDNS()
	}

	return info, nil
}

// queryVersion gets the runtime version from the API.
func queryVersion(socketPath string) string {
	client := &http.Client{
		Timeout: 2 * time.Second,
		Transport: &http.Transport{
			DialContext: func(_ context.Context, _, _ string) (net.Conn, error) {
				return net.DialTimeout("unix", socketPath, 2*time.Second)
			},
		},
	}
	resp, err := client.Get("http://localhost/version")
	if err != nil {
		return ""
	}
	defer resp.Body.Close()

	buf := make([]byte, 4096)
	n, _ := resp.Body.Read(buf)
	body := string(buf[:n])

	// Extract version from JSON response
	re := regexp.MustCompile(`"Version"\s*:\s*"([^"]+)"`)
	if matches := re.FindStringSubmatch(body); len(matches) > 1 {
		return matches[1]
	}
	return ""
}

// resolveHostAlias determines the correct host alias for container-to-host communication.
func resolveHostAlias(rt RuntimeType, version string) string {
	if rt == RuntimeDocker {
		return "host.docker.internal"
	}
	// Podman 4.7+ supports host.containers.internal
	if compareSemver(version, "4.7.0") >= 0 {
		return "host.containers.internal"
	}
	// Older Podman: use Docker-compatible alias (supported as compatibility shim)
	return "host.docker.internal"
}

// detectNetavark checks if netavark is available for rootless bridge networking.
func detectNetavark() bool {
	if _, err := exec.LookPath("netavark"); err == nil {
		return true
	}
	for _, p := range []string{"/usr/libexec/podman/netavark", "/usr/lib/podman/netavark"} {
		if _, err := os.Stat(p); err == nil {
			return true
		}
	}
	return false
}

// detectAardvarkDNS checks if aardvark-dns is available for inter-container DNS.
func detectAardvarkDNS() bool {
	if _, err := exec.LookPath("aardvark-dns"); err == nil {
		return true
	}
	for _, p := range []string{"/usr/libexec/podman/aardvark-dns", "/usr/lib/podman/aardvark-dns"} {
		if _, err := os.Stat(p); err == nil {
			return true
		}
	}
	return false
}

// detectSELinux checks if SELinux is in enforcing mode.
func detectSELinux() bool {
	// Check /sys/fs/selinux/enforce
	data, err := os.ReadFile("/sys/fs/selinux/enforce")
	if err == nil {
		return strings.TrimSpace(string(data)) == "1"
	}
	// Fallback to getenforce command
	out, err := exec.Command("getenforce").Output()
	if err == nil {
		return strings.TrimSpace(string(out)) == "Enforcing"
	}
	return false
}

// ApplyVolumeLabels appends :Z to volume mounts when Podman + SELinux.
func ApplyVolumeLabels(volumes []string, info *RuntimeInfo) []string {
	if info == nil || info.Type != RuntimePodman || !info.SELinux {
		return volumes
	}
	result := make([]string, len(volumes))
	for i, v := range volumes {
		parts := strings.Split(v, ":")
		// Only add :Z if no SELinux label already present
		if len(parts) == 2 {
			result[i] = v + ":Z"
		} else if len(parts) >= 3 {
			lastPart := strings.ToLower(parts[len(parts)-1])
			if lastPart == "z" || lastPart == "Z" {
				result[i] = v // Already has label
			} else {
				result[i] = v + ",Z"
			}
		} else {
			result[i] = v
		}
	}
	return result
}

// compareSemver compares two semver strings. Returns -1, 0, or 1.
func compareSemver(a, b string) int {
	aParts := parseSemver(a)
	bParts := parseSemver(b)
	for i := 0; i < 3; i++ {
		if aParts[i] < bParts[i] {
			return -1
		}
		if aParts[i] > bParts[i] {
			return 1
		}
	}
	return 0
}

// parseSemver extracts major.minor.patch from a version string.
func parseSemver(v string) [3]int {
	var parts [3]int
	re := regexp.MustCompile(`^v?(\d+)(?:\.(\d+))?(?:\.(\d+))?`)
	matches := re.FindStringSubmatch(v)
	if len(matches) < 2 {
		return parts
	}
	for i := 1; i < len(matches) && i <= 3; i++ {
		if matches[i] != "" {
			n, _ := strconv.Atoi(matches[i])
			parts[i-1] = n
		}
	}
	return parts
}

// DockerHost returns the DOCKER_HOST value for connecting to this runtime.
func (info *RuntimeInfo) DockerHost() string {
	return "unix://" + info.SocketPath
}

// HostAliasHostname returns just the hostname part of the host alias.
func (info *RuntimeInfo) HostAliasHostname() string {
	return info.HostAlias
}

// DisplayName returns a human-readable name for the runtime.
func (info *RuntimeInfo) DisplayName() string {
	switch info.Type {
	case RuntimePodman:
		return "podman"
	default:
		return "docker"
	}
}

// CLIName returns the CLI binary name for user-facing messages.
func (info *RuntimeInfo) CLIName() string {
	return string(info.Type)
}

// IsSupportedPodmanVersion returns true if the Podman version supports netavark (4.0+).
func (info *RuntimeInfo) IsSupportedPodmanVersion() bool {
	if info.Type != RuntimePodman {
		return true
	}
	return compareSemver(info.Version, "4.0.0") >= 0
}

// IsRootless returns true if this appears to be a rootless Podman socket.
func (info *RuntimeInfo) IsRootless() bool {
	if info.Type != RuntimePodman {
		return false
	}
	// Rootful socket is at /run/podman/podman.sock
	return !strings.HasPrefix(info.SocketPath, "/run/podman/")
}

// buildNoRuntimeError creates an actionable error when no runtime is found.
func buildNoRuntimeError() error {
	var checked []string
	if host := os.Getenv("DOCKER_HOST"); host != "" {
		checked = append(checked, hostCheckedLine("DOCKER_HOST", host))
	}
	if host := os.Getenv("CONTAINER_HOST"); host != "" {
		checked = append(checked, hostCheckedLine("CONTAINER_HOST", host))
	}
	if ctxSocket, _ := resolveDockerContext(); ctxSocket != "" {
		checked = append(checked, fmt.Sprintf("  - %s (from Docker context: %s)", ctxSocket, socketStatus(ctxSocket)))
	}
	checked = append(checked, fmt.Sprintf("  - %s (%s)", defaultDockerSocketPath, socketStatus(defaultDockerSocketPath)))
	if line, ok := podmanMachineAbsentLine(); ok {
		checked = append(checked, line)
	}
	for _, s := range podmanSockets() {
		checked = append(checked, fmt.Sprintf("  - %s (%s)", s, socketStatus(s)))
	}

	hints := []string{
		binarySocketHint("docker", checkedDockerSockets()),
		binarySocketHint("podman", checkedPodmanSockets()),
	}

	msg := "no container runtime available\n\n"
	msg += "Sockets checked:\n" + strings.Join(checked, "\n") + "\n\n"
	msg += "Diagnostics:\n" + strings.Join(hints, "\n")
	if hostOS == "darwin" {
		if _, err := exec.LookPath("podman"); err == nil {
			msg += "\n\n" + podmanMachineStartHint
		}
	}
	msg += "\n\n"
	msg += "Install Docker: https://docs.docker.com/get-docker/\n"
	msg += "Install Podman: https://podman.io/getting-started/installation"

	return fmt.Errorf("%s", msg)
}

// explicitPodmanError is the --runtime podman failure. Linux text without
// CONTAINER_HOST matches the previous checked list. Darwin adds the
// machine-start hint, and the machine location when the glob is empty.
func explicitPodmanError() error {
	var checked []string
	if host := os.Getenv("CONTAINER_HOST"); host != "" {
		checked = append(checked, hostCheckedLine("CONTAINER_HOST", host))
	}
	if line, ok := podmanMachineAbsentLine(); ok {
		checked = append(checked, line)
	}
	if formatted := formatCheckedSockets(podmanSockets()); formatted != "" {
		checked = append(checked, formatted)
	}
	msg := "podman runtime requested but Podman socket not found or not responding\n\nChecked:\n"
	msg += strings.Join(checked, "\n")
	if hostOS == "darwin" {
		msg += "\n\n" + podmanMachineStartHint
	}
	msg += "\n\nInstall Podman: https://podman.io/getting-started/installation"
	return fmt.Errorf("%s", msg)
}

// hostCheckedLine formats a DOCKER_HOST or CONTAINER_HOST value for the
// sockets-checked list.
func hostCheckedLine(envName, host string) string {
	if sp := extractSocketPath(host); sp != "" {
		return fmt.Sprintf("  - %s (from %s: %s)", sp, envName, socketStatus(sp))
	}
	return "  - " + host + " (from " + envName + ": non-unix scheme, unsupported)"
}

// podmanMachineAbsentLine names the macOS machine-socket location when the
// glob matches nothing. A match is already listed by podmanSockets.
func podmanMachineAbsentLine() (string, bool) {
	if hostOS != "darwin" || len(podmanMachineSockets()) > 0 {
		return "", false
	}
	return fmt.Sprintf("  - %s (no Podman machine socket found)", podmanMachineSocketPattern()), true
}

// checkedDockerSockets is the Docker socket paths already listed in the
// no-runtime error. A non-unix DOCKER_HOST is not a socket path.
func checkedDockerSockets() []string {
	var sockets []string
	if sp := extractSocketPath(os.Getenv("DOCKER_HOST")); sp != "" {
		sockets = append(sockets, sp)
	}
	if ctxSocket, _ := resolveDockerContext(); ctxSocket != "" {
		sockets = append(sockets, ctxSocket)
	}
	sockets = append(sockets, defaultDockerSocketPath)
	return sockets
}

// checkedPodmanSockets is the Podman socket paths already listed in the
// no-runtime error, including a unix CONTAINER_HOST.
func checkedPodmanSockets() []string {
	var sockets []string
	if sp := extractSocketPath(os.Getenv("CONTAINER_HOST")); sp != "" {
		sockets = append(sockets, sp)
	}
	return append(sockets, podmanSockets()...)
}

// binarySocketHint distinguishes a missing API socket from one that exists
// but did not answer. "not responding" is reserved for a path present on disk.
func binarySocketHint(name string, sockets []string) string {
	if _, err := exec.LookPath(name); err != nil {
		return fmt.Sprintf("  - '%s' not found in PATH", name)
	}
	if anySocketPresent(sockets) {
		return fmt.Sprintf("  - '%s' found in PATH but socket not responding", name)
	}
	return fmt.Sprintf("  - '%s' found in PATH but no API socket found at the checked locations", name)
}

func anySocketPresent(sockets []string) bool {
	for _, path := range sockets {
		if _, err := os.Lstat(path); err == nil {
			return true
		}
	}
	return false
}

// formatCheckedSockets formats socket paths for error messages.
func formatCheckedSockets(sockets []string) string {
	var lines []string
	for _, s := range sockets {
		lines = append(lines, "  - "+s)
	}
	return strings.Join(lines, "\n")
}
