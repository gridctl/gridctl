package mcpauth

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"golang.org/x/oauth2"

	"github.com/gridctl/gridctl/pkg/mcp"
)

// refreshTimeout bounds one refresh round trip. Refresh runs under its own
// deadline, detached from the caller's (a health ping's 5s budget must not
// cancel a legitimate refresh midway).
const refreshTimeout = 30 * time.Second

// expirySkew refreshes slightly before nominal expiry so a token never
// dies mid-request.
const expirySkew = 30 * time.Second

// grantSource resolves server-specific credentials for a shared resource.
type grantSource struct {
	broker *Broker
	server string

	// resourceOverride binds the source to a raw resource instead of a
	// configured server name (the probe path).
	resourceOverride string
}

// Aliases and probes share the cache, exchange, and rejection history.
// The mutex is released during the exchange so login and logout can win.
type resourceTokens struct {
	mu                 sync.Mutex
	flight             chan struct{}
	token              *oauth2.Token
	force              bool
	delay              time.Duration
	until              time.Time
	sequence, observed uint64 // ignore older outcomes after a newer verdict or cache reset
}

func (r *resourceTokens) reset(tok *oauth2.Token) {
	r.token, r.force = tok, false
	r.delay, r.until = 0, time.Time{}
	r.observed = r.sequence
}

func (r *resourceTokens) failed(now time.Time) {
	if !now.Before(r.until) {
		r.delay = min(15*time.Minute, max(time.Minute, 2*r.delay))
		r.until = now.Add(r.delay)
	}
}

func (s *grantSource) AuthHeader(ctx context.Context) (string, string, error) {
	a, err := s.AuthAttempt(ctx)
	if err != nil {
		return "", "", err
	}
	return a.Name, a.Value, nil
}

// InvalidateToken supports direct callers without falsifying expiry.
func (s *grantSource) InvalidateToken() bool {
	cfg, ok := s.broker.configFor(s)
	if !ok {
		return false
	}
	r := s.broker.tokensFor(cfg.Resource)
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.token == nil || r.token.RefreshToken == "" {
		r.reset(nil)
		return false
	}
	r.force = true
	return true
}

func (s *grantSource) AuthAttempt(ctx context.Context) (*mcp.AuthAttempt, error) {
	cfg, ok := s.broker.configFor(s)
	if !ok {
		return nil, &mcp.NeedsAuthError{Server: s.server}
	}
	return s.selectAttempt(ctx, cfg, nil)
}

type rejection struct {
	bearer   string
	sequence uint64
	status   int
	retry    bool
}

func (s *grantSource) attempt(cfg serverConfig, r *resourceTokens) *mcp.AuthAttempt {
	r.sequence++
	seq, bearer := r.sequence, r.token.AccessToken
	outcome := func(ctx context.Context, status int, retry bool) (*mcp.AuthAttempt, error) {
		if status/100 == 2 {
			r.mu.Lock()
			if seq > r.observed && r.token != nil && r.token.AccessToken == bearer {
				r.delay, r.until, r.observed = 0, time.Time{}, seq
			}
			r.mu.Unlock()
			return nil, nil
		}
		return s.selectAttempt(ctx, cfg, &rejection{bearer, seq, status, retry})
	}
	return &mcp.AuthAttempt{Name: "Authorization", Value: "Bearer " + bearer, Outcome: outcome}
}

