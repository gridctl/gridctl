package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/gridctl/gridctl/pkg/config"
	"github.com/gridctl/gridctl/pkg/output"
	"github.com/gridctl/gridctl/pkg/provisioner"
	"github.com/gridctl/gridctl/pkg/runtime"
	_ "github.com/gridctl/gridctl/pkg/runtime/docker" // Register DockerRuntime factory
	"github.com/gridctl/gridctl/pkg/service"
	"github.com/gridctl/gridctl/pkg/state"

	"github.com/spf13/cobra"
)

var destroyUnlink bool

// supervisedStop is the destroy view of one service entry. A lock entry
// is not ownership: OwnedPID is set only when the supervisor's main PID
// is the recorded daemon, or the unit was active. KillDaemon must not
// run on that PID.
type supervisedStop struct {
	present     bool
	kind        string
	path        string
	ownedPID    int
	stoppedUnit bool
}

// stopSupervisedService stops a loaded unit through its supervisor when
// a service entry exists. Tests replace it. killDaemonForDestroy is the
// path for a PID the supervisor does not own.
//
// destroyDaemonGoneTimeout bounds the keep-path wait for the recorded
// process to exit before a kept state file is rewritten. Tests shorten it.
var (
	stopSupervisedService    = defaultStopSupervised
	killDaemonForDestroy     = state.KillDaemon
	destroyDaemonGoneTimeout = 5 * time.Second
)

// destroyDaemonPoll is the keep-path poll interval.
const destroyDaemonPoll = 50 * time.Millisecond

func defaultStopSupervised(ctx context.Context, name string) (supervisedStop, error) {
	home, homeErr := state.Home()
	if homeErr != nil {
		return supervisedStop{}, homeErr
	}
	entry, lookErr := service.Lookup(ctx, home, name)
	if lookErr != nil || entry == nil {
		return supervisedStop{}, lookErr
	}
	kind := "systemd unit"
	if entry.Client == string(service.PlatformLaunchd) {
		kind = "launchd agent"
	}
	report, err := service.NewManager(home, newServiceSupervisor()).Stop(ctx, name)
	return supervisedStop{
		present:     report.Present,
		kind:        kind,
		path:        report.Path,
		ownedPID:    report.OwnedPID,
		stoppedUnit: report.StoppedUnit,
	}, err
}

var destroyCmd = &cobra.Command{
	Use:   "destroy <stack.yaml|stack-name>",
	Short: "Stop gateway daemon and remove containers",
	Long: `Stops the MCP gateway daemon and removes all containers for a stack.

Accepts either the stack YAML file or the stack name shown by
'gridctl status', so a moved or renamed file never blocks a teardown.

By default client configs are left untouched (linked clients simply point
at a stopped gateway). With --unlink, the entries declared in the stack's
link: block are also removed from their client configs.

Destroy tears down one stack. To reset gridctl itself (every stack,
projection, and client-config entry on this machine) use 'gridctl reset'.`,
	Example: `  gridctl destroy stack.yaml            Destroy by file
  gridctl destroy mystack               Destroy by stack name (see 'gridctl status')
  gridctl destroy stack.yaml --unlink   Also unlink clients declared in link:`,
	Args: cobra.ExactArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		return runDestroy(args[0])
	},
}

func init() {
	destroyCmd.Flags().BoolVar(&destroyUnlink, "unlink", false, "Also remove the stack's declared link: entries from client configs")
}

// resolveDestroyTarget resolves the destroy argument to a stack name and,
// when available, the loaded spec. A readable stack file takes precedence
// (the original behavior); anything else falls back to a stack name from
// state, so an unrelated file or directory with the same name never blocks
// a by-name teardown. When resolved by name, the spec is loaded best-effort
// from the recorded stack file so container-runtime warnings keep their
// gating.
func resolveDestroyTarget(arg string) (string, *config.Stack, error) {
	var fileErr error
	if info, err := os.Stat(arg); err == nil && info.Mode().IsRegular() {
		stack, loadErr := config.LoadStack(arg)
		if loadErr == nil {
			return stack.Name, stack, nil
		}
		fileErr = loadErr
	}

	st, err := state.Load(arg)
	if err != nil {
		if fileErr != nil {
			return "", nil, fmt.Errorf("failed to load stack: %w", fileErr)
		}
		states, _ := state.List()
		var names []string
		for _, s := range states {
			names = append(names, s.StackName)
		}
		if len(names) > 0 {
			return "", nil, fmt.Errorf("stack %q not found; known stacks: %s", arg, strings.Join(names, ", "))
		}
		return "", nil, fmt.Errorf("stack %q not found (not a stack file or a known stack name)", arg)
	}

	// Best-effort spec load; the recorded file may have moved since apply.
	if stack, loadErr := config.LoadStack(st.StackFile); loadErr == nil {
		return st.StackName, stack, nil
	}
	return st.StackName, nil, nil
}

