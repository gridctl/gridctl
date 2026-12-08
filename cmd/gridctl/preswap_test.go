package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/gridctl/gridctl/pkg/project"
	"github.com/gridctl/gridctl/pkg/skills"
	"github.com/gridctl/gridctl/pkg/state"
	"github.com/gridctl/gridctl/pkg/versions"
)

func TestCheckPreswap_Refusals(t *testing.T) {
	target := &versions.Schemas{DaemonState: 2, ProjectLock: 1, ImportLock: 8, ToolPins: "2", SkillPins: "1"}
	own := &versions.Schemas{DaemonState: 2, ProjectLock: 1, ImportLock: 8, ToolPins: "2", SkillPins: "1"}

	t.Run("daemon state", func(t *testing.T) {
		dir := preswapHome(t)
		writeJSON(t, filepath.Join(dir, "state", "netops.json"), `{"schema_version":3,"stack_name":"netops","stack_file":"","pid":1,"auth_token":"secret-token"}`)
		got := mustPreswap(t, preswapInput{
			TargetTag: "v1.0.0", Target: target, Own: own,
			StateDir: filepath.Join(dir, "state"),
		})
		if len(got.Refusals) != 1 {
			t.Fatalf("refusals = %v", got.Refusals)
		}
		assertHas(t, got.Refusals, "state/netops.json is schema version 3; v1.0.0 reads version 2")
		assertHas(t, got.Refusals, "gridctl destroy netops before rolling back")
		if strings.Contains(got.Refusals[0], "this gridctl reads") {
			t.Fatalf("duplicate current-binary line: %s", got.Refusals[0])
		}
		joined := strings.Join(append(got.Refusals, got.Warnings...), "\n")
		if strings.Contains(joined, "secret-token") || strings.Contains(joined, "auth_token") {
			t.Fatalf("refusal printed credential material:\n%s", joined)
		}
	})

	t.Run("daemon state newer than both, target older than current", func(t *testing.T) {
		dir := preswapHome(t)
		writeJSON(t, filepath.Join(dir, "state", "netops.json"), `{"schema_version":3,"stack_name":"netops","pid":1}`)
		older := *target
		older.DaemonState = 1
		got := mustPreswap(t, preswapInput{
			TargetTag: "v1.0.0", Target: &older, Own: own,
			StateDir: filepath.Join(dir, "state"),
		})
		if len(got.Refusals) != 1 {
			t.Fatalf("refusals = %v", got.Refusals)
		}
		assertHas(t, got.Refusals, "v1.0.0 reads version 1")
		if strings.Contains(got.Refusals[0], "this gridctl reads") {
			t.Fatalf("hid the target version: %s", got.Refusals[0])
		}
	})

	t.Run("daemon state above current only", func(t *testing.T) {
		dir := preswapHome(t)
		writeJSON(t, filepath.Join(dir, "state", "netops.json"), `{"schema_version":3,"stack_name":"netops","pid":1}`)
		newer := *target
		newer.DaemonState = 4
		got := mustPreswap(t, preswapInput{
			TargetTag: "v2.0.0", Target: &newer, Own: own,
			StateDir: filepath.Join(dir, "state"),
		})
		if len(got.Refusals) != 1 || !strings.Contains(got.Refusals[0], "this gridctl reads version 2") {
			t.Fatalf("refusals = %v", got.Refusals)
		}
	})

	t.Run("tool pins", func(t *testing.T) {
		dir := preswapHome(t)
		writeJSON(t, filepath.Join(dir, "state", "netops.json"), `{"schema_version":2,"stack_name":"netops","pid":1}`)
		pin := filepath.Join(dir, "pins", "netops.json")
		writeJSON(t, pin, `{"version":"3"}`)
		got := mustPreswap(t, pinInput(t, dir, target, own))
		assertHas(t, got.Refusals, pin+" is version 3; v1.0.0 reads version 2")
		assertHas(t, got.Refusals, "the daemon for netops will not start otherwise")
	})

	t.Run("tool pins version 3 against a version 3 target", func(t *testing.T) {
		dir := preswapHome(t)
		writeJSON(t, filepath.Join(dir, "state", "netops.json"), `{"schema_version":2,"stack_name":"netops","pid":1}`)
		writeJSON(t, filepath.Join(dir, "pins", "netops.json"), `{"version":"3"}`)
		reads3 := *target
		reads3.ToolPins = "3"
		got := mustPreswap(t, pinInput(t, dir, &reads3, own))
		for _, r := range got.Refusals {
			if strings.Contains(r, "pins") {
				t.Fatalf("version 3 pin file refused against a target that reads 3: %v", got.Refusals)
			}
		}
	})

	t.Run("skill pins", func(t *testing.T) {
		dir := preswapHome(t)
		writeJSON(t, filepath.Join(dir, "state", "netops.json"), `{"schema_version":2,"stack_name":"netops","pid":1}`)
		pin := filepath.Join(dir, "pins", "skills", "netops.json")
		writeJSON(t, pin, `{"version":"2"}`)
		got := mustPreswap(t, pinInput(t, dir, target, own))
		assertHas(t, got.Refusals, pin+" is version 2; v1.0.0 reads version 1")
	})

	t.Run("project lock", func(t *testing.T) {
		dir := preswapHome(t)
		lock := filepath.Join(dir, "project.lock.yaml")
		writeJSON(t, lock, "version: 2\nprojections: []\n")
		got := mustPreswap(t, preswapInput{
			TargetTag: "v1.0.0", Target: target, Own: own,
			ProjectLock: lock,
		})
		assertHas(t, got.Refusals, lock+" is version 2; v1.0.0 reads version 1")
		assertHas(t, got.Refusals, "~/.gridctl/project-migration-backup/")
	})

	t.Run("import lock", func(t *testing.T) {
		dir := preswapHome(t)
		lock := filepath.Join(dir, "skills.lock.yaml")
		writeJSON(t, lock, "version: 9\nsources:\n  pack:\n    pack:\n      name: netops\n")
		got := mustPreswap(t, preswapInput{
			TargetTag: "v1.0.0", Target: target, Own: own,
			ImportLock: lock,
		})
		assertHas(t, got.Refusals, lock+" is version 9; v1.0.0 reads version 8")
		assertHas(t, got.Refusals, "gridctl pack remove netops")
	})

	t.Run("stack floor including parent-only", func(t *testing.T) {
		dir := preswapHome(t)
		parent := filepath.Join(dir, "parent.yaml")
		child := filepath.Join(dir, "child.yaml")
		writeJSON(t, parent, "name: parent\nrequires:\n  gridctl: \">=1.1.0\"\n")
		writeJSON(t, child, "name: child\nextends: parent.yaml\n")
		writeJSON(t, filepath.Join(dir, "state", "netops.json"), `{"schema_version":2,"stack_name":"netops","stack_file":"`+child+`","pid":1}`)
		got := mustPreswap(t, preswapInput{
			TargetTag: "v1.0.0", Target: target, Own: own,
			StateDir: filepath.Join(dir, "state"),
		})
		assertHas(t, got.Refusals, "stack netops ("+parent+") requires gridctl >=1.1.0; v1.0.0 does not satisfy it.")
	})

	t.Run("pack floor from lockfile", func(t *testing.T) {
		dir := preswapHome(t)
		lock := filepath.Join(dir, "skills.lock.yaml")
		writeJSON(t, lock, "version: 8\nsources:\n  pack:\n    pack:\n      name: netops\n      requires: \">=1.1.0\"\n")
		got := mustPreswap(t, preswapInput{
			TargetTag: "v1.0.0", Target: target, Own: own,
			ImportLock: lock,
		})
		assertHas(t, got.Refusals, "pack netops requires gridctl >=1.1.0; v1.0.0 does not satisfy it.")
	})
}

