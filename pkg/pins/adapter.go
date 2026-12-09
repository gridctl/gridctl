package pins

import "github.com/gridctl/gridctl/pkg/mcp"

// GatewayAdapter wraps PinStore to implement mcp.SchemaVerifier.
// It bridges the pins package to the gateway without creating an import cycle:
// pkg/pins already imports pkg/mcp for the Tool type, so pkg/mcp cannot import
// pkg/pins in return. The gateway holds a mcp.SchemaVerifier interface, and
// callers wire it with a GatewayAdapter at startup.
type GatewayAdapter struct {
	store *PinStore
}

// NewGatewayAdapter creates a GatewayAdapter backed by the given PinStore.
func NewGatewayAdapter(ps *PinStore) *GatewayAdapter {
	return &GatewayAdapter{store: ps}
}

// ResetServerPins implements mcp.PinResetter.
// It deletes the pin record for serverName so the next VerifyOrPin re-pins from scratch.
func (a *GatewayAdapter) ResetServerPins(serverName string) error {
	return a.store.Reset(serverName)
}

// VerifyOrPin implements mcp.SchemaVerifier.
// It delegates to PinStore.VerifyOrPinWith. Added is populated only when the
// store left additions unpinned.
func (a *GatewayAdapter) VerifyOrPin(serverName string, tools []mcp.Tool, holdAdditions bool) (mcp.SchemaVerification, error) {
	result, err := a.store.VerifyOrPinWith(serverName, tools, VerifyOptions{HoldAdditions: holdAdditions})
	if err != nil {
		return mcp.SchemaVerification{}, err
	}
	var drifts []mcp.SchemaDrift
	if len(result.ModifiedTools) > 0 {
		drifts = make([]mcp.SchemaDrift, len(result.ModifiedTools))
		for i, d := range result.ModifiedTools {
			drifts[i] = mcp.SchemaDrift{
				Name:            d.Name,
				OldHash:         d.OldHash,
				NewHash:         d.NewHash,
				OldDescription:  d.OldDescription,
				NewDescription:  d.NewDescription,
				OldInputSchema:  d.OldInputSchema,
				NewInputSchema:  d.NewInputSchema,
				OldOutputSchema: d.OldOutputSchema,
				NewOutputSchema: d.NewOutputSchema,
				OldTitle:        d.OldTitle,
				NewTitle:        d.NewTitle,
				OldAnnotations:  d.OldAnnotations,
				NewAnnotations:  d.NewAnnotations,
				OldExecution:    d.OldExecution,
				NewExecution:    d.NewExecution,
				OldMeta:         d.OldMeta,
				NewMeta:         d.NewMeta,
				ChangeKinds:     append([]string(nil), d.ChangeKinds...),
				Findings:        toMCPFindings(d.Findings),
			}
		}
	}
	var added []mcp.SchemaAddition
	if result.HeldAdditions {
		added = make([]mcp.SchemaAddition, len(result.AddedTools))
		for i, t := range result.AddedTools {
			added[i] = mcp.SchemaAddition{
				Name:         t.Name,
				Title:        t.Title,
				Description:  t.Description,
				InputSchema:  t.InputSchema,
				OutputSchema: t.OutputSchema,
				Annotations:  t.Annotations,
				Execution:    t.Execution,
				Meta:         t.Meta,
				Findings:     toMCPFindings(t.Findings),
			}
		}
	}
	return mcp.SchemaVerification{Drifts: drifts, Added: added}, nil
}

// toMCPFindings converts pins findings to the mcp-side mirror type carried on
// SchemaDrift.
func toMCPFindings(findings []Finding) []mcp.ToolFinding {
	if len(findings) == 0 {
		return nil
	}
	out := make([]mcp.ToolFinding, len(findings))
	for i, f := range findings {
		out[i] = mcp.ToolFinding{
			Code:       f.Code,
			Severity:   f.Severity,
			Confidence: f.Confidence,
			Field:      f.Field,
			Snippet:    f.Snippet,
			Message:    f.Message,
			Decoded:    f.Decoded,
		}
	}
	return out
}
