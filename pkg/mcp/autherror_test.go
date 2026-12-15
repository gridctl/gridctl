package mcp

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gridctl/gridctl/pkg/jsonrpc"
)

type observedSource struct {
	invalidations, outcomes atomic.Int32
}

func (*observedSource) AuthHeader(context.Context) (string, string, error) {
	return "Authorization", "Bearer synthetic", nil
}

func (s *observedSource) InvalidateToken() bool {
	s.invalidations.Add(1)
	return true
}

func (s *observedSource) AuthAttempt(ctx context.Context) (*AuthAttempt, error) {
	name, value, err := s.AuthHeader(ctx)
	return &AuthAttempt{Name: name, Value: value, Outcome: func(context.Context, int, bool) (*AuthAttempt, error) {
		s.outcomes.Add(1)
		return nil, nil
	}}, err
}

func TestAuthOutcomeRPCOnly(t *testing.T) {
	var posts atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer synthetic" {
			t.Error("missing authentication")
		}
		posts.Add(1)
		http.Error(w, "synthetic", http.StatusUnauthorized)
	}))
	defer server.Close()
	c := NewClient("s", server.URL)
	src := &observedSource{}
	c.SetHeaderSource(src)
	if err := c.replyToServer(t.Context(), jsonrpc.Response{JSONRPC: "2.0"}); err == nil || strings.Contains(err.Error(), "synthetic") {
		t.Fatalf("reply: %v", err)
	}
	if _, err := c.openListen(t.Context(), listenKinds{}); err == nil || strings.Contains(err.Error(), "synthetic") {
		t.Fatalf("listen: %v", err)
	}
	if posts.Load() != 2 || src.invalidations.Load() != 0 || src.outcomes.Load() != 0 {
		t.Fatal("listen or reply attempted recovery")
	}
	err := c.Ping(t.Context())
	if err == nil || posts.Load() != 3 || src.outcomes.Load() != 1 || src.invalidations.Load() != 0 {
		t.Fatal("RPC did not use attempt outcome")
	}
	g := NewGateway()
	g.SetServerAuthState("s", ServerAuthState{Status: AuthStatusAuthorized})
	g.RecordRegistrationFailure("s", err)
	for _, st := range g.Status() {
		if st.Name == "s" && st.RegistrationFailed && strings.Contains(st.HealthError, "401") && !strings.Contains(st.HealthError, "stack.yaml") && !strings.Contains(st.HealthError, "synthetic") {
			return
		}
	}
	t.Fatalf("missing managed failure: %+v", g.Status())
}

func newChallengeServer(t *testing.T, status int, challenge string) *httptest.Server {
	t.Helper()
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if challenge != "" {
			w.Header().Set("WWW-Authenticate", challenge)
		}
		w.WriteHeader(status)
		_, _ = w.Write([]byte("denied"))
	}))
}

func TestSendHTTP_TypedAuthError(t *testing.T) {
	challenge := `Bearer resource_metadata="https://mcp.example.com/.well-known/oauth-protected-resource"`
	ts := newChallengeServer(t, http.StatusUnauthorized, challenge)
	defer ts.Close()

	c := NewClient("test", ts.URL)
	err := c.Initialize(context.Background())
	if err == nil {
		t.Fatal("expected error from 401")
	}

	var authErr *AuthRequiredError
	if !errors.As(err, &authErr) {
		t.Fatalf("expected AuthRequiredError, got %T: %v", err, err)
	}
	if authErr.Status != http.StatusUnauthorized {
		t.Errorf("Status = %d, want 401", authErr.Status)
	}
	if authErr.Challenge != challenge {
		t.Errorf("Challenge = %q, want %q", authErr.Challenge, challenge)
	}
}

