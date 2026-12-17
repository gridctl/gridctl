//go:build integration

package integration

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gridctl/gridctl/internal/api"
	"github.com/gridctl/gridctl/pkg/mcp"
	"github.com/gridctl/gridctl/pkg/registry"
	"github.com/gridctl/gridctl/pkg/skillsext"
)

func TestListCacheScope_Stateless(t *testing.T) {
	if testing.Short() {
		t.Skip("integration test")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	bin := buildResourcePrompt(t)
	gw := mcp.NewGateway()
	t.Cleanup(gw.Close)
	args := []string{"-protocol", "2026-07-28", "-cache-ttl", "30000", "-cache-scope", "public", "-prompts", "-resources"}
	registerProcess(t, ctx, gw, "docs", bin, "stateless", args...)
	registerProcess(t, ctx, gw, "other", bin, "stateless", args...)
	gw.SetGroupPolicy(mcp.NewGroupPolicy(mcp.GroupsSpec{
		"g": {Servers: []string{"docs"}},
	}))

	// Two API servers share the gateway. Server.Close also closes that
	// gateway, so the listeners are closed here and the gateway once above.
	open := httptest.NewServer(api.NewServer(gw, nil).Handler())
	t.Cleanup(open.Close)
	const token = "list-cache-scope-token"
	authedAPI := api.NewServer(gw, nil)
	authedAPI.SetAuth("bearer", token, "")
	authed := httptest.NewServer(authedAPI.Handler())
	t.Cleanup(authed.Close)

	methods := []string{"tools/list", "prompts/list", "resources/list", "resources/templates/list", "server/discover"}
	for _, method := range methods {
		t.Run("unscoped/"+method, func(t *testing.T) {
			got := postListCache(t, ctx, open.URL+"/mcp", method, "", "tester")
			assertListCache(t, got, "public", 30000)
		})
		t.Run("bearer/"+method, func(t *testing.T) {
			got := postListCache(t, ctx, authed.URL+"/mcp", method, token, "tester")
			assertListCache(t, got, "public", 30000)
		})
		t.Run("group/"+method, func(t *testing.T) {
			got := postListCache(t, ctx, open.URL+"/groups/g/mcp", method, "", "tester")
			assertListCache(t, got, "private", 30000)
			if method == "tools/list" || method == "prompts/list" {
				if strings.Contains(string(got.raw), "other__") {
					t.Fatalf("group %s leaked other: %s", method, got.raw)
				}
			}
			assertListCacheEntries(t, method, got)
		})
	}
	for _, method := range []string{"tools/list", "server/discover"} {
		t.Run("discovery/"+method, func(t *testing.T) {
			got := postListCache(t, ctx, open.URL+"/mcp?discovery=deferred", method, "", "tester")
			assertListCache(t, got, "private", 30000)
		})
	}

	t.Run("denied registry skill", func(t *testing.T) {
		dir := t.TempDir()
		writeSkill(t, dir, "hidden", "active")
		store := registry.NewStore(dir)
		srv := registry.New(store)
		if err := srv.Initialize(ctx); err != nil {
			t.Fatal(err)
		}
		if !srv.HasContent() {
			t.Fatal("registry did not load the skill")
		}
		gw.SetSkillProvider(skillsext.New(store))
		gw.SetSkillPolicy(mcp.NewSkillPolicy(&mcp.SkillPolicySpec{Deny: []string{"hidden"}}))
		defer gw.SetSkillProvider(nil)
		defer gw.SetSkillPolicy(nil)

		// Only registration changes between the public fleet and the private one.
		methods := []string{"tools/list", "server/discover"}
		for _, method := range methods {
			assertListCache(t, postListCache(t, ctx, open.URL+"/mcp", method, "", "tester"), "public", 30000)
		}
		gw.Router().AddClient(srv)
		defer gw.Router().RemoveClient(srv.Name())
		prompts := postListCache(t, ctx, open.URL+"/mcp", "prompts/list", "", "tester")
		if bytes.Contains(prompts.raw, []byte(`"hidden"`)) {
			t.Fatalf("denied skill appeared in prompts/list: %s", prompts.raw)
		}
		assertListCache(t, prompts, "public", 30000)
		for _, method := range methods {
			assertListCache(t, postListCache(t, ctx, open.URL+"/mcp", method, "", "tester"), "private", 0)
		}
	})

	gw.SetClientAccessPolicy(mcp.NewClientAccessPolicy(&mcp.ClientAccessSpec{
		Default: "allow",
		Profiles: map[string]mcp.ClientProfileSpec{
			"narrow": {Servers: []string{"docs"}},
		},
	}))
	for _, method := range methods {
		for _, client := range []string{"narrow", "unlisted"} {
			t.Run("policy/"+client+"/"+method, func(t *testing.T) {
				got := postListCache(t, ctx, open.URL+"/mcp", method, "", client)
				assertListCache(t, got, "private", 30000)
				assertListCacheEntries(t, method, got)
				if client == "narrow" && (method == "tools/list" || method == "prompts/list") && strings.Contains(string(got.raw), "other__") {
					t.Fatalf("profiled %s leaked other: %s", method, got.raw)
				}
			})
		}
	}
}

type listCacheResponse struct {
	raw    []byte
	result struct {
		TTLMs             *int64            `json:"ttlMs"`
		CacheScope        string            `json:"cacheScope"`
		Prompts           []json.RawMessage `json:"prompts"`
		Resources         []json.RawMessage `json:"resources"`
		ResourceTemplates []json.RawMessage `json:"resourceTemplates"`
	}
}

func postListCache(t *testing.T, ctx context.Context, url, method, token, clientName string) listCacheResponse {
	t.Helper()
	body, err := json.Marshal(map[string]any{
		"jsonrpc": "2.0",
		"id":      1,
		"method":  method,
		"params": map[string]any{
			"_meta": map[string]any{
				"io.modelcontextprotocol/protocolVersion": "2026-07-28",
				"io.modelcontextprotocol/clientInfo": map[string]any{
					"name":    clientName,
					"version": "1",
				},
				"io.modelcontextprotocol/clientCapabilities": map[string]any{},
			},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, url, bytes.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("MCP-Protocol-Version", "2026-07-28")
	req.Header.Set("Mcp-Method", method)
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatal(err)
	}
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("%s %s: %d %s", method, url, resp.StatusCode, raw)
	}
	var decoded struct {
		Error  *struct{ Message string } `json:"error"`
		Result json.RawMessage           `json:"result"`
	}
	if err := json.Unmarshal(raw, &decoded); err != nil {
		t.Fatalf("decode %s: %v %s", method, err, raw)
	}
	if decoded.Error != nil {
		t.Fatalf("%s error: %s", method, decoded.Error.Message)
	}
	got := listCacheResponse{raw: raw}
	if err := json.Unmarshal(decoded.Result, &got.result); err != nil {
		t.Fatalf("result %s: %v %s", method, err, raw)
	}
	return got
}

func assertListCache(t *testing.T, got listCacheResponse, scope string, ttl int64) {
	t.Helper()
	if got.result.CacheScope != scope || got.result.TTLMs == nil || *got.result.TTLMs != ttl {
		t.Fatalf("cache = %v/%s, want %d/%s (%s)", got.result.TTLMs, got.result.CacheScope, ttl, scope, got.raw)
	}
}

func assertListCacheEntries(t *testing.T, method string, got listCacheResponse) {
	t.Helper()
	var n int
	switch method {
	case "prompts/list":
		n = len(got.result.Prompts)
	case "resources/list":
		n = len(got.result.Resources)
	case "resources/templates/list":
		n = len(got.result.ResourceTemplates)
	default:
		return
	}
	if n == 0 {
		t.Fatalf("%s returned no entries, so a private stamp could come from the empty-contributor branch: %s", method, got.raw)
	}
}
