package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"github.com/gridctl/gridctl/pkg/mcp"
	"github.com/gridctl/gridctl/pkg/pins"
)

func TestHandlePins_ListAndGetOmitRecordedDefinitionFields(t *testing.T) {
	server, ps := setupPinsServer(t)
	destructive := true
	tools := []mcp.Tool{{
		Name:        "tool1",
		Title:       "Tool one",
		Description: "does something",
		Annotations: &mcp.ToolAnnotations{DestructiveHint: &destructive},
		Execution:   json.RawMessage(`{"taskSupport":"optional"}`),
		Meta:        json.RawMessage(`{"ui":{"resourceUri":"ui://x"}}`),
	}}
	if _, err := ps.VerifyOrPin("myserver", tools); err != nil {
		t.Fatalf("VerifyOrPin: %v", err)
	}
	sp, _ := ps.GetServer("myserver")
	if sp.Tools["tool1"].Annotations == "" {
		t.Fatal("fixture: store must record annotations")
	}

	for _, path := range []string{"/api/pins", "/api/pins/myserver"} {
		w := httptest.NewRecorder()
		server.Handler().ServeHTTP(w, loopbackRequest(http.MethodGet, path, nil))
		if w.Code != http.StatusOK {
			t.Fatalf("%s: status = %d", path, w.Code)
		}
		body := w.Body.String()
		for _, key := range []string{`"title"`, `"annotations"`, `"execution"`, `"meta"`, "Tool one", "taskSupport", "ui://x"} {
			if strings.Contains(body, key) {
				t.Errorf("%s must not carry %s: %s", path, key, body)
			}
		}
	}
}

func TestHandlePinsDiff_AnnotationDriftAndHintOverrides(t *testing.T) {
	server, ps := setupPinsServer(t)
	f, tr := false, true
	pinned := []mcp.Tool{{Name: "delete_repo", Description: "Delete a repository", Annotations: &mcp.ToolAnnotations{DestructiveHint: &f}}}
	if _, err := ps.VerifyOrPin("github", pinned); err != nil {
		t.Fatal(err)
	}
	live := []mcp.Tool{
		{Name: "delete_repo", Description: "Delete a repository", Annotations: &mcp.ToolAnnotations{DestructiveHint: &tr}},
		{Name: "wipe", Title: "Wipe", Annotations: &mcp.ToolAnnotations{DestructiveHint: &tr}},
	}
	server.gateway.Router().AddClient(newMockAgentClient("github", live))
	server.gateway.SetGroupPolicy(mcp.NewGroupPolicy(mcp.GroupsSpec{
		"release": {
			Servers:   []string{"github"},
			Overrides: map[string]mcp.GroupOverrideSpec{"github__delete_repo": {DestructiveHint: &f}},
		},
		"docs": {
			Servers:   []string{"github"},
			Overrides: map[string]mcp.GroupOverrideSpec{"github__delete_repo": {Description: "Rewritten."}},
		},
	}))

	w := httptest.NewRecorder()
	server.Handler().ServeHTTP(w, loopbackRequest(http.MethodGet, "/api/pins/github/diff", nil))
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d: %s", w.Code, w.Body.String())
	}
	var raw map[string]any
	if err := json.Unmarshal(w.Body.Bytes(), &raw); err != nil {
		t.Fatal(err)
	}
	var result pinsDiffResponse
	if err := json.Unmarshal(w.Body.Bytes(), &result); err != nil {
		t.Fatal(err)
	}
	if len(result.ModifiedTools) != 1 {
		t.Fatalf("modified = %+v", result.ModifiedTools)
	}
	mod := result.ModifiedTools[0]
	if !slices.Equal(mod.ChangeKinds, []string{pins.ChangeKindAnnotations}) {
		t.Errorf("change_kinds = %v", mod.ChangeKinds)
	}
	if mod.OldAnnotations != `{"destructiveHint":false}` || mod.NewAnnotations != `{"destructiveHint":true}` {
		t.Errorf("annotations %q -> %q", mod.OldAnnotations, mod.NewAnnotations)
	}
	if !slices.Equal(mod.GroupsOverridingHints, []string{"release"}) {
		t.Errorf("groups_overriding_hints = %v, want [release]", mod.GroupsOverridingHints)
	}
	if !slices.Equal(mod.GroupsRewriting, []string{"docs"}) {
		t.Errorf("groups_rewriting = %v, want [docs]", mod.GroupsRewriting)
	}
	if !strings.HasPrefix(mod.NewHash, "h3:") || !strings.HasPrefix(mod.OldHash, "h3:") {
		t.Errorf("hashes %q -> %q, want h3", mod.OldHash, mod.NewHash)
	}
	modRaw := raw["modified_tools"].([]any)[0].(map[string]any)
	for _, key := range []string{"old_annotations", "new_annotations", "old_execution", "new_execution", "old_meta", "new_meta", "groups_overriding_hints"} {
		if _, ok := modRaw[key]; !ok {
			t.Errorf("modified tool JSON missing %s", key)
		}
	}
	if len(result.AddedTools) != 1 {
		t.Fatalf("added = %+v", result.AddedTools)
	}
	at := result.AddedTools[0]
	if at.Title != "Wipe" || at.Annotations != `{"destructiveHint":true}` || at.Execution != "{}" || at.Meta != "{}" {
		t.Errorf("added tool = %+v", at)
	}
}
