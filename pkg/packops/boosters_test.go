package packops

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/gridctl/gridctl/pkg/pack"
	"github.com/gridctl/gridctl/pkg/skills"
	"github.com/gridctl/gridctl/pkg/state"
)

const (
	leftoverBaseSHA = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	leftoverFragSHA = "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"
	leftoverSRESHA  = "cccccccccccccccccccccccccccccccccccccccc"
	boostersRemoved = "pack boosters were removed in v1.0.0-rc.11"
)

const extendsManifest = `apiVersion: gridctl.dev/v1
kind: Pack
name: netops
skills: [alpha]
stack:
  file: servers.yaml
  extends: infra
`

type leftoverEnv struct {
	mgrs     *Managers
	imp      *skills.Importer
	home     string
	baseDir  string
	fragDir  string
	composed string
}

// leftoverFixture writes an import lockfile holding a base pack with a
// stack, a record that extends it, and the named extra records. A name in
// extraBoosters is another record extending infra; a name in others is a
// plain pack with no stack.
func leftoverFixture(t *testing.T, withBase bool, extraBoosters, others []string) leftoverEnv {
	t.Helper()
	mgrs, imp := testEnv(t)
	home, err := os.UserHomeDir()
	if err != nil {
		t.Fatal(err)
	}
	env := leftoverEnv{mgrs: mgrs, imp: imp, home: home}
	env.baseDir = PackCheckoutDir(home, "infra", leftoverBaseSHA)
	env.fragDir = PackCheckoutDir(home, "netops", leftoverFragSHA)
	env.composed = filepath.Join(PackCheckoutRoot(home, "infra"), composedDirName, "stack.yaml")
	writeFile(t, filepath.Join(env.baseDir, "stack.yaml"), "version: \"1\"\nname: infra\nmcp-servers:\n  - name: base\n    command: [\"echo\", \"base\"]\n")
	writeFile(t, filepath.Join(env.fragDir, "servers.yaml"), "version: \"1\"\nmcp-servers:\n  - name: extra\n    command: [\"echo\", \"extra\"]\n")
	writeFile(t, env.composed, "version: \"1\"\nname: infra\n")
	lf := &skills.LockFile{Sources: map[string]skills.LockedSource{
		"netops": {Repo: "https://example.com/netops.git", CommitSHA: leftoverFragSHA, Pack: &skills.LockedPack{
			Name:     "netops",
			Skills:   []string{"alpha"},
			Fragment: &skills.LockedFragment{Base: "infra", Path: "servers.yaml", Name: "infra", CheckoutDir: env.fragDir},
		}},
	}}
	if withBase {
		lf.Sources["infra"] = skills.LockedSource{Repo: "https://example.com/infra.git", CommitSHA: leftoverBaseSHA, Pack: &skills.LockedPack{
			Name:  "infra",
			Stack: &skills.LockedStack{Path: "stack.yaml", Name: "infra", CheckoutDir: env.baseDir},
		}}
	}
	for _, name := range extraBoosters {
		dir := PackCheckoutDir(home, name, leftoverSRESHA)
		writeFile(t, filepath.Join(dir, "servers.yaml"), "version: \"1\"\n")
		lf.Sources[name] = skills.LockedSource{Repo: "https://example.com/" + name + ".git", CommitSHA: leftoverSRESHA, Pack: &skills.LockedPack{
			Name:     name,
			Fragment: &skills.LockedFragment{Base: "infra", Path: "servers.yaml", Name: "infra", CheckoutDir: dir},
		}}
	}
	for _, name := range others {
		lf.Sources[name] = skills.LockedSource{Repo: "https://example.com/" + name + ".git", CommitSHA: leftoverSRESHA, Pack: &skills.LockedPack{Name: name}}
	}
	if err := skills.WriteLockFile(skills.LockFilePath(), lf); err != nil {
		t.Fatal(err)
	}
	return env
}

func writeFile(t *testing.T, path, body string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}

func saveRunning(t *testing.T, name, stackFile string) {
	t.Helper()
	if err := state.Save(&state.DaemonState{StackName: name, StackFile: stackFile, PID: os.Getpid(), Port: 9191}); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = state.Delete(name) })
}