func TestContextPinWarnings_AbsentSilentAndOlderTargetWarnsOnce(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("GRIDCTL_HOME", home)

	got := mustPreswap(t, preswapInput{TargetTag: "v0.1.0"})
	for _, line := range got.Warnings {
		if strings.Contains(line, "context pin") {
			t.Fatalf("absent file warned: %v", got.Warnings)
		}
	}

	path := filepath.Join(home, ".gridctl", "pins", "context", "global.json")
	writeJSON(t, path, `{"version":"2"}`)
	target := &versions.Schemas{ContextPins: "1"}
	got = mustPreswap(t, preswapInput{TargetTag: "v1.0.0-rc.3", Target: target})
	if len(got.Refusals) != 0 {
		t.Fatalf("context pins refused: %v", got.Refusals)
	}
	assertHas(t, got.Warnings, path+" is version 2; v1.0.0-rc.3 reads version 1 and will not read the context pin file")
	count := 0
	for _, line := range got.Warnings {
		if strings.Contains(line, "context pin") {
			count++
		}
	}
	if count != 1 {
		t.Fatalf("context pin warnings = %d: %v", count, got.Warnings)
	}

	writeJSON(t, path, `not-json`)
	got = mustPreswap(t, preswapInput{TargetTag: "v1.0.0-rc.3", Target: target})
	assertHas(t, got.Warnings, "could not be parsed; context pin compatibility is unknown")

	blank := &versions.Schemas{}
	writeJSON(t, path, `{"version":"1"}`)
	got = mustPreswap(t, preswapInput{TargetTag: "older", Target: blank})
	assertHas(t, got.Warnings, "older does not advertise a context pin version; context pin compatibility is unknown")

	got = mustPreswap(t, preswapInput{TargetTag: "v0.1.0"})
	for _, line := range got.Warnings {
		if strings.Contains(line, "context pin") {
			t.Fatalf("nil target warned about context pins: %v", got.Warnings)
		}
	}
	assertHas(t, got.Warnings, unknownSchemasWarning("v0.1.0"))
}

