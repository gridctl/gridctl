package mcp

import (
	"bytes"
	"encoding/json"
	"log/slog"
	"strings"
	"testing"
)

func TestGateway_StrippedCapabilities(t *testing.T) {
	var logs bytes.Buffer
	g := NewGateway()
	g.SetLogger(slog.New(slog.NewTextHandler(&logs, &slog.HandlerOptions{Level: slog.LevelWarn})))
	g.SetServerMeta(MCPServerConfig{Name: "echo", Transport: TransportHTTP})

	g.recordStrippedCapabilities("echo", []string{
		"experimental",
		"extensions/" + TasksExtensionID,
	})
	g.recordStrippedCapabilities("echo", []string{
		"experimental",
		"extensions/" + TasksExtensionID,
	})

	st := statusFor(g, "echo")
	if st == nil {
		t.Fatal("server missing from status")
	}
	if st.Initialized {
		t.Fatal("fixture has no live replica; status must still list the strips")
	}
	want := []string{"experimental", "extensions/" + TasksExtensionID}
	if strings.Join(st.StrippedClientCapabilities, ",") != strings.Join(want, ",") {
		t.Fatalf("stripped = %v, want %v", st.StrippedClientCapabilities, want)
	}
	if count := strings.Count(logs.String(), strippedCapabilityLogMessage); count != 2 {
		t.Fatalf("warn lines = %d, want 2 (one per new name):\n%s", count, logs.String())
	}
	if !strings.Contains(logs.String(), "server=echo") || !strings.Contains(logs.String(), "capability=experimental") {
		t.Fatalf("log missing attributes:\n%s", logs.String())
	}

	// A rebuilt replica reports the same names again. The store is not
	// cleared by that path, and the Warn line is not repeated.
	before := logs.Len()
	g.recordStrippedCapabilities("echo", []string{"experimental"})
	if logs.Len() != before {
		t.Fatalf("repeat logged again:\n%s", logs.String()[before:])
	}
	if strings.Join(statusFor(g, "echo").StrippedClientCapabilities, ",") != strings.Join(want, ",") {
		t.Fatal("replica report dropped stored names")
	}

	g.UnregisterMCPServer("echo")
	g.SetServerMeta(MCPServerConfig{Name: "echo", Transport: TransportHTTP})
	again := statusFor(g, "echo")
	if again == nil {
		t.Fatal("server missing after re-add")
	}
	if again.StrippedClientCapabilities != nil {
		t.Fatalf("unregister left %v", again.StrippedClientCapabilities)
	}
	raw, err := json.Marshal(again)
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(raw, []byte("strippedClientCapabilities")) {
		t.Fatalf("empty field was emitted: %s", raw)
	}
}

func TestGateway_StrippedCapabilitiesBounds(t *testing.T) {
	var logs bytes.Buffer
	g := NewGateway()
	g.SetLogger(slog.New(slog.NewTextHandler(&logs, &slog.HandlerOptions{Level: slog.LevelWarn})))
	g.SetServerMeta(MCPServerConfig{Name: "echo"})
	g.SetServerMeta(MCPServerConfig{Name: "full"})

	long := strings.Repeat("a", 200)
	g.recordStrippedCapabilities("echo", []string{long, "has\ncontrol"})
	st := statusFor(g, "echo")
	if len(st.StrippedClientCapabilities) != 1 || st.StrippedClientCapabilities[0] != invalidStripName {
		t.Fatalf("invalid names = %v", st.StrippedClientCapabilities)
	}
	if strings.Contains(logs.String(), long) || strings.Contains(logs.String(), "has\ncontrol") {
		t.Fatalf("log carried raw name:\n%s", logs.String())
	}
	if strings.Count(logs.String(), strippedCapabilityLogMessage) != 1 {
		t.Fatalf("invalid-name warns = %d, want 1:\n%s", strings.Count(logs.String(), strippedCapabilityLogMessage), logs.String())
	}

	names := make([]string, 0, maxStrippedCapabilityNames+1)
	for i := 1; i <= maxStrippedCapabilityNames+1; i++ {
		names = append(names, "cap-"+twoDigits(i))
	}
	g.recordStrippedCapabilities("full", names)
	st = statusFor(g, "full")
	if len(st.StrippedClientCapabilities) != maxStrippedCapabilityNames+1 {
		t.Fatalf("len = %d, want %d names plus %s: %v", len(st.StrippedClientCapabilities), maxStrippedCapabilityNames, moreStripName, st.StrippedClientCapabilities)
	}
	joined := strings.Join(st.StrippedClientCapabilities, ",")
	if !strings.Contains(joined, moreStripName) {
		t.Fatalf("missing %s: %v", moreStripName, st.StrippedClientCapabilities)
	}
	if strings.Contains(joined, "cap-33") {
		t.Fatalf("33rd name was stored: %v", st.StrippedClientCapabilities)
	}
	prev := append([]string(nil), st.StrippedClientCapabilities...)
	for i := 1; i < len(prev); i++ {
		if prev[i-1] > prev[i] {
			t.Fatalf("not sorted: %v", prev)
		}
	}
	before := logs.Len()
	g.recordStrippedCapabilities("full", []string{"cap-34"})
	if logs.Len() != before {
		t.Fatalf("overflow repeat logged:\n%s", logs.String()[before:])
	}
	if strings.Join(statusFor(g, "full").StrippedClientCapabilities, ",") != strings.Join(prev, ",") {
		t.Fatal("overflow repeat changed the list")
	}
}

func TestGateway_StrippedCapabilitiesStaleEpoch(t *testing.T) {
	var logs bytes.Buffer
	g := NewGateway()
	g.SetLogger(slog.New(slog.NewTextHandler(&logs, &slog.HandlerOptions{Level: slog.LevelWarn})))
	g.SetServerMeta(MCPServerConfig{Name: "echo"})

	epoch := g.stripEpochFor("echo")
	g.recordStrippedForEpoch("echo", epoch, []string{"experimental"})
	if statusFor(g, "echo") == nil || len(statusFor(g, "echo").StrippedClientCapabilities) != 1 {
		t.Fatal("current epoch did not record")
	}

	g.UnregisterMCPServer("echo")
	before := logs.Len()
	g.recordStrippedForEpoch("echo", epoch, []string{
		"experimental",
		"extensions/" + TasksExtensionID,
	})
	if logs.Len() != before {
		t.Fatalf("stale epoch logged:\n%s", logs.String()[before:])
	}
	g.SetServerMeta(MCPServerConfig{Name: "echo"})
	if st := statusFor(g, "echo"); st != nil && st.StrippedClientCapabilities != nil {
		t.Fatalf("stale report recreated %v", st.StrippedClientCapabilities)
	}

	fresh := g.stripEpochFor("echo")
	if fresh == epoch {
		t.Fatal("unregister reused the strip epoch")
	}
	g.recordStrippedForEpoch("echo", epoch, []string{"experimental"})
	g.recordStrippedForEpoch("echo", fresh, []string{"extensions/other"})
	st := statusFor(g, "echo")
	if st == nil || strings.Join(st.StrippedClientCapabilities, ",") != "extensions/other" {
		t.Fatalf("stripped = %v", st.StrippedClientCapabilities)
	}
	if strings.Contains(logs.String()[before:], "capability=experimental") {
		t.Fatalf("stale name was logged after unregister:\n%s", logs.String()[before:])
	}
}

func twoDigits(n int) string {
	if n < 10 {
		return "0" + string(rune('0'+n))
	}
	return string(rune('0'+n/10)) + string(rune('0'+n%10))
}
