package api

import (
	"crypto/rand"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"
	"testing/fstest"
)

func checkVaultHeadersAbsent(t *testing.T, h http.Header) {
	t.Helper()
	for _, name := range []string{"Deprecation", "Sunset", "Link", "Location"} {
		if h.Values(name) != nil {
			t.Errorf("unexpected %s header", name)
		}
	}
}

func TestRetiredVaultRoutes(t *testing.T) {
	cases := []struct{ method, suffix, body string }{
		{"GET", "", ""},
		{"GET", "/status", ""},
		{"GET", "/usage", ""},
		{"GET", "/sets", ""},
		{"GET", "/KEY", ""},
		{"POST", "", `{"key":"NEW","value":"created"}`},
		{"POST", "/import", `{"secrets":{"NEW":"imported"}}`},
		{"POST", "/unlock", `{"passphrase":"` + unlockSourcePass + `"}`},
		{"POST", "/lock", `{"passphrase":"` + unlockSourcePass + `"}`},
		{"POST", "/sets", `{"name":"other"}`},
		{"PUT", "/KEY", `{"value":"changed"}`},
		{"PUT", "/KEY/set", `{"set":"group"}`},
		{"DELETE", "/KEY", ""},
		{"DELETE", "/sets/group", ""},
		{"HEAD", "", ""},
		{"HEAD", "/KEY", ""},
		{"GET", "/", ""},
		{"GET", "/drift", ""},
		{"POST", "/relock", ""},
		{"PATCH", "/KEY", `{}`},
		{"GET", "/a/b/c", ""},
	}
	for _, mode := range []string{"api", "shell"} {
		t.Run(mode, func(t *testing.T) {
			server, store := setupVaultServer(t)
			if err := store.Set("KEY", "original"); err != nil {
				t.Fatal(err)
			}
			if err := store.Set("drift", "stored"); err != nil {
				t.Fatal(err)
			}
			if err := store.CreateSet("group"); err != nil {
				t.Fatal(err)
			}
			if mode == "shell" {
				server.staticFS = fstest.MapFS{"index.html": {Data: []byte("shell")}}
			}
			token := rand.Text()
			server.allowedOrigins = []string{"https://client.invalid"}
			server.SetAuth("bearer", token, "")
			handler := server.Handler()

			for _, tc := range cases {
				t.Run(tc.method+" "+tc.suffix, func(t *testing.T) {
					target, h := store, handler
					// Exercise session changes in states where they would succeed.
					if tc.suffix == "/unlock" || tc.suffix == "/relock" {
						session, encrypted := lockedVaultServer(t)
						session.staticFS = server.staticFS
						session.SetAuth("bearer", token, "")
						if tc.suffix == "/relock" {
							if err := encrypted.Unlock(unlockSourcePass); err != nil {
								t.Fatal(err)
							}
						}
						target, h = encrypted, session.Handler()
					}
					locked, encrypted := target.IsLocked(), target.IsEncrypted()
					vars, sets := target.List(), target.ListSets()
					body := strings.NewReader(tc.body)
					req := loopbackRequest(tc.method, "/api/vault"+tc.suffix+"?probe=untrusted", body)
					req.Header.Set("Authorization", "Bearer "+token)
					w := httptest.NewRecorder()
					h.ServeHTTP(w, req)
					if w.Code != http.StatusGone || w.Header().Get("Content-Type") != "application/json" {
						t.Errorf("status %d, want 410 with application/json", w.Code)
					}
					checkVaultHeadersAbsent(t, w.Header())
					const want = `{"error":"/api/vault was removed in v1.0.0-rc.12; use /api/var"}`
					if tc.method != "HEAD" && strings.TrimSpace(w.Body.String()) != want {
						t.Error("expected only the fixed retirement error")
					}
					if body.Len() != len(tc.body) {
						t.Error("retired route read request body")
					}
					if target.IsLocked() != locked || target.IsEncrypted() != encrypted ||
						!reflect.DeepEqual(target.List(), vars) || !reflect.DeepEqual(target.ListSets(), sets) {
						t.Fatal("retired route changed variable store")
					}
				})
			}
			for _, tc := range []struct {
				method, host string
				status       int
			}{
				{"GET", "127.0.0.1", http.StatusUnauthorized},
				{"GET", "foreign.invalid", http.StatusForbidden},
				{"OPTIONS", "127.0.0.1", http.StatusOK},
			} {
				req := loopbackRequest(tc.method, "/api/vault/status", nil)
				req.Host = tc.host
				req.Header.Set("Origin", "https://client.invalid")
				w := httptest.NewRecorder()
				handler.ServeHTTP(w, req)
				if w.Header().Get("Access-Control-Allow-Origin") != "https://client.invalid" {
					t.Error("missing allowed origin")
				}
				if w.Code != tc.status {
					t.Errorf("%s host %s: got %d, want %d", tc.method, tc.host, w.Code, tc.status)
				}
			}
			for _, path := range []string{"/vault", "/api/vaulted"} {
				req := loopbackRequest("GET", path, nil)
				req.Header.Set("Authorization", "Bearer "+token)
				w := httptest.NewRecorder()
				handler.ServeHTTP(w, req)
				if mode == "shell" {
					if w.Code != http.StatusOK || w.Body.String() != "shell" {
						t.Errorf("%s did not serve the shell", path)
					}
				} else if w.Code != http.StatusNotFound {
					t.Errorf("%s: got %d, want 404", path, w.Code)
				}
			}
		})
	}
}