func runDestroy(target string) error {
	printer := output.New()

	name, stack, err := resolveDestroyTarget(target)
	if err != nil {
		return err
	}

	// Resolve before any stop or state delete. A bad --runtime must leave
	// the daemon running and the state file in place. A non-flag failure
	// still follows the graceful path below.
	rt, rtErr := newCLIRuntimeFn()
	if errors.Is(rtErr, errRuntimeFlag) {
		return rtErr
	}
	if rt != nil {
		defer rt.Close()
	}

	printer.Info("Stopping stack", "name", name)

	// The spec is known before the lock. A missing spec cannot prove the
	// stack needed a runtime, so that case keeps today's delete behavior.
	needsRuntime := stack == nil || stack.NeedsContainerRuntime()
	specNeedsRuntime := stack != nil && stack.NeedsContainerRuntime()

	// Query before the state lock. The keep decision uses this answer, and
	// a miss must not skip the daemon stop below.
	var (
		statuses  []runtime.WorkloadStatus
		statusErr error
		queried   bool
	)
	if rt != nil {
		statuses, statusErr = rt.Status(context.Background(), name)
		queried = true
	}
	autoDetected := destroyRuntimeAutoDetected(runtimeFlag, os.Getenv("GRIDCTL_RUNTIME"))

	// Snapshot before the supervisor stop. A supervised daemon deletes
	// its state file as it exits, which is before this command loads it.
	var preStop *state.DaemonState
	if snap, snapErr := state.Load(name); snapErr == nil {
		preStop = snap
	}

	// A PID the supervisor owns is stopped through the supervisor.
	// KillDaemon escalates to SIGKILL after five seconds, and
	// Restart=on-failure would start that unit again. A lock entry
	// alone is not ownership: an inactive or not-loaded unit does not
	// own a daemon the user started by hand.
	stop, stopErr := stopSupervisedService(context.Background(), name)
	if stopErr != nil && stop.present {
		return fmt.Errorf("could not stop supervised gateway %s: %w", stop.path, stopErr)
	}
	if stop.stoppedUnit {
		fmt.Printf("Stopped %s %s; it stays enabled and starts again at the next user-manager start (login, or boot when linger is enabled). Run 'gridctl service uninstall %s' to remove it.\n", stop.kind, stop.path, name)
	}

	// Check for running daemon (with lock to prevent races with deploy).
	// hadState is recorded before Delete so a second destroy, or a stack
	// that was never started, does not warn about missing containers.
	var hadState bool
	var keptState bool
	var keptStackFile string
	// snapshotStillRunning is the supervised fallback whose process
	// outlived the wait. The file is already gone, so the later warning
	// must not say it was left as is or advise a by-name rerun.
	var snapshotStillRunning bool
	err = state.WithLock(name, 5*time.Second, func() error {
		st, loadErr := state.Load(name)
		fromSnapshot := false
		if loadErr != nil || st == nil {
			// A newer-schema file is not a missing file. Leave it alone.
			if !destroyCanUseSnapshot(preStop, stop, loadErr) {
				return nil
			}
			cp := *preStop
			st = &cp
			fromSnapshot = true
		}
		hadState = true

		// Reload after the supervisor stop. Kill a recorded PID the
		// supervisor did not own; leave an owned PID alone.
		if state.IsRunning(st) && st.PID != stop.ownedPID {
			printer.Info("Stopping gateway daemon", "pid", st.PID)
			if killErr := killDaemonForDestroy(st); killErr != nil {
				printer.Warn("could not kill daemon", "error", killErr)
			}
		}

		if queried && destroyKeepsState(hadState, specNeedsRuntime, len(statuses), statusErr, autoDetected) {
			// The daemon deletes the file on exit, and KillDaemon returns
			// as soon as it sends SIGKILL. Write the kept record only
			// after that process is gone, and never over a live PID.
			if !waitDaemonGone(st, destroyDaemonGoneTimeout) {
				if fromSnapshot {
					snapshotStillRunning = true
					return nil
				}
				printer.Warn("gateway is still running; the state file was left as is", "pid", st.PID)
				return nil
			}
			if saveErr := state.Save(keptStateRecord(st)); saveErr != nil {
				printer.Warn("could not keep state file", "error", saveErr)
				return nil
			}
			keptState = true
			keptStackFile = st.StackFile
			return nil
		}

		// Clean up state file. Delete is a no-op when the daemon already
		// removed it, including the supervised fallback above.
		if delErr := state.Delete(name); delErr != nil {
			printer.Warn("could not delete state file", "error", delErr)
		}
		return nil
	})
	if err != nil {
		printer.Warn("could not acquire lock", "error", err)
	}

	// Stop containers (best-effort when the runtime is unavailable).
	if rt == nil {
		if needsRuntime {
			printer.Warn("could not initialize runtime — container cleanup skipped", "error", runtimeErrSummary(rtErr))
		}
	} else {
		if snapshotStillRunning && preStop != nil {
			printer.Warn(destroySnapshotGoneWarning(name, rt.RuntimeInfo(), preStop.StackFile), "pid", preStop.PID)
		} else if destroyWarnsNoWorkloads(hadState, specNeedsRuntime, len(statuses), statusErr) {
			info := rt.RuntimeInfo()
			if keptState {
				printer.Warn(destroyKeptStateWarning(name, info, keptStackFile, stop.stoppedUnit))
			} else {
				printer.Warn(destroyNoContainersWarning(name, info))
			}
		}
		if err := rt.Down(context.Background(), name); err != nil {
			if needsRuntime {
				printer.Warn("container runtime unavailable — could not remove containers", "error", err)
			}
		}
	}

	if destroyUnlink {
		unlinkDeclaredClients(printer, provisioner.NewRegistry(), stack)
	}

	printer.Info("Stack stopped", "name", name)
	printer.Hint("Verify with 'gridctl status'")
	return nil
}

