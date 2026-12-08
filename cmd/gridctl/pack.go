package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"

	gitpkg "github.com/gridctl/gridctl/pkg/git"
	"github.com/gridctl/gridctl/pkg/hooksync"
	"github.com/gridctl/gridctl/pkg/output"
	"github.com/gridctl/gridctl/pkg/pack"
	"github.com/gridctl/gridctl/pkg/packops"
	"github.com/gridctl/gridctl/pkg/skills"
	"github.com/gridctl/gridctl/pkg/state"
	"github.com/gridctl/gridctl/pkg/wiring"
	"github.com/jedib0t/go-pretty/v6/table"
	"github.com/spf13/cobra"
)

var packCmd = &cobra.Command{
	Use:   "pack",
	Short: "Import and apply team packs (skills + agents + rules + wiring)",
	Long: `A pack is a git repo carrying a ` + pack.ManifestFileName + ` manifest that
selects skills, agents, context rule fragments, gateway wiring, and an
optional stack file, so one import configures a whole setup. A manifest
can declare named external git sources and select skills and agents from
those repositories. They are pinned by commit and treated as the pack's
own. 'pack add'
imports the selection and pins a carried stack through the same origin
pipeline (security scan, --trust gate, drift-safe updates) that
'gridctl skill add' uses; 'pack apply' starts that stack, then
projects the selection through the same engines as 'gridctl skill project sync',
'gridctl ctx sync', and 'gridctl project sync --kind wiring', scoped to
the pack; 'pack remove' cascades: projections are unsynced and wiring
records cleaned before the registry entries go.

Packs never introduce hidden state: every projection is tagged with the
pack name in the unified project lockfile, and the underlying verbs keep
working on the same resources.`,
	Example: `  gridctl pack add https://github.com/acme/team-pack
  gridctl pack apply team-pack
  gridctl pack status
  gridctl pack remove team-pack`,
}

// newPackManagers builds the packops engine against the user's home.
func newPackManagers() (*packops.Managers, error) {
	home, err := state.Home()
	if err != nil {
		return nil, fmt.Errorf("resolving home directory: %w", err)
	}
	sm, err := newSkillProjectManager()
	if err != nil {
		return nil, err
	}
	am, err := newAgentProjectManager()
	if err != nil {
		return nil, err
	}
	wm, err := wiring.NewManager()
	if err != nil {
		return nil, err
	}
	cm, err := newContextManager()
	if err != nil {
		return nil, err
	}
	hm, err := hooksync.NewManager(registryDir())
	if err != nil {
		return nil, err
	}
	return &packops.Managers{
		Skills: sm, Agents: am, Hooks: hm, Wiring: wm, Contexts: cm, Home: home,
		Launcher:        packStackLauncher{},
		StoredVariables: packStoredVariables,
	}, nil
}

// --- pack add ---

var (
	packAddRef            string
	packAddPath           string
	packAddTrust          bool
	packAddDryRun         bool
	packAddFormat         string
	packAddJSON           *bool
	packAddAuthToken      string
	packAddAuthTokenStdin bool
	packAddVaultKey       string
	packAddSSHKey         string
	packAddSourceAuth     []string
	packAddLocked         bool
	packAddIgnoreLock     bool
)

var packAddCmd = &cobra.Command{
	Use:   "add <repo-url>",
	Short: "Import a pack from a git repository",
	Long: `Clones the repository, reads ` + pack.ManifestFileName + ` at its root, and
imports exactly the manifest's selection of skills, agents, rule
fragments, and hooks into the local stores (empty skill and agent lists mean
everything discovered in the pack repository; external sources are never
import-all; rules and hooks are opt-in, an empty list means none). Declared
sources print a Sources: block after the import line. --source-auth
overrides one source (name=vault-key:KEY or name=ssh-key:path). Nothing
touches client files or the gateway; that is 'pack apply'.

Manifest-selected names the repository does not contain are reported as
unresolved (exit 1); the rest of the pack still imports. A failed source
is exit 1 even when no selection names it.

An unsatisfied requires.gridctl floor exits 1 and imports nothing.

Exit codes:
  0  imported cleanly
  1  partial (unresolved selections, skipped resources, or a failed source), an unsatisfied requires.gridctl floor,
     or a manifest that declares stack.extends
  2  infrastructure error (clone, auth, missing or invalid manifest)`,
	Args:    cobra.ExactArgs(1),
	PreRunE: validatePackAddFlags,
	RunE: func(cmd *cobra.Command, args []string) error {
		format, err := resolveFormat(packAddFormat, cmd.Flags().Changed("format"), *packAddJSON)
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(ctxExitInfrastructure)
		}
		store, err := loadRegistry()
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(ctxExitInfrastructure)
		}
		imp := newImporter(store)
		mgrs, err := newPackManagers()
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(ctxExitInfrastructure)
		}
		authCfg, err := packAddAuth(os.Stderr, os.Stdin, packAddAuthToken, packAddAuthTokenStdin, packAddVaultKey, packAddSSHKey, args[0])
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(ctxExitInfrastructure)
		}
		sourceAuth, err := sourceAuthFromFlags(packAddSourceAuth)
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(ctxExitInfrastructure)
		}
		if exit := runPackAdd(cmd.Context(), os.Stdout, os.Stderr, mgrs, imp, args[0], packAddRef, packAddPath, packAddTrust, packAddDryRun, format, authCfg, sourceAuth); exit != ctxExitOK {
			os.Exit(exit)
		}
		return nil
	},
}

