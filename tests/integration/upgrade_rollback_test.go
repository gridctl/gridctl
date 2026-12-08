//go:build integration && !windows

package integration

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gridctl/gridctl/pkg/state"
)

// TestUpgradeRollback_RoundTrip builds two race-enabled binaries, upgrades
// the older one through a local release server, and rolls back offline.
// GRIDCTL_UPGRADE_RELEASE_API and GRIDCTL_UPGRADE_DOWNLOAD_BASE are test
// seams read by the upgrade command; they are not a supported configuration.
func TestUpgradeRollback_RoundTrip(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping integration test in short mode")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
	defer cancel()

	dir := t.TempDir()
	// Copy before the swap. The shared build stays on v9.0.1 for later tests.
	oldBin := filepath.Join(dir, "gridctl-old")
	newBin := installVersioned(ctx, t, oldBin)

	home := filepath.Join(dir, "home")
	if err := os.MkdirAll(home, 0o755); err != nil {
		t.Fatal(err)
	}

	stdout, stderr, code := runUpgrade(ctx, t, oldBin, home, "", "", "upgrade", "--rollback", "--yes")
	if code != 2 {
		t.Fatalf("empty rollback exit = %d\nstdout: %s\nstderr: %s", code, stdout, stderr)
	}
	if !strings.Contains(stderr, "nothing retained; run gridctl upgrade first") {
		t.Fatalf("stderr = %s", stderr)
	}
	// A store with no entries is distinct from a missing store: the named
	// tag is absent, rather than "nothing retained".
	versionsDir := filepath.Join(home, ".gridctl", "versions")
	if err := os.MkdirAll(versionsDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(versionsDir, "manifest.json"), []byte("{\"schema_version\":1,\"active\":\"\",\"previous\":\"\",\"entries\":[]}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	stdout, stderr, code = runUpgrade(ctx, t, oldBin, home, "", "", "upgrade", "--rollback", "v0.9.0", "--yes")
	if code != 2 {
		t.Fatalf("absent tag exit = %d\nstdout: %s\nstderr: %s", code, stdout, stderr)
	}
	if !strings.Contains(stderr, "v0.9.0 is not retained") {
		t.Fatalf("stderr = %s", stderr)
	}

	payload, err := os.ReadFile(newBin)
	if err != nil {
		t.Fatal(err)
	}
	var hits hitLog
	srv := httptest.NewServer(releaseHandler(t, "v9.0.2", payload, &hits))
	var closeOnce sync.Once
	closeSrv := func() { closeOnce.Do(srv.Close) }
	t.Cleanup(closeSrv)
	api := srv.URL + "/repos/gridctl/gridctl/releases?per_page=1"
	base := srv.URL + "/gridctl/gridctl/releases/download"

	stdout, stderr, code = runUpgrade(ctx, t, oldBin, home, api, base, "upgrade", "--yes", "--version", "v9.0.2")
	if code != 0 {
		t.Fatalf("upgrade exit = %d\nstdout: %s\nstderr: %s", code, stdout, stderr)
	}
	if !strings.Contains(stdout, "Upgraded gridctl from v9.0.1 to v9.0.2") {
		t.Fatalf("stdout = %s", stdout)
	}
	if !strings.Contains(stdout, "Retained v9.0.1") {
		t.Fatalf("stdout = %s", stdout)
	}
	assertVersion(ctx, t, oldBin, home, "v9.0.2")
	assertManifest(t, home, "v9.0.2", "v9.0.1")
	assertRetainedSchemas(t, home, "v9.0.2")
	assertProbedSchemasMatchBinary(ctx, t, newBin, home, "v9.0.2")

	before := hits.paths()
	if !containsPath(before, "/releases/download/") {
		t.Fatalf("first upgrade did not download: %v", before)
	}
	hits.reset()
	stdout, stderr, code = runUpgrade(ctx, t, oldBin, home, api, base, "upgrade", "--yes", "--version", "v9.0.2")
	if code != 0 {
		t.Fatalf("store hit exit = %d\nstdout: %s\nstderr: %s", code, stdout, stderr)
	}
	if !strings.Contains(stdout, "Using retained v9.0.2 (no download)") {
		t.Fatalf("stdout = %s", stdout)
	}
	for _, path := range hits.paths() {
		if strings.Contains(path, "/releases/download/") {
			t.Fatalf("store hit downloaded %s", path)
		}
	}

	closeSrv()
	stdout, stderr, code = runUpgrade(ctx, t, oldBin, home, api, base, "upgrade", "--rollback", "--yes")
	if code != 0 {
		t.Fatalf("rollback exit = %d\nstdout: %s\nstderr: %s", code, stdout, stderr)
	}
	if !strings.Contains(stdout, "Rolled back gridctl from v9.0.2 to v9.0.1") {
		t.Fatalf("stdout = %s", stdout)
	}
	// The replaced binary is retained with this release's schema advertisement,
	// so a rollback to it is not the unknown-schemas path.
	if strings.Contains(stderr, "compatibility unknown") {
		t.Fatalf("stderr = %s", stderr)
	}
	assertVersion(ctx, t, oldBin, home, "v9.0.1")
	assertManifest(t, home, "v9.0.1", "v9.0.2")
	assertRetainedSchemas(t, home, "v9.0.1")
}

// TestUpgradeRollback_StateAware starts a local-process daemon on the older
// binary, upgrades it, and checks status, rollback --restart, and the two
// hand-bumped refusal files. The children are race-built with distinct
// ldflags versions. No container runtime is required.
func TestUpgradeRollback_StateAware(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping integration test in short mode")
	}
	if mockStdioBin == "" {
		t.Fatal("mock stdio server was not built")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
	defer cancel()

	dir := t.TempDir()
	oldBin, newBin := versionedBins(ctx, t)
	// Each subtest installs over its own copy. A shared path would stay on
	// v9.0.2 after a refused rollback, and the next upgrade would not retain
	// a previous tag.
	pristine, err := os.ReadFile(oldBin)
	if err != nil {
		t.Fatal(err)
	}
	copyOld := func(t *testing.T, home string) string {
		t.Helper()
		bin := filepath.Join(home, "gridctl")
		if err := os.WriteFile(bin, pristine, 0o755); err != nil {
			t.Fatal(err)
		}
		return bin
	}

	t.Run("restart", func(t *testing.T) {
		home := filepath.Join(dir, "restart-home")
		if err := os.MkdirAll(home, 0o755); err != nil {
			t.Fatal(err)
		}
		oldBin := copyOld(t, home)
		t.Setenv("HOME", home)
		t.Setenv("GRIDCTL_HOME", home)
		stack := filepath.Join(dir, "lab.yaml")
		body := fmt.Sprintf("version: \"1\"\nname: lab\nmcp-servers:\n  - name: echo\n    command: [%q]\n", mockStdioBin)
		if err := os.WriteFile(stack, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
		port := freePort(t)
		t.Cleanup(func() {
			cleanupCtx, cleanupCancel := context.WithTimeout(context.Background(), 30*time.Second)
			defer cleanupCancel()
			_, _, _ = runUpgrade(cleanupCtx, t, oldBin, home, "", "", "destroy", "lab")
		})

		stdout, stderr, code := runUpgrade(ctx, t, oldBin, home, "", "", "apply", stack, "--port", strconv.Itoa(port))
		if code != 0 {
			t.Fatalf("apply exit = %d\nstdout: %s\nstderr: %s", code, stdout, stderr)
		}
		st, err := state.Load("lab")
		if err != nil {
			t.Fatal(err)
		}
		if st.BinaryVersion != "v9.0.1" {
			t.Fatalf("binary_version = %q", st.BinaryVersion)
		}
		if !state.IsRunning(st) {
			t.Fatal("daemon is not running")
		}
		firstPID := st.PID

		payload, err := os.ReadFile(newBin)
		if err != nil {
			t.Fatal(err)
		}
		var hits hitLog
		srv := httptest.NewServer(releaseHandler(t, "v9.0.2", payload, &hits))
		defer srv.Close()
		api := srv.URL + "/repos/gridctl/gridctl/releases?per_page=1"
		base := srv.URL + "/gridctl/gridctl/releases/download"
		stdout, stderr, code = runUpgrade(ctx, t, oldBin, home, api, base, "upgrade", "--yes", "--version", "v9.0.2")
		if code != 0 {
			t.Fatalf("upgrade exit = %d\nstdout: %s\nstderr: %s", code, stdout, stderr)
		}
		assertVersion(ctx, t, oldBin, home, "v9.0.2")
		// Refusal subtests need this store, not another upgrade. A second
		// race-instrumented install of the same binary is most of their time.
		saveUpgradeSnapshot(t, home, dir)

		stdout, stderr, code = runUpgrade(ctx, t, oldBin, home, "", "", "status", "--plain")
		if code != 0 {
			t.Fatalf("status exit = %d\nstdout: %s\nstderr: %s", code, stdout, stderr)
		}
		if !strings.Contains(stderr, "warning: lab runs gridctl v9.0.1; this CLI is v9.0.2") {
			t.Fatalf("stderr = %s\nstdout: %s", stderr, stdout)
		}
		stdout, stderr, code = runUpgrade(ctx, t, oldBin, home, "", "", "status", "--json")
		if code != 0 {
			t.Fatalf("status json exit = %d\n%s\n%s", code, stdout, stderr)
		}
		if !strings.Contains(stdout, `"binary_version": "v9.0.1"`) && !strings.Contains(stdout, `"binary_version":"v9.0.1"`) {
			t.Fatalf("status json = %s", stdout)
		}
		if strings.Contains(stderr, "runs gridctl") {
			t.Fatalf("json status printed a version warning: %s", stderr)
		}

		stdout, stderr, code = runUpgrade(ctx, t, oldBin, home, "", "", "upgrade", "--rollback", "--restart", "--yes")
		if code != 0 {
			t.Fatalf("rollback --restart exit = %d\nstdout: %s\nstderr: %s", code, stdout, stderr)
		}
		if !strings.Contains(stdout, "Restarted lab") {
			t.Fatalf("stdout = %s\nstderr: %s", stdout, stderr)
		}
		assertVersion(ctx, t, oldBin, home, "v9.0.1")
		st, err = state.Load("lab")
		if err != nil {
			t.Fatal(err)
		}
		if st.BinaryVersion != "v9.0.1" {
			t.Fatalf("restarted binary_version = %q", st.BinaryVersion)
		}
		if st.PID == firstPID || !state.IsRunning(st) {
			t.Fatalf("daemon was not replaced: pid %d running %v", st.PID, state.IsRunning(st))
		}
	})

	t.Run("project lock", func(t *testing.T) {
		home := filepath.Join(dir, "lock-home")
		if err := os.MkdirAll(home, 0o755); err != nil {
			t.Fatal(err)
		}
		bin := upgradedInstall(ctx, t, home, newBin, copyOld)
		lock := filepath.Join(home, ".gridctl", "project.lock.yaml")
		if err := os.WriteFile(lock, []byte("version: 99\nprojections: []\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		stdout, stderr, code := runUpgrade(ctx, t, bin, home, "", "", "upgrade", "--rollback", "--yes")
		if code != 2 {
			t.Fatalf("lock refusal exit = %d\nstdout: %s\nstderr: %s", code, stdout, stderr)
		}
		if !strings.Contains(stderr, "project.lock.yaml is version 99") || !strings.Contains(stderr, "Rollback to v9.0.1 refused:") {
			t.Fatalf("stderr = %s", stderr)
		}
		assertVersion(ctx, t, bin, home, "v9.0.2")
	})

	t.Run("tool pin", func(t *testing.T) {
		home := filepath.Join(dir, "pin-home")
		if err := os.MkdirAll(home, 0o755); err != nil {
			t.Fatal(err)
		}
		bin := upgradedInstall(ctx, t, home, newBin, copyOld)
		// The pin check follows stack names in daemon state files. A
		// hand-written state file is enough; the process does not need to
		// be running.
		stateDir := filepath.Join(home, ".gridctl", "state")
		if err := os.MkdirAll(stateDir, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(stateDir, "lab.json"), []byte("{\"schema_version\":2,\"stack_name\":\"lab\",\"stack_file\":\"\",\"pid\":0}\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		pinDir := filepath.Join(home, ".gridctl", "pins")
		if err := os.MkdirAll(pinDir, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(pinDir, "lab.json"), []byte("{\"version\":\"9\"}\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		stdout, stderr, code := runUpgrade(ctx, t, bin, home, "", "", "upgrade", "--rollback", "--yes")
		if code != 2 {
			t.Fatalf("pin refusal exit = %d\nstdout: %s\nstderr: %s", code, stdout, stderr)
		}
		if !strings.Contains(stderr, "pins/lab.json is version 9") || !strings.Contains(stderr, "Rollback to v9.0.1 refused:") {
			t.Fatalf("stderr = %s", stderr)
		}
		assertVersion(ctx, t, bin, home, "v9.0.2")
	})

	t.Run("tool pin version 3 against a target that reads 2", func(t *testing.T) {
		home := filepath.Join(dir, "pin-v3-home")
		if err := os.MkdirAll(home, 0o755); err != nil {
			t.Fatal(err)
		}
		bin := upgradedInstall(ctx, t, home, newBin, copyOld)
		// Both binaries come from this source and advertise tool_pins 3;
		// make the retained target read version 2, as rc.10 does.
		manifest := filepath.Join(home, ".gridctl", "versions", "manifest.json")
		data, err := os.ReadFile(manifest)
		if err != nil {
			t.Fatal(err)
		}
		var man map[string]any
		if err := json.Unmarshal(data, &man); err != nil {
			t.Fatal(err)
		}
		for _, raw := range man["entries"].([]any) {
			entry := raw.(map[string]any)
			if schemas, ok := entry["schemas"].(map[string]any); ok && entry["tag"] == "v9.0.1" {
				schemas["tool_pins"] = "2"
			}
		}
		if data, err = json.Marshal(man); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(manifest, data, 0o600); err != nil {
			t.Fatal(err)
		}
		stateDir := filepath.Join(home, ".gridctl", "state")
		if err := os.MkdirAll(stateDir, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(stateDir, "lab.json"), []byte("{\"schema_version\":2,\"stack_name\":\"lab\",\"stack_file\":\"\",\"pid\":0}\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		pinDir := filepath.Join(home, ".gridctl", "pins")
		if err := os.MkdirAll(pinDir, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(pinDir, "lab.json"), []byte("{\"version\":\"3\"}\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		stdout, stderr, code := runUpgrade(ctx, t, bin, home, "", "", "upgrade", "--rollback", "--yes")
		if code != 2 {
			t.Fatalf("pin refusal exit = %d\nstdout: %s\nstderr: %s", code, stdout, stderr)
		}
		if !strings.Contains(stderr, "is version 3") || !strings.Contains(stderr, "reads version 2") {
			t.Fatalf("stderr = %s", stderr)
		}
		assertVersion(ctx, t, bin, home, "v9.0.2")
	})

	t.Run("skill approvals", func(t *testing.T) {
		home := filepath.Join(dir, "approvals-home")
		if err := os.MkdirAll(home, 0o755); err != nil {
			t.Fatal(err)
		}
		bin := upgradedInstall(ctx, t, home, newBin, copyOld)
		stateDir := filepath.Join(home, ".gridctl", "state")
		if err := os.MkdirAll(stateDir, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(stateDir, "lab.json"), []byte("{\"schema_version\":2,\"stack_name\":\"lab\",\"stack_file\":\"\",\"pid\":0}\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		approvalsDir := filepath.Join(home, ".gridctl", "pins", "approvals", "skills")
		if err := os.MkdirAll(approvalsDir, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(approvalsDir, "lab.json"), []byte("{\"version\":\"9\"}\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		stdout, stderr, code := runUpgrade(ctx, t, bin, home, "", "", "upgrade", "--rollback", "--yes")
		if code != 2 {
			t.Fatalf("approvals refusal exit = %d\nstdout: %s\nstderr: %s", code, stdout, stderr)
		}
		if !strings.Contains(stderr, "approvals/skills/lab.json is version 9") || !strings.Contains(stderr, "Rollback to v9.0.1 refused:") {
			t.Fatalf("stderr = %s", stderr)
		}
		assertVersion(ctx, t, bin, home, "v9.0.2")
	})

	// Proposals are stackless: no daemon state file is needed for the check.
	writeNewerProposal := func(t *testing.T, home string) string {
		t.Helper()
		dir := filepath.Join(home, ".gridctl", "proposals")
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
		path := filepath.Join(dir, "p-aaaaaaaaaaaa.json")
		if err := os.WriteFile(path, []byte("{\"id\":\"p-aaaaaaaaaaaa\",\"version\":\"2\"}\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		return path
	}

	t.Run("proposals", func(t *testing.T) {
		home := filepath.Join(dir, "proposals-home")
		bin := upgradedInstall(ctx, t, home, newBin, copyOld)
		path := writeNewerProposal(t, home)
		stdout, stderr, code := runUpgrade(ctx, t, bin, home, "", "", "upgrade", "--rollback", "--yes")
		if code != 2 {
			t.Fatalf("proposal refusal exit = %d\nstdout: %s\nstderr: %s", code, stdout, stderr)
		}
		if !strings.Contains(stderr, path+" is version 2; v9.0.1 reads version 1. Delete or move the proposal file before rolling back.") ||
			!strings.Contains(stderr, "Rollback to v9.0.1 refused:") {
			t.Fatalf("stderr = %s", stderr)
		}
		assertVersion(ctx, t, bin, home, "v9.0.2")

		stdout, stderr, code = runUpgrade(ctx, t, bin, home, "", "", "upgrade", "--rollback", "--yes", "--force")
		if code != 0 {
			t.Fatalf("forced rollback exit = %d\nstdout: %s\nstderr: %s", code, stdout, stderr)
		}
		if !strings.Contains(stderr, "warning: "+path+" is version 2") {
			t.Fatalf("stderr = %s", stderr)
		}
		assertVersion(ctx, t, bin, home, "v9.0.1")
	})

	t.Run("proposals unadvertised", func(t *testing.T) {
		home := filepath.Join(dir, "proposals-unknown-home")
		bin := upgradedInstall(ctx, t, home, newBin, copyOld)
		writeNewerProposal(t, home)
		// An entry retained before proposals existed has no proposals key.
		manifest := filepath.Join(home, ".gridctl", "versions", "manifest.json")
		data, err := os.ReadFile(manifest)
		if err != nil {
			t.Fatal(err)
		}
		var man map[string]any
		if err := json.Unmarshal(data, &man); err != nil {
			t.Fatal(err)
		}
		for _, raw := range man["entries"].([]any) {
			entry := raw.(map[string]any)
			if schemas, ok := entry["schemas"].(map[string]any); ok && entry["tag"] == "v9.0.1" {
				delete(schemas, "proposals")
			}
		}
		data, err = json.Marshal(man)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(manifest, data, 0o600); err != nil {
			t.Fatal(err)
		}
		stdout, stderr, code := runUpgrade(ctx, t, bin, home, "", "", "upgrade", "--rollback", "--yes")
		if code != 0 {
			t.Fatalf("rollback exit = %d\nstdout: %s\nstderr: %s", code, stdout, stderr)
		}
		if n := strings.Count(stderr, "v9.0.1 does not advertise a proposals version"); n != 1 {
			t.Fatalf("want one unadvertised warning, got %d\nstderr: %s", n, stderr)
		}
		assertVersion(ctx, t, bin, home, "v9.0.1")
	})
}

// upgradePair installs newBin over oldBin through a local release server so
// the store's previous tag advertises schemas.
func upgradePair(ctx context.Context, t *testing.T, oldBin, newBin, home string) {
	t.Helper()
	if err := os.MkdirAll(home, 0o755); err != nil {
		t.Fatal(err)
	}
	payload, err := os.ReadFile(newBin)
	if err != nil {
		t.Fatal(err)
	}
	var hits hitLog
	srv := httptest.NewServer(releaseHandler(t, "v9.0.2", payload, &hits))
	defer srv.Close()
	api := srv.URL + "/repos/gridctl/gridctl/releases?per_page=1"
	base := srv.URL + "/gridctl/gridctl/releases/download"
	stdout, stderr, code := runUpgrade(ctx, t, oldBin, home, api, base, "upgrade", "--yes", "--version", "v9.0.2")
	if code != 0 {
		t.Fatalf("upgrade exit = %d\nstdout: %s\nstderr: %s", code, stdout, stderr)
	}
}

func assertRetainedSchemas(t *testing.T, home, tag string) {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(home, ".gridctl", "versions", "manifest.json"))
	if err != nil {
		t.Fatal(err)
	}
	var man struct {
		Entries []struct {
			Tag     string          `json:"tag"`
			Schemas json.RawMessage `json:"schemas"`
		} `json:"entries"`
	}
	if err := json.Unmarshal(data, &man); err != nil {
		t.Fatal(err)
	}
	for _, e := range man.Entries {
		if e.Tag != tag {
			continue
		}
		if len(e.Schemas) == 0 || string(e.Schemas) == "null" {
			t.Fatalf("%s schemas = %s", tag, e.Schemas)
		}
		return
	}
	t.Fatalf("tag %s not in manifest", tag)
}

// assertProbedSchemasMatchBinary checks that a downloaded entry's schemas
// equal that binary's info --json advertisement. The replaced tag is filled
// from in-process constants; this is the subprocess probe path.
func assertProbedSchemasMatchBinary(ctx context.Context, t *testing.T, bin, home, tag string) {
	t.Helper()
	stdout, stderr, code := runUpgrade(ctx, t, bin, home, "", "", "info", "--json")
	if code != 0 {
		t.Fatalf("info --json exit = %d\n%s\n%s", code, stdout, stderr)
	}
	var info struct {
		Schemas *retainedSchemas `json:"schemas"`
	}
	if err := json.Unmarshal([]byte(stdout), &info); err != nil {
		t.Fatal(err)
	}
	if info.Schemas == nil {
		t.Fatal("info --json omitted schemas")
	}
	got := retainedSchemasFor(t, home, tag)
	if *got != *info.Schemas {
		t.Fatalf("retained %s schemas = %+v, info = %+v", tag, *got, *info.Schemas)
	}
}

type retainedSchemas struct {
	DaemonState  int    `json:"daemon_state"`
	ProjectLock  int    `json:"project_lock"`
	ImportLock   int    `json:"import_lock"`
	ToolPins     string `json:"tool_pins"`
	SkillPins    string `json:"skill_pins"`
	PinApprovals string `json:"pin_approvals"`
	ContextPins  string `json:"context_pins"`
	Proposals    string `json:"proposals"`
}

func retainedSchemasFor(t *testing.T, home, tag string) *retainedSchemas {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(home, ".gridctl", "versions", "manifest.json"))
	if err != nil {
		t.Fatal(err)
	}
	var man struct {
		Entries []struct {
			Tag     string           `json:"tag"`
			Schemas *retainedSchemas `json:"schemas"`
		} `json:"entries"`
	}
	if err := json.Unmarshal(data, &man); err != nil {
		t.Fatal(err)
	}
	for _, e := range man.Entries {
		if e.Tag == tag {
			if e.Schemas == nil {
				t.Fatalf("%s schemas are null", tag)
			}
			return e.Schemas
		}
	}
	t.Fatalf("tag %s not in manifest", tag)
	return nil
}

// preFeatureHookCommit is main before hooks projected to any client but
// Claude Code. Its binary reads the same lockfile version and revision, so
// a rollback to it is not refused and it reads OpenCode hook records.
const preFeatureHookCommit = "d2c659e808a557ee2c810f19c38c7fd1a35b692b"

// preCopilotHookCommit is the release with the OpenCode hook target and
// without the Copilot CLI target (v1.0.0-rc.7). It reads Copilot CLI hook
// records with the same lockfile version and revision.
const preCopilotHookCommit = "ebe8af643acf92a1a56f9c54dcab9c74b3a9adf7"

// preAntigravityHookCommit is the last commit with the OpenCode and
// Copilot CLI hook targets and without the Antigravity target. It reads
// Antigravity hook records with the same lockfile version and revision.
const preAntigravityHookCommit = "5e9ae167bb3ee54d599c03584855980833dfc84e"

type pinnedHookBin struct {
	once sync.Once
	bin  string
	err  error
}

var (
	pinnedHookBinsMu sync.Mutex
	pinnedHookBins   = map[string]*pinnedHookBin{}
)

// preFeatureHookBin race-builds the pre-feature commit.
func preFeatureHookBin(ctx context.Context, t *testing.T) string {
	t.Helper()
	return hookBinAt(ctx, t, preFeatureHookCommit)
}

// hookBinAt race-builds commit from a git archive of the repository, once
// per process. A shallow checkout fetches that one commit first.
func hookBinAt(ctx context.Context, t *testing.T, commit string) string {
	t.Helper()
	pinnedHookBinsMu.Lock()
	p := pinnedHookBins[commit]
	if p == nil {
		p = &pinnedHookBin{}
		pinnedHookBins[commit] = p
	}
	pinnedHookBinsMu.Unlock()
	p.once.Do(func() {
		p.bin, p.err = buildHookBinAt(ctx, commit)
	})
	if p.err != nil {
		t.Fatal(p.err)
	}
	return p.bin
}

func buildHookBinAt(ctx context.Context, commit string) (string, error) {
	root, err := filepath.Abs("../..")
	if err != nil {
		return "", err
	}
	git := func(args ...string) ([]byte, error) {
		cmd := exec.CommandContext(ctx, "git", args...)
		cmd.Dir = root
		return cmd.CombinedOutput()
	}
	if _, err := git("cat-file", "-e", commit+"^{commit}"); err != nil {
		if out, ferr := git("fetch", "--no-tags", "--depth=1", "origin", commit); ferr != nil {
			return "", fmt.Errorf("fetching %s: %v\n%s", commit, ferr, out)
		}
	}
	dir, err := sharedTempDir("prefeature")
	if err != nil {
		return "", err
	}
	archive := filepath.Join(dir, "src.tar")
	if out, err := git("archive", "--format=tar", "-o", archive, commit); err != nil {
		return "", fmt.Errorf("archiving %s: %v\n%s", commit, err, out)
	}
	src := filepath.Join(dir, "src")
	if err := os.MkdirAll(src, 0o755); err != nil {
		return "", err
	}
	untar := exec.CommandContext(ctx, "tar", "-xf", archive, "-C", src)
	if out, err := untar.CombinedOutput(); err != nil {
		return "", fmt.Errorf("extracting %s: %v\n%s", archive, err, out)
	}
	bin := filepath.Join(dir, "gridctl-prefeature")
	if err := buildVersionedBin(ctx, src, bin, "v9.0.0"); err != nil {
		return "", err
	}
	// Only the binary is needed for the rest of the run.
	if err := os.Remove(archive); err != nil {
		return "", err
	}
	if err := os.RemoveAll(src); err != nil {
		return "", err
	}
	return bin, nil
}

// TestUpgradeRollback_HookSecondClientRecord runs a pre-feature child
// against a home with an OpenCode hook projection, then the current
// binary again. The older binary cannot delete the plugin or its script
// copy, and its lockfile rewrite does not change behavior after upgrade.
func TestUpgradeRollback_HookSecondClientRecord(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping integration test in short mode")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
	defer cancel()
	oldBin := preFeatureHookBin(ctx, t)
	newBin := hookCLI(t)
	home, _ := openCodeHookHome(t, newBin)

	if rows, code := hookSyncJSON(t, newBin, home, "block-force-push"); code != 0 || len(rows) != 2 {
		t.Fatalf("sync exit %d rows %+v", code, rows)
	}
	plugin := openCodePluginPath(home)
	pluginBytes, err := os.ReadFile(plugin)
	if err != nil {
		t.Fatal(err)
	}

	st, ok := hookStatusJSON(t, oldBin, home, "opencode")
	if !ok || st.State != "drifted" || !strings.HasPrefix(st.Detail, "settings file is not valid JSON or JSONC") {
		t.Fatalf("pre-feature status = %+v (found %v)", st, ok)
	}
	stdout, stderr, _ := runHookCLI(t, oldBin, home, "skill", "project", "unsync", "--kind", "hook", "block-force-push", "--clients", "opencode", "--format", "json")
	var un struct {
		Results []hookSyncDocRow `json:"results"`
	}
	if err := json.Unmarshal([]byte(stdout), &un); err != nil {
		t.Fatalf("decode pre-feature unsync: %v\n%s\n%s", err, stdout, stderr)
	}
	if len(un.Results) != 1 || un.Results[0].Action != "error" || !strings.Contains(stdout, "client is no longer a projection target") {
		t.Fatalf("pre-feature unsync = %s", stdout)
	}
	if got, err := os.ReadFile(plugin); err != nil || string(got) != string(pluginBytes) {
		t.Fatalf("pre-feature binary changed the plugin: %v", err)
	}
	if _, err := os.Stat(filepath.Join(openCodeScriptDir(home), "scripts", "block.sh")); err != nil {
		t.Fatalf("pre-feature binary removed the opencode script copy: %v", err)
	}

	// A pre-feature save stamps every hook entry merge-key with a
	// composite path.
	if stdout, stderr, code := runHookCLI(t, oldBin, home, "skill", "project", "sync", "--kind", "hook", "--clients", "claude-code", "block-force-push"); code != 0 {
		t.Fatalf("pre-feature sync exit %d\n%s\n%s", code, stdout, stderr)
	}
	lock, err := os.ReadFile(filepath.Join(home, ".gridctl", "project.lock.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(lock), "dedicated-file") || !strings.Contains(string(lock), plugin+"#hooks/block-force-push") {
		t.Fatalf("pre-feature binary did not rewrite the entry:\n%s", lock)
	}

	for _, client := range []string{"opencode", "claude-code"} {
		if st, ok := hookStatusJSON(t, newBin, home, client); !ok || st.State != "in-sync" {
			t.Fatalf("re-upgraded %s status = %+v (found %v)", client, st, ok)
		}
	}
	if rows, code := hookSyncJSON(t, newBin, home, "--clients", "opencode", "block-force-push"); code != 0 || rows[0].Action != "unchanged" {
		t.Fatalf("re-upgraded sync exit %d rows %+v", code, rows)
	}
	lock, err = os.ReadFile(filepath.Join(home, ".gridctl", "project.lock.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(lock), "channel: dedicated-file") || !strings.Contains(string(lock), "path: "+plugin+"\n") {
		t.Fatalf("current binary did not restore the entry:\n%s", lock)
	}
	if un := hookUnsyncJSON(t, newBin, home, "--clients", "opencode"); len(un) != 1 || un[0].Action != "removed" {
		t.Fatalf("re-upgraded unsync = %+v", un)
	}
	if _, err := os.Stat(openCodeScriptDir(home)); !os.IsNotExist(err) {
		t.Fatalf("opencode script copy remains: %v", err)
	}
}

// TestUpgradeRollback_HookCopilotRecord runs a binary without the Copilot
// CLI target (the pre-feature commit and v1.0.0-rc.7) against a home with
// a Copilot CLI hook projection, then the current binary again. The older
// binary reads the hook file as a settings file with no recorded groups,
// refuses to unsync it, never deletes the file or its script copy, and its
// lockfile rewrite does not change behavior after upgrade.
func TestUpgradeRollback_HookCopilotRecord(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping integration test in short mode")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Minute)
	defer cancel()
	newBin := hookCLI(t)
	for _, commit := range []string{preFeatureHookCommit, preCopilotHookCommit} {
		t.Run(commit[:7], func(t *testing.T) {
			oldBin := hookBinAt(ctx, t, commit)
			home, _ := copilotHookHome(t, newBin)

			if rows, code := hookSyncJSON(t, newBin, home, "block-force-push"); code != 0 || len(rows) != 2 {
				t.Fatalf("sync exit %d rows %+v", code, rows)
			}
			file := copilotFilePath(home)
			fileBytes, err := os.ReadFile(file)
			if err != nil {
				t.Fatal(err)
			}

			st, ok := hookStatusJSON(t, oldBin, home, "copilot")
			if !ok || st.State != "target-missing" || !strings.HasPrefix(st.Detail, "the recorded groups were removed from the settings file") {
				t.Fatalf("older status = %+v (found %v)", st, ok)
			}
			stdout, stderr, _ := runHookCLI(t, oldBin, home, "skill", "project", "unsync", "--kind", "hook", "block-force-push", "--clients", "copilot", "--format", "json")
			var un struct {
				Results []hookSyncDocRow `json:"results"`
			}
			if err := json.Unmarshal([]byte(stdout), &un); err != nil {
				t.Fatalf("decode older unsync: %v\n%s\n%s", err, stdout, stderr)
			}
			if len(un.Results) != 1 || un.Results[0].Action != "error" || !strings.Contains(stdout, "client is no longer a projection target") {
				t.Fatalf("older unsync = %s", stdout)
			}
			if got, err := os.ReadFile(file); err != nil || string(got) != string(fileBytes) {
				t.Fatalf("older binary changed the hook file: %v", err)
			}
			if _, err := os.Stat(filepath.Join(copilotScriptDir(home), "scripts", "block.sh")); err != nil {
				t.Fatalf("older binary removed the copilot script copy: %v", err)
			}

			// The older binary's next save rewrites every hook entry.
			if stdout, stderr, code := runHookCLI(t, oldBin, home, "skill", "project", "sync", "--kind", "hook", "--clients", "claude-code", "block-force-push"); code != 0 {
				t.Fatalf("older sync exit %d\n%s\n%s", code, stdout, stderr)
			}

			for _, client := range []string{"copilot", "claude-code"} {
				if st, ok := hookStatusJSON(t, newBin, home, client); !ok || st.State != "in-sync" {
					t.Fatalf("re-upgraded %s status = %+v (found %v)", client, st, ok)
				}
			}
			if rows, code := hookSyncJSON(t, newBin, home, "--clients", "copilot", "block-force-push"); code != 0 || rows[0].Action != "unchanged" {
				t.Fatalf("re-upgraded sync exit %d rows %+v", code, rows)
			}
			lock, err := os.ReadFile(filepath.Join(home, ".gridctl", "project.lock.yaml"))
			if err != nil {
				t.Fatal(err)
			}
			if !strings.Contains(string(lock), "path: "+file+"\n") {
				t.Fatalf("current binary did not restore the entry:\n%s", lock)
			}
			if un := hookUnsyncJSON(t, newBin, home, "--clients", "copilot"); len(un) != 1 || un[0].Action != "removed" {
				t.Fatalf("re-upgraded unsync = %+v", un)
			}
			if _, err := os.Stat(file); !os.IsNotExist(err) {
				t.Fatalf("copilot hook file remains: %v", err)
			}
			if _, err := os.Stat(copilotScriptDir(home)); !os.IsNotExist(err) {
				t.Fatalf("copilot script copy remains: %v", err)
			}
		})
	}
}

// TestUpgradeRollback_HookAntigravityRecord runs a binary without the
// Antigravity target (v1.0.0-rc.7 and the commit before the target) against
// a home with an Antigravity hook projection, then the current binary
// again. The older binary finds no recorded groups under a hooks key,
// refuses to unsync the record, never edits the shared hooks file or
// deletes the script copy, and its lockfile rewrite does not change
// behavior after upgrade.
func TestUpgradeRollback_HookAntigravityRecord(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping integration test in short mode")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Minute)
	defer cancel()
	newBin := hookCLI(t)
	for _, commit := range []string{preCopilotHookCommit, preAntigravityHookCommit} {
		t.Run(commit[:7], func(t *testing.T) {
			oldBin := hookBinAt(ctx, t, commit)
			home, _ := antigravityHookHome(t, newBin)
			file := antigravityFilePath(home)
			if err := os.WriteFile(file, []byte(antigravityUserFile), 0o644); err != nil {
				t.Fatal(err)
			}

			if rows, code := hookSyncJSON(t, newBin, home, "block-force-push"); code != 0 || len(rows) != 2 {
				t.Fatalf("sync exit %d rows %+v", code, rows)
			}
			fileBytes, err := os.ReadFile(file)
			if err != nil {
				t.Fatal(err)
			}

			st, ok := hookStatusJSON(t, oldBin, home, "antigravity")
			if !ok || st.State != "target-missing" || !strings.HasPrefix(st.Detail, "the recorded groups were removed from the settings file") {
				t.Fatalf("older status = %+v (found %v)", st, ok)
			}
			stdout, stderr, _ := runHookCLI(t, oldBin, home, "skill", "project", "unsync", "--kind", "hook", "block-force-push", "--clients", "antigravity", "--format", "json")
			var un struct {
				Results []hookSyncDocRow `json:"results"`
			}
			if err := json.Unmarshal([]byte(stdout), &un); err != nil {
				t.Fatalf("decode older unsync: %v\n%s\n%s", err, stdout, stderr)
			}
			if len(un.Results) != 1 || un.Results[0].Action != "error" || !strings.Contains(stdout, "client is no longer a projection target") {
				t.Fatalf("older unsync = %s", stdout)
			}
			if got, err := os.ReadFile(file); err != nil || string(got) != string(fileBytes) {
				t.Fatalf("older binary changed the hooks file: %v", err)
			}
			if _, err := os.Stat(filepath.Join(antigravityScriptDir(home), "scripts", "block.sh")); err != nil {
				t.Fatalf("older binary removed the antigravity script copy: %v", err)
			}

			// The older binary's next save rewrites every hook entry.
			if stdout, stderr, code := runHookCLI(t, oldBin, home, "skill", "project", "sync", "--kind", "hook", "--clients", "claude-code", "block-force-push"); code != 0 {
				t.Fatalf("older sync exit %d\n%s\n%s", code, stdout, stderr)
			}
			if got, err := os.ReadFile(file); err != nil || string(got) != string(fileBytes) {
				t.Fatalf("older sync changed the hooks file: %v", err)
			}

			for _, client := range []string{"antigravity", "claude-code"} {
				if st, ok := hookStatusJSON(t, newBin, home, client); !ok || st.State != "in-sync" {
					t.Fatalf("re-upgraded %s status = %+v (found %v)", client, st, ok)
				}
			}
			if rows, code := hookSyncJSON(t, newBin, home, "--clients", "antigravity", "block-force-push"); code != 0 || rows[0].Action != "unchanged" {
				t.Fatalf("re-upgraded sync exit %d rows %+v", code, rows)
			}
			if un := hookUnsyncJSON(t, newBin, home, "--clients", "antigravity"); len(un) != 1 || un[0].Action != "removed" {
				t.Fatalf("re-upgraded unsync = %+v", un)
			}
			if got, _ := os.ReadFile(file); string(got) != antigravityUserFile {
				t.Fatalf("re-upgraded unsync did not leave the siblings as they were:\n%s", got)
			}
			if _, err := os.Stat(antigravityScriptDir(home)); !os.IsNotExist(err) {
				t.Fatalf("antigravity script copy remains: %v", err)
			}
		})
	}
}

// versionedOld and versionedNew are race-built once per process. Repeating
// the link for the second test copies about 90MB and was eating the podman
// suite's remaining package-timeout budget.
var (
	versionedOnce sync.Once
	versionedOld  string
	versionedNew  string
	versionedErr  error
)

func versionedBins(ctx context.Context, t *testing.T) (oldBin, newBin string) {
	t.Helper()
	versionedOnce.Do(func() {
		root, err := filepath.Abs("../..")
		if err != nil {
			versionedErr = err
			return
		}
		dir, err := sharedTempDir("versioned")
		if err != nil {
			versionedErr = err
			return
		}
		oldBin := filepath.Join(dir, "gridctl-old")
		newBin := filepath.Join(dir, "gridctl-new")
		errc := make(chan error, 2)
		go func() {
			errc <- buildVersionedBin(ctx, root, oldBin, "v9.0.1")
		}()
		go func() {
			errc <- buildVersionedBin(ctx, root, newBin, "v9.0.2")
		}()
		for range 2 {
			if err := <-errc; err != nil && versionedErr == nil {
				versionedErr = err
			}
		}
		if versionedErr != nil {
			return
		}
		versionedOld = oldBin
		versionedNew = newBin
	})
	if versionedErr != nil {
		t.Fatal(versionedErr)
	}
	return versionedOld, versionedNew
}

// installVersioned copies the pristine v9.0.1 binary to dst and returns the
// shared v9.0.2 binary. Callers may replace dst; the shared files stay put.
func installVersioned(ctx context.Context, t *testing.T, dst string) string {
	t.Helper()
	oldBin, newBin := versionedBins(ctx, t)
	data, err := os.ReadFile(oldBin)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(dst, data, 0o755); err != nil {
		t.Fatal(err)
	}
	return newBin
}

func buildVersionedBin(ctx context.Context, root, bin, ver string) error {
	cmd := exec.CommandContext(ctx, "go", "build", "-race", "-ldflags", "-X main.version="+ver, "-o", bin, ".")
	cmd.Dir = filepath.Join(root, "cmd", "gridctl")
	out, err := cmd.CombinedOutput()
	if err != nil {
		return fmt.Errorf("build %s: %v\n%s", ver, err, out)
	}
	return nil
}

// upgradeSnapDir holds a v9.0.2 install and the versions store from a real
// upgrade. Refusal cases clone it instead of downloading the race binary again.
var upgradeSnapDir string

func saveUpgradeSnapshot(t *testing.T, home, dir string) {
	t.Helper()
	if upgradeSnapDir != "" {
		return
	}
	// Parent temp dir: the restart subtest's own TempDir is removed before
	// the refusal subtests clone this store.
	snap := filepath.Join(dir, "upgrade-snapshot")
	if err := copyFileMode(filepath.Join(home, "gridctl"), filepath.Join(snap, "gridctl"), 0o755); err != nil {
		t.Fatal(err)
	}
	versions := filepath.Join(home, ".gridctl", "versions")
	if err := copyTree(versions, filepath.Join(snap, ".gridctl", "versions")); err != nil {
		t.Fatal(err)
	}
	upgradeSnapDir = snap
}

// upgradedInstall returns a binary whose home already has a real upgrade
// store. A focused run that skipped the restart subtest builds that store
// itself.
func upgradedInstall(ctx context.Context, t *testing.T, home, newBin string, copyOld func(t *testing.T, home string) string) string {
	t.Helper()
	if err := os.MkdirAll(home, 0o755); err != nil {
		t.Fatal(err)
	}
	if upgradeSnapDir == "" {
		bin := copyOld(t, home)
		upgradePair(ctx, t, bin, newBin, home)
		saveUpgradeSnapshot(t, home, filepath.Dir(home))
		return bin
	}
	if err := copyFileMode(filepath.Join(upgradeSnapDir, "gridctl"), filepath.Join(home, "gridctl"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := copyTree(filepath.Join(upgradeSnapDir, ".gridctl"), filepath.Join(home, ".gridctl")); err != nil {
		t.Fatal(err)
	}
	return filepath.Join(home, "gridctl")
}

func copyFileMode(src, dst string, mode os.FileMode) error {
	data, err := os.ReadFile(src)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		return err
	}
	return os.WriteFile(dst, data, mode)
}

func copyTree(src, dst string) error {
	return filepath.WalkDir(src, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(src, path)
		if err != nil {
			return err
		}
		target := filepath.Join(dst, rel)
		if d.IsDir() {
			return os.MkdirAll(target, 0o755)
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		return copyFileMode(path, target, info.Mode().Perm())
	})
}

func runUpgrade(ctx context.Context, t *testing.T, bin, home, api, base string, args ...string) (string, string, int) {
	t.Helper()
	cmd := exec.CommandContext(ctx, bin, args...)
	cmd.Env = upgradeChildEnv(home, api, base)
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	err := cmd.Run()
	code := 0
	if err != nil {
		var exit *exec.ExitError
		if !errors.As(err, &exit) {
			t.Fatalf("%s: %v\n%s", strings.Join(args, " "), err, stderr.String())
		}
		code = exit.ExitCode()
	}
	return stdout.String(), stderr.String(), code
}

func upgradeChildEnv(home, api, base string) []string {
	skip := map[string]bool{
		"HOME": true, "GRIDCTL_HOME": true, "GITHUB_TOKEN": true,
		"GRIDCTL_UPGRADE_RELEASE_API": true, "GRIDCTL_UPGRADE_DOWNLOAD_BASE": true,
	}
	env := make([]string, 0, len(os.Environ())+4)
	for _, entry := range os.Environ() {
		key, _, _ := strings.Cut(entry, "=")
		if skip[key] {
			continue
		}
		env = append(env, entry)
	}
	env = append(env, "HOME="+home, "GRIDCTL_HOME="+home)
	if api != "" {
		env = append(env, "GRIDCTL_UPGRADE_RELEASE_API="+api)
	}
	if base != "" {
		env = append(env, "GRIDCTL_UPGRADE_DOWNLOAD_BASE="+base)
	}
	return env
}

func assertVersion(ctx context.Context, t *testing.T, bin, home, want string) {
	t.Helper()
	stdout, stderr, code := runUpgrade(ctx, t, bin, home, "", "", "version")
	if code != 0 {
		t.Fatalf("version exit = %d\n%s\n%s", code, stdout, stderr)
	}
	if !strings.Contains(stdout, want) {
		t.Fatalf("version output = %q, want %s", stdout, want)
	}
	other := "v9.0.1"
	if want == "v9.0.1" {
		other = "v9.0.2"
	}
	if strings.Contains(stdout, other) {
		t.Fatalf("version output = %q, still contains %s", stdout, other)
	}
}

func assertManifest(t *testing.T, home, active, previous string) {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(home, ".gridctl", "versions", "manifest.json"))
	if err != nil {
		t.Fatal(err)
	}
	var man struct {
		SchemaVersion int    `json:"schema_version"`
		Active        string `json:"active"`
		Previous      string `json:"previous"`
		Entries       []struct {
			Tag string `json:"tag"`
		} `json:"entries"`
	}
	if err := json.Unmarshal(data, &man); err != nil {
		t.Fatal(err)
	}
	if man.SchemaVersion != 1 || man.Active != active || man.Previous != previous {
		t.Fatalf("manifest active=%s previous=%s schema=%d", man.Active, man.Previous, man.SchemaVersion)
	}
	found := map[string]bool{}
	for _, e := range man.Entries {
		found[e.Tag] = true
		path := filepath.Join(home, ".gridctl", "versions", e.Tag, "gridctl")
		if _, err := os.Stat(path); err != nil {
			t.Fatalf("retained %s: %v", e.Tag, err)
		}
	}
	if !found[active] || !found[previous] {
		t.Fatalf("entries = %+v", man.Entries)
	}
}

type hitLog struct {
	mu    sync.Mutex
	items []string
}

func (h *hitLog) add(path string) {
	h.mu.Lock()
	h.items = append(h.items, path)
	h.mu.Unlock()
}

func (h *hitLog) paths() []string {
	h.mu.Lock()
	defer h.mu.Unlock()
	return append([]string(nil), h.items...)
}

func (h *hitLog) reset() {
	h.mu.Lock()
	h.items = nil
	h.mu.Unlock()
}

func releaseHandler(t *testing.T, tag string, binary []byte, hits *hitLog) http.Handler {
	t.Helper()
	archive := tarGzBinary(t, binary)
	sum := sha256.Sum256(archive)
	checksum := hex.EncodeToString(sum[:])
	versionNum := strings.TrimPrefix(tag, "v")
	archiveName := fmt.Sprintf("gridctl_%s_%s_%s.tar.gz", versionNum, runtime.GOOS, runtime.GOARCH)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.add(r.URL.Path)
		switch {
		case strings.HasPrefix(r.URL.Path, "/repos/gridctl/gridctl/releases"):
			fmt.Fprintf(w, `[{"tag_name":%q}]`, tag)
		case strings.HasSuffix(r.URL.Path, "/"+archiveName):
			_, _ = w.Write(archive)
		case strings.HasSuffix(r.URL.Path, "/checksums.txt"):
			fmt.Fprintf(w, "%s  %s\n", checksum, archiveName)
		default:
			http.NotFound(w, r)
		}
	})
}

// archiveCache keeps one tar.gz per payload. The integration process is
// race-instrumented, and default deflate of a race-built gridctl (about
// 90MB) takes long enough to exhaust the podman suite's 20-minute package
// timeout. Stored gzip is still a valid release archive; the upgrader
// extracts it with gzip.NewReader.
var archiveCache sync.Map

func tarGzBinary(t *testing.T, payload []byte) []byte {
	t.Helper()
	sum := sha256.Sum256(payload)
	key := hex.EncodeToString(sum[:])
	if v, ok := archiveCache.Load(key); ok {
		return v.([]byte)
	}
	var buf bytes.Buffer
	gz, err := gzip.NewWriterLevel(&buf, gzip.NoCompression)
	if err != nil {
		t.Fatal(err)
	}
	tw := tar.NewWriter(gz)
	hdr := &tar.Header{Name: "gridctl", Mode: 0o755, Size: int64(len(payload))}
	if err := tw.WriteHeader(hdr); err != nil {
		t.Fatal(err)
	}
	if _, err := tw.Write(payload); err != nil {
		t.Fatal(err)
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := gz.Close(); err != nil {
		t.Fatal(err)
	}
	actual, _ := archiveCache.LoadOrStore(key, buf.Bytes())
	return actual.([]byte)
}

func containsPath(paths []string, fragment string) bool {
	for _, path := range paths {
		if strings.Contains(path, fragment) {
			return true
		}
	}
	return false
}

// TestUpgradeRollback_LockedStoreRestart starts a daemon that holds an
// encrypted store unlocked from --passphrase-stdin. Without a terminal or a
// passphrase variable, upgrade --restart refuses it and leaves it running;
// with GRIDCTL_VAULT_PASSPHRASE it restarts and the new daemon reports the
// environment as its unlock source. A rollback whose retained target
// predates --passphrase-stdin refuses the daemon with the missing-capability
// line before any destroy. No container runtime is required.
func TestUpgradeRollback_LockedStoreRestart(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping integration test in short mode")
	}
	if mockStdioBin == "" {
		t.Fatal("mock stdio server was not built")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Minute)
	defer cancel()

	dir := t.TempDir()
	_, newBin := versionedBins(ctx, t)
	payload, err := os.ReadFile(newBin)
	if err != nil {
		t.Fatal(err)
	}
	var hits hitLog
	srv := httptest.NewServer(releaseHandler(t, "v9.0.2", payload, &hits))
	defer srv.Close()
	releaseEnv := []string{
		"GRIDCTL_UPGRADE_RELEASE_API=" + srv.URL + "/repos/gridctl/gridctl/releases?per_page=1",
		"GRIDCTL_UPGRADE_DOWNLOAD_BASE=" + srv.URL + "/gridctl/gridctl/releases/download",
	}

	startUnlocked := func(t *testing.T, bin, home, name string) (stackPath string, port, pid int) {
		t.Helper()
		stackPath = writeVaultStack(t, home, name, mockStdioBin)
		port = freePort(t)
		env := vaultSessionEnv(home)
		t.Cleanup(func() {
			cleanupCtx, cleanupCancel := context.WithTimeout(context.Background(), 30*time.Second)
			defer cleanupCancel()
			_ = runCLI(cleanupCtx, t, bin, env, nil, "destroy", name)
		})
		r := runCLI(ctx, t, bin, env, strings.NewReader(vaultSessionPass+"\n"), "apply", stackPath, "--port", strconv.Itoa(port), "--passphrase-stdin", "--quiet")
		if r.code != 0 {
			t.Fatalf("apply exit = %d\n%s\n%s", r.code, r.stdout, r.stderr)
		}
		if st := getVarStatus(t, port); st.Locked || st.UnlockSource != "stdin" {
			t.Fatalf("var status = %+v", st)
		}
		return stackPath, port, daemonPIDFromState(t, home, name)
	}
	assertStillRunning := func(t *testing.T, home, name string, port, pid int) {
		t.Helper()
		if got := daemonPIDFromState(t, home, name); got != pid {
			t.Fatalf("daemon pid = %d, want %d (it was restarted)", got, pid)
		}
		if !state.IsRunning(&state.DaemonState{PID: pid}) {
			t.Fatal("daemon stopped")
		}
		if st := getVarStatus(t, port); st.Locked || st.UnlockSource != "stdin" {
			t.Fatalf("var status after refusal = %+v", st)
		}
	}

	t.Run("restart", func(t *testing.T) {
		home := filepath.Join(dir, "locked-home")
		if err := os.MkdirAll(home, 0o755); err != nil {
			t.Fatal(err)
		}
		bin := filepath.Join(home, "gridctl")
		if err := os.WriteFile(bin, payload, 0o755); err != nil {
			t.Fatal(err)
		}
		lockedVaultHome(ctx, t, bin, home)
		const name = "locked-lab"
		_, port, pid := startUnlocked(t, bin, home, name)

		r := runCLI(ctx, t, bin, vaultSessionEnv(home, releaseEnv...), nil, "upgrade", "--restart", "--yes")
		if r.code != 1 {
			t.Fatalf("non-TTY restart exit = %d\n%s\n%s", r.code, r.stdout, r.stderr)
		}
		want := "Not restarted: " + name + " (store is unlocked in the daemon and no passphrase is available here; set GRIDCTL_VAULT_PASSPHRASE_FILE or run in a terminal)"
		if !strings.Contains(r.stderr, want) {
			t.Fatalf("stderr = %s", r.stderr)
		}
		assertStillRunning(t, home, name, port, pid)

		r = runCLI(ctx, t, bin, vaultSessionEnv(home, append(releaseEnv, "GRIDCTL_VAULT_PASSPHRASE="+vaultSessionPass)...), nil, "upgrade", "--restart", "--yes")
		if r.code != 0 || !strings.Contains(r.stdout, "Restarted "+name) {
			t.Fatalf("restart with the environment exit = %d\n%s\n%s", r.code, r.stdout, r.stderr)
		}
		if got := daemonPIDFromState(t, home, name); got == pid {
			t.Fatal("daemon was not replaced")
		}
		if st := getVarStatus(t, port); st.Locked || !st.Encrypted || st.UnlockSource != "environment" {
			t.Fatalf("restarted var status = %+v", st)
		}
	})

	t.Run("rollback to a target without the flag", func(t *testing.T) {
		preFeature := hookBinAt(ctx, t, preAntigravityHookCommit)
		home := filepath.Join(dir, "rollback-home")
		if err := os.MkdirAll(home, 0o755); err != nil {
			t.Fatal(err)
		}
		bin := filepath.Join(home, "gridctl")
		if err := copyFileMode(preFeature, bin, 0o755); err != nil {
			t.Fatal(err)
		}
		lockedVaultHome(ctx, t, newBin, home)
		r := runCLI(ctx, t, bin, vaultSessionEnv(home, releaseEnv...), nil, "upgrade", "--yes", "--version", "v9.0.2")
		if r.code != 0 {
			t.Fatalf("upgrade exit = %d\n%s\n%s", r.code, r.stdout, r.stderr)
		}
		const name = "rollback-lab"
		_, port, pid := startUnlocked(t, bin, home, name)
		// The pre-feature target reads tool pin version 2, so the version 3
		// pin file the new daemon wrote would refuse the rollback before the
		// restart check this case covers. Move it aside, as an operator would.
		if err := os.Remove(filepath.Join(home, ".gridctl", "pins", name+".json")); err != nil && !os.IsNotExist(err) {
			t.Fatal(err)
		}

		r = runCLI(ctx, t, bin, vaultSessionEnv(home), nil, "upgrade", "--rollback", "--restart", "--yes")
		if r.code != 1 {
			t.Fatalf("rollback --restart exit = %d\n%s\n%s", r.code, r.stdout, r.stderr)
		}
		want := "Not restarted: " + name + " (target gridctl does not accept --passphrase-stdin; set GRIDCTL_VAULT_PASSPHRASE_FILE to restart it)"
		if !strings.Contains(r.stderr, want) {
			t.Fatalf("stderr = %s\nstdout = %s", r.stderr, r.stdout)
		}
		if strings.Contains(r.stdout, "Restarting "+name) {
			t.Fatalf("a step ran for the refused daemon:\n%s", r.stdout)
		}
		assertStillRunning(t, home, name, port, pid)
	})
}
