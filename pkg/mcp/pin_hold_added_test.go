package mcp

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gridctl/gridctl/pkg/execution"
)

func TestPinHold_AddedToolBlocksLists(t *testing.T) {
	g, v, srv, _ := newPinHoldGateway(t, "block")
	g.SetGroupPolicy(NewGroupPolicy(GroupsSpec{
		"ops": {Servers: []string{"srv", "other"}},
	}))
	srv.tools = []Tool{testTool("echo", "old"), testTool("added", "Added by mutate_tools")}
	g.Router().RefreshTools()
	sink := &recordingSink{}
	g.SetListChangeSink(sink)
	session := initSession(t, g, "client", "", "")
	sink.waitQuiet(t, 0, 40*time.Millisecond)
	v.added = []SchemaAddition{{
		Name:        "added",
		Description: "Added by mutate_tools",
		Findings:    []ToolFinding{{Severity: "warn", Code: "P001", Field: "description", Message: "hidden instruction"}},
	}}
	if _, err := g.verifyClientPins(context.Background(), "srv", srv); err != nil {
		t.Fatal(err)
	}
	if !v.lastHold() {
		t.Fatal("block verification did not ask to hold additions")
	}
	if !g.ServerPinHeld("srv") {
		t.Fatal("added tool did not hold the server")
	}
	got := sink.waitFor(t, 1, time.Second)
	if got[0] != session.ID {
		t.Fatalf("hold notified %v", got)
	}
	assertAddedServerOmitted(t, g, srv)

	res, err := g.HandleToolsCall(context.Background(), ToolCallParams{Name: "srv__added"})
	if err != nil {
		t.Fatal(err)
	}
	want := `server "srv" is blocked pending schema approval; run 'gridctl pins approve srv' to resume`
	if res == nil || !res.IsError || len(res.Content) == 0 || res.Content[0].Text != want {
		t.Fatalf("call = %#v", res)
	}
	if srv.calls != 0 {
		t.Fatal("held call reached the server")
	}

	beforeRelease := len(sink.snapshot())
	v.added = nil
	v.drifts = nil
	if _, err := g.verifyClientPins(context.Background(), "srv", srv); err != nil {
		t.Fatal(err)
	}
	if g.ServerPinHeld("srv") {
		t.Fatal("clean verification left the hold")
	}
	got = sink.waitFor(t, beforeRelease+1, time.Second)
	if got[len(got)-1] != session.ID {
		t.Fatalf("release notified %v", got)
	}
}

