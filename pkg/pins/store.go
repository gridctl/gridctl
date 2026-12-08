package pins

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/gridctl/gridctl/pkg/mcp"
	"github.com/gridctl/gridctl/pkg/pinapprovals"
	"github.com/gridctl/gridctl/pkg/state"
)

const (
	lockTimeout = 5 * time.Second
	// FileVersion is the pin file version this binary writes and the highest
	// version it accepts. Advertised by `gridctl info --json`.
	FileVersion = "3"
	fileVersion = FileVersion
	filePerm    = os.FileMode(0600)
)

// Hash scheme prefixes. schemeV3Prefix marks the current scheme, which covers
// name, title, description, both schemas, annotations, execution, and the
// pinned _meta keys. schemeV2Prefix covers name, description, inputSchema, and
// outputSchema. Unprefixed digests are the legacy scheme (no outputSchema).
// Verification recomputes under the scheme recorded on each pin so a scheme
// change never presents as drift; VerifyOrPin rewrites clean older pins to the
// current scheme.
const (
	schemeV3Prefix = "h3:"
	schemeV2Prefix = "h2:"
)

// IsCurrentScheme reports whether a pin hash was computed under the current
// scheme. Every other non-empty hash is an older scheme.
func IsCurrentScheme(hash string) bool {
	return strings.HasPrefix(hash, schemeV3Prefix)
}

// Sentinel errors reported by Load. A caller that prefers availability over
// strictness (the daemon) may match ErrCorrupt and continue with the empty
// store Load leaves behind; ErrNewerVersion must never be papered over, or
// this binary would re-pin from scratch and overwrite the newer file.
var (
	ErrCorrupt      = errors.New("corrupt pin file")
	ErrNewerVersion = errors.New("pin file written by a newer gridctl")
)

// PinStore manages TOFU schema pins for a deployed stack.
// It is safe for concurrent use: in-memory access is guarded by a RWMutex,
// and disk writes are serialized via state.WithLock.
type PinStore struct {
	stackName string
	path      string
	logPath   string
	log       *pinapprovals.Log
	mu        sync.RWMutex
	data      *PinFile

	// scanEnabled controls the poisoning heuristics run at pin and verify
	// time (default on); scanIgnore drops findings by code (e.g. "P004").
	// Both are advisory-only knobs: they never affect hashing or drift.
	scanEnabled bool
	scanIgnore  []string
}

// New creates a PinStore for the given stack name.
// The pin file lives at ~/.gridctl/pins/{stackName}.json.
// Call Load() before performing verification or pinning operations.
func New(stackName string) *PinStore {
	ps := &PinStore{
		stackName:   stackName,
		scanEnabled: true,
	}
	ps.data = ps.emptyPinFile()
	return ps
}

// ensurePath resolves the on-disk location lazily so New stays error-free;
// resolution fails only when no home directory is available. Callers hold
// ps.mu.
func (ps *PinStore) ensurePath() error {
	if ps.path != "" {
		if ps.logPath == "" {
			// A caller that set path without logPath keeps the log beside
			// that path, never under the real home.
			ps.logPath = filepath.Join(filepath.Dir(ps.path), "approvals", "tools", ps.stackName+".json")
		}
		return nil
	}
	p, err := state.PinsPath(ps.stackName)
	if err != nil {
		return fmt.Errorf("pins: resolving pin file path: %w", err)
	}
	lp, err := state.PinApprovalsPath(ps.stackName)
	if err != nil {
		return fmt.Errorf("pins: resolving approvals log path: %w", err)
	}
	ps.path = p
	ps.logPath = lp
	return nil
}

// NewWithPath creates a PinStore that stores pins in dir/{stackName}.json.
// Intended for testing where the real state directory should not be used.
func NewWithPath(dir, stackName string) *PinStore {
	ps := &PinStore{
		stackName:   stackName,
		path:        filepath.Join(dir, stackName+".json"),
		logPath:     filepath.Join(dir, "approvals", "tools", stackName+".json"),
		scanEnabled: true,
	}
	ps.data = ps.emptyPinFile()
	return ps
}

// SetScanConfig configures the poisoning scanner: enabled toggles it, ignore
// suppresses findings by code. Safe to call while the store is verifying.
func (ps *PinStore) SetScanConfig(enabled bool, ignore []string) {
	ps.mu.Lock()
	defer ps.mu.Unlock()
	ps.scanEnabled = enabled
	ps.scanIgnore = append([]string(nil), ignore...)
}

// scanFindings runs the poisoning scan for one tool under the store's scan
// settings. Caller must hold ps.mu (read or write).
func (ps *PinStore) scanFindings(t mcp.Tool) []Finding {
	if !ps.scanEnabled {
		return nil
	}
	return FilterFindings(ScanTool(t), ps.scanIgnore)
}

