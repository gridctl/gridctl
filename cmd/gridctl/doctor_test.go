package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/gridctl/gridctl/pkg/runtime"
	"github.com/gridctl/gridctl/pkg/state"
)

func TestRuntimeDetectHostMessage(t *testing.T) {
	tests := []struct {
		goos   string
		want   string
		unwant string
	}{
		{goos: "darwin", want: "podman machine start", unwant: "systemctl --user start podman.socket"},
		{goos: "linux", want: "systemctl --user start podman.socket"},
	}
	for _, tt := range tests {
		t.Run(tt.goos, func(t *testing.T) {
			got := runtimeDetectHostMessage(tt.goos, false, true)
			if !strings.Contains(got, tt.want) {
				t.Fatalf("message = %q, want %q", got, tt.want)
			}
			if tt.unwant != "" && strings.Contains(got, tt.unwant) {
				t.Fatalf("message = %q, must not contain %q", got, tt.unwant)
			}
		})
	}
}

func TestPinsResetSuccess(t *testing.T) {
	got := pinsResetSuccess("weather")
	if strings.Contains(got, "deploy") {
		t.Fatalf("message claims a deploy: %q", got)
	}
	if strings.Contains(got, "every held") || strings.Contains(strings.ToLower(got), "all held") {
		t.Fatalf("message claims every held server is re-pinned: %q", got)
	}
	if !strings.Contains(got, "next verification") || !strings.Contains(got, "replica or a cached list") {
		t.Fatalf("message = %q", got)
	}
}

func TestSummarizeDoctor(t *testing.T) {
	checks := []doctorCheck{
		{ID: "a", Status: doctorStatusOK},
		{ID: "b", Status: doctorStatusWarn},
		{ID: "c", Status: doctorStatusFail},
		{ID: "d", Status: doctorStatusInfo},
		{ID: "e", Status: doctorStatusWarn},
	}
	report := summarizeDoctor(checks)

	if report.ErrorCount != 1 {
		t.Errorf("ErrorCount = %d, want 1", report.ErrorCount)
	}
	if report.WarningCount != 2 {
		t.Errorf("WarningCount = %d, want 2", report.WarningCount)
	}
	if report.OK {
		t.Error("OK should be false with a failing check")
	}

	clean := summarizeDoctor([]doctorCheck{{ID: "a", Status: doctorStatusOK}, {ID: "b", Status: doctorStatusWarn}})
	if !clean.OK {
		t.Error("OK should be true with warnings only")
	}
}

func TestRenderDoctorReportJSON(t *testing.T) {
	report := summarizeDoctor([]doctorCheck{
		{ID: "npx", Status: doctorStatusWarn, Message: "not found"},
	})

	var buf bytes.Buffer
	exit := renderDoctorReport(&buf, report, true, false)
	if exit != doctorExitOK {
		t.Errorf("exit = %d, want %d (warnings only)", exit, doctorExitOK)
	}

	var decoded doctorReport
	if err := json.Unmarshal(buf.Bytes(), &decoded); err != nil {
		t.Fatalf("invalid JSON: %v", err)
	}
	if !decoded.OK || decoded.WarningCount != 1 || len(decoded.Checks) != 1 {
		t.Errorf("decoded report mismatch: %+v", decoded)
	}
	if strings.Contains(buf.String(), "\033") {
		t.Error("JSON report must not contain ANSI escapes")
	}
}

func TestRenderDoctorReportExitCodes(t *testing.T) {
	failing := summarizeDoctor([]doctorCheck{{ID: "x", Status: doctorStatusFail}})
	var buf bytes.Buffer
	if exit := renderDoctorReport(&buf, failing, false, false); exit != doctorExitErrors {
		t.Errorf("exit = %d, want %d for a failing check", exit, doctorExitErrors)
	}
}

func TestRenderDoctorHumanQuiet(t *testing.T) {
	report := summarizeDoctor([]doctorCheck{
		{ID: "good", Status: doctorStatusOK, Message: "fine"},
		{ID: "bad", Status: doctorStatusFail, Message: "broken"},
	})

	var buf bytes.Buffer
	renderDoctorHuman(&buf, report, true)
	out := buf.String()
	if strings.Contains(out, "good") {
		t.Errorf("quiet mode should hide passing checks, got %q", out)
	}
	if !strings.Contains(out, "bad") {
		t.Errorf("quiet mode should keep failing checks, got %q", out)
	}
	if !strings.Contains(out, "Result: 1 error(s)") {
		t.Errorf("summary line missing, got %q", out)
	}
}

