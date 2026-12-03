package mcp

import (
	"context"
	"encoding/json"
	"errors"
	"net/http/httptest"
	"sync"
	"testing"
	"time"
)

// needsAuthHeader fails before any dial, the way the broker does when a
// server has an OAuth block and no usable grant.
type needsAuthHeader struct{ server string }

func (h needsAuthHeader) AuthHeader(context.Context) (string, string, error) {
	return "", "", &NeedsAuthError{Server: h.server}
}

func TestGateway_ExpectedRegistration_StatusRow(t *testing.T) {
	g := NewGateway()
	if got := g.AwaitingRegistration(); got == nil || len(got) != 0 {
		t.Fatalf("AwaitingRegistration() = %#v, want empty non-nil slice", got)
	}

	g.ExpectRegistration(
		ExpectedRegistration{Name: ""},
		ExpectedRegistration{Name: "zeta", External: true},
		ExpectedRegistration{Name: "echo", LocalProcess: true},
	)
	if got := g.AwaitingRegistration(); len(got) != 2 || got[0] != "echo" || got[1] != "zeta" {
		t.Fatalf("AwaitingRegistration() = %v, want [echo zeta]", got)
	}

	var row MCPServerStatus
	found := false
	for _, status := range g.Status() {
		if status.Name == "echo" {
			row = status
			found = true
		}
	}
	if !found {
		t.Fatal("Status() missing awaiting row echo")
	}
	if row.Initialized {
		t.Error("Initialized = true, want false")
	}
	if row.RegistrationFailed {
		t.Error("RegistrationFailed = true, want false")
	}
	if row.Healthy != nil {
		t.Errorf("Healthy = %v, want nil", *row.Healthy)
	}
	if !row.LocalProcess || row.External || row.SSH || row.OpenAPI || row.A2A {
		t.Errorf("kind flags = %+v, want LocalProcess only", row)
	}
	if row.Tools == nil || len(row.Tools) != 0 {
		t.Errorf("Tools = %#v, want empty non-nil slice", row.Tools)
	}

	// A name already in serverMeta keeps that row. The awaiting copy must
	// not add a second one.
	g.SetServerMeta(MCPServerConfig{Name: "echo", Transport: TransportHTTP})
	echoRows := 0
	for _, status := range g.Status() {
		if status.Name == "echo" {
			echoRows++
		}
	}
	if echoRows != 1 {
		t.Fatalf("Status() echo rows = %d, want 1", echoRows)
	}
}

func TestGateway_ExpectedRegistration_FailureDoesNotResolve(t *testing.T) {
	g := NewGateway()
	g.ExpectRegistration(ExpectedRegistration{Name: "echo", LocalProcess: true})

	g.RecordRegistrationFailure("echo", errors.New("boom"))
	g.RecordRegistrationFailure("echo", &NeedsAuthError{Server: "echo"})
	g.ClearRegistrationFailure("echo")

	if got := g.AwaitingRegistration(); len(got) != 1 || got[0] != "echo" {
		t.Fatalf("AwaitingRegistration() = %v, want [echo]", got)
	}
}

func TestGateway_ExpectedRegistration_ResolveAndUnregister(t *testing.T) {
	g := NewGateway()
	g.ExpectRegistration(ExpectedRegistration{Name: "echo", LocalProcess: true})
	g.ResolveExpectedRegistration("echo")
	if got := g.AwaitingRegistration(); len(got) != 0 {
		t.Fatalf("after resolve, awaiting = %v", got)
	}

	g.ExpectRegistration(ExpectedRegistration{Name: "echo", LocalProcess: true})
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	start := time.Now()
	if err := g.UnregisterMCPServerContext(ctx, "echo"); err != nil {
		t.Fatalf("UnregisterMCPServerContext: %v", err)
	}
	if elapsed := time.Since(start); elapsed > time.Second {
		t.Fatalf("unregister blocked for %s while a declaration was outstanding", elapsed)
	}
	if got := g.AwaitingRegistration(); len(got) != 0 {
		t.Fatalf("after UnregisterMCPServerContext, awaiting = %v", got)
	}

	g.ExpectRegistration(ExpectedRegistration{Name: "echo", LocalProcess: true})
	g.UnregisterMCPServer("echo")
	if got := g.AwaitingRegistration(); len(got) != 0 {
		t.Fatalf("after UnregisterMCPServer, awaiting = %v", got)
	}
}

