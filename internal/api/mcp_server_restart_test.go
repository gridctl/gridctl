package api

import (
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/gridctl/gridctl/pkg/mcp"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func postRestart(t *testing.T, srv *Server, name string) *httptest.ResponseRecorder {
	t.Helper()
	req := loopbackRequest(http.MethodPost, "/api/mcp-servers/"+name+"/restart", nil)
	req.SetPathValue("name", name)
	rec := httptest.NewRecorder()
	srv.handleMCPServerRestart(rec, req)
	return rec
}

func decodeRestartError(t *testing.T, rec *httptest.ResponseRecorder) string {
	t.Helper()
	var body struct {
		Error string `json:"error"`
	}
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &body))
	return body.Error
}

func TestHandleMCPServerRestart_NeedsAuth(t *testing.T) {
	srv := newTestServer(t)
	srv.gateway.RecordRegistrationFailure("n8n", &mcp.NeedsAuthError{Server: "n8n"})

	rec := postRestart(t, srv, "n8n")
	require.Equal(t, http.StatusConflict, rec.Code)
	msg := decodeRestartError(t, rec)
	assert.Contains(t, msg, "gridctl auth login n8n")
	assert.Contains(t, msg, "waiting on authorization")
	assert.NotContains(t, msg, "unknown MCP server")
	assert.False(t, strings.HasPrefix(msg, "Restart failed: "))
}

func TestHandleMCPServerRestart_TerminalFailure(t *testing.T) {
	srv := newTestServer(t)
	regErr := srv.gateway.RegisterMCPServer(t.Context(), mcp.MCPServerConfig{
		Name:      "bad",
		Transport: mcp.Transport("bogus"),
		External:  true,
	})
	require.Error(t, regErr)
	srv.gateway.RecordRegistrationFailure("bad", regErr)

	rec := postRestart(t, srv, "bad")
	require.Equal(t, http.StatusConflict, rec.Code)
	msg := decodeRestartError(t, rec)
	assert.Contains(t, msg, regErr.Error())
	assert.NotContains(t, msg, "unknown MCP server")
	assert.False(t, strings.HasPrefix(msg, "Restart failed: "), msg)
}

func TestHandleMCPServerRestart_AuthorizedNotRegistered(t *testing.T) {
	srv := newTestServer(t)
	srv.gateway.SetServerAuthState("notion", mcp.ServerAuthState{Status: mcp.AuthStatusAuthorized})

	rec := postRestart(t, srv, "notion")
	require.Equal(t, http.StatusConflict, rec.Code)
	msg := decodeRestartError(t, rec)
	assert.Contains(t, msg, "Restart cannot register")
	assert.Contains(t, msg, "gridctl destroy")
	assert.Contains(t, msg, "gridctl apply")
	assert.NotContains(t, msg, "in progress")
	assert.NotContains(t, msg, "will register")
	assert.NotContains(t, msg, "unknown MCP server")
	assert.False(t, strings.HasPrefix(msg, "Restart failed: "), msg)
}

func TestHandleMCPServerRestart_Registering(t *testing.T) {
	srv := newTestServer(t)
	srv.gateway.ExpectRegistration(mcp.ExpectedRegistration{Name: "starting", Transport: mcp.TransportHTTP, External: true})

	rec := postRestart(t, srv, "starting")
	require.Equal(t, http.StatusConflict, rec.Code)
	msg := decodeRestartError(t, rec)
	assert.Contains(t, msg, "has not finished")
	assert.NotContains(t, msg, "unknown MCP server")
	assert.NotContains(t, msg, "in progress")
	assert.False(t, strings.HasPrefix(msg, "Restart failed: "), msg)
}

func TestHandleMCPServerRestart_UnknownName(t *testing.T) {
	srv := newTestServer(t)
	// A resource name and a disabled server are names the gateway has no
	// state for. They get the same 404 as any other undeclared name.
	for _, name := range []string{"missing", "db", "parked"} {
		t.Run(name, func(t *testing.T) {
			rec := postRestart(t, srv, name)
			require.Equal(t, http.StatusNotFound, rec.Code)
			assert.Equal(t, "unknown MCP server: "+name, decodeRestartError(t, rec))
		})
	}
}

func TestHandleMCPServerRestart_RetryingServer(t *testing.T) {
	srv := newTestServer(t)
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	addr := ln.Addr().String()
	require.NoError(t, ln.Close())

	regErr := srv.gateway.RegisterMCPServer(t.Context(), mcp.MCPServerConfig{
		Name:         "late",
		Transport:    mcp.TransportHTTP,
		Endpoint:     "http://" + addr,
		External:     true,
		ReadyTimeout: time.Second,
	})
	require.Error(t, regErr)
	srv.gateway.RecordRegistrationFailure("late", regErr)
	var pending bool
	for _, st := range srv.gateway.Status() {
		if st.Name == "late" && st.RegistrationFailed && strings.Contains(st.HealthError, "retrying") {
			pending = true
		}
	}
	require.True(t, pending, "endpoint-down registration must stay retryable")

	rec := postRestart(t, srv, "late")
	require.Equal(t, http.StatusInternalServerError, rec.Code)
	msg := decodeRestartError(t, rec)
	assert.True(t, strings.HasPrefix(msg, "Restart failed: "), msg)
	assert.NotContains(t, msg, "unknown MCP server")
}

func TestHandleMCPServerRestart_ClassifiesWithTypedErrors(t *testing.T) {
	src, err := os.ReadFile("api.go")
	require.NoError(t, err)
	text := string(src)
	start := strings.Index(text, "func (s *Server) handleMCPServerRestart")
	require.NotEqual(t, -1, start)
	fn := text[start:]
	if end := strings.Index(fn, "\nfunc "); end > 0 {
		fn = fn[:end]
	}
	assert.NotContains(t, fn, "unknown MCP server")
	assert.NotContains(t, fn, "strings.Contains")
	assert.Contains(t, fn, "errors.Is(err, mcp.ErrUnknownMCPServer)")
	assert.Contains(t, fn, "errors.As(err, &notReg)")
	assert.Contains(t, fn, "notReg.Error()")
}