// packAddAuth builds auth for pack add. Explicit flags always win and skip
// the lockfile. With no auth flags, a repo already in the lockfile reuses
// its stored vault reference or ssh-key path. A missing or unreadable
// lockfile, or an unknown source, yields ambient auth. A resolver error is
// returned so the caller can exit 2, the same as a --vault-key failure.
func packAddAuth(stderr io.Writer, stdin io.Reader, token string, tokenStdin bool, vaultKey, sshKey, repo string) (skills.AuthConfig, error) {
	if token != "" || tokenStdin || vaultKey != "" || sshKey != "" {
		return buildAuthConfigFromFlags(stderr, stdin, token, tokenStdin, vaultKey, sshKey)
	}
	return storedPackAuthFromLock(skills.LockFilePath(), repo)
}

// storedPackAuthFromLock reads the lockfile source for repo and rebuilds
// its stored auth. A missing or unreadable lockfile, or an unknown source,
// yields the zero value. Resolver failures are returned.
func storedPackAuthFromLock(lockPath, repo string) (skills.AuthConfig, error) {
	if lockPath == "" || repo == "" {
		return skills.AuthConfig{}, nil
	}
	lf, err := skills.ReadLockFile(lockPath)
	if err != nil {
		return skills.AuthConfig{}, nil
	}
	src, ok := lf.Sources[skills.RepoToName(repo)]
	if !ok {
		return skills.AuthConfig{}, nil
	}
	return skills.ResolveStoredAuth(src.StoredAuth(), cliCredentialResolver)
}

// runPackAdd clones, resolves the manifest selection, and imports.
func validatePackAddFlags(cmd *cobra.Command, args []string) error {
	if packAddLocked && packAddIgnoreLock {
		fmt.Fprintln(os.Stderr, "--locked and --ignore-lock cannot be used together")
		os.Exit(ctxExitInfrastructure)
	}
	if err := validateSkillAuthFlags(&packAddAuthToken, &packAddVaultKey, &packAddAuthTokenStdin)(cmd, args); err != nil {
		return err
	}
	for _, raw := range packAddSourceAuth {
		if _, _, err := parseSourceAuth(raw); err != nil {
			return err
		}
	}
	return nil
}

func parseSourceAuth(raw string) (string, skills.AuthConfig, error) {
	name, rest, ok := strings.Cut(raw, "=")
	if !ok || name == "" {
		return "", skills.AuthConfig{}, fmt.Errorf("invalid --source-auth %q (want <name>=vault-key:<KEY> or <name>=ssh-key:<path>)", raw)
	}
	switch {
	case strings.HasPrefix(rest, "vault-key:"):
		key := strings.TrimPrefix(rest, "vault-key:")
		if key == "" {
			return "", skills.AuthConfig{}, fmt.Errorf("invalid --source-auth %q: vault key is empty", raw)
		}
		return name, skills.AuthConfig{Method: "token", CredentialRef: "${var:" + key + "}"}, nil
	case strings.HasPrefix(rest, "ssh-key:"):
		keyPath := strings.TrimPrefix(rest, "ssh-key:")
		if keyPath == "" {
			return "", skills.AuthConfig{}, fmt.Errorf("invalid --source-auth %q: ssh key path is empty", raw)
		}
		return name, skills.AuthConfig{Method: "ssh-key", SSHKeyPath: keyPath}, nil
	default:
		return "", skills.AuthConfig{}, fmt.Errorf("invalid --source-auth %q (want <name>=vault-key:<KEY> or <name>=ssh-key:<path>)", raw)
	}
}

func sourceAuthFromFlags(raw []string) (map[string]skills.AuthConfig, error) {
	if len(raw) == 0 {
		return nil, nil
	}
	out := make(map[string]skills.AuthConfig, len(raw))
	for _, item := range raw {
		name, cfg, err := parseSourceAuth(item)
		if err != nil {
			return nil, err
		}
		if cfg.CredentialRef != "" {
			token, err := cliCredentialResolver(cfg.CredentialRef)
			if err != nil {
				return nil, err
			}
			cfg.Token = token
		}
		if cfg.Method == "ssh-key" {
			abs, err := filepath.Abs(cfg.SSHKeyPath)
			if err != nil {
				return nil, fmt.Errorf("resolving ssh key path: %w", err)
			}
			cfg.SSHKeyPath = abs
		}
		out[name] = cfg
	}
	return out, nil
}