func statusFor(t *testing.T, mgrs *Managers, name string) PackStatus {
	t.Helper()
	statuses, err := mgrs.Statuses(context.Background(), StatusOptions{Pack: name})
	if err != nil {
		t.Fatal(err)
	}
	if len(statuses) != 1 {
		t.Fatalf("statuses = %+v", statuses)
	}
	return statuses[0]
}

func rowOf(t *testing.T, rows []Row, kind string) Row {
	t.Helper()
	for _, row := range rows {
		if row.Kind == kind {
			return row
		}
	}
	t.Fatalf("no %s row in %+v", kind, rows)
	return Row{}
}

func lockedPackNames(t *testing.T) []string {
	t.Helper()
	lf, err := skills.ReadLockFile(skills.LockFilePath())
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, ps := range packSources(lf) {
		names = append(names, ps.Pack.Name)
	}
	return names
}

func TestAddAndLock_RefuseExtends(t *testing.T) {
	mgrs, imp := testEnv(t)
	home, _ := os.UserHomeDir()
	repo := packFixture(t, extendsManifest, map[string]string{"servers.yaml": "version: \"1\"\n"})
	assertRemoved := func(label string, err error) {
		t.Helper()
		if !errors.Is(err, pack.ErrBoostersRemoved) || !strings.Contains(err.Error(), boostersRemoved) {
			t.Fatalf("%s: err = %v", label, err)
		}
		if _, statErr := os.Stat(skills.LockFilePath()); !os.IsNotExist(statErr) {
			t.Fatalf("%s: import lockfile written: %v", label, statErr)
		}
		if _, statErr := os.Stat(filepath.Join(home, ".gridctl", "packs")); !os.IsNotExist(statErr) {
			t.Fatalf("%s: checkout created: %v", label, statErr)
		}
	}
	_, err := mgrs.Add(context.Background(), imp, AddOptions{Repo: repo})
	assertRemoved("add", err)
	_, err = mgrs.Add(context.Background(), imp, AddOptions{Repo: repo, DryRun: true})
	assertRemoved("add dry-run", err)
	_, err = Preview(context.Background(), PreviewOptions{Repo: repo})
	assertRemoved("preview", err)

	dir := t.TempDir()
	writeFile(t, filepath.Join(dir, pack.ManifestFileName), extendsManifest+"sources:\n  shared:\n    repo: https://example.invalid/shared.git\n")
	for _, check := range []bool{false, true} {
		_, err = Lock(context.Background(), LockOptions{Dir: dir, Check: check})
		assertRemoved("lock", err)
		if _, statErr := os.Stat(filepath.Join(dir, pack.LockFileName)); !os.IsNotExist(statErr) {
			t.Fatalf("lock check=%v wrote a lock file: %v", check, statErr)
		}
	}
}

func TestStatuses_LeftoverRows(t *testing.T) {
	env := leftoverFixture(t, true, nil, nil)

	booster := statusFor(t, env.mgrs, "netops")
	row := booster.Rows[0]
	if row.Kind != "stack" || row.Name != "servers.yaml" || row.State != "stale" || row.Detail != boostersRemoved || row.Remediation != "gridctl pack remove netops" {
		t.Fatalf("booster stack row = %+v", row)
	}
	if !booster.NeedsAttention {
		t.Fatal("leftover record does not need attention")
	}
	if booster.Info.Applied {
		t.Fatal("leftover record with no projections reports applied")
	}
	if booster.Info.Counts.Stack {
		t.Fatalf("counts = %+v", booster.Info.Counts)
	}

	base := statusFor(t, env.mgrs, "infra")
	frag := rowOf(t, base.Rows, "fragment")
	if frag.Name != "netops" || frag.State != "stale" || frag.Remediation != "gridctl pack remove netops" {
		t.Fatalf("fragment row = %+v", frag)
	}
	if frag.Detail != "servers.yaml (bbbbbbbb); "+boostersRemoved {
		t.Fatalf("fragment detail = %q", frag.Detail)
	}
	if !base.NeedsAttention {
		t.Fatal("base with a leftover record does not need attention")
	}
	if stack := rowOf(t, base.Rows, "stack"); stack.State != "missing" {
		t.Fatalf("base stack row = %+v", stack)
	}

	saveRunning(t, "infra", env.composed)
	base = statusFor(t, env.mgrs, "infra")
	stack := rowOf(t, base.Rows, "stack")
	if stack.State != "stale" || stack.Detail != "daemon is running from a composed stack left by pack boosters" {
		t.Fatalf("base stack row = %+v", stack)
	}
	if stack.Remediation != "gridctl pack remove netops\ngridctl pack apply infra" {
		t.Fatalf("base remediation = %q", stack.Remediation)
	}
}