func TestDoctorStatusLabelPlainWhenNoColor(t *testing.T) {
	label := doctorStatusLabel(doctorStatusFail, false)
	if label != "fail" {
		t.Errorf("label = %q, want padded plain word", label)
	}
	if strings.Contains(label, "\033") {
		t.Error("label must be colorless when color is off")
	}
}

func TestCheckUvx(t *testing.T) {
	original := doctorLookPath
	t.Cleanup(func() { doctorLookPath = original })

	doctorLookPath = func(file string) (string, error) { return "/usr/bin/uvx", nil }
	var checks []doctorCheck
	checkUvx(&checks)
	if len(checks) != 1 || checks[0].Status != doctorStatusOK {
		t.Fatalf("checks = %+v", checks)
	}

	doctorLookPath = func(file string) (string, error) { return "", os.ErrNotExist }
	checks = nil
	checkUvx(&checks)
	if len(checks) != 1 || checks[0].Status != doctorStatusWarn || !strings.Contains(checks[0].Message, "containers do not") {
		t.Fatalf("checks = %+v", checks)
	}
}

func TestDoctorHelpMentionsUvx(t *testing.T) {
	if !strings.Contains(doctorCmd.Long, "uvx") {
		t.Fatalf("doctor help does not describe the uvx check: %q", doctorCmd.Long)
	}
}

func TestDoctorHelpMentionsSecurity(t *testing.T) {
	if !strings.Contains(doctorCmd.Long, "--security") {
		t.Fatalf("doctor help does not describe security mode: %q", doctorCmd.Long)
	}
	if !strings.Contains(doctorCmd.Example, "--source") {
		t.Fatalf("doctor examples omit --source: %q", doctorCmd.Example)
	}
}

func TestCheckRuntimeDetect_NoStatesIsWarning(t *testing.T) {
	stubDoctorRuntimeDown(t)
	check := detectRuntime(t)
	if check.Status != doctorStatusWarn || check.ID != "runtime.detect" {
		t.Fatalf("check = %+v", check)
	}
	if !strings.Contains(check.Message, "not needed") {
		t.Fatalf("message = %q", check.Message)
	}
	report := summarizeDoctor([]doctorCheck{check})
	if report.ErrorCount != 0 || !report.OK {
		t.Fatalf("report = %+v", report)
	}
	var buf bytes.Buffer
	if exit := renderDoctorReport(&buf, report, false, false); exit != doctorExitOK {
		t.Fatalf("exit = %d, want %d", exit, doctorExitOK)
	}
}

func TestCheckRuntimeDetect_ContainerFreeIsWarning(t *testing.T) {
	stubDoctorRuntimeDown(t)
	home := os.Getenv(state.HomeEnv)
	path := writeDoctorStack(t, home, "free.yaml", statusExternalStack)
	saveDoctorState(t, "free", path)
	check := detectRuntime(t)
	if check.Status != doctorStatusWarn {
		t.Fatalf("status = %s, message = %s", check.Status, check.Message)
	}
	if !strings.Contains(check.Message, "not needed") {
		t.Fatalf("message = %q", check.Message)
	}
}

func TestCheckRuntimeDetect_ContainerIsFailure(t *testing.T) {
	stubDoctorRuntimeDown(t)
	home := os.Getenv(state.HomeEnv)
	path := writeDoctorStack(t, home, "boxed.yaml", statusImageStack)
	saveDoctorState(t, "boxed", path)
	check := detectRuntime(t)
	if check.Status != doctorStatusFail {
		t.Fatalf("status = %s, message = %s", check.Status, check.Message)
	}
	if !strings.Contains(check.Message, "boxed") || !strings.Contains(check.Message, "required by stack(s)") {
		t.Fatalf("message = %q", check.Message)
	}
	report := summarizeDoctor([]doctorCheck{check})
	var buf bytes.Buffer
	if exit := renderDoctorReport(&buf, report, true, false); exit != doctorExitErrors {
		t.Fatalf("exit = %d, want %d", exit, doctorExitErrors)
	}
	var decoded doctorReport
	if err := json.Unmarshal(buf.Bytes(), &decoded); err != nil {
		t.Fatal(err)
	}
	if decoded.OK || decoded.ErrorCount != 1 || decoded.Checks[0].ID != "runtime.detect" {
		t.Fatalf("decoded = %+v", decoded)
	}
}