func runPackAdd(ctx context.Context, stdout, stderr io.Writer, mgrs *packops.Managers, imp *skills.Importer, repo, ref, path string, trust, dryRun bool, format string, auth skills.AuthConfig, sourceAuth map[string]skills.AuthConfig) int {
	// Path scopes discovery to a subdirectory. It has to be passed here as
	// well as over REST: 'pack add' is the documented update verb, so a CLI
	// re-add that dropped it would silently re-resolve the whole repository
	// and overwrite the pack record with a wider set.
	res, err := mgrs.Add(ctx, imp, packops.AddOptions{
		Repo: repo, Ref: ref, Path: path, Trust: trust, DryRun: dryRun, Auth: auth,
		SourceAuth: sourceAuth, Resolver: cliCredentialResolver,
		Locked: packAddLocked, IgnoreLock: packAddIgnoreLock,
	})
	if err != nil {
		if errors.Is(err, packops.ErrPackRequires) {
			fmt.Fprintln(stderr, err.Error())
			return ctxExitAttention
		}
		if errors.Is(err, packops.ErrLockStale) || errors.Is(err, pack.ErrBoostersRemoved) {
			fmt.Fprintln(stderr, err.Error())
			return ctxExitAttention
		}
		if errors.Is(err, packops.ErrLockFlags) {
			fmt.Fprintln(stderr, err.Error())
			return ctxExitInfrastructure
		}
		// Same classify-hint-redact path as 'skill add'. Printing the raw
		// error here used to leak a token embedded in the repo URL and told
		// the user nothing about how to authenticate.
		classified := gitpkg.ClassifyError(err)
		printSkillAuthHint(stderr, repo, classified)
		fmt.Fprintln(stderr, gitpkg.RedactError(classified))
		return ctxExitInfrastructure
	}
	doc := res.Doc
	doc.UnmetVariables = unmetPackVariables(doc.Variables)

	if strings.EqualFold(format, "json") {
		if err := output.EncodeJSON(stdout, doc); err != nil {
			fmt.Fprintln(stderr, err)
			return ctxExitInfrastructure
		}
	} else {
		for _, n := range res.Notes {
			fmt.Fprintln(stdout, n)
		}
		verb := "Imported"
		if dryRun {
			verb = "Would import"
		}
		wiringLabel := "no"
		if doc.Wiring {
			wiringLabel = "yes"
		}
		fmt.Fprintf(stdout, "%s pack %q (%s) from %s\n", verb, doc.Pack, packImportCounts(doc, wiringLabel), repo)
		printPackSources(stdout, stderr, doc.Sources)
		if doc.Stack != nil {
			fmt.Fprintf(stdout, "Stack: %s (%s, %s)\n", doc.Stack.Path, doc.Stack.Name, serverCountLabel(doc.Stack.Servers))
		}
		printPackLock(stdout, doc.Lock)
		for _, w := range doc.Warnings {
			fmt.Fprintf(stdout, "Warning: %s\n", w)
		}
		for _, s := range doc.Skipped {
			fmt.Fprintf(stdout, "Skipped: %s\n", s)
		}
		for _, u := range doc.Unresolved {
			fmt.Fprintf(stdout, "Unresolved: pack selects %q but the repository does not ship it\n", u)
		}
		for _, variable := range doc.UnmetVariables {
			visibility := "secret"
			if !variable.Secret {
				visibility = "plaintext"
			}
			fmt.Fprintf(stdout, "Required variable %s is unset (type: %s, %s)", variable.Key, variable.Type, visibility)
			if variable.Description != "" {
				fmt.Fprintf(stdout, ": %s", variable.Description)
			}
			fmt.Fprintln(stdout)
			if variable.Docs != "" {
				fmt.Fprintf(stdout, "  Docs: %s\n", variable.Docs)
			}
			fmt.Fprintf(stdout, "  %s\n", variable.Command)
		}
		if !dryRun && !packAddPartial(doc) {
			fmt.Fprintf(stdout, "Run 'gridctl pack apply %s' to project it.\n", doc.Pack)
		}
	}
	if packAddPartial(doc) {
		return ctxExitAttention
	}
	return ctxExitOK
}

func packImportCounts(doc packops.AddDoc, wiringLabel string) string {
	parts := []string{
		fmt.Sprintf("%d skills", len(doc.Skills)),
		fmt.Sprintf("%d agents", len(doc.Agents)),
	}
	if len(doc.Rules) > 0 {
		parts = append(parts, fmt.Sprintf("%d rules", len(doc.Rules)))
	}
	if len(doc.Hooks) > 0 {
		parts = append(parts, fmt.Sprintf("%d hooks", len(doc.Hooks)))
	}
	parts = append(parts, "wiring: "+wiringLabel)
	return strings.Join(parts, ", ")
}

func packAddPartial(doc packops.AddDoc) bool {
	if len(doc.Unresolved) > 0 || len(doc.Skipped) > 0 {
		return true
	}
	for _, src := range doc.Sources {
		if src.Error != "" {
			return true
		}
	}
	return false
}