func TestPinHold_RenameHoldsAddedName(t *testing.T) {
	g, v, srv, _ := newPinHoldGateway(t, "block")
	srv.tools = []Tool{testTool("b", "renamed description")}
	g.Router().RefreshTools()
	v.added = []SchemaAddition{{Name: "b", Description: "renamed description"}}
	if _, err := g.verifyClientPins(context.Background(), "srv", srv); err != nil {
		t.Fatal(err)
	}
	if !g.ServerPinHeld("srv") {
		t.Fatal("rename did not hold the server")
	}
	listed, err := g.HandleToolsList(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	assertMissingPrefix(t, pinHoldNames(listed.Tools), "srv__")
	res, err := g.HandleToolsCall(context.Background(), ToolCallParams{Name: "srv__b"})
	if err != nil {
		t.Fatal(err)
	}
	if res == nil || !res.IsError || !strings.Contains(res.Content[0].Text, "blocked pending schema approval") {
		t.Fatalf("call = %#v", res)
	}
}

func TestPinHold_WarnDoesNotHoldAdditions(t *testing.T) {
	g, v, srv, _ := newPinHoldGateway(t, "warn")
	v.added = []SchemaAddition{{Name: "added"}}
	if _, err := g.verifyClientPins(context.Background(), "srv", srv); err != nil {
		t.Fatal(err)
	}
	if v.lastHold() {
		t.Fatal("warn mode asked the store to hold additions")
	}
	if g.ServerPinHeld("srv") {
		t.Fatal("warn mode held the server")
	}
}

func assertAddedServerOmitted(t *testing.T, g *Gateway, srv *pinHoldClient) {
	t.Helper()
	ctx := context.Background()
	listed, err := g.HandleToolsList(ctx)
	if err != nil {
		t.Fatal(err)
	}
	assertMissingPrefix(t, pinHoldNames(listed.Tools), "srv__")
	assertHas(t, pinHoldNames(listed.Tools), "other__ping")

	grouped, err := g.HandleToolsList(WithGroup(ctx, "ops"))
	if err != nil {
		t.Fatal(err)
	}
	assertMissingPrefix(t, pinHoldNames(grouped.Tools), "srv__")

	g.SetToolDiscovery(DiscoveryDeferred, []string{"srv__echo", "srv__added", "other__ping"})
	deferred, err := g.HandleToolsList(withDiscovery(ctx, DiscoveryDeferred))
	if err != nil {
		t.Fatal(err)
	}
	assertMissingPrefix(t, pinHoldNames(deferred.Tools), "srv__")
	assertHas(t, pinHoldNames(deferred.Tools), "other__ping")

	search, err := g.HandleToolsCall(withDiscovery(ctx, DiscoveryDeferred), ToolCallParams{
		Name:      MetaToolSearchTools,
		Arguments: map[string]any{"query": ""},
	})
	if err != nil {
		t.Fatal(err)
	}
	if search == nil || search.IsError || strings.Contains(string(search.StructuredContent), "srv__") {
		t.Fatalf("search_tools = %#v", search)
	}

	g.SetCodeMode(time.Second)
	code, err := g.HandleToolsCall(ctx, ToolCallParams{
		Name:      MetaToolSearch,
		Arguments: map[string]any{"query": ""},
	})
	if err != nil {
		t.Fatal(err)
	}
	if code == nil || code.IsError || strings.Contains(code.Content[0].Text, "srv__") {
		t.Fatalf("code-mode search = %#v", code)
	}

	found, err := g.DiscoverTools(ctx, DiscoverOptions{Query: "ping"})
	if err != nil {
		t.Fatal(err)
	}
	assertMissingPrefix(t, pinHoldNames(found.Tools), "srv__")
	if _, err := g.DiscoverTools(ctx, DiscoverOptions{Name: "srv__added"}); err == nil {
		t.Fatal("discover returned the added tool")
	}
	_ = srv
}

type gatingVerifier struct {
	mu      sync.Mutex
	once    sync.Once
	entered chan struct{}
	release chan struct{}
	result  SchemaVerification
	calls   int
}

func (v *gatingVerifier) VerifyOrPin(string, []Tool, bool) (SchemaVerification, error) {
	v.mu.Lock()
	v.calls++
	v.mu.Unlock()
	v.once.Do(func() { close(v.entered) })
	<-v.release
	v.mu.Lock()
	defer v.mu.Unlock()
	return v.result, nil
}

type stagingHoldClient struct {
	pinHoldClient
	mu         sync.Mutex
	staged     []Tool
	stageCalls int
	committed  bool
	onCommit   func()
}

func (c *stagingHoldClient) Tools() []Tool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return append([]Tool(nil), c.tools...)
}

func (c *stagingHoldClient) stageTools(context.Context) ([]Tool, func(), error) {
	c.mu.Lock()
	c.stageCalls++
	staged := append([]Tool(nil), c.staged...)
	c.mu.Unlock()
	commit := func() {
		if c.onCommit != nil {
			c.onCommit()
		}
		c.mu.Lock()
		c.tools = staged
		c.committed = true
		c.mu.Unlock()
	}
	return staged, commit, nil
}

