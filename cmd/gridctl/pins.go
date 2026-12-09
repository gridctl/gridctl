package main

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode"

	"github.com/gridctl/gridctl/pkg/output"
	"github.com/gridctl/gridctl/pkg/pinapprovals"
	"github.com/gridctl/gridctl/pkg/pins"
	"github.com/gridctl/gridctl/pkg/state"

	"github.com/jedib0t/go-pretty/v6/table"
	"github.com/spf13/cobra"
)

const pinsAPITimeout = 10 * time.Second

// Exit codes match the conventions in cmd/gridctl/optimize.go and
// cmd/gridctl/validate.go so CI scripts can rely on a stable contract.
const (
	pinsExitOK             = 0
	pinsExitDrift          = 1
	pinsExitInfrastructure = 2
)

// pinsJSONSchemaVersion identifies the shape of the pins list/verify JSON
// documents. Evolution within a version is append-only.
// Version 2 adds findings arrays (poisoning-scan results) to diff tools;
// later appends within version 2: groups_rewriting, then old/new canonical
// schema fields and change_kinds on diff tools, then old/new title,
// annotations, execution, and meta plus groups_overriding_hints on diff
// tools, title, annotations, execution, and meta on added tools, the
// change_kinds values title, annotations, execution, meta, and
// metadata_uncaptured, and title, annotations, execution, and meta on each
// tool record in the list document.
const pinsJSONSchemaVersion = 2

var (
	pinsStack           string
	pinsExitCode        bool
	pinsListFormat      string
	pinsListJSON        *bool
	pinsListPlain       *bool
	pinsVerifyFormat    string
	pinsVerifyJSON      *bool
	pinsDiffFormat      string
	pinsDiffJSON        *bool
	pinsDiffFailOn      string
	pinsApproveExpect   string
	pinsApproveReason   string
	pinsApproveEvidence []string
)

var pinsCmd = &cobra.Command{
	Use:   "pins",
	Short: "Manage schema pins for MCP servers",
	Long:  "Inspect, verify, approve, and reset TOFU schema pins that protect against rug pull attacks.",
}

var pinsListCmd = &cobra.Command{
	Use:   "list",
	Short: "List pin status for all servers in a stack",
	Long: `List pin status for all servers in a stack.

Default output is a styled table; use '--format json' for machine-readable
output.`,
	RunE: func(cmd *cobra.Command, args []string) error {
		format, err := resolveFormat(pinsListFormat, cmd.Flags().Changed("format"), *pinsListJSON)
		if err != nil {
			return err
		}
		if err := resolvePlain(*pinsListPlain, format); err != nil {
			return err
		}
		return runPinsList(format)
	},
}

var pinsVerifyCmd = &cobra.Command{
	Use:   "verify [server]",
	Short: "Show verification status for servers",
	Long: `Show pin verification status.

Default output is one line per server; use '--format json' for a
machine-readable document with a top-level has_drift flag.

Exit codes:
  0  all pins verified (or nothing pinned yet)
  1  drift detected
  2  infrastructure error (no stack, unreadable pin store, unknown server)`,
	Args: cobra.MaximumNArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		format, err := resolveFormat(pinsVerifyFormat, cmd.Flags().Changed("format"), *pinsVerifyJSON)
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(pinsExitInfrastructure)
		}
		server := ""
		if len(args) == 1 {
			server = args[0]
		}
		stackName, servers, err := loadPinsForCLI()
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(pinsExitInfrastructure)
		}
		if exit := pinsVerifyExit(os.Stdout, os.Stderr, stackName, servers, server, format); exit != pinsExitOK {
			os.Exit(exit)
		}
		return nil
	},
}

var pinsDiffCmd = &cobra.Command{
	Use:   "diff [server]",
	Short: "Show what changed for drifted servers",
	Long: `Show the per-tool delta between pinned and live tool definitions.

Without an argument, recomputes the diff for every pinned server against its
live definitions and reports the servers with changes; servers that cannot be
diffed (e.g. removed from the stack) are skipped with a warning. With a server
name, diffs that one server regardless of status. Requires a running stack,
since the live definitions come from the gateway.

Default output is a per-tool before/after view with control characters
escaped (poisoned descriptions hide instructions in invisible characters);
use '--format json' for a machine-readable document. The JSON includes each
server's live_server_hash for 'pins approve --expect'. Poisoning-scan
findings render beneath each modified tool; they are advisory and never
affect the exit code unless --fail-on-findings is passed.

Exit codes:
  0  no drift
  1  drift detected, or scan findings at or above the --fail-on-findings
     severity ('warn' or 'critical') present on pinned or added tools
  2  infrastructure error (no running stack, unknown server, API failure,
     or servers skipped with warnings)`,
	Args: cobra.MaximumNArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		format, err := resolveFormat(pinsDiffFormat, cmd.Flags().Changed("format"), *pinsDiffJSON)
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(pinsExitInfrastructure)
		}
		server := ""
		if len(args) == 1 {
			server = args[0]
		}
		st, err := resolveRunningStack()
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(pinsExitInfrastructure)
		}
		if err := validateFailOnFindings(pinsDiffFailOn); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(pinsExitInfrastructure)
		}
		doc, warnings, err := buildPinsDiffDoc(st, server)
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(pinsExitInfrastructure)
		}
		exit := pinsDiffExit(os.Stdout, os.Stderr, doc, warnings, format)
		if exit == pinsExitOK && pinsDiffFailOn != "" {
			hit, err := pinsRecordFindingsAtOrAbove(st, server, pinsDiffFailOn)
			if err != nil {
				fmt.Fprintln(os.Stderr, err)
				os.Exit(pinsExitInfrastructure)
			}
			if !hit && addedToolFindingsAtOrAbove(doc, pinsDiffFailOn) {
				hit = true
			}
			if hit {
				fmt.Fprintf(os.Stderr, "scan findings at or above %q present on pinned or added tools (see 'gridctl pins list', 'gridctl pins diff', or the Pins workspace)\n", pinsDiffFailOn)
				exit = pinsExitDrift
			}
		}
		if exit != pinsExitOK {
			os.Exit(exit)
		}
		return nil
	},
}