func TestCheckPreswap_WarningsAndForce(t *testing.T) {
	target := &versions.Schemas{DaemonState: 2, ProjectLock: 1, ImportLock: 8, ToolPins: "2", SkillPins: "1"}
	own := target

	t.Run("unknown schemas", func(t *testing.T) {
		got := mustPreswap(t, preswapInput{TargetTag: "v0.1.0-rc.3"})
		if len(got.Refusals) != 0 {
			t.Fatalf("refusals = %v", got.Refusals)
		}
		assertHas(t, got.Warnings, unknownSchemasWarning("v0.1.0-rc.3"))
	})

	t.Run("unknown pin version", func(t *testing.T) {
		dir := preswapHome(t)
		writeJSON(t, filepath.Join(dir, "state", "netops.json"), `{"schema_version":2,"stack_name":"netops","pid":1}`)
		writeJSON(t, filepath.Join(dir, "pins", "netops.json"), `{"version":"1"}`)
		blank := *target
		blank.ToolPins = ""
		got := mustPreswap(t, pinInput(t, dir, &blank, own))
		if len(got.Refusals) != 0 {
			t.Fatalf("refusals = %v", got.Refusals)
		}
		assertHas(t, got.Warnings, "warning: v1.0.0 does not advertise a tool pin version; pin compatibility for netops is unknown")
	})

	t.Run("unknown approvals version", func(t *testing.T) {
		dir := preswapHome(t)
		writeJSON(t, filepath.Join(dir, "state", "netops.json"), `{"schema_version":2,"stack_name":"netops","pid":1}`)
		writeJSON(t, filepath.Join(dir, "pins", "approvals", "skills", "netops.json"), `{"version":"1"}`)
		blank := *target
		blank.PinApprovals = ""
		got := mustPreswap(t, pinInput(t, dir, &blank, own))
		if len(got.Refusals) != 0 {
			t.Fatalf("refusals = %v", got.Refusals)
		}
		assertHas(t, got.Warnings, "warning: v1.0.0 does not advertise a skill approvals pin version; pin compatibility for netops is unknown")
	})

	t.Run("unparsable pin is not zero", func(t *testing.T) {
		dir := preswapHome(t)
		writeJSON(t, filepath.Join(dir, "state", "netops.json"), `{"schema_version":2,"stack_name":"netops","pid":1}`)
		writeJSON(t, filepath.Join(dir, "pins", "netops.json"), `{"version":"abc"}`)
		got := mustPreswap(t, pinInput(t, dir, target, own))
		if len(got.Refusals) != 0 {
			t.Fatalf("unparsable pin refused: %v", got.Refusals)
		}
		assertHas(t, got.Warnings, "which is not an integer")
	})

	t.Run("empty pin file version is compatible", func(t *testing.T) {
		dir := preswapHome(t)
		writeJSON(t, filepath.Join(dir, "state", "netops.json"), `{"schema_version":2,"stack_name":"netops","pid":1}`)
		writeJSON(t, filepath.Join(dir, "pins", "netops.json"), `{"version":""}`)
		got := mustPreswap(t, pinInput(t, dir, target, own))
		if len(got.Refusals) != 0 || len(got.Warnings) != 0 {
			t.Fatalf("result = %+v", got)
		}
	})

	t.Run("missing stack file warns", func(t *testing.T) {
		dir := preswapHome(t)
		missing := filepath.Join(dir, "gone.yaml")
		writeJSON(t, filepath.Join(dir, "state", "netops.json"), `{"schema_version":2,"stack_name":"netops","stack_file":"`+missing+`","pid":1}`)
		got := mustPreswap(t, preswapInput{
			TargetTag: "v1.0.0", Target: target, Own: own,
			StateDir: filepath.Join(dir, "state"),
		})
		if len(got.Refusals) != 0 {
			t.Fatalf("refusals = %v", got.Refusals)
		}
		assertHas(t, got.Warnings, "is missing")
	})

	t.Run("prerelease satisfies a range that includes it", func(t *testing.T) {
		dir := preswapHome(t)
		stack := filepath.Join(dir, "lab.yaml")
		writeJSON(t, stack, "name: lab\nrequires:\n  gridctl: \">=0.1.0\"\n")
		writeJSON(t, filepath.Join(dir, "state", "lab.json"), `{"schema_version":2,"stack_name":"lab","stack_file":"`+stack+`","pid":1}`)
		got := mustPreswap(t, preswapInput{
			TargetTag: "v1.0.0-rc.2", Target: target, Own: own,
			StateDir: filepath.Join(dir, "state"),
		})
		if len(got.Refusals) != 0 {
			t.Fatalf("rc should satisfy >=0.1.0: %v", got.Refusals)
		}
		writeJSON(t, stack, "name: lab\nrequires:\n  gridctl: \">=1.0.0\"\n")
		got = mustPreswap(t, preswapInput{
			TargetTag: "v1.0.0-rc.2", Target: target, Own: own,
			StateDir: filepath.Join(dir, "state"),
		})
		assertHas(t, got.Refusals, "does not satisfy it")
	})

	t.Run("force downgrades refusals", func(t *testing.T) {
		result := preswapResult{Refusals: []string{"project lock is newer"}, Warnings: []string{"warning: pin compatibility is unknown"}}
		proceed, lines := rollbackRefused("v1.0.0", result, true)
		if !proceed {
			t.Fatal("force did not proceed")
		}
		text := strings.Join(lines, "\n")
		if strings.Contains(text, "Rollback to") || strings.Contains(text, "Pass --force") {
			t.Fatalf("force printed a refusal block:\n%s", text)
		}
		if !strings.Contains(text, "warning: project lock is newer") || !strings.Contains(text, "warning: pin compatibility is unknown") {
			t.Fatalf("lines = %v", lines)
		}
		proceed, lines = rollbackRefused("v1.0.0", result, false)
		if proceed {
			t.Fatal("refusal proceeded")
		}
		text = strings.Join(lines, "\n")
		if !strings.Contains(text, "Rollback to v1.0.0 refused:") || !strings.Contains(text, "Pass --force to roll back anyway.") {
			t.Fatalf("lines = %v", lines)
		}
	})
}

