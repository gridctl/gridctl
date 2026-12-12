package api

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gridctl/gridctl/pkg/mcp"
	"github.com/gridctl/gridctl/pkg/pins"
)

type pinHoldSeqClient struct {
	name  string
	steps [][]mcp.Tool
	n     int
}

func (c *pinHoldSeqClient) Name() string                       { return c.name }
func (c *pinHoldSeqClient) Initialize(context.Context) error   { return nil }
func (c *pinHoldSeqClient) RefreshTools(context.Context) error { return nil }
func (c *pinHoldSeqClient) Tools() []mcp.Tool {
	i := c.n
	if i >= len(c.steps) {
		i = len(c.steps) - 1
	}
	c.n++
	return append([]mcp.Tool(nil), c.steps[i]...)
}
func (c *pinHoldSeqClient) CallTool(context.Context, string, map[string]any) (*mcp.ToolCallResult, error) {
	return &mcp.ToolCallResult{}, nil
}
func (c *pinHoldSeqClient) IsInitialized() bool        { return true }
func (c *pinHoldSeqClient) ServerInfo() mcp.ServerInfo { return mcp.ServerInfo{Name: c.name} }

type pinHoldErrVerifier struct {
	calls int
}

func (v *pinHoldErrVerifier) VerifyOrPin(string, []mcp.Tool, bool) (mcp.SchemaVerification, error) {
	v.calls++
	if v.calls == 1 {
		return mcp.SchemaVerification{Drifts: []mcp.SchemaDrift{{Name: "echo", ChangeKinds: []string{"description"}}}}, nil
	}
	return mcp.SchemaVerification{}, errPinHoldVerify
}

type pinHoldError string

func (e pinHoldError) Error() string { return string(e) }

const errPinHoldVerify pinHoldError = "verifier down"

func approvePins(t *testing.T, server *Server, name, body string) *httptest.ResponseRecorder {
	t.Helper()
	req := loopbackRequest(http.MethodPost, "/api/pins/"+name+"/approve", strings.NewReader(body))
	req.SetPathValue("server", name)
	w := httptest.NewRecorder()
	server.handleApprovePins(w, req)
	return w
}

func TestPins_ListingSurface(t *testing.T) {
	for _, mode := range []string{"round-robin", "least-connections", "unhealthy", "all unhealthy", "cached", "reset"} {
		t.Run(mode, func(t *testing.T) {
			server, store := setupPinsServer(t)
			g := server.gateway
			g.SetSchemaVerifier(pins.NewGatewayAdapter(store), "block")
			g.SetServerMeta(mcp.MCPServerConfig{Name: "srv"})
			listed := []mcp.Tool{{Name: "echo", Description: "listed"}}
			hash, err := pins.HashTools(listed)
			if err != nil {
				t.Fatal(err)
			}
			policy := mcp.ReplicaPolicyRoundRobin
			if mode == "least-connections" {
				policy = mcp.ReplicaPolicyLeastConnections
			}
			set := mcp.NewReplicaSet("srv", policy, nil)
			g.Router().AddReplicaSet(set)
			if mode == "cached" || mode == "reset" {
				set.SetToolCache(listed)
			} else {
				set.AddReplica(newMockAgentClient("srv", listed))
				set.AddReplica(newMockAgentClient("srv", []mcp.Tool{{Name: "echo", Description: "other"}}))
				if mode != "round-robin" {
					set.Replicas()[0].SetHealthy(false)
				}
				if mode == "all unhealthy" {
					set.Replicas()[1].SetHealthy(false)
				}
			}
			for i := range 3 {
				if i > 0 {
					if err := store.Reset("srv"); err != nil {
						t.Fatal(err)
					}
				}
				if _, err := store.VerifyOrPin("srv", []mcp.Tool{{Name: "echo", Description: "old"}}); err != nil {
					t.Fatal(err)
				}
				if err := g.ReverifyServerPins(t.Context(), "srv"); err != nil || !g.ServerPinHeld("srv") {
					t.Fatalf("initial hold: %v", err)
				}
				w := httptest.NewRecorder()
				server.Handler().ServeHTTP(w, loopbackRequest(http.MethodGet, "/api/pins/srv/diff", nil))
				var diff pinsDiffResponse
				if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &diff) != nil || diff.Status != pins.VerifyStatusDrift || diff.LiveServerHash != hash {
					t.Fatalf("diff: %d %s", w.Code, w.Body)
				}
				if mode == "reset" {
					w = httptest.NewRecorder()
					server.Handler().ServeHTTP(w, loopbackRequest(http.MethodDelete, "/api/pins/srv", nil))
					if w.Code != 204 {
						t.Fatalf("reset: %d %s", w.Code, w.Body)
					}
				} else {
					body := `{}`
					if i == 0 {
						body = `{"expected_server_hash":"` + hash + `"}`
					}
					w = approvePins(t, server, "srv", body)
					if w.Code != 200 {
						t.Fatalf("approve: %d %s", w.Code, w.Body)
					}
				}
				if sp, ok := store.GetServer("srv"); !ok || sp.ServerHash != hash || g.ServerPinHeld("srv") {
					t.Fatalf("pins=%v held=%v", sp, g.ServerPinHeld("srv"))
				}
			}
		})
	}
}

