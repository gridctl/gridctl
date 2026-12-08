package main

import (
	"bytes"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gridctl/gridctl/pkg/pins"
	"github.com/gridctl/gridctl/pkg/state"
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

func TestPinsDiffExit_JSONAddedTools(t *testing.T) {
	added := pinsDiffServer{
		Name:     "echo",
		Status:   pins.StatusDrift,
		NewTools: []string{"added"},
		AddedTools: []pinsAddedTool{{
			Name:         "added",
			Hash:         "h1",
			Description:  "poison",
			InputSchema:  `{"type":"object"}`,
			OutputSchema: "{}",
			Findings:     []pins.Finding{{Severity: pins.SeverityCritical, Code: "P001"}},
		}},
		addedToolsKnown: true,
	}
	older := pinsDiffServer{Name: "old", Status: pins.VerifyStatusNewTools, NewTools: []string{"x"}}
	doc := pinsDiffDoc{Servers: []pinsDiffServer{added, older}, HasDrift: serverDiffDrifted(&added)}
	var stdout, stderr bytes.Buffer
	if got := pinsDiffExit(&stdout, &stderr, doc, nil, "json"); got != pinsExitDrift {
		t.Fatalf("exit = %d, want %d", got, pinsExitDrift)
	}
	var decoded struct {
		Servers []struct {
			Name       string            `json:"name"`
			AddedTools []json.RawMessage `json:"added_tools"`
		} `json:"servers"`
	}
	if err := json.Unmarshal(stdout.Bytes(), &decoded); err != nil {
		t.Fatalf("json: %v\n%s", err, stdout.String())
	}
	if len(decoded.Servers) != 2 || len(decoded.Servers[0].AddedTools) != 1 {
		t.Fatalf("servers = %s", stdout.String())
	}
	var tool pinsAddedTool
	if err := json.Unmarshal(decoded.Servers[0].AddedTools[0], &tool); err != nil {
		t.Fatal(err)
	}
	if tool.Name != "added" || tool.Description != "poison" || tool.InputSchema != `{"type":"object"}` ||
		tool.OutputSchema != "{}" || len(tool.Findings) != 1 || tool.Findings[0].Code != "P001" {
		t.Fatalf("added tool = %+v", tool)
	}
	if !strings.Contains(stdout.String(), `"added_tools": []`) {
		t.Fatalf("empty added_tools was not an array:\n%s", stdout.String())
	}
	if strings.Contains(stdout.String(), `"added_tools": null`) {
		t.Fatalf("added_tools encoded as null:\n%s", stdout.String())
	}
}

func TestFetchPinsDiff_AddedToolsKnown(t *testing.T) {
	for _, tc := range []struct {
		name      string
		body      string
		wantKnown bool
		wantLen   int
	}{
		{
			name:      "present",
			body:      `{"server":"echo","status":"drift","new_tools":["added"],"added_tools":[{"name":"added","description":"d","input_schema":"{}","output_schema":"{}","findings":[]}]}`,
			wantKnown: true,
			wantLen:   1,
		},
		{
			name:      "empty",
			body:      `{"server":"echo","status":"pinned","added_tools":[]}`,
			wantKnown: true,
		},
		{
			name: "older daemon",
			body: `{"server":"echo","status":"new_tools","new_tools":["added"]}`,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path != "/api/pins/echo/diff" {
					http.NotFound(w, r)
					return
				}
				w.Header().Set("Content-Type", "application/json")
				_, _ = io.WriteString(w, tc.body)
			}))
			t.Cleanup(srv.Close)
			port := srv.Listener.Addr().(*net.TCPAddr).Port
			sv, err := fetchPinsDiff(&state.DaemonState{StackName: "lab", Port: port}, "echo")
			if err != nil {
				t.Fatal(err)
			}
			if sv.addedToolsKnown != tc.wantKnown {
				t.Fatalf("addedToolsKnown = %v, want %v", sv.addedToolsKnown, tc.wantKnown)
			}
			if sv.AddedTools == nil || len(sv.AddedTools) != tc.wantLen {
				t.Fatalf("AddedTools = %#v, want %d non-nil entries", sv.AddedTools, tc.wantLen)
			}
			if tc.wantLen == 1 && sv.AddedTools[0].Description != "d" {
				t.Fatalf("added = %+v", sv.AddedTools[0])
			}
		})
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
