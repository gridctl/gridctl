package mcpauth

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"golang.org/x/oauth2"

	"github.com/gridctl/gridctl/pkg/mcp"
)

func deny(w http.ResponseWriter, _ *http.Request) { http.Error(w, "test-A", http.StatusUnauthorized) }

func (f *retryFixture) put(t *testing.T, token *oauth2.Token) {
	t.Helper()
	g := f.g
	g.Token = token
	if err := f.b.store.PutGrant(g); err != nil {
		t.Fatal(err)
	}
}

func requireChallenge(t *testing.T, err error, status int) {
	t.Helper()
	var challenge *mcp.AuthRequiredError
	if !errors.As(err, &challenge) || challenge.Status != status || strings.Contains(err.Error()+challenge.Challenge, "test-") {
		t.Fatalf("wanted sanitized HTTP %d challenge: %v", status, err)
	}
}

func TestChallengeReplacement(t *testing.T) {
	t.Run("plain403", func(t *testing.T) {
		f := retrySetup(t, func(w http.ResponseWriter, _ *http.Request) {
			http.Error(w, "test-A", http.StatusForbidden)
		}, issueB)
		// Pre-negotiation ping treats a non-auth response as reachable.
		if err := f.client.Ping(t.Context()); err != nil {
			t.Fatal(err)
		}
		f.counts(t, 1, 0)
	})
	for _, code := range []string{"401", "insufficient_scope", "invalid_token", "other"} {
		for _, replace := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/replace=%t", code, replace), func(t *testing.T) {
				var f *retryFixture
				status := 403
				if code == "401" {
					status = 401
				}
				f = retrySetup(t, func(w http.ResponseWriter, r *http.Request) {
					if r.Header.Get("Authorization") == "Bearer test-B" {
						w.WriteHeader(200)
						writeJSON(w, map[string]any{"jsonrpc": "2.0", "id": 1, "result": map[string]any{}})
						return
					}
					if replace {
						g := f.g
						g.Token = &oauth2.Token{AccessToken: "test-B"}
						if err := f.b.store.PutGrant(g); err != nil {
							t.Error(err)
						}
					}
					if status == 403 {
						w.Header().Set("WWW-Authenticate", `Bearer error="`+code+`", error_description="test-R"`)
					}
					http.Error(w, "test-A", status)
				}, issueB)
				if status == 401 {
					f.put(t, &oauth2.Token{AccessToken: "test-A"})
				}
				err := f.client.Ping(t.Context())
				if replace {
					if err != nil {
						t.Fatal(err)
					}
					f.counts(t, 2, 0)
				} else {
					if status == 401 {
						var needs *mcp.NeedsAuthError
						if !errors.As(err, &needs) || !strings.Contains(err.Error(), "gridctl auth login s") || !errors.As(f.client.Ping(t.Context()), &needs) {
							t.Fatalf("login guidance: %v", err)
						}
					} else {
						requireChallenge(t, err, 403)
						if !strings.Contains(err.Error(), "scopes") {
							t.Fatal(err)
						}
					}
					f.counts(t, 1, 0)
				}
			})
		}
	}
}