func printPackLock(stdout io.Writer, lock *packops.LockSummary) {
	if lock == nil || lock.State == "" {
		return
	}
	switch lock.State {
	case "honored":
		fmt.Fprintln(stdout, "lock: honored")
	case "stale":
		fmt.Fprintln(stdout, "lock: stale (run 'gridctl pack lock')")
	case "absent":
		fmt.Fprintln(stdout, "lock: absent")
	case "ignored":
		fmt.Fprintln(stdout, "lock: ignored")
	default:
		fmt.Fprintf(stdout, "lock: %s\n", lock.State)
	}
	for _, note := range lock.Notes {
		fmt.Fprintf(stdout, "lock: %s\n", note)
	}
}

func printPackSources(stdout, stderr io.Writer, sources []packops.SourceSummary) {
	if len(sources) == 0 {
		return
	}
	fmt.Fprintln(stdout, "Sources:")
	for _, src := range sources {
		repo := gitpkg.RedactURL(src.Repo)
		if src.Error != "" {
			fmt.Fprintf(stdout, "%s %s: %s\n", src.Name, repo, src.Error)
			printSkillAuthHint(stderr, repo, sourceHintError(src.Error))
			continue
		}
		printed := src
		printed.Repo = repo
		fmt.Fprintf(stdout, "%s %s\n", src.Name, formatSourceLine(printed))
	}
}

func formatSourceLine(src packops.SourceSummary) string {
	short := skills.ShortSHA(src.CommitSHA)
	if src.Ref == "" {
		return fmt.Sprintf("%s (%s)", src.Repo, short)
	}
	return fmt.Sprintf("%s@%s (%s)", src.Repo, src.Ref, short)
}

func sourceHintError(msg string) error {
	switch {
	case strings.Contains(msg, gitpkg.ErrAuthFailed.Error()):
		return gitpkg.ErrAuthFailed
	case strings.Contains(msg, gitpkg.ErrSSHAgentMissing.Error()):
		return gitpkg.ErrSSHAgentMissing
	case strings.Contains(msg, gitpkg.ErrHostKeyMismatch.Error()):
		return gitpkg.ErrHostKeyMismatch
	case strings.Contains(msg, gitpkg.ErrAuthRequired.Error()):
		return gitpkg.ErrAuthRequired
	case strings.Contains(msg, gitpkg.ErrNotFound.Error()):
		return gitpkg.ErrNotFound
	default:
		return fmt.Errorf("%s", msg)
	}
}

func unmetPackVariables(declarations map[string]skills.LockedVariableDeclaration) []packops.VariableRequirement {
	keys, available := packStoredVariables()
	return packops.UnmetVariables(declarations, keys, available)
}

func serverCountLabel(n int) string {
	if n == 1 {
		return "1 server"
	}
	return fmt.Sprintf("%d servers", n)
}

// --- pack apply ---

var (
	packApplyForce   bool
	packApplyDryRun  bool
	packApplyClients []string
	packApplyPort    int
	packApplyFormat  string
	packApplyJSON    *bool
	packApplyPlain   *bool
)

var packApplyCmd = &cobra.Command{
	Use:   "apply <name>",
	Short: "Project a pack's resources to clients",
	Long: `Projects an imported pack. When the pack carries a stack, that
step runs first: the gateway starts from the pinned checkout (or is
left unchanged when it already matches), then skills and agents project
through the same engines as 'gridctl skill project sync' (scoped to the
pack's selection), hooks through the Claude Code settings projection,
rule fragments through 'gridctl ctx sync', and, when the manifest
declares wiring, the gateway entry through the same machinery as
'gridctl project sync --kind wiring'. Wiring for a stack-carrying pack
uses the pack daemon's port. --port selects that port (default 8180).
--force also replaces a same-named daemon that was not started from
this pack. Every projection is tagged with the pack name; for rules
only pack-shipped fragments carry the tag.

Hook rows include one skipped-unsupported line per detected client this
release does not write. Those rows are counted in Applied N/M and do
not by themselves make apply exit 1.

Apply is additive and never transactional: each resource succeeds or
skips independently, drifted resources are skipped with an adopt or
--force hint, and a resource tagged by a different pack is refused.

An unsatisfied recorded requires.gridctl floor exits 1 and projects nothing.

Exit codes:
  0  everything applied, ignoring informational skipped-unsupported hook rows
  1  a resource was skipped or failed, the recorded requires.gridctl floor is unsatisfied,
     or the record extends another pack (pack boosters were removed)
  2  infrastructure error`,
	Args: cobra.ExactArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		format, err := resolveFormat(packApplyFormat, cmd.Flags().Changed("format"), *packApplyJSON)
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(ctxExitInfrastructure)
		}
		if err := resolvePlain(*packApplyPlain, format); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(ctxExitInfrastructure)
		}
		mgrs, err := newPackManagers()
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(ctxExitInfrastructure)
		}
		// A signal-aware context lets ctrl-C cancel the launcher's
		// passphrase prompt and restore the terminal.
		ctx, stop := signal.NotifyContext(cmd.Context(), os.Interrupt, syscall.SIGTERM)
		exit := runPackApply(ctx, os.Stdout, os.Stderr, mgrs, args[0], packApplyForce, packApplyDryRun, packApplyClients, packApplyPort, format, *packApplyPlain)
		stop()
		if exit != ctxExitOK {
			os.Exit(exit)
		}
		return nil
	},
}

