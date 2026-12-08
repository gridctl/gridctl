package main

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"

	"github.com/gridctl/gridctl/pkg/ctxpins"
	"github.com/gridctl/gridctl/pkg/pinapprovals"
	"github.com/gridctl/gridctl/pkg/pins"
	"github.com/gridctl/gridctl/pkg/project"
	"github.com/gridctl/gridctl/pkg/proposals"
	"github.com/gridctl/gridctl/pkg/runtime"
	"github.com/gridctl/gridctl/pkg/skillpins"
	"github.com/gridctl/gridctl/pkg/skills"
	"github.com/gridctl/gridctl/pkg/state"
)

func TestInfoSchemasMatchConstants(t *testing.T) {
	schemas := advertisedInfoSchemas()
	if schemas == nil {
		t.Fatal("schemas is nil")
	}
	if schemas.DaemonState != state.DaemonStateSchemaVersion {
		t.Errorf("daemon_state = %d, want %d", schemas.DaemonState, state.DaemonStateSchemaVersion)
	}
	if schemas.ProjectLock != project.LockVersion {
		t.Errorf("project_lock = %d, want %d", schemas.ProjectLock, project.LockVersion)
	}
	if schemas.ImportLock != skills.ImportLockVersion {
		t.Errorf("import_lock = %d, want %d", schemas.ImportLock, skills.ImportLockVersion)
	}
	if pins.FileVersion != "3" {
		t.Errorf("pins.FileVersion = %q, want 3", pins.FileVersion)
	}
	if schemas.ToolPins != pins.FileVersion {
		t.Errorf("tool_pins = %q, want %q", schemas.ToolPins, pins.FileVersion)
	}
	if schemas.SkillPins != skillpins.FileVersion {
		t.Errorf("skill_pins = %q, want %q", schemas.SkillPins, skillpins.FileVersion)
	}
	if schemas.PinApprovals != pinapprovals.FileVersion {
		t.Errorf("pin_approvals = %q, want %q", schemas.PinApprovals, pinapprovals.FileVersion)
	}
	if schemas.ContextPins != ctxpins.FileVersion {
		t.Errorf("context_pins = %q, want %q", schemas.ContextPins, ctxpins.FileVersion)
	}
	if schemas.Proposals != proposals.FileVersion {
		t.Errorf("proposals = %q, want %q", schemas.Proposals, proposals.FileVersion)
	}

	// Both output paths carry the same object. The error path is the
	// runtime-detection failure; the success path is a detected runtime.
	errDoc := infoJSON{Error: "runtime not detected", Schemas: advertisedInfoSchemas()}
	okDoc := infoJSON{Runtime: "docker", Schemas: advertisedInfoSchemas()}
	for _, doc := range []infoJSON{errDoc, okDoc} {
		raw, err := json.Marshal(doc)
		if err != nil {
			t.Fatal(err)
		}
		var got struct {
			Schemas infoSchemas `json:"schemas"`
		}
		if err := json.Unmarshal(raw, &got); err != nil {
			t.Fatal(err)
		}
		if got.Schemas != *schemas {
			t.Fatalf("encoded schemas = %+v, want %+v", got.Schemas, *schemas)
		}
	}
	line := formatInfoSchemasLine(schemas)
	if line == "" || line[:8] != "Schemas:" {
		t.Fatalf("text line = %q", line)
	}
	if !strings.Contains(line, "proposals=1") {
		t.Fatalf("text line = %q, want proposals=1", line)
	}
}

func vmBackedInfo() *runtime.RuntimeInfo {
	return &runtime.RuntimeInfo{
		Type:       runtime.RuntimePodman,
		SocketPath: "/var/folders/xx/T/podman/podman-machine-default-api.sock",
		Version:    "5.0.0",
		HostAlias:  "host.containers.internal",
		VMBacked:   true,
	}
}

func linuxRootlessInfo() *runtime.RuntimeInfo {
	return &runtime.RuntimeInfo{
		Type:       runtime.RuntimePodman,
		SocketPath: "/run/user/1000/podman/podman.sock",
		Version:    "5.0.0",
		HostAlias:  "host.containers.internal",
	}
}

func TestWriteInfoText_VMBacked(t *testing.T) {
	var buf bytes.Buffer
	writeInfoText(&buf, vmBackedInfo(), advertisedInfoSchemas())
	got := buf.String()
	if !strings.Contains(got, "Mode:     podman machine (VM)\n") {
		t.Errorf("missing VM mode line:\n%s", got)
	}
	if !strings.Contains(got, "Network:  managed by podman machine\n") {
		t.Errorf("missing VM network line:\n%s", got)
	}
	if strings.Contains(got, "Mode:     rootless") || strings.Contains(got, "netavark") {
		t.Errorf("VM text still describes host networking:\n%s", got)
	}

	buf.Reset()
	writeInfoText(&buf, linuxRootlessInfo(), advertisedInfoSchemas())
	got = buf.String()
	if !strings.Contains(got, "Mode:     rootless\n") || !strings.Contains(got, "Network:  netavark not found\n") {
		t.Errorf("linux rootless text = %q", got)
	}
	if strings.Contains(got, "podman machine") {
		t.Errorf("linux rootless text mentions a machine:\n%s", got)
	}
}

func TestInfoDocument_VMBackedNetwork(t *testing.T) {
	vmRaw, err := json.Marshal(infoDocument(vmBackedInfo(), nil))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(vmRaw), `"network":"managed by podman machine"`) {
		t.Fatalf("VM network = %s", vmRaw)
	}
	if !strings.Contains(string(vmRaw), `"rootless":true`) {
		t.Fatalf("VM rootless = %s", vmRaw)
	}

	linuxRaw, err := json.Marshal(infoDocument(linuxRootlessInfo(), nil))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(linuxRaw), `"network":"netavark not found"`) {
		t.Fatalf("linux network = %s", linuxRaw)
	}
	if !strings.Contains(string(linuxRaw), `"rootless":true`) {
		t.Fatalf("linux rootless = %s", linuxRaw)
	}
}