func TestRefreshFailures(t *testing.T) {
	for _, code := range []string{"invalid_grant", "invalid_client", "test-R", "timeout", "write"} {
		for _, entry := range []string{"discover", "ready"} {
			t.Run(code+"/"+entry, func(t *testing.T) {
				var f *retryFixture
				var recoverNow atomic.Bool
				f = retrySetup(t, func(w http.ResponseWriter, r *http.Request) {
					if r.Header.Get("Authorization") == "Bearer test-B" {
						writeJSON(w, map[string]any{"jsonrpc": "2.0", "id": 1, "result": map[string]any{}})
						return
					}
					deny(w, r)
				}, func(w http.ResponseWriter, r *http.Request) {
					if recoverNow.Load() {
						issueB(w, r)
						return
					}
					switch code {
					case "timeout":
						<-r.Context().Done()
					case "write":
						if err := os.Mkdir(f.b.store.path()+".tmp", 0700); err != nil {
							t.Error(err)
						}
						issueB(w, r)
					default:
						status := 400
						if code == "test-R" {
							status = 503
						}
						w.WriteHeader(status)
						writeJSON(w, map[string]string{"error": code, "error_description": "test-A"})
					}
				})
				if code == "timeout" {
					f.b.httpClient.Timeout = 150 * time.Millisecond
				}
				now := time.Now()
				f.b.now = func() time.Time { return now }
				var err error
				if entry == "discover" {
					err = f.client.Reconnect(t.Context())
				} else {
					err = mcp.NewGateway().RegisterMCPServer(t.Context(), mcp.MCPServerConfig{Name: "s", Endpoint: f.g.Resource, Transport: mcp.TransportHTTP, HeaderSource: f.b.HeaderSource("s")})
				}
				var src *mcp.AuthSourceError
				if !errors.As(err, &src) || strings.Contains(err.Error(), "test-") {
					t.Fatalf("unsafe or missing source error: %v", err)
				}
				f.counts(t, 1, 1)
				g, found, readErr := f.b.store.Grant(f.g.Resource)
				if readErr != nil {
					t.Fatal(readErr)
				}
				state, _ := f.sink.last("s")
				var needs *mcp.NeedsAuthError
				if code == "invalid_grant" || code == "invalid_client" {
					if found || !errors.As(err, &needs) || state.Status != mcp.AuthStatusNeedsAuth || !errors.As(f.client.Ping(t.Context()), &needs) {
						t.Fatalf("terminal outcome: %v, %+v", err, state)
					}
					f.counts(t, 1, 1)
					return
				}
				if !found || g.Token.AccessToken != "test-A" || state.Status != mcp.AuthStatusAuthorized || errors.As(err, &needs) {
					t.Fatalf("lost original grant: %v", err)
				}
				if code == "write" {
					if err := os.Remove(f.b.store.path() + ".tmp"); err != nil {
						t.Fatal(err)
					}
				}
				requireChallenge(t, f.client.Ping(t.Context()), 401)
				f.counts(t, 2, 1)
				recoverNow.Store(true)
				now = now.Add(time.Minute)
				if err := f.client.Ping(t.Context()); err != nil {
					t.Fatal(err)
				}
				f.counts(t, 4, 2)
			})
		}
	}
}

func TestRejectionCooldown(t *testing.T) {
	var accept atomic.Bool
	var n atomic.Int32
	f := retrySetup(t, func(w http.ResponseWriter, r *http.Request) {
		if accept.Load() {
			writeJSON(w, map[string]any{"jsonrpc": "2.0", "id": 1, "result": map[string]any{}})
			return
		}
		deny(w, r)
	}, func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, map[string]string{"access_token": fmt.Sprintf("test-%d", n.Add(1))})
	})
	now := time.Now()
	f.b.now = func() time.Time { return now }
	ping := func() { t.Helper(); requireChallenge(t, f.client.Ping(t.Context()), 401) }
	for i, d := range []time.Duration{1, 2, 4, 8, 15, 15} {
		ping()
		if g, ok, err := f.b.store.Grant(f.g.Resource); err != nil || !ok || g.Token.RefreshToken != "test-R" {
			t.Fatal("lost unrotated refresh token")
		}
		now = now.Add(d*time.Minute - time.Second)
		ping()
		f.counts(t, 3*int32(i+1), int32(i+1))
		if st, _ := f.sink.last("s"); st.Status != mcp.AuthStatusAuthorized {
			t.Fatal(st)
		}
		now = now.Add(time.Second)
	}
	ping()
	accept.Store(true)
	if err := f.client.Ping(t.Context()); err != nil {
		t.Fatal(err)
	}
	accept.Store(false)
	ping()
	f.counts(t, 23, 8)
	f.put(t, &oauth2.Token{AccessToken: "replacement", RefreshToken: "new-R"})
	ping()
	f.counts(t, 25, 8)
	now = now.Add(time.Minute)
	ping()
	f.counts(t, 27, 9)
}

