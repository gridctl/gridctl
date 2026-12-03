package api

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestMCPServerStatus_StrippedClientCapabilities(t *testing.T) {
	held := MCPServerStatus{
		Name:                       "echo",
		StrippedClientCapabilities: []string{"experimental", "extensions/io.modelcontextprotocol/tasks"},
	}
	raw, err := json.Marshal(held)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(raw), `"strippedClientCapabilities":["experimental","extensions/io.modelcontextprotocol/tasks"]`) {
		t.Fatalf("json = %s", raw)
	}
	var back MCPServerStatus
	if err := json.Unmarshal(raw, &back); err != nil {
		t.Fatal(err)
	}
	if back.Name != "echo" || len(back.StrippedClientCapabilities) != 2 || back.StrippedClientCapabilities[0] != "experimental" {
		t.Fatalf("round trip = %+v", back)
	}
	raw, err = json.Marshal(MCPServerStatus{Name: "echo"})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(raw), "strippedClientCapabilities") {
		t.Fatalf("empty list was emitted: %s", raw)
	}
}