// pinsRecordFindingsAtOrAbove reports whether any pinned tool record carries a
// scan finding at or above the given severity. Records come from the running
// daemon (not the on-disk file) so cross-server shadowing decoration (P006)
// is included. Added-tool findings are not on a pin record; the caller also
// checks the diff document.
func pinsRecordFindingsAtOrAbove(st *state.DaemonState, server, threshold string) (bool, error) {
	records, err := fetchPinsRecords(st, server)
	if err != nil {
		return false, err
	}
	want := pins.SeverityRank(threshold)
	for _, sp := range records {
		if sp == nil {
			continue
		}
		for _, rec := range sp.Tools {
			for _, f := range rec.Findings {
				if pins.SeverityRank(f.Severity) >= want {
					return true, nil
				}
			}
		}
	}
	return false, nil
}

// addedToolFindingsAtOrAbove reports whether an added tool in the diff carries
// a scan finding at or above threshold. A poisoned addition is not a pinned
// record, so the pin-record check alone would treat it as clean.
func addedToolFindingsAtOrAbove(doc pinsDiffDoc, threshold string) bool {
	want := pins.SeverityRank(threshold)
	for _, sv := range doc.Servers {
		for _, tool := range sv.AddedTools {
			for _, f := range tool.Findings {
				if pins.SeverityRank(f.Severity) >= want {
					return true
				}
			}
		}
	}
	return false
}

// fetchPinsRecords retrieves pin records from the daemon: all servers, or one.
func fetchPinsRecords(st *state.DaemonState, server string) (map[string]*pins.ServerPins, error) {
	url := fmt.Sprintf("http://localhost:%d/api/pins", st.Port)
	if server != "" {
		url += "/" + server
	}
	api := newDaemonAPIFor(*st, pinsAPITimeout)
	resp, err := api.Get(url)
	if err != nil {
		return nil, fmt.Errorf("calling pins API: %w", err)
	}
	defer resp.Body.Close()
	if err := api.describeUnauthorized(resp); err != nil {
		return nil, err
	}
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, fmt.Errorf("reading response: %w", err)
	}
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("pins API failed: %s", apiErrorMessage(body, resp.Status))
	}
	if server != "" {
		var sp pins.ServerPins
		if err := json.Unmarshal(body, &sp); err != nil {
			return nil, fmt.Errorf("parsing response: %w", err)
		}
		return map[string]*pins.ServerPins{server: &sp}, nil
	}
	var out map[string]*pins.ServerPins
	if err := json.Unmarshal(body, &out); err != nil {
		return nil, fmt.Errorf("parsing response: %w", err)
	}
	return out, nil
}

var pinsApproveCmd = &cobra.Command{
	Use:   "approve <server>",
	Short: "Approve schema changes for a server",
	Long: `Re-pin the current tool definitions for a server, clearing drift status.

Pass --expect with the live_server_hash from 'pins diff --format json' to
bind the approval to the reviewed definitions: if the server's tools change
again between review and approval, the approve is rejected instead of
silently pinning definitions nobody saw.

--reason records why the change was accepted. Repeat --evidence with an
opaque reference. References are stored as text and never fetched.
Credential-shaped values are refused. approved_by is attribution, not
authentication.`,
	Args: cobra.ExactArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		return runPinsApprove(args[0], pinsApproveExpect, pinsApproveReason, pinsApproveEvidence)
	},
}

var pinsResetCmd = &cobra.Command{
	Use:   "reset <server>",
	Short: "Delete pins for a server",
	Long: `Remove pins for a server.

A held server with a live client is re-verified and re-pinned now, and released when that check is clean. A held server with no live client is not re-verified and stays held. A server that is not held is re-pinned at its next verification.`,
	Args: cobra.ExactArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		return runPinsReset(args[0])
	},
}

func init() {
	pinsCmd.PersistentFlags().StringVar(&pinsStack, "stack", "", "Stack name (auto-detected if only one stack is deployed)")

	pinsListCmd.Flags().StringVar(&pinsListFormat, "format", "", "Output format: 'json' for machine-readable output (default: table)")
	pinsListJSON = addJSONAlias(pinsListCmd)
	pinsListPlain = addPlainFlag(pinsListCmd)

	pinsVerifyCmd.Flags().StringVar(&pinsVerifyFormat, "format", "", "Output format: 'json' for machine-readable output (default: text)")
	pinsVerifyJSON = addJSONAlias(pinsVerifyCmd)

	// Kept so existing CI invocations don't break; drift exits 1 regardless.
	pinsVerifyCmd.Flags().BoolVar(&pinsExitCode, "exit-code", false, "Exit with code 1 if drift is detected (for CI)")
	_ = pinsVerifyCmd.Flags().MarkDeprecated("exit-code", "drift now exits 1 by default")

	pinsDiffCmd.Flags().StringVar(&pinsDiffFormat, "format", "", "Output format: 'json' for machine-readable output (default: text)")
	pinsDiffJSON = addJSONAlias(pinsDiffCmd)
	pinsDiffCmd.Flags().StringVar(&pinsDiffFailOn, "fail-on-findings", "",
		"Exit 1 when scan findings at or above this severity exist: 'warn' or 'critical' (default: findings never affect the exit code)")

	pinsApproveCmd.Flags().StringVar(&pinsApproveExpect, "expect", "", "Reviewed live_server_hash from 'pins diff'; approval is rejected if the live definitions no longer match")
	pinsApproveCmd.Flags().StringVar(&pinsApproveReason, "reason", "", "Reason for this approval")
	pinsApproveCmd.Flags().StringArrayVar(&pinsApproveEvidence, "evidence", nil, "Opaque evidence reference (repeatable). Stored as text and never fetched")

	pinsCmd.AddCommand(pinsListCmd)
	pinsCmd.AddCommand(pinsVerifyCmd)
	pinsCmd.AddCommand(pinsDiffCmd)
	pinsCmd.AddCommand(pinsApproveCmd)
	pinsCmd.AddCommand(pinsResetCmd)
}

