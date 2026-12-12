package mcp

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"reflect"
	"strings"
	"testing"
	"time"
)

type pinSpawner struct {
	next   *pinHoldClient
	reaped AgentClient
	onReap func() error
}

func (s *pinSpawner) Spawn(context.Context) (AgentClient, error) { return s.next, nil }
func (s *pinSpawner) Reap(_ context.Context, r *Replica) error {
	s.reaped = r.Client()
	if s.onReap != nil {
		return s.onReap()
	}
	return nil
}

type spawnVerifier struct {
	pinHoldVerifier
	name    string
	tools   []Tool
	gateway *Gateway
	size    int
}

func (v *spawnVerifier) VerifyOrPin(name string, tools []Tool, block bool) (SchemaVerification, error) {
	v.name, v.tools = name, tools
	v.size = v.gateway.Router().GetReplicaSet(name).Size()
	return v.pinHoldVerifier.VerifyOrPin(name, tools, block)
}

func pinScaler(t *testing.T, action string, v *spawnVerifier, min int, enabled *bool) (*Gateway, *pinSpawner, *ReplicaSet, *bytes.Buffer) {
	t.Helper()
	g := NewGateway()
	t.Cleanup(g.Close)
	logs := new(bytes.Buffer)
	g.SetLogger(slog.New(slog.NewTextHandler(logs, nil)))
	v.gateway = g
	g.SetSchemaVerifier(v, action)
	sp := &pinSpawner{next: &pinHoldClient{name: "srv", tools: []Tool{testTool("echo", "first")}}}
	p := AutoscalePolicy{Min: min, Max: 2, IdleToZero: min == 0, TargetInFlight: 2, ScaleUpAfter: time.Minute}
	if err := g.RegisterAutoscaler(t.Context(), MCPServerConfig{Name: "srv", PinSchemas: enabled}, "", sp, p); err != nil {
		t.Fatal(err)
	}
	return g, sp, g.Router().GetReplicaSet("srv"), logs
}

func TestPinSpawn_First(t *testing.T) {
	for _, min := range []int{0, 1} {
		for _, added := range []bool{true, false} {
			v := &spawnVerifier{}
			if added {
				v.added = []SchemaAddition{{Name: "echo"}}
			} else {
				v.drifts = []SchemaDrift{{Name: "echo"}}
			}
			g, sp, set, _ := pinScaler(t, "block", v, min, nil)
			if v.callCount() != min || g.ServerPinHeld("srv") != (min == 1) {
				t.Fatalf("seed min=%d calls=%d held=%v", min, v.callCount(), g.ServerPinHeld("srv"))
			}
			res, err := g.HandleToolsCall(t.Context(), ToolCallParams{Name: "srv__echo"})
			if err != nil || !res.IsError || !strings.Contains(res.Content[0].Text, "blocked pending schema approval") || sp.next.calls != 0 {
				t.Fatalf("call=%v err=%v downstream=%d", res, err, sp.next.calls)
			}
			if v.size != 0 || set.Size() != 1 || !g.ServerPinHeld("srv") || v.callCount() != 1 || !v.lastHold() || v.name != "srv" || !reflect.DeepEqual(v.tools, sp.next.tools) {
				t.Fatalf("unexpected admission: before=%d after=%d held=%v verifier=%+v", v.size, set.Size(), g.ServerPinHeld("srv"), v)
			}
			list, err := g.HandleToolsList(t.Context())
			if err != nil || len(list.Tools) != 0 {
				t.Fatalf("list=%v err=%v", list, err)
			}
		}
	}
}