// runPackApply projects one pack across every kind it selects.
func runPackApply(ctx context.Context, stdout, stderr io.Writer, mgrs *packops.Managers, name string, force, dryRun bool, clientOverride []string, port int, format string, plain bool) int {
	doc, err := mgrs.Apply(ctx, name, packops.ApplyOptions{Force: force, DryRun: dryRun, Clients: clientOverride, Port: port})
	if err != nil {
		fmt.Fprintln(stderr, err)
		if errors.Is(err, packops.ErrPackRequires) || errors.Is(err, pack.ErrBoostersRemoved) {
			return ctxExitAttention
		}
		return ctxExitInfrastructure
	}

	if strings.EqualFold(format, "json") {
		if err := output.EncodeJSON(stdout, doc); err != nil {
			fmt.Fprintln(stderr, err)
			return ctxExitInfrastructure
		}
	} else {
		renderPackRows(stdout, doc.Rows, plain)
		fmt.Fprintf(stdout, "\nApplied %d/%d resources.\n", doc.Applied, doc.Total)
	}
	if doc.Total > doc.Applied {
		return ctxExitAttention
	}
	return ctxExitOK
}

// renderPackRows prints the per-resource table plus detail lines.
func renderPackRows(w io.Writer, rows []packops.Row, plain bool) {
	if len(rows) == 0 {
		fmt.Fprintln(w, "Nothing to do.")
		return
	}
	t := output.NewTableWriter(w, plain)
	t.AppendHeader(table.Row{"KIND", "NAME", "CLIENT", "ACTION"})
	for _, r := range rows {
		action := r.Action
		if r.State != "" {
			action = r.State
		}
		t.AppendRow(table.Row{r.Kind, r.Name, r.Client, packActionLabel(action)})
	}
	t.Render()
	for _, r := range rows {
		if r.Detail == "" {
			continue
		}
		fmt.Fprintf(w, "\n%s %s: %s.\n", r.Kind, r.Name, r.Detail)
		if r.Remediation != "" {
			for _, line := range strings.Split(packRemediationText(r.Remediation), "\n") {
				fmt.Fprintf(w, "  %s\n", line)
			}
		}
	}
}

// packRemediationText capitalizes prose remediation but leaves a bare
// command as typed, so it can be pasted.
func packRemediationText(s string) string {
	if strings.HasPrefix(s, "gridctl ") {
		return s
	}
	return capitalizeFirst(s)
}

// packActionLabel decorates actions/states with the shared glyphs.
func packActionLabel(action string) string {
	switch {
	case action == "skipped-unsupported":
		return "— " + action
	case strings.HasPrefix(action, "skipped") || action == "error" || action == "unresolved" || action == "drifted" || action == "target-missing" || action == "foreign":
		return "✗ " + action
	case strings.HasPrefix(action, "would-") || action == "stale" || action == "missing":
		return "— " + action
	default:
		return "✓ " + action
	}
}

// --- pack status ---

var (
	packStatusFormat string
	packStatusJSON   *bool
	packStatusPlain  *bool
)

var packStatusCmd = &cobra.Command{
	Use:   "status [name]",
	Short: "Show per-resource state for imported packs",
	Long: `Shows the projection state of every resource an imported pack selects,
in the shared state vocabulary (in-sync, stale, drifted,
target-missing, foreign, missing), plus unresolved manifest selections.
Rule rows report per-client projection state once applied (per
fragment-file projection; a compiled client's whole-document state
stays in 'gridctl ctx status'); a rule that was imported but never
projected reports store-level presence. Pinned external sources are
source rows after the stack row and before skills.

Exit codes:
  0  everything clean
  1  attention needed
  2  infrastructure error`,
	Args: cobra.MaximumNArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		format, err := resolveFormat(packStatusFormat, cmd.Flags().Changed("format"), *packStatusJSON)
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(ctxExitInfrastructure)
		}
		if err := resolvePlain(*packStatusPlain, format); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(ctxExitInfrastructure)
		}
		mgrs, err := newPackManagers()
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(ctxExitInfrastructure)
		}
		name := ""
		if len(args) > 0 {
			name = args[0]
		}
		if exit := runPackStatus(cmd.Context(), os.Stdout, os.Stderr, mgrs, name, format, *packStatusPlain); exit != ctxExitOK {
			os.Exit(exit)
		}
		return nil
	},
}