// upgradeFindings rescans a tool whose pin is gaining scheme three fields
// without discarding stored evidence: with the scanner off the stored rows
// stay as they are, and stored rows for ignored codes are kept beside the
// fresh scan. Caller must hold ps.mu.
func (ps *PinStore) upgradeFindings(stored []Finding, t mcp.Tool) []Finding {
	if !ps.scanEnabled {
		return stored
	}
	out := ps.scanFindings(t)
	if len(ps.scanIgnore) == 0 {
		return out
	}
	ignored := make(map[string]bool, len(ps.scanIgnore))
	for _, code := range ps.scanIgnore {
		ignored[strings.ToUpper(strings.TrimSpace(code))] = true
	}
	for _, f := range stored {
		if ignored[f.Code] {
			out = append(out, f)
		}
	}
	return out
}

// ScanEnabled reports whether the poisoning scanner is on for this store.
// Callers that compute supplementary findings outside the store (the API
// layer's cross-server shadowing check) use this to honor the same config.
func (ps *PinStore) ScanEnabled() bool {
	ps.mu.RLock()
	defer ps.mu.RUnlock()
	return ps.scanEnabled
}

// ScanIgnoreCodes returns a copy of the configured ignore list.
func (ps *PinStore) ScanIgnoreCodes() []string {
	ps.mu.RLock()
	defer ps.mu.RUnlock()
	return append([]string(nil), ps.scanIgnore...)
}

// Load reads the pin file from disk into memory.
// If the file does not exist, the store starts empty (ready for first pin).
// A file that cannot be parsed returns an error wrapping ErrCorrupt, and a
// file written by a newer gridctl returns one wrapping ErrNewerVersion; in
// both cases the in-memory store is reset to empty so a caller that chooses
// to continue anyway has a usable store.
func (ps *PinStore) Load() error {
	ps.mu.Lock()
	defer ps.mu.Unlock()

	if err := ps.ensurePath(); err != nil {
		return err
	}
	pinErr := ps.loadPinFileLocked()
	// Load has no caller context. Cancellation of a later Approve still
	// applies to the log write; this read is the startup and CLI path.
	logErr := ps.loadApprovalsLocked(context.Background())
	if logErr != nil {
		return logErr
	}
	if pinErr != nil {
		return pinErr
	}
	ps.projectApprovalsLocked()
	return nil
}

func (ps *PinStore) loadPinFileLocked() error {
	data, err := os.ReadFile(ps.path)
	if err != nil {
		if os.IsNotExist(err) {
			ps.data = ps.emptyPinFile()
			return nil
		}
		return fmt.Errorf("pins: reading pin file: %w", err)
	}

	var pf PinFile
	if err := json.Unmarshal(data, &pf); err != nil {
		ps.data = ps.emptyPinFile()
		return fmt.Errorf("pins: %w at %s: %v", ErrCorrupt, ps.path, err)
	}
	switch pf.Version {
	case "", "1", "2", fileVersion:
	default:
		ps.data = ps.emptyPinFile()
		return fmt.Errorf("pins: %w: %s has version %q; upgrade gridctl to use it", ErrNewerVersion, ps.path, pf.Version)
	}
	if pf.Servers == nil {
		pf.Servers = make(map[string]*ServerPins)
	}
	ps.data = &pf
	return nil
}

// loadApprovalsLocked opens and reads the tool approvals log. A corrupt log
// is logged and treated as empty history. A newer-version log is returned as
// pins.ErrNewerVersion. Caller holds ps.mu.
func (ps *PinStore) loadApprovalsLocked(ctx context.Context) error {
	if err := ps.ensurePath(); err != nil {
		return err
	}
	if ps.log == nil {
		ps.log = pinapprovals.Open(ps.logPath, ps.stackName, pinapprovals.KindTool)
	}
	err := ps.log.Load(ctx)
	if err == nil {
		return nil
	}
	if errors.Is(err, pinapprovals.ErrCorrupt) {
		slog.Warn("pins: approvals log unreadable; continuing with empty history", "path", ps.logPath, "error", err)
		return nil
	}
	if errors.Is(err, pinapprovals.ErrNewerVersion) {
		return fmt.Errorf("pins: %w: %v", ErrNewerVersion, err)
	}
	return fmt.Errorf("pins: loading approvals log: %w", err)
}

func (ps *PinStore) projectApprovalsLocked() {
	for name, sp := range ps.data.Servers {
		if sp == nil {
			continue
		}
		ps.applyApprovalsLocked(name, sp)
	}
}

func (ps *PinStore) applyApprovalsLocked(name string, sp *ServerPins) {
	if ps.log != nil {
		sp.Approvals = ps.log.History(name)
	}
}

// GetAll returns a deep-copied snapshot of all server pin records. Callers
// iterate and marshal the result outside the store's lock while the gateway's
// verify path mutates records in place (scheme upgrades, re-pins), so shared
// pointers would be a data race and shared maps a runtime panic.
func (ps *PinStore) GetAll() map[string]*ServerPins {
	ps.mu.RLock()
	defer ps.mu.RUnlock()

	out := make(map[string]*ServerPins, len(ps.data.Servers))
	for k, v := range ps.data.Servers {
		out[k] = copyServerPins(v)
	}
	return out
}

// GetServer returns a deep-copied pin record for a single server; see GetAll
// for why a copy.
func (ps *PinStore) GetServer(serverName string) (*ServerPins, bool) {
	ps.mu.RLock()
	defer ps.mu.RUnlock()

	sp, ok := ps.data.Servers[serverName]
	if !ok {
		return nil, false
	}
	return copyServerPins(sp), true
}