func TestPinSpawn_Extra(t *testing.T) {
	for _, tc := range []struct {
		name, action                                string
		held, drift, added, fail, unhealthy, reject bool
	}{
		{name: "reject", action: "block", drift: true, reject: true},
		{name: "added tool", action: "block", added: true, reject: true},
		{name: "unhealthy first", action: "block", drift: true, unhealthy: true, reject: true},
		{name: "clean extra", action: "block", held: true},
		{name: "store error", action: "block", held: true, fail: true},
		{name: "warn", action: "warn", drift: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			v := &spawnVerifier{}
			if tc.action == "warn" || tc.held {
				v.drifts = []SchemaDrift{{Name: "echo"}}
			}
			g, sp, set, logs := pinScaler(t, tc.action, v, 1, nil)
			v.drifts = nil
			if tc.drift {
				v.drifts = []SchemaDrift{{Name: "echo"}}
			}
			if tc.added {
				v.added = []SchemaAddition{{Name: "new"}}
			}
			if tc.fail {
				v.err = errors.New("store error")
			}
			sp.next = &pinHoldClient{name: "srv", tools: []Tool{testTool("echo", "extra")}}
			a := g.GetAutoscaler("srv")
			now := time.Now()
			var err error
			if tc.unhealthy {
				set.Replicas()[0].SetHealthy(false)
				err = a.TriggerColdStart(t.Context())
			} else {
				p := a.Policy()
				p.WarmPool = 1
				a.UpdatePolicy(p)
				_, err = a.Tick(t.Context(), now)
			}
			if v.size != 1 || v.callCount() != 2 || g.ServerPinHeld("srv") != tc.held {
				t.Fatalf("before=%d calls=%d held=%v", v.size, v.callCount(), g.ServerPinHeld("srv"))
			}
			if tc.reject {
				if !strings.Contains(logs.String(), "replica rejected because its definitions differ from the approved pins") {
					t.Fatal(logs.String())
				}
				if err == nil || sp.reaped != sp.next || set.Size() != 1 || set.CachedTools()[0].Description != "first" {
					t.Fatalf("rejected spawn: err=%v size=%d reaped=%v", err, set.Size(), sp.reaped)
				}
				if !tc.unhealthy {
					if _, err := a.Tick(t.Context(), now.Add(time.Second)); err != nil || v.callCount() != 2 {
						t.Fatalf("retried in cooldown: %v", err)
					}
					if _, err := a.Tick(t.Context(), now.Add(time.Minute)); err == nil || v.callCount() != 3 {
						t.Fatalf("missing retry: %v", err)
					}
					if _, err := set.RemoveReplica(set.Replicas()[0].ID()); err != nil {
						t.Fatal(err)
					}
					sp.next = &pinHoldClient{name: "srv", tools: []Tool{testTool("echo", "replacement")}}
					v.drifts, v.added = nil, nil
					if _, err := a.Tick(t.Context(), now.Add(61*time.Second)); err != nil || set.Size() != 1 || v.callCount() != 4 {
						t.Fatalf("expected only a replacement during cooldown: size=%d calls=%d err=%v", set.Size(), v.callCount(), err)
					}
				}
				return
			}
			if err != nil || set.Size() != 2 || sp.reaped != nil {
				t.Fatalf("admission: %v size=%d", err, set.Size())
			}
			if tc.action == "warn" {
				if strings.Count(logs.String(), "schema drift detected") != 2 || v.lastHold() {
					t.Fatal(logs.String())
				}
				for range 2 {
					res, err := g.HandleToolsCall(t.Context(), ToolCallParams{Name: "srv__echo"})
					if err != nil || res.IsError {
						t.Fatalf("call=%v err=%v", res, err)
					}
				}
				if sp.next.calls != 1 {
					t.Fatal("extra replica did not serve")
				}
			}
		})
	}
}

func TestPinSpawn_FailedReap(t *testing.T) {
	v := &spawnVerifier{}
	v.drifts = []SchemaDrift{{Name: "echo"}}
	g, sp, set, _ := pinScaler(t, "block", v, 0, nil)
	a := g.GetAutoscaler("srv")
	if err := a.TriggerColdStart(t.Context()); err != nil {
		t.Fatal(err)
	}
	original := sp.next
	sp.next = &pinHoldClient{name: "srv", tools: []Tool{testTool("echo", "clean")}}
	v.drifts = nil
	failure := errors.New("reap failed")
	sp.onReap = func() error {
		// Probe the exact window where a cold start would see an empty set.
		if a.spawnMu.TryLock() {
			a.spawnMu.Unlock()
			t.Error("cold start can enter before the failed reap restores the held replica")
		}
		return failure
	}
	if _, err := a.scaleDown(t.Context(), time.Now(), 1, 0, a.Policy(), "idle_to_zero"); !errors.Is(err, failure) {
		t.Fatal(err)
	}
	if err := a.TriggerColdStart(t.Context()); err != nil {
		t.Fatal(err)
	}
	if set.Size() != 1 || surfaceClient(set) != original || !g.ServerPinHeld("srv") || v.callCount() != 1 {
		t.Fatal("failed reap lost the held first replica")
	}
}

