package mcp

import (
	"encoding/json"
	"strings"
	"testing"
)

func ext(ids ...string) map[string]json.RawMessage {
	if len(ids) == 0 {
		return nil
	}
	out := make(map[string]json.RawMessage, len(ids))
	for _, id := range ids {
		out[id] = json.RawMessage(`{}`)
	}
	return out
}

func TestNotCarriedEntries(t *testing.T) {
	subscribe := &ResourcesCapability{Subscribe: true}
	listChanged := &ResourcesCapability{ListChanged: true}
	both := &ResourcesCapability{Subscribe: true, ListChanged: true}

	tests := []struct {
		name    string
		in      NotCarriedInput
		wantIDs []string
		absent  []string
	}{
		{
			name: "empty generation",
			in: NotCarriedInput{
				SpeaksMCP:    true,
				Capabilities: Capabilities{Extensions: ext(SkillsExtensionID)},
				Instructions: true,
			},
		},
		{
			name: "does not speak mcp",
			in: NotCarriedInput{
				Generation:   string(EraStateless),
				SpeaksMCP:    false,
				Capabilities: Capabilities{Extensions: ext(SkillsExtensionID)},
			},
		},
		{
			name:    "stateless with nothing declared",
			in:      NotCarriedInput{Generation: string(EraStateless), SpeaksMCP: true},
			wantIDs: []string{"progress"},
		},
		{
			name:    "handshake with nothing declared",
			in:      NotCarriedInput{Generation: string(EraHandshake), SpeaksMCP: true},
			wantIDs: []string{"server_requests", "progress"},
		},
		{
			name: "skills only when declared",
			in: NotCarriedInput{
				Generation:   string(EraStateless),
				SpeaksMCP:    true,
				Capabilities: Capabilities{Extensions: ext(SkillsExtensionID)},
			},
			wantIDs: []string{"skills", "progress"},
		},
		{
			name:   "skills absent when not declared",
			in:     NotCarriedInput{Generation: string(EraStateless), SpeaksMCP: true},
			absent: []string{"skills"},
		},
		{
			name: "instructions only when sent",
			in: NotCarriedInput{
				Generation:   string(EraStateless),
				SpeaksMCP:    true,
				Instructions: true,
			},
			wantIDs: []string{"instructions", "progress"},
		},
		{
			name: "resources subscribe on",
			in: NotCarriedInput{
				Generation:   string(EraStateless),
				SpeaksMCP:    true,
				Capabilities: Capabilities{Resources: subscribe},
			},
			wantIDs: []string{"resources_subscribe", "progress"},
		},
		{
			name: "resources subscribe off",
			in: NotCarriedInput{
				Generation:   string(EraHandshake),
				SpeaksMCP:    true,
				Capabilities: Capabilities{Resources: &ResourcesCapability{}},
			},
			absent: []string{"resources_subscribe"},
		},
		{
			name: "resource list-changed is not a declared entry",
			in: NotCarriedInput{
				Generation:   string(EraStateless),
				SpeaksMCP:    true,
				Capabilities: Capabilities{Resources: listChanged},
			},
			wantIDs: []string{"progress"},
			absent:  []string{"resources_subscribe", "extension"},
		},
		{
			name: "subscribe and list-changed still only subscribe",
			in: NotCarriedInput{
				Generation:   string(EraStateless),
				SpeaksMCP:    true,
				Capabilities: Capabilities{Resources: both},
			},
			wantIDs: []string{"resources_subscribe", "progress"},
		},
		{
			name: "tasks label when declared",
			in: NotCarriedInput{
				Generation:   string(EraStateless),
				SpeaksMCP:    true,
				Capabilities: Capabilities{Extensions: ext(TasksExtensionID)},
			},
			wantIDs: []string{"tasks", "progress"},
		},
		{
			name:   "tasks absent when not declared",
			in:     NotCarriedInput{Generation: string(EraStateless), SpeaksMCP: true},
			absent: []string{"tasks"},
		},
		{
			name: "ui extension is not an entry",
			in: NotCarriedInput{
				Generation:   string(EraStateless),
				SpeaksMCP:    true,
				Capabilities: Capabilities{Extensions: ext(UIExtensionID)},
			},
			wantIDs: []string{"progress"},
			absent:  []string{"extension"},
		},
		{
			name: "unknown extension",
			in: NotCarriedInput{
				Generation:   string(EraHandshake),
				SpeaksMCP:    true,
				Capabilities: Capabilities{Extensions: ext("com.example/uploads")},
			},
			wantIDs: []string{"extension", "server_requests", "progress"},
		},
		{
			name:   "stateless has no server requests",
			in:     NotCarriedInput{Generation: string(EraStateless), SpeaksMCP: true},
			absent: []string{"server_requests"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := notCarriedEntries(tt.in)
			ids := itemIDs(got)
			for _, id := range tt.wantIDs {
				if !containsString(ids, id) {
					t.Errorf("missing %s in %v", id, ids)
				}
			}
			for _, id := range tt.absent {
				if containsString(ids, id) {
					t.Errorf("unexpected %s in %v", id, ids)
				}
			}
			if tt.name == "resource list-changed is not a declared entry" {
				for _, item := range got {
					if item.Basis == notCarriedBasisDeclared {
						t.Fatalf("declared entry from list-changed: %+v", item)
					}
				}
			}
			if tt.name == "tasks label when declared" {
				if label := labelFor(got, "tasks"); label != tasksNotCarriedLabel {
					t.Fatalf("tasks label = %q", label)
				}
			}
			if tt.name == "unknown extension" {
				item := itemFor(t, got, "extension")
				if item.Extension != "com.example/uploads" {
					t.Fatalf("extension = %q", item.Extension)
				}
				if item.Label != "extension com.example/uploads (declared, not relayed)" {
					t.Fatalf("label = %q", item.Label)
				}
			}
			assertNoInstructionText(t, got)
		})
	}
}