// resolveStack returns the stack name, auto-detecting when only one stack is deployed.
func resolveStack() (string, error) {
	return resolveStackNamed(pinsStack)
}

// resolveStackNamed resolves a stack name from an explicit flag value,
// auto-detecting when only one stack is deployed. Shared by the pins and
// skill pins command families, which carry separate --stack flags.
func resolveStackNamed(flagValue string) (string, error) {
	if flagValue != "" {
		return flagValue, nil
	}

	states, err := state.List()
	if err != nil && !os.IsNotExist(err) {
		return "", fmt.Errorf("listing stacks: %w", err)
	}

	switch len(states) {
	case 0:
		return "", fmt.Errorf("no running stack found. Deploy a stack first")
	case 1:
		return states[0].StackName, nil
	default:
		names := make([]string, len(states))
		for i, s := range states {
			names[i] = s.StackName
		}
		return "", fmt.Errorf("multiple stacks found %v. Use --stack to specify one", names)
	}
}

// resolveRunningStack returns the daemon state for the active stack.
func resolveRunningStack() (*state.DaemonState, error) {
	stackName, err := resolveStack()
	if err != nil {
		return nil, err
	}

	st, err := state.Load(stackName)
	if err != nil {
		return nil, fmt.Errorf("stack '%s' not found", stackName)
	}

	if !state.IsRunning(st) {
		return nil, fmt.Errorf("stack '%s' is not running. Deploy the stack first", st.StackName)
	}

	return st, nil
}

// pinsListDoc is the machine-readable document emitted by `pins list --format json`.
// Server records are read from the pin file and, unlike GET /api/pins, keep
// each tool's recorded schemas, title, annotations, execution, and meta.
type pinsListDoc struct {
	SchemaVersion int                         `json:"schema_version"`
	Stack         string                      `json:"stack"`
	Servers       map[string]*pins.ServerPins `json:"servers"`
}

// pinsVerifyServer is one server's entry in the verify JSON document.
type pinsVerifyServer struct {
	Name           string    `json:"name"`
	Status         string    `json:"status"`
	ToolCount      int       `json:"tool_count"`
	LastVerifiedAt time.Time `json:"last_verified_at"`
}

// pinsVerifyDoc is the machine-readable document emitted by `pins verify --format json`.
type pinsVerifyDoc struct {
	SchemaVersion int                `json:"schema_version"`
	Stack         string             `json:"stack"`
	HasDrift      bool               `json:"has_drift"`
	Servers       []pinsVerifyServer `json:"servers"`
}

// buildPinsVerifyDoc assembles the verify report from stored pin records,
// sorted by server name. Drift is judged from the persisted status, matching
// what the gateway last observed.
func buildPinsVerifyDoc(stackName string, servers map[string]*pins.ServerPins) pinsVerifyDoc {
	doc := pinsVerifyDoc{
		SchemaVersion: pinsJSONSchemaVersion,
		Stack:         stackName,
		Servers:       make([]pinsVerifyServer, 0, len(servers)),
	}
	for _, name := range sortedMapKeys(servers) {
		sp := servers[name]
		doc.Servers = append(doc.Servers, pinsVerifyServer{
			Name:           name,
			Status:         sp.Status,
			ToolCount:      sp.ToolCount,
			LastVerifiedAt: sp.LastVerifiedAt,
		})
		if sp.Status == pins.StatusDrift {
			doc.HasDrift = true
		}
	}
	return doc
}

// renderPinsVerifyText prints the human one-line-per-server view.
func renderPinsVerifyText(w io.Writer, doc pinsVerifyDoc) {
	for _, sv := range doc.Servers {
		switch sv.Status {
		case pins.StatusDrift:
			fmt.Fprintf(w, "  ✗ %-24s drift detected\n", sv.Name)
		case pins.StatusApprovedPendingRedeploy:
			fmt.Fprintf(w, "  ~ %-24s %d tools approved, pending redeploy\n", sv.Name, sv.ToolCount)
		default:
			fmt.Fprintf(w, "  ✓ %-24s %d tools verified\n", sv.Name, sv.ToolCount)
		}
	}
}

// loadPinsForCLI resolves the stack and reads its pin store from disk.
func loadPinsForCLI() (string, map[string]*pins.ServerPins, error) {
	stackName, err := resolveStack()
	if err != nil {
		return "", nil, err
	}
	ps := pins.New(stackName)
	if err := ps.Load(); err != nil {
		return "", nil, err
	}
	return stackName, ps.GetAll(), nil
}

func runPinsList(format string) error {
	stackName, servers, err := loadPinsForCLI()
	if err != nil {
		return err
	}

	if strings.EqualFold(format, "json") {
		return output.EncodeJSON(os.Stdout, pinsListDoc{
			SchemaVersion: pinsJSONSchemaVersion,
			Stack:         stackName,
			Servers:       servers,
		})
	}

	if len(servers) == 0 {
		fmt.Printf("No pins found for stack '%s'. Deploy the stack first.\n", stackName)
		return nil
	}

	names := sortedMapKeys(servers)

	t := output.NewTableWriter(os.Stdout, *pinsListPlain)
	t.AppendHeader(table.Row{"SERVER", "TOOLS", "STATUS", "LAST VERIFIED"})

	for _, name := range names {
		sp := servers[name]
		t.AppendRow(table.Row{
			name,
			sp.ToolCount,
			pinStatusLabel(sp.Status),
			sp.LastVerifiedAt.Format("2006-01-02 15:04:05"),
		})
	}

	t.Render()
	return nil
}

