package mcp

import (
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"
)

type pinHoldClient struct {
	name      string
	tools     []Tool
	caps      Capabilities
	prompts   []json.RawMessage
	resources []json.RawMessage
	templates []json.RawMessage
	calls     int
}

func (c *pinHoldClient) Name() string                       { return c.name }
func (c *pinHoldClient) Initialize(context.Context) error   { return nil }
func (c *pinHoldClient) RefreshTools(context.Context) error { return nil }
func (c *pinHoldClient) Tools() []Tool                      { return append([]Tool(nil), c.tools...) }
func (c *pinHoldClient) CallTool(context.Context, string, map[string]any) (*ToolCallResult, error) {
	c.calls++
	return &ToolCallResult{Content: []Content{NewTextContent("ok")}}, nil
}
func (c *pinHoldClient) IsInitialized() bool                  { return true }
func (c *pinHoldClient) ServerInfo() ServerInfo               { return ServerInfo{Name: c.name, Version: "1"} }
func (c *pinHoldClient) DownstreamCapabilities() Capabilities { return c.caps }
func (c *pinHoldClient) ListPrompts(context.Context) (RawListPage, error) {
	return RawListPage{Entries: append([]json.RawMessage(nil), c.prompts...)}, nil
}
func (c *pinHoldClient) ListResources(context.Context) (RawListPage, error) {
	return RawListPage{Entries: append([]json.RawMessage(nil), c.resources...)}, nil
}
func (c *pinHoldClient) ListResourceTemplates(context.Context) (RawListPage, error) {
	return RawListPage{Entries: append([]json.RawMessage(nil), c.templates...)}, nil
}

func pinHoldRaw(t *testing.T, body string) []json.RawMessage {
	t.Helper()
	return []json.RawMessage{json.RawMessage(body)}
}

type pinHoldVerifier struct {
	drifts []SchemaDrift
	err    error
	calls  int
}

func (v *pinHoldVerifier) VerifyOrPin(string, []Tool) ([]SchemaDrift, error) {
	v.calls++
	if v.err != nil {
		return nil, v.err
	}
	return append([]SchemaDrift(nil), v.drifts...), nil
}

func newPinHoldGateway(t *testing.T, action string) (*Gateway, *pinHoldVerifier, *pinHoldClient, *pinHoldClient) {
	t.Helper()
	g := NewGateway()
	t.Cleanup(g.Close)
	g.SetListChangeTiming(15*time.Millisecond, time.Second)
	v := &pinHoldVerifier{}
	g.SetSchemaVerifier(v, action)
	srv := &pinHoldClient{
		name:  "srv",
		tools: []Tool{testTool("echo", "old")},
		caps: Capabilities{
			Prompts:   &PromptsCapability{ListChanged: true},
			Resources: &ResourcesCapability{ListChanged: true},
		},
		prompts:   pinHoldRaw(t, `{"name":"greet","description":"hi"}`),
		resources: pinHoldRaw(t, `{"uri":"file://srv/note","name":"note"}`),
		templates: pinHoldRaw(t, `{"uriTemplate":"file://srv/{id}","name":"item"}`),
	}
	other := &pinHoldClient{
		name:      "other",
		tools:     []Tool{testTool("ping", "pong")},
		caps:      Capabilities{Prompts: &PromptsCapability{}, Resources: &ResourcesCapability{}},
		prompts:   pinHoldRaw(t, `{"name":"otherprompt","description":"there"}`),
		resources: pinHoldRaw(t, `{"uri":"file://other/note","name":"other"}`),
		templates: pinHoldRaw(t, `{"uriTemplate":"file://other/{id}","name":"other"}`),
	}
	g.SetServerMeta(MCPServerConfig{Name: "srv"})
	g.SetServerMeta(MCPServerConfig{Name: "other"})
	g.Router().AddClient(srv)
	g.Router().AddClient(other)
	g.Router().RefreshTools()
	return g, v, srv, other
}

func holdPinServer(t *testing.T, g *Gateway) {
	t.Helper()
	if !g.setServerPinHeld("srv", true) {
		t.Fatal("hold did not change")
	}
	if !g.ServerPinHeld("srv") {
		t.Fatal("server not held")
	}
}

