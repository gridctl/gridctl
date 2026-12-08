package secreport

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/gridctl/gridctl/pkg/pins"
)

const olderSchemeLimitation = "Older hash schemes do not cover title, annotations, execution, or the pinned _meta keys; unprefixed hashes also do not cover outputSchema."

func pinServerJSON(hashes ...string) string {
	var tools []string
	for i, h := range hashes {
		name := string(rune('a' + i))
		tools = append(tools, `"`+name+`": {"hash": "`+h+`", "name": "`+name+`", "pinned_at": "2026-01-01T00:00:00Z"}`)
	}
	return `{"server_hash": "x", "pinned_at": "2026-01-01T00:00:00Z", "last_verified_at": "2026-01-01T00:00:00Z",
	  "tool_count": ` + string(rune('0'+len(hashes))) + `, "status": "pinned", "tools": {` + strings.Join(tools, ",") + `}}`
}

func TestSchemeCheck_H3IsCurrent(t *testing.T) {
	h3 := "h3:" + strings.Repeat("a", 64)
	h2 := "h2:" + strings.Repeat("b", 64)
	legacy := strings.Repeat("c", 64)
	body := `{"version": "3", "stack": "demo", "created_at": "2026-01-01T00:00:00Z", "servers": {
	  "current": ` + pinServerJSON(h3, h3) + `,
	  "h2only": ` + pinServerJSON(h2, h2) + `,
	  "mixedh2": ` + pinServerJSON(h3, h2) + `,
	  "mixedlegacy": ` + pinServerJSON(h3, legacy) + `}}`
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "demo.json"), []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	ps := pins.NewWithPath(dir, "demo")
	if err := ps.Load(); err != nil {
		t.Fatal(err)
	}
	view := PinViewFromStore(ps, true, &ScanDeclView{Enabled: true})
	servers := []ServerView{}
	for _, n := range []string{"current", "h2only", "mixedh2", "mixedlegacy"} {
		servers = append(servers, ServerView{Name: n, Kind: "container"})
	}
	report := Assemble(time.Now().UTC(), Inputs{
		Source: SourceIdentity{Kind: SourceFile, Display: "stack.yaml"},
		Stack:  &StackView{Name: "demo", Servers: servers, Gateway: &GatewayDeclView{}, SetMembers: map[string][]string{}},
		Pins:   view,
	})
	want := map[string]struct{ outcome, reason string }{
		"pin.schema.scheme.current":     {OutcomePass, "scheme_current"},
		"pin.schema.scheme.h2only":      {OutcomeWarn, "scheme_legacy"},
		"pin.schema.scheme.mixedh2":     {OutcomeWarn, "scheme_mixed"},
		"pin.schema.scheme.mixedlegacy": {OutcomeWarn, "scheme_mixed"},
	}
	seen := 0
	for _, c := range report.Checks {
		w, ok := want[c.ID]
		if !ok {
			continue
		}
		seen++
		if c.Predicate != PredPinScheme || c.Outcome != w.outcome || c.ReasonCode != w.reason {
			t.Errorf("%s: predicate=%s outcome=%s reason=%s, want %s %s", c.ID, c.Predicate, c.Outcome, c.ReasonCode, w.outcome, w.reason)
		}
		hasLimitation := slices.Contains(c.Limitations, olderSchemeLimitation)
		if (w.outcome == OutcomeWarn) != hasLimitation {
			t.Errorf("%s: limitations = %v", c.ID, c.Limitations)
		}
	}
	if seen != len(want) {
		t.Fatalf("saw %d scheme checks, want %d", seen, len(want))
	}
	if !knownLimitation(olderSchemeLimitation) {
		t.Error("limitation missing from the allowlist; snapshots would drop it")
	}
}
