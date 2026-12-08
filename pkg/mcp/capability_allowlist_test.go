package mcp

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"
)

func TestFilterClientCapabilities(t *testing.T) {
	uiValue := `{"mimeTypes":["text/html;profile=mcp-app"],"n":9007199254740993}`
	tests := []struct {
		name     string
		in       string
		want     string
		stripped []string
		same     bool
		contains []string
		absent   []string
	}{
		{
			name: "allowlisted bytes unchanged",
			in:   `{"elicitation":{"form":{},"url":{}},"sampling":{},"roots":{"listChanged":true}}`,
			same: true,
		},
		{
			name:     "tasks stripped",
			in:       `{"elicitation":{},"extensions":{"io.modelcontextprotocol/tasks":{}}}`,
			want:     `{"elicitation":{}}`,
			stripped: []string{"extensions/" + TasksExtensionID},
		},
		{
			name:     "ui kept tasks stripped",
			in:       `{"extensions":{"io.modelcontextprotocol/tasks":{},"` + UIExtensionID + `":` + uiValue + `}}`,
			stripped: []string{"extensions/" + TasksExtensionID},
			contains: []string{uiValue},
			absent:   []string{TasksExtensionID},
		},
		{
			name:     "unknown extension and experimental sorted",
			in:       `{"experimental":{"x":1},"extensions":{"io.example/files":{}}}`,
			want:     `{}`,
			stripped: []string{"experimental", "extensions/io.example/files"},
		},
		{
			name: "large integer inside allowlisted value",
			in:   `{"roots":{"listChanged":true,"n":9007199254740993}}`,
			same: true,
		},
		{
			name: "leading space stays byte-identical",
			in:   ` {"elicitation":{}}`,
			same: true,
		},
		{
			name: "trailing newline stays byte-identical",
			in:   "{\"elicitation\":{}}\n",
			same: true,
		},
		{
			name:     "duplicate extensions tasks then empty",
			in:       `{"extensions":{"io.modelcontextprotocol/tasks":{}},"extensions":{}}`,
			want:     `{"extensions":{}}`,
			stripped: []string{"extensions/" + TasksExtensionID},
			absent:   []string{TasksExtensionID},
		},
		{
			name:     "duplicate extensions tasks then ui",
			in:       `{"experimental":{"a":1},"elicitation":{},"extensions":{"io.modelcontextprotocol/tasks":{}},"extensions":{"` + UIExtensionID + `":{}}}`,
			want:     `{"elicitation":{},"extensions":{"` + UIExtensionID + `":{}}}`,
			stripped: []string{"experimental", "extensions/" + TasksExtensionID},
			absent:   []string{TasksExtensionID},
		},
		{
			name: "duplicate allowlisted key is re-encoded",
			in:   `{"roots":{"listChanged":true},"roots":{"listChanged":false}}`,
			want: `{"roots":{"listChanged":false}}`,
		},
		{
			name:   "duplicate key inside extensions is re-encoded",
			in:     `{"extensions":{"` + UIExtensionID + `":{"n":1},"` + UIExtensionID + `":{"n":2}}}`,
			want:   `{"extensions":{"` + UIExtensionID + `":{"n":2}}}`,
			absent: []string{TasksExtensionID},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, stripped := filterClientCapabilities(json.RawMessage(tt.in), false)
			if tt.same {
				if string(got) != tt.in {
					t.Fatalf("filtered = %s, want input bytes unchanged", got)
				}
				if stripped != nil {
					t.Fatalf("stripped = %v, want none", stripped)
				}
				return
			}
			if tt.want != "" && string(got) != tt.want {
				t.Fatalf("filtered = %s, want %s", got, tt.want)
			}
			if !jsonObjectBytes(got) {
				t.Fatalf("filtered is not an object: %s", got)
			}
			if strings.Join(stripped, ",") != strings.Join(tt.stripped, ",") {
				t.Fatalf("stripped = %v, want %v", stripped, tt.stripped)
			}
			for _, needle := range tt.contains {
				if !bytes.Contains(got, []byte(needle)) {
					t.Fatalf("filtered %s missing %s", got, needle)
				}
			}
			for _, needle := range tt.absent {
				if bytes.Contains(got, []byte(needle)) {
					t.Fatalf("filtered %s still contains %s", got, needle)
				}
			}
		})
	}
}

func TestFilterClientCapabilities_Malformed(t *testing.T) {
	for _, in := range []string{`null`, `[]`, `"x"`, `1`, `true`} {
		got, stripped := filterClientCapabilities(json.RawMessage(in), false)
		if string(got) != "{}" {
			t.Fatalf("%s filtered = %s, want {}", in, got)
		}
		if stripped != nil {
			t.Fatalf("%s stripped = %v, want none", in, stripped)
		}
		if !jsonObjectBytes(got) {
			t.Fatalf("%s result is not an object", in)
		}
	}
	got, stripped := filterClientCapabilities(json.RawMessage(`{"elicitation":{},"extensions":[]}`), false)
	if string(got) != `{"elicitation":{}}` {
		t.Fatalf("non-object extensions filtered = %s", got)
	}
	if len(stripped) != 1 || stripped[0] != "extensions" {
		t.Fatalf("stripped = %v, want [extensions]", stripped)
	}
	if !jsonObjectBytes(got) {
		t.Fatal("non-object extensions did not yield an object")
	}
}

func TestBoundStripName(t *testing.T) {
	long := strings.Repeat("a", 200)
	if got := boundStripName(long); got != invalidStripName {
		t.Fatalf("200-byte name = %q, want %s", got, invalidStripName)
	}
	if got := boundStripName("experimental\n"); got != invalidStripName {
		t.Fatalf("control character = %q, want %s", got, invalidStripName)
	}
	if got := boundStripName("experimental\x7f"); got != invalidStripName {
		t.Fatalf("DEL = %q, want %s", got, invalidStripName)
	}
	exact := strings.Repeat("b", maxStripNameBytes)
	if got := boundStripName(exact); got != exact {
		t.Fatalf("128-byte name was rewritten")
	}
	if got := boundStripName("extensions/" + TasksExtensionID); got != "extensions/"+TasksExtensionID {
		t.Fatalf("valid name = %q", got)
	}
}

func jsonObjectBytes(raw json.RawMessage) bool {
	var obj map[string]json.RawMessage
	return json.Unmarshal(raw, &obj) == nil && obj != nil
}
