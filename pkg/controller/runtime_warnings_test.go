package controller

import (
	"testing"

	"github.com/gridctl/gridctl/pkg/runtime"
)

func TestRuntimeWarnings_VMBacked(t *testing.T) {
	vm := &runtime.RuntimeInfo{
		Type:        runtime.RuntimePodman,
		SocketPath:  "/var/folders/xx/T/podman/podman-machine-default-api.sock",
		Version:     "5.0.0",
		VMBacked:    true,
		HasNetavark: false,
	}
	got := runtimeWarnings(vm)
	if len(got) != 0 {
		t.Fatalf("VM-backed 5.0.0 warnings = %+v, want none", got)
	}

	vm.Version = "3.4.0"
	got = runtimeWarnings(vm)
	if len(got) != 1 || got[0].message != "Podman 3.4.0 detected — upgrade to 4.0+ for multi-container networking support" {
		t.Fatalf("VM-backed 3.4.0 warnings = %+v", got)
	}
	for _, w := range got {
		if w.message == "netavark not found — rootless multi-container networking requires netavark" ||
			w.message == "aardvark-dns not found — inter-container DNS requires aardvark-dns" {
			t.Fatalf("VM-backed version warning included a host networking warning: %+v", got)
		}
	}

	linux := &runtime.RuntimeInfo{
		Type:        runtime.RuntimePodman,
		SocketPath:  "/run/user/1000/podman/podman.sock",
		Version:     "5.0.0",
		VMBacked:    false,
		HasNetavark: false,
	}
	got = runtimeWarnings(linux)
	if len(got) != 1 || got[0].message != "netavark not found — rootless multi-container networking requires netavark" {
		t.Fatalf("linux rootless warnings = %+v", got)
	}
	if len(got[0].keyvals) != 4 {
		t.Fatalf("netavark keyvals = %v", got[0].keyvals)
	}

	linux.HasNetavark = true
	got = runtimeWarnings(linux)
	if len(got) != 1 || got[0].message != "aardvark-dns not found — inter-container DNS requires aardvark-dns" {
		t.Fatalf("linux aardvark warnings = %+v", got)
	}

	linux.HasAardvarkDNS = true
	if got = runtimeWarnings(linux); len(got) != 0 {
		t.Fatalf("healthy rootless warnings = %+v", got)
	}

	docker := &runtime.RuntimeInfo{Type: runtime.RuntimeDocker, SocketPath: "/var/run/docker.sock", Version: "27.0.0"}
	if got = runtimeWarnings(docker); len(got) != 0 {
		t.Fatalf("docker warnings = %+v", got)
	}
}