// packStatusDoc is the machine-readable status document.
type packStatusDoc struct {
	SchemaVersion  int           `json:"schema_version"`
	NeedsAttention bool          `json:"needs_attention"`
	Rows           []packops.Row `json:"rows"`
}

// runPackStatus reports the state matrix for one or all packs.
func runPackStatus(ctx context.Context, stdout, stderr io.Writer, mgrs *packops.Managers, name, format string, plain bool) int {
	statuses, err := mgrs.Statuses(ctx, packops.StatusOptions{Pack: name, GatewayPort: resolveGatewayPort(0)})
	if err != nil {
		fmt.Fprintln(stderr, err)
		return ctxExitInfrastructure
	}
	if len(statuses) == 0 {
		fmt.Fprintln(stdout, "No packs imported. Run 'gridctl pack add <repo-url>' to import one.")
		return ctxExitOK
	}

	var rows []packops.Row
	attention := false
	for _, ps := range statuses {
		rows = append(rows, ps.Rows...)
		attention = attention || ps.NeedsAttention
	}

	doc := packStatusDoc{SchemaVersion: packops.SchemaVersion, NeedsAttention: attention, Rows: rows}
	if strings.EqualFold(format, "json") {
		if err := output.EncodeJSON(stdout, doc); err != nil {
			fmt.Fprintln(stderr, err)
			return ctxExitInfrastructure
		}
	} else {
		if len(rows) == 0 {
			fmt.Fprintln(stdout, "Pack imported but nothing projected yet. Run 'gridctl pack apply <name>'.")
			return ctxExitOK
		}
		renderPackRows(stdout, rows, plain)
	}
	if attention {
		return ctxExitAttention
	}
	return ctxExitOK
}

// --- pack remove ---

var (
	packRemoveForce  bool
	packRemoveDryRun bool
	packRemoveFormat string
	packRemoveJSON   *bool
)

var packRemoveCmd = &cobra.Command{
	Use:   "remove <name>",
	Short: "Remove a pack: projections, wiring records, and registry entries",
	Long: `Cascade removal in dependency order: pack-tagged projections are
unsynced from client directories, pack-tagged wiring records are
removed through the ownership manager (the entry is deleted only when
its value is one gridctl recorded), and only then do the pack's skills,
agents, and installed rule fragments leave the local stores, followed
by the pack record itself.

Rule fragment projections still retract by pack tag, the store file of
every rule the pack record lists is removed whether or not a projection
existed, and a locally modified or unreadable rule is kept. A local
edit is kept unless --force. A rule with no recorded provenance is
kept until 'gridctl pack add' records it, or until --force. An
unreadable fragment is kept even with --force. --dry-run reports that
keep. A compiled client document is refreshed by the next 'gridctl ctx
sync'. If that removal leaves the fragment store empty, that sync
reports that no fragments exist and leaves the compiled document in
place.

A resource whose projection was hand-edited (drifted) is skipped with a
remediation hint unless --force; everything else still removes, and the
skipped resources stay imported so nothing is lost. A hook whose unsync
rows are not all removed or already-gone is kept, including under
--force, and reported with the same refusal as 'gridctl skill remove
--kind hook'. --force clears hand-edited groups only. --dry-run reports
that keep instead of would-remove. Removing a skill
removes all of its projections, including any made outside the pack,
and resets the skill's content pin. The detail names the stacks that
were reset. --dry-run previews that reset and writes nothing. The
approvals log is left in place. A pin-reset problem does not fail the
removal. A stack whose daemon is running elsewhere is left alone; the
log names 'gridctl skill pins reset <name> --stack <stack>'.
A full removal drops member lock sources. --dry-run reports those
sources as would-remove only when nothing is kept.

Exit codes:
  0  removed cleanly
  1  partial (a resource was kept)
  2  infrastructure error`,
	Args: cobra.ExactArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		format, err := resolveFormat(packRemoveFormat, cmd.Flags().Changed("format"), *packRemoveJSON)
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(ctxExitInfrastructure)
		}
		mgrs, err := newPackManagers()
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(ctxExitInfrastructure)
		}
		store, err := loadRegistry()
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(ctxExitInfrastructure)
		}
		imp := newImporter(store)
		if exit := runPackRemove(cmd.Context(), os.Stdout, os.Stderr, mgrs, imp, args[0], packRemoveForce, packRemoveDryRun, format); exit != ctxExitOK {
			os.Exit(exit)
		}
		return nil
	},
}

