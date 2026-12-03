package main

import (
	"errors"
	"io"
	"strings"
	"testing"

	"github.com/gridctl/gridctl/pkg/output"
	"github.com/gridctl/gridctl/pkg/state"
)

func TestNewResetManagers_UnknownRuntime(t *testing.T) {
	t.Setenv(state.HomeEnv, t.TempDir())
	orig := runtimeFlag
	runtimeFlag = "unavailable-test-runtime"
	t.Cleanup(func() { runtimeFlag = orig })

	_, _, err := newResetManagers(output.NewWithWriter(io.Discard))
	if !errors.Is(err, errRuntimeFlag) {
		t.Fatalf("err = %v, want errRuntimeFlag", err)
	}
	if err == nil || !strings.Contains(err.Error(), "unknown runtime") {
		t.Fatalf("err = %v, want unknown runtime", err)
	}
}