// copyServerPins deep-copies a ServerPins for lock-free consumption.
func copyServerPins(sp *ServerPins) *ServerPins {
	if sp == nil {
		return nil
	}
	out := *sp
	out.Approvals = pinapprovals.CloneEntries(sp.Approvals)
	out.Tools = make(map[string]*PinRecord, len(sp.Tools))
	for name, rec := range sp.Tools {
		recCopy := *rec
		recCopy.Findings = append([]Finding(nil), rec.Findings...)
		out.Tools[name] = &recCopy
	}
	return &out
}

// VerifyOrPin is the primary entry point called on RefreshTools.
// On first use it pins the tools; on subsequent calls it verifies against pins.
// New tools not in pins are auto-pinned; modified tools trigger VerifyStatusDrift.
// It is VerifyOrPinWith with the zero options.
func (ps *PinStore) VerifyOrPin(serverName string, tools []mcp.Tool) (*VerifyResult, error) {
	return ps.VerifyOrPinWith(serverName, tools, VerifyOptions{})
}

// VerifyOrPinWith is VerifyOrPin with options. HoldAdditions leaves tools that
// are not yet pinned unpinned, sets the server status to drift, and reports
// them. First use (no pin record) still pins every tool in both modes.
func (ps *PinStore) VerifyOrPinWith(serverName string, tools []mcp.Tool, opts VerifyOptions) (*VerifyResult, error) {
	return ps.withFileLock(func() (*VerifyResult, error) {
		ps.mu.Lock()
		defer ps.mu.Unlock()

		sp := ps.data.Servers[serverName]
		if sp == nil {
			// First time: pin everything, including when the caller holds additions.
			result, err := ps.pinServer(serverName, tools)
			if err != nil {
				return nil, err
			}
			if err := ps.saveLocked(); err != nil {
				return nil, err
			}
			return result, nil
		}

		return ps.verifyAndUpdate(serverName, sp, tools, opts)
	})
}

// Verify checks tools against stored pins without pinning new tools.
// Unlike VerifyOrPin, new tools are not auto-pinned.
func (ps *PinStore) Verify(serverName string, tools []mcp.Tool) (*VerifyResult, error) {
	ps.mu.RLock()
	defer ps.mu.RUnlock()

	sp := ps.data.Servers[serverName]
	if sp == nil {
		return &VerifyResult{ServerName: serverName, Status: VerifyStatusPinned}, nil
	}

	return ps.buildVerifyResult(serverName, sp, tools)
}

// ApproveRequest is one explicit tool-schema approval. There is no
// findings-require-reason gate. ExpectedHash is recorded as Bound when
// non-empty; the caller rejects a stale hash before Approve.
type ApproveRequest struct {
	ExpectedHash     string
	Reason           string
	Evidence         []string
	ApprovedBy       string
	ApprovedBySource string
}

// Approve re-pins the current tool definitions for a server, clearing drift,
// and appends an approval entry. Reason and references are validated before
// any file write. The log append runs inside the file lock before the pin
// file is rewritten; a log error leaves the pin file unchanged. ApprovedHash
// is the server hash pinServer stores.
func (ps *PinStore) Approve(ctx context.Context, serverName string, tools []mcp.Tool, req ApproveRequest) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := pinapprovals.ValidateReason(req.Reason); err != nil {
		return err
	}
	evidence, err := pinapprovals.ValidateReferences(req.Evidence)
	if err != nil {
		return err
	}
	approvedBy := strings.TrimSpace(req.ApprovedBy)
	if err := pinapprovals.ValidateApprover(approvedBy); err != nil {
		return err
	}
	hash, err := HashTools(tools)
	if err != nil {
		return err
	}
	_, err = ps.withFileLock(func() (*VerifyResult, error) {
		ps.mu.Lock()
		defer ps.mu.Unlock()

		if err := ps.loadApprovalsLocked(ctx); err != nil {
			return nil, err
		}
		by, source := approvedBy, req.ApprovedBySource
		if by == "" {
			source = ""
		}
		entry := pinapprovals.Entry{
			ApprovedAt:       time.Now().UTC(),
			ApprovedBy:       by,
			ApprovedBySource: source,
			ApprovedHash:     hash,
			Bound:            req.ExpectedHash != "",
			Reason:           req.Reason,
			Evidence:         evidence,
		}
		if err := ps.log.Append(ctx, serverName, entry); err != nil {
			return nil, err
		}
		if _, err := ps.pinServer(serverName, tools); err != nil {
			return nil, err
		}
		return nil, ps.saveLocked()
	})
	return err
}

// Reset deletes the pin record for a server. The next VerifyOrPin call will re-pin.
func (ps *PinStore) Reset(serverName string) error {
	_, err := ps.withFileLock(func() (*VerifyResult, error) {
		ps.mu.Lock()
		defer ps.mu.Unlock()

		delete(ps.data.Servers, serverName)
		return nil, ps.saveLocked()
	})
	return err
}

// --- internal helpers ---