// pinsVerifyExit renders the verify report and returns the process exit code:
// 0 all verified (or nothing pinned yet), 1 drift detected, 2 infrastructure
// error. An empty store is the normal pre-pin state after a fresh deploy, so
// it succeeds; a named server absent from a non-empty store is an error, since
// verifying it is impossible and a typo should not pass a CI gate.
func pinsVerifyExit(stdout, stderr io.Writer, stackName string, servers map[string]*pins.ServerPins, server, format string) int {
	asJSON := strings.EqualFold(format, "json")

	if len(servers) == 0 {
		if asJSON {
			if err := output.EncodeJSON(stdout, buildPinsVerifyDoc(stackName, servers)); err != nil {
				fmt.Fprintln(stderr, err)
				return pinsExitInfrastructure
			}
		} else {
			fmt.Fprintf(stdout, "No pins found for stack '%s'. Deploy the stack first.\n", stackName)
		}
		return pinsExitOK
	}

	if server != "" {
		sp, ok := servers[server]
		if !ok {
			fmt.Fprintf(stderr, "no pins found for server %q. Deploy the stack first\n", server)
			return pinsExitInfrastructure
		}
		servers = map[string]*pins.ServerPins{server: sp}
	}

	doc := buildPinsVerifyDoc(stackName, servers)

	if asJSON {
		if err := output.EncodeJSON(stdout, doc); err != nil {
			fmt.Fprintln(stderr, err)
			return pinsExitInfrastructure
		}
	} else {
		renderPinsVerifyText(stdout, doc)
	}

	if doc.HasDrift {
		return pinsExitDrift
	}
	return pinsExitOK
}

// pinsToolDiff is one modified tool in the diff document, mirroring the
// GET /api/pins/{server}/diff wire shape.
type pinsToolDiff struct {
	Name           string         `json:"name"`
	OldHash        string         `json:"old_hash"`
	NewHash        string         `json:"new_hash"`
	OldDescription string         `json:"old_description"`
	NewDescription string         `json:"new_description"`
	Findings       []pins.Finding `json:"findings"`
	// Canonical schema serializations; Old* are empty for pins recorded
	// before schema capture. ChangeKinds names the changed parts
	// (description, input_schema, output_schema, schema_uncaptured, title,
	// annotations, execution, meta, metadata_uncaptured).
	OldInputSchema  string `json:"old_input_schema,omitempty"`
	NewInputSchema  string `json:"new_input_schema,omitempty"`
	OldOutputSchema string `json:"old_output_schema,omitempty"`
	NewOutputSchema string `json:"new_output_schema,omitempty"`
	// Title and the canonical annotations, execution, and pinned _meta
	// subset; Old* are empty for pins recorded before their capture.
	OldTitle       string   `json:"old_title,omitempty"`
	NewTitle       string   `json:"new_title,omitempty"`
	OldAnnotations string   `json:"old_annotations,omitempty"`
	NewAnnotations string   `json:"new_annotations,omitempty"`
	OldExecution   string   `json:"old_execution,omitempty"`
	NewExecution   string   `json:"new_execution,omitempty"`
	OldMeta        string   `json:"old_meta,omitempty"`
	NewMeta        string   `json:"new_meta,omitempty"`
	ChangeKinds    []string `json:"change_kinds,omitempty"`
	// GroupsRewriting names the tool groups whose overrides rewrite this
	// tool's description; those rewrites should be reviewed against the
	// new upstream definition.
	GroupsRewriting []string `json:"groups_rewriting,omitempty"`
	// GroupsOverridingHints names the tool groups whose overrides set an
	// annotation hint on this tool; their clients see the override.
	GroupsOverridingHints []string `json:"groups_overriding_hints,omitempty"`
}

// pinsAddedTool is one unpinned live tool in a pins diff. An older daemon
// omits the field; AddedToolsKnown distinguishes that from an empty list.
// Title, Annotations, Execution, and Meta are empty from an older daemon.
type pinsAddedTool struct {
	Name         string         `json:"name"`
	Hash         string         `json:"hash"`
	Title        string         `json:"title,omitempty"`
	Description  string         `json:"description"`
	InputSchema  string         `json:"input_schema"`
	OutputSchema string         `json:"output_schema"`
	Annotations  string         `json:"annotations,omitempty"`
	Execution    string         `json:"execution,omitempty"`
	Meta         string         `json:"meta,omitempty"`
	Findings     []pins.Finding `json:"findings"`
}

// pinsDiffServer is one server's delta in the diff document. LiveServerHash
// fingerprints the live definitions; pass it to 'pins approve --expect' to
// bind the approval to this reviewed snapshot.
type pinsDiffServer struct {
	Name            string              `json:"name"`
	Status          string              `json:"status"`
	LiveServerHash  string              `json:"live_server_hash"`
	ModifiedTools   []pinsToolDiff      `json:"modified_tools"`
	NewTools        []string            `json:"new_tools"`
	AddedTools      []pinsAddedTool     `json:"added_tools"`
	RemovedTools    []string            `json:"removed_tools"`
	LastApproval    *pinapprovals.Entry `json:"last_approval,omitempty"`
	addedToolsKnown bool
}

// pinsDiffDoc is the machine-readable document emitted by `pins diff --format json`.
type pinsDiffDoc struct {
	SchemaVersion int              `json:"schema_version"`
	Stack         string           `json:"stack"`
	HasDrift      bool             `json:"has_drift"`
	Servers       []pinsDiffServer `json:"servers"`
}

// apiErrorMessage extracts the "error" field from a writeJSONError body,
// falling back to the raw body so the daemon's actual reason is never hidden.
func apiErrorMessage(body []byte, fallback string) string {
	var wire struct {
		Error string `json:"error"`
	}
	if err := json.Unmarshal(body, &wire); err == nil && wire.Error != "" {
		return wire.Error
	}
	if len(body) > 0 {
		return string(body)
	}
	return fallback
}