func (s *grantSource) selectAttempt(ctx context.Context, cfg serverConfig, rejected *rejection) (*mcp.AuthAttempt, error) {
	r := s.broker.tokensFor(cfg.Resource)
	r.mu.Lock()
	defer r.mu.Unlock()
	for r.flight != nil {
		done := r.flight
		r.mu.Unlock()
		select {
		case <-done:
		case <-ctx.Done():
		}
		r.mu.Lock()
		if err := ctx.Err(); err != nil {
			return nil, err
		}
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if rejected == nil && !r.force && tokenUsable(r.token) {
		return s.attempt(cfg, r), nil
	}

	// Always consult storage after a challenge, even for non-expiring
	// credentials. Only a different bearer can justify a replay.
	grant, found, err := s.broker.store.Grant(cfg.Resource)
	if err != nil || !found || grant.Token == nil {
		r.reset(nil)
		if rejected != nil && (!rejected.retry || rejected.status == http.StatusForbidden) {
			return nil, nil
		}
		return nil, &mcp.NeedsAuthError{Server: s.server}
	}
	s.broker.redactToken(grant.Token)
	if r.token == nil || r.token.AccessToken != grant.Token.AccessToken {
		r.reset(grant.Token)
	} else {
		r.token = grant.Token
	}
	if rejected != nil {
		if rejected.bearer != grant.Token.AccessToken {
			if rejected.retry && tokenUsable(grant.Token) {
				return s.attempt(cfg, r), nil
			}
			return nil, nil
		}
		if rejected.status == http.StatusForbidden || rejected.sequence <= r.observed {
			return nil, nil
		}
		r.observed = rejected.sequence
		if !rejected.retry {
			r.failed(s.broker.now())
			return nil, nil
		}
		if s.broker.now().Before(r.until) {
			return nil, nil
		}
	} else if !r.force && tokenUsable(grant.Token) {
		return s.attempt(cfg, r), nil
	}
	if grant.Token.RefreshToken == "" {
		r.force = true
		s.broker.markNeedsAuth(s.server, "access token expired or rejected and no refresh token was granted")
		return nil, &mcp.NeedsAuthError{Server: s.server}
	}

	return s.renew(ctx, cfg, r, grant, rejected != nil)
}

// renew runs with r.mu held except during the detached exchange. Waiters
// recheck the current bearer after the result has been committed.
func (s *grantSource) renew(ctx context.Context, cfg serverConfig, r *resourceTokens, grant Grant, replay bool) (*mcp.AuthAttempt, error) {
	forced := replay || r.force
	r.force = false
	r.flight = make(chan struct{})
	r.mu.Unlock()
	tok, err := s.refresh(ctx, grant)
	r.mu.Lock()
	close(r.flight)
	r.flight = nil
	if err == nil || errors.Is(err, errRejectedGrant) {
		applied, writeErr := s.broker.store.commitRefresh(context.WithoutCancel(ctx), grant, tok)
		switch {
		case writeErr != nil:
			err = errors.New("cannot persist authorization change; retry later")
		case !applied:
			// Even a terminal denial applies only to the old grant.
			r.reset(nil)
			winner, ok, readErr := s.broker.store.Grant(cfg.Resource)
			if readErr != nil {
				return nil, errors.New("cannot reread authorization; retry later")
			}
			if !ok || winner.Token == nil {
				return nil, &mcp.NeedsAuthError{Server: s.server}
			}
			s.broker.redactToken(winner.Token)
			if !tokenUsable(winner.Token) {
				return nil, errors.New("authorization changed during refresh; retry later")
			}
			tok, err = winner.Token, nil
		case tok == nil:
			err = &mcp.NeedsAuthError{Server: s.server}
		}
	}
	if err != nil {
		var needs *mcp.NeedsAuthError
		if errors.As(err, &needs) {
			r.reset(nil)
			s.broker.markNeedsAuth(s.server, "authorization unavailable; run login again")
		} else if forced && r.token != nil && r.token.AccessToken == grant.Token.AccessToken {
			r.failed(s.broker.now())
		}
		return nil, err
	}
	// Carry the delay across our own rotation until the resource accepts
	// it. Ordinary expiry renewal and external replacements start fresh.
	delay := r.delay
	r.reset(tok)
	if forced {
		r.delay = delay
		if tok.AccessToken == grant.Token.AccessToken {
			r.failed(s.broker.now())
			if !replay {
				return nil, errors.New("refresh returned the rejected credential; retry later")
			}
			return nil, nil
		}
	}
	return s.attempt(cfg, r), nil
}

// tokenUsable reports whether a token can be sent now: non-empty and not
// within the skew window of expiry (zero expiry means non-expiring).
func tokenUsable(t *oauth2.Token) bool {
	if t == nil || t.AccessToken == "" {
		return false
	}
	if t.Expiry.IsZero() {
		return true
	}
	return time.Until(t.Expiry) > expirySkew
}

// tokenResponse is the RFC 6749 token endpoint response shape.
type tokenResponse struct {
	AccessToken  string `json:"access_token"`
	TokenType    string `json:"token_type"`
	ExpiresIn    int64  `json:"expires_in"`
	RefreshToken string `json:"refresh_token"`
	Scope        string `json:"scope"`
	Error        string `json:"error"`
	ErrorDesc    string `json:"error_description"`
}

var errRejectedGrant = errors.New("refresh grant rejected")

// refresh performs a refresh-token grant by hand. x/oauth2's TokenSource
// cannot attach per-request parameters, and RFC 8707 requires the resource
// indicator on token requests too. The caller commits the outcome.
func (s *grantSource) refresh(ctx context.Context, grant Grant) (*oauth2.Token, error) {
	// Refresh gets its own deadline, detached from the caller's.
	rctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), refreshTimeout)
	defer cancel()

	creds := s.broker.clientCredsForGrant(grant, s.server)
	if creds.ClientID == "" {
		return nil, &mcp.NeedsAuthError{Server: s.server}
	}

	form := url.Values{
		"grant_type":    {"refresh_token"},
		"refresh_token": {grant.Token.RefreshToken},
		"resource":      {grant.Resource},
	}
	if creds.ClientSecret == "" {
		form.Set("client_id", creds.ClientID)
	}

	req, err := http.NewRequestWithContext(rctx, http.MethodPost, grant.TokenEndpoint, strings.NewReader(form.Encode()))
	if err != nil {
		return nil, errors.New("cannot construct token refresh request")
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	if creds.ClientSecret != "" {
		req.SetBasicAuth(url.QueryEscape(creds.ClientID), url.QueryEscape(creds.ClientSecret))
	}

	resp, err := s.broker.httpClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("token refresh unavailable for %s; retry later", s.server)
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return nil, errors.New("cannot read token refresh response; retry later")
	}

	var tr tokenResponse
	if err := json.Unmarshal(body, &tr); err != nil {
		return nil, fmt.Errorf("invalid token refresh response for %s: HTTP %d; retry later", s.server, resp.StatusCode)
	}

	if tr.Error != "" || resp.StatusCode/100 != 2 {
		if tr.Error == "invalid_grant" || tr.Error == "invalid_client" {
			return nil, errRejectedGrant
		}
		return nil, fmt.Errorf("token refresh failed for %s: HTTP %d; retry later", s.server, resp.StatusCode)
	}
	if tr.AccessToken == "" {
		return nil, fmt.Errorf("token refresh for %s returned no access token; retry later", s.server)
	}

	tok := &oauth2.Token{
		AccessToken:  tr.AccessToken,
		TokenType:    tr.TokenType,
		RefreshToken: tr.RefreshToken,
	}
	if tok.RefreshToken == "" {
		tok.RefreshToken = grant.Token.RefreshToken // server did not rotate
	}
	if tr.ExpiresIn > 0 {
		tok.Expiry = time.Now().Add(time.Duration(tr.ExpiresIn) * time.Second)
	}

	s.broker.redactToken(tok)

	return tok, nil
}

// clientCredsForGrant resolves the client credentials used for refresh and
// revocation: the server's static config when set, else the issuer's
// stored registration.
func (b *Broker) clientCredsForGrant(grant Grant, server string) ClientRegistration {
	b.mu.Lock()
	cfg, ok := b.servers[server]
	b.mu.Unlock()
	if ok && cfg.ClientID != "" {
		return ClientRegistration{Issuer: grant.Issuer, ClientID: cfg.ClientID, ClientSecret: cfg.Secret}
	}
	if reg, found, err := b.store.Registration(grant.Issuer); err == nil && found {
		return reg
	}
	return ClientRegistration{}
}