// withFileLock runs fn under a file-level lock to serialize writes across processes.
func (ps *PinStore) withFileLock(fn func() (*VerifyResult, error)) (*VerifyResult, error) {
	var result *VerifyResult
	err := state.WithLock("pins-"+ps.stackName, lockTimeout, func() error {
		var e error
		result, e = fn()
		return e
	})
	return result, err
}

// HashTools computes the server-level fingerprint that Approve would store
// for the given tools. It lets callers bind an approval to a reviewed
// snapshot: capture the fingerprint when rendering a diff, then compare it
// against the live one at approve time and reject on mismatch, closing the
// window where a server swaps in unreviewed definitions between review and
// approval.
func HashTools(tools []mcp.Tool) (string, error) {
	hashes := make([]string, 0, len(tools))
	for _, t := range sortedTools(tools) {
		h, err := hashTool(t)
		if err != nil {
			return "", fmt.Errorf("pins: hashing tool %q: %w", t.Name, err)
		}
		hashes = append(hashes, h)
	}
	return hashStrings(hashes), nil
}

// pinServer hashes all provided tools and stores them as a fresh pin record.
// Caller must hold ps.mu.Lock().
func (ps *PinStore) pinServer(serverName string, tools []mcp.Tool) (*VerifyResult, error) {
	now := time.Now().UTC()
	toolRecords := make(map[string]*PinRecord, len(tools))
	hashes := make([]string, 0, len(tools))

	flagged := 0
	for _, t := range sortedTools(tools) {
		rec, err := ps.newPinRecord(t, now)
		if err != nil {
			return nil, err
		}
		if sev := MaxSeverity(rec.Findings); sev == SeverityWarn || sev == SeverityCritical {
			flagged++
		}
		toolRecords[t.Name] = rec
		hashes = append(hashes, rec.Hash)
	}
	if flagged > 0 {
		slog.Warn("pins: poisoning heuristics flagged tools at pin time",
			"server", serverName,
			"flagged", flagged,
			"hint", "review with 'gridctl pins list' or the Pins workspace")
	}

	// Preserve original PinnedAt when re-pinning (approve flow).
	pinnedAt := now
	if existing := ps.data.Servers[serverName]; existing != nil {
		pinnedAt = existing.PinnedAt
	}

	record := &ServerPins{
		ServerHash:     hashStrings(hashes),
		PinnedAt:       pinnedAt,
		LastVerifiedAt: now,
		ToolCount:      len(tools),
		Status:         StatusPinned,
		Tools:          toolRecords,
	}
	ps.applyApprovalsLocked(serverName, record)
	ps.data.Servers[serverName] = record

	slog.Info("pins: pinned server", "server", serverName, "tools", len(tools))
	return &VerifyResult{ServerName: serverName, Status: VerifyStatusPinned}, nil
}

// verifyAndUpdate compares current tools against stored pins, updates state, and saves.
// Caller must hold ps.mu.Lock().
func (ps *PinStore) verifyAndUpdate(serverName string, sp *ServerPins, tools []mcp.Tool, opts VerifyOptions) (*VerifyResult, error) {
	result, err := ps.buildVerifyResult(serverName, sp, tools)
	if err != nil {
		return nil, err
	}

	now := time.Now().UTC()
	sp.LastVerifiedAt = now

	holdNew := opts.HoldAdditions && len(result.NewTools) > 0
	if len(result.ModifiedTools) > 0 {
		sp.Status = StatusDrift
		slog.Warn("pins: schema drift detected",
			"server", serverName,
			"modified", len(result.ModifiedTools))
	} else if holdNew {
		// Additions are not modified tools, but a held addition is still drift:
		// the else branch would otherwise reset status to pinned on every call.
		sp.Status = StatusDrift
	} else {
		sp.Status = StatusPinned
	}

	if holdNew {
		result.HeldAdditions = true
		slog.Warn("pins: added tools held pending approval",
			"server", serverName,
			"tools", result.NewTools)
	} else if len(result.NewTools) > 0 {
		// Auto-pin new tools (additions are not considered drift).
		slog.Info("pins: new tools detected, pinning",
			"server", serverName,
			"tools", result.NewTools)
		for _, t := range tools {
			if sp.Tools[t.Name] != nil {
				continue
			}
			rec, err := ps.newPinRecord(t, now)
			if err != nil {
				return nil, err
			}
			sp.Tools[t.Name] = rec
		}
		sp.ToolCount = len(sp.Tools)
	}

	if len(result.RemovedTools) > 0 {
		slog.Warn("pins: tools removed since pinning",
			"server", serverName,
			"removed", result.RemovedTools)
	}

	// Rewrite clean older pins under the current digest scheme. Drifted
	// pins keep their recorded scheme, fields, and findings so the diff
	// stays meaningful; they adopt the current scheme when approved.
	modified := make(map[string]bool, len(result.ModifiedTools))
	for _, d := range result.ModifiedTools {
		modified[d.Name] = true
	}
	upgraded := 0
	for _, t := range tools {
		pin := sp.Tools[t.Name]
		if pin == nil || modified[t.Name] {
			continue
		}
		if !IsCurrentScheme(pin.Hash) {
			h, err := hashTool(t)
			if err != nil {
				return nil, fmt.Errorf("pins: rehashing tool %q: %w", t.Name, err)
			}
			pin.Hash = h
			upgraded++
		}
		schemasUncaptured := pin.InputSchema == "" && pin.OutputSchema == ""
		metadataUncaptured := pin.metadataUncaptured()
		if !schemasUncaptured && !metadataUncaptured {
			continue
		}
		parts, err := canonicalParts(t)
		if err != nil {
			return nil, err
		}
		// Backfill canonical schemas onto clean pins recorded before schema
		// capture. A clean verify proves the live schemas match the pinned
		// definition. Canonical form is never empty ("{}" minimum), so empty
		// means unrecorded.
		if schemasUncaptured {
			pin.InputSchema = parts.Input
			pin.OutputSchema = parts.Output
		}
		// Fill title, annotations, execution, and _meta onto clean pins
		// recorded before h3. Older schemes do not cover these fields, so
		// this trusts the live values on first contact; rescanning keeps the
		// newly pinned text from escaping the poisoning heuristics, without
		// discarding stored findings the current scan settings would hide.
		if metadataUncaptured {
			pin.Title = t.Title
			pin.Annotations = parts.Annotations
			pin.Execution = parts.Execution
			pin.Meta = parts.Meta
			pin.Findings = ps.upgradeFindings(pin.Findings, t)
		}
	}
	if upgraded > 0 {
		slog.Info("pins: upgraded pin scheme", "server", serverName, "tools", upgraded)
	}

	sp.ServerHash = serverHashFromPins(sp.Tools)

	if err := ps.saveLocked(); err != nil {
		return nil, err
	}

	return result, nil
}