func TestPreswapInputPathsMatchHelpers(t *testing.T) {
	home := t.TempDir()
	t.Setenv("GRIDCTL_HOME", home)
	u := &upgrader{home: home}
	in, err := u.preswapInput("v1.0.0", currentSchemas())
	if err != nil {
		t.Fatal(err)
	}
	wantState, err := state.StateDir()
	if err != nil {
		t.Fatal(err)
	}
	if in.StateDir != wantState {
		t.Fatalf("state dir = %s, helper = %s", in.StateDir, wantState)
	}
	if u.stateDir() != wantState {
		t.Fatalf("stateDir() = %s, helper = %s", u.stateDir(), wantState)
	}
	if in.ProjectLock != project.NewStore(home).Path() {
		t.Fatalf("project lock = %s, helper = %s", in.ProjectLock, project.NewStore(home).Path())
	}
	if in.ImportLock != skills.LockFilePath() {
		t.Fatalf("import lock = %s, helper = %s", in.ImportLock, skills.LockFilePath())
	}
	wantTool, err := state.PinsPath("lab")
	if err != nil {
		t.Fatal(err)
	}
	gotTool, err := in.ToolPin("lab")
	if err != nil {
		t.Fatal(err)
	}
	if gotTool != wantTool {
		t.Fatalf("tool pin = %s, helper = %s", gotTool, wantTool)
	}
	wantSkill, err := state.SkillPinsPath("lab")
	if err != nil {
		t.Fatal(err)
	}
	gotSkill, err := in.SkillPin("lab")
	if err != nil {
		t.Fatal(err)
	}
	if gotSkill != wantSkill {
		t.Fatalf("skill pin = %s, helper = %s", gotSkill, wantSkill)
	}
	wantSkillApprovals, err := state.SkillPinApprovalsPath("lab")
	if err != nil {
		t.Fatal(err)
	}
	gotSkillApprovals, err := in.SkillApprovals("lab")
	if err != nil {
		t.Fatal(err)
	}
	if gotSkillApprovals != wantSkillApprovals {
		t.Fatalf("skill approvals = %s, helper = %s", gotSkillApprovals, wantSkillApprovals)
	}
	wantToolApprovals, err := state.PinApprovalsPath("lab")
	if err != nil {
		t.Fatal(err)
	}
	gotToolApprovals, err := in.ToolApprovals("lab")
	if err != nil {
		t.Fatal(err)
	}
	if gotToolApprovals != wantToolApprovals {
		t.Fatalf("tool approvals = %s, helper = %s", gotToolApprovals, wantToolApprovals)
	}
	wantProposals, err := state.ProposalsDir()
	if err != nil {
		t.Fatal(err)
	}
	if in.ProposalsDir != wantProposals {
		t.Fatalf("proposals dir = %s, helper = %s", in.ProposalsDir, wantProposals)
	}
}