func TestGateway_ExpectedRegistration_RegisterClears(t *testing.T) {
	srv := httptest.NewServer(pendingTestMCPHandler())
	defer srv.Close()

	g := NewGateway()
	g.ExpectRegistration(ExpectedRegistration{Name: "echo", External: true, Transport: TransportHTTP})
	cfg := MCPServerConfig{
		Name:               "echo",
		Transport:          TransportHTTP,
		Endpoint:           srv.URL,
		External:           true,
		ReadyTimeout:       2 * time.Second,
		ProtocolGeneration: GenerationHandshake,
	}
	if err := g.RegisterMCPReplicaSet(context.Background(), "echo", ReplicaPolicyRoundRobin, []MCPServerConfig{cfg}); err != nil {
		t.Fatalf("RegisterMCPReplicaSet: %v", err)
	}
	t.Cleanup(func() { g.UnregisterMCPServer("echo") })
	if got := g.AwaitingRegistration(); len(got) != 0 {
		t.Fatalf("successful registration left awaiting %v", got)
	}
}

func TestGateway_ExpectedRegistration_RedeclarationReplacesFlags(t *testing.T) {
	g := NewGateway()
	// A leftover registration-time kind record must not supply A2A, or
	// an endpoint, for the transient awaiting row. That record is filled
	// only by RegisterMCPReplicaSet, which runs after this declaration.
	g.pendingMu.Lock()
	g.registrationKinds = map[string]registrationKind{
		"echo": {
			ExpectedRegistration: ExpectedRegistration{A2A: true},
			Endpoint:             "http://agent.example/rpc",
		},
	}
	g.pendingMu.Unlock()

	g.ExpectRegistration(ExpectedRegistration{Name: "echo", LocalProcess: true, Transport: TransportStdio})
	g.ExpectRegistration(ExpectedRegistration{Name: "echo", External: true, Transport: TransportSSE})

	var row MCPServerStatus
	for _, status := range g.Status() {
		if status.Name == "echo" {
			row = status
		}
	}
	if row.Name != "echo" {
		t.Fatal("Status() missing redeclared echo")
	}
	if !row.External || row.LocalProcess || row.A2A || row.Transport != TransportSSE || row.Endpoint != "" {
		t.Errorf("row = %+v, want External transport sse, A2A false, and no endpoint", row)
	}
}

func TestNeedsAuthKind_AfterResolvedDeclaration(t *testing.T) {
	g := NewGateway()
	const endpoint = "http://127.0.0.1:1/mcp"
	g.ExpectRegistration(ExpectedRegistration{Name: "notion", External: true, Transport: TransportSSE})
	cfg := MCPServerConfig{
		Name:         "notion",
		Transport:    TransportSSE,
		Endpoint:     endpoint,
		External:     true,
		HeaderSource: needsAuthHeader{server: "notion"},
		ReadyTimeout: 2 * time.Second,
	}
	err := g.RegisterMCPReplicaSet(context.Background(), "notion", ReplicaPolicyRoundRobin, []MCPServerConfig{cfg})
	if err == nil {
		t.Fatal("expected registration to fail before authorization")
	}
	var needs *NeedsAuthError
	if !errors.As(err, &needs) {
		t.Fatalf("registration error = %v, want NeedsAuthError", err)
	}
	g.RecordRegistrationFailure("notion", err)
	g.ResolveExpectedRegistration("notion")
	if got := g.AwaitingRegistration(); len(got) != 0 {
		t.Fatalf("declaration still awaiting: %v", got)
	}

	row, n := statusByName(g, "notion")
	if n != 1 {
		t.Fatalf("Status() notion rows = %d, want 1", n)
	}
	if !row.External || row.Transport != TransportSSE || row.Endpoint != endpoint {
		t.Fatalf("kind = external:%v transport:%q endpoint:%q, want external sse %s", row.External, row.Transport, row.Endpoint, endpoint)
	}
	if row.LocalProcess || row.SSH || row.OpenAPI || row.A2A {
		t.Fatalf("unexpected kind flags: %+v", row)
	}
	if row.AuthStatus != AuthStatusNeedsAuth || row.RegistrationFailed || row.Healthy != nil || row.Initialized {
		t.Fatalf("needs-auth flags = auth:%q failed:%v healthy:%v initialized:%v", row.AuthStatus, row.RegistrationFailed, row.Healthy, row.Initialized)
	}

	raw, err := json.Marshal(row)
	if err != nil {
		t.Fatal(err)
	}
	var decoded map[string]any
	if err := json.Unmarshal(raw, &decoded); err != nil {
		t.Fatal(err)
	}
	if decoded["external"] != true || decoded["transport"] != string(TransportSSE) || decoded["endpoint"] != endpoint {
		t.Fatalf("status JSON kind = %s", raw)
	}
	if _, ok := decoded["registrationFailed"]; ok {
		t.Fatalf("registrationFailed must stay omitted, json = %s", raw)
	}
}