// buildVerifyResult computes the diff between current tools and stored pins.
// It does not mutate state. Caller must hold ps.mu (read or write lock).
func (ps *PinStore) buildVerifyResult(serverName string, sp *ServerPins, tools []mcp.Tool) (*VerifyResult, error) {
	result := &VerifyResult{ServerName: serverName, Status: VerifyStatusVerified}

	// Index current tools by name.
	current := make(map[string]mcp.Tool, len(tools))
	for _, t := range tools {
		current[t.Name] = t
	}

	// Check each pinned tool against the current tool list.
	for name, pin := range sp.Tools {
		t, present := current[name]
		if !present {
			result.RemovedTools = append(result.RemovedTools, name)
			continue
		}
		h, err := hashToolForPin(pin.Hash, t)
		if err != nil {
			return nil, fmt.Errorf("pins: hashing tool %q during verify: %w", name, err)
		}
		if h != pin.Hash {
			parts, err := canonicalParts(t)
			if err != nil {
				return nil, err
			}
			result.ModifiedTools = append(result.ModifiedTools, ToolDiff{
				Name:            name,
				OldHash:         pin.Hash,
				NewHash:         h,
				OldDescription:  pin.Description,
				NewDescription:  t.Description,
				OldInputSchema:  pin.InputSchema,
				NewInputSchema:  parts.Input,
				OldOutputSchema: pin.OutputSchema,
				NewOutputSchema: parts.Output,
				OldTitle:        pin.Title,
				NewTitle:        t.Title,
				OldAnnotations:  pin.Annotations,
				NewAnnotations:  parts.Annotations,
				OldExecution:    pin.Execution,
				NewExecution:    parts.Execution,
				OldMeta:         pin.Meta,
				NewMeta:         parts.Meta,
				ChangeKinds:     changeKinds(pin, t, parts),
				Findings:        ps.scanFindings(t),
			})
		}
	}

	// Detect tools present on server but not yet pinned.
	for name := range current {
		if sp.Tools[name] == nil {
			result.NewTools = append(result.NewTools, name)
		}
	}

	// Assign summary status (drift takes priority).
	switch {
	case len(result.ModifiedTools) > 0:
		result.Status = VerifyStatusDrift
	case len(result.NewTools) > 0:
		result.Status = VerifyStatusNewTools
	case len(result.RemovedTools) > 0:
		result.Status = VerifyStatusRemovedTools
	}

	sort.Strings(result.NewTools)
	sort.Strings(result.RemovedTools)
	sort.Slice(result.ModifiedTools, func(i, j int) bool {
		return result.ModifiedTools[i].Name < result.ModifiedTools[j].Name
	})

	// AddedTools carries the definition for every unpinned tool, including
	// the read-only Verify path the diff uses. Sorted by name to match NewTools.
	for _, name := range result.NewTools {
		t := current[name]
		h, err := hashTool(t)
		if err != nil {
			return nil, fmt.Errorf("pins: hashing new tool %q: %w", name, err)
		}
		parts, err := canonicalParts(t)
		if err != nil {
			return nil, err
		}
		result.AddedTools = append(result.AddedTools, AddedTool{
			Name:         name,
			Hash:         h,
			Title:        t.Title,
			Description:  t.Description,
			InputSchema:  parts.Input,
			OutputSchema: parts.Output,
			Annotations:  parts.Annotations,
			Execution:    parts.Execution,
			Meta:         parts.Meta,
			Findings:     ps.scanFindings(t),
		})
	}

	return result, nil
}