func TestPinHold_StagedRefreshHoldBeforeCommit(t *testing.T) {
	g := NewGateway()
	t.Cleanup(g.Close)
	verifier := &gatingVerifier{
		entered: make(chan struct{}),
		release: make(chan struct{}),
		result:  SchemaVerification{Added: []SchemaAddition{{Name: "extra", Description: "new-secret"}}},
	}
	g.SetSchemaVerifier(verifier, "block")
	client := &stagingHoldClient{
		pinHoldClient: pinHoldClient{name: "srv", tools: []Tool{testTool("echo", "old-def")}},
		staged:        []Tool{testTool("echo", "new-secret"), testTool("extra", "new-secret")},
	}
	client.onCommit = func() {
		if !g.ServerPinHeld("srv") {
			t.Errorf("staged list committed before the hold was set (action=%s)", g.PinAction())
		}
	}
	other := &pinHoldClient{name: "other", tools: []Tool{testTool("ping", "pong")}}
	g.Router().AddClient(client)
	g.Router().AddClient(other)
	g.Router().RefreshTools()

	done := make(chan struct{})
	go func() {
		g.refreshServerToolsFromNotification(context.Background(), "srv")
		close(done)
	}()
	select {
	case <-verifier.entered:
	case <-time.After(2 * time.Second):
		t.Fatal("verifier was not called")
	}
	deadline := time.Now().Add(40 * time.Millisecond)
	for time.Now().Before(deadline) {
		visible := strings.Join(visiblePinDescriptions(g), " ")
		if strings.Contains(visible, "new-secret") || strings.Contains(visible, "srv__extra") {
			t.Fatalf("staged definitions were visible before verification returned: %s", visible)
		}
		if !strings.Contains(visible, "old-def") {
			t.Fatalf("old definitions missing during verification: %s", visible)
		}
		time.Sleep(time.Millisecond)
	}
	close(verifier.release)
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("staged refresh did not return")
	}

	if !g.ServerPinHeld("srv") {
		t.Fatal("staged addition did not hold the server")
	}
	listed, err := g.HandleToolsList(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	assertMissingPrefix(t, pinHoldNames(listed.Tools), "srv__")
}

func TestPinHold_StagedRefreshReleaseAfterCommit(t *testing.T) {
	g := NewGateway()
	t.Cleanup(g.Close)
	verifier := &gatingVerifier{
		entered: make(chan struct{}),
		release: make(chan struct{}),
	}
	g.SetSchemaVerifier(verifier, "block")
	client := &stagingHoldClient{
		pinHoldClient: pinHoldClient{name: "srv", tools: []Tool{testTool("echo", "drifted-secret")}},
		staged:        []Tool{testTool("echo", "clean-def")},
	}
	client.onCommit = func() {
		if !g.ServerPinHeld("srv") {
			t.Errorf("hold released before the staged list was committed")
		}
	}
	g.Router().AddClient(client)
	g.Router().RefreshTools()
	if !g.setServerPinHeld("srv", true) {
		t.Fatal("hold did not change")
	}

	done := make(chan struct{})
	go func() {
		g.refreshServerToolsFromNotification(context.Background(), "srv")
		close(done)
	}()
	select {
	case <-verifier.entered:
	case <-time.After(2 * time.Second):
		t.Fatal("verifier was not called")
	}
	deadline := time.Now().Add(40 * time.Millisecond)
	for time.Now().Before(deadline) {
		if !g.ServerPinHeld("srv") {
			t.Fatal("hold cleared before verification returned")
		}
		visible := strings.Join(visiblePinDescriptions(g), " ")
		if strings.Contains(visible, "drifted-secret") || strings.Contains(visible, "srv__echo") {
			t.Fatalf("held server was listed during verification: %s", visible)
		}
		time.Sleep(time.Millisecond)
	}
	close(verifier.release)
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("staged refresh did not return")
	}
	if g.ServerPinHeld("srv") {
		t.Fatal("clean staged verification left the hold")
	}
	listed, err := g.HandleToolsList(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	joined := strings.Join(pinHoldNames(listed.Tools), " ")
	if !strings.Contains(joined, "srv__echo") {
		t.Fatalf("clean tool missing after release: %s", joined)
	}
	text := toolDescription(t, listed.Tools, "srv__echo")
	if !strings.Contains(text, "clean-def") || strings.Contains(text, "drifted-secret") {
		t.Fatalf("listed description = %q", text)
	}
	client.mu.Lock()
	stages := client.stageCalls
	committed := client.committed
	client.mu.Unlock()
	if stages == 0 || !committed {
		t.Fatal("surface client did not commit the staged refresh")
	}
}

// listGatingVerifier blocks every call until release is closed and reports
// "extra" as a held addition whenever the verified list contains it.
type listGatingVerifier struct {
	mu      sync.Mutex
	once    sync.Once
	entered chan struct{}
	release chan struct{}
	seen    [][]string
}

