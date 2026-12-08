package main

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"

	"github.com/gridctl/gridctl/pkg/mcp"
	"github.com/gridctl/gridctl/pkg/pins"
	"github.com/gridctl/gridctl/pkg/state"
)

func annotationDriftDoc() pinsDiffDoc {
	return pinsDiffDoc{
		SchemaVersion: pinsJSONSchemaVersion,
		Stack:         "lab",
		HasDrift:      true,
		Servers: []pinsDiffServer{{
			Name:           "github",
			Status:         pins.StatusDrift,
			LiveServerHash: "h3:feed",
			ModifiedTools: []pinsToolDiff{{
				Name:                  "delete_repo",
				OldHash:               "h3:1a2b3c4d5e6f7a8b",
				NewHash:               "h3:9f8e7d6c5b4a3b2c",
				OldDescription:        "Delete a repository",
				NewDescription:        "Delete a repository",
				OldAnnotations:        `{"destructiveHint":false,"x-note":"a"}`,
				NewAnnotations:        `{"destructiveHint":true,"title":"Del\nete"}`,
				ChangeKinds:           []string{pins.ChangeKindAnnotations},
				GroupsOverridingHints: []string{"release"},
			}, {
				Name:           "legacy_tool",
				OldHash:        "h2:aaaa",
				NewHash:        "h2:bbbb",
				OldDescription: "old",
				NewDescription: "new",
				NewTitle:       "Legacy",
				NewAnnotations: `{"readOnlyHint":true}`,
				NewExecution:   "{}",
				NewMeta:        "{}",
				ChangeKinds:    []string{pins.ChangeKindDescription, pins.ChangeKindMetadataUncaptured},
			}},
			NewTools: []string{"wipe"},
			AddedTools: []pinsAddedTool{{
				Name:         "wipe",
				Hash:         "h3:cccc",
				Title:        "Wipe",
				Description:  "Wipes",
				InputSchema:  "{}",
				OutputSchema: "{}",
				Annotations:  `{"destructiveHint":true}`,
				Execution:    "{}",
				Meta:         `{"ui":{"resourceUri":"ui://wipe"}}`,
			}},
			addedToolsKnown: true,
		}},
	}
}

func TestRenderPinsDiffText_AnnotationDriftAndCapture(t *testing.T) {
	var buf bytes.Buffer
	renderPinsDiffText(&buf, annotationDriftDoc())
	out := buf.String()
	for _, want := range []string{
		"  ~ delete_repo  [annotations]\n",
		`      annotations old: {"destructiveHint":false,"x-note":"a"}` + "\n",
		`      annotations new: {"destructiveHint":true,"title":"Del\\nete"}` + "\n",
		"      destructiveHint: false -> true\n",
		`      title: (not declared) -> "Del\\nete"` + "\n",
		`      x-note: "a" -> (not declared)` + "\n",
		`      group "release" overrides this tool's annotation hints; clients of that group see the override, not the downstream value` + "\n",
		"      pinned before title, annotations, execution, and _meta capture; old values unavailable, review the new values\n",
		"      title new: Legacy\n",
		`      annotations new: {"readOnlyHint":true}` + "\n",
		"  + wipe\n",
		"      title: Wipe\n",
		`      annotations: {"destructiveHint":true}` + "\n",
		`      meta: {"ui":{"resourceUri":"ui://wipe"}}` + "\n",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %q in\n%s", want, out)
		}
	}
	if strings.Contains(out, "      execution: {}") {
		t.Errorf("an empty execution must not print on an added tool:\n%s", out)
	}
	// Added-tool lines follow output_schema.
	if strings.Index(out, "      title: Wipe") < strings.Index(out, "      output_schema: {}") {
		t.Errorf("added-tool fields must follow output_schema:\n%s", out)
	}
}

