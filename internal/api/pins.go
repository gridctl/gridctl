package api

import (
	"context"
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
	// (description, input_schema, output_schema, schema_uncaptured).
	OldInputSchema  string   `json:"old_input_schema,omitempty"`
	NewInputSchema  string   `json:"new_input_schema,omitempty"`
	OldOutputSchema string   `json:"old_output_schema,omitempty"`
	NewOutputSchema string   `json:"new_output_schema,omitempty"`
	ChangeKinds     []string `json:"change_kinds,omitempty"`
	// GroupsRewriting names the tool groups whose overrides rewrite this
	// tool's description. Advisory: those rewrites were written against the
	// old upstream definition and should be reviewed against the drift.
	GroupsRewriting []string `json:"groups_rewriting,omitempty"`
}

// pinsDiffResponse is the document returned by GET /api/pins/{server}/diff.
// Slices are always non-nil so consumers see [] rather than null.
// LiveServerHash is the fingerprint Approve would store for the live tools;
// pass it back as expected_server_hash on approve to bind the approval to
// this reviewed snapshot.
type pinsDiffResponse struct {
	Server         string              `json:"server"`
	Status         string              `json:"status"`
	LiveServerHash string              `json:"live_server_hash"`
	ModifiedTools  []pinsToolDiff      `json:"modified_tools"`
	NewTools       []string            `json:"new_tools"`
	RemovedTools   []string            `json:"removed_tools"`
	LastApproval   *pinapprovals.Entry `json:"last_approval,omitempty"`
}

