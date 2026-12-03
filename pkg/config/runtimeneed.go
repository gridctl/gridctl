package config

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
)

// DeclaredRuntimeNeed reports whether the enabled workloads declared in path
// need a container runtime, after the extends chain and the override chosen
// by sel. It does not expand variables, apply defaults, validate, or touch
// the variable store. status and doctor use it so a ${VAR} that only the
// daemon's environment can resolve does not turn a container-free stack
// into an unknown, and so an inline credential does not fail the read.
func DeclaredRuntimeNeed(ctx context.Context, path string, sel OverrideSelection) (bool, error) {
	stack, err := readDeclaredStack(ctx, path, sel)
	if err != nil {
		return false, err
	}
	return stack.NeedsContainerRuntime(), nil
}

// readDeclaredStack is the decode, extends, and override prefix of LoadStack
// and nothing after it. Variable expansion would log hints and fail a
// container-free stack whose header references a daemon-only variable.
func readDeclaredStack(ctx context.Context, path string, sel OverrideSelection) (*Stack, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("reading stack file: %w", err)
	}
	stack, err := DecodeStack(data)
	if err != nil {
		return nil, err
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	absPath, err := filepath.Abs(path)
	if err != nil {
		return nil, fmt.Errorf("resolving stack path: %w", err)
	}
	visited := map[string]bool{absPath: true}
	if err := resolveExtends(stack, absPath, visited, 0); err != nil {
		return nil, err
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	overridePath, found, err := DiscoverOverride(absPath, sel)
	if err != nil {
		return nil, err
	}
	if !found {
		return stack, nil
	}
	if err := mergeOverrideFile(stack, overridePath, false); err != nil {
		return nil, err
	}
	return stack, nil
}
