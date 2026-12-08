package api

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"

	"github.com/gridctl/gridctl/pkg/mcp"
	"github.com/gridctl/gridctl/pkg/pinapprovals"
	"github.com/gridctl/gridctl/pkg/pins"
)

// pinsToolDiff is the wire form of pins.ToolDiff. Findings merge the pin-time
// scan results with the cross-server shadowing check (P006), which runs here
// because only the API layer has the router's full tool inventory in hand.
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
	// tool's description. Advisory: those rewrites were written against the
	// old upstream definition and should be reviewed against the drift.
	GroupsRewriting []string `json:"groups_rewriting,omitempty"`
	// GroupsOverridingHints names the tool groups whose overrides set an
	// annotation hint on this tool. Clients of those groups see the
	// override, not the downstream value; an override never causes drift.
	GroupsOverridingHints []string `json:"groups_overriding_hints,omitempty"`
}

// pinsAddedTool is one live tool that is not in the pin record. Findings merge
// the verify-time scan with the cross-server shadowing check (P006).
type pinsAddedTool struct {
	Name         string `json:"name"`
	Hash         string `json:"hash"`
	Title        string `json:"title,omitempty"`
	Description  string `json:"description"`
	InputSchema  string `json:"input_schema"`
	OutputSchema string `json:"output_schema"`
	// Canonical annotations, execution, and pinned _meta subset.
	Annotations string         `json:"annotations,omitempty"`
	Execution   string         `json:"execution,omitempty"`
	Meta        string         `json:"meta,omitempty"`
	Findings    []pins.Finding `json:"findings"`
}

// pinsDiffResponse is the document returned by GET /api/pins/{server}/diff.
// Slices are always non-nil so consumers see [] rather than null.
// LiveServerHash is the fingerprint Approve would store for the live tools;
// pass it back as expected_server_hash on approve to bind the approval to
// this reviewed snapshot. added_tools carries each new tool's definition.
// new_tools is unchanged.
type pinsDiffResponse struct {
	Server         string              `json:"server"`
	Status         string              `json:"status"`
	LiveServerHash string              `json:"live_server_hash"`
	ModifiedTools  []pinsToolDiff      `json:"modified_tools"`
	NewTools       []string            `json:"new_tools"`
	AddedTools     []pinsAddedTool     `json:"added_tools"`
	RemovedTools   []string            `json:"removed_tools"`
	LastApproval   *pinapprovals.Entry `json:"last_approval,omitempty"`
}

// pinsGroupLookups maps a drifted tool's raw name to group cross-references.
// rewriting names groups whose overrides rewrite its description;
// overridingHints names groups whose overrides set an annotation hint. A nil
// function disables that cross-reference.
type pinsGroupLookups struct {
	rewriting       func(toolName string) []string
	overridingHints func(toolName string) []string
}