func TestStaleSuccessAndLoginReset(t *testing.T) {
	f := retrySetup(t, deny, issueB)
	src := f.b.HeaderSource("s").(mcp.AttemptSource)
	a, err := src.AuthAttempt(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	b, err := a.Outcome(t.Context(), 401, true)
	if err != nil || b == nil {
		t.Fatal("expected replay")
	}
	later, err := src.AuthAttempt(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := later.Outcome(t.Context(), 401, false); err != nil {
		t.Fatal(err)
	}
	for _, old := range []*mcp.AuthAttempt{a, b} {
		if _, err := old.Outcome(t.Context(), 200, false); err != nil {
			t.Fatal(err)
		}
	}
	requireChallenge(t, f.client.Ping(t.Context()), 401)
	f.counts(t, 1, 1)
	f.put(t, &oauth2.Token{AccessToken: "test-B", RefreshToken: "new"})
	f.b.dropSourceCaches(f.g.Resource)
	requireChallenge(t, f.client.Ping(t.Context()), 401)
	f.counts(t, 2, 2)
}

func TestChallengeAfterGrantChange(t *testing.T) {
	for _, change := range []string{"metadata", "eviction", "logout"} {
		t.Run(change, func(t *testing.T) {
			f := retrySetup(t, nil, issueB)
			src := f.b.HeaderSource("s").(mcp.AttemptSource)
			a, err := src.AuthAttempt(t.Context())
			if err != nil {
				t.Fatal(err)
			}
			switch change {
			case "metadata":
				f.put(t, &oauth2.Token{AccessToken: "test-A", RefreshToken: "changed"})
			case "eviction":
				f.b.dropSourceCaches(f.g.Resource)
				f.put(t, &oauth2.Token{AccessToken: "test-B"})
			case "logout":
				if err := f.b.Logout(t.Context(), "s"); err != nil {
					t.Fatal(err)
				}
			}
			next, err := a.Outcome(t.Context(), 401, true)
			if change == "logout" {
				var needs *mcp.NeedsAuthError
				if !errors.As(err, &needs) || next != nil {
					t.Fatalf("late rejection after logout: %v", err)
				}
				f.counts(t, 0, 0)
				return
			}
			if err != nil || next == nil || next.Value != "Bearer test-B" {
				t.Fatalf("missing replacement: %v", err)
			}
			if change == "metadata" {
				f.counts(t, 0, 1)
			} else {
				f.counts(t, 0, 0)
			}
		})
	}
}

func TestConcurrentAliasRefresh(t *testing.T) {
	start, release := make(chan struct{}), make(chan struct{})
	var once sync.Once
	f := retrySetup(t, nil, func(w http.ResponseWriter, r *http.Request) {
		once.Do(func() { close(start) })
		<-release
		issueB(w, r)
	})
	if err := f.b.Configure("alias", f.g.Resource, &mcp.ServerAuthConfig{ClientID: "public"}); err != nil {
		t.Fatal(err)
	}
	first, err := f.b.HeaderSource("s").(mcp.AttemptSource).AuthAttempt(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	second, err := f.b.HeaderSource("alias").(mcp.AttemptSource).AuthAttempt(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan bool, 2)
	reject := func(a *mcp.AuthAttempt) {
		next, err := a.Outcome(t.Context(), 401, true)
		done <- err == nil && next != nil && next.Value == "Bearer test-B"
	}
	go reject(first)
	<-start
	go reject(second)
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	_, _, err = f.b.HeaderSource("alias").AuthHeader(ctx)
	close(release)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("waiter ignored cancellation: %v", err)
	}
	for range 2 {
		if !<-done {
			t.Error("alias missed winner")
		}
	}
	f.counts(t, 0, 1)
}

func TestConditionalGrantMutation(t *testing.T) {
	f := retrySetup(t, nil, nil)
	original, ok, err := f.b.store.Grant(f.g.Resource)
	if err != nil || !ok {
		t.Fatal("missing original grant")
	}
	for _, field := range []string{"access", "refresh", "updated"} {
		old := original
		token := *original.Token
		old.Token = &token
		switch field {
		case "access":
			token.AccessToken += "changed"
		case "refresh":
			token.RefreshToken += "changed"
		case "updated":
			old.UpdatedAt = old.UpdatedAt.Add(time.Second)
		}
		for _, replacement := range []*oauth2.Token{nil, {AccessToken: "other"}} {
			if applied, err := f.b.store.commitRefresh(t.Context(), old, replacement); err != nil || applied {
				t.Fatalf("ignored changed %s: %v", field, err)
			}
		}
	}
	original.UpdatedAt = original.UpdatedAt.In(time.FixedZone("test", 3600))
	if applied, err := f.b.store.commitRefresh(t.Context(), original, &oauth2.Token{AccessToken: "new"}); err != nil || !applied {
		t.Fatalf("equal instant refused: %v", err)
	}
	g, ok, err := f.b.store.Grant(f.g.Resource)
	if err != nil || !ok || !g.UpdatedAt.After(original.UpdatedAt) || g.Token.AccessToken != "new" {
		t.Fatal("rotation did not update grant")
	}
}

func TestUnchangedBearerRotation(t *testing.T) {
	f := retrySetup(t, deny, func(w http.ResponseWriter, r *http.Request) {
		user, pass, ok := r.BasicAuth()
		if !ok || user != "private" || pass != "synthetic" || r.PostForm.Get("client_id") != "" {
			t.Error("expected confidential authentication")
		}
		writeJSON(w, map[string]string{"access_token": "test-A", "refresh_token": "rotated"})
	})
	if err := f.b.Configure("s", f.g.Resource, &mcp.ServerAuthConfig{ClientID: "private", ClientSecret: "synthetic"}); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		requireChallenge(t, f.client.Ping(t.Context()), 401)
	}
	f.counts(t, 2, 1)
	if g, ok, err := f.b.store.Grant(f.g.Resource); err != nil || !ok || g.Token.RefreshToken != "rotated" {
		t.Fatal("lost rotation")
	}
}

func TestDelayedRejection(t *testing.T) {
	for _, alias := range []string{"s", "alias"} {
		t.Run(alias, func(t *testing.T) {
			first, release := make(chan struct{}), make(chan struct{})
			var order atomic.Int32
			f := retrySetup(t, func(w http.ResponseWriter, r *http.Request) {
				if r.Header.Get("Authorization") == "Bearer test-A" {
					if order.Add(1) == 1 {
						close(first)
						<-release
					}
					deny(w, r)
					return
				}
				if r.Header.Get("Authorization") != "Bearer test-B" {
					t.Error("wrong replacement")
				}
				writeJSON(w, map[string]any{"jsonrpc": "2.0", "id": 1, "result": map[string]any{}})
			}, issueB)
			if err := f.b.Configure(alias, f.g.Resource, &mcp.ServerAuthConfig{ClientID: "public"}); err != nil {
				t.Fatal(err)
			}
			other := mcp.NewClient(alias, f.g.Resource)
			other.SetHeaderSource(f.b.HeaderSource(alias))
			done := make(chan error, 1)
			go func() { done <- other.Ping(t.Context()) }()
			<-first
			err := f.client.Ping(t.Context())
			close(release)
			if late := <-done; err != nil || late != nil {
				t.Fatalf("first %v, late %v", err, late)
			}
			f.counts(t, 4, 1)
		})
	}
}

func TestRefreshRace(t *testing.T) {
	for _, outcome := range []string{"success", "invalid_grant", "invalid_client"} {
		for _, action := range []string{"login", "logout", "cancel"} {
			t.Run(outcome+"/"+action, func(t *testing.T) {
				start, release := make(chan struct{}), make(chan struct{})
				f := retrySetup(t, func(w http.ResponseWriter, r *http.Request) {
					if r.Header.Get("Authorization") == "Bearer winner" {
						writeJSON(w, map[string]any{"jsonrpc": "2.0", "id": 1, "result": map[string]any{}})
						return
					}
					deny(w, r)
				}, func(w http.ResponseWriter, r *http.Request) {
					close(start)
					<-release
					if outcome == "success" {
						issueB(w, r)
					} else {
						writeOAuthError(w, outcome)
					}
				})
				ctx, cancel := context.WithCancel(t.Context())
				defer cancel()
				done := make(chan error, 1)
				go func() { done <- f.client.Ping(ctx) }()
				<-start
				switch action {
				case "login":
					f.put(t, &oauth2.Token{AccessToken: "winner"})
				case "logout":
					if err := f.b.Logout(t.Context(), "s"); err != nil {
						t.Error(err)
					}
				case "cancel":
					cancel()
				}
				close(release)
				err := <-done
				_, value, headerErr := f.b.HeaderSource("s").AuthHeader(t.Context())
				g, ok, readErr := f.b.store.Grant(f.g.Resource)
				if readErr != nil {
					t.Fatal(readErr)
				}
				if action == "login" {
					if err != nil || headerErr != nil || value != "Bearer winner" || !ok || g.Token.AccessToken != "winner" {
						t.Fatalf("lost winner: %v, %v", err, headerErr)
					}
					for _, st := range f.sink.states["s"] {
						if st.Status != mcp.AuthStatusAuthorized {
							t.Fatal(st)
						}
					}
					f.counts(t, 2, 1)
				} else {
					if err == nil {
						t.Fatal("unexpected success")
					}
					if action == "cancel" && outcome == "success" {
						if !ok || g.Token.AccessToken != "test-B" || value != "Bearer test-B" {
							t.Fatal("detached refresh lost")
						}
					} else if ok || headerErr == nil {
						t.Fatal("resurrected grant")
					}
					f.counts(t, 1, 1)
				}
			})
		}
	}
}

type retryFixture struct {
	b         *Broker
	sink      *recordingSink
	g         Grant
	exchanges atomic.Int32
	posts     atomic.Int32
	client    *mcp.Client
}

func retrySetup(t *testing.T, resource, exchange http.HandlerFunc) *retryFixture {
	t.Helper()
	b, store, sink := newTestBroker(t)
	f := &retryFixture{b: b, sink: sink}
	rs := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		f.posts.Add(1)
		resource(w, r)
	}))
	t.Cleanup(rs.Close)
	as := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		f.exchanges.Add(1)
		r.Body = http.MaxBytesReader(w, r.Body, 4096)
		if err := r.ParseForm(); err != nil {
			t.Error(err)
			return
		}
		if r.PostForm.Get("grant_type") != "refresh_token" || r.PostForm.Get("resource") != rs.URL+"/mcp" || r.PostForm.Get("refresh_token") == "" || r.PostForm.Get("scope") != "" {
			t.Error("bad refresh form")
		}
		if _, _, ok := r.BasicAuth(); !ok && r.PostForm.Get("client_id") != "public" {
			t.Error("missing client identity")
		}
		exchange(w, r)
	}))
	t.Cleanup(as.Close)
	f.g = Grant{Resource: rs.URL + "/mcp", Issuer: as.URL, TokenEndpoint: as.URL + "/token", Token: &oauth2.Token{AccessToken: "test-A", RefreshToken: "test-R"}}
	if err := store.PutGrant(f.g); err != nil {
		t.Fatal(err)
	}
	if err := b.Configure("s", f.g.Resource, &mcp.ServerAuthConfig{ClientID: "public"}); err != nil {
		t.Fatal(err)
	}
	f.client = mcp.NewClient("s", f.g.Resource)
	f.client.SetHeaderSource(b.HeaderSource("s"))
	return f
}

