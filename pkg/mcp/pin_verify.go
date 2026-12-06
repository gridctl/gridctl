package mcp

import "context"

// verifyClientPins runs tool-pin verification for a registered client. A
// verifier error is logged and swallowed so registration continues. The hold
// is left as it was.
func (g *Gateway) verifyClientPins(ctx context.Context, name string, client AgentClient) error {
	if _, err := g.applyClientPinVerification(ctx, name, client); err != nil {
		g.logger.Warn("pins: verification failed", "server", name, "error", err)
	}
	return nil
}

// applyClientPinVerification runs the same checks as verifyClientPins and
// returns the verifier error instead of logging it. released is true when a
// hold was actually cleared. On error the hold is left as it was.
func (g *Gateway) applyClientPinVerification(ctx context.Context, name string, client AgentClient) (released bool, err error) {
	if !g.pinningEnabledForServer(name) {
		return false, nil
	}
	drifts, err := g.schemaVerifier.VerifyOrPin(name, client.Tools())
	if err != nil {
		return false, err
	}
	return g.handlePinDrift(name, drifts, len(drifts) == 0), nil
}