func TestHandleApprovePins_Reverify(t *testing.T) {
	original := []mcp.Tool{{Name: "echo", Description: "original"}}
	drifted := []mcp.Tool{{Name: "echo", Description: "modified by mutate_tools"}}
	newer := []mcp.Tool{{Name: "echo", Description: "changed again"}}

	t.Run("releases and keeps the approved body", func(t *testing.T) {
		server, ps := setupPinsServer(t)
		server.gateway.SetSchemaVerifier(pins.NewGatewayAdapter(ps), "block")
		if _, err := ps.VerifyOrPin("echo", original); err != nil {
			t.Fatal(err)
		}
		if _, err := ps.VerifyOrPin("other", original); err != nil {
			t.Fatal(err)
		}
		server.gateway.SetServerMeta(mcp.MCPServerConfig{Name: "echo"})
		server.gateway.SetServerMeta(mcp.MCPServerConfig{Name: "other"})
		server.gateway.Router().AddClient(newMockAgentClient("echo", drifted))
		server.gateway.Router().AddClient(newMockAgentClient("other", original))
		if err := server.gateway.ReverifyServerPins(context.Background(), "echo"); err != nil {
			t.Fatal(err)
		}
		if !server.gateway.ServerPinHeld("echo") {
			t.Fatal("drift did not hold the server")
		}
		held := approvePins(t, server, "echo", `{}`)
		if held.Code != http.StatusOK {
			t.Fatalf("held approve = %d %s", held.Code, held.Body.String())
		}
		if server.gateway.ServerPinHeld("echo") {
			t.Fatal("approve left the server held")
		}
		clean := approvePins(t, server, "other", `{}`)
		if clean.Code != http.StatusOK {
			t.Fatalf("clean approve = %d %s", clean.Code, clean.Body.String())
		}
		heldBody := strings.ReplaceAll(held.Body.String(), `"server":"echo"`, `"server":"NAME"`)
		cleanBody := strings.ReplaceAll(clean.Body.String(), `"server":"other"`, `"server":"NAME"`)
		if heldBody != cleanBody {
			t.Fatalf("approve body changed:\nheld  %s\nclean %s", heldBody, cleanBody)
		}
	})

	t.Run("stays held when definitions change again", func(t *testing.T) {
		server, ps := setupPinsServer(t)
		server.gateway.SetSchemaVerifier(pins.NewGatewayAdapter(ps), "block")
		if _, err := ps.VerifyOrPin("echo", original); err != nil {
			t.Fatal(err)
		}
		// AddClient snapshots Tools once, the setup re-verify reads once, approve
		// reads once, and the post-approve re-verify must see a newer definition.
		client := &pinHoldSeqClient{name: "echo", steps: [][]mcp.Tool{drifted, drifted, drifted, newer}}
		server.gateway.SetServerMeta(mcp.MCPServerConfig{Name: "echo"})
		server.gateway.Router().AddClient(client)
		if err := server.gateway.ReverifyServerPins(context.Background(), "echo"); err != nil {
			t.Fatal(err)
		}
		if !server.gateway.ServerPinHeld("echo") {
			t.Fatal("drift did not hold the server")
		}
		w := approvePins(t, server, "echo", `{}`)
		if w.Code != http.StatusOK {
			t.Fatalf("approve = %d %s", w.Code, w.Body.String())
		}
		if !strings.Contains(w.Body.String(), `"status":"approved"`) {
			t.Fatalf("body = %s", w.Body.String())
		}
		if !server.gateway.ServerPinHeld("echo") {
			t.Fatal("approve released a server whose definitions changed again")
		}
		sp, ok := ps.GetServer("echo")
		if !ok || len(sp.Approvals) != 1 {
			t.Fatalf("approval not recorded: %+v", sp)
		}
	})

	t.Run("re-verify error stays held", func(t *testing.T) {
		server, ps := setupPinsServer(t)
		verifier := &pinHoldErrVerifier{}
		server.gateway.SetSchemaVerifier(verifier, "block")
		if _, err := ps.VerifyOrPin("echo", original); err != nil {
			t.Fatal(err)
		}
		server.gateway.SetServerMeta(mcp.MCPServerConfig{Name: "echo"})
		server.gateway.Router().AddClient(newMockAgentClient("echo", drifted))
		if err := server.gateway.ReverifyServerPins(context.Background(), "echo"); err != nil {
			t.Fatal(err)
		}
		if !server.gateway.ServerPinHeld("echo") {
			t.Fatal("drift did not hold the server")
		}
		w := approvePins(t, server, "echo", `{}`)
		if w.Code != http.StatusInternalServerError || !strings.Contains(w.Body.String(), "Pins approved, but re-verification failed") || !strings.Contains(w.Body.String(), "still held") {
			t.Fatalf("approve = %d %s", w.Code, w.Body.String())
		}
		if strings.Contains(w.Body.String(), `"status":"approved"`) {
			t.Fatalf("error response wrote the approved body: %s", w.Body.String())
		}
		if !server.gateway.ServerPinHeld("echo") {
			t.Fatal("re-verify error released the hold")
		}
		sp, ok := ps.GetServer("echo")
		if !ok || len(sp.Approvals) != 1 {
			t.Fatalf("approval not recorded: %+v", sp)
		}
	})
}

