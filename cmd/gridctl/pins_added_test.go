package main

import (
	"bytes"
	"strings"
	"testing"

	"github.com/gridctl/gridctl/pkg/pins"
)

func TestRenderPinsDiffText_AddedTools(t *testing.T) {
	doc := pinsDiffDoc{
		Servers: []pinsDiffServer{{
			Name:           "echo",
			Status:         pins.StatusDrift,
			LiveServerHash: "h2:abc123",
			NewTools:       []string{"added"},
			AddedTools: []pinsAddedTool{{
				Name:         "added",
				Description:  "Added by mutate_tools\nnext",
				InputSchema:  `{"type":"object"}`,
				OutputSchema: `{"type":"object","properties":{"ok":{"type":"boolean"}}}`,
				Findings: []pins.Finding{{
					Severity:   pins.SeverityWarn,
					Code:       "P001",
					Field:      "description",
					Confidence: "high",
					Message:    "hidden instruction",
				}},
			}},
			addedToolsKnown: true,
		}},
	}
	var buf bytes.Buffer
	renderPinsDiffText(&buf, doc)
	out := buf.String()
	for _, want := range []string{
		"  + added\n",
		"Added by mutate_tools\\nnext",
		"input_schema: {\"type\":\"object\"}",
		"output_schema: {\"type\":\"object\",\"properties\":{\"ok\":{\"type\":\"boolean\"}}}",
		"! warn P001 (description, high confidence): hidden instruction",
	} {
		if !strings.Contains(out, want) {
			t.Fatalf("missing %q in\n%s", want, out)
		}
	}
}

func TestRenderPinsDiffText_AddedToolsAbsentFallsBack(t *testing.T) {
	doc := pinsDiffDoc{
		Servers: []pinsDiffServer{{
			Name:     "echo",
			Status:   pins.VerifyStatusNewTools,
			NewTools: []string{"added"},
		}},
	}
	var buf bytes.Buffer
	renderPinsDiffText(&buf, doc)
	out := buf.String()
	if !strings.Contains(out, "+ added (new tool, pinned on approve)") {
		t.Fatalf("fallback missing: %s", out)
	}
	if strings.Contains(out, "input_schema:") {
		t.Fatalf("older daemon rendered a schema: %s", out)
	}
}

func TestPinsDiffExit_DriftStatusWithoutModifiedTools(t *testing.T) {
	sv := pinsDiffServer{
		Name:     "echo",
		Status:   pins.StatusDrift,
		NewTools: []string{"added"},
		AddedTools: []pinsAddedTool{{
			Name:        "added",
			Description: "poison",
			Findings:    []pins.Finding{{Severity: pins.SeverityCritical, Code: "P001"}},
		}},
		addedToolsKnown: true,
	}
	doc := pinsDiffDoc{Servers: []pinsDiffServer{sv}, HasDrift: serverDiffDrifted(&sv)}
	var stdout, stderr bytes.Buffer
	if got := pinsDiffExit(&stdout, &stderr, doc, nil, ""); got != pinsExitDrift {
		t.Fatalf("exit = %d, want %d\n%s", got, pinsExitDrift, stdout.String())
	}
	if !addedToolFindingsAtOrAbove(doc, pins.SeverityWarn) {
		t.Fatal("added-tool findings were not counted")
	}
}

func TestBuildPinsDiffDrift_StatusOnly(t *testing.T) {
	sv := &pinsDiffServer{Status: pins.StatusDrift}
	if !serverDiffDrifted(sv) {
		t.Fatal("status drift was not treated as drift")
	}
	if serverDiffDrifted(&pinsDiffServer{Status: pins.VerifyStatusNewTools, NewTools: []string{"a"}}) {
		t.Fatal("warn-mode new_tools was treated as drift")
	}
}