func TestPinSpawn_Retired(t *testing.T) {
	g := NewGateway()
	t.Cleanup(g.Close)
	v := &pinHoldVerifier{drifts: []SchemaDrift{{Name: "echo"}}}
	g.SetSchemaVerifier(v, "block")
	sp := &retirementSpawner{entered: make(chan struct{})}
	if err := g.RegisterAutoscaler(t.Context(), MCPServerConfig{Name: "fixture"}, "", sp, AutoscalePolicy{Max: 1, IdleToZero: true}); err != nil {
		t.Fatal(err)
	}
	a := g.GetAutoscaler("fixture")
	done := make(chan error, 1)
	go func() { done <- a.TriggerColdStart(t.Context()) }()
	<-sp.entered
	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Second)
	defer cancel()
	if err := g.UnregisterMCPServerContext(ctx, "fixture"); err != nil {
		t.Fatal(err)
	}
	if err := <-done; err == nil || !sp.reaped.Load() || g.ServerPinHeld("fixture") || v.callCount() != 0 {
		t.Fatalf("late spawn: err=%v reaped=%v held=%v calls=%d", err, sp.reaped.Load(), g.ServerPinHeld("fixture"), v.callCount())
	}
}

func TestPinSpawn_FirstVerifierError(t *testing.T) {
	for _, held := range []bool{false, true} {
		v := &spawnVerifier{}
		v.err = errors.New("store unavailable")
		g, sp, set, logs := pinScaler(t, "block", v, 0, nil)
		g.setServerPinHeld("srv", held)
		if _, ok := g.PinSurfaceTools("srv"); ok {
			t.Fatal("unprimed cache returned a surface")
		}
		if err := g.ReverifyServerPins(t.Context(), "srv"); err != nil || v.callCount() != 0 || g.ServerPinHeld("srv") != held {
			t.Fatalf("unprimed verification: %v", err)
		}
		if err := g.GetAutoscaler("srv").TriggerColdStart(t.Context()); err != nil {
			t.Fatal(err)
		}
		if set.Size() != 1 || sp.reaped != nil || g.ServerPinHeld("srv") != held || !strings.Contains(logs.String(), "store unavailable") {
			t.Fatalf("hold=%v logs=%s", g.ServerPinHeld("srv"), logs)
		}
	}
}

func TestPinSpawn_Release(t *testing.T) {
	v := &spawnVerifier{}
	g, sp, set, _ := pinScaler(t, "block", v, 0, nil)
	holdPinServer(t, g)
	set.SetToolCache([]Tool{testTool("echo", "cached")})
	v.drifts = []SchemaDrift{{Name: "echo"}}
	if err := g.ReverifyServerPins(t.Context(), "srv"); err != nil || !g.ServerPinHeld("srv") || !reflect.DeepEqual(v.tools, set.CachedTools()) {
		t.Fatalf("cached reverify: %v", err)
	}
	v.drifts = nil
	if err := g.ReverifyServerPins(t.Context(), "srv"); err != nil || g.ServerPinHeld("srv") {
		t.Fatalf("clean reverify: %v", err)
	}
	holdPinServer(t, g)
	// Only the new replica declares prompts. A release before AddReplica
	// would miss the prompt notification.
	sp.next.caps.Prompts = &PromptsCapability{ListChanged: true}
	sp.next.prompts = pinHoldRaw(t, `{"name":"hello"}`)
	sub := &listenSubscriber{accessID: "alice", kinds: listenKinds{prompts: true}, wake: make(chan struct{}, 4)}
	if err := g.listeners.add(sub); err != nil {
		t.Fatal(err)
	}
	if err := g.GetAutoscaler("srv").TriggerColdStart(t.Context()); err != nil || g.ServerPinHeld("srv") {
		t.Fatalf("clean cold start: %v", err)
	}
	waitPinHoldPending(t, g, sub, listenKinds{prompts: true})
}

func TestPinSpawn_OptOutAndSurface(t *testing.T) {
	v := &spawnVerifier{}
	enabled := false
	g, _, set, _ := pinScaler(t, "block", v, 1, &enabled)
	if v.callCount() != 0 {
		t.Fatal("opt-out verified")
	}
	set.AddReplica(&pinHoldClient{name: "srv", tools: []Tool{testTool("echo", "second")}})
	set.Replicas()[0].SetHealthy(false)
	cursor := set.rrCursor.Load()
	if tools, ok := g.PinSurfaceTools("srv"); !ok || tools[0].Description != "first" || cursor != set.rrCursor.Load() {
		t.Fatalf("surface=%v cursor=%d", tools, set.rrCursor.Load())
	}
	for _, r := range set.Replicas() {
		if _, err := set.RemoveReplica(r.ID()); err != nil {
			t.Fatal(err)
		}
	}
	if tools, ok := g.PinSurfaceTools("srv"); !ok || !reflect.DeepEqual(tools, set.CachedTools()) {
		t.Fatalf("cache=%v", tools)
	}
	if _, ok := g.PinSurfaceTools("unknown"); ok {
		t.Fatal("unknown surface")
	}
}