// fetchPinsDiff retrieves one server's diff from the running gateway.
func fetchPinsDiff(st *state.DaemonState, server string) (*pinsDiffServer, error) {
	url := fmt.Sprintf("http://localhost:%d/api/pins/%s/diff", st.Port, server)
	api := newDaemonAPIFor(*st, pinsAPITimeout)

	resp, err := api.Get(url)
	if err != nil {
		return nil, fmt.Errorf("calling pins API: %w", err)
	}
	defer resp.Body.Close()
	if err := api.describeUnauthorized(resp); err != nil {
		return nil, err
	}

	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, fmt.Errorf("reading response: %w", err)
	}

	// 404 covers two distinct cases the daemon distinguishes in its message:
	// no pins for the server, or pins exist but the server is not in the
	// gateway (removed from the stack). Surface the daemon's reason verbatim.
	if resp.StatusCode == http.StatusNotFound {
		return nil, fmt.Errorf("%s (for a server removed from the stack, run 'gridctl pins reset %s')",
			apiErrorMessage(body, "no pins found for server "+server), server)
	}
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("diff failed: %s", string(body))
	}

	var wire struct {
		Server         string              `json:"server"`
		Status         string              `json:"status"`
		LiveServerHash string              `json:"live_server_hash"`
		ModifiedTools  []pinsToolDiff      `json:"modified_tools"`
		NewTools       []string            `json:"new_tools"`
		AddedTools     *[]pinsAddedTool    `json:"added_tools"`
		RemovedTools   []string            `json:"removed_tools"`
		LastApproval   *pinapprovals.Entry `json:"last_approval,omitempty"`
	}
	if err := json.Unmarshal(body, &wire); err != nil {
		return nil, fmt.Errorf("parsing response: %w", err)
	}
	added := []pinsAddedTool{}
	known := wire.AddedTools != nil
	if known {
		added = *wire.AddedTools
		if added == nil {
			added = []pinsAddedTool{}
		}
	}
	return &pinsDiffServer{
		Name:            wire.Server,
		Status:          wire.Status,
		LiveServerHash:  wire.LiveServerHash,
		ModifiedTools:   wire.ModifiedTools,
		NewTools:        wire.NewTools,
		AddedTools:      added,
		RemovedTools:    wire.RemovedTools,
		LastApproval:    wire.LastApproval,
		addedToolsKnown: known,
	}, nil
}

// hasChanges reports whether a server's diff carries any delta.
func (sv *pinsDiffServer) hasChanges() bool {
	return len(sv.ModifiedTools)+len(sv.NewTools)+len(sv.RemovedTools) > 0
}

// serverDiffDrifted reports a drift the CLI should exit 1 for: a modified
// tool, or a diff status of drift (block mode reports that for an unapproved
// addition even when no pinned tool changed).
func serverDiffDrifted(sv *pinsDiffServer) bool {
	return sv != nil && (len(sv.ModifiedTools) > 0 || sv.Status == pins.StatusDrift)
}

// buildPinsDiffDoc assembles the diff report from the running gateway. With a
// named server it diffs that one server regardless of status. Without, it
// recomputes against live tools for every pinned server (the persisted status
// can be stale) and reports the ones with changes; servers that fail to diff
// are skipped with a warning rather than aborting the whole report.
func buildPinsDiffDoc(st *state.DaemonState, server string) (pinsDiffDoc, []string, error) {
	doc := pinsDiffDoc{
		SchemaVersion: pinsJSONSchemaVersion,
		Stack:         st.StackName,
		Servers:       []pinsDiffServer{},
	}

	if server != "" {
		sv, err := fetchPinsDiff(st, server)
		if err != nil {
			return doc, nil, err
		}
		doc.Servers = append(doc.Servers, *sv)
		doc.HasDrift = serverDiffDrifted(sv)
		return doc, nil, nil
	}

	_, servers, err := loadPinsForCLI()
	if err != nil {
		return doc, nil, err
	}

	var warnings []string
	for _, name := range sortedMapKeys(servers) {
		sv, err := fetchPinsDiff(st, name)
		if err != nil {
			warnings = append(warnings, fmt.Sprintf("skipping %s: %v", name, err))
			continue
		}
		if !sv.hasChanges() {
			continue
		}
		doc.Servers = append(doc.Servers, *sv)
		if serverDiffDrifted(sv) {
			doc.HasDrift = true
		}
	}
	return doc, warnings, nil
}

// pinsDiffExit renders the diff report and returns the process exit code:
// 0 no drift, 1 drift detected, 2 infrastructure error (including servers
// that could not be diffed, so CI never mistakes a partial report for clean).
// Drift outranks warnings: it is the actionable signal.
func pinsDiffExit(stdout, stderr io.Writer, doc pinsDiffDoc, warnings []string, format string) int {
	for _, wmsg := range warnings {
		fmt.Fprintln(stderr, "warning: "+wmsg)
	}
	if strings.EqualFold(format, "json") {
		for i := range doc.Servers {
			if doc.Servers[i].AddedTools == nil {
				doc.Servers[i].AddedTools = []pinsAddedTool{}
			}
		}
		if err := output.EncodeJSON(stdout, doc); err != nil {
			fmt.Fprintln(stderr, err)
			return pinsExitInfrastructure
		}
	} else {
		renderPinsDiffText(stdout, doc)
	}
	if doc.HasDrift {
		return pinsExitDrift
	}
	if len(warnings) > 0 {
		return pinsExitInfrastructure
	}
	return pinsExitOK
}