func TestSendHTTP_Plain403StaysGeneric(t *testing.T) {
	ts := newChallengeServer(t, http.StatusForbidden, "")
	defer ts.Close()

	c := NewClient("test", ts.URL)
	err := c.Initialize(context.Background())
	if err == nil {
		t.Fatal("expected error from 403")
	}
	var authErr *AuthRequiredError
	if errors.As(err, &authErr) {
		t.Fatalf("plain 403 without a challenge must not be an AuthRequiredError: %v", err)
	}
}

func TestManagedPlain403(t *testing.T) {
	var posts atomic.Int32
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		posts.Add(1)
		http.Error(w, `{"jsonrpc":"2.0","id":1,"error":{"code":-32601,"message":"synthetic","data":"synthetic"}}`, http.StatusForbidden)
	}))
	defer ts.Close()
	c := NewClient("test", ts.URL)
	src := &observedSource{}
	c.SetHeaderSource(src)
	err := c.call(t.Context(), "ping", nil, nil)
	var status *HTTPStatusError
	var challenge *AuthRequiredError
	if errors.As(err, &challenge) || !errors.As(err, &status) || status.Status != http.StatusForbidden ||
		status.RPCErr == nil || status.RPCErr.Code != jsonrpc.MethodNotFound ||
		strings.Contains(err.Error()+status.RPCErr.Error()+string(status.RPCErr.Data), "synthetic") {
		t.Fatalf("expected sanitized plain denial with RPC code: %v", err)
	}
	if posts.Load() != 1 || src.outcomes.Load() != 0 || src.invalidations.Load() != 0 {
		t.Fatal("plain denial triggered auth recovery")
	}
}

func TestPing_AuthChallengeSurfaces(t *testing.T) {
	ts := newChallengeServer(t, http.StatusUnauthorized, "Bearer")
	defer ts.Close()

	// With credentials configured, a 401 ping means the credential is
	// missing or rejected and must surface as a typed auth error.
	c := NewClient("test", ts.URL)
	c.SetHeaderSource(NewStaticHeaderSource("Authorization", "Bearer wrong"))
	err := c.Ping(context.Background())
	var authErr *AuthRequiredError
	if !errors.As(err, &authErr) {
		t.Fatalf("expected AuthRequiredError from ping, got %v", err)
	}
}

func TestPing_NoCredentialsIgnoresChallenge(t *testing.T) {
	ts := newChallengeServer(t, http.StatusUnauthorized, "Bearer")
	defer ts.Close()

	// Without configured credentials the long-standing behavior holds:
	// any completed response counts as reachable, even a 401 (some
	// proxies 401 bare GETs while authenticated POST traffic works).
	c := NewClient("test", ts.URL)
	if err := c.Ping(context.Background()); err != nil {
		t.Fatalf("credential-less ping must ignore auth challenges, got %v", err)
	}
}

func TestPing_NonAuthStatusStillPasses(t *testing.T) {
	ts := newChallengeServer(t, http.StatusMethodNotAllowed, "")
	defer ts.Close()

	c := NewClient("test", ts.URL)
	if err := c.Ping(context.Background()); err != nil {
		t.Fatalf("Ping must ignore non-auth statuses, got %v", err)
	}
}

func TestWaitForHTTPServer_AuthChallengeAbortsEarly(t *testing.T) {
	ts := newChallengeServer(t, http.StatusUnauthorized, "Bearer")
	defer ts.Close()

	g := NewGateway()
	c := NewClient("test", ts.URL)
	c.SetHeaderSource(NewStaticHeaderSource("Authorization", "Bearer wrong"))

	start := time.Now()
	err := g.waitForHTTPServer(context.Background(), c, 30*time.Second)
	elapsed := time.Since(start)

	var authErr *AuthRequiredError
	if !errors.As(err, &authErr) {
		t.Fatalf("expected AuthRequiredError, got %v", err)
	}
	if elapsed > 10*time.Second {
		t.Fatalf("expected early abort, waited %s", elapsed)
	}
}

