package api

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/gridctl/gridctl/pkg/mcp"
)

func TestMCPServers_NotCarried(t *testing.T) {
	srv := newTestServer(t)
	echo := mcp.NewProcessClient("echo", nil, "", nil)
	echo.SetEra(mcp.EraStateless)
	echo.SetInitialized(mcp.ServerInfo{Name: "echo"})
	echo.SetDownstreamInstructions(true)
	echo.SetDownstreamCapabilities(mcp.Capabilities{
		Resources: &mcp.ResourcesCapability{Subscribe: true},
		Extensions: map[string]json.RawMessage{
			mcp.SkillsExtensionID: json.RawMessage(`{}`),
			"com.example/uploads": json.RawMessage(`{}`),
		},
	})
	srv.gateway.SetServerMeta(mcp.MCPServerConfig{Name: "echo", Transport: mcp.TransportHTTP})
	srv.gateway.Router().AddClient(echo)

	plain := mcp.NewProcessClient("openapi", nil, "", nil)
	srv.gateway.SetServerMeta(mcp.MCPServerConfig{Name: "openapi", OpenAPI: true, Transport: mcp.TransportHTTP})
	srv.gateway.Router().AddClient(plain)

	body := mcpServersBody(t, srv)
	if strings.Contains(body, "secret") {
		t.Fatalf("instruction text in %s", body)
	}

	var rows []MCPServerStatus
	if err := json.Unmarshal([]byte(body), &rows); err != nil {
		t.Fatal(err)
	}
	var echoRow, openRow *MCPServerStatus
	for i := range rows {
		switch rows[i].Name {
		case "echo":
			echoRow = &rows[i]
		case "openapi":
			openRow = &rows[i]
		}
	}
	if echoRow == nil || openRow == nil {
		t.Fatalf("rows = %+v", rows)
	}
	if len(openRow.NotCarried) != 0 {
		t.Fatalf("empty generation emitted %+v", openRow.NotCarried)
	}
	if strings.Contains(serverJSON(t, openRow), "notCarried") {
		t.Fatalf("openapi row included notCarried: %s", serverJSON(t, openRow))
	}
	ids := make([]string, len(echoRow.NotCarried))
	for i, item := range echoRow.NotCarried {
		ids[i] = item.ID
		if item.ID == "extension" && item.Extension != "com.example/uploads" {
			t.Fatalf("extension item = %+v", item)
		}
	}
	want := "skills,instructions,resources_subscribe,extension,progress"
	if strings.Join(ids, ",") != want {
		t.Fatalf("ids = %s, want %s", strings.Join(ids, ","), want)
	}
	if !strings.Contains(body, `"notCarried"`) {
		t.Fatalf("handler omitted notCarried: %s", body)
	}
	if strings.Contains(body, `"id":"tasks"`) {
		t.Fatalf("tasks row without a declaration: %s", body)
	}
}

func serverJSON(t *testing.T, row *MCPServerStatus) string {
	t.Helper()
	raw, err := json.Marshal(row)
	if err != nil {
		t.Fatal(err)
	}
	return string(raw)
}