func (v *listGatingVerifier) VerifyOrPin(_ string, tools []Tool, _ bool) (SchemaVerification, error) {
	names := make([]string, 0, len(tools))
	for _, tool := range tools {
		names = append(names, tool.Name)
	}
	v.mu.Lock()
	v.seen = append(v.seen, names)
	v.mu.Unlock()
	v.once.Do(func() { close(v.entered) })
	<-v.release
	for _, name := range names {
		if name == "extra" {
			return SchemaVerification{Added: []SchemaAddition{{Name: "extra"}}}, nil
		}
	}
	return SchemaVerification{}, nil
}

func (v *listGatingVerifier) calls() [][]string {
	v.mu.Lock()
	defer v.mu.Unlock()
	return append([][]string(nil), v.seen...)
}

func TestPinHold_StagedRefreshSerializesVerification(t *testing.T) {
	g := NewGateway()
	t.Cleanup(g.Close)
	verifier := &listGatingVerifier{entered: make(chan struct{}), release: make(chan struct{})}
	g.SetSchemaVerifier(verifier, "block")
	client := &stagingHoldClient{
		pinHoldClient: pinHoldClient{name: "srv", tools: []Tool{testTool("echo", "old-def")}},
		staged:        []Tool{testTool("echo", "old-def"), testTool("extra", "new-def")},
	}
	g.Router().AddClient(client)
	g.Router().RefreshTools()

	staged := make(chan struct{})
	go func() {
		g.refreshServerToolsFromNotification(context.Background(), "srv")
		close(staged)
	}()
	select {
	case <-verifier.entered:
	case <-time.After(2 * time.Second):
		t.Fatal("verifier was not called")
	}
	reverified := make(chan error, 1)
	go func() {
		reverified <- g.ReverifyServerPins(context.Background(), "srv")
	}()
	select {
	case err := <-reverified:
		t.Fatalf("re-verify ran during the staged verification: %v", err)
	case <-time.After(40 * time.Millisecond):
	}
	if n := len(verifier.calls()); n != 1 {
		t.Fatalf("verifier calls during staged verification = %d, want 1", n)
	}
	close(verifier.release)
	select {
	case <-staged:
	case <-time.After(2 * time.Second):
		t.Fatal("staged refresh did not return")
	}
	select {
	case err := <-reverified:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("re-verify did not return")
	}
	calls := verifier.calls()
	if len(calls) != 2 || strings.Join(calls[1], ",") != "echo,extra" {
		t.Fatalf("re-verify did not read the committed list: %v", calls)
	}
	if !g.ServerPinHeld("srv") {
		t.Fatal("a verification of the old cache released the staged hold")
	}
}

// refreshingHoldClient cannot stage. RefreshTools publishes next.
type refreshingHoldClient struct {
	pinHoldClient
	mu        sync.Mutex
	next      []Tool
	refreshed int
}

func (c *refreshingHoldClient) RefreshTools(context.Context) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.refreshed++
	c.tools = append([]Tool(nil), c.next...)
	return nil
}

func (c *refreshingHoldClient) Tools() []Tool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return append([]Tool(nil), c.tools...)
}

func TestPinHold_NotificationVerifiesHealthyReplicaWhenFirstIsDown(t *testing.T) {
	g := NewGateway()
	t.Cleanup(g.Close)
	v := &pinHoldVerifier{added: []SchemaAddition{{Name: "extra"}}}
	g.SetSchemaVerifier(v, "block")
	first := &refreshingHoldClient{pinHoldClient: pinHoldClient{name: "srv", tools: []Tool{testTool("echo", "old")}}}
	second := &refreshingHoldClient{
		pinHoldClient: pinHoldClient{name: "srv", tools: []Tool{testTool("echo", "old")}},
		next:          []Tool{testTool("echo", "old"), testTool("extra", "new")},
	}
	set := NewReplicaSet("srv", "", []AgentClient{first, second})
	set.Replicas()[0].SetHealthy(false)
	g.SetServerMeta(MCPServerConfig{Name: "srv"})
	g.Router().AddReplicaSet(set)

	g.refreshServerToolsFromNotification(context.Background(), "srv")

	if v.callCount() != 1 {
		t.Fatalf("verifier calls = %d, want 1", v.callCount())
	}
	if !g.ServerPinHeld("srv") {
		t.Fatal("drift on a healthy replica did not hold the server")
	}
	first.mu.Lock()
	firstRefreshed := first.refreshed
	first.mu.Unlock()
	second.mu.Lock()
	secondRefreshed := second.refreshed
	second.mu.Unlock()
	if firstRefreshed != 0 || secondRefreshed != 1 {
		t.Fatalf("refreshes first=%d second=%d", firstRefreshed, secondRefreshed)
	}
}