// renderPinsDiffText prints the human per-tool before/after view.
func renderPinsDiffText(w io.Writer, doc pinsDiffDoc) {
	if len(doc.Servers) == 0 {
		fmt.Fprintln(w, "No drift detected.")
		return
	}
	for i, sv := range doc.Servers {
		if i > 0 {
			fmt.Fprintln(w)
		}
		fmt.Fprintf(w, "%s (%s)\n", sv.Name, sv.Status)
		if len(sv.ModifiedTools)+len(sv.NewTools)+len(sv.RemovedTools) == 0 {
			renderLastApproval(w, sv.LastApproval)
			fmt.Fprintln(w, "  ✓ no changes")
			continue
		}
		renderLastApproval(w, sv.LastApproval)
		for _, d := range sv.ModifiedTools {
			if len(d.ChangeKinds) > 0 {
				fmt.Fprintf(w, "  ~ %s  [%s]\n", escapeNonPrintable(d.Name), strings.Join(d.ChangeKinds, ", "))
			} else {
				fmt.Fprintf(w, "  ~ %s\n", escapeNonPrintable(d.Name))
			}
			fmt.Fprintf(w, "      old %s  %s\n", shortPinHash(d.OldHash), escapeNonPrintable(d.OldDescription))
			fmt.Fprintf(w, "      new %s  %s\n", shortPinHash(d.NewHash), escapeNonPrintable(d.NewDescription))
			renderPinsSchemaDelta(w, d)
			renderPinsMetadataDelta(w, d)
			for _, f := range d.Findings {
				fmt.Fprintf(w, "      %s %s %s (%s, %s confidence): %s\n",
					findingGlyph(f.Severity), f.Severity, f.Code, f.Field, f.Confidence,
					escapeNonPrintable(f.Message))
				if f.Snippet != "" {
					fmt.Fprintf(w, "          snippet: %s\n", escapeNonPrintable(f.Snippet))
				}
				if f.Decoded != "" {
					fmt.Fprintf(w, "          decoded: %s\n", escapeNonPrintable(f.Decoded))
				}
			}
			for _, group := range d.GroupsRewriting {
				fmt.Fprintf(w, "      group %q rewrites this tool's description; review the rewrite against the new upstream definition\n",
					escapeNonPrintable(group))
			}
			for _, group := range d.GroupsOverridingHints {
				fmt.Fprintf(w, "      group %q overrides this tool's annotation hints; clients of that group see the override, not the downstream value\n",
					escapeNonPrintable(group))
			}
		}
		if !sv.addedToolsKnown {
			for _, name := range sv.NewTools {
				fmt.Fprintf(w, "  + %s (new tool, pinned on approve)\n", escapeNonPrintable(name))
			}
		} else {
			for _, tool := range sv.AddedTools {
				fmt.Fprintf(w, "  + %s\n", escapeNonPrintable(tool.Name))
				fmt.Fprintf(w, "      %s\n", escapeNonPrintable(tool.Description))
				fmt.Fprintf(w, "      input_schema: %s\n", escapeNonPrintable(tool.InputSchema))
				fmt.Fprintf(w, "      output_schema: %s\n", escapeNonPrintable(tool.OutputSchema))
				if tool.Title != "" {
					fmt.Fprintf(w, "      title: %s\n", escapeNonPrintable(tool.Title))
				}
				for _, field := range []struct{ label, value string }{
					{"annotations", tool.Annotations},
					{"execution", tool.Execution},
					{"meta", tool.Meta},
				} {
					if field.value != "" && field.value != "{}" {
						fmt.Fprintf(w, "      %s: %s\n", field.label, escapeNonPrintable(field.value))
					}
				}
				for _, f := range tool.Findings {
					fmt.Fprintf(w, "      %s %s %s (%s, %s confidence): %s\n",
						findingGlyph(f.Severity), f.Severity, f.Code, f.Field, f.Confidence,
						escapeNonPrintable(f.Message))
					if f.Snippet != "" {
						fmt.Fprintf(w, "          snippet: %s\n", escapeNonPrintable(f.Snippet))
					}
					if f.Decoded != "" {
						fmt.Fprintf(w, "          decoded: %s\n", escapeNonPrintable(f.Decoded))
					}
				}
			}
		}
		for _, name := range sv.RemovedTools {
			fmt.Fprintf(w, "  - %s (removed from server)\n", escapeNonPrintable(name))
		}
		fmt.Fprintf(w, "  approve with: gridctl pins approve %s --expect %s --reason \"<why>\"\n", sv.Name, sv.LiveServerHash)
	}
}

// renderPinsSchemaDelta prints the schema half of a modified-tool entry:
// old/new canonical schemas per changed schema kind, or the explicit
// pinned-before-capture note when the old schema was never recorded. Schema
// text is attacker-controlled and always escaped.
func renderPinsSchemaDelta(w io.Writer, d pinsToolDiff) {
	for _, kind := range d.ChangeKinds {
		switch kind {
		case pins.ChangeKindInputSchema:
			fmt.Fprintf(w, "      input_schema old: %s\n", escapeNonPrintable(d.OldInputSchema))
			fmt.Fprintf(w, "      input_schema new: %s\n", escapeNonPrintable(d.NewInputSchema))
		case pins.ChangeKindOutputSchema:
			fmt.Fprintf(w, "      output_schema old: %s\n", escapeNonPrintable(d.OldOutputSchema))
			fmt.Fprintf(w, "      output_schema new: %s\n", escapeNonPrintable(d.NewOutputSchema))
		case pins.ChangeKindSchemaUncaptured:
			fmt.Fprintln(w, "      pinned before schema capture; old schema unavailable, review the new schema")
			fmt.Fprintf(w, "      input_schema new: %s\n", escapeNonPrintable(d.NewInputSchema))
			fmt.Fprintf(w, "      output_schema new: %s\n", escapeNonPrintable(d.NewOutputSchema))
		}
	}
}