func TestNeedsAuthKind_DeclarationShadowsRicherRow(t *testing.T) {
	g := NewGateway()
	g.ExpectRegistration(ExpectedRegistration{Name: "notion", External: true})
	g.SetServerAuthState("notion", ServerAuthState{Status: AuthStatusNeedsAuth})

	row, n := statusByName(g, "notion")
	if n != 1 {
		t.Fatalf("Status() notion rows = %d, want 1", n)
	}
	if !row.External || row.LocalProcess || row.SSH || row.OpenAPI || row.A2A {
		t.Fatalf("kind flags = %+v, want External only", row)
	}
	if row.AuthStatus != AuthStatusNeedsAuth || row.Healthy != nil || row.RegistrationFailed {
		t.Fatalf("auth row = %+v", row)
	}
}

func TestNeedsAuthKind_NewerDeclarationIgnoresRecord(t *testing.T) {
	g := NewGateway()
	g.pendingMu.Lock()
	g.registrationKinds["notion"] = registrationKind{
		ExpectedRegistration: ExpectedRegistration{External: true, Transport: TransportSSE},
		Endpoint:             "http://notion.example/mcp",
	}
	g.pendingMu.Unlock()
	g.ExpectRegistration(ExpectedRegistration{Name: "notion", LocalProcess: true, Transport: TransportStdio})
	g.SetServerAuthState("notion", ServerAuthState{Status: AuthStatusNeedsAuth})

	row, n := statusByName(g, "notion")
	if n != 1 {
		t.Fatalf("Status() notion rows = %d, want 1", n)
	}
	if !row.LocalProcess || row.External || row.A2A || row.Transport != TransportStdio || row.Endpoint != "" {
		t.Fatalf("row = %+v, want local-process stdio and nothing from the record", row)
	}
}

func TestNeedsAuthKind_AgreeingDeclarationTakesRecordEndpoint(t *testing.T) {
	g := NewGateway()
	const endpoint = "http://notion.example/mcp"
	g.pendingMu.Lock()
	g.registrationKinds["notion"] = registrationKind{
		ExpectedRegistration: ExpectedRegistration{External: true, Transport: TransportSSE},
		Endpoint:             endpoint,
	}
	g.pendingMu.Unlock()
	g.ExpectRegistration(ExpectedRegistration{Name: "notion", External: true})
	g.SetServerAuthState("notion", ServerAuthState{Status: AuthStatusNeedsAuth, Issuer: "https://as.example"})

	row, n := statusByName(g, "notion")
	if n != 1 {
		t.Fatalf("Status() notion rows = %d, want 1", n)
	}
	if !row.External || row.LocalProcess || row.SSH || row.OpenAPI || row.A2A {
		t.Fatalf("kind flags = %+v, want External only", row)
	}
	if row.Transport != TransportSSE || row.Endpoint != endpoint {
		t.Fatalf("transport = %q endpoint = %q, want sse %s", row.Transport, row.Endpoint, endpoint)
	}
	if row.AuthIssuer != "https://as.example" || row.AuthStatus != AuthStatusNeedsAuth {
		t.Fatalf("auth fields = status:%q issuer:%q", row.AuthStatus, row.AuthIssuer)
	}
}

func TestNeedsAuthKind_UnregisterDropsRecord(t *testing.T) {
	g := NewGateway()
	const endpoint = "http://127.0.0.1:1/mcp"
	cfg := MCPServerConfig{
		Name:         "notion",
		Transport:    TransportSSE,
		Endpoint:     endpoint,
		External:     true,
		HeaderSource: needsAuthHeader{server: "notion"},
		ReadyTimeout: 2 * time.Second,
	}
	err := g.RegisterMCPReplicaSet(context.Background(), "notion", ReplicaPolicyRoundRobin, []MCPServerConfig{cfg})
	if err == nil {
		t.Fatal("expected registration to fail before authorization")
	}
	g.RecordRegistrationFailure("notion", err)
	g.ResolveExpectedRegistration("notion")

	g.UnregisterMCPServer("notion")
	if _, n := statusByName(g, "notion"); n != 0 {
		t.Fatalf("unregister left %d notion rows", n)
	}
	g.pendingMu.Lock()
	_, kept := g.registrationKinds["notion"]
	g.pendingMu.Unlock()
	if kept {
		t.Fatal("unregister left a kind record")
	}

	g.SetServerAuthState("notion", ServerAuthState{Status: AuthStatusNeedsAuth})
	row, n := statusByName(g, "notion")
	if n != 1 {
		t.Fatalf("Status() notion rows = %d, want 1", n)
	}
	if row.External || row.LocalProcess || row.SSH || row.OpenAPI || row.A2A || row.Transport != "" || row.Endpoint != "" {
		t.Fatalf("stale kind on unlabeled row: %+v", row)
	}
}