func buildPinsDiffResponse(vr *pins.VerifyResult, liveServerHash string, shadow map[string][]pins.Finding, groups pinsGroupLookups) pinsDiffResponse {
	resp := pinsDiffResponse{
		Server:         vr.ServerName,
		Status:         vr.Status,
		LiveServerHash: liveServerHash,
		ModifiedTools:  make([]pinsToolDiff, 0, len(vr.ModifiedTools)),
		NewTools:       vr.NewTools,
		AddedTools:     make([]pinsAddedTool, 0, len(vr.AddedTools)),
		RemovedTools:   vr.RemovedTools,
	}
	if resp.NewTools == nil {
		resp.NewTools = []string{}
	}
	if resp.RemovedTools == nil {
		resp.RemovedTools = []string{}
	}
	for _, t := range vr.AddedTools {
		findings := append(append([]pins.Finding{}, t.Findings...), shadow[t.Name]...)
		if findings == nil {
			findings = []pins.Finding{}
		}
		resp.AddedTools = append(resp.AddedTools, pinsAddedTool{
			Name:         t.Name,
			Hash:         t.Hash,
			Title:        t.Title,
			Description:  t.Description,
			InputSchema:  t.InputSchema,
			OutputSchema: t.OutputSchema,
			Annotations:  t.Annotations,
			Execution:    t.Execution,
			Meta:         t.Meta,
			Findings:     findings,
		})
	}
	for _, d := range vr.ModifiedTools {
		findings := append(append([]pins.Finding{}, d.Findings...), shadow[d.Name]...)
		var groupsRewriting, groupsOverridingHints []string
		if groups.rewriting != nil {
			groupsRewriting = groups.rewriting(d.Name)
		}
		if groups.overridingHints != nil {
			groupsOverridingHints = groups.overridingHints(d.Name)
		}
		resp.ModifiedTools = append(resp.ModifiedTools, pinsToolDiff{
			Name:                  d.Name,
			OldHash:               d.OldHash,
			NewHash:               d.NewHash,
			OldDescription:        d.OldDescription,
			NewDescription:        d.NewDescription,
			Findings:              findings,
			OldInputSchema:        d.OldInputSchema,
			NewInputSchema:        d.NewInputSchema,
			OldOutputSchema:       d.OldOutputSchema,
			NewOutputSchema:       d.NewOutputSchema,
			OldTitle:              d.OldTitle,
			NewTitle:              d.NewTitle,
			OldAnnotations:        d.OldAnnotations,
			NewAnnotations:        d.NewAnnotations,
			OldExecution:          d.OldExecution,
			NewExecution:          d.NewExecution,
			OldMeta:               d.OldMeta,
			NewMeta:               d.NewMeta,
			ChangeKinds:           d.ChangeKinds,
			GroupsRewriting:       groupsRewriting,
			GroupsOverridingHints: groupsOverridingHints,
		})
	}
	return resp
}

// scanContext bundles the per-request state for the P006 cross-server
// shadowing check: the live tool inventory (built once per request, not per
// server) and the store's scan settings. A nil scanContext means scanning is
// off and every shadow helper becomes a no-op.
type scanContext struct {
	inventory map[string][]string
	ignore    []string
}

// newScanContext snapshots the router inventory and scan config, or returns
// nil when the scanner is disabled.
func (s *Server) newScanContext() *scanContext {
	store := s.pinStore
	if store == nil || !store.ScanEnabled() {
		return nil
	}
	inventory := make(map[string][]string)
	for _, client := range s.gateway.Router().Clients() {
		tools := client.Tools()
		names := make([]string, 0, len(tools))
		for _, t := range tools {
			names = append(names, t.Name)
		}
		inventory[client.Name()] = names
	}
	return &scanContext{inventory: inventory, ignore: store.ScanIgnoreCodes()}
}

// shadowFindings runs the P006 check for the given tools of serverName.
func (sc *scanContext) shadowFindings(serverName string, tools []mcp.Tool) map[string][]pins.Finding {
	if sc == nil {
		return nil
	}
	out := make(map[string][]pins.Finding)
	for _, t := range tools {
		if findings := pins.FilterFindings(pins.ScanShadowing(t, serverName, sc.inventory), sc.ignore); len(findings) > 0 {
			out[t.Name] = findings
		}
	}
	return out
}

// handleListPins returns all servers' pin records.
// GET /api/pins
//
// When schema pinning is not configured the store is nil. That is a normal,
// expected state rather than an error, so this returns 200 with an empty object
// (the same shape as a configured-but-empty store). The UI polls this endpoint
// on every refresh cycle; returning a 5xx here would log a console error on each
// poll for stacks that simply do not enable pinning.
func (s *Server) handleListPins(w http.ResponseWriter, r *http.Request) {
	servers := make(map[string]*pins.ServerPins)
	if s.pinStore != nil {
		servers = s.pinStore.GetAll()
	}
	sc := s.newScanContext()
	for name, sp := range servers {
		decorateServerPins(sc, name, sp)
		stripPinDefinitions(sp)
	}
	writeJSON(w, servers)
}