// renderPinsMetadataDelta prints the title, annotations, execution, and
// _meta half of a modified-tool entry: old and new values per changed kind,
// one line per annotation key whose value moved, or the pinned-before-capture
// note followed by the new values. Every value is attacker-controlled and
// escaped.
func renderPinsMetadataDelta(w io.Writer, d pinsToolDiff) {
	for _, kind := range d.ChangeKinds {
		switch kind {
		case pins.ChangeKindTitle:
			fmt.Fprintf(w, "      title old: %s\n", escapeNonPrintable(d.OldTitle))
			fmt.Fprintf(w, "      title new: %s\n", escapeNonPrintable(d.NewTitle))
		case pins.ChangeKindAnnotations:
			fmt.Fprintf(w, "      annotations old: %s\n", escapeNonPrintable(d.OldAnnotations))
			fmt.Fprintf(w, "      annotations new: %s\n", escapeNonPrintable(d.NewAnnotations))
			for _, line := range annotationKeyChanges(d.OldAnnotations, d.NewAnnotations) {
				fmt.Fprintf(w, "      %s\n", escapeNonPrintable(line))
			}
		case pins.ChangeKindExecution:
			fmt.Fprintf(w, "      execution old: %s\n", escapeNonPrintable(d.OldExecution))
			fmt.Fprintf(w, "      execution new: %s\n", escapeNonPrintable(d.NewExecution))
		case pins.ChangeKindMeta:
			fmt.Fprintf(w, "      meta old: %s\n", escapeNonPrintable(d.OldMeta))
			fmt.Fprintf(w, "      meta new: %s\n", escapeNonPrintable(d.NewMeta))
		case pins.ChangeKindMetadataUncaptured:
			fmt.Fprintln(w, "      pinned before title, annotations, execution, and _meta capture; old values unavailable, review the new values")
			fmt.Fprintf(w, "      title new: %s\n", escapeNonPrintable(d.NewTitle))
			fmt.Fprintf(w, "      annotations new: %s\n", escapeNonPrintable(d.NewAnnotations))
			fmt.Fprintf(w, "      execution new: %s\n", escapeNonPrintable(d.NewExecution))
			fmt.Fprintf(w, "      meta new: %s\n", escapeNonPrintable(d.NewMeta))
		}
	}
}

// annotationKeyChanges compares two canonical annotation objects and returns
// "<key>: <old> -> <new>" for each top-level key whose value differs, sorted
// by key, with "(not declared)" for an absent side. Values are rendered as
// compact JSON. An unparsable side yields no per-key lines.
func annotationKeyChanges(oldJSON, newJSON string) []string {
	decode := func(raw string) (map[string]json.RawMessage, bool) {
		m := map[string]json.RawMessage{}
		if raw == "" {
			return m, true
		}
		if err := json.Unmarshal([]byte(raw), &m); err != nil {
			return nil, false
		}
		return m, true
	}
	oldMap, ok := decode(oldJSON)
	if !ok {
		return nil
	}
	newMap, ok := decode(newJSON)
	if !ok {
		return nil
	}
	keys := make([]string, 0, len(oldMap)+len(newMap))
	for k := range oldMap {
		keys = append(keys, k)
	}
	for k := range newMap {
		if _, dup := oldMap[k]; !dup {
			keys = append(keys, k)
		}
	}
	sort.Strings(keys)
	show := func(v json.RawMessage, present bool) string {
		if !present {
			return "(not declared)"
		}
		return string(v)
	}
	var lines []string
	for _, k := range keys {
		o, inOld := oldMap[k]
		n, inNew := newMap[k]
		if inOld && inNew && string(o) == string(n) {
			continue
		}
		lines = append(lines, fmt.Sprintf("%s: %s -> %s", k, show(o, inOld), show(n, inNew)))
	}
	return lines
}

// findingGlyph marks a finding line by severity: !! critical, ! warn, - info.
func findingGlyph(severity string) string {
	switch severity {
	case pins.SeverityCritical:
		return "!!"
	case pins.SeverityWarn:
		return "!"
	default:
		return "-"
	}
}

// shortPinHash abbreviates a pin hash for display, keeping any scheme prefix
// (e.g. "h3:") and the first 12 hex characters.
func shortPinHash(h string) string {
	prefix := ""
	if idx := strings.IndexByte(h, ':'); idx >= 0 {
		prefix, h = h[:idx+1], h[idx+1:]
	}
	if len(h) > 12 {
		h = h[:12]
	}
	return prefix + h
}

// escapeNonPrintable renders control and other non-printable runes as visible
// escape sequences such as \n or U+202E. Tool descriptions are instructions to
// the model, and poisoned ones hide payloads in exactly this channel, so the
// reviewer must see every character.
// Backslash is escaped too, so literal escape-looking text in a description
// cannot spoof the rendering of a real hidden character.
func escapeNonPrintable(s string) string {
	if !strings.ContainsFunc(s, func(r rune) bool { return r == '\\' || !unicode.IsPrint(r) }) {
		return s
	}
	var b strings.Builder
	b.Grow(len(s))
	for _, r := range s {
		if r == '\\' {
			b.WriteString(`\\`)
			continue
		}
		if unicode.IsPrint(r) {
			b.WriteRune(r)
			continue
		}
		q := strconv.QuoteRune(r)
		b.WriteString(q[1 : len(q)-1])
	}
	return b.String()
}

func runPinsApprove(server, expectHash, reason string, evidence []string) error {
	cleaned, err := pinapprovals.ValidateReferences(evidence)
	if err != nil {
		return err
	}
	if err := pinapprovals.ValidateReason(reason); err != nil {
		return err
	}
	name, _ := pinapprovals.LocalUser()
	payload, err := pinsApproveBody(expectHash, reason, name, cleaned)
	if err != nil {
		return err
	}
	if len(payload) > 0 {
		if err := pinapprovals.ValidateApprover(name); err != nil {
			return err
		}
	}

	st, err := resolveRunningStack()
	if err != nil {
		return err
	}

	url := fmt.Sprintf("http://localhost:%d/api/pins/%s/approve", st.Port, server)

	var reqBody io.Reader
	if len(payload) > 0 {
		reqBody = strings.NewReader(string(payload))
	}

	api := newDaemonAPIFor(*st, pinsAPITimeout)
	req, err := http.NewRequest(http.MethodPost, url, reqBody)
	if err != nil {
		return fmt.Errorf("creating request: %w", err)
	}
	req.Header.Set("Content-Type", "application/json")
	api.authorize(req)
	resp, err := api.client.Do(req)
	if err != nil {
		return fmt.Errorf("calling pins API: %w", err)
	}
	defer resp.Body.Close()
	if err := api.describeUnauthorized(resp); err != nil {
		return err
	}

	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return fmt.Errorf("reading response: %w", err)
	}

	if resp.StatusCode == http.StatusNotFound {
		return fmt.Errorf("%s (for a server removed from the stack, run 'gridctl pins reset %s')",
			apiErrorMessage(body, "no pins found for server "+server), server)
	}
	if resp.StatusCode == http.StatusConflict {
		return fmt.Errorf("%s (run 'gridctl pins diff %s' to review the current definitions)",
			apiErrorMessage(body, "tool definitions changed since review"), server)
	}
	if resp.StatusCode == http.StatusBadRequest {
		return fmt.Errorf("%s", apiErrorMessage(body, "approve rejected"))
	}
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("approve failed: %s", string(body))
	}

	var result struct {
		ToolCount int    `json:"tool_count"`
		Server    string `json:"server"`
	}
	if err := json.Unmarshal(body, &result); err != nil {
		return fmt.Errorf("parsing response: %w", err)
	}

	fmt.Printf("✓ Approved schema update for %s (%d tools re-pinned)\n", server, result.ToolCount)
	printDaemonApproval(body, len(cleaned))
	return nil
}