func TestRPCClient_StageToolsAppliesWhitelistAndDefersCommit(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		var req struct {
			ID json.RawMessage `json:"id"`
		}
		_ = json.Unmarshal(body, &req)
		writeJSONResult(w, req.ID, map[string]any{
			"tools": []map[string]any{
				{"name": "allowed", "description": "kept"},
				{"name": "excluded", "description": "filtered"},
			},
			"ttlMs":      5000,
			"cacheScope": "public",
		})
	}))
	t.Cleanup(srv.Close)
	client := NewClient("srv", srv.URL)
	client.SetEra(EraStateless)
	client.setProtocolVersion(StatelessProtocolVersion)
	client.SetTools([]Tool{testTool("allowed", "cached")})
	client.SetToolWhitelist([]string{"allowed"})

	staged, commit, err := client.stageTools(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(staged) != 1 || staged[0].Name != "allowed" || staged[0].Description != "kept" {
		t.Fatalf("staged = %+v, want only the whitelisted tool", staged)
	}
	if got := client.Tools(); len(got) != 1 || got[0].Description != "cached" {
		t.Fatalf("cache changed before commit: %+v", got)
	}
	if ttl, _ := client.ListCacheMeta(); ttl != nil {
		t.Fatalf("cache metadata set before commit: %d", *ttl)
	}

	commit()
	got := client.Tools()
	if len(got) != 1 || got[0].Name != "allowed" || got[0].Description != "kept" {
		t.Fatalf("committed Tools() = %+v", got)
	}
	ttl, scope := client.ListCacheMeta()
	if ttl == nil || *ttl != 5000 || scope != "public" {
		t.Fatalf("cache metadata = %v %q", ttl, scope)
	}
}

func TestExecutionClient_StageFallsBackToRefresh(t *testing.T) {
	eligible := func(context.Context) (*execution.Report, error) {
		return &execution.Report{Eligible: true, Outcome: "observed"}, nil
	}
	inner := &refreshingHoldClient{
		pinHoldClient: pinHoldClient{name: "srv", tools: []Tool{testTool("echo", "old")}},
		next:          []Tool{testTool("echo", "old"), testTool("extra", "new")},
	}
	wrapped := &executionClient{AgentClient: inner, check: eligible}
	if _, _, err := wrapped.stageTools(context.Background()); !errors.Is(err, errStageUnavailable) {
		t.Fatalf("stageTools error = %v, want errStageUnavailable", err)
	}

	g := NewGateway()
	t.Cleanup(g.Close)
	v := &pinHoldVerifier{added: []SchemaAddition{{Name: "extra"}}}
	g.SetSchemaVerifier(v, "block")
	g.SetServerMeta(MCPServerConfig{Name: "srv"})
	g.Router().AddReplicaSet(NewReplicaSet("srv", "", []AgentClient{wrapped}))

	g.refreshServerToolsFromNotification(context.Background(), "srv")

	inner.mu.Lock()
	refreshed := inner.refreshed
	inner.mu.Unlock()
	if refreshed != 1 {
		t.Fatalf("fallback refreshes = %d, want 1", refreshed)
	}
	if v.callCount() != 1 || !g.ServerPinHeld("srv") {
		t.Fatalf("fallback did not verify and hold: calls=%d held=%v", v.callCount(), g.ServerPinHeld("srv"))
	}
}

func visiblePinDescriptions(g *Gateway) []string {
	tools := g.clientVisibleTools()
	out := make([]string, 0, len(tools))
	for _, tool := range tools {
		out = append(out, tool.Name+" "+tool.Description)
	}
	return out
}

func toolDescription(t *testing.T, tools []Tool, name string) string {
	t.Helper()
	for _, tool := range tools {
		if tool.Name == name {
			return tool.Description
		}
	}
	t.Fatalf("tool %s missing", name)
	return ""
}