// saveLocked writes the pin file atomically. Creates the directory on first write.
// Caller must hold ps.mu.Lock().
func (ps *PinStore) saveLocked() error {
	if err := ps.ensurePath(); err != nil {
		return err
	}
	// The directory derives from ps.path, not state.PinsDir(): a store
	// built via NewWithPath must never create the real pins directory.
	if err := os.MkdirAll(filepath.Dir(ps.path), 0755); err != nil {
		return fmt.Errorf("pins: creating pins directory: %w", err)
	}

	// Any file this binary writes is current-version: both digest schemes
	// remain readable, so loaded legacy files are upgraded on first save.
	ps.data.Version = fileVersion

	data, err := json.MarshalIndent(ps.data, "", "  ")
	if err != nil {
		return fmt.Errorf("pins: marshaling pin file: %w", err)
	}

	return atomicWrite(ps.path, data, filePerm)
}

// atomicWrite writes data to path via a temp file and rename for crash safety.
func atomicWrite(path string, data []byte, perm os.FileMode) error {
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, data, perm); err != nil {
		return fmt.Errorf("pins: writing temp file: %w", err)
	}
	if err := os.Rename(tmp, path); err != nil {
		if removeErr := os.Remove(tmp); removeErr != nil {
			slog.Warn("pins: failed to remove temp file after rename error", "path", tmp, "error", removeErr)
		}
		return fmt.Errorf("pins: renaming temp file: %w", err)
	}
	return nil
}

// emptyPinFile returns a fresh PinFile for this stack.
func (ps *PinStore) emptyPinFile() *PinFile {
	return &PinFile{
		Version:   fileVersion,
		Stack:     ps.stackName,
		CreatedAt: time.Now().UTC(),
		Servers:   make(map[string]*ServerPins),
	}
}

// --- hash functions ---

// newPinRecord builds a pin record for a live tool under the current scheme,
// with every hashed field recorded and the tool scanned. Caller must hold
// ps.mu.
func (ps *PinStore) newPinRecord(t mcp.Tool, now time.Time) (*PinRecord, error) {
	h, err := hashTool(t)
	if err != nil {
		return nil, fmt.Errorf("pins: hashing tool %q: %w", t.Name, err)
	}
	parts, err := canonicalParts(t)
	if err != nil {
		return nil, err
	}
	return &PinRecord{
		Hash:         h,
		Name:         t.Name,
		Title:        t.Title,
		Description:  t.Description,
		PinnedAt:     now,
		Findings:     ps.scanFindings(t),
		InputSchema:  parts.Input,
		OutputSchema: parts.Output,
		Annotations:  parts.Annotations,
		Execution:    parts.Execution,
		Meta:         parts.Meta,
	}, nil
}

// hashTool computes a tool's digest under the current (h3) scheme: sha256 of
// the json.Marshal encoding of an eight-string array (name, title,
// description, then the canonical input schema, output schema, annotations,
// execution, and pinned _meta subset). The array form and default
// json.Marshal escaping are part of the scheme; golden vectors freeze them.
func hashTool(t mcp.Tool) (string, error) {
	parts, err := canonicalParts(t)
	if err != nil {
		return "", err
	}
	b, err := json.Marshal([]string{
		t.Name,
		t.Title,
		t.Description,
		parts.Input,
		parts.Output,
		parts.Annotations,
		parts.Execution,
		parts.Meta,
	})
	if err != nil {
		return "", fmt.Errorf("pins: encoding hash input for %q: %w", t.Name, err)
	}
	sum := sha256.Sum256(b)
	return schemeV3Prefix + hex.EncodeToString(sum[:]), nil
}

// hashToolV2 computes the h2 digest: name, description, inputSchema, and
// outputSchema. Kept bit-identical so h2 pins keep verifying.
func hashToolV2(t mcp.Tool) (string, error) {
	input, err := canonicalSchema(t.InputSchema)
	if err != nil {
		return "", fmt.Errorf("pins: canonicalizing inputSchema for %q: %w", t.Name, err)
	}
	output, err := canonicalSchema(t.OutputSchema)
	if err != nil {
		return "", fmt.Errorf("pins: canonicalizing outputSchema for %q: %w", t.Name, err)
	}
	sum := sha256.Sum256([]byte(t.Name + "\n" + t.Description + "\n" + input + "\n" + output))
	return schemeV2Prefix + hex.EncodeToString(sum[:]), nil
}

// hashToolLegacy computes the pre-outputSchema digest (unprefixed scheme),
// kept so pins recorded before outputSchema fingerprinting keep verifying.
func hashToolLegacy(t mcp.Tool) (string, error) {
	canonical, err := canonicalSchema(t.InputSchema)
	if err != nil {
		return "", fmt.Errorf("pins: canonicalizing schema for %q: %w", t.Name, err)
	}
	sum := sha256.Sum256([]byte(t.Name + "\n" + t.Description + "\n" + canonical))
	return hex.EncodeToString(sum[:]), nil
}

// hashToolForPin recomputes a tool's digest under the scheme recorded in
// pinnedHash, so a scheme change never presents as drift.
func hashToolForPin(pinnedHash string, t mcp.Tool) (string, error) {
	switch {
	case strings.HasPrefix(pinnedHash, schemeV3Prefix):
		return hashTool(t)
	case strings.HasPrefix(pinnedHash, schemeV2Prefix):
		return hashToolV2(t)
	default:
		return hashToolLegacy(t)
	}
}

