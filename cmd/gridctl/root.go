package main

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"strings"

	"github.com/charmbracelet/lipgloss"
	"github.com/gridctl/gridctl/pkg/config"
	"github.com/gridctl/gridctl/pkg/logging"
	"github.com/gridctl/gridctl/pkg/output"
	"github.com/gridctl/gridctl/pkg/state"

	"github.com/spf13/cobra"
)

var (
	homeFlag     string
	runtimeFlag  string
	noColorFlag  bool
	logLevelFlag string
	// logLevel is the parsed global --log-level, consumed by subcommands
	// that configure their own slog handlers (apply, plan, serve).
	logLevel slog.Level
)

// Command group IDs for the grouped root help (see help.go).
const (
	groupStack   = "stack"
	groupCatalog = "catalog"
	groupClients = "clients"
	groupSkills  = "skills"
	groupConfig  = "config"
	groupObserve = "observability"
	groupSystem  = "system"
)

var rootCmd = &cobra.Command{
	Use:   "gridctl",
	Short: "Version-controlled agent setup and MCP gateway",
	Long: `Gridctl puts your agent setup in version control.

Define a stack of MCP servers in YAML, start them, and expose them through
one gateway. Keep skills, agent definitions, and global-context rules in
separate files.

Linking writes the gateway endpoint into a client config. Separate projection
commands place supported resources into selected client locations with
lockfile-tracked ownership. A pack imports the setup from a git repository.`,
	Example: `  gridctl apply stack.yaml     Deploy a stack of MCP servers
  gridctl link claude          Connect Claude Desktop to the gateway
  gridctl status               Show gateways and containers
  gridctl skill add <repo>     Import skills and agents from git
  gridctl pack add <repo>      Import a whole team pack
  gridctl destroy stack.yaml   Stop the stack and clean up`,
	// Runtime errors are printed exactly once by Execute; usage dumps are
	// reserved for flag and argument mistakes (see SetFlagErrorFunc below).
	SilenceUsage:  true,
	SilenceErrors: true,
	PersistentPreRunE: func(cmd *cobra.Command, args []string) error {
		// Record the build version before any command validates
		// requires.gridctl. The daemon child re-enters main, so this one
		// call covers the controller.
		config.SetRunningVersion(version)
		output.SetNoColor(noColorFlag)
		lvl, err := parseLogLevelFlag(logLevelFlag)
		if err != nil {
			return err
		}
		logLevel = lvl
		output.SetDefaultLevel(lvl)
		// Re-level the default slog logger only when the user asked for a
		// non-default level, so the stock output format stays untouched on
		// the happy path. Logs go to stderr; --json stdout stays clean.
		if lvl != slog.LevelInfo {
			slog.SetDefault(slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: lvl})))
		}
		// --home is sugar over GRIDCTL_HOME: set it in-process before any
		// path resolves, so the daemon child inherits it via os.Environ()
		// (a new argv flag would be dropped by the rebuilt daemon argv).
		if skipHomeForPolicyValidate(cmd) {
			return nil
		}
		if homeFlag != "" {
			abs, err := filepath.Abs(homeFlag)
			if err != nil {
				return fmt.Errorf("resolving --home: %w", err)
			}
			if err := os.Setenv(state.HomeEnv, abs); err != nil {
				return fmt.Errorf("setting %s: %w", state.HomeEnv, err)
			}
		}
		// Validate home resolution once, before any command runs, so path
		// helpers downstream never see an unresolvable home mid-operation.
		if _, err := state.Home(); err != nil {
			return err
		}
		// Disclose a non-default home once, on stderr, for commands that
		// mutate state; status/doctor print it in their own output. Silent
		// when default keeps output clean; silent when overridden is how
		// state gets destroyed in the wrong root.
		if state.HomeOverridden() && stateMutatingCommand(cmd) {
			home, _ := state.Home()
			fmt.Fprintf(os.Stderr, "home: %s (%s)\n", home, state.HomeEnv)
		}
		return nil
	},
}

// parseLogLevelFlag validates the global --log-level value. Unknown values
// are rejected rather than silently defaulting to info.
func parseLogLevelFlag(s string) (slog.Level, error) {
	switch strings.ToLower(s) {
	case "debug", "info", "warn", "warning", "error":
		return logging.ParseLevel(s), nil
	}
	return 0, fmt.Errorf("invalid --log-level %q (allowed: debug, info, warn, error)\nRun 'gridctl --help' for usage", s)
}