func TestProposalRefusals(t *testing.T) {
	target := &versions.Schemas{DaemonState: 2, ProjectLock: 1, ImportLock: 8, ToolPins: "2", SkillPins: "1", Proposals: "1"}

	t.Run("absent directory is silent", func(t *testing.T) {
		dir := filepath.Join(t.TempDir(), "proposals")
		got := mustPreswap(t, preswapInput{TargetTag: "v1.0.0", Target: target, ProposalsDir: dir})
		if len(got.Refusals) != 0 || len(got.Warnings) != 0 {
			t.Fatalf("result = %+v", got)
		}
	})

	t.Run("newer file refuses with the path named", func(t *testing.T) {
		dir := filepath.Join(t.TempDir(), "proposals")
		newer := filepath.Join(dir, "p-000000000002.json")
		writeJSON(t, filepath.Join(dir, "p-000000000001.json"), `{"version":"1","id":"p-000000000001"}`)
		writeJSON(t, newer, `{"version":"2","id":"p-000000000002"}`)
		writeJSON(t, filepath.Join(dir, ".p-000000000003-1.tmp"), `{"version":"9"}`)
		got := mustPreswap(t, preswapInput{TargetTag: "v1.0.0", Target: target, ProposalsDir: dir})
		if len(got.Refusals) != 1 {
			t.Fatalf("refusals = %v", got.Refusals)
		}
		assertHas(t, got.Refusals, newer+" is version 2; v1.0.0 reads version 1. Delete or move the proposal file before rolling back.")

		proceed, lines := rollbackRefused("v1.0.0", got, true)
		if !proceed {
			t.Fatal("force did not proceed")
		}
		assertHas(t, lines, "warning: "+newer+" is version 2")
		if proceed, _ := rollbackRefused("v1.0.0", got, false); proceed {
			t.Fatal("refusal proceeded without --force")
		}
	})

	t.Run("target without the key warns once", func(t *testing.T) {
		dir := filepath.Join(t.TempDir(), "proposals")
		writeJSON(t, filepath.Join(dir, "p-000000000001.json"), `{"version":"2"}`)
		writeJSON(t, filepath.Join(dir, "p-000000000002.json"), `{"version":"2"}`)
		blank := *target
		blank.Proposals = ""
		got := mustPreswap(t, preswapInput{TargetTag: "v1.0.0-rc.5", Target: &blank, ProposalsDir: dir})
		if len(got.Refusals) != 0 {
			t.Fatalf("refusals = %v", got.Refusals)
		}
		count := 0
		for _, line := range got.Warnings {
			if strings.Contains(line, "proposal") {
				count++
			}
		}
		if count != 1 {
			t.Fatalf("proposal warnings = %d: %v", count, got.Warnings)
		}
		assertHas(t, got.Warnings, "v1.0.0-rc.5 does not advertise a proposals version; proposal compatibility is unknown")
	})

	t.Run("unparsable file warns", func(t *testing.T) {
		dir := filepath.Join(t.TempDir(), "proposals")
		writeJSON(t, filepath.Join(dir, "p-000000000001.json"), `not-json`)
		writeJSON(t, filepath.Join(dir, "p-000000000002.json"), `{"version":"x"}`)
		got := mustPreswap(t, preswapInput{TargetTag: "v1.0.0", Target: target, ProposalsDir: dir})
		if len(got.Refusals) != 0 {
			t.Fatalf("refusals = %v", got.Refusals)
		}
		assertHas(t, got.Warnings, "could not be parsed; proposal compatibility is unknown")
		assertHas(t, got.Warnings, "which is not an integer; proposal compatibility is unknown")
	})

	t.Run("nil target does not check proposals", func(t *testing.T) {
		dir := filepath.Join(t.TempDir(), "proposals")
		writeJSON(t, filepath.Join(dir, "p-000000000001.json"), `{"version":"2"}`)
		got := mustPreswap(t, preswapInput{TargetTag: "v0.1.0", ProposalsDir: dir})
		for _, line := range append(got.Refusals, got.Warnings...) {
			if strings.Contains(line, "proposal") {
				t.Fatalf("nil target checked proposals: %v", got)
			}
		}
	})
}