// toolParts holds the canonical serializations of every structured part of a
// tool that the h3 scheme hashes. Hashing, pin records, diffs, and added-tool
// entries all read these values, so they cannot disagree.
type toolParts struct {
	Input       string
	Output      string
	Annotations string
	Execution   string
	Meta        string
}

// canonicalParts canonicalizes a tool's schemas, annotations, execution, and
// pinned _meta subset. None of the results is ever empty.
func canonicalParts(t mcp.Tool) (toolParts, error) {
	var p toolParts
	var err error
	if p.Input, err = canonicalSchema(t.InputSchema); err != nil {
		return toolParts{}, fmt.Errorf("pins: canonicalizing inputSchema for %q: %w", t.Name, err)
	}
	if p.Output, err = canonicalSchema(t.OutputSchema); err != nil {
		return toolParts{}, fmt.Errorf("pins: canonicalizing outputSchema for %q: %w", t.Name, err)
	}
	if p.Annotations, err = canonicalAnnotations(t.Annotations); err != nil {
		return toolParts{}, fmt.Errorf("pins: canonicalizing annotations for %q: %w", t.Name, err)
	}
	if p.Execution, err = canonicalSchema(t.Execution); err != nil {
		return toolParts{}, fmt.Errorf("pins: canonicalizing execution for %q: %w", t.Name, err)
	}
	if p.Meta, err = canonicalMeta(t.Meta); err != nil {
		return toolParts{}, fmt.Errorf("pins: canonicalizing _meta for %q: %w", t.Name, err)
	}
	return p, nil
}

// canonicalAnnotations serializes the downstream annotations object: unknown
// keys (top-level null values dropped), title when non-empty, and each hint
// that is declared. An absent hint and a declared one differ, whatever the
// declared value. Nil and empty annotations both yield "{}".
func canonicalAnnotations(a *mcp.ToolAnnotations) (string, error) {
	if a == nil {
		return "{}", nil
	}
	m := make(map[string]any, len(a.Extra)+5)
	for k, raw := range a.Extra {
		var v any
		if err := json.Unmarshal(raw, &v); err != nil {
			return "", fmt.Errorf("parsing annotation %q: %w", k, err)
		}
		if v == nil {
			continue
		}
		m[k] = v
	}
	if a.Title != "" {
		m["title"] = a.Title
	}
	for _, h := range []struct {
		key string
		val *bool
	}{
		{"readOnlyHint", a.ReadOnlyHint},
		{"destructiveHint", a.DestructiveHint},
		{"idempotentHint", a.IdempotentHint},
		{"openWorldHint", a.OpenWorldHint},
	} {
		if h.val != nil {
			m[h.key] = *h.val
		}
	}
	return marshalCanonical(m)
}

// pinnedMetaKeys is the _meta subset the h3 scheme hashes: the MCP Apps keys
// a host acts on (the UI resource to render and whether the model sees the
// tool), plus the flat legacy form of the resource URI. It is part of the h3
// scheme; changing it requires a new scheme. Every other _meta key, including
// vendor keys, is not pinned.
var pinnedMetaKeys = [][]string{
	{"ui", "resourceUri"},
	{"ui", "visibility"},
	{"ui/resourceUri"},
}

// canonicalMeta extracts the pinnedMetaKeys subset of _meta. Absent, null,
// and non-object _meta yield "{}", as does a non-object ui. Values are kept as
// declared; an all-string ui.visibility array is sorted and deduplicated.
func canonicalMeta(raw json.RawMessage) (string, error) {
	if len(raw) == 0 {
		return "{}", nil
	}
	var v any
	if err := json.Unmarshal(raw, &v); err != nil {
		return "", fmt.Errorf("parsing _meta: %w", err)
	}
	meta, ok := v.(map[string]any)
	if !ok {
		return "{}", nil
	}
	out := make(map[string]any)
	for _, path := range pinnedMetaKeys {
		parent := meta
		for _, k := range path[:len(path)-1] {
			child, ok := parent[k].(map[string]any)
			if !ok {
				parent = nil
				break
			}
			parent = child
		}
		if parent == nil {
			continue
		}
		leaf := path[len(path)-1]
		val, ok := parent[leaf]
		if !ok || val == nil {
			continue
		}
		if len(path) == 2 && path[0] == "ui" && leaf == "visibility" {
			val = normalizeVisibility(val)
		}
		dst := out
		for _, k := range path[:len(path)-1] {
			child, ok := dst[k].(map[string]any)
			if !ok {
				child = make(map[string]any)
				dst[k] = child
			}
			dst = child
		}
		dst[leaf] = val
	}
	return marshalCanonical(out)
}

// normalizeVisibility sorts and deduplicates (exact match) an array whose
// elements are all strings. Any other value is returned unchanged.
func normalizeVisibility(v any) any {
	arr, ok := v.([]any)
	if !ok {
		return v
	}
	strs := make([]string, 0, len(arr))
	for _, e := range arr {
		s, ok := e.(string)
		if !ok {
			return v
		}
		strs = append(strs, s)
	}
	sort.Strings(strs)
	out := make([]any, 0, len(strs))
	for i, s := range strs {
		if i > 0 && s == strs[i-1] {
			continue
		}
		out = append(out, s)
	}
	return out
}

