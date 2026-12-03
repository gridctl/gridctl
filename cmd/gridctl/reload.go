package main

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/gridctl/gridctl/pkg/config"
	"github.com/gridctl/gridctl/pkg/reload"
	"github.com/gridctl/gridctl/pkg/service"
	"github.com/gridctl/gridctl/pkg/state"

	"github.com/spf13/cobra"
)

const reloadHTTPTimeout = 60 * time.Second

var reloadFormat string

func init() {
	reloadCmd.Flags().StringVar(&reloadFormat, "format", "text", "Output format: text or json (one object per stack)")
}

var reloadCmd = &cobra.Command{
	Use:   "reload [stack-name]",
	Short: "Reload configuration for a running stack",
	Long: `Triggers a hot reload of the stack configuration.

The stack must be running with the --watch flag, or you can call
this command to manually trigger a reload.

If no stack name is provided, reloads all running stacks.`,
	Args: cobra.MaximumNArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		if reloadFormat != "text" && reloadFormat != "json" {
			return fmt.Errorf("output format must be text or json")
		}
		if len(args) == 1 {
			return reloadStack(args[0])
		}
		return reloadAllStacks()
	},
}

func reloadStack(name string) error {
	// Try to find by stack name first
	st, err := state.Load(name)
	if err != nil {
		// Try to load as a file path
		stack, loadErr := config.LoadStack(name)
		if loadErr != nil {
			return fmt.Errorf("stack '%s' not found (not a running stack name or valid file path)", name)
		}
		// Found as file path, now look up by stack name
		st, err = state.Load(stack.Name)
		if err != nil {
			return fmt.Errorf("stack '%s' is not running", stack.Name)
		}
	}

	if !state.IsRunning(st) {
		return fmt.Errorf("stack '%s' is not running", st.StackName)
	}

	return callReloadAPI(st)
}

func reloadAllStacks() error {
	states, err := state.List()
	if err != nil {
		return fmt.Errorf("listing stacks: %w", err)
	}

	if len(states) == 0 {
		if reloadFormat != "json" {
			fmt.Println("No running stacks found")
		}
		return nil
	}

	var lastErr error
	for _, st := range states {
		if !state.IsRunning(&st) {
			continue
		}

		if reloadFormat != "json" {
			fmt.Printf("Reloading stack '%s'...\n", st.StackName)
		}
		if err := callReloadAPI(&st); err != nil {
			if reloadFormat != "json" {
				fmt.Printf("  Error: %v\n", err)
			}
			lastErr = err
		}
	}

	return lastErr
}

func callReloadAPI(st *state.DaemonState) error {
	url := fmt.Sprintf("http://localhost:%d/api/reload", st.Port)

	api := newDaemonAPIFor(*st, reloadHTTPTimeout)
	resp, err := api.Do(http.MethodPost, url, nil)
	if err != nil {
		return fmt.Errorf("calling reload API: %w", err)
	}
	defer resp.Body.Close()

	if authErr := api.describeUnauthorized(resp); authErr != nil {
		return authErr
	}
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return fmt.Errorf("reading response: %w", err)
	}

	var result reload.ReloadResult
	if err := json.Unmarshal(body, &result); err != nil {
		// Try to read as error message
		if resp.StatusCode != http.StatusOK {
			return fmt.Errorf("reload failed: HTTP %d", resp.StatusCode)
		}
		return fmt.Errorf("parsing response: %w", err)
	}

	if reloadFormat == "json" {
		if err := json.NewEncoder(os.Stdout).Encode(struct {
			Stack string `json:"stack"`
			*reload.ReloadResult
		}{st.StackName, &result}); err != nil {
			return fmt.Errorf("writing reload result: %w", err)
		}
	}
	if !result.Success || resp.StatusCode != http.StatusOK {
		return fmt.Errorf("reload failed: %s", result.Message)
	}
	if reloadFormat == "json" {
		noteSupervisedReload(st.StackName)
		return nil
	}

	// Print results
	fmt.Printf("Stack '%s' reloaded successfully\n", st.StackName)
	writeReloadLists(os.Stdout, &result)
	if result.Message != "" && reloadListCount(result) == 0 {
		fmt.Printf("  %s\n", result.Message)
	}
	noteSupervisedReload(st.StackName)
	return nil
}

func noteSupervisedReload(name string) {
	home, err := state.Home()
	if err != nil {
		return
	}
	entry, err := service.Lookup(context.Background(), home, name)
	if err != nil || entry == nil {
		return
	}
	msg := fmt.Sprintf("This gateway is supervised by %s; it was reloaded in place and not restarted.", entry.Path)
	if reloadFormat == "json" {
		fmt.Fprintln(os.Stderr, msg)
		return
	}
	fmt.Println(msg)
}

func writeReloadLists(w io.Writer, result *reload.ReloadResult) {
	if result == nil {
		return
	}
	if len(result.Added) > 0 {
		fmt.Fprintf(w, "  Added: %v\n", result.Added)
	}
	if len(result.Removed) > 0 {
		fmt.Fprintf(w, "  Removed: %v\n", result.Removed)
	}
	if len(result.Modified) > 0 {
		fmt.Fprintf(w, "  Modified: %v\n", result.Modified)
	}
	if len(result.Disabled) > 0 {
		fmt.Fprintf(w, "  Disabled: %v\n", result.Disabled)
	}
	if len(result.Enabled) > 0 {
		fmt.Fprintf(w, "  Enabled: %v\n", result.Enabled)
	}
	for _, item := range result.NeedsAuth {
		name := strings.TrimPrefix(item, "mcp-server:")
		fmt.Fprintf(w, "  %s requires authorization: run 'gridctl auth login %s'\n", name, name)
	}
	if len(result.Errors) > 0 {
		fmt.Fprintf(w, "  Errors: %v\n", result.Errors)
	}
}

func reloadListCount(result reload.ReloadResult) int {
	return len(result.Added) + len(result.Removed) + len(result.Modified) + len(result.Disabled) + len(result.Enabled)
}
