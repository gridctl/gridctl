package packops

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/gridctl/gridctl/pkg/pack"
	"github.com/gridctl/gridctl/pkg/skills"
	"github.com/gridctl/gridctl/pkg/state"
)

// Pack records with a fragment: entry were imported by a gridctl that
// composed one pack's servers onto another pack's stack. That support was
// removed (pack.ErrBoostersRemoved). The records stay readable so they can
// be reported and removed; nothing here composes, reloads, or launches.

// composedDirName is the directory under a base pack's checkout root that
// held the composed stack file.
const composedDirName = "composed"

// attachedBoosters returns imported records whose fragment extends base,
// sorted by pack name.
func attachedBoosters(lf *skills.LockFile, base string) []packSource {
	if lf == nil || base == "" {
		return nil
	}
	var out []packSource
	for _, ps := range packSources(lf) {
		if ps.Pack.Fragment != nil && ps.Pack.Fragment.Base == base {
			out = append(out, ps)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Pack.Name < out[j].Pack.Name })
	return out
}

func stackRowName(st *skills.LockedStack) string {
	if st == nil {
		return "stack"
	}
	if st.Name != "" {
		return st.Name
	}
	return st.Path
}

func boosterNames(boosters []packSource) []string {
	names := make([]string, len(boosters))
	for i, b := range boosters {
		names[i] = b.Pack.Name
	}
	return names
}

// leftoverRemediation lists the remove command for each attached record,
// then the apply that returns the base daemon to its pinned stack.
func leftoverRemediation(base string, boosters []packSource) string {
	lines := make([]string, 0, len(boosters)+1)
	for _, name := range boosterNames(boosters) {
		lines = append(lines, "gridctl pack remove "+name)
	}
	lines = append(lines, "gridctl pack apply "+base)
	return strings.Join(lines, "\n")
}

// leftoverApplyError refuses apply of a record that extends another pack.
func leftoverApplyError(name string, frag *skills.LockedFragment) error {
	return &packError{
		reason: pack.ErrBoostersRemoved,
		msg: fmt.Sprintf("pack '%s' extends '%s': %s; run 'gridctl pack remove %s' and move the fragment's servers into a stack file",
			name, frag.Base, pack.ErrBoostersRemoved.Error(), name),
	}
}

// applyPackStack is the apply stack step for a pack that carries a stack.
// With records still extending it, the step is an error row and the
// launcher is not called.
func (m *Managers) applyPackStack(ctx context.Context, name string, ps packSource, lf *skills.LockFile, opts ApplyOptions) (Row, stackOutcome) {
	boosters := attachedBoosters(lf, name)
	if len(boosters) == 0 {
		return m.applyStack(ctx, name, ps.Source.Repo, ps.Pack, opts)
	}
	return Row{
		Kind: "stack", Name: stackRowName(ps.Pack.Stack), Action: "error",
		Detail: fmt.Sprintf("%s; still extended by %s",
			pack.ErrBoostersRemoved.Error(), strings.Join(boosterNames(boosters), ", ")),
		Remediation: leftoverRemediation(name, boosters),
	}, stackOutcome{action: "error", checkout: ps.Pack.Stack.CheckoutDir}
}

// removeLeftoverBooster is the remove stack step for a record that extends
// another pack. It deletes the record's checkout and, when nothing else
// needs it, the base's composed directory. It never stops, replaces, or
// reloads a daemon and never blocks the cascade.
func (m *Managers) removeLeftoverBooster(name string, locked *skills.LockedPack, lf *skills.LockFile, dryRun bool) (Row, error) {
	rowName := locked.Fragment.Path
	if dryRun {
		return Row{Kind: "stack", Name: rowName, Action: "would-remove", Detail: "would remove the checkout"}, nil
	}
	home, err := m.homeDir()
	if err != nil {
		return Row{}, err
	}
	baseName := locked.Fragment.Base
	composedDir := filepath.Join(PackCheckoutRoot(home, baseName), composedDirName)
	var others []packSource
	for _, b := range attachedBoosters(lf, baseName) {
		if b.Pack.Name != name {
			others = append(others, b)
		}
	}
	baseComposed := false
	if base, ferr := findPack(lf, baseName); ferr == nil && base.Pack.Stack != nil {
		run, rerr := classifyRunningStack(home, baseName, base.Pack.Stack.Name, pinnedStackPath(base.Pack.Stack))
		baseComposed = rerr == nil && run.running && pathWithin(composedDir, run.stackFile)
	}
	if rmErr := os.RemoveAll(PackCheckoutRoot(home, name)); rmErr != nil {
		return Row{Kind: "stack", Name: rowName, Action: "error", Detail: rmErr.Error()}, nil
	}
	if len(others) == 0 {
		if states, serr := state.List(); serr == nil && !checkoutReferenced(states, composedDir) {
			_ = os.RemoveAll(composedDir)
		}
	}
	row := Row{Kind: "stack", Name: rowName, Action: "removed", Detail: "removed the checkout"}
	if baseComposed {
		row.Detail = fmt.Sprintf("removed the checkout; '%s' is still running a composed stack that includes this pack's servers", baseName)
		row.Remediation = leftoverRemediation(baseName, others)
	}
	return row, nil
}

// leftoverStackRow is the status stack row for a record that extends
// another pack. It inspects no daemon.
func leftoverStackRow(name string, frag *skills.LockedFragment) Row {
	return Row{
		Kind: "stack", Name: frag.Path, State: "stale",
		Detail:      pack.ErrBoostersRemoved.Error(),
		Remediation: "gridctl pack remove " + name,
	}
}

// leftoverFragmentRows are the base's status rows, one per attached record.
func leftoverFragmentRows(boosters []packSource) []Row {
	rows := make([]Row, 0, len(boosters))
	for _, b := range boosters {
		rows = append(rows, Row{
			Kind: "fragment", Name: b.Pack.Name, State: "stale",
			Detail:      fmt.Sprintf("%s (%s); %s", b.Pack.Fragment.Path, skills.ShortSHA(b.Source.CommitSHA), pack.ErrBoostersRemoved.Error()),
			Remediation: "gridctl pack remove " + b.Pack.Name,
		})
	}
	return rows
}
