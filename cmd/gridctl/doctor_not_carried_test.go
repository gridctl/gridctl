package main

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strconv"
	"strings"
	"testing"

	"github.com/gridctl/gridctl/pkg/state"
)

func TestCheckNotCarried_RowsAndJSON(t *testing.T) {
	t.Setenv(state.HomeEnv, t.TempDir())
	t.Setenv(gatewayTokenEnv, "")

	daily := serveNotCarried(t, []mcpServerAPI{
		{
			Name: "legacy",
			NotCarried: []mcpNotCarriedAPI{
				{ID: "server_requests", Label: "server-initiated requests (elicitation, sampling, roots)", Basis: "generation"},
				{ID: "progress", Label: "progress notifications (token withheld, notifications not relayed)", Basis: "protocol"},
			},
		},
		{
			Name: "github",
			NotCarried: []mcpNotCarriedAPI{
				{ID: "skills", Label: "skills (declared, not relayed)", Basis: "declared"},
				{ID: "extension", Label: "extension com.example/uploads (declared, not relayed)", Basis: "declared", Extension: "com.example/uploads"},
				{ID: "progress", Label: "progress notifications (token withheld, notifications not relayed)", Basis: "protocol"},
			},
		},
		{Name: "openapi"},
	})
	saveRunningStack(t, "daily", daily)

	var checks []doctorCheck
	rows := checkNotCarried(context.Background(), &checks)
	if len(checks) != 2 || len(rows) != 2 {
		t.Fatalf("checks=%+v rows=%+v", checks, rows)
	}
	if checks[0].ID != "mcp.not_carried" || checks[0].Status != doctorStatusInfo {
		t.Fatalf("first check = %+v", checks[0])
	}
	if checks[0].Message != "daily/legacy: server-initiated requests (elicitation, sampling, roots), progress notifications (token withheld, notifications not relayed)" {
		t.Fatalf("message = %q", checks[0].Message)
	}
	if checks[1].Message != "daily/github: skills (declared, not relayed), extension com.example/uploads (declared, not relayed), progress notifications (token withheld, notifications not relayed)" {
		t.Fatalf("message = %q", checks[1].Message)
	}
	if rows[1].Stack != "daily" || rows[1].Server != "github" || rows[1].Items[1].Extension != "com.example/uploads" {
		t.Fatalf("rows = %+v", rows)
	}
	if len("mcp.not_carried") != 15 {
		t.Fatal("mcp.not_carried must stay 15 characters so the 16-wide pad still aligns")
	}

	report := summarizeDoctor(checks)
	report.NotCarried = rows
	var buf bytes.Buffer
	if exit := renderDoctorReport(&buf, report, false, false); exit != doctorExitOK {
		t.Fatalf("exit = %d", exit)
	}
	if !strings.Contains(buf.String(), "mcp.not_carried ") {
		t.Fatalf("human row = %q", buf.String())
	}
	buf.Reset()
	renderDoctorHuman(&buf, report, true)
	if strings.Contains(buf.String(), "mcp.not_carried") {
		t.Fatalf("quiet mode printed an info row: %q", buf.String())
	}

	buf.Reset()
	if exit := renderDoctorReport(&buf, report, true, false); exit != doctorExitOK {
		t.Fatalf("json exit = %d", exit)
	}
	var decoded map[string]json.RawMessage
	if err := json.Unmarshal(buf.Bytes(), &decoded); err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{"ok", "error_count", "warning_count", "checks", "not_carried"} {
		if _, ok := decoded[key]; !ok {
			t.Fatalf("missing %s in %s", key, buf.String())
		}
	}
	if strings.Index(buf.String(), `"checks"`) > strings.Index(buf.String(), `"not_carried"`) {
		t.Fatalf("not_carried preceded checks: %s", buf.String())
	}
	var back doctorReport
	if err := json.Unmarshal(buf.Bytes(), &back); err != nil {
		t.Fatal(err)
	}
	if !back.OK || back.ErrorCount != 0 || back.WarningCount != 0 || len(back.NotCarried) != 2 {
		t.Fatalf("decoded = %+v", back)
	}
	if back.NotCarried[0].Items[0].Basis != "generation" {
		t.Fatalf("item = %+v", back.NotCarried[0].Items[0])
	}
}

func TestCheckNotCarried_SilentCases(t *testing.T) {
	t.Setenv(state.HomeEnv, t.TempDir())
	t.Setenv(gatewayTokenEnv, "")

	var checks []doctorCheck
	if rows := checkNotCarried(context.Background(), &checks); len(checks) != 0 || rows != nil {
		t.Fatalf("no stack: checks=%+v rows=%+v", checks, rows)
	}

	stopped := serveNotCarried(t, []mcpServerAPI{{
		Name:       "github",
		NotCarried: []mcpNotCarriedAPI{{ID: "progress", Label: "progress notifications (token withheld, notifications not relayed)", Basis: "protocol"}},
	}})
	saveStoppedStack(t, "stopped", stopped)
	checks = nil
	if rows := checkNotCarried(context.Background(), &checks); len(checks) != 0 || rows != nil {
		t.Fatalf("stopped stack: checks=%+v rows=%+v", checks, rows)
	}

	old := serveNotCarried(t, []mcpServerAPI{{Name: "github", ProtocolGeneration: "stateless"}})
	saveRunningStack(t, "old", old)
	checks = nil
	if rows := checkNotCarried(context.Background(), &checks); len(checks) != 0 || rows != nil {
		t.Fatalf("older daemon: checks=%+v rows=%+v", checks, rows)
	}

	down := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	down.Close()
	saveRunningStack(t, "down", down)
	checks = nil
	if rows := checkNotCarried(context.Background(), &checks); len(checks) != 0 || rows != nil {
		t.Fatalf("unreachable daemon: checks=%+v rows=%+v", checks, rows)
	}
}