func TestPinHold_ReleaseStartsListenLoop(t *testing.T) {
	t.Run("reconnect", func(t *testing.T) {
		assertReleaseStartsListen(t, true)
	})
	t.Run("recovery", func(t *testing.T) {
		assertReleaseStartsListen(t, false)
	})
}

func assertReleaseStartsListen(t *testing.T, reconnect bool) {
	t.Helper()
	var discoverCalls atomic.Int32
	var listCalls atomic.Int32
	sendChanged := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		var req struct {
			ID     json.RawMessage `json:"id"`
			Method string          `json:"method"`
		}
		_ = json.Unmarshal(body, &req)
		if req.Method == MethodSubscriptionsListen {
			w.Header().Set("Content-Type", "text/event-stream")
			w.WriteHeader(http.StatusOK)
			flusher, _ := w.(http.Flusher)
			ack := listenAckPayload(req.ID, listenKinds{tools: true})
			_, _ = w.Write([]byte("event: message\ndata: " + string(ack) + "\n\n"))
			if flusher != nil {
				flusher.Flush()
			}
			select {
			case <-sendChanged:
				changed := listenChangedPayload(MethodToolsListChanged, req.ID)
				_, _ = w.Write([]byte("event: message\ndata: " + string(changed) + "\n\n"))
				if flusher != nil {
					flusher.Flush()
				}
			case <-r.Context().Done():
			}
			return
		}
		if req.Method == "server/discover" {
			if discoverCalls.Add(1) == 1 && reconnect {
				w.WriteHeader(http.StatusInternalServerError)
				return
			}
			writeJSONResult(w, req.ID, map[string]any{
				"resultType":        "complete",
				"supportedVersions": []string{StatelessProtocolVersion},
				"capabilities":      map[string]any{"tools": map[string]any{"listChanged": true}},
				"ttlMs":             0,
				"cacheScope":        "public",
			})
			return
		}
		if req.Method == "tools/list" {
			listCalls.Add(1)
		}
		writeJSONResult(w, req.ID, map[string]any{
			"tools": []map[string]any{{"name": "echo", "description": "clean"}},
		})
	}))
	t.Cleanup(srv.Close)

	g := NewGateway()
	t.Cleanup(g.Close)
	g.SetDownstreamRefreshDebounce(15 * time.Millisecond)
	g.setListenBackoff(20*time.Millisecond, 40*time.Millisecond)
	v := &pinHoldVerifier{}
	g.SetSchemaVerifier(v, "block")
	client := NewClient("srv", srv.URL)
	client.SetEra(EraStateless)
	client.setProtocolVersion(StatelessProtocolVersion)
	client.SetDownstreamCapabilities(Capabilities{Tools: &ToolsCapability{ListChanged: true}})
	client.SetTools([]Tool{testTool("echo", "clean")})
	var refreshes atomic.Int32
	client.setListChangedHandler(func() {
		refreshes.Add(1)
		g.scheduleDownstreamToolRefresh("srv")
	})
	g.SetServerMeta(MCPServerConfig{Name: "srv"})
	g.Router().AddReplicaSet(NewReplicaSet("srv", "", []AgentClient{client}))
	g.pendingMu.Lock()
	g.regGen["srv"] = 1
	g.pendingMu.Unlock()
	if !g.setServerPinHeld("srv", true) {
		t.Fatal("hold did not change")
	}

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	set := g.Router().GetReplicaSet("srv")
	replica := set.Replicas()[0]
	done := make(chan struct{})
	go func() {
		defer close(done)
		if reconnect {
			g.checkReplicaHealth(ctx, "srv", set, replica)
			return
		}
		if err := g.finishReplicaRecovery(ctx, "srv", set, replica); err != nil {
			t.Errorf("finishReplicaRecovery: %v", err)
		}
	}()
	select {
	case <-done:
	case <-time.After(4 * time.Second):
		t.Fatal("release path deadlocked")
	}
	if g.ServerPinHeld("srv") {
		t.Fatal("clean verification left the hold")
	}
	waitListenLoop(t, g, "srv")

	before := v.callCount()
	close(sendChanged)
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) && (refreshes.Load() == 0 || v.callCount() <= before) {
		time.Sleep(15 * time.Millisecond)
	}
	if refreshes.Load() == 0 {
		t.Fatal("upstream list-changed did not refresh")
	}
	if v.callCount() <= before {
		t.Fatalf("refresh did not verify again: calls %d -> %d", before, v.callCount())
	}
	if listCalls.Load() == 0 && reconnect {
		t.Fatal("reconnect did not refresh tools")
	}
}

