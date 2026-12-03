package main

import (
	"context"
	"sort"

	"github.com/gridctl/gridctl/pkg/config"
	"github.com/gridctl/gridctl/pkg/state"
)

// runtimeNeedProbe is what a reached GET /api/status reported for one daemon.
// Type flags are not read. A zero value means the probe was not reached
// (stopped daemon, auth rejection, or timeout), so the override selection
// is not knowable from the daemon.
type runtimeNeedProbe struct {
	Reached    bool
	Override   string
	MCPServers int
	Resources  int
}

// runtimeOverrideSelection returns the override selection for a reached
// probe. known is false when the probe was not reached: the caller must
// compare a discovered sibling with an explicit suppress, because the
// daemon may have been started with --no-override.
//
// An explicit path is Required. A missing file is then an error, and the
// stack is unknown, rather than a silent skip of the file the daemon says
// it merged.
func runtimeOverrideSelection(probe runtimeNeedProbe) (config.OverrideSelection, bool) {
	if !probe.Reached {
		return config.OverrideSelection{}, false
	}
	if probe.Override != "" {
		return config.OverrideSelection{Path: probe.Override, Required: true}, true
	}
	return config.OverrideSelection{Suppress: true}, true
}

// classifyRuntimeNeed returns sorted names of stacks that need a container
// runtime and stacks that could not be classified. Unknown is reported like
// needed: a read error never suppresses the warning.
func classifyRuntimeNeed(ctx context.Context, states []state.DaemonState, probes map[string]runtimeNeedProbe) (needed, unknown []string) {
	for _, st := range states {
		probe := probes[st.StackName]
		if st.StackFile == "" {
			if stacklessRuntimeUnknown(st, probe) {
				unknown = append(unknown, st.StackName)
			}
			continue
		}
		need, known := declaredRuntimeNeed(ctx, st.StackFile, probe)
		switch {
		case !known:
			unknown = append(unknown, st.StackName)
		case need:
			needed = append(needed, st.StackName)
		}
	}
	sort.Strings(needed)
	sort.Strings(unknown)
	return needed, unknown
}

// stacklessRuntimeUnknown reports that a stackless daemon cannot be shown
// to be container-free. Not needed only when it is running, /api/status
// was reached, and that response listed no servers and no resources.
func stacklessRuntimeUnknown(st state.DaemonState, probe runtimeNeedProbe) bool {
	if !state.IsRunning(&st) || !probe.Reached {
		return true
	}
	return probe.MCPServers != 0 || probe.Resources != 0
}

// declaredRuntimeNeed classifies one stack file. A reached probe uses the
// daemon's override selection. An unreached daemon is read twice, once
// discovering a sibling override and once suppressing it. Agreement is the
// answer. Disagreement or any error is unknown. When no sibling exists the
// two reads are identical, so the second is skipped.
func declaredRuntimeNeed(ctx context.Context, path string, probe runtimeNeedProbe) (bool, bool) {
	if sel, reached := runtimeOverrideSelection(probe); reached {
		need, err := config.DeclaredRuntimeNeed(ctx, path, sel)
		return need, err == nil
	}
	withSibling, err := config.DeclaredRuntimeNeed(ctx, path, config.OverrideSelection{})
	if err != nil {
		return false, false
	}
	_, found, discErr := config.DiscoverOverride(path, config.OverrideSelection{})
	if discErr != nil {
		return false, false
	}
	if !found {
		return withSibling, true
	}
	suppressed, err := config.DeclaredRuntimeNeed(ctx, path, config.OverrideSelection{Suppress: true})
	if err != nil || suppressed != withSibling {
		return false, false
	}
	return withSibling, true
}

// classifyRecordedRuntimeNeed lists state files and classifies them the way
// status does, probing each running daemon once. A list or cancel error is
// returned so the caller can fail closed.
func classifyRecordedRuntimeNeed(ctx context.Context) (needed, unknown []string, err error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if err := ctx.Err(); err != nil {
		return nil, nil, err
	}
	states, err := state.List()
	if err != nil {
		return nil, nil, err
	}
	probes := make(map[string]runtimeNeedProbe, len(states))
	for _, st := range states {
		if !state.IsRunning(&st) {
			continue
		}
		if err := ctx.Err(); err != nil {
			return nil, nil, err
		}
		gs := queryGatewayStatus(st.Port)
		probes[st.StackName] = runtimeNeedProbe{
			Reached:    gs.Reached,
			Override:   gs.Override,
			MCPServers: gs.MCPServers,
			Resources:  gs.Resources,
		}
	}
	needed, unknown = classifyRuntimeNeed(ctx, states, probes)
	return needed, unknown, nil
}