func TestStatuses_ComposedWithoutLeftover(t *testing.T) {
	env := leftoverFixture(t, true, nil, nil)
	if _, err := env.mgrs.Remove(context.Background(), env.imp, "netops", RemoveOptions{}); err != nil {
		t.Fatal(err)
	}
	saveRunning(t, "infra", env.composed)
	stack := rowOf(t, statusFor(t, env.mgrs, "infra").Rows, "stack")
	if stack.State != "stale" || stack.Remediation != "re-run 'gridctl pack apply infra'" {
		t.Fatalf("stack row = %+v", stack)
	}
	if stack.Detail != "daemon is running from a composed stack left by pack boosters" {
		t.Fatalf("detail = %q", stack.Detail)
	}
}

func TestStatuses_LeftoverAppliedWithProjectedSkill(t *testing.T) {
	mgrs, imp := testEnv(t)
	ctx := context.Background()
	home, _ := os.UserHomeDir()
	repo := packFixture(t, testManifest, nil)
	if _, err := mgrs.Add(ctx, imp, AddOptions{Repo: repo}); err != nil {
		t.Fatal(err)
	}
	mgrs, _ = freshEnv(t, home)
	if _, err := mgrs.Apply(ctx, "team-pack", ApplyOptions{}); err != nil {
		t.Fatal(err)
	}
	err := skills.MutateLockFile(ctx, skills.LockFilePath(), func(lf *skills.LockFile) (bool, error) {
		name, src, ok := lf.FindPackSource("team-pack")
		if !ok {
			return false, errors.New("team-pack record missing")
		}
		src.Pack.Fragment = &skills.LockedFragment{Base: "infra", Path: "servers.yaml", Name: "infra"}
		lf.SetSource(name, *src)
		return true, nil
	})
	if err != nil {
		t.Fatal(err)
	}
	mgrs, _ = freshEnv(t, home)
	st := statusFor(t, mgrs, "team-pack")
	if !st.Info.Applied {
		t.Fatalf("projected leftover reports not applied: %+v", st.Rows)
	}
	if st.Rows[0].Kind != "stack" || st.Rows[0].State != "stale" {
		t.Fatalf("first row = %+v", st.Rows[0])
	}
}

func TestApply_LeftoverRecordRefused(t *testing.T) {
	env := leftoverFixture(t, true, nil, nil)
	launcher := &fakeLauncher{}
	env.mgrs.Launcher = launcher
	doc, err := env.mgrs.Apply(context.Background(), "netops", ApplyOptions{Force: true})
	if doc != nil || !errors.Is(err, pack.ErrBoostersRemoved) {
		t.Fatalf("doc = %+v err = %v", doc, err)
	}
	want := "pack 'netops' extends 'infra': " + boostersRemoved + "; run 'gridctl pack remove netops' and move the fragment's servers into a stack file"
	if err.Error() != want {
		t.Fatalf("message = %q", err.Error())
	}
	if len(launcher.calls) != 0 || len(launcher.stopped) != 0 {
		t.Fatalf("launcher called: %+v %+v", launcher.calls, launcher.stopped)
	}
	if _, statErr := os.Stat(filepath.Join(env.home, ".claude", "skills")); !os.IsNotExist(statErr) {
		t.Fatalf("skills were projected: %v", statErr)
	}
	if _, statErr := os.Stat(filepath.Join(env.home, ".gridctl", "project.lock.yaml")); !os.IsNotExist(statErr) {
		t.Fatalf("projection lock written: %v", statErr)
	}
}

