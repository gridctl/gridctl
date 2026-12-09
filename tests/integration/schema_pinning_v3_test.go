//go:build integration

package integration

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/gridctl/gridctl/pkg/mcp"
	"github.com/gridctl/gridctl/pkg/pins"
)

// runSchemaPinAnnotationHold flips echo's destructiveHint from false to true
// on a running server under block mode: the server is held, the diff names
// the annotations change with old and new values, and approve releases it.
// An added tool that declares a hint is then held with its annotations on
// the added-tool entry.
func runSchemaPinAnnotationHold(t *testing.T) {
	t.Helper()
	ctx, gw, apiTS, mcpTS := startPinHoldFixture(t, "block", "MOCK_ECHO_DESTRUCTIVE=false")
	if _, err := gw.HandleToolsCall(ctx, mcp.ToolCallParams{
		Name:      "echo__mutate_tools",
		Arguments: map[string]any{"action": "annotate"},
	}); err != nil {
		t.Fatal(err)
	}
	waitHeld(t, gw, true, "annotation flip did not hold the server")
	if listed := sessionToolsList(t, mcpTS.URL, sessionHeader(t, mcpTS.URL)); strings.Contains(listed, "echo__echo") {
		t.Fatalf("held server still listed: %s", listed)
	}

	diff := httpGet(t, apiTS.URL+"/api/pins/echo/diff")
	var parsed struct {
		LiveServerHash string `json:"live_server_hash"`
		ModifiedTools  []struct {
			Name           string   `json:"name"`
			NewHash        string   `json:"new_hash"`
			ChangeKinds    []string `json:"change_kinds"`
			OldAnnotations string   `json:"old_annotations"`
			NewAnnotations string   `json:"new_annotations"`
		} `json:"modified_tools"`
	}
	if err := json.Unmarshal([]byte(diff), &parsed); err != nil {
		t.Fatal(err)
	}
	if len(parsed.ModifiedTools) != 1 {
		t.Fatalf("diff = %s", diff)
	}
	mod := parsed.ModifiedTools[0]
	if mod.Name != "echo" || !slices.Equal(mod.ChangeKinds, []string{pins.ChangeKindAnnotations}) {
		t.Fatalf("modified = %+v", mod)
	}
	if mod.OldAnnotations != `{"destructiveHint":false}` || mod.NewAnnotations != `{"destructiveHint":true}` || !strings.HasPrefix(mod.NewHash, "h3:") {
		t.Fatalf("annotations %q -> %q (hash %s)", mod.OldAnnotations, mod.NewAnnotations, mod.NewHash)
	}
	approve := httpPost(t, apiTS.URL+"/api/pins/echo/approve", fmt.Sprintf(`{"expected_server_hash":%q,"reason":"reviewed the hint flip"}`, parsed.LiveServerHash))
	if approve.code != http.StatusOK {
		t.Fatalf("approve = %d %s", approve.code, approve.body)
	}
	waitHeld(t, gw, false, "approve left the annotation hold")
	if listed := sessionToolsList(t, mcpTS.URL, sessionHeader(t, mcpTS.URL)); !strings.Contains(listed, "echo__echo") {
		t.Fatalf("released list = %s", listed)
	}

	if _, err := gw.HandleToolsCall(ctx, mcp.ToolCallParams{
		Name:      "echo__mutate_tools",
		Arguments: map[string]any{"action": "add", "destructive": true},
	}); err != nil {
		t.Fatal(err)
	}
	waitHeld(t, gw, true, "an added tool with a declared hint was not held")
	diff = httpGet(t, apiTS.URL+"/api/pins/echo/diff")
	var added struct {
		LiveServerHash string `json:"live_server_hash"`
		AddedTools     []struct {
			Name        string `json:"name"`
			Annotations string `json:"annotations"`
		} `json:"added_tools"`
	}
	if err := json.Unmarshal([]byte(diff), &added); err != nil {
		t.Fatal(err)
	}
	if len(added.AddedTools) != 1 || added.AddedTools[0].Name != "added_tool_1" || added.AddedTools[0].Annotations != `{"destructiveHint":true}` {
		t.Fatalf("added tools = %s", diff)
	}
	approve = httpPost(t, apiTS.URL+"/api/pins/echo/approve", fmt.Sprintf(`{"expected_server_hash":%q,"reason":"reviewed the addition"}`, added.LiveServerHash))
	if approve.code != http.StatusOK {
		t.Fatalf("approve = %d %s", approve.code, approve.body)
	}
	waitHeld(t, gw, false, "approve left the addition hold")
}

