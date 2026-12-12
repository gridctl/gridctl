package mcp

import (
	"context"
	"errors"
	"sync"
)

// admitSpawn keeps re-verification from releasing a new hold against the
// previous cache between verification and publication.
func (g *Gateway) admitSpawn(ctx context.Context, set *ReplicaSet, client AgentClient) (int, error) {
	name := set.Name()
	if !g.pinningEnabledForServer(name) {
		return set.AddReplica(client), nil
	}
	// Match replica recovery: a spawn finishing after unregister must
	// not pin or hold a replacement registration under the same name.
	g.pendingMu.Lock()
	if g.router.GetReplicaSet(name) != set {
		g.pendingMu.Unlock()
		return -1, nil
	}
	unlock := g.lockPinVerification(name)
	first := set.Size() == 0
	result, block, err := g.verifyToolPins(name, client.Tools())
	if err != nil {
		g.logger.WarnContext(ctx, "pins: verification failed", "server", name, "error", err)
	} else if !first && pinResultHolds(block, result) {
		// An extra replica cannot be reviewed through the listed surface.
		unlock()
		g.pendingMu.Unlock()
		err := errors.New("replica rejected because its definitions differ from the approved pins")
		g.logger.WarnContext(ctx, err.Error(), "server", name, "modified", len(result.Drifts), "added", len(result.Added))
		return -1, err
	} else if !first || !pinResultClean(result) {
		g.handlePinDrift(name, result.Drifts, result.Added, block, false)
	}
	id := set.AddReplica(client)
	released := false
	if id >= 0 && err == nil && first && pinResultClean(result) {
		released = g.handlePinDrift(name, nil, nil, block, true)
	}
	unlock()
	g.pendingMu.Unlock()
	g.startListenAfterPinRelease(name, released)
	return id, nil
}

// verifyClientPins runs tool-pin verification for a registered client. A
// verifier error is logged and swallowed so registration continues. released
// is false in that case, and the hold is left as it was.
func (g *Gateway) verifyClientPins(ctx context.Context, name string, client AgentClient) (bool, error) {
	released, err := g.applyClientPinVerification(ctx, name, client)
	if err != nil {
		g.logger.Warn("pins: verification failed", "server", name, "error", err)
		return false, nil
	}
	return released, nil
}

// applyClientPinVerification runs the same checks as verifyClientPins and
// returns the verifier error instead of logging it. released is true when a
// hold was actually cleared. On error the hold is left as it was. The cache
// is read under the server's verification lock so it cannot observe a staged
// list between its hold and its commit.
func (g *Gateway) applyClientPinVerification(ctx context.Context, name string, client AgentClient) (released bool, err error) {
	if !g.pinningEnabledForServer(name) {
		return false, nil
	}
	unlock := g.lockPinVerification(name)
	defer unlock()
	return g.finishPinVerification(name, client.Tools())
}

// lockPinVerification serializes one server's tools read, verification, hold
// decision, and staged commit across every verification path. Lock order:
// take pendingMu, when needed, before this lock, and g.mu and blockedMu only
// after it. Do not start a listen loop while holding it.
func (g *Gateway) lockPinVerification(name string) func() {
	v, _ := g.pinVerifyLocks.LoadOrStore(name, &sync.Mutex{})
	mu := v.(*sync.Mutex)
	mu.Lock()
	return mu.Unlock
}

// finishPinVerification runs the verifier on tools and applies the hold
// decision. Non-staged callers use this order: verify, then handlePinDrift.
// The staged refresh path splits the two because a release notifies clients
// immediately and must not run before the verified list is in the cache.
func (g *Gateway) finishPinVerification(name string, tools []Tool) (bool, error) {
	result, block, err := g.verifyToolPins(name, tools)
	if err != nil {
		return false, err
	}
	clean := pinResultClean(result)
	return g.handlePinDrift(name, result.Drifts, result.Added, block, clean), nil
}

// verifyToolPins reads the drift action once and asks the store to hold
// additions when that action is block. schemaVerifier is read without g.mu,
// matching the other verification paths.
func (g *Gateway) verifyToolPins(name string, tools []Tool) (SchemaVerification, bool, error) {
	block := g.pinActionBlock()
	result, err := g.schemaVerifier.VerifyOrPin(name, tools, block)
	if err != nil {
		return SchemaVerification{}, block, err
	}
	return result, block, nil
}

func (g *Gateway) pinActionBlock() bool {
	g.mu.RLock()
	defer g.mu.RUnlock()
	return g.pinAction == "block"
}

func pinResultClean(result SchemaVerification) bool {
	return len(result.Drifts) == 0 && len(result.Added) == 0
}

// pinResultHolds reports whether this verification should set the hold.
// Warn mode never holds. Removals alone do not hold.
func pinResultHolds(block bool, result SchemaVerification) bool {
	return block && !pinResultClean(result)
}