// stateMutatingCommand reports whether cmd (or an ancestor) is one of the
// verbs that writes gridctl or client state, the set that discloses a
// non-default home on stderr.
func stateMutatingCommand(cmd *cobra.Command) bool {
	mutating := map[string]bool{
		"apply": true, "serve": true, "reset": true, "link": true,
		"unlink": true, "project": true, "pack": true, "skill": true,
		"ctx": true, "import": true, "reload": true,
		"destroy": true, "service": true, "upgrade": true,
	}
	for c := cmd; c != nil; c = c.Parent() {
		if mutating[c.Name()] {
			return true
		}
	}
	return false
}

func init() {
	rootCmd.PersistentFlags().StringVar(&homeFlag, "home", "", "Replace the home directory for every gridctl path (state and client projections). Equivalent to setting GRIDCTL_HOME.")
	rootCmd.PersistentFlags().StringVar(&runtimeFlag, "runtime", "", "Container runtime to use (docker, podman). Auto-detected if not set.")
	rootCmd.PersistentFlags().BoolVar(&noColorFlag, "no-color", false, "Disable colored output (also honors NO_COLOR and TERM=dumb)")
	rootCmd.PersistentFlags().StringVar(&logLevelFlag, "log-level", "info", "Minimum log level: debug, info, warn, error")

	initHelp()

	rootCmd.AddGroup(
		&cobra.Group{ID: groupStack, Title: "STACK"},
		&cobra.Group{ID: groupCatalog, Title: "CATALOG"},
		&cobra.Group{ID: groupClients, Title: "CLIENTS"},
		&cobra.Group{ID: groupSkills, Title: "SKILLS"},
		&cobra.Group{ID: groupConfig, Title: "VARIABLES & PINS"},
		&cobra.Group{ID: groupObserve, Title: "OBSERVABILITY"},
		&cobra.Group{ID: groupSystem, Title: "SYSTEM"},
	)
	rootCmd.SetHelpCommandGroupID(groupSystem)
	rootCmd.SetCompletionCommandGroupID(groupSystem)

	// Flag mistakes keep a short usage pointer; runtime errors do not.
	rootCmd.SetFlagErrorFunc(func(cmd *cobra.Command, err error) error {
		wrapped := fmt.Errorf("%w\nRun '%s --help' for usage", err, cmd.CommandPath())
		if isCallOrToolsCommand(cmd) && commandRequestsJSON(cmd) {
			return newCommandError(true, localFailureEnvelope("", "", "input", reasonInvalidFlag, "invalid flag"), wrapped.Error(), false)
		}
		return wrapped
	})

	for cmd, group := range map[*cobra.Command]string{
		initCmd:      groupStack,
		applyCmd:     groupStack,
		planCmd:      groupStack,
		validateCmd:  groupStack,
		reloadCmd:    groupStack,
		enableCmd:    groupStack,
		disableCmd:   groupStack,
		destroyCmd:   groupStack,
		exportCmd:    groupStack,
		statusCmd:    groupStack,
		serveCmd:     groupStack,
		stopCmd:      groupStack,
		logsCmd:      groupStack,
		searchCmd:    groupCatalog,
		addCmd:       groupCatalog,
		callCmd:      groupObserve,
		toolsCmd:     groupObserve,
		linkCmd:      groupClients,
		groupsCmd:    groupClients,
		unlinkCmd:    groupClients,
		importCmd:    groupClients,
		projectCmd:   groupClients,
		ctxCmd:       groupClients,
		skillCmd:     groupSkills,
		packCmd:      groupSkills,
		activateCmd:  groupSkills,
		proposeCmd:   groupSkills,
		proposalsCmd: groupSkills,
		varCmd:       groupConfig,
		vaultCmd:     groupConfig, // hidden removal notice for the old var alias
		pinsCmd:      groupConfig,
		authCmd:      groupConfig,
		tracesCmd:    groupObserve,
		runsCmd:      groupObserve,
		telemetryCmd: groupObserve,
		optimizeCmd:  groupObserve,
		limitsCmd:    groupObserve,
		infoCmd:      groupSystem,
		doctorCmd:    groupSystem,
		resetCmd:     groupSystem,
		openCmd:      groupSystem,
		versionCmd:   groupSystem,
		upgradeCmd:   groupSystem,
		serviceCmd:   groupSystem,
	} {
		cmd.GroupID = group
		rootCmd.AddCommand(cmd)
	}
}

type execSession struct {
	helpErr error
}

var callOfflineHelp func(*cobra.Command, []string)

func Execute() {
	cmd, err := executeC()
	if err != nil {
		if !renderCommandError(os.Stdout, os.Stderr, cmd, err) {
			printCLIError(os.Stderr, cmd, err)
		}
		os.Exit(exitStatus(err))
	}
}

