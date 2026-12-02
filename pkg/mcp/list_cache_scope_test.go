package mcp

import (
	"encoding/json"
	"net/http"
	"testing"
)

// TestListCacheScope_Handlers checks the stateless tools/list and
// server/discover stamps on the wire. Discovery rows put the override on
// the request URL so it has to travel through discoveryFromRequest and the
// derived context. Setting it on the context directly would hide a handler
// that passed r.Context() to the stamp.
func TestListCacheScope_Handlers(t *testing.T) {
	g := NewGateway()
	g.Router().AddClient(cacheMetaClient("a", EraStateless, 5000, CacheScopePublic, true))
	g.Router().AddClient(cacheMetaClient("b", EraStateless, 3000, CacheScopePublic, true))
	srv := NewStreamableHTTPServer(g, nil)

	tests := []struct {
		name  string
		query string
		group string
		want  string
	}{
		{name: "plain", want: CacheScopePublic},
		{name: "group", group: "g", want: CacheScopePrivate},
		{name: "discovery deferred", query: "discovery=deferred", want: CacheScopePrivate},
		{name: "discovery full", query: "discovery=full", want: CacheScopePrivate},
	}
	for _, method := range []string{"tools/list", "server/discover"} {
		for _, tc := range tests {
			t.Run(method+"/"+tc.name, func(t *testing.T) {
				r := statelessRequest(t, statelessBody(t, 1, method, nil))
				if tc.query != "" {
					r.URL.RawQuery = tc.query
				}
				if tc.group != "" {
					r = r.WithContext(WithGroup(r.Context(), tc.group))
				}
				w, resp := doStateless(t, srv, r)
				if w.Code != http.StatusOK || resp.Error != nil {
					t.Fatalf("status %d error %+v body %s", w.Code, resp.Error, w.Body.String())
				}
				var fields struct {
					TTLMs      *int64 `json:"ttlMs"`
					CacheScope string `json:"cacheScope"`
				}
				if err := json.Unmarshal(resp.Result, &fields); err != nil {
					t.Fatal(err)
				}
				if fields.TTLMs == nil || *fields.TTLMs != 3000 || fields.CacheScope != tc.want {
					t.Fatalf("cache = %v/%s, want 3000/%s", fields.TTLMs, fields.CacheScope, tc.want)
				}
			})
		}
	}
}
