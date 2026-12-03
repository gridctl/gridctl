package output

import (
	"bytes"
	"strings"
	"testing"
)

func TestMCPServersTitled(t *testing.T) {
	var buf bytes.Buffer
	p := NewWithWriter(&buf)
	p.SetPlain(true)
	p.MCPServers([]MCPServerRollup{{Name: "echo", Type: "local-process", Replicas: "—", State: "healthy"}})
	if !strings.Contains(buf.String(), "MCP SERVERS") || strings.Contains(buf.String(), "MCP SERVERS (") {
		t.Fatalf("untitled table = %q", buf.String())
	}
	buf.Reset()
	p.MCPServersTitled("demo", []MCPServerRollup{{Name: "echo", Type: "local-process", Replicas: "—", State: "healthy"}})
	if !strings.Contains(buf.String(), "MCP SERVERS (demo)") {
		t.Fatalf("titled table = %q", buf.String())
	}
	buf.Reset()
	p.ReplicasTitled("demo", []ReplicaDetail{{Server: "echo", State: "healthy"}})
	if !strings.Contains(buf.String(), "REPLICAS (demo)") {
		t.Fatalf("titled replicas = %q", buf.String())
	}
}
