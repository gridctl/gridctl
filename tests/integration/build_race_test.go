//go:build integration && !windows

package integration

import (
	"context"
	"os/exec"
	"testing"
)

func buildRace(ctx context.Context, t *testing.T, source, bin string, race bool) {
	t.Helper()
	args := []string{"build", "-o", bin, "."}
	if race {
		args = []string{"build", "-race", "-o", bin, "."}
	}
	cmd := exec.CommandContext(ctx, "go", args...)
	cmd.Dir = source
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("build %s: %v\n%s", bin, err, out)
	}
}