func executeC() (*cobra.Command, error) {
	if callOfflineHelp == nil {
		callOfflineHelp = callCmd.HelpFunc()
	}
	sess := &execSession{}
	callCmd.SetHelpFunc(func(cmd *cobra.Command, args []string) {
		positionals := callHelpPositionals(cmd, args)
		if len(positionals) == 0 {
			callOfflineHelp(cmd, args)
			return
		}
		if len(positionals) != 1 {
			asJSON := commandRequestsJSON(cmd)
			sess.helpErr = invalidCallErr(asJSON, "", "", "input", reasonInvalidTarget, "targeted help accepts one server or server__tool")
			return
		}
		if err := runCallHelp(cmd, positionals); err != nil {
			sess.helpErr = err
		}
	})
	cmd, err := rootCmd.ExecuteC()
	if sess.helpErr != nil {
		return cmd, sess.helpErr
	}
	return cmd, err
}

// printCLIError writes the single user-facing error line(s) for a failed
// command. Cobra's own printing is silenced globally, so this is the only
// place errors reach the terminal.
func printCLIError(w io.Writer, cmd *cobra.Command, err error) {
	prefix := "Error:"
	if output.ColorEnabled(w) {
		prefix = lipgloss.NewStyle().Foreground(output.ColorRed).Bold(true).Render(prefix)
	}
	fmt.Fprintf(w, "%s %s\n", prefix, err)

	// A stack file that does not exist is the classic first-run dead end;
	// point at the scaffold instead of leaving the user to guess.
	if isMissingStackFile(err) {
		fmt.Fprintln(w, "Run 'gridctl init' to scaffold a stack.yaml, or check the path")
	}

	// Unknown-command and argument-count mistakes lose cobra's own usage
	// output once SilenceUsage/SilenceErrors are set; restore a short help
	// pointer for them (flag mistakes carry theirs via SetFlagErrorFunc,
	// and suggestions stay embedded in the error itself).
	if !isUsageMistake(err) || strings.Contains(err.Error(), "--help' for usage") {
		return
	}
	path := "gridctl"
	if cmd != nil {
		path = cmd.CommandPath()
	}
	fmt.Fprintf(w, "Run '%s --help' for usage\n", path)
}

// isMissingStackFile reports whether err is a failed stack-file read on a
// path that does not exist (pkg/config wraps the os error, so errors.Is
// sees through the chain).
func isMissingStackFile(err error) bool {
	return errors.Is(err, fs.ErrNotExist) && strings.Contains(err.Error(), "reading stack file")
}

// isUsageMistake reports whether err is an invocation mistake (unknown
// command or wrong argument count) rather than a runtime failure. The
// prefixes match cobra's args.go error strings.
func isUsageMistake(err error) bool {
	msg := err.Error()
	for _, prefix := range []string{
		"unknown command",
		"accepts ",
		"requires at least",
		"requires exactly",
	} {
		if strings.HasPrefix(msg, prefix) {
			return true
		}
	}
	return false
}

var serveCmd = &cobra.Command{
	Use:   "serve",
	Short: "Start the API server and web UI without a stack",
	Long: `Starts the gridctl API server and web UI in stackless mode.

Vault and wizard endpoints are fully functional. Stack-dependent endpoints
return 503 until a stack is loaded via 'gridctl apply <stack.yaml>'.`,
	RunE: func(cmd *cobra.Command, args []string) error {
		return runServeStackless()
	},
}

func init() {
	serveCmd.Flags().IntVarP(&applyPort, "port", "p", 8180, "Port for the API server and web UI")
	serveCmd.Flags().StringVar(&applyBind, "bind", "", "Address to bind (default 127.0.0.1, loopback only)")
	serveCmd.Flags().BoolVar(&applyBindAll, "bind-all", false, "Bind every interface, making the API and web UI reachable from other hosts")
	serveCmd.Flags().BoolVar(&applyAllowUnauth, "insecure-allow-unauthenticated", false, "Allow a non-loopback bind with no authentication configured")
	serveCmd.Flags().BoolVarP(&applyForeground, "foreground", "f", false, "Run in foreground (don't daemonize)")
	serveCmd.Flags().BoolVar(&applyDaemonChild, "daemon-child", false, "Internal flag for daemon process")
	_ = serveCmd.Flags().MarkHidden("daemon-child")
	serveCmd.Flags().BoolVar(&applyPassphraseStdin, "passphrase-stdin", false, passphraseStdinUsage)
	addOverrideFlags(serveCmd)
}