func pinHoldNames(tools []Tool) []string {
	names := make([]string, 0, len(tools))
	for _, tool := range tools {
		names = append(names, tool.Name)
	}
	return names
}

func assertHas(t *testing.T, names []string, want string) {
	t.Helper()
	for _, name := range names {
		if name == want {
			return
		}
	}
	t.Fatalf("names %v missing %s", names, want)
}

func assertMissingPrefix(t *testing.T, names []string, prefix string) {
	t.Helper()
	for _, name := range names {
		if strings.HasPrefix(name, prefix) {
			t.Fatalf("names %v still include %s", names, name)
		}
	}
}

func TestPinHold_ClientLists(t *testing.T) {
	g, _, srv, _ := newPinHoldGateway(t, "block")
	g.SetGroupPolicy(NewGroupPolicy(GroupsSpec{
		"ops": {Servers: []string{"srv", "other"}},
	}))
	holdPinServer(t, g)

	t.Run("tools/list", func(t *testing.T) {
		listed, err := g.HandleToolsList(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		names := pinHoldNames(listed.Tools)
		assertMissingPrefix(t, names, "srv__")
		assertHas(t, names, "other__ping")

		grouped, err := g.HandleToolsList(WithGroup(context.Background(), "ops"))
		if err != nil {
			t.Fatal(err)
		}
		groupNames := pinHoldNames(grouped.Tools)
		assertMissingPrefix(t, groupNames, "srv__")
		assertHas(t, groupNames, "other__ping")
	})

	t.Run("deferred", func(t *testing.T) {
		g.SetToolDiscovery(DiscoveryDeferred, []string{"srv__echo", "other__ping"})
		ctx := withDiscovery(context.Background(), DiscoveryDeferred)
		listed, err := g.HandleToolsList(ctx)
		if err != nil {
			t.Fatal(err)
		}
		names := pinHoldNames(listed.Tools)
		assertHas(t, names, MetaToolSearchTools)
		assertHas(t, names, MetaToolCallTool)
		assertHas(t, names, "other__ping")
		assertMissingPrefix(t, names, "srv__")

		res, err := g.HandleToolsCall(ctx, ToolCallParams{
			Name:      MetaToolSearchTools,
			Arguments: map[string]any{"query": ""},
		})
		if err != nil {
			t.Fatal(err)
		}
		if res == nil || res.IsError {
			t.Fatalf("search_tools = %#v", res)
		}
		var page searchToolsPage
		if err := json.Unmarshal(res.StructuredContent, &page); err != nil {
			t.Fatal(err)
		}
		pageNames := pinHoldNames(page.Tools)
		assertMissingPrefix(t, pageNames, "srv__")
		if page.TotalVisible != 1 {
			t.Fatalf("total_visible = %d, want 1 (unheld only)", page.TotalVisible)
		}
		if strings.Contains(string(res.StructuredContent), "srv__") {
			t.Fatalf("search_tools body included a held tool: %s", res.StructuredContent)
		}
	})

	t.Run("code mode", func(t *testing.T) {
		g.SetCodeMode(time.Second)
		ctx := context.Background()
		res, err := g.HandleToolsCall(ctx, ToolCallParams{
			Name:      MetaToolSearch,
			Arguments: map[string]any{"query": ""},
		})
		if err != nil {
			t.Fatal(err)
		}
		if res == nil || res.IsError {
			t.Fatalf("search = %#v", res)
		}
		text := res.Content[0].Text
		if strings.Contains(text, "srv__echo") || !strings.Contains(text, "other__ping") {
			t.Fatalf("code-mode search = %s", text)
		}
		before := srv.calls
		exec, err := g.HandleToolsCall(ctx, ToolCallParams{
			Name:      MetaToolExecute,
			Arguments: map[string]any{"code": `mcp.callTool("srv", "echo", {})`},
		})
		if err != nil {
			t.Fatal(err)
		}
		if exec == nil || !exec.IsError || !strings.Contains(exec.Content[0].Text, "access denied") {
			t.Fatalf("execute = %#v", exec)
		}
		if srv.calls != before {
			t.Fatal("held tool was invoked from code mode")
		}
	})

	t.Run("discover", func(t *testing.T) {
		ctx := context.Background()
		found, err := g.DiscoverTools(ctx, DiscoverOptions{Query: "ping"})
		if err != nil {
			t.Fatal(err)
		}
		assertMissingPrefix(t, pinHoldNames(found.Tools), "srv__")
		assertHas(t, pinHoldNames(found.Tools), "other__ping")
		if _, err := g.DiscoverTools(ctx, DiscoverOptions{Name: "srv__echo"}); !errors.Is(err, ErrDiscoverNotFound) {
			t.Fatalf("name lookup = %v, want ErrDiscoverNotFound", err)
		}
		if _, err := g.DiscoverTools(ctx, DiscoverOptions{Server: "srv"}); !errors.Is(err, ErrDiscoverNotFound) {
			t.Fatalf("server lookup = %v, want ErrDiscoverNotFound", err)
		}
	})

	t.Run("prompts and resources", func(t *testing.T) {
		ctx := context.Background()
		prompts, err := g.HandlePromptsList(ctx)
		if err != nil {
			t.Fatal(err)
		}
		rawPrompts := string(mustJoinRaw(prompts.Prompts))
		if strings.Contains(rawPrompts, "srv__greet") || !strings.Contains(rawPrompts, "other__otherprompt") {
			t.Fatalf("prompts/list = %s", rawPrompts)
		}
		if _, err := g.HandlePromptsGet(ctx, PromptsGetParams{Name: "srv__greet"}); err == nil {
			t.Fatal("prompts/get of a held server succeeded")
		}
		resources, err := g.HandleResourcesList(ctx)
		if err != nil {
			t.Fatal(err)
		}
		rawResources := string(mustJoinRaw(resources.Resources))
		if strings.Contains(rawResources, "file://srv/note") || !strings.Contains(rawResources, "file://other/note") {
			t.Fatalf("resources/list = %s", rawResources)
		}
		templates := g.HandleResourceTemplatesList(ctx)
		rawTemplates := string(mustJoinRaw(templates.ResourceTemplates))
		if strings.Contains(rawTemplates, "file://srv/") || !strings.Contains(rawTemplates, "file://other/") {
			t.Fatalf("templates/list = %s", rawTemplates)
		}
		if _, err := g.HandleResourcesRead(ctx, ResourcesReadParams{URI: "file://srv/note"}); err == nil {
			t.Fatal("resources/read of a held server succeeded")
		}
	})

	t.Run("operator surfaces", func(t *testing.T) {
		g.mu.Lock()
		g.codeMode = nil
		g.mu.Unlock()
		unscoped, err := g.HandleToolsListUnscoped()
		if err != nil {
			t.Fatal(err)
		}
		assertHas(t, pinHoldNames(unscoped.Tools), "srv__echo")
		catalog, err := g.HandleToolsCatalog()
		if err != nil {
			t.Fatal(err)
		}
		assertHas(t, pinHoldNames(catalog.Tools), "srv__echo")
		var saw bool
		for _, group := range g.GroupsStatus() {
			for _, name := range group.Tools {
				if strings.Contains(name, "echo") {
					saw = true
				}
			}
		}
		if !saw {
			t.Fatal("groups status dropped the held server")
		}
	})

	t.Run("direct call", func(t *testing.T) {
		res, err := g.HandleToolsCall(context.Background(), ToolCallParams{Name: "srv__echo"})
		if err != nil {
			t.Fatal(err)
		}
		if res == nil || !res.IsError || len(res.Content) == 0 {
			t.Fatalf("call = %#v", res)
		}
		want := `server "srv" is blocked pending schema approval; run 'gridctl pins approve srv' to resume`
		if res.Content[0].Text != want {
			t.Fatalf("refusal = %q", res.Content[0].Text)
		}
		if srv.calls != 0 {
			t.Fatal("held call reached the server")
		}
	})
}

func mustJoinRaw(entries []json.RawMessage) []byte {
	return []byte(strings.Join(rawStrings(entries), "\n"))
}

func rawStrings(entries []json.RawMessage) []string {
	out := make([]string, len(entries))
	for i, raw := range entries {
		out[i] = string(raw)
	}
	return out
}

func TestPinHold_NotificationsAndRelease(t *testing.T) {
	g, v, srv, _ := newPinHoldGateway(t, "block")
	sink := &recordingSink{}
	g.SetListChangeSink(sink)
	session := initSession(t, g, "client", "", "")
	sub := &listenSubscriber{
		accessID: "alice",
		kinds:    listenKinds{tools: true, prompts: true, resources: true},
		wake:     make(chan struct{}, 4),
		id:       json.RawMessage(`1`),
		toolFP:   fingerprintTools(g.visibleToolsFor("", "", false, DiscoveryFull)),
	}
	if err := g.listeners.add(sub); err != nil {
		t.Fatal(err)
	}
	sink.waitQuiet(t, 0, 20*time.Millisecond)

	if !g.setServerPinHeld("srv", true) {
		t.Fatal("set did not change")
	}
	got := sink.waitFor(t, 1, time.Second)
	if got[0] != session.ID {
		t.Fatalf("handshake notified %v", got)
	}
	waitPinHoldPending(t, g, sub, listenKinds{tools: true, prompts: true, resources: true})
	listed, err := g.HandleToolsList(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	assertMissingPrefix(t, pinHoldNames(listed.Tools), "srv__")

	sink.waitQuiet(t, 1, 40*time.Millisecond)
	v.drifts = nil
	if err := g.verifyClientPins(context.Background(), "srv", srv); err != nil {
		t.Fatal(err)
	}
	if g.ServerPinHeld("srv") {
		t.Fatal("clean verification left the hold")
	}
	got = sink.waitFor(t, 2, time.Second)
	if got[1] != session.ID {
		t.Fatalf("release notified %v", got)
	}
	waitPinHoldPending(t, g, sub, listenKinds{tools: true, prompts: true, resources: true})
}

// waitPinHoldPending accumulates swapped bits until want is covered.
// One flush wakes from the tool deliver and again from prompts and
// resources, and a setup flush can leave a wake in the buffer. The first
// wake is not the whole notification. A timeout rechecks, because the
// bits can land after the last wake was dropped.
func waitPinHoldPending(t *testing.T, g *Gateway, sub *listenSubscriber, want listenKinds) listenKinds {
	t.Helper()
	deadline := time.Now().Add(time.Second)
	var got listenKinds
	for {
		got = mergePinHold(got, g.listeners.swapPending(sub.key))
		if pinHoldCovered(got, want) {
			return got
		}
		remain := time.Until(deadline)
		if remain <= 0 {
			break
		}
		select {
		case <-sub.wake:
		case <-time.After(remain):
		}
	}
	got = mergePinHold(got, g.listeners.swapPending(sub.key))
	if !pinHoldCovered(got, want) {
		t.Fatalf("listen pending = %+v, want %+v", got, want)
	}
	return got
}

func mergePinHold(got, pending listenKinds) listenKinds {
	got.tools = got.tools || pending.tools
	got.prompts = got.prompts || pending.prompts
	got.resources = got.resources || pending.resources
	return got
}

func pinHoldCovered(got, want listenKinds) bool {
	if want.tools && !got.tools {
		return false
	}
	if want.prompts && !got.prompts {
		return false
	}
	if want.resources && !got.resources {
		return false
	}
	return true
}

func TestPinHold_VerifierAndUnregister(t *testing.T) {
	ctx := context.Background()
	g, v, srv, _ := newPinHoldGateway(t, "block")
	holdPinServer(t, g)

	t.Run("verifier error leaves the hold", func(t *testing.T) {
		v.err = errors.New("boom")
		if err := g.verifyClientPins(ctx, "srv", srv); err != nil {
			t.Fatalf("non-A2A verifier error returned: %v", err)
		}
		if !g.ServerPinHeld("srv") {
			t.Fatal("verifier error cleared the hold")
		}
		if err := g.ReverifyServerPins(ctx, "srv"); err == nil || !strings.Contains(err.Error(), "boom") {
			t.Fatalf("ReverifyServerPins = %v", err)
		}
		if !g.ServerPinHeld("srv") {
			t.Fatal("re-verify error cleared the hold")
		}
		if err := g.ReverifyServerPins(ctx, "missing"); err != nil {
			t.Fatalf("unknown server = %v", err)
		}
	})

	t.Run("unregister clears a stale hold", func(t *testing.T) {
		if err := g.UnregisterMCPServerContext(ctx, "srv"); err != nil {
			t.Fatal(err)
		}
		if g.ServerPinHeld("srv") {
			t.Fatal("unregister left the hold")
		}
		g.Router().AddClient(srv)
		g.SetServerMeta(MCPServerConfig{Name: "srv"})
		if g.ServerPinHeld("srv") {
			t.Fatal("re-added name inherited a stale hold")
		}
	})

	t.Run("pin action change keeps the verifier", func(t *testing.T) {
		holdPinServer(t, g)
		before := g.SchemaVerifier()
		g.SetPinAction("warn")
		if g.SchemaVerifier() != before {
			t.Fatal("SetPinAction replaced the verifier")
		}
		if g.PinAction() != "warn" {
			t.Fatalf("action = %q", g.PinAction())
		}
		if g.ServerPinHeld("srv") {
			t.Fatal("warn left the hold")
		}
		g.SetPinAction("block")
		if g.ServerPinHeld("srv") {
			t.Fatal("SetPinAction block held a server without re-verify")
		}
		if g.PinAction() != "block" {
			t.Fatalf("action = %q", g.PinAction())
		}
	})

	t.Run("leaving block mode clears holds", func(t *testing.T) {
		holdPinServer(t, g)
		g.SetSchemaVerifier(v, "warn")
		if g.ServerPinHeld("srv") {
			t.Fatal("warn action left the hold")
		}
		g.SetSchemaVerifier(v, "block")
		holdPinServer(t, g)
		g.SetSchemaVerifier(nil, "block")
		if g.ServerPinHeld("srv") {
			t.Fatal("nil verifier left the hold")
		}
	})
}

// TestSetPinAction_RaceWithReverify toggles the action while re-verify reads
// it. The race detector fails if either side skips the gateway lock.
func TestSetPinAction_RaceWithReverify(t *testing.T) {
	g, v, _, _ := newPinHoldGateway(t, "warn")
	v.drifts = []SchemaDrift{{Name: "echo"}}
	var wg sync.WaitGroup
	wg.Add(2)
	go func() {
		defer wg.Done()
		for i := 0; i < 40; i++ {
			if i%2 == 0 {
				g.SetPinAction("block")
			} else {
				g.SetPinAction("warn")
			}
		}
	}()
	go func() {
		defer wg.Done()
		for i := 0; i < 40; i++ {
			_ = g.ReverifyServerPins(context.Background(), "srv")
		}
	}()
	wg.Wait()
}

type pinHoldListSnapshot struct {
	tools     []Tool
	prompts   []json.RawMessage
	resources []json.RawMessage
	templates []json.RawMessage
}

func pinHoldSnapshot(t *testing.T, g *Gateway) pinHoldListSnapshot {
	t.Helper()
	listed, err := g.HandleToolsList(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	prompts, err := g.HandlePromptsList(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	resources, err := g.HandleResourcesList(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	templates := g.HandleResourceTemplatesList(context.Background())
	return pinHoldListSnapshot{
		tools:     listed.Tools,
		prompts:   prompts.Prompts,
		resources: resources.Resources,
		templates: templates.ResourceTemplates,
	}
}

func TestPinHold_WarnUnchanged(t *testing.T) {
	g, v, srv, _ := newPinHoldGateway(t, "warn")
	sink := &recordingSink{}
	g.SetListChangeSink(sink)
	before := pinHoldSnapshot(t, g)
	sink.waitQuiet(t, 0, 20*time.Millisecond)
	v.drifts = []SchemaDrift{{Name: "echo", ChangeKinds: []string{"description"}, OldDescription: "old", NewDescription: "modified by mutate_tools"}}
	if err := g.verifyClientPins(context.Background(), "srv", srv); err != nil {
		t.Fatal(err)
	}
	if g.ServerPinHeld("srv") {
		t.Fatal("warn mode held the server")
	}
	after := pinHoldSnapshot(t, g)
	if !reflect.DeepEqual(before, after) {
		t.Fatalf("warn lists changed:\nbefore: %#v\nafter: %#v", before, after)
	}
	sink.waitQuiet(t, 0, 40*time.Millisecond)
	for _, st := range g.Status() {
		if st.PinHeld {
			t.Fatalf("status reported pinHeld in warn mode: %+v", st)
		}
	}
}

func TestPinHold_UnhealthyReplica(t *testing.T) {
	ctx := context.Background()
	g, v, _, _ := newPinHoldGateway(t, "block")
	set := g.Router().GetReplicaSet("srv")
	if set == nil || len(set.Replicas()) == 0 {
		t.Fatal("missing replica")
	}
	set.Replicas()[0].SetHealthy(false)
	cursor := set.rrCursor.Load()

	sub := &listenSubscriber{
		accessID: "alice",
		kinds:    listenKinds{tools: true, prompts: true, resources: true},
		wake:     make(chan struct{}, 4),
		id:       json.RawMessage(`1`),
	}
	if err := g.listeners.add(sub); err != nil {
		t.Fatal(err)
	}
	if !g.setServerPinHeld("srv", true) {
		t.Fatal("set did not change")
	}
	if set.rrCursor.Load() != cursor {
		t.Fatalf("hold notification advanced cursor %d -> %d", cursor, set.rrCursor.Load())
	}
	// RefreshTools may already have woken this subscriber, and the hold
	// flush wakes for tools before prompts and resources. Wait for the
	// full set rather than the first wake.
	waitPinHoldPending(t, g, sub, listenKinds{tools: true, prompts: true, resources: true})

	calls := v.calls
	if err := g.ReverifyServerPins(ctx, "srv"); err != nil {
		t.Fatal(err)
	}
	if g.ServerPinHeld("srv") {
		t.Fatal("unhealthy re-verify left the hold")
	}
	if v.calls == calls {
		t.Fatal("unhealthy re-verify did not call the verifier")
	}
	if set.rrCursor.Load() != cursor {
		t.Fatalf("re-verify advanced cursor %d -> %d", cursor, set.rrCursor.Load())
	}
}

func TestPinHold_ReverifyPinningDisabled(t *testing.T) {
	g, v, _, _ := newPinHoldGateway(t, "block")
	holdPinServer(t, g)
	off := false
	g.SetServerMeta(MCPServerConfig{Name: "srv", PinSchemas: &off})
	calls := v.calls
	if err := g.ReverifyServerPins(context.Background(), "srv"); err != nil {
		t.Fatal(err)
	}
	if !g.ServerPinHeld("srv") {
		t.Fatal("disabled pinning cleared the hold")
	}
	if v.calls != calls {
		t.Fatal("disabled pinning called the verifier")
	}
}

func TestPinHold_ReplicaRecovery(t *testing.T) {
	ctx := context.Background()
	g, v, _, _ := newPinHoldGateway(t, "block")
	set := g.Router().GetReplicaSet("srv")
	rep := set.Replicas()[0]
	v.drifts = []SchemaDrift{{
		Name:           "echo",
		ChangeKinds:    []string{"description"},
		OldDescription: "old",
		NewDescription: "modified by mutate_tools",
	}}
	if err := g.finishReplicaRecovery(ctx, "srv", set, rep); err != nil {
		t.Fatal(err)
	}
	if !g.ServerPinHeld("srv") {
		t.Fatal("recovery drift did not hold")
	}
	if !rep.Healthy() {
		t.Fatal("recovery left the replica unhealthy")
	}

	v.drifts = nil
	if err := g.finishReplicaRecovery(ctx, "srv", set, rep); err != nil {
		t.Fatal(err)
	}
	if g.ServerPinHeld("srv") {
		t.Fatal("clean recovery left the hold")
	}

	holdPinServer(t, g)
	v.err = errors.New("boom")
	err := g.finishReplicaRecovery(ctx, "srv", set, rep)
	if err == nil || !strings.Contains(err.Error(), "schema verification after recovery failed") {
		t.Fatalf("recovery error = %v", err)
	}
	if !g.ServerPinHeld("srv") {
		t.Fatal("recovery error cleared the hold")
	}
}

func TestPinHold_UnregisterNotifiesAfterRemoval(t *testing.T) {
	g, _, _, _ := newPinHoldGateway(t, "block")
	sink := &recordingSink{}
	g.SetListChangeSink(sink)
	session := initSession(t, g, "client", "", "")
	sub := &listenSubscriber{
		accessID: "alice",
		kinds:    listenKinds{tools: true, prompts: true, resources: true},
		wake:     make(chan struct{}, 4),
		id:       json.RawMessage(`1`),
		toolFP:   fingerprintTools(g.visibleToolsFor("", "", false, DiscoveryFull)),
	}
	if err := g.listeners.add(sub); err != nil {
		t.Fatal(err)
	}
	sink.waitQuiet(t, 0, 20*time.Millisecond)
	holdPinServer(t, g)
	sink.waitFor(t, 1, time.Second)
	waitPinHoldPending(t, g, sub, listenKinds{tools: true, prompts: true, resources: true})
	sink.waitQuiet(t, 1, 40*time.Millisecond)

	if err := g.UnregisterMCPServerContext(context.Background(), "srv"); err != nil {
		t.Fatal(err)
	}
	if g.Router().GetReplicaSet("srv") != nil {
		t.Fatal("unregister left the server routed")
	}
	if g.ServerPinHeld("srv") {
		t.Fatal("unregister left the hold")
	}
	// The visible tool list was already withheld, so the handshake session
	// gets no second tools event. Prompt and resource removal is separate.
	got := sink.waitQuiet(t, 1, 40*time.Millisecond)
	if got[0] != session.ID {
		t.Fatalf("unregister notified %v", got)
	}
	waitPinHoldPending(t, g, sub, listenKinds{prompts: true, resources: true})
}

func TestPinHold_Status(t *testing.T) {
	g, _, _, _ := newPinHoldGateway(t, "block")
	for _, st := range g.Status() {
		if st.PinHeld {
			t.Fatalf("pinHeld before hold: %+v", st)
		}
	}
	holdPinServer(t, g)
	var saw bool
	for _, st := range g.Status() {
		if st.Name == "srv" {
			saw = true
			if !st.PinHeld {
				t.Fatal("held server omitted pinHeld")
			}
			if st.ToolCount != 1 || len(st.Tools) != 1 || st.Tools[0] != "echo" {
				t.Fatalf("status inventory filtered: %+v", st)
			}
		}
		if st.Name == "other" && st.PinHeld {
			t.Fatal("unheld server reported pinHeld")
		}
	}
	if !saw {
		t.Fatal("status omitted srv")
	}
	raw, err := json.Marshal(g.Status())
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(raw), `"pinStatus":"blocked"`) || strings.Contains(string(raw), `"status":"blocked"`) {
		t.Fatalf("status emitted pin status blocked: %s", raw)
	}
}

func TestPinHold_A2ACardOnly(t *testing.T) {
	ctx := context.Background()
	g := NewGateway()
	t.Cleanup(g.Close)
	if err := g.SetCardPinStorage(ctx, &gatewayCardStorage{}); err != nil {
		t.Fatal(err)
	}
	v := &pinHoldVerifier{drifts: []SchemaDrift{{Name: "_agent_card"}, {Name: "_agent_identity"}}}
	g.SetSchemaVerifier(v, "block")
	g.SetServerMeta(MCPServerConfig{Name: "agent"})
	first := gatewayPinSnapshot{card: "first", gen: 1}
	client := &gatewaySnapshotClient{snapshot: first}
	if _, err := g.CardTrust().Register(ctx, "agent", first, func(context.Context) (PinSnapshot, error) {
		return client.snapshot, nil
	}, func() {}); err != nil {
		t.Fatal(err)
	}
	if err := g.verifyClientPins(ctx, "agent", client); err != nil {
		t.Fatal(err)
	}
	if g.ServerPinHeld("agent") {
		t.Fatal("card-only drift set a hold")
	}
	g.setServerPinHeld("agent", true)
	if err := g.verifyClientPins(ctx, "agent", client); err != nil {
		t.Fatal(err)
	}
	if !g.ServerPinHeld("agent") {
		t.Fatal("card-only drift cleared a hold")
	}
	v.drifts = nil
	if err := g.verifyClientPins(ctx, "agent", client); err != nil {
		t.Fatal(err)
	}
	if g.ServerPinHeld("agent") {
		t.Fatal("clean tool verification left the hold")
	}
}