// destroyWarnsNoWorkloads reports whether destroy should warn that the
// resolved runtime answered with no containers. A missing state file, a
// stack that does not declare container workloads, and a status error
// (a ping failure) do not warn.
func destroyWarnsNoWorkloads(hadState, specNeedsRuntime bool, workloads int, statusErr error) bool {
	return hadState && specNeedsRuntime && statusErr == nil && workloads == 0
}

// destroyRuntimeAutoDetected reports whether the engine was chosen by
// detection rather than --runtime or GRIDCTL_RUNTIME. An empty value is
// the same as unset.
func destroyRuntimeAutoDetected(flag, env string) bool {
	return flag == "" && env == ""
}

// destroyKeepsState reports whether destroy should leave the state file
// in place after stopping the daemon. It is the no-workload warning case
// on an auto-detected engine: the containers may be on the other engine,
// and the state file is the only pointer to them. An explicit runtime
// still deletes the file.
func destroyKeepsState(hadState, specNeedsRuntime bool, workloads int, statusErr error, autoDetected bool) bool {
	return destroyWarnsNoWorkloads(hadState, specNeedsRuntime, workloads, statusErr) && autoDetected
}

// destroyNoContainersWarning names the runtime and socket that answered
// with no containers. The wording stays conditional: the command cannot
// tell a leak from a stack that had none. A nil info is the runtime.New
// fallback, which has no detected socket.
func destroyNoContainersWarning(name string, info *runtime.RuntimeInfo) string {
	where := "the default Docker endpoint"
	if info != nil {
		where = fmt.Sprintf("%s (%s)", info.DisplayName(), info.SocketPath)
	}
	return fmt.Sprintf("no containers found for stack %q on %s; if the stack was applied with a different runtime, rerun with --runtime <docker|podman>", name, where)
}

// destroyCanUseSnapshot reports whether a pre-stop snapshot may stand in
// for a state file the supervised daemon already deleted. Any other load
// error, including a newer schema, is not a missing file. A PID mismatch
// means the file disappeared for another reason.
func destroyCanUseSnapshot(snap *state.DaemonState, stop supervisedStop, loadErr error) bool {
	return snap != nil && loadErr != nil && os.IsNotExist(loadErr) &&
		stop.stoppedUnit && stop.ownedPID != 0 && snap.PID == stop.ownedPID
}

// waitDaemonGone reports whether the recorded process has exited.
// PID 0 and a dead PID return true immediately. A live PID is polled
// until it exits or timeout elapses.
func waitDaemonGone(st *state.DaemonState, timeout time.Duration) bool {
	if st == nil || !state.IsRunning(st) {
		return true
	}
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		remaining := time.Until(deadline)
		step := destroyDaemonPoll
		if step > remaining {
			step = remaining
		}
		if step > 0 {
			time.Sleep(step)
		}
		if !state.IsRunning(st) {
			return true
		}
	}
	return !state.IsRunning(st)
}