// runSchemaPinBlockUpgradeFromV2 pins a real server under block mode, rewrites
// the pin file as rc.10 wrote it (version 2, h2 hashes, no h3 fields), and
// starts a fresh block-mode gateway on that file. The upgrade must not hold
// the server, and the file must come back as version 3 with h3 hashes.
func runSchemaPinBlockUpgradeFromV2(t *testing.T) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	port := freePort(t)
	startMockCmd(t, "-port", fmt.Sprintf("%d", port), "-protocol", "2026-07-28")
	waitForPort(t, ctx, port)
	// Created before either gateway, so each gateway's Close cleanup runs
	// before the directory is removed.
	dir := t.TempDir()
	path := filepath.Join(dir, "upgrade.json")

	register := func() *mcp.Gateway {
		store := pins.NewWithPath(dir, "upgrade")
		if err := store.Load(); err != nil {
			t.Fatal(err)
		}
		gw := mcp.NewGateway()
		gw.SetSchemaVerifier(pins.NewGatewayAdapter(store), "block")
		if err := gw.RegisterMCPServer(ctx, mcp.MCPServerConfig{
			Name:               "echo",
			Transport:          mcp.TransportHTTP,
			Endpoint:           fmt.Sprintf("http://127.0.0.1:%d/mcp", port),
			External:           true,
			ProtocolGeneration: mcp.GenerationStateless,
			ReadyTimeout:       10 * time.Second,
		}); err != nil {
			t.Fatal(err)
		}
		return gw
	}

	first := register()
	first.Close()
	rewritePinFileAsV2(t, path)

	gw := register()
	t.Cleanup(gw.Close)
	if gw.ServerPinHeld("echo") {
		t.Fatal("upgrade from a version 2 pin file held the server")
	}
	mcpTS := newStreamableTestServer(t, gw)
	if listed := sessionToolsList(t, mcpTS, sessionHeader(t, mcpTS)); !strings.Contains(listed, "echo__echo") {
		t.Fatalf("upgraded server not listed: %s", listed)
	}

	var pf pins.PinFile
	readJSONFile(t, path, &pf)
	if pf.Version != "3" {
		t.Fatalf("version = %q, want 3", pf.Version)
	}
	sp := pf.Servers["echo"]
	if sp == nil || sp.Status != pins.StatusPinned || len(sp.Tools) == 0 {
		t.Fatalf("server record = %+v", sp)
	}
	for name, rec := range sp.Tools {
		if !strings.HasPrefix(rec.Hash, "h3:") || rec.Annotations == "" || rec.Execution == "" || rec.Meta == "" {
			t.Errorf("tool %s not upgraded: %+v", name, rec)
		}
	}
}

// rewritePinFileAsV2 recomputes each record's hash under h2 from its name,
// description, and canonical schemas, removes the h3 fields, and stamps
// version 2.
func rewritePinFileAsV2(t *testing.T, path string) {
	t.Helper()
	var pf pins.PinFile
	readJSONFile(t, path, &pf)
	for _, sp := range pf.Servers {
		names := make([]string, 0, len(sp.Tools))
		for name, rec := range sp.Tools {
			sum := sha256.Sum256([]byte(rec.Name + "\n" + rec.Description + "\n" + rec.InputSchema + "\n" + rec.OutputSchema))
			rec.Hash = "h2:" + hex.EncodeToString(sum[:])
			rec.Title, rec.Annotations, rec.Execution, rec.Meta = "", "", "", ""
			names = append(names, name)
		}
		sort.Strings(names)
		var all strings.Builder
		for _, n := range names {
			all.WriteString(sp.Tools[n].Hash)
		}
		sum := sha256.Sum256([]byte(all.String()))
		sp.ServerHash = hex.EncodeToString(sum[:])
	}
	pf.Version = "2"
	data, err := json.MarshalIndent(pf, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(data), `"annotations"`) {
		t.Fatal("version 2 fixture still carries h3 fields")
	}
	if err := os.WriteFile(path, data, 0o600); err != nil {
		t.Fatal(err)
	}
}

func readJSONFile(t *testing.T, path string, v any) {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(data, v); err != nil {
		t.Fatal(err)
	}
}

func newStreamableTestServer(t *testing.T, gw *mcp.Gateway) string {
	t.Helper()
	ts := httptest.NewServer(mcp.NewStreamableHTTPServer(gw, nil))
	t.Cleanup(ts.Close)
	return ts.URL
}

func waitHeld(t *testing.T, gw *mcp.Gateway, want bool, msg string) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) && gw.ServerPinHeld("echo") != want {
		time.Sleep(20 * time.Millisecond)
	}
	if gw.ServerPinHeld("echo") != want {
		t.Fatal(msg)
	}
}