func issueB(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, map[string]string{"access_token": "test-B", "refresh_token": "test-R2"})
}

func (f *retryFixture) counts(t *testing.T, posts, exchanges int32) {
	t.Helper()
	if f.posts.Load() != posts || f.exchanges.Load() != exchanges {
		t.Fatalf("posts/exchanges = %d/%d, want %d/%d", f.posts.Load(), f.exchanges.Load(), posts, exchanges)
	}
}

func TestEarlyInvalidation(t *testing.T) {
	for _, expiry := range []time.Time{{}, time.Now().Add(time.Hour), time.Now().Add(time.Second), time.Now().Add(-time.Hour)} {
		t.Run(expiry.String(), func(t *testing.T) {
			f := retrySetup(t, nil, issueB)
			f.g.Token.Expiry = expiry
			if err := f.b.store.PutGrant(f.g); err != nil {
				t.Fatal(err)
			}
			src := f.b.HeaderSource("s")
			if tokenUsable(f.g.Token) {
				if _, v, err := src.AuthHeader(t.Context()); err != nil || v != "Bearer test-A" || !src.(mcp.TokenInvalidator).InvalidateToken() {
					t.Fatal("expected refreshable initial token")
				}
			}
			if _, v, err := src.AuthHeader(t.Context()); err != nil || v != "Bearer test-B" {
				t.Fatalf("missing renewed token: %v", err)
			}
			f.counts(t, 0, 1)
		})
	}
}