func TestRecordRegistrationFailure_AuthErrorBecomesNeedsAuth(t *testing.T) {
	g := NewGateway()

	// NeedsAuthError comes from the broker: the server has an OAuth auth
	// block and no grant, so 'gridctl auth login' is the actionable fix.
	g.RecordRegistrationFailure("notion", &NeedsAuthError{Server: "notion"})

	st, ok := g.ServerAuthState("notion")
	if !ok || st.Status != AuthStatusNeedsAuth {
		t.Fatalf("expected needs_auth state, got %+v (ok=%v)", st, ok)
	}

	statuses := g.Status()
	var found *MCPServerStatus
	for i := range statuses {
		if statuses[i].Name == "notion" {
			found = &statuses[i]
		}
	}
	if found == nil {
		t.Fatal("needs-auth server missing from Status()")
	}
	if found.RegistrationFailed {
		t.Error("needs-auth server must not report RegistrationFailed")
	}
	if found.Healthy != nil {
		t.Error("needs-auth server must not report a health verdict")
	}
	if found.AuthStatus != AuthStatusNeedsAuth {
		t.Errorf("AuthStatus = %q, want %q", found.AuthStatus, AuthStatusNeedsAuth)
	}
	if found.External || found.LocalProcess || found.SSH || found.OpenAPI || found.Transport != "" || found.Endpoint != "" {
		t.Errorf("needs-auth row with no kind source must stay unlabeled, got %+v", found)
	}
}

func TestRecordRegistrationFailure_RawChallengeStaysFailure(t *testing.T) {
	g := NewGateway()

	// A raw 401 challenge from a server the broker does not manage (wrong
	// static bearer token, or no auth block) must stay a registration
	// failure: auth login would dead-end. The message names the config fix.
	g.RecordRegistrationFailure("github", &AuthRequiredError{Status: 401, Challenge: "Bearer"})

	if _, ok := g.ServerAuthState("github"); ok {
		t.Fatal("raw challenge must not create broker auth state")
	}
	var found bool
	for _, st := range g.Status() {
		if st.Name == "github" {
			found = true
			if !st.RegistrationFailed {
				t.Error("raw challenge must report RegistrationFailed")
			}
			if !strings.Contains(st.HealthError, "auth: {type: oauth}") {
				t.Errorf("failure message must name the stack.yaml fix, got %q", st.HealthError)
			}
		}
	}
	if !found {
		t.Fatal("failed server missing from Status()")
	}
}

func TestUnregisterClearsAuthState(t *testing.T) {
	g := NewGateway()
	g.SetServerAuthState("gone", ServerAuthState{Status: AuthStatusNeedsAuth})
	g.UnregisterMCPServer("gone")
	if _, ok := g.ServerAuthState("gone"); ok {
		t.Fatal("unregister must clear auth state (ghost needs-auth row)")
	}
}

func TestRecordRegistrationFailure_NonAuthStillFails(t *testing.T) {
	g := NewGateway()
	g.RecordRegistrationFailure("broken", errors.New("connection refused"))

	if _, ok := g.ServerAuthState("broken"); ok {
		t.Fatal("non-auth failure must not create auth state")
	}
	statuses := g.Status()
	for _, st := range statuses {
		if st.Name == "broken" && !st.RegistrationFailed {
			t.Error("non-auth failure must report RegistrationFailed")
		}
	}
}

func TestServerAuthStateLifecycle(t *testing.T) {
	g := NewGateway()
	expiry := time.Now().Add(time.Hour)
	g.SetServerAuthState("s", ServerAuthState{Status: AuthStatusAuthorized, Issuer: "https://as.example.com", Expiry: &expiry})

	st, ok := g.ServerAuthState("s")
	if !ok || st.Status != AuthStatusAuthorized || st.Issuer != "https://as.example.com" {
		t.Fatalf("unexpected state: %+v (ok=%v)", st, ok)
	}

	g.ClearServerAuthState("s")
	if _, ok := g.ServerAuthState("s"); ok {
		t.Fatal("state not cleared")
	}
}
