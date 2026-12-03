package main

import (
	"context"
	"fmt"
	"strings"

	"github.com/gridctl/gridctl/pkg/state"
)

// doctorNotCarried is one server's not-carried list in `gridctl doctor --json`.
// Items is the daemon's notCarried array, in the order the API returned it.
type doctorNotCarried struct {
	Stack  string             `json:"stack"`
	Server string             `json:"server"`
	Items  []mcpNotCarriedAPI `json:"items"`
}

// checkNotCarried appends one info row per server that has at least one
// not-carried entry. It appends nothing when no stack is running, the
// daemon is unreachable, the daemon omits notCarried (an older daemon),
// or no server has entries. A cancelled context appends one info row.
// The check does not change ok, the counters, or the exit code: the row
// status is info.
func checkNotCarried(ctx context.Context, checks *[]doctorCheck) []doctorNotCarried {
	if err := ctx.Err(); err != nil {
		*checks = append(*checks, doctorCheck{ID: "mcp.not_carried", Status: doctorStatusInfo, Message: "skipped (cancelled)"})
		return nil
	}
	states, err := state.List()
	if err != nil {
		return nil
	}
	var rows []doctorNotCarried
	for _, s := range states {
		if !state.IsRunning(&s) {
			continue
		}
		servers := queryMCPServers(s.Port)
		for _, srv := range servers {
			if len(srv.NotCarried) == 0 {
				continue
			}
			labels := make([]string, len(srv.NotCarried))
			for i, item := range srv.NotCarried {
				labels[i] = item.Label
			}
			*checks = append(*checks, doctorCheck{
				ID:      "mcp.not_carried",
				Status:  doctorStatusInfo,
				Message: fmt.Sprintf("%s/%s: %s", s.StackName, srv.Name, strings.Join(labels, ", ")),
			})
			rows = append(rows, doctorNotCarried{
				Stack:  s.StackName,
				Server: srv.Name,
				Items:  srv.NotCarried,
			})
		}
	}
	return rows
}
