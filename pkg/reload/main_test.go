package reload

import (
	"fmt"
	"os"
	"testing"

	"github.com/gridctl/gridctl/pkg/state"
)

// TestMain sandboxes HOME and clears GRIDCTL_HOME so no test can read or
// write an inherited gridctl home. The vault store locks under state.Home
// even when its data file is elsewhere. Per-test t.Setenv calls narrow
// the sandbox further.
func TestMain(m *testing.M) {
	home, err := os.MkdirTemp("", "gridctl-test-home-")
	if err != nil {
		fmt.Fprintln(os.Stderr, "creating sandbox home:", err)
		os.Exit(1)
	}
	if err := os.Setenv("HOME", home); err != nil {
		fmt.Fprintln(os.Stderr, "sandboxing HOME:", err)
		os.Exit(1)
	}
	if err := os.Unsetenv(state.HomeEnv); err != nil {
		fmt.Fprintln(os.Stderr, "clearing GRIDCTL_HOME:", err)
		os.Exit(1)
	}
	code := m.Run()
	os.RemoveAll(home) //nolint:errcheck // best-effort cleanup on exit
	os.Exit(code)
}
