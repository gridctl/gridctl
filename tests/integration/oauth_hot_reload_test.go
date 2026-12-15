//go:build integration && !windows

package integration

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

// TestOAuth_HotReloadRegistersAfterLogin adds an OAuth server to a running
// daemon whose stack has no secret references, completes login, and checks
// the server registers without a restart or a second reload.
func TestOAuth_HotReloadRegistersAfterLogin(t *testing.T) {
	authorizedReloadServer(t)
}

func TestOAuth_RejectedTokenRetry(t *testing.T) {
	base, resource := authorizedReloadServer(t)
	before := fetchOAuthDebug(t, resource)
	if before.TokensIssued != 1 || before.Refreshes != 0 {
		t.Fatalf("expected one code redemption, got %d issues and %d refreshes", before.TokensIssued, before.Refreshes)
	}
	resp, err := http.Post(resource+"/debug/oauth/invalidate", "application/json", nil)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusNoContent {
		t.Fatalf("invalidate: HTTP %d", resp.StatusCode)
	}
	for range 2 {
		resp, err := http.Post(base+"/api/tools/call", "application/json", strings.NewReader(`{"name":"added__echo","arguments":{"message":"recovered"}}`))
		if err != nil {
			t.Fatal(err)
		}
		body, err := io.ReadAll(resp.Body)
		resp.Body.Close()
		if err != nil || resp.StatusCode != 200 || !strings.Contains(string(body), "recovered") {
			t.Fatalf("echo after rejection: HTTP %d: %s (%v)", resp.StatusCode, body, err)
		}
	}
	after := fetchOAuthDebug(t, resource)
	if after.Refreshes-before.Refreshes != 1 || after.TokensIssued-before.TokensIssued != 1 {
		t.Fatalf("got %d issues and %d refreshes after rejection", after.TokensIssued-before.TokensIssued, after.Refreshes-before.Refreshes)
	}
}

func authorizedReloadServer(t *testing.T) (string, string) {
	t.Helper()
	if testing.Short() {
		t.Skip("skipping integration test in short mode")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Minute)
	defer cancel()

	root, err := filepath.Abs("../..")
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	bin := buildRaceBinary(t, ctx, filepath.Join(root, "cmd/gridctl"), filepath.Join(dir, "gridctl"))
	home := filepath.Join(dir, "home")
	if err := os.MkdirAll(home, 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("HOME", home)
	t.Setenv("GRIDCTL_HOME", home)

	plainPort := freePort(t)
	oauthPort := freePort(t)
	startMockServer(t, mockHTTPServerBin, "-port", strconv.Itoa(plainPort))
	startMockServer(t, mockHTTPServerBin, "-port", strconv.Itoa(oauthPort), "-oauth", "-oauth-access-ttl", "3600")
	waitForPort(t, ctx, plainPort)
	waitForPort(t, ctx, oauthPort)

	stackPath := filepath.Join(dir, "stack.yaml")
	writeOAuthReloadStack(t, stackPath, plainPort, 0)
	gwPort := freePort(t)
	t.Cleanup(func() {
		cctx, ccancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer ccancel()
		_, _ = runGridctl(cctx, t, bin, home, "destroy", "oauth-reload")
	})
	out, err := runGridctl(ctx, t, bin, home, "apply", stackPath, "--port", strconv.Itoa(gwPort))
	if err != nil {
		t.Fatalf("apply: %v\n%s", err, out)
	}
	base := "http://127.0.0.1:" + strconv.Itoa(gwPort)
	waitReady(t, base)
	if !containsTool(enableToolNames(t, base), "other__") {
		t.Fatal("unrelated server did not register at startup")
	}

	writeOAuthReloadStack(t, stackPath, plainPort, oauthPort)
	reloadOut, reloadErr := runGridctl(ctx, t, bin, home, "reload", stackPath, "--format", "json")
	if reloadErr != nil {
		t.Fatalf("reload: %v\n%s", reloadErr, reloadOut)
	}
	if !strings.Contains(reloadOut, `"needs_auth":["mcp-server:added"]`) || !strings.Contains(reloadOut, `"added":["mcp-server:added"]`) {
		t.Fatalf("reload output = %s", reloadOut)
	}
	if !strings.Contains(reloadOut, `"success":true`) {
		t.Fatalf("reload was not a success:\n%s", reloadOut)
	}

	loginReq, err := http.NewRequestWithContext(ctx, http.MethodPost, base+"/api/servers/added/auth/login", strings.NewReader("{}"))
	if err != nil {
		t.Fatal(err)
	}
	loginResp, err := http.DefaultClient.Do(loginReq)
	if err != nil {
		t.Fatalf("auth login: %v", err)
	}
	loginBody, err := io.ReadAll(loginResp.Body)
	loginResp.Body.Close()
	if err != nil {
		t.Fatal(err)
	}
	if loginResp.StatusCode != http.StatusOK {
		t.Fatalf("auth login status %d: %s", loginResp.StatusCode, loginBody)
	}
	var login struct {
		AuthorizeURL string `json:"authorize_url"`
		State        string `json:"state"`
	}
	if err := json.Unmarshal(loginBody, &login); err != nil {
		t.Fatalf("auth login body: %v %s", err, loginBody)
	}
	if login.AuthorizeURL == "" || login.State == "" {
		t.Fatalf("auth login = %#v", login)
	}

	authReq, err := http.NewRequestWithContext(ctx, http.MethodGet, login.AuthorizeURL, nil)
	if err != nil {
		t.Fatal(err)
	}
	authResp, err := http.DefaultClient.Do(authReq)
	if err != nil {
		t.Fatalf("authorize redirect: %v", err)
	}
	authResp.Body.Close()
	if authResp.StatusCode != http.StatusOK {
		t.Fatalf("authorize redirect status %d", authResp.StatusCode)
	}

	waitURL := base + "/api/servers/added/auth/wait?state=" + url.QueryEscape(login.State)
	waitReq, err := http.NewRequestWithContext(ctx, http.MethodGet, waitURL, nil)
	if err != nil {
		t.Fatal(err)
	}
	waitResp, err := http.DefaultClient.Do(waitReq)
	if err != nil {
		t.Fatalf("auth wait: %v", err)
	}
	waitBody, err := io.ReadAll(waitResp.Body)
	waitResp.Body.Close()
	if err != nil {
		t.Fatal(err)
	}
	var waited struct {
		Status string `json:"status"`
	}
	if waitResp.StatusCode != http.StatusOK || json.Unmarshal(waitBody, &waited) != nil || waited.Status != "authorized" {
		t.Fatalf("auth wait status %d body %s", waitResp.StatusCode, waitBody)
	}

	deadline := time.Now().Add(15 * time.Second)
	var names []string
	for {
		names = enableToolNames(t, base)
		if containsTool(names, "added__") {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("added server did not register after login: %v", names)
		}
		select {
		case <-ctx.Done():
			t.Fatal(ctx.Err())
		case <-time.After(200 * time.Millisecond):
		}
	}
	return base, "http://127.0.0.1:" + strconv.Itoa(oauthPort)
}

func writeOAuthReloadStack(t *testing.T, path string, plainPort, oauthPort int) {
	t.Helper()
	body := fmt.Sprintf("version: \"1\"\nname: oauth-reload\nmcp-servers:\n  - name: other\n    url: http://127.0.0.1:%d/mcp\n", plainPort)
	if oauthPort != 0 {
		body += fmt.Sprintf("  - name: added\n    url: http://127.0.0.1:%d/mcp\n    auth:\n      type: oauth\n", oauthPort)
	}
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}
