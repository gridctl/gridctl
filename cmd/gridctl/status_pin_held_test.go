package main

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/gridctl/gridctl/pkg/execution"
	"github.com/gridctl/gridctl/pkg/mcp"
)

func TestBuildMCPRollup_PinHeld(t *testing.T) {
	disabled := false
	servers := []mcpServerAPI{
		{
			Name:    "healthy",
			PinHeld: true,
			Replicas: []mcpReplicaAPI{
				{ReplicaID: 0, Healthy: true, State: "healthy"},
				{ReplicaID: 1, Healthy: true, State: "healthy"},
			},
		},
		{
			Name:    "unhealthy",
			PinHeld: true,
			Replicas: []mcpReplicaAPI{
				{ReplicaID: 0, Healthy: false, State: "unhealthy"},
				{ReplicaID: 1, Healthy: true, State: "healthy"},
			},
		},
		{Name: "idle", PinHeld: true},
		{Name: "parked", Enabled: &disabled, PinHeld: true},
	}
	rows := buildMCPRollup(servers)
	want := "held (run 'gridctl pins approve healthy')"
	if rows[0].State != want {
		t.Fatalf("healthy state = %q", rows[0].State)
	}
	if rows[0].Replicas != "2/2" {
		t.Fatalf("healthy replicas = %q", rows[0].Replicas)
	}
	if rows[1].State != "held (run 'gridctl pins approve unhealthy')" {
		t.Fatalf("unhealthy state = %q", rows[1].State)
	}
	if rows[1].Replicas != "1/2" {
		t.Fatalf("unhealthy replicas = %q", rows[1].Replicas)
	}
	if rows[2].State != "held (run 'gridctl pins approve idle')" {
		t.Fatalf("idle state = %q", rows[2].State)
	}
	if rows[3].State != "disabled" {
		t.Fatalf("disabled state = %q", rows[3].State)
	}
}

func TestBuildReplicaDetails_PinHeld(t *testing.T) {
	servers := []mcpServerAPI{
		{
			Name:    "echo",
			PinHeld: true,
			Replicas: []mcpReplicaAPI{{
				ReplicaID: 0,
				State:     "healthy",
				Execution: &execution.Report{Outcome: "admitted", Mode: "hardened"},
				Exit:      &mcp.ContainerExit{Code: 3},
			}},
		},
		{
			Name:      "idle",
			PinHeld:   true,
			Autoscale: &autoscaleAPI{Min: 0, Max: 2, Current: 0, TargetInFlight: 1},
		},
	}
	rows := buildReplicaDetails(servers)
	if len(rows) != 2 {
		t.Fatalf("rows = %d", len(rows))
	}
	if rows[0].State != "healthy; held; execution admitted (hardened); exited 3" {
		t.Fatalf("replica state = %q", rows[0].State)
	}
	if rows[1].State != "idle; held" {
		t.Fatalf("idle state = %q", rows[1].State)
	}
}

func TestStatusJSON_PinHeld(t *testing.T) {
	held := mcpServerAPI{Name: "echo", PinHeld: true}
	raw, err := json.Marshal(statusMCPServerJSON{Stack: "demo", mcpServerAPI: held})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(raw), `"pinHeld":true`) {
		t.Fatalf("json = %s", raw)
	}
	var back statusMCPServerJSON
	if err := json.Unmarshal(raw, &back); err != nil {
		t.Fatal(err)
	}
	if !back.PinHeld || back.Name != "echo" {
		t.Fatalf("round trip = %+v", back)
	}
	clear := mcpServerAPI{Name: "echo"}
	raw, err = json.Marshal(clear)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(raw), "pinHeld") {
		t.Fatalf("false pinHeld was emitted: %s", raw)
	}
}
