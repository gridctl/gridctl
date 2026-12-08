package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/go-git/go-git/v5"
	"github.com/go-git/go-git/v5/plumbing/object"
	"github.com/gridctl/gridctl/pkg/config"
	"github.com/gridctl/gridctl/pkg/hookpins"
	"github.com/gridctl/gridctl/pkg/hooksync"
	"github.com/gridctl/gridctl/pkg/pack"
	"github.com/gridctl/gridctl/pkg/packops"
	"github.com/gridctl/gridctl/pkg/project"
	"github.com/gridctl/gridctl/pkg/skills"
	"github.com/gridctl/gridctl/pkg/state"
)

const packTestManifest = `apiVersion: gridctl.dev/v1
kind: Pack
name: team-pack
version: 1.0.0
skills: [alpha]
agents: [reviewer]
wiring: true
`

// packFixture builds a local git repo shaped like a pack.
func packFixture(t *testing.T, manifest string, extra map[string]string) string {
	t.Helper()
	dir := t.TempDir()
	repo, err := git.PlainInit(dir, false)
	if err != nil {
		t.Fatal(err)
	}
	wt, err := repo.Worktree()
	if err != nil {
		t.Fatal(err)
	}
	files := map[string]string{
		"gridctl-pack.yaml":     manifest,
		"skills/alpha/SKILL.md": "---\nname: alpha\ndescription: Test skill\n---\n\nDo alpha.\n",
		"skills/beta/SKILL.md":  "---\nname: beta\ndescription: Test skill\n---\n\nDo beta.\n",
		"agents/reviewer.md":    "---\nname: reviewer\ndescription: Reviews\n---\n\nReview.\n",
	}
	for k, v := range extra {
		files[k] = v
	}
	for path, content := range files {
		full := filepath.Join(dir, path)
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
		if _, err := wt.Add(path); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := wt.Commit("initial", &git.CommitOptions{
		Author: &object.Signature{Name: "test", Email: "test@test.com"},
	}); err != nil {
		t.Fatal(err)
	}
	return dir
}

func TestRunPackApply_UnsupportedHookExitsZero(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("GRIDCTL_HOME", home)
	if err := os.MkdirAll(filepath.Join(home, ".claude"), 0o755); err != nil {
		t.Fatal(err)
	}
	// Gemini CLI is detected by its settings file, not by ~/.gemini,
	// which is also the parent of every Antigravity location.
	if err := os.MkdirAll(filepath.Join(home, ".gemini"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(home, ".gemini", "settings.json"), []byte("{}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(home, ".gridctl", "registry", "hooks", "block")
	if err := os.MkdirAll(filepath.Join(dir, "scripts"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "scripts", "run.sh"), []byte("#!/bin/sh\necho no\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	raw := []byte(`{"name":"block","description":"d","dialect":"claude-code","hooks":{"PreToolUse":[{"matcher":"Bash","hooks":[{"type":"command","command":"./scripts/run.sh"}]}]}}`)
	if err := os.WriteFile(filepath.Join(dir, "hook.json"), raw, 0o644); err != nil {
		t.Fatal(err)
	}
	pins := hookpins.NewWithPath(filepath.Join(home, ".gridctl", "pins"))
	if err := pins.Pin(t.Context(), hookpins.PinRequest{Name: "block", Dir: dir}); err != nil {
		t.Fatal(err)
	}
	lockPath := filepath.Join(home, ".gridctl", "skills.lock.yaml")
	lf := &skills.LockFile{Sources: map[string]skills.LockedSource{
		"hook-pack": {
			Repo: "https://example.com/hook-pack.git",
			Pack: &skills.LockedPack{Name: "hook-pack", Hooks: []string{"block"}},
		},
	}}
	if err := skills.WriteLockFile(lockPath, lf); err != nil {
		t.Fatal(err)
	}
	mgrs := &packops.Managers{
		Home:     home,
		LockPath: lockPath,
		Hooks:    hooksync.NewManagerWithHome(home, filepath.Join(home, ".gridctl", "registry")),
	}
	var stdout, stderr bytes.Buffer
	exit := runPackApply(context.Background(), &stdout, &stderr, mgrs, "hook-pack", false, false, nil, 0, "", false)
	if exit != ctxExitOK {
		t.Fatalf("exit = %d\nstdout:\n%s\nstderr:\n%s", exit, stdout.String(), stderr.String())
	}
	if !strings.Contains(stdout.String(), "skipped-unsupported") || !strings.Contains(stdout.String(), "Applied 2/2") {
		t.Fatalf("stdout = %s", stdout.String())
	}
}

func TestRunPackRemove_KeepsBlockedHook(t *testing.T) {
	t.Setenv("GRIDCTL_HOME", "")
	imp, freshManagers := packTestEnv(t)
	home, err := os.UserHomeDir()
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("GRIDCTL_HOME", home)
	dir := filepath.Join(home, ".gridctl", "registry", "hooks", "block")
	if err := os.MkdirAll(filepath.Join(dir, "scripts"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "scripts", "run.sh"), []byte("#!/bin/sh\necho no\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	raw := []byte(`{"name":"block","description":"d","dialect":"claude-code","hooks":{"PreToolUse":[{"matcher":"Bash","hooks":[{"type":"command","command":"./scripts/run.sh"}]}]}}`)
	if err := os.WriteFile(filepath.Join(dir, "hook.json"), raw, 0o644); err != nil {
		t.Fatal(err)
	}
	pins := hookpins.NewWithPath(filepath.Join(home, ".gridctl", "pins"))
	if err := pins.Pin(t.Context(), hookpins.PinRequest{Name: "block", Dir: dir}); err != nil {
		t.Fatal(err)
	}
	lf := &skills.LockFile{Sources: map[string]skills.LockedSource{
		"hook-pack": {
			Repo: "https://example.com/hook-pack.git",
			Pack: &skills.LockedPack{Name: "hook-pack", Hooks: []string{"block"}},
		},
	}}
	if err := skills.WriteLockFile(skills.LockFilePath(), lf); err != nil {
		t.Fatal(err)
	}
	mgrs := freshManagers()
	if _, err := mgrs.Apply(t.Context(), "hook-pack", packops.ApplyOptions{}); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(home, ".claude", "settings.json"), []byte("{not json"), 0o644); err != nil {
		t.Fatal(err)
	}
	var stdout, stderr bytes.Buffer
	exit := runPackRemove(context.Background(), &stdout, &stderr, mgrs, imp, "hook-pack", true, false, "")
	if exit != ctxExitAttention {
		t.Fatalf("exit = %d\nstdout:\n%s\nstderr:\n%s", exit, stdout.String(), stderr.String())
	}
	out := stdout.String()
	if strings.Contains(out, "removed.") {
		t.Fatalf("stdout claimed removal:\n%s", out)
	}
	if !strings.Contains(out, "skipped-unmanaged") || !strings.Contains(out, "unsync --kind hook block --force") {
		t.Fatalf("stdout = %s", out)
	}
	if !strings.Contains(out, "Kept: hook/block") || strings.Contains(out, "re-run with --force to remove") {
		t.Fatalf("kept line = %s", out)
	}
	if _, err := os.Stat(filepath.Join(dir, "hook.json")); err != nil {
		t.Fatalf("registry hook removed: %v", err)
	}

	stdout.Reset()
	stderr.Reset()
	exit = runPackRemove(context.Background(), &stdout, &stderr, mgrs, imp, "hook-pack", true, false, "json")
	if exit != ctxExitAttention {
		t.Fatalf("json exit = %d\n%s%s", exit, stdout.String(), stderr.String())
	}
	var doc packops.RemoveDoc
	if err := json.Unmarshal(stdout.Bytes(), &doc); err != nil {
		t.Fatalf("json = %s: %v", stdout.String(), err)
	}
	if len(doc.Kept) != 1 || doc.Kept[0] != "hook/block" {
		t.Fatalf("kept = %v", doc.Kept)
	}
	var saw bool
	for _, row := range doc.Rows {
		if row.Kind == "hook" && row.Action == "skipped-unmanaged" && strings.Contains(row.Remediation, "unsync --kind hook block --force") {
			saw = true
		}
	}
	if !saw {
		t.Fatalf("rows = %+v", doc.Rows)
	}
}

func TestPrintPackLock_Note(t *testing.T) {
	var buf bytes.Buffer
	printPackLock(&buf, &packops.LockSummary{
		State: "honored",
		Notes: []string{"base infra at aaaaaaaa, lock expects bbbbbbbb"},
	})
	want := "lock: honored\nlock: base infra at aaaaaaaa, lock expects bbbbbbbb\n"
	if buf.String() != want {
		t.Fatalf("got %q", buf.String())
	}
	if !packAddPartial(packops.AddDoc{Unresolved: []string{"stack:servers.yaml"}}) {
		t.Fatal("unresolved fragment is not exit 1")
	}
}

func TestPackAdd_StoredAuthFallback(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("GRIDCTL_HOME", home)
	t.Setenv("GRIDCTL_SSH_KEY_PASSPHRASE", "from-env")

	const repo = "ssh://git@127.0.0.1:1/pack.git"
	lf := &skills.LockFile{Sources: map[string]skills.LockedSource{
		skills.RepoToName(repo): {
			Repo:       repo,
			AuthMethod: "ssh-key",
			SSHUser:    "git",
			SSHKeyPath: "/stored/key",
		},
	}}
	if err := skills.WriteLockFile(skills.LockFilePath(), lf); err != nil {
		t.Fatal(err)
	}

	cfg, err := packAddAuth(&bytes.Buffer{}, strings.NewReader(""), "", false, "", "", repo)
	if err != nil {
		t.Fatalf("no flags: %v", err)
	}
	if cfg.Method != "ssh-key" || cfg.SSHKeyPath != "/stored/key" || cfg.SSHUser != "git" {
		t.Fatalf("no flags = %+v, want stored ssh-key auth", cfg)
	}
	if cfg.SSHPassphrase != "from-env" {
		t.Fatalf("passphrase = %q, want the environment value", cfg.SSHPassphrase)
	}

	cfg, err = packAddAuth(&bytes.Buffer{}, strings.NewReader(""), "", false, "", "id_ed25519", repo)
	if err != nil {
		t.Fatalf("explicit ssh key: %v", err)
	}
	abs, err := filepath.Abs("id_ed25519")
	if err != nil {
		t.Fatal(err)
	}
	if cfg.SSHKeyPath != abs {
		t.Fatalf("explicit --ssh-key path = %q, want %q", cfg.SSHKeyPath, abs)
	}

	cfg, err = storedPackAuthFromLock(skills.LockFilePath(), "ssh://git@127.0.0.1:1/unknown.git")
	if err != nil {
		t.Fatal(err)
	}
	if cfg != (skills.AuthConfig{}) {
		t.Fatalf("unknown repo = %+v, want zero", cfg)
	}

	cfg, err = storedPackAuthFromLock(filepath.Join(t.TempDir(), "missing.lock.yaml"), repo)
	if err != nil {
		t.Fatal(err)
	}
	if cfg != (skills.AuthConfig{}) {
		t.Fatalf("missing lockfile = %+v, want zero", cfg)
	}
}

func TestPackAdd_StoredCredentialRefResolverError(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("GRIDCTL_HOME", home)

	const repo = "https://github.com/acme/pack"
	lf := &skills.LockFile{Sources: map[string]skills.LockedSource{
		skills.RepoToName(repo): {Repo: repo, CredentialRef: "${var:GIT_TOKEN}"},
	}}
	if err := skills.WriteLockFile(skills.LockFilePath(), lf); err != nil {
		t.Fatal(err)
	}
	_, err := packAddAuth(&bytes.Buffer{}, strings.NewReader(""), "", false, "", "", repo)
	if err == nil {
		t.Fatal("expected a resolver error so pack add can exit 2")
	}
}

// packTestEnv sandboxes HOME (with a detected ~/.claude so agent
// projection has one available target) and returns the cmd-layer
// helpers rooted in it.
func packTestEnv(t *testing.T) (*skills.Importer, func() *packops.Managers) {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	if err := os.MkdirAll(filepath.Join(home, ".claude"), 0o755); err != nil {
		t.Fatal(err)
	}
	store, err := loadRegistry()
	if err != nil {
		t.Fatal(err)
	}
	imp := newImporter(store)
	// Managers snapshot the registry at construction (exactly as each
	// CLI invocation does), so tests build them fresh per step.
	freshManagers := func() *packops.Managers {
		t.Helper()
		mgrs, err := newPackManagers()
		if err != nil {
			t.Fatal(err)
		}
		return mgrs
	}
	return imp, freshManagers
}

func TestPackAddApplyStatusRemove_EndToEnd(t *testing.T) {
	imp, freshManagers := packTestEnv(t)
	ctx := context.Background()
	repo := packFixture(t, packTestManifest, nil)
	var stdout, stderr bytes.Buffer

	// Add: imports exactly the selection.
	if exit := runPackAdd(ctx, &stdout, &stderr, freshManagers(), imp, repo, "", "", false, false, "text", skills.AuthConfig{}, nil); exit != ctxExitOK {
		t.Fatalf("add exit = %d\n%s%s", exit, stdout.String(), stderr.String())
	}
	if !strings.Contains(stdout.String(), `Imported pack "team-pack" (1 skills, 1 agents, wiring: yes)`) {
		t.Errorf("add summary:\n%s", stdout.String())
	}
	if strings.Contains(stdout.String(), "Stack:") {
		t.Errorf("pack without stack printed a stack line:\n%s", stdout.String())
	}
	locked, err := loadLockedPack("team-pack")
	if err != nil {
		t.Fatal(err)
	}
	if strings.Join(locked.Skills, ",") != "alpha" || strings.Join(locked.Agents, ",") != "reviewer" || !locked.Wiring {
		t.Errorf("locked pack = %+v", locked)
	}

	// beta was discovered but not selected: must not be imported.
	if _, err := imp.Info("beta"); err == nil {
		t.Error("unselected skill beta was imported")
	}

	// Apply: skills + agents project (wiring skips, no gateway) with
	// pack tags; exit 1 because the wiring row needs attention.
	stdout.Reset()
	exit := runPackApply(ctx, &stdout, &stderr, freshManagers(), "team-pack", false, false, nil, 8180, "json", false)
	if exit != ctxExitAttention {
		t.Fatalf("apply exit = %d\n%s%s", exit, stdout.String(), stderr.String())
	}
	var applyDoc packops.ApplyDoc
	if err := json.Unmarshal(stdout.Bytes(), &applyDoc); err != nil {
		t.Fatal(err)
	}
	sawWiringSkip := false
	for _, r := range applyDoc.Rows {
		if r.Kind == "wiring" && strings.Contains(r.Detail, "no running gateway") {
			sawWiringSkip = true
		}
	}
	if !sawWiringSkip {
		t.Errorf("apply rows lack the no-gateway wiring skip: %+v", applyDoc.Rows)
	}

	// Pack tags stamped on the projections.
	home, _ := os.UserHomeDir()
	l, err := project.NewStore(home).Load(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for _, kind := range []project.Kind{project.KindSkill, project.KindAgent} {
		entries := l.Entries(kind)
		if len(entries) == 0 {
			t.Fatalf("no %s entries recorded", kind)
		}
		for _, e := range entries {
			if e.Pack != "team-pack" {
				t.Errorf("%s %s pack tag = %q", kind, e.Source, e.Pack)
			}
		}
	}

	// Status: rows for each kind; wiring not yet recorded so only
	// skills/agents rows appear; all in-sync → exit 0.
	stdout.Reset()
	if exit := runPackStatus(ctx, &stdout, &stderr, freshManagers(), "team-pack", "json", false); exit != ctxExitOK {
		t.Fatalf("status exit = %d\n%s%s", exit, stdout.String(), stderr.String())
	}
	var statusDoc packStatusDoc
	if err := json.Unmarshal(stdout.Bytes(), &statusDoc); err != nil {
		t.Fatal(err)
	}
	kinds := map[string]bool{}
	for _, r := range statusDoc.Rows {
		kinds[r.Kind] = true
		if r.State != "in-sync" {
			t.Errorf("row %+v not in-sync", r)
		}
	}
	if !kinds["skill"] || !kinds["agent"] {
		t.Errorf("status rows missing kinds: %+v", statusDoc.Rows)
	}

	// Remove: cascade — projections unsynced, registry entries gone,
	// pack record dropped.
	stdout.Reset()
	if exit := runPackRemove(ctx, &stdout, &stderr, freshManagers(), imp, "team-pack", false, false, "text"); exit != ctxExitOK {
		t.Fatalf("remove exit = %d\n%s%s", exit, stdout.String(), stderr.String())
	}
	if _, err := loadLockedPack("team-pack"); err == nil {
		t.Error("pack record survived removal")
	}
	if _, err := os.Stat(filepath.Join(home, ".claude", "skills", "alpha")); !os.IsNotExist(err) {
		t.Error("skill projection survived removal")
	}
	if _, err := os.Stat(filepath.Join(home, ".claude", "agents", "reviewer.md")); !os.IsNotExist(err) {
		t.Error("agent projection survived removal")
	}
	l, _ = project.NewStore(home).Load(ctx)
	if n := len(l.Entries(project.KindSkill)) + len(l.Entries(project.KindAgent)); n != 0 {
		t.Errorf("%d projection records survived removal", n)
	}
}

func TestPackAdd_UnresolvedSelection(t *testing.T) {
	imp, freshManagers := packTestEnv(t)
	manifest := strings.Replace(packTestManifest, "skills: [alpha]", "skills: [alpha, ghost]", 1)
	repo := packFixture(t, manifest, nil)
	var stdout, stderr bytes.Buffer

	exit := runPackAdd(context.Background(), &stdout, &stderr, freshManagers(), imp, repo, "", "", false, false, "text", skills.AuthConfig{}, nil)
	if exit != ctxExitAttention {
		t.Fatalf("exit = %d, want 1\n%s%s", exit, stdout.String(), stderr.String())
	}
	if !strings.Contains(stdout.String(), `Unresolved: pack selects "ghost"`) {
		t.Errorf("output lacks unresolved report:\n%s", stdout.String())
	}
	locked, err := loadLockedPack("team-pack")
	if err != nil {
		t.Fatal(err)
	}
	if strings.Join(locked.Unresolved, ",") != "ghost" {
		t.Errorf("unresolved = %v", locked.Unresolved)
	}
}

func TestPackAdd_NoManifestRefuses(t *testing.T) {
	imp, freshManagers := packTestEnv(t)
	repo := initRepoNoManifest(t)
	var stdout, stderr bytes.Buffer

	exit := runPackAdd(context.Background(), &stdout, &stderr, freshManagers(), imp, repo, "", "", false, false, "text", skills.AuthConfig{}, nil)
	if exit != ctxExitInfrastructure {
		t.Fatalf("exit = %d, want 2", exit)
	}
	if !strings.Contains(stderr.String(), "gridctl-pack.yaml") {
		t.Errorf("stderr lacks manifest hint: %s", stderr.String())
	}
	// Nothing half-imported.
	if _, err := imp.Info("alpha"); err == nil {
		t.Error("manifest-less repo still imported resources")
	}
}

// initRepoNoManifest builds a repo with skills but no pack manifest.
func initRepoNoManifest(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	repo, err := git.PlainInit(dir, false)
	if err != nil {
		t.Fatal(err)
	}
	wt, _ := repo.Worktree()
	full := filepath.Join(dir, "skills/alpha/SKILL.md")
	_ = os.MkdirAll(filepath.Dir(full), 0o755)
	_ = os.WriteFile(full, []byte("---\nname: alpha\ndescription: d\n---\n\nBody.\n"), 0o644)
	_, _ = wt.Add("skills/alpha/SKILL.md")
	_, _ = wt.Commit("initial", &git.CommitOptions{Author: &object.Signature{Name: "t", Email: "t@t"}})
	return dir
}

func TestPackApply_ForeignPackRefusal(t *testing.T) {
	imp, freshManagers := packTestEnv(t)
	ctx := context.Background()
	var stdout, stderr bytes.Buffer

	// Import and apply pack A owning skill alpha.
	repoA := packFixture(t, packTestManifest, nil)
	if exit := runPackAdd(ctx, &stdout, &stderr, freshManagers(), imp, repoA, "", "", false, false, "text", skills.AuthConfig{}, nil); exit != ctxExitOK {
		t.Fatal(stderr.String())
	}
	if exit := runPackApply(ctx, &stdout, &stderr, freshManagers(), "team-pack", false, false, nil, 8180, "text", true); exit == ctxExitInfrastructure {
		t.Fatal(stderr.String())
	}

	// Pack B selects the same skill name from its own repo.
	manifestB := strings.Replace(packTestManifest, "name: team-pack", "name: other-pack", 1)
	manifestB = strings.Replace(manifestB, "wiring: true", "wiring: false", 1)
	repoB := packFixture(t, manifestB, nil)
	stdout.Reset()
	stderr.Reset()
	// Add B: alpha already exists; explicit selection overwrites in the
	// registry (selected-implies-force), which is the import contract.
	if exit := runPackAdd(ctx, &stdout, &stderr, freshManagers(), imp, repoB, "", "", false, false, "text", skills.AuthConfig{}, nil); exit == ctxExitInfrastructure {
		t.Fatal(stderr.String())
	}

	stdout.Reset()
	exit := runPackApply(ctx, &stdout, &stderr, freshManagers(), "other-pack", false, false, nil, 8180, "json", false)
	if exit != ctxExitAttention {
		t.Fatalf("apply exit = %d, want 1 (foreign refusal)\n%s", exit, stdout.String())
	}
	var doc packops.ApplyDoc
	if err := json.Unmarshal(stdout.Bytes(), &doc); err != nil {
		t.Fatal(err)
	}
	foreign := 0
	for _, r := range doc.Rows {
		if r.Action == "skipped-foreign-pack" {
			foreign++
			if !strings.Contains(r.Detail, "team-pack") {
				t.Errorf("foreign detail lacks owner: %+v", r)
			}
		}
	}
	if foreign == 0 {
		t.Errorf("no foreign-pack refusals in rows: %+v", doc.Rows)
	}
}

func TestPackRemove_DriftedResourceKept(t *testing.T) {
	imp, freshManagers := packTestEnv(t)
	ctx := context.Background()
	var stdout, stderr bytes.Buffer
	repo := packFixture(t, strings.Replace(packTestManifest, "wiring: true", "wiring: false", 1), nil)

	if exit := runPackAdd(ctx, &stdout, &stderr, freshManagers(), imp, repo, "", "", false, false, "text", skills.AuthConfig{}, nil); exit != ctxExitOK {
		t.Fatal(stderr.String())
	}
	if exit := runPackApply(ctx, &stdout, &stderr, freshManagers(), "team-pack", false, false, nil, 8180, "text", true); exit != ctxExitOK {
		t.Fatalf("apply: %s%s", stdout.String(), stderr.String())
	}

	// Hand-edit the projected agent file.
	home, _ := os.UserHomeDir()
	dest := filepath.Join(home, ".claude", "agents", "reviewer.md")
	if err := os.WriteFile(dest, []byte("---\nname: reviewer\ndescription: mine\n---\n\nEdited.\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	stdout.Reset()
	exit := runPackRemove(ctx, &stdout, &stderr, freshManagers(), imp, "team-pack", false, false, "text")
	if exit != ctxExitAttention {
		t.Fatalf("remove exit = %d, want 1\n%s%s", exit, stdout.String(), stderr.String())
	}
	// The drifted agent survives everywhere; the skill is fully removed.
	if _, err := os.Stat(dest); err != nil {
		t.Error("drifted agent projection was removed without --force")
	}
	if !strings.Contains(stdout.String(), "agent/reviewer") {
		t.Errorf("kept list missing drifted agent:\n%s", stdout.String())
	}
	locked, err := loadLockedPack("team-pack")
	if err != nil {
		t.Fatal("pack record must survive partial removal")
	}
	if len(locked.Skills) != 0 || strings.Join(locked.Agents, ",") != "reviewer" {
		t.Errorf("trimmed pack = %+v", locked)
	}

	// Force finishes the job.
	stdout.Reset()
	if exit := runPackRemove(ctx, &stdout, &stderr, freshManagers(), imp, "team-pack", true, false, "text"); exit != ctxExitOK {
		t.Fatalf("forced remove exit = %d\n%s%s", exit, stdout.String(), stderr.String())
	}
	if _, err := os.Stat(dest); !os.IsNotExist(err) {
		t.Error("forced remove left the agent projection")
	}
}

func TestPackAdd_FullyUnresolvedImportsNothing(t *testing.T) {
	// H3 regression: a manifest whose whole selection is unresolved must
	// not degrade to import-everything.
	imp, freshManagers := packTestEnv(t)
	manifest := strings.Replace(packTestManifest, "skills: [alpha]", "skills: [ghost]", 1)
	manifest = strings.Replace(manifest, "agents: [reviewer]", "agents: [phantom]", 1)
	repo := packFixture(t, manifest, nil)
	var stdout, stderr bytes.Buffer

	exit := runPackAdd(context.Background(), &stdout, &stderr, freshManagers(), imp, repo, "", "", false, false, "text", skills.AuthConfig{}, nil)
	if exit != ctxExitAttention {
		t.Fatalf("exit = %d, want 1\n%s%s", exit, stdout.String(), stderr.String())
	}
	if _, err := imp.Info("alpha"); err == nil {
		t.Error("unselected skill imported despite fully unresolved selection")
	}
	locked, err := loadLockedPack("team-pack")
	if err != nil {
		t.Fatal("pack record must exist for unresolved packs so status reports them")
	}
	if len(locked.Skills) != 0 || len(locked.Unresolved) != 2 {
		t.Errorf("locked = %+v", locked)
	}
}

func TestPackAdd_SkillAddSourceKeepsItsIdentity(t *testing.T) {
	// H2 regression: a pack must tag its own source, never a different
	// source that happens to hold same-named resources.
	imp, freshManagers := packTestEnv(t)
	ctx := context.Background()
	var stdout, stderr bytes.Buffer

	// Plain skill repo imported first: source X holds alpha.
	plainRepo := initRepoNoManifest(t)
	if _, err := imp.Import(context.Background(), skills.ImportOptions{Repo: plainRepo}); err != nil {
		t.Fatal(err)
	}

	// Pack repo also ships a skill named alpha.
	packRepo := packFixture(t, strings.Replace(packTestManifest, "wiring: true", "wiring: false", 1), nil)
	if exit := runPackAdd(ctx, &stdout, &stderr, freshManagers(), imp, packRepo, "", "", false, false, "text", skills.AuthConfig{}, nil); exit == ctxExitInfrastructure {
		t.Fatal(stderr.String())
	}

	lf, err := skills.ReadLockFile(skills.LockFilePath())
	if err != nil {
		t.Fatal(err)
	}
	srcName, _, ok := lf.FindPackSource("team-pack")
	if !ok {
		t.Fatal("pack record missing")
	}
	if srcName != skills.RepoToName(packRepo) {
		t.Errorf("pack tagged source %q, want its own %q", srcName, skills.RepoToName(packRepo))
	}
	if lf.Sources[skills.RepoToName(plainRepo)].Pack != nil {
		t.Error("plain source acquired a pack record")
	}
}

// 'pack add' is the documented update verb, so a CLI re-add that could not
// carry --path silently re-resolved the whole repository and overwrote the
// pack record with a wider set. This pins that the flag reaches the engine.
//
// Note the semantics it pins: --path scopes resource *discovery*, it does not
// relocate the manifest, which is always read from the clone root. So a
// manifest selecting a root-level skill stops resolving once discovery is
// scoped to a subdirectory that does not contain it.
func TestPackAdd_PathScopesDiscovery(t *testing.T) {
	imp, freshManagers := packTestEnv(t)
	repo := packFixture(t, packTestManifest, map[string]string{
		"sub/skills/inner/SKILL.md": "---\nname: inner\ndescription: Scoped skill\n---\n\nInner.\n",
	})

	// Unscoped: the manifest's "alpha" is discoverable at the repo root.
	var wide bytes.Buffer
	if exit := runPackAdd(context.Background(), &wide, &wide, freshManagers(), imp,
		repo, "", "", false, true, "text", skills.AuthConfig{}, nil); exit == ctxExitInfrastructure {
		t.Fatalf("unscoped dry-run failed: %s", wide.String())
	}
	if strings.Contains(wide.String(), "unresolved") {
		t.Fatalf("alpha should resolve without --path: %s", wide.String())
	}

	// Scoped to sub/: alpha is no longer discoverable, so it goes unresolved.
	var scoped bytes.Buffer
	if exit := runPackAdd(context.Background(), &scoped, &scoped, freshManagers(), imp,
		repo, "", "sub", false, true, "text", skills.AuthConfig{}, nil); exit == ctxExitInfrastructure {
		t.Fatalf("scoped dry-run failed: %s", scoped.String())
	}
	if !strings.Contains(scoped.String(), "alpha") || !strings.Contains(strings.ToLower(scoped.String()), "unresolved") {
		t.Errorf("--path did not scope discovery; expected alpha unresolved, got: %s", scoped.String())
	}
}

func TestPackAdd_PrintsCarriedStack(t *testing.T) {
	imp, freshManagers := packTestEnv(t)
	manifest := packTestManifest + "stack: stack.yaml\n"
	repo := packFixture(t, manifest, map[string]string{
		"stack.yaml": "version: \"1\"\nname: team-pack\nmcp-servers:\n  - name: local\n    command: [\"echo\"]\n",
	})
	var stdout, stderr bytes.Buffer
	if exit := runPackAdd(context.Background(), &stdout, &stderr, freshManagers(), imp, repo, "", "", false, false, "text", skills.AuthConfig{}, nil); exit != ctxExitOK {
		t.Fatalf("add exit = %d\n%s%s", exit, stdout.String(), stderr.String())
	}
	if !strings.Contains(stdout.String(), "Stack: stack.yaml (team-pack, 1 server)") {
		t.Fatalf("stdout =\n%s", stdout.String())
	}
}

func TestPackRemove_BlockedStackDoesNotClaimRemoved(t *testing.T) {
	_, freshManagers := packTestEnv(t)
	home, _ := os.UserHomeDir()
	checkout := packops.PackCheckoutDir(home, "neteng", "abc")
	if err := os.MkdirAll(checkout, 0o700); err != nil {
		t.Fatal(err)
	}
	pinned := filepath.Join(checkout, "stack.yaml")
	if err := os.WriteFile(pinned, []byte("name: neteng\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	path := skills.LockFilePath()
	if err := skills.WriteLockFile(path, &skills.LockFile{Sources: map[string]skills.LockedSource{
		"neteng": {
			Repo: "https://example.com/neteng",
			Pack: &skills.LockedPack{
				Name:  "neteng",
				Stack: &skills.LockedStack{Path: "stack.yaml", Name: "neteng", ContentHash: "abc", CheckoutDir: checkout},
			},
		},
	}}); err != nil {
		t.Fatal(err)
	}
	if err := state.Save(&state.DaemonState{StackName: "neteng", StackFile: pinned, PID: os.Getpid(), Port: 8180}); err != nil {
		t.Fatal(err)
	}
	mgrs := freshManagers()
	mgrs.Launcher = nil
	var stdout, stderr bytes.Buffer
	exit := runPackRemove(context.Background(), &stdout, &stderr, mgrs, nil, "neteng", false, false, "text")
	if exit != ctxExitAttention {
		t.Fatalf("exit = %d\n%s%s", exit, stdout.String(), stderr.String())
	}
	if strings.Contains(stdout.String(), "Pack \"neteng\" removed.") {
		t.Fatalf("blocked remove claimed success:\n%s", stdout.String())
	}
	if !strings.Contains(stdout.String(), "Pack \"neteng\" not removed: stack neteng (skipped-unavailable).") {
		t.Fatalf("stdout =\n%s", stdout.String())
	}
	locked, err := packops.LoadLockedPack("neteng")
	if err != nil || locked == nil || locked.Stack == nil {
		t.Fatalf("record dropped: %v %+v", err, locked)
	}
}

func TestParseSourceAuthAndText(t *testing.T) {
	name, cfg, err := parseSourceAuth("netops=vault-key:GIT_TOKEN")
	if err != nil || name != "netops" || cfg.CredentialRef != "${var:GIT_TOKEN}" || cfg.Method != "token" {
		t.Fatalf("vault parse = %s %+v %v", name, cfg, err)
	}
	name, cfg, err = parseSourceAuth("netops=ssh-key:/tmp/id")
	if err != nil || name != "netops" || cfg.Method != "ssh-key" || cfg.SSHKeyPath != "/tmp/id" {
		t.Fatalf("ssh parse = %s %+v %v", name, cfg, err)
	}
	if _, _, err := parseSourceAuth("netops=password:x"); err == nil {
		t.Fatal("expected a flag format error")
	}

	var stdout, stderr bytes.Buffer
	printPackSources(&stdout, &stderr, []packops.SourceSummary{
		{Name: "alpha", Repo: "https://example.com/a", Ref: "v1", CommitSHA: "abcdef1234567890", Skills: []string{"a"}, Agents: []string{}},
		{Name: "zeta", Repo: "git@example.com:z.git", Error: "authentication failed: no"},
	})
	got := stdout.String()
	if !strings.Contains(got, "Sources:\n") || !strings.Contains(got, "alpha https://example.com/a@v1 (abcdef12)\n") {
		t.Fatalf("stdout =\n%s", got)
	}
	if !strings.Contains(got, "zeta git@example.com:z.git: authentication failed: no\n") {
		t.Fatalf("failed source line missing:\n%s", got)
	}
	if !strings.Contains(stderr.String(), "hint:") {
		t.Fatalf("stderr = %q, want an auth hint", stderr.String())
	}

	stdout.Reset()
	stderr.Reset()
	printPackSources(&stdout, &stderr, []packops.SourceSummary{
		{Name: "tok", Repo: "https://user:secret@example.com/a", Ref: "v1", CommitSHA: "abcdef1234567890"},
	})
	if strings.Contains(stdout.String(), "secret") || strings.Contains(stdout.String(), "user:") {
		t.Fatalf("printed a credential URL:\n%s", stdout.String())
	}
	if !strings.Contains(stdout.String(), "tok https://example.com/a@v1 (abcdef12)\n") {
		t.Fatalf("redacted line missing:\n%s", stdout.String())
	}
}

func TestPackAdd_UnsatisfiedRequiresExitsAttention(t *testing.T) {
	imp, freshManagers := packTestEnv(t)
	config.SetRunningVersion("1.0.0")
	t.Cleanup(config.ResetRunningVersion)
	manifest := packTestManifest + "requires:\n  gridctl: \">=1.1.0\"\n"
	repo := packFixture(t, manifest, nil)
	var stdout, stderr bytes.Buffer
	exit := runPackAdd(context.Background(), &stdout, &stderr, freshManagers(), imp, repo, "", "", false, false, "text", skills.AuthConfig{}, nil)
	if exit != ctxExitAttention {
		t.Fatalf("exit = %d, want 1\nstdout=%s\nstderr=%s", exit, stdout.String(), stderr.String())
	}
	if stderr.String() != "pack team-pack requires gridctl >=1.1.0, running 1.0.0\n" {
		t.Fatalf("stderr = %q", stderr.String())
	}
	if _, err := loadLockedPack("team-pack"); err == nil {
		t.Fatal("unsatisfied pack was imported")
	}
}

func TestPackApply_UnsatisfiedRequiresExitsAttention(t *testing.T) {
	_, freshManagers := packTestEnv(t)
	config.SetRunningVersion("1.0.0")
	t.Cleanup(config.ResetRunningVersion)
	lf := &skills.LockFile{Sources: map[string]skills.LockedSource{
		"netops": {
			Repo: "https://example.com/netops.git",
			Pack: &skills.LockedPack{Name: "netops", Requires: ">=1.1.0", Skills: []string{"alpha"}},
		},
	}}
	if err := skills.WriteLockFile(skills.LockFilePath(), lf); err != nil {
		t.Fatal(err)
	}
	var stdout, stderr bytes.Buffer
	exit := runPackApply(context.Background(), &stdout, &stderr, freshManagers(), "netops", false, false, nil, 8180, "text", false)
	if exit != ctxExitAttention {
		t.Fatalf("exit = %d, want 1\nstdout=%s\nstderr=%s", exit, stdout.String(), stderr.String())
	}
	if stdout.Len() != 0 {
		t.Fatalf("projected output:\n%s", stdout.String())
	}
	if stderr.String() != "pack netops requires gridctl >=1.1.0, running 1.0.0\n" {
		t.Fatalf("stderr = %q", stderr.String())
	}
}

func TestPackAdd_UnselectedFailedSourceExitsAttention(t *testing.T) {
	imp, freshManagers := packTestEnv(t)
	manifest := `apiVersion: gridctl.dev/v1
kind: Pack
name: team-pack
skills: [alpha]
sources:
  gone:
    repo: http://127.0.0.1:1/missing.git
`
	repo := packFixture(t, manifest, nil)
	var stdout, stderr bytes.Buffer
	exit := runPackAdd(context.Background(), &stdout, &stderr, freshManagers(), imp, repo, "", "", false, false, "text", skills.AuthConfig{}, nil)
	if exit != ctxExitAttention {
		t.Fatalf("exit = %d, want 1\n%s%s", exit, stdout.String(), stderr.String())
	}
	if !strings.Contains(stdout.String(), "Sources:\n") || !strings.Contains(stdout.String(), "gone ") {
		t.Fatalf("stdout =\n%s", stdout.String())
	}
	if strings.Contains(stdout.String(), "Run 'gridctl pack apply") {
		t.Fatalf("partial add invited apply:\n%s", stdout.String())
	}
}

const packExtendsManifest = `apiVersion: gridctl.dev/v1
kind: Pack
name: netops
skills: [alpha]
stack:
  file: servers.yaml
  extends: infra
`

func TestPackAdd_ExtendsManifestExitsAttention(t *testing.T) {
	imp, freshManagers := packTestEnv(t)
	repo := packFixture(t, packExtendsManifest, map[string]string{"servers.yaml": "version: \"1\"\n"})
	for _, dryRun := range []bool{false, true} {
		var stdout, stderr bytes.Buffer
		exit := runPackAdd(context.Background(), &stdout, &stderr, freshManagers(), imp, repo, "", "", false, dryRun, "text", skills.AuthConfig{}, nil)
		if exit != ctxExitAttention {
			t.Fatalf("dry-run=%v exit = %d, want 1\nstdout=%s\nstderr=%s", dryRun, exit, stdout.String(), stderr.String())
		}
		if !strings.Contains(stderr.String(), "pack boosters were removed in v1.0.0-rc.11") {
			t.Fatalf("dry-run=%v stderr = %q", dryRun, stderr.String())
		}
		if _, err := os.Stat(skills.LockFilePath()); !os.IsNotExist(err) {
			t.Fatalf("dry-run=%v import lockfile written: %v", dryRun, err)
		}
	}
}

func TestPackApply_LeftoverBoosterExitsAttention(t *testing.T) {
	_, freshManagers := packTestEnv(t)
	lf := &skills.LockFile{Sources: map[string]skills.LockedSource{
		"netops": {
			Repo: "https://example.com/netops.git",
			Pack: &skills.LockedPack{
				Name:     "netops",
				Skills:   []string{"alpha"},
				Fragment: &skills.LockedFragment{Base: "infra", Path: "servers.yaml", Name: "infra"},
			},
		},
	}}
	if err := skills.WriteLockFile(skills.LockFilePath(), lf); err != nil {
		t.Fatal(err)
	}
	var stdout, stderr bytes.Buffer
	exit := runPackApply(context.Background(), &stdout, &stderr, freshManagers(), "netops", false, false, nil, 8180, "text", false)
	if exit != ctxExitAttention {
		t.Fatalf("exit = %d, want 1\nstdout=%s\nstderr=%s", exit, stdout.String(), stderr.String())
	}
	if stdout.Len() != 0 {
		t.Fatalf("projected output:\n%s", stdout.String())
	}
	want := "pack 'netops' extends 'infra': pack boosters were removed in v1.0.0-rc.11; run 'gridctl pack remove netops' and move the fragment's servers into a stack file\n"
	if stderr.String() != want {
		t.Fatalf("stderr = %q", stderr.String())
	}
}

func TestPackLockErrorExit(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, pack.ManifestFileName), []byte(packExtendsManifest), 0o644); err != nil {
		t.Fatal(err)
	}
	for _, check := range []bool{false, true} {
		_, err := packops.Lock(context.Background(), packops.LockOptions{Dir: dir, Check: check})
		if err == nil {
			t.Fatalf("check=%v: lock accepted an extends manifest", check)
		}
		if got := packLockErrorExit(err); got != ctxExitAttention {
			t.Fatalf("check=%v: exit = %d, want 1 (err = %v)", check, got, err)
		}
		if _, statErr := os.Stat(filepath.Join(dir, pack.LockFileName)); !os.IsNotExist(statErr) {
			t.Fatalf("check=%v: lock file written: %v", check, statErr)
		}
	}
	if got := packLockErrorExit(errors.New("unreadable manifest")); got != ctxExitInfrastructure {
		t.Fatalf("other error exit = %d, want 2", got)
	}
}

func TestRenderPackRows_CommandRemediationIsPasteable(t *testing.T) {
	var out bytes.Buffer
	renderPackRows(&out, []packops.Row{
		{Kind: "stack", Name: "stack.yaml", Action: "error", Detail: "pack boosters were removed in v1.0.0-rc.11; still extended by netops, sre",
			Remediation: "gridctl pack remove netops\ngridctl pack remove sre\ngridctl pack apply infra"},
		{Kind: "skill", Name: "alpha", State: "drifted", Detail: "edited", Remediation: "re-run 'gridctl pack apply infra'"},
	}, true)
	got := out.String()
	if !strings.Contains(got, "\n  gridctl pack remove netops\n  gridctl pack remove sre\n  gridctl pack apply infra\n") {
		t.Fatalf("command remediation not printed as typed:\n%s", got)
	}
	if !strings.Contains(got, "\n  Re-run 'gridctl pack apply infra'\n") {
		t.Fatalf("prose remediation not capitalized:\n%s", got)
	}
}