func TestNotCarriedEntries_Order(t *testing.T) {
	in := NotCarriedInput{
		Generation:   string(EraHandshake),
		SpeaksMCP:    true,
		Instructions: true,
		Capabilities: Capabilities{
			Resources: &ResourcesCapability{Subscribe: true, ListChanged: true},
			Extensions: ext(
				"z.example/late",
				SkillsExtensionID,
				TasksExtensionID,
				UIExtensionID,
				"a.example/early",
			),
		},
		Stripped: []string{"experimental"},
	}
	got := notCarriedEntries(in)
	want := []string{
		"skills",
		"instructions",
		"resources_subscribe",
		"tasks",
		"extension",
		"extension",
		"server_requests",
		"progress",
		"stripped",
	}
	if strings.Join(itemIDs(got), ",") != strings.Join(want, ",") {
		t.Fatalf("ids = %v, want %v", itemIDs(got), want)
	}
	if got[4].Extension != "a.example/early" || got[5].Extension != "z.example/late" {
		t.Fatalf("extension order = %q, %q", got[4].Extension, got[5].Extension)
	}
	if got[8].Label != "experimental (stripped)" || got[8].Basis != notCarriedBasisStripped {
		t.Fatalf("stripped = %+v", got[8])
	}
}

func TestNotCarriedEntries_ExtensionCapAndUnprintable(t *testing.T) {
	// "bad id" sorts inside the first eight. "h" and "i" fall into the overflow.
	bad := "bad id"
	ids := []string{"a", "b", "c", "d", "e", "f", "g", "h", "i", bad}
	in := NotCarriedInput{
		Generation:   string(EraStateless),
		SpeaksMCP:    true,
		Capabilities: Capabilities{Extensions: ext(ids...)},
	}
	got := notCarriedEntries(in)
	extItems := itemsWithID(got, "extension")
	if len(extItems) != maxNotCarriedExtensions+1 {
		t.Fatalf("extension rows = %d, want %d plus overflow: %+v", len(extItems), maxNotCarriedExtensions, extItems)
	}
	if extItems[len(extItems)-1].Label != "2 more extensions" || extItems[len(extItems)-1].Extension != "" {
		t.Fatalf("overflow = %+v", extItems[len(extItems)-1])
	}
	raw, err := json.Marshal(got)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(raw), bad) || strings.Contains(string(raw), `"extension":"h"`) || strings.Contains(string(raw), `"extension":"i"`) {
		t.Fatalf("dropped or unprintable identifier printed: %s", raw)
	}
	foundUnprintable := false
	for _, item := range extItems[:len(extItems)-1] {
		if item.Label == notCarriedUnprintableExtension {
			foundUnprintable = true
			if item.Extension != "" {
				t.Fatalf("unprintable row carried %q", item.Extension)
			}
		}
	}
	if !foundUnprintable {
		t.Fatal("unprintable identifier was not reported as a fixed label")
	}
}