func TestCheckRuntimeDetect_ReachedProbe(t *testing.T) {
	t.Run("override enables parked container", func(t *testing.T) {
		stubDoctorRuntimeDown(t)
		home := os.Getenv(state.HomeEnv)
		path := writeDoctorStack(t, home, "parked.yaml", statusParkedStack)
		override := writeDoctorStack(t, home, "enable.yaml", "mcp-servers:\n  box:\n    enabled: true\n")
		srv := doctorStatusServer(t, fmt.Sprintf(`{"override":%q,"mcp-servers":[],"resources":[]}`, override))
		saveRunningDoctorState(t, "parked", path, testServerPort(t, srv))
		check := detectRuntime(t)
		if check.Status != doctorStatusFail || !strings.Contains(check.Message, "parked") || !strings.Contains(check.Message, "required by stack(s)") {
			t.Fatalf("check = %+v", check)
		}
	})

	t.Run("stackless empty is warning", func(t *testing.T) {
		stubDoctorRuntimeDown(t)
		srv := doctorStatusServer(t, `{"mcp-servers":[],"resources":[]}`)
		saveRunningDoctorState(t, "gridctl", "", testServerPort(t, srv))
		check := detectRuntime(t)
		if check.Status != doctorStatusWarn || !strings.Contains(check.Message, "not needed") {
			t.Fatalf("check = %+v", check)
		}
		if strings.Contains(check.Message, "could not determine") || strings.Contains(check.Message, "gridctl") {
			t.Fatalf("message = %q", check.Message)
		}
	})
}

func TestCheckRuntimeDetect_UnreadableStackIsFailure(t *testing.T) {
	stubDoctorRuntimeDown(t)
	home := os.Getenv(state.HomeEnv)
	saveDoctorState(t, "moved", filepath.Join(home, "gone.yaml"))
	check := detectRuntime(t)
	if check.Status != doctorStatusFail || !strings.Contains(check.Message, "moved") {
		t.Fatalf("check = %+v", check)
	}
	if !strings.Contains(check.Message, "could not determine") {
		t.Fatalf("message = %q", check.Message)
	}
}

func TestCheckRuntimeDetect_HostMessage(t *testing.T) {
	cases := []struct {
		name   string
		docker bool
		podman bool
		want   string
		absent string
	}{
		{name: "neither", want: "install Docker or Podman", absent: "is installed"},
		{name: "podman", podman: true, want: "podman is installed", absent: "docker is installed"},
		{name: "docker", docker: true, want: "docker is installed", absent: "podman is installed"},
		{name: "both", docker: true, podman: true, want: "docker and podman are installed"},
	}
	for _, tt := range cases {
		t.Run(tt.name, func(t *testing.T) {
			stubDoctorRuntimeDown(t)
			orig := doctorLookPath
			doctorLookPath = func(file string) (string, error) {
				if file == "docker" && tt.docker {
					return "/usr/bin/docker", nil
				}
				if file == "podman" && tt.podman {
					return "/usr/bin/podman", nil
				}
				return "", os.ErrNotExist
			}
			t.Cleanup(func() { doctorLookPath = orig })
			check := detectRuntime(t)
			if !strings.Contains(check.Message, tt.want) {
				t.Fatalf("message = %q, want %q", check.Message, tt.want)
			}
			if tt.absent != "" && strings.Contains(check.Message, tt.absent) {
				t.Fatalf("message = %q contains %q", check.Message, tt.absent)
			}
		})
	}
}

func TestCheckRuntimeDetect_SuccessUntouched(t *testing.T) {
	orig := doctorDetectRuntime
	doctorDetectRuntime = func(runtime.DetectOptions) (*runtime.RuntimeInfo, error) {
		return &runtime.RuntimeInfo{Type: runtime.RuntimeDocker, Version: "24.0.0"}, nil
	}
	t.Cleanup(func() { doctorDetectRuntime = orig })
	var checks []doctorCheck
	info := checkRuntimeDetect(context.Background(), &checks)
	if info == nil || len(checks) != 1 || checks[0].Status != doctorStatusOK {
		t.Fatalf("info=%v checks=%+v", info, checks)
	}
	if checks[0].Message != "docker 24.0.0" {
		t.Fatalf("message = %q", checks[0].Message)
	}
}