// stripPinDefinitions clears the persisted canonical schemas, title,
// annotations, execution, and _meta from a server's pin records before
// serialization. The list and get endpoints feed the UI's 3s poll, nothing on
// those surfaces reads them, and a large stack's schemas add hundreds of KB
// per cycle; the diff endpoint is the definition surface. sp is the deep copy
// returned by the store's getters.
func stripPinDefinitions(sp *pins.ServerPins) {
	if sp == nil {
		return
	}
	for _, rec := range sp.Tools {
		rec.InputSchema = ""
		rec.OutputSchema = ""
		rec.Title = ""
		rec.Annotations = ""
		rec.Execution = ""
		rec.Meta = ""
	}
}

// decorateServerPins overlays P006 shadowing findings onto a server's pin
// records. Stored findings cover the pin-time checks (P001-P005); shadowing
// is relative to the CURRENT set of registered servers, so it is recomputed
// per read from stored descriptions. sp is the deep copy returned by the
// store's getters, so appending in place never touches store state.
func decorateServerPins(sc *scanContext, serverName string, sp *pins.ServerPins) {
	if sc == nil || sp == nil {
		return
	}
	tools := make([]mcp.Tool, 0, len(sp.Tools))
	for _, rec := range sp.Tools {
		tools = append(tools, mcp.Tool{Name: rec.Name, Description: rec.Description})
	}
	shadow := sc.shadowFindings(serverName, tools)
	for name, extra := range shadow {
		if rec, ok := sp.Tools[name]; ok {
			rec.Findings = append(rec.Findings, extra...)
		}
	}
}

// handleGetServerPins returns the pin record for a single server.
// GET /api/pins/{server}
func (s *Server) handleGetServerPins(w http.ResponseWriter, r *http.Request) {
	serverName := r.PathValue("server")
	store := s.pinStore
	if store == nil {
		writeJSONError(w, "Pin store not available", http.StatusServiceUnavailable)
		return
	}
	sp, ok := store.GetServer(serverName)
	if !ok {
		writeJSONError(w, "No pins found for server: "+serverName, http.StatusNotFound)
		return
	}
	decorateServerPins(s.newScanContext(), serverName, sp)
	stripPinDefinitions(sp)
	writeJSON(w, sp)
}

// handlePinsDiff compares a server's pinned tool definitions against its live
// tools and returns the per-tool delta (modified, new, removed). The diff is
// recomputed on demand via the read-only Verify path; nothing is persisted, so
// viewing a diff never mutates pin state.
// GET /api/pins/{server}/diff
func (s *Server) handlePinsDiff(w http.ResponseWriter, r *http.Request) {
	serverName := r.PathValue("server")
	store := s.pinStore
	if store == nil {
		writeJSONError(w, "Pin store not available", http.StatusServiceUnavailable)
		return
	}

	// A server with no pins has nothing to diff against; mirror the
	// get-server semantics rather than returning an empty diff.
	if _, ok := store.GetServer(serverName); !ok {
		writeJSONError(w, "No pins found for server: "+serverName, http.StatusNotFound)
		return
	}

	client := s.gateway.Router().GetClient(serverName)
	if client == nil {
		writeJSONError(w, "Server not found in gateway: "+serverName, http.StatusNotFound)
		return
	}
	tools := client.Tools()
	vr, err := store.Verify(serverName, tools)
	if err != nil {
		writeJSONError(w, "Failed to compute diff: "+err.Error(), http.StatusInternalServerError)
		return
	}

	liveHash, err := pins.HashTools(tools)
	if err != nil {
		writeJSONError(w, "Failed to fingerprint live tools: "+err.Error(), http.StatusInternalServerError)
		return
	}

	policy := s.gateway.CurrentGroupPolicy()
	resp := buildPinsDiffResponse(vr, liveHash, s.newScanContext().shadowFindings(serverName, tools), pinsGroupLookups{
		rewriting: func(toolName string) []string {
			return policy.GroupsRewritingTool(mcp.PrefixTool(serverName, toolName))
		},
		overridingHints: func(toolName string) []string {
			return policy.GroupsOverridingHints(mcp.PrefixTool(serverName, toolName))
		},
	})
	// A held addition is drift even though no pinned tool was modified.
	// Warn mode keeps the store's new_tools status.
	if len(resp.AddedTools) > 0 && len(resp.ModifiedTools) == 0 && s.gateway.PinAction() == "block" {
		resp.Status = pins.StatusDrift
	}
	if sp, ok := store.GetServer(serverName); ok && len(sp.Approvals) > 0 {
		latest := sp.Approvals[0]
		resp.LastApproval = &latest
	}
	writeJSON(w, resp)
}

