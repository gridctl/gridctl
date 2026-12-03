package reload

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/gridctl/gridctl/pkg/config"
	"github.com/gridctl/gridctl/pkg/mcp"
	"github.com/gridctl/gridctl/pkg/secrets"
)

type stubResolver struct {
	byRef    map[string]string
	failures map[string]error
	err      error
	calls    int
}

func (s *stubResolver) ResolveStack(_ context.Context, stack *config.Stack) (*config.Stack, map[string]error, []string, error) {
	s.calls++
	if s.err != nil {
		return stack, s.failures, nil, s.err
	}
	clone := stack.Clone()
	config.SubstituteSecretRefs(clone, s.byRef)
	var values []string
	for _, ref := range stack.SecretRefs {
		if v, ok := s.byRef[ref.Key]; ok {
			values = append(values, v)
		}
	}
	if s.failures != nil {
		clone.MCPServers = filterServers(clone.MCPServers, s.failures)
	}
	return clone, s.failures, values, nil
}

func (s *stubResolver) Values() map[string]string { return s.byRef }

func TestReload_SecretRotationAndLiteralHook(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "stack.yaml")
	body := "version: \"1\"\nname: demo\nsecrets:\n  providers:\n    - name: fake\n      type: exec\n      command: [\"echo\", \"{{path}}\"]\nmcp-servers:\n  - name: netbox\n    command: [\"true\"]\n    env:\n      TOKEN: ${secret:fake/alpha}\n"
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	loaded, err := config.LoadStack(path)
	if err != nil {
		t.Fatal(err)
	}
	stub := &stubResolver{byRef: map[string]string{"secret:fake/alpha": "same-value"}}
	h := NewHandler(path, loaded, mcp.NewGateway(), nil, 0, 0, nil, nil)
	h.SetSecretResolverFactory(func(*config.Stack) secrets.StackResolver { return stub })
	h.SeedResolved(map[string]string{"secret:fake/alpha": "same-value"}, nil)
	var hooked *config.Stack
	h.SetOnConfigApplied(func(stack *config.Stack) { hooked = stack })
	result, err := h.Reload(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if !result.Success || result.Message != "no changes detected" {
		t.Fatalf("result = %#v", result)
	}
	if len(result.Modified) != 0 {
		t.Fatalf("recreated on unchanged value: %#v", result.Modified)
	}

	stub.byRef = map[string]string{"secret:fake/alpha": "rotated-value"}
	result, err = h.Reload(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	joined := strings.Join(result.Modified, ",")
	if !strings.Contains(joined, "mcp-server:netbox (secret rotated)") {
		t.Fatalf("modified = %#v errors=%#v", result.Modified, result.Errors)
	}
	if hooked == nil || hooked.MCPServers[0].Env["TOKEN"] != "${secret:fake/alpha}" {
		t.Fatalf("hook saw resolved stack: %#v", hooked)
	}
	if h.CurrentConfig().MCPServers[0].Env["TOKEN"] != "${secret:fake/alpha}" {
		t.Fatal("currentCfg was resolved")
	}
}

func TestReload_GatewayTokenRotationRestarts(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "stack.yaml")
	body := "version: \"1\"\nname: demo\nsecrets:\n  providers:\n    - name: fake\n      type: exec\n      command: [\"echo\", \"{{path}}\"]\ngateway:\n  auth:\n    type: bearer\n    token: ${secret:fake/gw}\nmcp-servers: []\n"
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	loaded, err := config.LoadStack(path)
	if err != nil {
		t.Fatal(err)
	}
	startup := loaded.Clone()
	config.SubstituteSecretRefs(startup, map[string]string{"secret:fake/gw": "startup-token"})
	stub := &stubResolver{byRef: map[string]string{"secret:fake/gw": "rotated-token"}}
	h := NewHandler(path, loaded, mcp.NewGateway(), nil, 0, 0, nil, nil)
	h.SetSecretResolverFactory(func(*config.Stack) secrets.StackResolver { return stub })
	h.SeedResolved(map[string]string{"secret:fake/gw": "startup-token"}, nil)
	h.SetSecurityPreflight(NewSecurityPreflight(startup, "", false))
	result, err := h.Reload(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if result.Code != "restart_required" || !containsString(result.ChangedFields, "gateway.auth.token") {
		t.Fatalf("result = %#v", result)
	}
	if h.CurrentConfig().Gateway.Auth.Token != "${secret:fake/gw}" {
		t.Fatal("currentCfg token was resolved")
	}
}

func TestReload_ExcludesFailedServerAndRecoversAsAdded(t *testing.T) {
	path, loaded := writeSecretStack(t, secretStackBody("echo", false))
	gw := mcp.NewGateway()
	stub := &stubResolver{failures: map[string]error{"echo": errString("secret fake/alpha: provider exited 1")}}
	h := NewHandler(path, loaded, gw, nil, 0, 0, nil, nil)
	h.SetSecretResolverFactory(func(*config.Stack) secrets.StackResolver { return stub })
	h.SeedResolved(nil, nil)
	var started []config.MCPServer
	h.SetRegisterServerFunc(func(_ context.Context, server config.MCPServer, _ []ReplicaRuntime, _ string) error {
		started = append(started, server)
		return nil
	})
	result, err := h.Reload(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if result.Success || !strings.Contains(strings.Join(result.Errors, " "), "provider exited 1") {
		t.Fatalf("result = %#v", result)
	}
	if len(started) != 0 {
		t.Fatalf("failed server was started: %#v", started)
	}
	if !h.HasUnresolved() {
		t.Fatal("failure was not retained")
	}
	failed := false
	for _, st := range gw.Status() {
		if st.Name == "echo" && st.RegistrationFailed {
			failed = true
		}
	}
	if !failed {
		t.Fatal("registration failure was not recorded")
	}

	stub.failures = nil
	stub.byRef = map[string]string{"secret:fake/alpha": "recovered-value"}
	result, err = h.Reload(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(strings.Join(result.Added, ","), "mcp-server:echo") {
		t.Fatalf("added = %#v errors=%#v", result.Added, result.Errors)
	}
	if len(started) != 1 || started[0].Env["TOKEN"] != "recovered-value" {
		t.Fatalf("started = %#v", started)
	}
	if h.HasUnresolved() {
		t.Fatal("recovered server stayed unresolved")
	}
	if h.CurrentConfig().MCPServers[0].Env["TOKEN"] != "${secret:fake/alpha}" {
		t.Fatal("currentCfg was resolved")
	}
}

func TestReload_ClearsUnresolvedWhenReferencesLeave(t *testing.T) {
	path, loaded := writeSecretStack(t, secretStackBody("echo", false))
	h := NewHandler(path, loaded, mcp.NewGateway(), nil, 0, 0, nil, nil)
	calls := 0
	h.SetSecretResolverFactory(func(*config.Stack) secrets.StackResolver {
		calls++
		return &stubResolver{}
	})
	h.SeedResolved(nil, map[string]error{"echo": errString("secret fake/alpha: provider exited 1")})
	body := "version: \"1\"\nname: demo\nmcp-servers:\n  - name: echo\n    command: [\"true\"]\n    env:\n      TOKEN: literal\n"
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	var started int
	h.SetRegisterServerFunc(func(context.Context, config.MCPServer, []ReplicaRuntime, string) error {
		started++
		return nil
	})
	if _, err := h.Reload(context.Background()); err != nil {
		t.Fatal(err)
	}
	if h.HasUnresolved() {
		t.Fatal("unresolved survived a stack with no secret references")
	}
	if calls != 0 {
		t.Fatalf("resolver ran for a stack with no references: %d", calls)
	}
	if _, still := h.RetrySecrets(context.Background()); h.HasUnresolved() || len(still) != 0 {
		t.Fatal("retry kept a stale entry")
	}
	if started != 1 {
		t.Fatalf("env edit started the server %d times, want 1", started)
	}
}

func TestRetrySecrets_DropsGoneParkedAndRefless(t *testing.T) {
	path, loaded := writeSecretStack(t, secretStackBody("echo", true))
	h := NewHandler(path, loaded, mcp.NewGateway(), nil, 0, 0, nil, nil)
	h.SetSecretResolverFactory(func(*config.Stack) secrets.StackResolver {
		t.Fatal("resolver ran for a dropped workload")
		return nil
	})
	h.SeedResolved(nil, map[string]error{
		"gone":    errString("secret fake/alpha: provider exited 1"),
		"echo":    errString("secret fake/alpha: provider exited 1"),
		"refless": errString("secret fake/alpha: provider exited 1"),
	})
	h.currentCfg.MCPServers = append(h.currentCfg.MCPServers, config.MCPServer{Name: "refless", Command: []string{"true"}})
	var started int
	h.SetRegisterServerFunc(func(context.Context, config.MCPServer, []ReplicaRuntime, string) error {
		started++
		return nil
	})
	recovered, still := h.RetrySecrets(context.Background())
	if len(recovered) != 0 || len(still) != 0 || h.HasUnresolved() || started != 0 {
		t.Fatalf("recovered=%v still=%v unresolved=%v started=%d", recovered, still, h.HasUnresolved(), started)
	}
}

func TestRetrySecrets_RecoversAndPublishesResolvedServer(t *testing.T) {
	path, loaded := writeSecretStack(t, secretStackBody("echo", false))
	h := NewHandler(path, loaded, mcp.NewGateway(), nil, 0, 0, nil, nil)
	other := loaded.Clone()
	other.MCPServers = []config.MCPServer{{Name: "other", Command: []string{"true"}}}
	h.SeedResolvedStack(other)
	h.SetSecretResolverFactory(func(*config.Stack) secrets.StackResolver {
		return &stubResolver{byRef: map[string]string{"secret:fake/alpha": "now-ready"}}
	})
	h.SeedResolved(nil, map[string]error{"echo": errString("secret fake/alpha: provider exited 1")})
	var started config.MCPServer
	h.SetRegisterServerFunc(func(_ context.Context, server config.MCPServer, _ []ReplicaRuntime, _ string) error {
		started = server
		return nil
	})
	var published *config.Stack
	h.SetOnResolvedApplied(func(stack *config.Stack) { published = stack })
	recovered, still := h.RetrySecrets(context.Background())
	if len(recovered) != 1 || recovered[0] != "echo" || len(still) != 0 {
		t.Fatalf("recovered=%v still=%v", recovered, still)
	}
	if started.Env["TOKEN"] != "now-ready" {
		t.Fatalf("started with %q", started.Env["TOKEN"])
	}
	if published == nil || len(published.MCPServers) != 2 {
		t.Fatalf("published = %#v", published)
	}
	found := false
	for _, srv := range published.MCPServers {
		if srv.Name == "echo" && srv.Env["TOKEN"] == "now-ready" {
			found = true
		}
		if srv.Name == "other" && srv.Env["TOKEN"] != "" {
			t.Fatal("published stack lost the other server or rewrote it")
		}
	}
	if !found {
		t.Fatal("recovered server was not merged into the resolved stack")
	}
}

func TestReload_NoSecretAddPublishesAppliedStack(t *testing.T) {
	path, h, _ := newNoSecretHandler(t, noSecretBody("echo"))
	var published *config.Stack
	h.SetOnResolvedApplied(func(stack *config.Stack) { published = stack })
	if err := os.WriteFile(path, []byte(noSecretBody("echo")+externalServer("extra", "http://127.0.0.1:9/mcp")), 0o644); err != nil {
		t.Fatal(err)
	}
	result, err := h.Reload(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if !result.Success {
		t.Fatalf("result = %#v", result)
	}
	if published == nil {
		t.Fatal("OnResolvedApplied was not called")
	}
	if published != h.CurrentConfig() {
		t.Fatal("published stack is not the applied literal stack")
	}
	if !stackHasServer(published, "extra") || !stackHasServer(published, "echo") {
		t.Fatalf("published servers = %#v", published.MCPServers)
	}
}

func TestReload_NoSecretNeedsAuthStillPublishes(t *testing.T) {
	path, h, _ := newNoSecretHandler(t, noSecretBody("echo"))
	h.SetRegisterServerFunc(func(_ context.Context, server config.MCPServer, _ []ReplicaRuntime, _ string) error {
		if server.Name == "extra" {
			return &mcp.NeedsAuthError{Server: server.Name}
		}
		return nil
	})
	var published *config.Stack
	h.SetOnResolvedApplied(func(stack *config.Stack) { published = stack })
	if err := os.WriteFile(path, []byte(noSecretBody("echo")+externalServer("extra", "http://127.0.0.1:9/mcp")), 0o644); err != nil {
		t.Fatal(err)
	}
	result, err := h.Reload(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if !result.Success || len(result.Errors) != 0 {
		t.Fatalf("result = %#v", result)
	}
	if !containsString(result.Added, "mcp-server:extra") || !containsString(result.NeedsAuth, "mcp-server:extra") {
		t.Fatalf("result = %#v", result)
	}
	if published == nil || !stackHasServer(published, "extra") {
		t.Fatalf("published = %#v", published)
	}
	if st, ok := h.gateway.ServerAuthState("extra"); !ok || st.Status != mcp.AuthStatusNeedsAuth {
		t.Fatalf("auth state = %+v ok=%v", st, ok)
	}
}

func TestReload_NeedsAuthEnabledAndModified(t *testing.T) {
	path, h, _ := newNoSecretHandler(t, noSecretBody("echo")+"  - name: parked\n    command: [\"true\"]\n    enabled: false\n")
	h.SetRegisterServerFunc(func(_ context.Context, server config.MCPServer, _ []ReplicaRuntime, _ string) error {
		if server.Name == "parked" || server.Name == "echo" {
			return fmt.Errorf("start %s: %w", server.Name, &mcp.NeedsAuthError{Server: server.Name})
		}
		return nil
	})
	if err := os.WriteFile(path, []byte(noSecretBody("echo")+"  - name: parked\n    command: [\"true\"]\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	enabled, err := h.Reload(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if !enabled.Success || len(enabled.Errors) != 0 || !containsString(enabled.Enabled, "mcp-server:parked") || !containsString(enabled.NeedsAuth, "mcp-server:parked") {
		t.Fatalf("enabled result = %#v", enabled)
	}

	// A command edit of echo is the modified loop. Parked is unchanged
	// after the enable, so only echo is modified.
	h.SetRegisterServerFunc(func(_ context.Context, server config.MCPServer, _ []ReplicaRuntime, _ string) error {
		if server.Name == "echo" {
			return fmt.Errorf("reload %s: %w", server.Name, &mcp.NeedsAuthError{Server: server.Name})
		}
		return nil
	})
	if err := os.WriteFile(path, []byte("version: \"1\"\nname: demo\nmcp-servers:\n  - name: echo\n    command: [\"/bin/false\"]\n    execution:\n      mode: local\n  - name: parked\n    command: [\"true\"]\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	modified, err := h.Reload(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if !modified.Success || len(modified.Errors) != 0 || !containsString(modified.Modified, "mcp-server:echo") || !containsString(modified.NeedsAuth, "mcp-server:echo") {
		t.Fatalf("modified result = %#v", modified)
	}
	report := h.gateway.ExecutionFailure("echo")
	if report == nil || report.Outcome != "pending" {
		t.Fatalf("execution report = %#v, want the desired pending report", report)
	}
}

func TestReload_NoSecretUnchangedPublishesAppliedStack(t *testing.T) {
	path, h, loaded := newNoSecretHandler(t, noSecretBody("echo"))
	var calls int
	var second *config.Stack
	h.SetOnResolvedApplied(func(stack *config.Stack) {
		calls++
		if calls == 2 {
			second = stack
		}
	})
	for i := 0; i < 2; i++ {
		if err := os.WriteFile(path, []byte(noSecretBody("echo")), 0o644); err != nil {
			t.Fatal(err)
		}
		result, err := h.Reload(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		if !result.Success || result.Message != "no changes detected" {
			t.Fatalf("pass %d result = %#v", i+1, result)
		}
	}
	if calls != 2 || second == nil {
		t.Fatalf("callback calls = %d", calls)
	}
	// A no-changes pass publishes the fresh literal, not currentCfg. Compare
	// server content, not pointer identity.
	if !sameServers(second, loaded) || !sameServers(second, h.CurrentConfig()) {
		t.Fatalf("published = %#v current = %#v", second.MCPServers, h.CurrentConfig().MCPServers)
	}
}

func TestReload_LastSecretRemovedPublishesLiteral(t *testing.T) {
	path, loaded := writeSecretStack(t, secretStackBody("echo", false))
	startup := loaded.Clone()
	config.SubstituteSecretRefs(startup, map[string]string{"secret:fake/alpha": "secret-value"})
	h := NewHandler(path, loaded, mcp.NewGateway(), nil, 0, 0, nil, nil)
	h.SeedResolved(map[string]string{"secret:fake/alpha": "secret-value"}, nil)
	h.SeedResolvedStack(startup)
	calls := 0
	h.SetSecretResolverFactory(func(*config.Stack) secrets.StackResolver {
		calls++
		return &stubResolver{byRef: map[string]string{"secret:fake/alpha": "secret-value"}}
	})
	var published *config.Stack
	h.SetOnResolvedApplied(func(stack *config.Stack) { published = stack })
	body := "version: \"1\"\nname: demo\nmcp-servers:\n  - name: echo\n    command: [\"true\"]\n    env:\n      TOKEN: literal\n"
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	result, err := h.Reload(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if !result.Success {
		t.Fatalf("result = %#v", result)
	}
	if calls != 0 {
		t.Fatalf("resolver ran after the last secret reference was removed: %d", calls)
	}
	if published == nil || len(published.MCPServers) != 1 {
		t.Fatalf("published = %#v", published)
	}
	if published.MCPServers[0].Env["TOKEN"] != "literal" {
		t.Fatalf("TOKEN = %q", published.MCPServers[0].Env["TOKEN"])
	}
	if strings.Contains(published.MCPServers[0].Env["TOKEN"], "secret-value") {
		t.Fatal("published stack kept a resolved secret value")
	}
}

func TestRetrySecrets_RecoveryAfterNoSecretReloadPublishesAllServers(t *testing.T) {
	path, h, _ := newNoSecretHandler(t, noSecretBody("echo"))
	stub := &stubResolver{failures: map[string]error{"recovered": errString("secret fake/alpha: provider exited 1")}}
	// Replace the fail-on-call factory from newNoSecretHandler. The first
	// reload has no references, so the factory must not run.
	factoryCalls := 0
	h.SetSecretResolverFactory(func(*config.Stack) secrets.StackResolver {
		factoryCalls++
		return stub
	})
	var published *config.Stack
	h.SetOnResolvedApplied(func(stack *config.Stack) { published = stack })
	h.SetRegisterServerFunc(func(context.Context, config.MCPServer, []ReplicaRuntime, string) error {
		return nil
	})

	if err := os.WriteFile(path, []byte(noSecretBody("echo", "b")), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := h.Reload(context.Background()); err != nil {
		t.Fatal(err)
	}
	if factoryCalls != 0 || published == nil || !stackHasServer(published, "b") || !stackHasServer(published, "echo") {
		t.Fatalf("no-secret reload published %#v (factory calls %d)", published, factoryCalls)
	}

	// A description edit keeps the diff non-empty after the failed server is
	// excluded, so the literal (including that server) becomes currentCfg.
	// A ref-only add is a no-changes pass and would not retain the server.
	secretBody := "version: \"1\"\nname: demo\nsecrets:\n  providers:\n    - name: fake\n      type: exec\n      command: [\"echo\", \"{{path}}\"]\nmcp-servers:\n  - name: echo\n    description: note\n    command: [\"true\"]\n  - name: b\n    command: [\"true\"]\n  - name: recovered\n    command: [\"true\"]\n    env:\n      TOKEN: ${secret:fake/alpha}\n"
	if err := os.WriteFile(path, []byte(secretBody), 0o644); err != nil {
		t.Fatal(err)
	}
	result, err := h.Reload(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if result.Success || !strings.Contains(strings.Join(result.Errors, " "), "provider exited 1") {
		t.Fatalf("result = %#v", result)
	}

	stub.failures = nil
	stub.byRef = map[string]string{"secret:fake/alpha": "recovered-value"}
	recovered, still := h.RetrySecrets(context.Background())
	if len(recovered) != 1 || recovered[0] != "recovered" || len(still) != 0 {
		t.Fatalf("recovered=%v still=%v", recovered, still)
	}
	if published == nil {
		t.Fatal("recovery did not publish")
	}
	found := map[string]bool{}
	for _, srv := range published.MCPServers {
		found[srv.Name] = true
		if srv.Name == "recovered" && srv.Env["TOKEN"] != "recovered-value" {
			t.Fatalf("recovered TOKEN = %q", srv.Env["TOKEN"])
		}
	}
	for _, name := range []string{"echo", "b", "recovered"} {
		if !found[name] {
			t.Fatalf("recovery published %#v, missing %s", published.MCPServers, name)
		}
	}
}

func writeSecretStack(t *testing.T, body string) (string, *config.Stack) {
	t.Helper()
	dir := t.TempDir()
	path := filepath.Join(dir, "stack.yaml")
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	loaded, err := config.LoadStack(path)
	if err != nil {
		t.Fatal(err)
	}
	return path, loaded
}

func secretStackBody(name string, parked bool) string {
	enabled := ""
	if parked {
		enabled = "    enabled: false\n"
	}
	return "version: \"1\"\nname: demo\nsecrets:\n  providers:\n    - name: fake\n      type: exec\n      command: [\"echo\", \"{{path}}\"]\nmcp-servers:\n  - name: " + name + "\n" + enabled + "    command: [\"true\"]\n    env:\n      TOKEN: ${secret:fake/alpha}\n"
}

type errString string

func (e errString) Error() string { return string(e) }

func containsString(values []string, want string) bool {
	for _, value := range values {
		if value == want {
			return true
		}
	}
	return false
}

func newNoSecretHandler(t *testing.T, body string) (string, *Handler, *config.Stack) {
	t.Helper()
	path, loaded := writeSecretStack(t, body)
	h := NewHandler(path, loaded, mcp.NewGateway(), nil, 0, 0, nil, nil)
	h.SeedResolved(nil, nil)
	h.SeedResolvedStack(loaded)
	h.SetSecretResolverFactory(func(*config.Stack) secrets.StackResolver {
		t.Fatal("resolver ran for a stack with no secret references")
		return nil
	})
	return path, h, loaded
}

func noSecretBody(names ...string) string {
	var b strings.Builder
	b.WriteString("version: \"1\"\nname: demo\nmcp-servers:\n")
	for _, name := range names {
		b.WriteString("  - name: " + name + "\n    command: [\"true\"]\n")
	}
	return b.String()
}

func externalServer(name, url string) string {
	return "  - name: " + name + "\n    url: " + url + "\n"
}

func stackHasServer(stack *config.Stack, name string) bool {
	if stack == nil {
		return false
	}
	for _, srv := range stack.MCPServers {
		if srv.Name == name {
			return true
		}
	}
	return false
}

func serverNames(stack *config.Stack) []string {
	if stack == nil {
		return nil
	}
	names := make([]string, len(stack.MCPServers))
	for i, srv := range stack.MCPServers {
		names[i] = srv.Name
	}
	return names
}

func sameServers(a, b *config.Stack) bool {
	an, bn := serverNames(a), serverNames(b)
	if len(an) != len(bn) {
		return false
	}
	for i := range an {
		if an[i] != bn[i] {
			return false
		}
	}
	return true
}