func TestPinsDiffExit_JSONAnnotationDrift(t *testing.T) {
	var stdout, stderr bytes.Buffer
	if got := pinsDiffExit(&stdout, &stderr, annotationDriftDoc(), nil, "json"); got != pinsExitDrift {
		t.Fatalf("exit = %d", got)
	}
	var decoded struct {
		Servers []struct {
			ModifiedTools []map[string]any `json:"modified_tools"`
			AddedTools    []map[string]any `json:"added_tools"`
		} `json:"servers"`
	}
	if err := json.Unmarshal(stdout.Bytes(), &decoded); err != nil {
		t.Fatal(err)
	}
	mod := decoded.Servers[0].ModifiedTools[0]
	if mod["old_annotations"] == nil || mod["new_annotations"] == nil {
		t.Errorf("modified tool missing annotation fields: %v", mod)
	}
	if kinds, _ := mod["change_kinds"].([]any); len(kinds) != 1 || kinds[0] != "annotations" {
		t.Errorf("change_kinds = %v", mod["change_kinds"])
	}
	if g, _ := mod["groups_overriding_hints"].([]any); len(g) != 1 || g[0] != "release" {
		t.Errorf("groups_overriding_hints = %v", mod["groups_overriding_hints"])
	}
	added := decoded.Servers[0].AddedTools[0]
	if added["annotations"] != `{"destructiveHint":true}` || added["title"] != "Wipe" || added["meta"] == nil {
		t.Errorf("added tool = %v", added)
	}
}

func TestRenderPinsDiffText_OlderDaemonAddedTool(t *testing.T) {
	doc := pinsDiffDoc{Servers: []pinsDiffServer{{
		Name: "echo", Status: pins.StatusDrift, NewTools: []string{"a"},
		AddedTools:      []pinsAddedTool{{Name: "a", Description: "d", InputSchema: "{}", OutputSchema: "{}"}},
		addedToolsKnown: true,
	}}}
	var buf bytes.Buffer
	renderPinsDiffText(&buf, doc)
	for _, absent := range []string{"title:", "annotations:", "execution:", "meta:"} {
		if strings.Contains(buf.String(), absent) {
			t.Errorf("older daemon entry rendered %q:\n%s", absent, buf.String())
		}
	}
}

func TestRunPinsList_JSONCarriesRecordedFields(t *testing.T) {
	t.Setenv(state.HomeEnv, t.TempDir())
	dir, err := state.PinsDir()
	if err != nil {
		t.Fatal(err)
	}
	ps := pins.NewWithPath(dir, "lab")
	destructive := true
	if _, err := ps.VerifyOrPin("github", []mcp.Tool{{
		Name:        "delete_repo",
		Title:       "Delete repo",
		Annotations: &mcp.ToolAnnotations{DestructiveHint: &destructive},
		Execution:   json.RawMessage(`{"taskSupport":"optional"}`),
		Meta:        json.RawMessage(`{"ui":{"resourceUri":"ui://x"}}`),
	}}); err != nil {
		t.Fatal(err)
	}
	old := pinsStack
	pinsStack = "lab"
	t.Cleanup(func() { pinsStack = old })

	var runErr error
	out := captureStdout(t, func() { runErr = runPinsList("json") })
	if runErr != nil {
		t.Fatal(runErr)
	}
	var doc struct {
		Servers map[string]struct {
			Tools map[string]map[string]any `json:"tools"`
		} `json:"servers"`
	}
	if err := json.Unmarshal([]byte(out), &doc); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	rec := doc.Servers["github"].Tools["delete_repo"]
	want := map[string]string{
		"title":       "Delete repo",
		"annotations": `{"destructiveHint":true}`,
		"execution":   `{"taskSupport":"optional"}`,
		"meta":        `{"ui":{"resourceUri":"ui://x"}}`,
	}
	for k, v := range want {
		if rec[k] != v {
			t.Errorf("%s = %v, want %s", k, rec[k], v)
		}
	}
}

func TestRenderGroupsTable_VerboseHintMarker(t *testing.T) {
	report := mcp.GroupsReport{Configured: true, Groups: []mcp.GroupStatus{{
		Name:        "release",
		Endpoint:    "/groups/release/mcp",
		MemberCount: 3,
		Tools:       []string{"a_tool", "github__delete_repo", "z_tool"},
		Members: []mcp.GroupToolStatus{
			{Name: "a_tool", Canonical: "github__a_tool"},
			{Name: "github__delete_repo", Canonical: "github__delete_repo", HintsOverridden: []mcp.HintOverride{
				{Hint: "destructiveHint", Downstream: true, Exposed: false},
			}},
			{Name: "z_tool", Canonical: "github__z_tool"},
		},
	}}}
	var buf bytes.Buffer
	renderGroupsTable(&buf, report, true, true)
	out := buf.String()
	want := "## release\n  a_tool\n  github__delete_repo  (overrides destructiveHint: downstream true, exposed false)\n  z_tool\n"
	if !strings.Contains(out, want) {
		t.Errorf("verbose output missing\n%s\ngot\n%s", want, out)
	}
}