// approveRequestMaxBytes bounds pin and skill-pin approve bodies. A valid
// body is a reason (4096 bytes), sixteen references (2048 each), and a short
// approver name, plus JSON overhead. 128 KiB leaves room for escaping without
// accepting an unbounded write into the approvals log.
const approveRequestMaxBytes = 128 * 1024

var errApproveBodyTooLarge = errors.New("request body too large")

func decodeApproveBody(r *http.Request, dest any) error {
	if r == nil || r.Body == nil {
		return nil
	}
	data, err := io.ReadAll(io.LimitReader(r.Body, approveRequestMaxBytes+1))
	if err != nil {
		return fmt.Errorf("reading request body: %w", err)
	}
	if len(data) > approveRequestMaxBytes {
		return errApproveBodyTooLarge
	}
	if len(strings.TrimSpace(string(data))) == 0 {
		return nil
	}
	if err := json.Unmarshal(data, dest); err != nil {
		return err
	}
	return nil
}

func approvalInputStatus(err error) bool {
	return errors.Is(err, pinapprovals.ErrCredentialShaped) ||
		errors.Is(err, pinapprovals.ErrInvalidReference) ||
		errors.Is(err, pinapprovals.ErrTooManyReferences) ||
		errors.Is(err, pinapprovals.ErrReasonTooLong) ||
		errors.Is(err, pinapprovals.ErrInvalidApprover)
}

// resolveApprovalAttribution validates the declared name before resolution,
// then validates the name that will be stored. A credential-shaped declared
// name is refused even when a verified principal would otherwise win, so the
// value never reaches the approvals log.
func resolveApprovalAttribution(r *http.Request, declared string) (string, string, error) {
	declared = strings.TrimSpace(declared)
	if err := pinapprovals.ValidateApprover(declared); err != nil {
		return "", "", err
	}
	name, source := pinapprovals.ResolveApprover(mcp.PrincipalFromContext(r.Context()), declared)
	name = strings.TrimSpace(name)
	if err := pinapprovals.ValidateApprover(name); err != nil {
		return "", "", err
	}
	return name, source, nil
}

func writeApproveJSON(w http.ResponseWriter, fields map[string]any, approvedBy, approvedBySource string, evidenceCount int) {
	fields["approved_by"] = approvedBy
	fields["approved_by_source"] = approvedBySource
	fields["evidence_count"] = evidenceCount
	writeJSON(w, fields)
}