func TestNotCarriedEntries_StrippedReplacesTasks(t *testing.T) {
	in := NotCarriedInput{
		Generation:   string(EraStateless),
		SpeaksMCP:    true,
		Capabilities: Capabilities{Extensions: ext(TasksExtensionID)},
		Stripped:     []string{"experimental", "extensions/" + TasksExtensionID, invalidStripName, moreStripName, "has space"},
	}
	got := notCarriedEntries(in)
	if containsString(itemIDs(got), "tasks") {
		t.Fatalf("static tasks survived a stripped Tasks name: %+v", got)
	}
	stripped := itemsWithID(got, "stripped")
	if len(stripped) != 5 {
		t.Fatalf("stripped = %+v", stripped)
	}
	if stripped[0].Label != "experimental (stripped)" {
		t.Fatalf("first stripped = %q", stripped[0].Label)
	}
	if stripped[1].Label != "extensions/"+TasksExtensionID+" (stripped)" {
		t.Fatalf("tasks stripped = %q", stripped[1].Label)
	}
	raw, err := json.Marshal(got)
	if err != nil {
		t.Fatal(err)
	}
	for _, banned := range []string{invalidStripName, moreStripName, "has space", "secret instructions"} {
		if strings.Contains(string(raw), banned) {
			t.Fatalf("printed %q in %s", banned, raw)
		}
	}
	if strings.Count(string(raw), notCarriedUnprintableStripped) != 2 {
		t.Fatalf("unprintable stripped labels = %s", raw)
	}
	if !strings.Contains(string(raw), notCarriedMoreStripped) {
		t.Fatalf("missing overflow label: %s", raw)
	}
}

func TestNotCarriedEntries_TasksNameWithoutExtensionPrefix(t *testing.T) {
	in := NotCarriedInput{
		Generation:   string(EraStateless),
		SpeaksMCP:    true,
		Capabilities: Capabilities{Extensions: ext(TasksExtensionID)},
		Stripped:     []string{TasksExtensionID},
	}
	got := notCarriedEntries(in)
	if containsString(itemIDs(got), "tasks") {
		t.Fatalf("bare Tasks name did not replace the static row: %+v", got)
	}
}

func TestNotCarriedFor_EmptyGeneration(t *testing.T) {
	client := newFakeRPCClient("agent", &fakeTransport{})
	client.SetDownstreamCapabilities(Capabilities{Extensions: ext(SkillsExtensionID)})
	client.SetDownstreamInstructions(true)
	if got := notCarriedFor(client, []string{"experimental"}); got != nil {
		t.Fatalf("empty generation produced %+v", got)
	}
	if got := notCarriedFor(nil, []string{"experimental"}); got != nil {
		t.Fatalf("nil client produced %+v", got)
	}
}