func TestApply_BaseWithLeftoverIsErrorRow(t *testing.T) {
	env := leftoverFixture(t, true, []string{"sre"}, nil)
	saveRunning(t, "infra", env.composed)
	launcher := &fakeLauncher{}
	env.mgrs.Launcher = launcher
	for _, opts := range []ApplyOptions{{}, {Force: true}, {DryRun: true}} {
		doc, err := env.mgrs.Apply(context.Background(), "infra", opts)
		if err != nil {
			t.Fatal(err)
		}
		stack := rowOf(t, doc.Rows, "stack")
		if stack.Action != "error" || !strings.Contains(stack.Detail, boostersRemoved) ||
			!strings.Contains(stack.Detail, "netops") || !strings.Contains(stack.Detail, "sre") {
			t.Fatalf("opts %+v: stack row = %+v", opts, stack)
		}
		if stack.Remediation != "gridctl pack remove netops\ngridctl pack remove sre\ngridctl pack apply infra" {
			t.Fatalf("opts %+v: remediation = %q", opts, stack.Remediation)
		}
	}
	if len(launcher.calls) != 0 {
		t.Fatalf("launcher called: %+v", launcher.calls)
	}
	st, err := state.Load("infra")
	if err != nil {
		t.Fatal(err)
	}
	if st.StackFile != env.composed {
		t.Fatalf("daemon state changed: %+v", st)
	}
}

// pinningLauncher records the launched stack as the running daemon, as
// the CLI launcher's deploy does.
type pinningLauncher struct {
	fakeLauncher
	t *testing.T
}

func (p *pinningLauncher) Launch(ctx context.Context, opts LaunchOptions) (LaunchResult, error) {
	res, err := p.fakeLauncher.Launch(ctx, opts)
	if err == nil {
		saveRunning(p.t, "infra", opts.StackPath)
	}
	return res, err
}