type deadlineSource struct {
	mcp.HeaderSource
	done chan (<-chan struct{})
}

func (s deadlineSource) AuthAttempt(ctx context.Context) (*mcp.AuthAttempt, error) {
	select {
	case s.done <- ctx.Done():
	default:
	}
	return s.HeaderSource.(mcp.AttemptSource).AuthAttempt(ctx)
}

func TestRejectedRPC(t *testing.T) {
	for _, entry := range []string{"register", "reconnect"} {
		for _, scenario := range []string{"recovered", "denied", "deadline"} {
			t.Run(entry+"/"+scenario, func(t *testing.T) {
				rejectBoth := scenario == "denied"
				done := make(chan (<-chan struct{}), 1)
				exchange := issueB
				if scenario == "deadline" {
					exchange = func(w http.ResponseWriter, r *http.Request) {
						<-(<-done)
						issueB(w, r)
					}
				}
				var mu sync.Mutex
				var calls []string
				var f *retryFixture
				f = retrySetup(t, func(w http.ResponseWriter, r *http.Request) {
					var rpc struct {
						ID     json.RawMessage
						Method string
					}
					if err := json.NewDecoder(r.Body).Decode(&rpc); err != nil {
						t.Error(err)
						return
					}
					mu.Lock()
					defer mu.Unlock()
					calls = append(calls, rpc.Method+":"+string(rpc.ID))
					if len(calls) == 1 {
						if r.Header.Get("Authorization") != "Bearer test-A" {
							t.Error("wrong first credential")
						}
					} else {
						g, ok, err := f.b.store.Grant(f.g.Resource)
						if err != nil || !ok || g.Token.RefreshToken != "test-R2" || r.Header.Get("Authorization") != "Bearer test-B" {
							t.Error("replacement not persisted before use")
						}
					}
					if len(calls) == 1 || rejectBoth {
						w.Header().Set("WWW-Authenticate", `Bearer error="invalid_token", error_description="test-R"`)
						http.Error(w, "test-A test-B", http.StatusUnauthorized)
						return
					}
					result := map[string]any{}
					switch rpc.Method {
					case "server/discover":
						result = map[string]any{"resultType": "complete", "supportedVersions": []string{mcp.StatelessProtocolVersion}, "capabilities": map[string]any{"tools": map[string]any{}}}
					case "tools/list":
						result["tools"] = []any{map[string]any{"name": "echo", "inputSchema": map[string]string{"type": "object"}}}
					case "ping":
					default:
						t.Errorf("unexpected %s", rpc.Method)
					}
					writeJSON(w, map[string]any{"jsonrpc": "2.0", "id": rpc.ID, "result": result})
				}, exchange)
				src := f.b.HeaderSource("s")
				if scenario == "deadline" {
					src = deadlineSource{src, done}
					f.client.SetHeaderSource(src)
				}
				var err error
				var tools []mcp.Tool
				if entry == "register" {
					gw := mcp.NewGateway()
					err = gw.RegisterMCPServer(t.Context(), mcp.MCPServerConfig{Name: "s", Transport: mcp.TransportHTTP, Endpoint: f.g.Resource, HeaderSource: src, PingTimeout: time.Second, ReadyTimeout: 10 * time.Second})
					tools, _ = gw.PinSurfaceTools("s")
				} else {
					err = f.client.Reconnect(t.Context())
					tools = f.client.Tools()
				}
				if rejectBoth {
					var challenge *mcp.AuthRequiredError
					if !errors.As(err, &challenge) || strings.Contains(err.Error()+challenge.Challenge, "test-") {
						t.Fatalf("unsafe or missing challenge: %v", err)
					}
					f.counts(t, 2, 1)
				} else {
					if err != nil || len(tools) != 1 {
						t.Fatalf("tools=%d, err=%v", len(tools), err)
					}
					if err := f.client.Ping(t.Context()); err != nil {
						t.Fatal(err)
					}
				}
				mu.Lock()
				defer mu.Unlock()
				if len(calls) < 2 || f.exchanges.Load() != 1 {
					t.Fatalf("RPCs %v", calls)
				}
				first, id, _ := strings.Cut(calls[0], ":")
				second, nextID, _ := strings.Cut(calls[1], ":")
				wantNewID := scenario == "deadline"
				if first != second || (id != nextID) != wantNewID {
					t.Fatalf("unexpected recovery RPCs %v", calls)
				}
			})
		}
	}
}