// rewritingFor maps a drifted tool's raw name to the groups whose overrides
// rewrite its description; nil disables the cross-reference.
func buildPinsDiffResponse(vr *pins.VerifyResult, liveServerHash string, shadow map[string][]pins.Finding, rewritingFor func(toolName string) []string) pinsDiffResponse {
	resp := pinsDiffResponse{
		Server:         vr.ServerName,
		Status:         vr.Status,
		LiveServerHash: liveServerHash,
		ModifiedTools:  make([]pinsToolDiff, 0, len(vr.ModifiedTools)),
		NewTools:       vr.NewTools,
		RemovedTools:   vr.RemovedTools,
	}
	if resp.NewTools == nil {
		resp.NewTools = []string{}
	}
	if resp.RemovedTools == nil {
		resp.RemovedTools = []string{}
	}
	for _, d := range vr.ModifiedTools {
		findings := append(append([]pins.Finding{}, d.Findings...), shadow[d.Name]...)
		var groupsRewriting []string
		if rewritingFor != nil {
			groupsRewriting = rewritingFor(d.Name)
		}
		resp.ModifiedTools = append(resp.ModifiedTools, pinsToolDiff{
			Name:            d.Name,
			OldHash:         d.OldHash,
			NewHash:         d.NewHash,
			OldDescription:  d.OldDescription,
			NewDescription:  d.NewDescription,
			Findings:        findings,
			OldInputSchema:  d.OldInputSchema,
			NewInputSchema:  d.NewInputSchema,
			OldOutputSchema: d.OldOutputSchema,
			NewOutputSchema: d.NewOutputSchema,
			ChangeKinds:     d.ChangeKinds,
			GroupsRewriting: groupsRewriting,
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
	if store == nil {
		store = s.cardPinStore
	}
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

func (s *Server) cardSnapshot(ctx context.Context, server string) mcp.PinSnapshot {
	snapshot, err := s.gateway.CardTrust().Snapshot(ctx, server)
	if err != nil {
		return nil
	}
	return snapshot
}

func (s *Server) pinsForServer(ctx context.Context, name string) *pins.PinStore {
	if s.cardSnapshot(ctx, name) != nil {
		return s.cardPinStore
	}
	if s.cardPinStore != nil {
		if stored, ok := s.cardPinStore.GetServer(name); ok && hasCardRecord(stored) {
			return s.cardPinStore
		}
	}
	return s.pinStore
}

func (s *Server) hasCardPins(name string, store *pins.PinStore) bool {
	if store != nil {
		if stored, ok := store.GetServer(name); ok && hasCardRecord(stored) {
			return true
		}
	}
	_, hasSnapshot := s.gateway.Router().GetClient(name).(mcp.PinSnapshotSource)
	return hasSnapshot
}

// Ordinary MCP tools may share the reserved record's name. Only the digest-only
// representation identifies persisted card trust when no registration is live.
func hasCardRecord(stored *pins.ServerPins) bool {
	record := stored.Tools["_agent_card"]
	if record == nil || !strings.HasPrefix(record.Description, "sha256:") || len(record.Description) != 71 {
		return false
	}
	for _, c := range record.Description[7:] {
		if (c < '0' || c > '9') && (c < 'a' || c > 'f') {
			return false
		}
	}
	return (record.InputSchema == "" || record.InputSchema == "{}") && (record.OutputSchema == "" || record.OutputSchema == "{}")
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
	} else if s.cardPinStore != nil {
		for name, record := range s.cardPinStore.GetAll() {
			if hasCardRecord(record) {
				servers[name] = record
			}
		}
	}
	sc := s.newScanContext()
	for name, sp := range servers {
		decorateServerPins(sc, name, sp)
		stripPinSchemas(sp)
	}
	writeJSON(w, servers)
}

// stripPinSchemas clears the persisted canonical schemas from a server's pin
// records before serialization. The list and get endpoints feed the UI's 3s
// poll, nothing on those surfaces reads schemas, and a large stack's schemas
// add hundreds of KB per cycle; the diff endpoint is the schema surface.
// sp is the deep copy returned by the store's getters.
func stripPinSchemas(sp *pins.ServerPins) {
	if sp == nil {
		return
	}
	for _, rec := range sp.Tools {
		rec.InputSchema = ""
		rec.OutputSchema = ""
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
	store := s.pinsForServer(r.Context(), serverName)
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
	stripPinSchemas(sp)
	writeJSON(w, sp)
}

// handlePinsDiff compares a server's pinned tool definitions against its live
// tools and returns the per-tool delta (modified, new, removed). The diff is
// recomputed on demand via the read-only Verify path; nothing is persisted, so
// viewing a diff never mutates pin state.
// GET /api/pins/{server}/diff
func (s *Server) handlePinsDiff(w http.ResponseWriter, r *http.Request) {
	serverName := r.PathValue("server")
	store := s.pinsForServer(r.Context(), serverName)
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

	var tools []mcp.Tool
	if snapshot := s.cardSnapshot(r.Context(), serverName); snapshot != nil {
		tools = snapshot.Records()
	} else {
		if s.hasCardPins(serverName, store) {
			writeJSONError(w, "A2A trust registration unavailable", http.StatusConflict)
			return
		}
		client := s.gateway.Router().GetClient(serverName)
		if client == nil {
			writeJSONError(w, "Server not found in gateway: "+serverName, http.StatusNotFound)
			return
		}
		tools = client.Tools()
	}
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

	resp := buildPinsDiffResponse(vr, liveHash, s.newScanContext().shadowFindings(serverName, tools),
		func(toolName string) []string {
			return s.gateway.CurrentGroupPolicy().GroupsRewritingTool(mcp.PrefixTool(serverName, toolName))
		})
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
	store := s.pinsForServer(r.Context(), serverName)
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
	// Validate before either branch so a refused reference or approver is 400
	// and never reaches ApproveCard. A log failure on the card path still
	// surfaces as the trust service's "a2a: card pin approval failed" message,
	// which this handler maps to 409.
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

	if snapshot := s.cardSnapshot(r.Context(), serverName); snapshot != nil {
		if body.ExpectedServerHash == "" {
			writeJSONError(w, "A2A approval requires expected_server_hash", http.StatusBadRequest)
			return
		}
		if err := s.gateway.CardTrust().Approve(r.Context(), serverName, body.ExpectedServerHash, mcp.CardApproval{
			ApprovedBy:       approvedBy,
			ApprovedBySource: approvedBySource,
			Reason:           body.Reason,
			Evidence:         evidence,
		}); err != nil {
			writeJSONError(w, err.Error(), http.StatusConflict)
			return
		}
		writeApproveJSON(w, map[string]any{
			"server":     serverName,
			"tool_count": len(snapshot.Records()),
			"status":     "approved",
		}, approvedBy, approvedBySource, len(evidence))
		return
	}
	if s.hasCardPins(serverName, store) {
		writeJSONError(w, "A2A trust registration unavailable", http.StatusConflict)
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
	if s.cardSnapshot(r.Context(), serverName) != nil || s.hasCardPins(serverName, s.pinsForServer(r.Context(), serverName)) {
		writeJSONError(w, "A2A card trust requires hash-bound approval", http.StatusConflict)
		return
	}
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