// runPackRemove cascades one pack's removal.
func runPackRemove(ctx context.Context, stdout, stderr io.Writer, mgrs *packops.Managers, imp *skills.Importer, name string, force, dryRun bool, format string) int {
	doc, err := mgrs.Remove(ctx, imp, name, packops.RemoveOptions{Force: force, DryRun: dryRun, GatewayPort: resolveGatewayPort(0)})
	if err != nil {
		fmt.Fprintln(stderr, err)
		return ctxExitInfrastructure
	}

	if strings.EqualFold(format, "json") {
		if err := output.EncodeJSON(stdout, doc); err != nil {
			fmt.Fprintln(stderr, err)
			return ctxExitInfrastructure
		}
	} else {
		renderPackRows(stdout, doc.Rows, false)
		if len(doc.Kept) > 0 {
			fmt.Fprintf(stdout, "\nKept: %s\n", strings.Join(doc.Kept, ", "))
		} else if label, blocked := blockedPackRemoval(doc.Rows); blocked && !dryRun {
			fmt.Fprintf(stdout, "\nPack %q not removed: %s.\n", name, label)
		} else if !dryRun {
			fmt.Fprintf(stdout, "\nPack %q removed.\n", name)
		}
	}
	for _, r := range doc.Rows {
		if r.Action == "error" || strings.HasPrefix(r.Action, "skipped") {
			return ctxExitAttention
		}
	}
	if len(doc.Kept) > 0 {
		return ctxExitAttention
	}
	return ctxExitOK
}

// blockedPackRemoval names a stack row that stopped removal before the
// pack record was dropped. A success line would contradict the exit code.
func blockedPackRemoval(rows []packops.Row) (string, bool) {
	for _, r := range rows {
		if r.Kind != "stack" {
			continue
		}
		if r.Action != "error" && r.Action != "skipped-unavailable" {
			continue
		}
		name := r.Name
		if name == "" {
			name = "stack"
		}
		return fmt.Sprintf("stack %s (%s)", name, r.Action), true
	}
	return "", false
}

// loadLockedPack finds a pack's record in the import lockfile.
func loadLockedPack(name string) (*skills.LockedPack, error) {
	return packops.LoadLockedPack(name)
}

var (
	packLockCheck          bool
	packLockFormat         string
	packLockJSON           *bool
	packLockAuthToken      string
	packLockAuthTokenStdin bool
	packLockVaultKey       string
	packLockSSHKey         string
	packLockSourceAuth     []string
)

var packLockCmd = &cobra.Command{
	Use:   "lock [path]",
	Short: "Write gridctl-pack.lock.yaml for a pack repository",
	Long: `Resolves every sources: entry and writes gridctl-pack.lock.yaml next to
the manifest. --check compares the lock with the manifest and does not
clone or write. A missing lock under --check is stale.

Exit codes:
  0  written or unchanged
  1  stale (under --check), a source failed to resolve, or the manifest declares stack.extends
  2  unreadable manifest, invalid lock, or write failure`,
	Args: cobra.MaximumNArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		format, err := resolveFormat(packLockFormat, cmd.Flags().Changed("format"), *packLockJSON)
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(ctxExitInfrastructure)
		}
		dir := "."
		if len(args) == 1 {
			dir = args[0]
		}
		authCfg, err := buildAuthConfigFromFlags(os.Stderr, os.Stdin, packLockAuthToken, packLockAuthTokenStdin, packLockVaultKey, packLockSSHKey)
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(ctxExitInfrastructure)
		}
		sourceAuth, err := sourceAuthFromFlags(packLockSourceAuth)
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(ctxExitInfrastructure)
		}
		doc, err := packops.Lock(cmd.Context(), packops.LockOptions{
			Dir: dir, Check: packLockCheck, Auth: authCfg, SourceAuth: sourceAuth, Resolver: cliCredentialResolver,
		})
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(packLockErrorExit(err))
		}
		if strings.EqualFold(format, "json") {
			if err := output.EncodeJSON(os.Stdout, doc); err != nil {
				fmt.Fprintln(os.Stderr, err)
				os.Exit(ctxExitInfrastructure)
			}
		} else {
			printPackLockDoc(os.Stdout, doc)
		}
		switch doc.Status {
		case "written", "unchanged":
			return nil
		case "stale", "unresolved":
			os.Exit(ctxExitAttention)
		default:
			os.Exit(ctxExitInfrastructure)
		}
		return nil
	},
}

// packLockErrorExit maps a 'pack lock' error to its exit code. A manifest
// that declares stack.extends is a refusal the user acts on, not an
// infrastructure failure.
func packLockErrorExit(err error) int {
	if errors.Is(err, pack.ErrBoostersRemoved) {
		return ctxExitAttention
	}
	return ctxExitInfrastructure
}

func printPackLockDoc(w io.Writer, doc *packops.LockDoc) {
	if doc == nil {
		return
	}
	switch doc.Status {
	case "unchanged":
		fmt.Fprintf(w, "%s is up to date\n", pack.LockFileName)
	case "stale":
		fmt.Fprintf(w, "%s is stale: %s\n", pack.LockFileName, doc.Reason)
	case "unresolved":
		fmt.Fprintf(w, "%s was not written (%s)\n", pack.LockFileName, doc.Status)
	default:
		n := len(doc.Sources)
		label := "sources"
		if n == 1 {
			label = "source"
		}
		fmt.Fprintf(w, "Wrote %s (%d %s)\n", pack.LockFileName, n, label)
	}
	for _, src := range doc.Sources {
		if src.Error != "" {
			fmt.Fprintf(w, "  %s %s: %s\n", src.Name, src.Repo, src.Error)
			continue
		}
		fmt.Fprintf(w, "  %s %s\n", src.Name, formatSourceLine(packops.SourceSummary{Repo: src.Repo, Ref: src.Ref, CommitSHA: src.Commit}))
	}
	for _, warning := range doc.Warnings {
		fmt.Fprintf(w, "Warning: %s\n", warning)
	}
}