func TestCheckNotCarried_Cancelled(t *testing.T) {
	t.Setenv(state.HomeEnv, t.TempDir())
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	var checks []doctorCheck
	rows := checkNotCarried(ctx, &checks)
	if rows != nil || len(checks) != 1 {
		t.Fatalf("checks=%+v rows=%+v", checks, rows)
	}
	if checks[0].ID != "mcp.not_carried" || checks[0].Status != doctorStatusInfo || checks[0].Message != "skipped (cancelled)" {
		t.Fatalf("check = %+v", checks[0])
	}
}

func TestNotCarriedDoesNotChangeSummary(t *testing.T) {
	baseChecks := []doctorCheck{
		{ID: "runtime.detect", Status: doctorStatusOK, Message: "docker"},
		{ID: "uvx", Status: doctorStatusWarn, Message: "missing"},
	}
	base := summarizeDoctor(baseChecks)
	withChecks := append(append([]doctorCheck{}, baseChecks...), doctorCheck{
		ID:      "mcp.not_carried",
		Status:  doctorStatusInfo,
		Message: "daily/github: progress notifications (token withheld, notifications not relayed)",
	})
	with := summarizeDoctor(withChecks)
	with.NotCarried = []doctorNotCarried{{
		Stack:  "daily",
		Server: "github",
		Items:  []mcpNotCarriedAPI{{ID: "progress", Label: "progress notifications (token withheld, notifications not relayed)", Basis: "protocol"}},
	}}
	if with.OK != base.OK || with.ErrorCount != base.ErrorCount || with.WarningCount != base.WarningCount {
		t.Fatalf("counters changed: base=%+v with=%+v", base, with)
	}
	if !with.OK || with.ErrorCount != 0 || with.WarningCount != 1 {
		t.Fatalf("summary = %+v", with)
	}
	var a, b bytes.Buffer
	if renderDoctorReport(&a, base, false, false) != renderDoctorReport(&b, with, false, false) {
		t.Fatal("exit code changed when info rows were added")
	}
	if renderDoctorReport(&a, base, true, false) != renderDoctorReport(&b, with, true, false) {
		t.Fatal("json exit code changed when info rows were added")
	}
}

func TestDoctorHelpMentionsNotCarried(t *testing.T) {
	if !strings.Contains(doctorCmd.Long, "mcp.not_carried") {
		t.Fatalf("help does not name the check: %q", doctorCmd.Long)
	}
	if !strings.Contains(doctorCmd.Long, "A server behaves differently through the gateway") {
		t.Fatalf("help does not name where to read more: %q", doctorCmd.Long)
	}
}

func TestRunDoctorChecks_IncludesNotCarried(t *testing.T) {
	stubDoctorRuntimeDown(t)
	t.Setenv(gatewayTokenEnv, "")
	daily := serveNotCarried(t, []mcpServerAPI{{
		Name:       "github",
		NotCarried: []mcpNotCarriedAPI{{ID: "progress", Label: "progress notifications (token withheld, notifications not relayed)", Basis: "protocol"}},
	}})
	saveRunningStack(t, "daily", daily)

	report := runDoctorChecks(context.Background())
	var found bool
	for _, check := range report.Checks {
		if check.ID == "mcp.not_carried" {
			found = true
			if check.Status != doctorStatusInfo || check.Message != "daily/github: progress notifications (token withheld, notifications not relayed)" {
				t.Fatalf("check = %+v", check)
			}
		}
	}
	if !found {
		t.Fatal("runDoctorChecks omitted mcp.not_carried")
	}
	if len(report.NotCarried) != 1 || report.NotCarried[0].Server != "github" {
		t.Fatalf("not_carried = %+v", report.NotCarried)
	}
}

func serveNotCarried(t *testing.T, servers []mcpServerAPI) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/mcp-servers" {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		if err := json.NewEncoder(w).Encode(servers); err != nil {
			t.Errorf("encode: %v", err)
		}
	}))
	t.Cleanup(srv.Close)
	return srv
}

func saveRunningStack(t *testing.T, name string, srv *httptest.Server) {
	t.Helper()
	saveStack(t, name, srv, os.Getpid())
}

func saveStoppedStack(t *testing.T, name string, srv *httptest.Server) {
	t.Helper()
	saveStack(t, name, srv, 0)
}

func saveStack(t *testing.T, name string, srv *httptest.Server, pid int) {
	t.Helper()
	u, err := url.Parse(srv.URL)
	if err != nil {
		t.Fatal(err)
	}
	port, err := strconv.Atoi(u.Port())
	if err != nil {
		t.Fatal(err)
	}
	if err := state.Save(&state.DaemonState{
		StackName: name,
		StackFile: "/tmp/" + name + ".yaml",
		PID:       pid,
		Port:      port,
	}); err != nil {
		t.Fatal(err)
	}
}