func stubDoctorRuntimeDown(t *testing.T) {
	t.Helper()
	t.Setenv(state.HomeEnv, t.TempDir())
	origDetect := doctorDetectRuntime
	doctorDetectRuntime = func(runtime.DetectOptions) (*runtime.RuntimeInfo, error) {
		return nil, errors.New("no container runtime available")
	}
	origLook := doctorLookPath
	doctorLookPath = func(string) (string, error) { return "", os.ErrNotExist }
	t.Cleanup(func() {
		doctorDetectRuntime = origDetect
		doctorLookPath = origLook
	})
}

func detectRuntime(t *testing.T) doctorCheck {
	t.Helper()
	var checks []doctorCheck
	checkRuntimeDetect(context.Background(), &checks)
	if len(checks) != 1 {
		t.Fatalf("checks = %+v", checks)
	}
	return checks[0]
}

func writeDoctorStack(t *testing.T, dir, name, body string) string {
	t.Helper()
	path := filepath.Join(dir, name)
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func saveDoctorState(t *testing.T, name, stackFile string) {
	t.Helper()
	if err := state.Save(&state.DaemonState{
		StackName: name,
		StackFile: stackFile,
		PID:       0,
		Port:      9,
		StartedAt: time.Now(),
	}); err != nil {
		t.Fatal(err)
	}
}

func saveRunningDoctorState(t *testing.T, name, stackFile string, port int) {
	t.Helper()
	if err := state.Save(&state.DaemonState{
		StackName: name,
		StackFile: stackFile,
		PID:       os.Getpid(),
		Port:      port,
		StartedAt: time.Now(),
	}); err != nil {
		t.Fatal(err)
	}
}

func doctorStatusServer(t *testing.T, body string) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/status" {
			http.NotFound(w, r)
			return
		}
		fmt.Fprint(w, body)
	}))
	t.Cleanup(srv.Close)
	return srv
}

func TestCheckRuntimeVersion_VMBacked(t *testing.T) {
	vm := &runtime.RuntimeInfo{
		Type:        runtime.RuntimePodman,
		SocketPath:  "/var/folders/xx/T/podman/podman-machine-default-api.sock",
		Version:     "5.0.0",
		VMBacked:    true,
		HasNetavark: false,
	}
	var checks []doctorCheck
	checkRuntimeVersion(&checks, vm)
	if len(checks) != 1 || checks[0].ID != "runtime.version" || checks[0].Status != doctorStatusOK {
		t.Fatalf("VM-backed 5.0.0: %+v", checks)
	}
	if strings.Contains(checks[0].Message, "netavark") {
		t.Fatalf("VM-backed warning mentions netavark: %+v", checks)
	}

	vm.Version = "3.4.0"
	checks = nil
	checkRuntimeVersion(&checks, vm)
	if len(checks) != 1 || checks[0].Status != doctorStatusWarn || !strings.Contains(checks[0].Message, "below 4.0") {
		t.Fatalf("VM-backed 3.4.0: %+v", checks)
	}

	vm.Version = ""
	checks = nil
	checkRuntimeVersion(&checks, vm)
	if len(checks) != 1 || checks[0].Status != doctorStatusWarn || !strings.Contains(checks[0].Message, "below 4.0") {
		t.Fatalf("VM-backed empty version: %+v", checks)
	}

	linux := &runtime.RuntimeInfo{
		Type:        runtime.RuntimePodman,
		SocketPath:  "/run/user/1000/podman/podman.sock",
		Version:     "5.0.0",
		VMBacked:    false,
		HasNetavark: false,
	}
	checks = nil
	checkRuntimeVersion(&checks, linux)
	if len(checks) != 1 || checks[0].Status != doctorStatusWarn || checks[0].Message != "rootless podman without netavark; install netavark and aardvark-dns for inter-container networking" {
		t.Fatalf("linux rootless: %+v", checks)
	}
}
