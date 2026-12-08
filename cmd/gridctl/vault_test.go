package main

import (
	"os"
	"strings"
	"testing"
)

const vaultRefusal = "gridctl vault was removed in v1.0.0-rc.11; use 'gridctl var' with the same arguments"

func TestVaultCommandRefuses(t *testing.T) {
	const secret = "s3cr3t-marker"
	tests := []struct {
		name string
		args []string
	}{
		{name: "bare", args: []string{"vault"}},
		{name: "subcommand", args: []string{"vault", "list"}},
		{name: "subcommand with flags", args: []string{"vault", "set", "FOO", "--plaintext", "--set", "production", "--value", secret}},
		{name: "nested subcommand", args: []string{"vault", "sets", "create", "x"}},
		{name: "json format", args: []string{"vault", "list", "--format", "json"}},
		{name: "help flag", args: []string{"vault", "--help"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			home := t.TempDir()
			t.Setenv("GRIDCTL_HOME", home)

			stdout, stderr, err := executeCommand(t, tt.args...)
			if err == nil {
				t.Fatal("expected the removal error, got nil")
			}
			if err.Error() != vaultRefusal {
				t.Errorf("error = %q, want %q", err.Error(), vaultRefusal)
			}
			if got := exitStatus(err); got != exitError {
				t.Errorf("exitStatus = %d, want %d", got, exitError)
			}
			if isUsageMistake(err) {
				t.Error("refusal must not be treated as a usage mistake")
			}
			if stdout != "" {
				t.Errorf("stdout = %q, want empty", stdout)
			}
			for _, arg := range tt.args[1:] {
				if strings.Contains(err.Error(), arg) {
					t.Errorf("error echoes argument %q", arg)
				}
			}
			for _, out := range []string{err.Error(), stdout, stderr} {
				if strings.Contains(out, secret) {
					t.Errorf("output contains the secret value: %q", out)
				}
			}
			entries, readErr := os.ReadDir(home)
			if readErr != nil {
				t.Fatalf("reading GRIDCTL_HOME: %v", readErr)
			}
			if len(entries) != 0 {
				t.Errorf("GRIDCTL_HOME is not empty: %v", entries)
			}
		})
	}
}

func TestVaultCommandIsHiddenTombstone(t *testing.T) {
	if !vaultCmd.Hidden {
		t.Error("vault command must stay hidden")
	}
	if n := len(vaultCmd.Commands()); n != 0 {
		t.Errorf("vault command has %d subcommands, want 0", n)
	}
	if vaultRefusal != errVaultRemoved.Error() {
		t.Errorf("errVaultRemoved = %q, want %q", errVaultRemoved.Error(), vaultRefusal)
	}
}

func TestHelpVaultNamesReplacement(t *testing.T) {
	t.Setenv("GRIDCTL_HOME", t.TempDir())
	stdout, stderr, err := executeCommand(t, "help", "vault")
	if err != nil {
		t.Fatalf("help vault: %v", err)
	}
	out := stdout + stderr
	for _, want := range []string{"gridctl var", vaultRemovedIn} {
		if !strings.Contains(out, want) {
			t.Errorf("help vault output missing %q:\n%s", want, out)
		}
	}
}