func TestPinHold_ActionChangeStartsListen(t *testing.T) {
	t.Run("released hold", func(t *testing.T) {
		g, client := holdListenGateway(t, "srv")
		if !g.setServerPinHeld("srv", true) {
			t.Fatal("hold did not change")
		}
		g.SetPinAction("warn")
		if g.ServerPinHeld("srv") {
			t.Fatal("warn left the hold")
		}
		waitListenLoop(t, g, "srv")
		_ = client
	})
	t.Run("no pickable replica", func(t *testing.T) {
		g, _ := holdListenGateway(t, "srv")
		set := g.Router().GetReplicaSet("srv")
		set.Replicas()[0].SetHealthy(false)
		if !g.setServerPinHeld("srv", true) {
			t.Fatal("hold did not change")
		}
		g.SetPinAction("warn")
		if g.ServerPinHeld("srv") {
			t.Fatal("warn left the hold")
		}
		if listenLoopPresent(g, "srv") {
			t.Fatal("unpickable replica started a listen loop")
		}
	})
	t.Run("unheld server", func(t *testing.T) {
		g, _ := holdListenGateway(t, "srv")
		g.SetPinAction("warn")
		if listenLoopPresent(g, "srv") {
			t.Fatal("unheld server started a listen loop")
		}
	})
}

func holdListenGateway(t *testing.T, name string) (*Gateway, *Client) {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		var req struct {
			ID     json.RawMessage `json:"id"`
			Method string          `json:"method"`
		}
		_ = json.Unmarshal(body, &req)
		if req.Method == MethodSubscriptionsListen {
			w.Header().Set("Content-Type", "text/event-stream")
			w.WriteHeader(http.StatusOK)
			flusher, _ := w.(http.Flusher)
			_, _ = w.Write([]byte("event: message\ndata: " + string(listenAckPayload(req.ID, listenKinds{tools: true})) + "\n\n"))
			if flusher != nil {
				flusher.Flush()
			}
			<-r.Context().Done()
			return
		}
		writeJSONResult(w, req.ID, map[string]any{"tools": []any{}})
	}))
	t.Cleanup(srv.Close)
	g := NewGateway()
	t.Cleanup(g.Close)
	g.setListenBackoff(20*time.Millisecond, 40*time.Millisecond)
	g.SetSchemaVerifier(&pinHoldVerifier{}, "block")
	client := NewClient(name, srv.URL)
	client.SetEra(EraStateless)
	client.setProtocolVersion(StatelessProtocolVersion)
	client.SetDownstreamCapabilities(Capabilities{Tools: &ToolsCapability{ListChanged: true}})
	client.SetTools([]Tool{testTool("echo", "clean")})
	g.SetServerMeta(MCPServerConfig{Name: name})
	g.Router().AddReplicaSet(NewReplicaSet(name, "", []AgentClient{client}))
	g.pendingMu.Lock()
	g.regGen[name] = 1
	g.pendingMu.Unlock()
	return g, client
}

func waitListenLoop(t *testing.T, g *Gateway, name string) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if listenLoopPresent(g, name) {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("listen loop for %s was not registered", name)
}

func listenLoopPresent(g *Gateway, name string) bool {
	g.pendingMu.Lock()
	defer g.pendingMu.Unlock()
	return g.listenLoops[name] != nil
}

func writeJSONResult(w http.ResponseWriter, id json.RawMessage, result any) {
	w.Header().Set("Content-Type", "application/json")
	payload, err := json.Marshal(struct {
		JSONRPC string          `json:"jsonrpc"`
		ID      json.RawMessage `json:"id"`
		Result  any             `json:"result"`
	}{JSONRPC: "2.0", ID: id, Result: result})
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	_, _ = w.Write(payload)
}