func TestRemove_LeftoverThenApplyBase(t *testing.T) {
	env := leftoverFixture(t, true, nil, []string{"tools"})
	saveRunning(t, "infra", env.composed)
	launcher := &pinningLauncher{fakeLauncher: fakeLauncher{result: LaunchResult{StackName: "infra", Port: 9191}}, t: t}
	env.mgrs.Launcher = launcher

	doc, err := env.mgrs.Remove(context.Background(), env.imp, "netops", RemoveOptions{})
	if err != nil {
		t.Fatal(err)
	}
	stack := rowOf(t, doc.Rows, "stack")
	if stack.Action != "removed" || stack.Name != "servers.yaml" || stack.Remediation != "gridctl pack apply infra" {
		t.Fatalf("stack row = %+v", stack)
	}
	if !strings.Contains(stack.Detail, "'infra' is still running a composed stack that includes this pack's servers") {
		t.Fatalf("detail = %q", stack.Detail)
	}
	if len(launcher.calls) != 0 || len(launcher.stopped) != 0 {
		t.Fatalf("launcher called: %+v %+v", launcher.calls, launcher.stopped)
	}
	if _, statErr := os.Stat(PackCheckoutRoot(env.home, "netops")); !os.IsNotExist(statErr) {
		t.Fatalf("checkout remains: %v", statErr)
	}
	if _, statErr := os.Stat(env.composed); statErr != nil {
		t.Fatalf("composed file removed while in use: %v", statErr)
	}
	if got := strings.Join(lockedPackNames(t), ","); got != "infra,tools" {
		t.Fatalf("lockfile packs = %s", got)
	}

	applyDoc, err := env.mgrs.Apply(context.Background(), "infra", ApplyOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if len(launcher.calls) != 1 {
		t.Fatalf("launches = %+v", launcher.calls)
	}
	call := launcher.calls[0]
	if call.StackPath != filepath.Join(env.baseDir, "stack.yaml") || !call.Replace {
		t.Fatalf("launch = %+v", call)
	}
	if row := rowOf(t, applyDoc.Rows, "stack"); row.Action != "replaced" {
		t.Fatalf("stack row = %+v", row)
	}
	if _, statErr := os.Stat(filepath.Dir(env.composed)); !os.IsNotExist(statErr) {
		t.Fatalf("composed dir remains after replace: %v", statErr)
	}
	if _, statErr := os.Stat(env.baseDir); statErr != nil {
		t.Fatalf("pinned checkout pruned: %v", statErr)
	}
}

func TestRemove_LeftoverComposedDirLifecycle(t *testing.T) {
	env := leftoverFixture(t, true, []string{"sre"}, nil)
	launcher := &fakeLauncher{}
	env.mgrs.Launcher = launcher

	dry, err := env.mgrs.Remove(context.Background(), env.imp, "sre", RemoveOptions{DryRun: true})
	if err != nil {
		t.Fatal(err)
	}
	if row := rowOf(t, dry.Rows, "stack"); row.Action != "would-remove" || row.Detail != "would remove the checkout" || row.Name != "servers.yaml" {
		t.Fatalf("dry-run row = %+v", row)
	}
	if _, statErr := os.Stat(PackCheckoutRoot(env.home, "sre")); statErr != nil {
		t.Fatalf("dry-run removed the checkout: %v", statErr)
	}

	if _, err := env.mgrs.Remove(context.Background(), env.imp, "sre", RemoveOptions{}); err != nil {
		t.Fatal(err)
	}
	if _, statErr := os.Stat(env.composed); statErr != nil {
		t.Fatalf("composed dir removed while another record is attached: %v", statErr)
	}
	doc, err := env.mgrs.Remove(context.Background(), env.imp, "netops", RemoveOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if row := rowOf(t, doc.Rows, "stack"); row.Action != "removed" || row.Remediation != "" {
		t.Fatalf("stack row = %+v", row)
	}
	if _, statErr := os.Stat(filepath.Dir(env.composed)); !os.IsNotExist(statErr) {
		t.Fatalf("composed dir remains: %v", statErr)
	}
	if len(launcher.calls) != 0 {
		t.Fatalf("launcher called: %+v", launcher.calls)
	}
}

func TestRemove_BaseWithLeftoverAttached(t *testing.T) {
	env := leftoverFixture(t, true, nil, nil)
	env.mgrs.Launcher = &fakeLauncher{}
	doc, err := env.mgrs.Remove(context.Background(), env.imp, "infra", RemoveOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if row := rowOf(t, doc.Rows, "stack"); row.Action != "removed" {
		t.Fatalf("stack row = %+v", row)
	}
	if got := strings.Join(lockedPackNames(t), ","); got != "netops" {
		t.Fatalf("lockfile packs = %s", got)
	}
}

func TestRemove_LeftoverWithoutBase(t *testing.T) {
	env := leftoverFixture(t, false, nil, nil)
	doc, err := env.mgrs.Remove(context.Background(), env.imp, "netops", RemoveOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if row := rowOf(t, doc.Rows, "stack"); row.Action != "removed" || row.Remediation != "" {
		t.Fatalf("stack row = %+v", row)
	}
	if names := lockedPackNames(t); len(names) != 0 {
		t.Fatalf("lockfile packs = %v", names)
	}
}

func TestRemove_LeftoverWithOtherAttachedWhileComposedRuns(t *testing.T) {
	env := leftoverFixture(t, true, []string{"sre"}, nil)
	saveRunning(t, "infra", env.composed)
	launcher := &fakeLauncher{}
	env.mgrs.Launcher = launcher

	doc, err := env.mgrs.Remove(context.Background(), env.imp, "netops", RemoveOptions{})
	if err != nil {
		t.Fatal(err)
	}
	stack := rowOf(t, doc.Rows, "stack")
	if stack.Action != "removed" || stack.Remediation != "gridctl pack remove sre\ngridctl pack apply infra" {
		t.Fatalf("stack row = %+v", stack)
	}
	if _, statErr := os.Stat(env.composed); statErr != nil {
		t.Fatalf("composed file removed while in use: %v", statErr)
	}
	if len(launcher.calls) != 0 || len(launcher.stopped) != 0 {
		t.Fatalf("launcher called: %+v %+v", launcher.calls, launcher.stopped)
	}
	if got := strings.Join(lockedPackNames(t), ","); got != "infra,sre" {
		t.Fatalf("lockfile packs = %s", got)
	}
}
