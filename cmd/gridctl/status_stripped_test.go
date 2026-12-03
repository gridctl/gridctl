package main

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"

	"github.com/gridctl/gridctl/pkg/output"
)

func TestStatusJSON_StrippedClientCapabilities(t *testing.T) {
	held := mcpServerAPI{
		Name:                       "echo",
		StrippedClientCapabilities: []string{"experimental", "extensions/io.modelcontextprotocol/tasks"},
	}
	raw, err := json.Marshal(statusMCPServerJSON{Stack: "demo", mcpServerAPI: held})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(raw), `"strippedClientCapabilities":["experimental","extensions/io.modelcontextprotocol/tasks"]`) {
		t.Fatalf("json = %s", raw)
	}
	var back statusMCPServerJSON
	if err := json.Unmarshal(raw, &back); err != nil {
		t.Fatal(err)
	}
	if back.Name != "echo" || len(back.StrippedClientCapabilities) != 2 {
		t.Fatalf("round trip = %+v", back)
	}
	clear := mcpServerAPI{Name: "echo"}
	raw, err = json.Marshal(clear)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(raw), "strippedClientCapabilities") {
		t.Fatalf("empty list was emitted: %s", raw)
	}
}

func TestPrintStrippedCapabilities(t *testing.T) {
	var buf bytes.Buffer
	printer := output.NewWithWriter(&buf)
	printStrippedCapabilities(printer, []mcpServerAPI{
		{Name: "quiet"},
		{Name: "echo", StrippedClientCapabilities: []string{"extensions/io.modelcontextprotocol/tasks"}},
	})
	out := buf.String()
	if !strings.Contains(out, "client capabilities not relayed") || !strings.Contains(out, "echo") || !strings.Contains(out, "extensions/io.modelcontextprotocol/tasks") {
		t.Fatalf("line = %q", out)
	}
	if strings.Contains(out, "quiet") {
		t.Fatalf("server without strips was printed: %q", out)
	}
	buf.Reset()
	printStrippedCapabilities(printer, []mcpServerAPI{{Name: "quiet"}})
	if buf.Len() != 0 {
		t.Fatalf("empty list printed %q", buf.String())
	}
}