func init() {
	packAddCmd.Flags().StringVar(&packAddRef, "ref", "", "Git ref to import (branch, tag, or commit; default: the default branch)")
	packAddCmd.Flags().StringVar(&packAddPath, "path", "", "Subdirectory within the repository to import from")
	packAddCmd.Flags().BoolVar(&packAddTrust, "trust", false, "Proceed despite security findings")
	packAddCmd.Flags().BoolVar(&packAddDryRun, "dry-run", false, "Resolve and report without importing")
	packAddCmd.Flags().StringVar(&packAddFormat, "format", "text", "Output format: text or json")
	packAddCmd.Flags().StringVar(&packAddAuthToken, "auth-token", "", "Personal Access Token (HTTPS only; not persisted; intended for CI use). Pass \"-\" to read it from stdin")
	packAddCmd.Flags().BoolVar(&packAddAuthTokenStdin, "auth-token-stdin", false, "Read the Personal Access Token from stdin (keeps it out of shell history)")
	packAddCmd.Flags().StringVar(&packAddVaultKey, "vault-key", "", "Resolve the PAT from this vault key (e.g. GIT_TOKEN)")
	packAddCmd.Flags().StringVar(&packAddSSHKey, "ssh-key", "", "Use an SSH private key at this path (SSH URLs only)")
	packAddCmd.Flags().StringArrayVar(&packAddSourceAuth, "source-auth", nil, "Per-source auth as <name>=vault-key:<KEY> or <name>=ssh-key:<path> (repeatable; unknown names warn)")
	packAddCmd.Flags().BoolVar(&packAddLocked, "locked", false, "Fail if gridctl-pack.lock.yaml is missing or does not match the manifest")
	packAddCmd.Flags().BoolVar(&packAddIgnoreLock, "ignore-lock", false, "Resolve source refs even when a pack lock is present")
	packAddJSON = addJSONAlias(packAddCmd)

	packApplyCmd.Flags().BoolVar(&packApplyForce, "force", false, "Overwrite drifted or foreign resources, and replace a same-named daemon that was not started from this pack")
	packApplyCmd.Flags().IntVarP(&packApplyPort, "port", "p", 8180, "Port for a pack-carried stack's gateway")
	packApplyCmd.Flags().BoolVar(&packApplyDryRun, "dry-run", false, "Show what would change without modifying files")
	packApplyCmd.Flags().StringSliceVar(&packApplyClients, "clients", nil, "Restrict wiring to these client slugs")
	packApplyCmd.Flags().StringVar(&packApplyFormat, "format", "text", "Output format: text or json")
	packApplyJSON = addJSONAlias(packApplyCmd)
	packApplyPlain = addPlainFlag(packApplyCmd)

	packStatusCmd.Flags().StringVar(&packStatusFormat, "format", "text", "Output format: text or json")
	packStatusJSON = addJSONAlias(packStatusCmd)
	packStatusPlain = addPlainFlag(packStatusCmd)

	packRemoveCmd.Flags().BoolVar(&packRemoveForce, "force", false, "Remove even when projections were hand-edited")
	packRemoveCmd.Flags().BoolVar(&packRemoveDryRun, "dry-run", false, "Show what would be removed without removing")
	packRemoveCmd.Flags().StringVar(&packRemoveFormat, "format", "text", "Output format: text or json")
	packRemoveJSON = addJSONAlias(packRemoveCmd)

	packLockCmd.Flags().BoolVar(&packLockCheck, "check", false, "Compare the lock with the manifest and write nothing")
	packLockCmd.Flags().StringVar(&packLockFormat, "format", "text", "Output format: text or json")
	packLockCmd.Flags().StringVar(&packLockAuthToken, "auth-token", "", "Personal Access Token (HTTPS only; not persisted)")
	packLockCmd.Flags().BoolVar(&packLockAuthTokenStdin, "auth-token-stdin", false, "Read the Personal Access Token from stdin")
	packLockCmd.Flags().StringVar(&packLockVaultKey, "vault-key", "", "Resolve the PAT from this vault key")
	packLockCmd.Flags().StringVar(&packLockSSHKey, "ssh-key", "", "Use an SSH private key at this path")
	packLockCmd.Flags().StringArrayVar(&packLockSourceAuth, "source-auth", nil, "Per-source auth as <name>=vault-key:<KEY> or <name>=ssh-key:<path>")
	packLockJSON = addJSONAlias(packLockCmd)

	packCmd.AddCommand(packAddCmd, packApplyCmd, packStatusCmd, packRemoveCmd, packLockCmd)
}