func TestHandleResetPins_Reverify(t *testing.T) {
	original := []mcp.Tool{{Name: "echo", Description: "original"}}
	drifted := []mcp.Tool{{Name: "echo", Description: "modified by mutate_tools"}}

	t.Run("releases a held server", func(t *testing.T) {
		server, ps := setupPinsServer(t)
		server.gateway.SetSchemaVerifier(pins.NewGatewayAdapter(ps), "block")
		if _, err := ps.VerifyOrPin("echo", original); err != nil {
			t.Fatal(err)
		}
		server.gateway.SetServerMeta(mcp.MCPServerConfig{Name: "echo"})
		server.gateway.Router().AddClient(newMockAgentClient("echo", drifted))
		if err := server.gateway.ReverifyServerPins(context.Background(), "echo"); err != nil {
			t.Fatal(err)
		}
		if !server.gateway.ServerPinHeld("echo") {
			t.Fatal("drift did not hold the server")
		}
		req := loopbackRequest(http.MethodDelete, "/api/pins/echo", nil)
		req.SetPathValue("server", "echo")
		w := httptest.NewRecorder()
		server.handleResetPins(w, req)
		if w.Code != http.StatusNoContent {
			t.Fatalf("reset = %d %s", w.Code, w.Body.String())
		}
		if server.gateway.ServerPinHeld("echo") {
			t.Fatal("reset left the server held")
		}
		if _, ok := ps.GetServer("echo"); !ok {
			t.Fatal("reset did not re-pin on release")
		}
	})

	t.Run("releases an unhealthy held server", func(t *testing.T) {
		server, ps := setupPinsServer(t)
		server.gateway.SetSchemaVerifier(pins.NewGatewayAdapter(ps), "block")
		if _, err := ps.VerifyOrPin("echo", original); err != nil {
			t.Fatal(err)
		}
		server.gateway.SetServerMeta(mcp.MCPServerConfig{Name: "echo"})
		server.gateway.Router().AddClient(newMockAgentClient("echo", drifted))
		if err := server.gateway.ReverifyServerPins(context.Background(), "echo"); err != nil {
			t.Fatal(err)
		}
		if !server.gateway.ServerPinHeld("echo") {
			t.Fatal("drift did not hold the server")
		}
		set := server.gateway.Router().GetReplicaSet("echo")
		if set == nil || len(set.Replicas()) == 0 {
			t.Fatal("missing replica")
		}
		set.Replicas()[0].SetHealthy(false)
		req := loopbackRequest(http.MethodDelete, "/api/pins/echo", nil)
		req.SetPathValue("server", "echo")
		w := httptest.NewRecorder()
		server.handleResetPins(w, req)
		if w.Code != http.StatusNoContent {
			t.Fatalf("reset = %d %s", w.Code, w.Body.String())
		}
		if server.gateway.ServerPinHeld("echo") {
			t.Fatal("unhealthy reset left the server held")
		}
	})

	t.Run("re-verify error stays held", func(t *testing.T) {
		server, ps := setupPinsServer(t)
		verifier := &pinHoldErrVerifier{}
		server.gateway.SetSchemaVerifier(verifier, "block")
		if _, err := ps.VerifyOrPin("echo", original); err != nil {
			t.Fatal(err)
		}
		server.gateway.SetServerMeta(mcp.MCPServerConfig{Name: "echo"})
		server.gateway.Router().AddClient(newMockAgentClient("echo", drifted))
		if err := server.gateway.ReverifyServerPins(context.Background(), "echo"); err != nil {
			t.Fatal(err)
		}
		req := loopbackRequest(http.MethodDelete, "/api/pins/echo", nil)
		req.SetPathValue("server", "echo")
		w := httptest.NewRecorder()
		server.handleResetPins(w, req)
		if w.Code != http.StatusInternalServerError || !strings.Contains(w.Body.String(), "Pins reset, but re-verification failed") || !strings.Contains(w.Body.String(), "still held") {
			t.Fatalf("reset = %d %s", w.Code, w.Body.String())
		}
		if !server.gateway.ServerPinHeld("echo") {
			t.Fatal("reset error released the hold")
		}
		if _, ok := ps.GetServer("echo"); ok {
			t.Fatal("failed re-verify restored the deleted pin")
		}
	})

	t.Run("unheld reset stays lazy", func(t *testing.T) {
		server, ps := setupPinsServer(t)
		server.gateway.SetSchemaVerifier(pins.NewGatewayAdapter(ps), "block")
		if _, err := ps.VerifyOrPin("echo", original); err != nil {
			t.Fatal(err)
		}
		server.gateway.SetServerMeta(mcp.MCPServerConfig{Name: "echo"})
		server.gateway.Router().AddClient(newMockAgentClient("echo", original))
		req := loopbackRequest(http.MethodDelete, "/api/pins/echo", nil)
		req.SetPathValue("server", "echo")
		w := httptest.NewRecorder()
		server.handleResetPins(w, req)
		if w.Code != http.StatusNoContent {
			t.Fatalf("reset = %d %s", w.Code, w.Body.String())
		}
		if _, ok := ps.GetServer("echo"); ok {
			t.Fatal("unheld reset re-pinned instead of staying lazy")
		}
	})
}

