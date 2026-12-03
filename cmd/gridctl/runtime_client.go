package main

import (
	"errors"
	"fmt"
	"os"
	goruntime "runtime"
	"strings"

	"github.com/gridctl/gridctl/pkg/runtime"
	_ "github.com/gridctl/gridctl/pkg/runtime/docker" // register the DockerRuntime factory
)

// errRuntimeFlag marks a --runtime value that detection refused. Callers
// must return it before stopping a daemon, deleting state, or removing
// containers. A failed GRIDCTL_RUNTIME is not this error: the helper falls
// back to runtime.New, matching StackController.newRuntime.
var errRuntimeFlag = errors.New("--runtime could not be honored")

// fallbackChoice is the branch taken after DetectRuntime fails.
type fallbackChoice int

const (
	fallbackFlagError fallbackChoice = iota
	fallbackUseNew
	fallbackDetectionError
)

func (c fallbackChoice) String() string {
	switch c {
	case fallbackFlagError:
		return "flag-error"
	case fallbackUseNew:
		return "fallback"
	case fallbackDetectionError:
		return "detection-error"
	default:
		return fmt.Sprintf("fallbackChoice(%d)", int(c))
	}
}

// cliRuntimeFallback decides what to do when detection fails. A set flag is
// always an error. Otherwise the helper falls back to runtime.New in the
// same cases the daemon can still reach an engine: a non-empty
// GRIDCTL_RUNTIME (the controller falls back on that error), a non-unix
// DOCKER_HOST (detection skips tcp:// and ssh://), and Windows (the Docker
// client's default there is a named pipe detection never probes).
func cliRuntimeFallback(flag, gridctlRuntime, dockerHost, goos string) fallbackChoice {
	if flag != "" {
		return fallbackFlagError
	}
	if gridctlRuntime != "" {
		return fallbackUseNew
	}
	if dockerHost != "" && !strings.HasPrefix(dockerHost, "unix://") {
		return fallbackUseNew
	}
	if goos == "windows" {
		return fallbackUseNew
	}
	return fallbackDetectionError
}

// newCLIRuntimeFn is the production seam. Tests swap it when a non-flag
// failure cannot be forced on a host that already has an engine.
var newCLIRuntimeFn = newCLIRuntime

// newCLIRuntime resolves the container runtime the same way apply does.
func newCLIRuntime() (*runtime.Orchestrator, error) {
	info, err := runtime.DetectRuntime(runtime.DetectOptions{Explicit: runtimeFlag})
	if err == nil {
		return runtime.NewWithInfo(info)
	}
	switch cliRuntimeFallback(runtimeFlag, os.Getenv("GRIDCTL_RUNTIME"), os.Getenv("DOCKER_HOST"), goruntime.GOOS) {
	case fallbackFlagError:
		return nil, fmt.Errorf("%w: %w", errRuntimeFlag, err)
	case fallbackUseNew:
		return runtime.New()
	default:
		return nil, err
	}
}

// runtimeErrSummary returns the first line of err for a one-line warning.
func runtimeErrSummary(err error) string {
	if err == nil {
		return ""
	}
	msg := err.Error()
	if i := strings.IndexByte(msg, '\n'); i >= 0 {
		msg = msg[:i]
	}
	return strings.TrimRight(msg, "\r")
}