// keptStateRecord returns a copy with no PID and no gateway credential.
// The argument is not modified. Other fields are unchanged.
func keptStateRecord(st *state.DaemonState) *state.DaemonState {
	if st == nil {
		return nil
	}
	cp := *st
	cp.PID = 0
	cp.AuthToken = ""
	cp.AuthHeader = ""
	return &cp
}

// destroyKeptStateWarning is the auto-detected form of the no-containers
// warning. The kept file is the only pointer to containers on the other
// engine, and the next apply of this name deletes it. stackFile is the
// recorded path, used for the by-path rerun when set. stoppedUnit adds
// the enabled-unit sentence.
func destroyKeptStateWarning(name string, info *runtime.RuntimeInfo, stackFile string, stoppedUnit bool) string {
	where := "the default Docker endpoint"
	if info != nil {
		where = fmt.Sprintf("%s (%s)", info.DisplayName(), info.SocketPath)
	}
	msg := fmt.Sprintf("no containers found for stack %q on %s; the state file was kept. If the stack was applied with a different runtime, rerun with --runtime <docker|podman> to remove its containers.", name, where)
	// Single quotes mark the command so the sentence period is not part of
	// the path. A path a shell would split is quoted inside that command.
	if stackFile != "" {
		msg += fmt.Sprintf(" Rerun 'gridctl --runtime <docker|podman> destroy %s'.", destroyQuotePath(stackFile))
	}
	msg += fmt.Sprintf(" Do this before applying %q again: apply clears the kept state file.", name)
	if stoppedUnit {
		msg += fmt.Sprintf(" The unit is still enabled, its next start (login, or boot when linger is enabled) also clears the kept state file, and 'gridctl service uninstall %s' prevents that.", name)
	}
	return msg
}

// destroyQuotePath quotes a path that a shell would split. A plain path is
// left bare so the warning still contains the unquoted by-path form.
func destroyQuotePath(path string) string {
	if path == "" || !strings.ContainsAny(path, " \t\n'\"\\") {
		return path
	}
	return strconv.Quote(path)
}

// destroySnapshotGoneWarning is the still-running warning when the
// supervised daemon already deleted its state file. A by-name rerun cannot
// find that stack, so the advice names the recorded path.
func destroySnapshotGoneWarning(name string, info *runtime.RuntimeInfo, stackFile string) string {
	where := "the default Docker endpoint"
	if info != nil {
		where = fmt.Sprintf("%s (%s)", info.DisplayName(), info.SocketPath)
	}
	msg := fmt.Sprintf("gateway is still running and its state file is already gone; no containers found for stack %q on %s", name, where)
	if stackFile != "" {
		return msg + fmt.Sprintf(". Rerun 'gridctl --runtime <docker|podman> destroy %s' after it exits.", destroyQuotePath(stackFile))
	}
	return msg + ". A rerun by name will not find this stack."
}

// unlinkDeclaredClients removes the destroyed stack's declared link:
// entries from their client configs. Unlink resolves the same entry names
// reconcile writes (explicit name, gridctl-<group>, or gridctl); entries
// that are not linked are silent no-ops. Without a loadable spec (destroy
// by name after the stack file moved) the declared set is unknown, so we
// warn and skip rather than guess.
func unlinkDeclaredClients(printer *output.Printer, registry slugResolver, stack *config.Stack) {
	if stack == nil {
		printer.Warn("--unlink skipped: stack file not loadable, declared clients unknown (use 'gridctl unlink')")
		return
	}
	if len(stack.Link) == 0 {
		printer.Info("--unlink: stack declares no link: entries, nothing to remove")
		return
	}

	for _, entry := range stack.Link {
		prov, ok := registry.FindBySlug(entry.Client)
		if !ok {
			printer.Warn(fmt.Sprintf("Skipped %s: unknown client", entry.Client))
			continue
		}
		configPath, found := prov.Detect()
		if !found {
			continue // Nothing on this machine to unlink
		}
		serverName := entry.EffectiveName()
		err := prov.Unlink(configPath, serverName)
		switch {
		case errors.Is(err, provisioner.ErrNotLinked):
			// Declared but never linked here; nothing to do.
		case err != nil:
			printer.Warn(fmt.Sprintf("Failed to unlink %s: %s", prov.Name(), err))
		default:
			printer.Info(fmt.Sprintf("Unlinked %s (%s)", prov.Name(), serverName))
		}
	}
}