// handleApprovePins re-pins the current tool definitions for a server, clearing drift.
// POST /api/pins/{server}/approve
//
// The optional JSON body {"expected_server_hash": "..."} binds the approval
// to a reviewed diff: when present, the live tools must still hash to that
// fingerprint (as returned by the diff endpoint's live_server_hash) or the
// approval is rejected with 409, so definitions that changed after review
// can never be pinned unseen. An empty body preserves the unconditional
// approve for existing callers.
func (s *Server) handleApprovePins(w http.ResponseWriter, r *http.Request) {
	serverName := r.PathValue("server")
	store := s.pinStore
	if store == nil {
		writeJSONError(w, "Pin store not available", http.StatusServiceUnavailable)
		return
	}

	var body struct {
		ExpectedServerHash string   `json:"expected_server_hash"`
		Reason             string   `json:"reason"`
		Evidence           []string `json:"evidence"`
		// ApprovedBy is a caller-declared name. A credential-shaped or overlong
		// name is refused before resolution. Otherwise a verified principal wins.
		ApprovedBy string `json:"approved_by"`
	}
	if err := decodeApproveBody(r, &body); err != nil {
		if errors.Is(err, errApproveBodyTooLarge) {
			writeJSONError(w, err.Error(), http.StatusBadRequest)
			return
		}
		writeJSONError(w, "Invalid request body: "+err.Error(), http.StatusBadRequest)
		return
	}
	// Validate before approval so a refused reference or approver is 400.
	if err := pinapprovals.ValidateReason(body.Reason); err != nil {
		writeJSONError(w, err.Error(), http.StatusBadRequest)
		return
	}
	evidence, err := pinapprovals.ValidateReferences(body.Evidence)
	if err != nil {
		writeJSONError(w, err.Error(), http.StatusBadRequest)
		return
	}
	approvedBy, approvedBySource, err := resolveApprovalAttribution(r, body.ApprovedBy)
	if err != nil {
		writeJSONError(w, err.Error(), http.StatusBadRequest)
		return
	}

	// Verify the server has existing pins before approving.
	if _, ok := store.GetServer(serverName); !ok {
		writeJSONError(w, "No pins found for server: "+serverName, http.StatusNotFound)
		return
	}

	// Fetch the current live tools from the gateway router.
	client := s.gateway.Router().GetClient(serverName)
	if client == nil {
		writeJSONError(w, "Server not found in gateway: "+serverName, http.StatusNotFound)
		return
	}
	tools := client.Tools()

	if body.ExpectedServerHash != "" {
		liveHash, err := pins.HashTools(tools)
		if err != nil {
			writeJSONError(w, "Failed to fingerprint live tools: "+err.Error(), http.StatusInternalServerError)
			return
		}
		if liveHash != body.ExpectedServerHash {
			writeJSONError(w,
				"Tool definitions changed since the reviewed diff; fetch the diff again and re-review",
				http.StatusConflict)
			return
		}
	}

	if err := store.Approve(r.Context(), serverName, tools, pins.ApproveRequest{
		ExpectedHash:     body.ExpectedServerHash,
		Reason:           body.Reason,
		Evidence:         evidence,
		ApprovedBy:       approvedBy,
		ApprovedBySource: approvedBySource,
	}); err != nil {
		if approvalInputStatus(err) {
			writeJSONError(w, err.Error(), http.StatusBadRequest)
			return
		}
		writeJSONError(w, "Failed to approve pins: "+err.Error(), http.StatusInternalServerError)
		return
	}

	// The approval of the reviewed definitions is already recorded. A clean
	// re-verify releases the hold; a new drift leaves it in place. Either
	// way the 200 body is unchanged. A verifier error does not roll the pin
	// back, and a retry re-pins the same definitions.
	if err := s.gateway.ReverifyServerPins(r.Context(), serverName); err != nil {
		writeJSONError(w, fmt.Sprintf("Pins approved, but re-verification failed; the server is still held: %v", err), http.StatusInternalServerError)
		return
	}

	writeApproveJSON(w, map[string]any{
		"server":     serverName,
		"tool_count": len(tools),
		"status":     "approved",
	}, approvedBy, approvedBySource, len(evidence))
}

// handleResetPins deletes the pin record for a server.
// DELETE /api/pins/{server}
func (s *Server) handleResetPins(w http.ResponseWriter, r *http.Request) {
	serverName := r.PathValue("server")
	if s.pinStore == nil {
		writeJSONError(w, "Pin store not available", http.StatusServiceUnavailable)
		return
	}

	if _, ok := s.pinStore.GetServer(serverName); !ok {
		writeJSONError(w, "No pins found for server: "+serverName, http.StatusNotFound)
		return
	}

	if err := s.pinStore.Reset(serverName); err != nil {
		writeJSONError(w, "Failed to reset pins: "+err.Error(), http.StatusInternalServerError)
		return
	}

	// A held registered server with a live client is re-pinned on first use
	// and released, including when that replica is unhealthy. A registered
	// server with no live client is not re-verified and stays held. A
	// server that is not held keeps the lazy re-pin on the next verify.
	if s.gateway != nil && s.gateway.ServerPinHeld(serverName) && s.gateway.Router().GetReplicaSet(serverName) != nil {
		if err := s.gateway.ReverifyServerPins(r.Context(), serverName); err != nil {
			writeJSONError(w, fmt.Sprintf("Pins reset, but re-verification failed; the server is still held: %v", err), http.StatusInternalServerError)
			return
		}
	}

	w.WriteHeader(http.StatusNoContent)
}