// pinsApproveBody is the JSON posted when any of expect, reason, or evidence
// is set. A nil result keeps the unconditional approve byte-for-byte unchanged.
func pinsApproveBody(expectHash, reason, approvedBy string, evidence []string) ([]byte, error) {
	if expectHash == "" && reason == "" && len(evidence) == 0 {
		return nil, nil
	}
	payload, err := json.Marshal(map[string]any{
		"expected_server_hash": expectHash,
		"reason":               reason,
		"evidence":             evidence,
		"approved_by":          approvedBy,
	})
	if err != nil {
		return nil, fmt.Errorf("encoding request: %w", err)
	}
	return payload, nil
}

// recordedApproval is the attribution the daemon stored. OK is false when the
// response does not carry evidence_count, which is the presence marker for
// this field set. The CLI must not invent a source in that case.
type recordedApproval struct {
	Name   string
	Source string
	Count  int
	OK     bool
}

func recordedApprovalFrom(body []byte) recordedApproval {
	var raw struct {
		ApprovedBy       string `json:"approved_by"`
		ApprovedBySource string `json:"approved_by_source"`
		EvidenceCount    *int   `json:"evidence_count"`
	}
	if err := json.Unmarshal(body, &raw); err != nil || raw.EvidenceCount == nil {
		return recordedApproval{}
	}
	return recordedApproval{
		Name:   raw.ApprovedBy,
		Source: raw.ApprovedBySource,
		Count:  *raw.EvidenceCount,
		OK:     true,
	}
}

func printDaemonApproval(body []byte, fallbackCount int) {
	rec := recordedApprovalFrom(body)
	if !rec.OK {
		printRecordedApproval("", "", fallbackCount)
		return
	}
	printRecordedApproval(rec.Name, rec.Source, rec.Count)
}

func printRecordedApproval(name, source string, evidenceCount int) {
	fprintRecordedApproval(os.Stdout, name, source, evidenceCount)
}

func fprintRecordedApproval(w io.Writer, name, source string, evidenceCount int) {
	refs := fmt.Sprintf("%d reference(s)", evidenceCount)
	if name == "" {
		fmt.Fprintf(w, "  recorded approval, %s\n", refs)
		return
	}
	fmt.Fprintf(w, "  recorded approval by %s (%s), %s\n", name, source, refs)
}

func renderLastApproval(w io.Writer, entry *pinapprovals.Entry) {
	if entry == nil {
		return
	}
	line := fmt.Sprintf("    last approved %s", entry.ApprovedAt.UTC().Format(time.RFC3339))
	if entry.ApprovedBy != "" {
		line += fmt.Sprintf(" by %s (%s)", escapeNonPrintable(entry.ApprovedBy), escapeNonPrintable(entry.ApprovedBySource))
	}
	fmt.Fprintln(w, line)
	if entry.Reason != "" {
		fmt.Fprintln(w, "    "+escapeNonPrintable(entry.Reason))
	}
	for _, ref := range entry.Evidence {
		fmt.Fprintln(w, "    "+escapeNonPrintable(ref))
	}
}

func runPinsReset(server string) error {
	st, err := resolveRunningStack()
	if err != nil {
		return err
	}

	url := fmt.Sprintf("http://localhost:%d/api/pins/%s", st.Port, server)
	api := newDaemonAPIFor(*st, pinsAPITimeout)
	resp, err := api.Do(http.MethodDelete, url, nil)
	if err != nil {
		return fmt.Errorf("calling pins API: %w", err)
	}
	defer resp.Body.Close()
	if err := api.describeUnauthorized(resp); err != nil {
		return err
	}

	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return fmt.Errorf("reading response: %w", err)
	}

	if resp.StatusCode == http.StatusNotFound {
		return fmt.Errorf("no pins found for server %q. Deploy the stack first", server)
	}
	if resp.StatusCode != http.StatusOK && resp.StatusCode != http.StatusNoContent {
		return fmt.Errorf("reset failed: %s", string(body))
	}

	fmt.Println(pinsResetSuccess(server))
	return nil
}

// pinsResetSuccess is the reset confirmation. It is true for a held server
// with a live client, a held server with no live client, and a server that
// is not held: it does not claim a deploy, and it does not claim every held
// server was re-pinned now.
func pinsResetSuccess(server string) string {
	return fmt.Sprintf("Pins reset for %s. The server is re-pinned at its next verification; a held server with a live client was re-verified now.", server)
}

// pinStatusLabel returns a human-readable display string for a pin status.
func pinStatusLabel(status string) string {
	switch status {
	case pins.StatusPinned:
		return "✓ pinned"
	case pins.StatusDrift:
		return "⚠ drift"
	case pins.StatusApprovedPendingRedeploy:
		return "~ approved"
	default:
		return "— " + status
	}
}

// sortedMapKeys returns sorted keys from a string-keyed map.
func sortedMapKeys[V any](m map[string]V) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}