func TestGateway_Status_NotCarried(t *testing.T) {
	const secret = "secret downstream instructions"
	g := NewGateway()
	echo := newFakeRPCClient("echo", &fakeTransport{})
	// The secret has to enter through adoption. A setter-only true would
	// make the status leak check pass even if the text were stored.
	adopted, err := echo.adoptDiscoverResult(DiscoverResult{
		ResultType:        ResultTypeComplete,
		SupportedVersions: []string{StatelessProtocolVersion},
		Instructions:      secret,
		Capabilities: Capabilities{
			Resources:  &ResourcesCapability{Subscribe: true, ListChanged: true},
			Extensions: ext(SkillsExtensionID, "com.example/uploads"),
		},
	})
	if err != nil || !adopted {
		t.Fatalf("adopt = %v, %v", adopted, err)
	}
	g.Router().AddClient(echo)
	g.SetServerMeta(MCPServerConfig{Name: "echo", Transport: TransportHTTP})

	agent := newFakeRPCClient("agent", &fakeTransport{})
	agent.SetDownstreamCapabilities(Capabilities{Extensions: ext(SkillsExtensionID)})
	g.Router().AddClient(agent)
	g.SetServerMeta(MCPServerConfig{Name: "agent", Transport: TransportHTTP})

	g.recordStrippedCapabilities("echo", []string{"experimental"})

	var echoStatus, agentStatus *MCPServerStatus
	for i := range g.Status() {
		st := g.Status()[i]
		switch st.Name {
		case "echo":
			echoStatus = &st
		case "agent":
			agentStatus = &st
		}
	}
	if echoStatus == nil || agentStatus == nil {
		t.Fatal("missing status rows")
	}
	if agentStatus.NotCarried != nil || agentStatus.ProtocolGeneration != "" {
		t.Fatalf("empty-generation row = %+v", agentStatus)
	}
	ids := itemIDs(echoStatus.NotCarried)
	want := []string{"skills", "instructions", "resources_subscribe", "extension", "progress", "stripped"}
	if strings.Join(ids, ",") != strings.Join(want, ",") {
		t.Fatalf("echo ids = %v, want %v", ids, want)
	}
	raw, err := json.Marshal(g.Status())
	if err != nil {
		t.Fatal(err)
	}
	if bytesContains(raw, secret) {
		t.Fatal("status JSON contained instruction text")
	}
	if !strings.Contains(string(raw), `"notCarried"`) {
		t.Fatalf("missing notCarried: %s", raw)
	}
	if strings.Contains(string(raw), `"name":"agent"`) && strings.Count(string(raw), `"notCarried"`) != 1 {
		t.Fatalf("empty generation emitted notCarried: %s", raw)
	}

	// No live client: an autoscaled row with only metadata has no entries,
	// even when a strip was recorded for the name.
	idle := NewGateway()
	idle.SetServerMeta(MCPServerConfig{Name: "idle", Transport: TransportHTTP})
	idle.recordStrippedCapabilities("idle", []string{"experimental"})
	st := statusFor(idle, "idle")
	if st == nil || st.NotCarried != nil {
		t.Fatalf("no-client row = %+v", st)
	}
	if len(st.StrippedClientCapabilities) != 1 {
		t.Fatalf("strip store should still be visible: %+v", st.StrippedClientCapabilities)
	}
}

func TestGateway_Status_NotCarriedOmitsWhenEmpty(t *testing.T) {
	g := NewGateway()
	client := newFakeRPCClient("echo", &fakeTransport{})
	g.Router().AddClient(client)
	g.SetServerMeta(MCPServerConfig{Name: "echo", Transport: TransportHTTP})
	raw, err := json.Marshal(g.Status())
	if err != nil {
		t.Fatal(err)
	}
	if bytesContains(raw, "notCarried") {
		t.Fatalf("empty list was emitted: %s", raw)
	}
}

func itemIDs(items []NotCarriedItem) []string {
	ids := make([]string, len(items))
	for i, item := range items {
		ids[i] = item.ID
	}
	return ids
}

func itemsWithID(items []NotCarriedItem, id string) []NotCarriedItem {
	var out []NotCarriedItem
	for _, item := range items {
		if item.ID == id {
			out = append(out, item)
		}
	}
	return out
}

func itemFor(t *testing.T, items []NotCarriedItem, id string) NotCarriedItem {
	t.Helper()
	for _, item := range items {
		if item.ID == id {
			return item
		}
	}
	t.Fatalf("missing %s in %+v", id, items)
	return NotCarriedItem{}
}

func labelFor(items []NotCarriedItem, id string) string {
	for _, item := range items {
		if item.ID == id {
			return item.Label
		}
	}
	return ""
}

func containsString(values []string, want string) bool {
	for _, value := range values {
		if value == want {
			return true
		}
	}
	return false
}

func assertNoInstructionText(t *testing.T, items []NotCarriedItem) {
	t.Helper()
	raw, err := json.Marshal(items)
	if err != nil {
		t.Fatal(err)
	}
	if bytesContains(raw, "secret") {
		t.Fatalf("instruction-like text in %s", raw)
	}
}

func bytesContains(raw []byte, needle string) bool {
	return strings.Contains(string(raw), needle)
}

func TestNotCarriedEntries_ProgressLabel(t *testing.T) {
	for _, generation := range []ProtocolEra{EraHandshake, EraStateless} {
		got := notCarriedEntries(NotCarriedInput{Generation: string(generation), SpeaksMCP: true})
		item := itemFor(t, got, "progress")
		if item.ID != "progress" || item.Basis != notCarriedBasisProtocol {
			t.Fatalf("%v: progress row = %+v", generation, item)
		}
		if item.Label != "progress notifications (token withheld, notifications not relayed)" {
			t.Fatalf("%v: progress label = %q", generation, item.Label)
		}
	}
}