func preswapHome(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	for _, sub := range []string{"state", "pins", "pins/skills"} {
		if err := os.MkdirAll(filepath.Join(dir, sub), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

func pinInput(t *testing.T, dir string, target, own *versions.Schemas) preswapInput {
	t.Helper()
	return preswapInput{
		TargetTag: "v1.0.0",
		Target:    target,
		Own:       own,
		StateDir:  filepath.Join(dir, "state"),
		ToolPin:   func(name string) (string, error) { return filepath.Join(dir, "pins", name+".json"), nil },
		SkillPin:  func(name string) (string, error) { return filepath.Join(dir, "pins", "skills", name+".json"), nil },
		SkillApprovals: func(name string) (string, error) {
			return filepath.Join(dir, "pins", "approvals", "skills", name+".json"), nil
		},
		ToolApprovals: func(name string) (string, error) {
			return filepath.Join(dir, "pins", "approvals", "tools", name+".json"), nil
		},
	}
}

func writeJSON(t *testing.T, path, body string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}

func mustPreswap(t *testing.T, in preswapInput) preswapResult {
	t.Helper()
	got, err := checkPreswap(t.Context(), in)
	if err != nil {
		t.Fatal(err)
	}
	return got
}

func assertHas(t *testing.T, lines []string, want string) {
	t.Helper()
	for _, line := range lines {
		if strings.Contains(line, want) {
			return
		}
	}
	t.Fatalf("missing %q in:\n%s", want, strings.Join(lines, "\n"))
}