func TestMCPServers_PinHeld(t *testing.T) {
	server, _ := setupPinsServer(t)
	server.gateway.SetServerMeta(mcp.MCPServerConfig{Name: "echo", Transport: mcp.TransportHTTP})
	server.gateway.Router().AddClient(newMockAgentClient("echo", []mcp.Tool{{Name: "echo", Description: "original"}}))
	server.gateway.Router().RefreshTools()

	body := mcpServersBody(t, server)
	if strings.Contains(body, `"pinHeld"`) {
		t.Fatalf("pinHeld present before a hold: %s", body)
	}

	server.gateway.SetSchemaVerifier(&pinHoldErrVerifier{}, "block")
	if err := server.gateway.ReverifyServerPins(context.Background(), "echo"); err != nil {
		t.Fatal(err)
	}
	body = mcpServersBody(t, server)
	if !strings.Contains(body, `"pinHeld":true`) {
		t.Fatalf("held status = %s", body)
	}
	if strings.Contains(body, `"pinStatus":"blocked"`) || strings.Contains(body, `"blocked"`) {
		t.Fatalf("status reported pin status blocked: %s", body)
	}

	var statuses []MCPServerStatus
	if err := json.Unmarshal([]byte(body), &statuses); err != nil {
		t.Fatal(err)
	}
	var echo *MCPServerStatus
	for i := range statuses {
		if statuses[i].Name == "echo" {
			echo = &statuses[i]
		}
	}
	if echo == nil || !echo.PinHeld || echo.ToolCount != 1 || len(echo.Tools) != 1 {
		t.Fatalf("status = %+v", statuses)
	}
}

func mcpServersBody(t *testing.T, server *Server) string {
	t.Helper()
	req := loopbackRequest(http.MethodGet, "/api/mcp-servers", nil)
	w := httptest.NewRecorder()
	server.handleMCPServers(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("mcp-servers = %d %s", w.Code, w.Body.String())
	}
	return w.Body.String()
}