func TestNeedsAuthKind_RegisteredServerKeepsMeta(t *testing.T) {
	g := NewGateway()
	g.SetServerMeta(MCPServerConfig{
		Name:      "notion",
		Transport: TransportHTTP,
		Endpoint:  "https://notion.example/mcp",
		External:  true,
	})
	g.SetServerAuthState("notion", ServerAuthState{Status: AuthStatusNeedsAuth})

	row, n := statusByName(g, "notion")
	if n != 1 {
		t.Fatalf("Status() notion rows = %d, want 1", n)
	}
	if !row.External || row.Transport != TransportHTTP || row.Endpoint != "https://notion.example/mcp" {
		t.Fatalf("registered needs-auth row = %+v", row)
	}
	if row.AuthStatus != AuthStatusNeedsAuth {
		t.Fatalf("AuthStatus = %q", row.AuthStatus)
	}
}

func TestNeedsAuthKind_RestartAfterLostGrant(t *testing.T) {
	g := NewGateway()
	const endpoint = "http://127.0.0.1:1/mcp"
	g.SetServerMeta(MCPServerConfig{
		Name:         "notion",
		Transport:    TransportSSE,
		Endpoint:     endpoint,
		External:     true,
		HeaderSource: needsAuthHeader{server: "notion"},
		ReadyTimeout: 2 * time.Second,
	})

	if err := g.RestartMCPServer(context.Background(), "notion"); err == nil {
		t.Fatal("expected restart without a grant to fail")
	}
	row, n := statusByName(g, "notion")
	if n != 1 {
		t.Fatalf("Status() notion rows = %d, want 1", n)
	}
	if !row.External || row.Transport != TransportSSE || row.Endpoint != endpoint {
		t.Fatalf("restarted row = %+v, want external sse %s", row, endpoint)
	}
	if row.AuthStatus != AuthStatusNeedsAuth || row.RegistrationFailed || row.Healthy != nil || row.Initialized {
		t.Fatalf("restarted flags = %+v", row)
	}
}

func TestNeedsAuthKind_RecordSuppliesDeclaredKind(t *testing.T) {
	cases := []registrationKind{
		{ExpectedRegistration: ExpectedRegistration{Name: "external", External: true, Transport: TransportSSE}, Endpoint: "http://ext.example/mcp"},
		{ExpectedRegistration: ExpectedRegistration{Name: "local-process", LocalProcess: true, Transport: TransportStdio}},
		{ExpectedRegistration: ExpectedRegistration{Name: "ssh", SSH: true}},
		{ExpectedRegistration: ExpectedRegistration{Name: "openapi", OpenAPI: true, Transport: TransportHTTP}, Endpoint: "http://openapi.example/spec"},
		{ExpectedRegistration: ExpectedRegistration{Name: "a2a", A2A: true}},
	}
	for _, rec := range cases {
		t.Run(rec.Name, func(t *testing.T) {
			name := "srv"
			g := NewGateway()
			g.pendingMu.Lock()
			g.registrationKinds[name] = rec
			g.pendingMu.Unlock()
			g.SetServerAuthState(name, ServerAuthState{Status: AuthStatusAuthorized})

			row, n := statusByName(g, name)
			if n != 1 {
				t.Fatalf("rows = %d, want 1", n)
			}
			if row.External != rec.External || row.LocalProcess != rec.LocalProcess || row.SSH != rec.SSH || row.OpenAPI != rec.OpenAPI || row.A2A != rec.A2A {
				t.Fatalf("flags = %+v, want %+v", row, rec)
			}
			if row.Transport != rec.Transport || row.Endpoint != rec.Endpoint {
				t.Fatalf("transport = %q endpoint = %q, want %q %q", row.Transport, row.Endpoint, rec.Transport, rec.Endpoint)
			}
			if row.AuthStatus != AuthStatusAuthorized || row.RegistrationFailed || row.Healthy != nil {
				t.Fatalf("auth row = %+v", row)
			}
		})
	}
}

