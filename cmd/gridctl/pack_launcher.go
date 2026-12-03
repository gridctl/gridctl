package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"path/filepath"
	"strings"
	"time"

	"github.com/gridctl/gridctl/pkg/config"
	"github.com/gridctl/gridctl/pkg/controller"
	"github.com/gridctl/gridctl/pkg/packops"
	"github.com/gridctl/gridctl/pkg/state"
)

// packStackLauncher is the CLI's StackLauncher. Deploy and stop write
// nothing to stdout; the pack table carries the outcome.
type packStackLauncher struct{}

func (packStackLauncher) Launch(ctx context.Context, opts packops.LaunchOptions) (packops.LaunchResult, error) {
	port := opts.Port
	if port == 0 {
		port = 8180
	}
	sc := controller.New(controller.Config{
		StackPath:    opts.StackPath,
		Port:         port,
		Replace:      opts.Replace,
		Quiet:        true,
		Silent:       true,
		Runtime:      runtimeFlag,
		LogLevel:     logLevel,
		OverridePath: opts.OverridePath,
	})
	if err := sc.Deploy(ctx); err != nil {
		return packops.LaunchResult{}, err
	}
	abs, err := filepath.Abs(opts.StackPath)
	if err != nil {
		return packops.LaunchResult{}, err
	}
	states, err := state.List()
	if err != nil {
		return packops.LaunchResult{}, err
	}
	for _, st := range states {
		if st.StackFile == abs && state.IsRunning(&st) {
			return packops.LaunchResult{StackName: st.StackName, Port: st.Port}, nil
		}
	}
	return packops.LaunchResult{}, fmt.Errorf("stack launched but no running daemon state was recorded for %s", opts.StackPath)
}

func (packStackLauncher) Reload(ctx context.Context, stackName string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	st, err := state.Load(stackName)
	if err != nil {
		return err
	}
	if st == nil || !state.IsRunning(st) {
		return fmt.Errorf("stack %q is not running", stackName)
	}
	url := fmt.Sprintf("http://localhost:%d/api/reload", st.Port)
	api := newDaemonAPIFor(*st, reloadHTTPTimeout)
	resp, err := api.Do(http.MethodPost, url, nil)
	if err != nil {
		return fmt.Errorf("calling reload API: %w", err)
	}
	defer resp.Body.Close()
	if err := api.describeUnauthorized(resp); err != nil {
		return err
	}
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return fmt.Errorf("reading reload response: %w", err)
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		msg := strings.TrimSpace(string(body))
		if msg == "" {
			msg = fmt.Sprintf("HTTP %d", resp.StatusCode)
		}
		return fmt.Errorf("reload failed: %s", msg)
	}
	return nil
}

func (packStackLauncher) Stop(ctx context.Context, stackName string) error {
	// Resolve before the lock. A bad --runtime returns with the daemon
	// still running and the state file in place. Any other failure still
	// stops the daemon: returning early would leave a container stack's
	// daemon running, and would fail pack remove of a container-free stack
	// on a host with no engine.
	rt, rtErr := newCLIRuntimeFn()
	if errors.Is(rtErr, errRuntimeFlag) {
		return rtErr
	}
	if rt != nil {
		defer rt.Close()
	}

	needsRuntime := true
	var stackFile string
	err := state.WithLock(stackName, 5*time.Second, func() error {
		st, loadErr := state.Load(stackName)
		if loadErr != nil || st == nil {
			needsRuntime = false
			return nil
		}
		stackFile = st.StackFile
		if state.IsRunning(st) {
			if killErr := state.KillDaemon(st); killErr != nil {
				return killErr
			}
		}
		return state.Delete(stackName)
	})
	if err != nil {
		return err
	}
	if stackFile != "" {
		if stack, loadErr := config.LoadStack(stackFile); loadErr == nil {
			needsRuntime = stack.NeedsContainerRuntime()
		}
	}
	if rtErr != nil {
		if needsRuntime {
			return rtErr
		}
		return nil
	}
	if rt == nil {
		return nil
	}
	if downErr := rt.Down(ctx, stackName); downErr != nil && needsRuntime {
		return downErr
	}
	return nil
}

func packStoredVariables() (map[string]bool, bool) {
	store, err := loadVault()
	if err != nil || store.IsLocked() {
		return nil, false
	}
	keys := map[string]bool{}
	for _, variable := range store.List() {
		keys[variable.Key] = true
	}
	return keys, true
}