// marshalCanonical serializes a canonical object; an empty object is "{}".
func marshalCanonical(m map[string]any) (string, error) {
	if len(m) == 0 {
		return "{}", nil
	}
	out, err := json.Marshal(sortKeys(m))
	if err != nil {
		return "", fmt.Errorf("marshaling canonical form: %w", err)
	}
	return string(out), nil
}

// metadataUncaptured reports whether the record predates capture of
// annotations, execution, and _meta. Their canonical forms are never empty,
// so all three empty means unrecorded. Title can legitimately be empty and is
// not part of the test.
func (r *PinRecord) metadataUncaptured() bool {
	return r.Annotations == "" && r.Execution == "" && r.Meta == ""
}

// changeKinds names the parts of a tool definition that moved between the pin
// record and the live values. For pins recorded before schema capture the old
// schemas are unrecoverable, so any hash move may include a schema change we
// cannot show: schema_uncaptured is always reported for such pins, alongside
// description when the prose also moved, so the reviewer is never told "only
// the description changed" on evidence that cannot support it. The same rule
// applies to title, annotations, execution, and _meta through
// metadata_uncaptured.
func changeKinds(pin *PinRecord, t mcp.Tool, parts toolParts) []string {
	var kinds []string
	if pin.Description != t.Description {
		kinds = append(kinds, ChangeKindDescription)
	}
	if pin.InputSchema == "" && pin.OutputSchema == "" {
		kinds = append(kinds, ChangeKindSchemaUncaptured)
	} else {
		if pin.InputSchema != parts.Input {
			kinds = append(kinds, ChangeKindInputSchema)
		}
		if pin.OutputSchema != parts.Output {
			kinds = append(kinds, ChangeKindOutputSchema)
		}
	}
	if pin.metadataUncaptured() {
		return append(kinds, ChangeKindMetadataUncaptured)
	}
	if pin.Title != t.Title {
		kinds = append(kinds, ChangeKindTitle)
	}
	if pin.Annotations != parts.Annotations {
		kinds = append(kinds, ChangeKindAnnotations)
	}
	if pin.Execution != parts.Execution {
		kinds = append(kinds, ChangeKindExecution)
	}
	if pin.Meta != parts.Meta {
		kinds = append(kinds, ChangeKindMeta)
	}
	return kinds
}

// canonicalSchema produces a deterministic JSON string from a json.RawMessage
// by unmarshaling, recursively sorting all object keys, and re-marshaling.
// Go's encoding/json guarantees alphabetical key ordering when marshaling map[string]any.
// Empty, null, and {} inputs all normalize to "{}" to prevent false drifts between
// servers that omit inputSchema vs. those that send an empty object.
func canonicalSchema(raw json.RawMessage) (string, error) {
	if len(raw) == 0 {
		return "{}", nil
	}
	var v any
	if err := json.Unmarshal(raw, &v); err != nil {
		return "", fmt.Errorf("pins: parsing JSON: %w", err)
	}
	// Normalize null and empty object to "{}" for consistency.
	if v == nil {
		return "{}", nil
	}
	if m, ok := v.(map[string]any); ok && len(m) == 0 {
		return "{}", nil
	}
	out, err := json.Marshal(sortKeys(v))
	if err != nil {
		return "", fmt.Errorf("pins: marshaling canonical schema: %w", err)
	}
	return string(out), nil
}

// sortKeys recursively rebuilds any map[string]any with recursively sorted values.
// encoding/json marshals map[string]any with alphabetically sorted keys, so this
// ensures nested maps also have their values recursively normalized.
func sortKeys(v any) any {
	switch val := v.(type) {
	case map[string]any:
		out := make(map[string]any, len(val))
		for k, v2 := range val {
			out[k] = sortKeys(v2)
		}
		return out
	case []any:
		for i, item := range val {
			val[i] = sortKeys(item)
		}
		return val
	default:
		return v
	}
}

// hashStrings computes a SHA256 over the concatenation of a sorted slice of hex digests.
func hashStrings(hashes []string) string {
	var b strings.Builder
	for _, h := range hashes {
		b.WriteString(h)
	}
	sum := sha256.Sum256([]byte(b.String()))
	return hex.EncodeToString(sum[:])
}

// serverHashFromPins recomputes the server hash from stored pin records (sorted by name).
func serverHashFromPins(pins map[string]*PinRecord) string {
	names := make([]string, 0, len(pins))
	for n := range pins {
		names = append(names, n)
	}
	sort.Strings(names)

	hashes := make([]string, 0, len(names))
	for _, n := range names {
		hashes = append(hashes, pins[n].Hash)
	}
	return hashStrings(hashes)
}

// sortedTools returns a copy of tools sorted by name for deterministic hashing order.
func sortedTools(tools []mcp.Tool) []mcp.Tool {
	out := make([]mcp.Tool, len(tools))
	copy(out, tools)
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}