func TestNeedsAuthKind_A2AEndpointStaysBlank(t *testing.T) {
	g := NewGateway()
	err := g.RegisterMCPServer(context.Background(), MCPServerConfig{
		Name:     "agent",
		A2A:      true,
		Endpoint: "http://agent.example/rpc",
	})
	if err == nil {
		t.Fatal("expected A2A registration to fail without configuration")
	}
	g.SetServerAuthState("agent", ServerAuthState{Status: AuthStatusNeedsAuth})
	// Drop the failure row so the auth-state row is the one Status emits.
	g.ClearRegistrationFailure("agent")

	row, n := statusByName(g, "agent")
	if n != 1 {
		t.Fatalf("Status() agent rows = %d, want 1", n)
	}
	if !row.A2A || row.Endpoint != "" || row.External || row.RegistrationFailed || row.AuthStatus != AuthStatusNeedsAuth {
		t.Fatalf("A2A needs-auth row = %+v, want A2A with a blank endpoint", row)
	}
}

func TestRegistrationFailure_KindRecordLabelsFailedRow(t *testing.T) {
	g := NewGateway()
	g.pendingMu.Lock()
	g.registrationKinds["broken"] = registrationKind{
		ExpectedRegistration: ExpectedRegistration{External: true, Transport: TransportSSE},
		Endpoint:             "http://example.test/mcp",
	}
	g.pendingMu.Unlock()
	g.RecordRegistrationFailure("broken", errors.New("boom"))
	// A failure before RegisterMCPReplicaSet writes the record has no kind.
	g.RecordRegistrationFailure("early", errors.New("image pull failed"))

	row, n := statusByName(g, "broken")
	if n != 1 {
		t.Fatalf("rows = %d, want 1", n)
	}
	if !row.RegistrationFailed || !row.External || row.LocalProcess || row.SSH || row.OpenAPI || row.A2A ||
		row.Transport != TransportSSE || row.Endpoint != "http://example.test/mcp" ||
		row.Healthy == nil || *row.Healthy {
		t.Fatalf("failed row = %+v, want external sse with the retained endpoint", row)
	}

	early, n := statusByName(g, "early")
	if n != 1 {
		t.Fatalf("early rows = %d, want 1", n)
	}
	if !early.RegistrationFailed || early.External || early.Transport != "" || early.Endpoint != "" || early.A2A || early.Healthy == nil || *early.Healthy {
		t.Fatalf("failed row = %+v, want unlabeled RegistrationFailed", early)
	}
}

func TestRegisterMCPReplicaSet_EmptyConfigsDropKind(t *testing.T) {
	g := NewGateway()
	g.pendingMu.Lock()
	g.registrationKinds["notion"] = registrationKind{ExpectedRegistration: ExpectedRegistration{External: true}}
	g.pendingMu.Unlock()

	err := g.RegisterMCPReplicaSet(context.Background(), "notion", ReplicaPolicyRoundRobin, nil)
	if err == nil {
		t.Fatal("expected error for empty configs")
	}
	g.pendingMu.Lock()
	_, kept := g.registrationKinds["notion"]
	g.pendingMu.Unlock()
	if kept {
		t.Fatal("empty registration must drop the kind record")
	}
}

// TestStatus_RegistrationKindSnapshotNoRace fails under -race if Status
// reads registrationKinds outside pendingMu. RegisterMCPReplicaSet and
// UnregisterMCPServer write that map under the same lock.
func TestStatus_RegistrationKindSnapshotNoRace(t *testing.T) {
	g := NewGateway()
	ctx := context.Background()
	stop := make(chan struct{})
	var wg sync.WaitGroup
	wg.Add(2)
	go func() {
		defer wg.Done()
		for {
			select {
			case <-stop:
				return
			default:
			}
			g.pendingMu.Lock()
			g.registrationKinds["notion"] = registrationKind{
				ExpectedRegistration: ExpectedRegistration{Name: "notion", External: true, Transport: TransportSSE},
				Endpoint:             "http://127.0.0.1:1",
			}
			g.pendingMu.Unlock()
			_ = g.RegisterMCPReplicaSet(ctx, "notion", ReplicaPolicyRoundRobin, nil)
			g.UnregisterMCPServer("notion")
		}
	}()
	go func() {
		defer wg.Done()
		for {
			select {
			case <-stop:
				return
			default:
			}
			_ = g.Status()
		}
	}()
	time.Sleep(150 * time.Millisecond)
	close(stop)
	wg.Wait()
}

func statusByName(g *Gateway, name string) (MCPServerStatus, int) {
	var row MCPServerStatus
	n := 0
	for _, status := range g.Status() {
		if status.Name == name {
			row = status
			n++
		}
	}
	return row, n
}
