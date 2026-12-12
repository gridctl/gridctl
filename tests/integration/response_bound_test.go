//go:build integration

package integration

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gridctl/gridctl/internal/api"
	"github.com/gridctl/gridctl/pkg/mcp"
)

func TestResponseBound(t *testing.T) {
	chunk := bytes.Repeat([]byte("X"), 1<<20)
	written := make(chan int, 3)
	down := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Method string
			ID     json.RawMessage
			Params struct{ Arguments struct{ Small bool } }
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			t.Error(err)
			return
		}
		if req.ID == nil {
			w.WriteHeader(http.StatusAccepted)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = fmt.Fprintf(w, `{"jsonrpc":"2.0","id":%s,"result":`, req.ID)
		switch req.Method {
		case "initialize":
			_, _ = io.WriteString(w, `{"protocolVersion":"2025-06-18","serverInfo":{"name":"bound","version":"1"},"capabilities":{"tools":{}}}}`)
		case "tools/list":
			_, _ = io.WriteString(w, `{"tools":[{"name":"echo","inputSchema":{"type":"object"}}]}}`)
		case "tools/call":
			if req.Params.Arguments.Small {
				_, _ = io.WriteString(w, `{"content":[{"type":"text","text":"ok"}]}}`)
				return
			}
			_, _ = io.WriteString(w, `{"content":[{"type":"text","text":"`)
			total := 0
			defer func() { written <- total }()
			for range 64 {
				n, err := w.Write(chunk)
				total += n
				if err != nil {
					return
				}
			}
			_, _ = io.WriteString(w, `"}]}}`)
		default:
			_, _ = io.WriteString(w, `{}}`)
		}
	}))
	t.Cleanup(down.Close)
	gw := mcp.NewGateway()
	t.Cleanup(gw.Close)
	ctx := t.Context()
	if err := gw.RegisterMCPServer(ctx, mcp.MCPServerConfig{
		Name: "bound", Transport: mcp.TransportHTTP, Endpoint: down.URL, External: true, ReadyTimeout: 10 * time.Second,
	}); err != nil {
		t.Fatal(err)
	}
	mcpURL := serveGateway(t, gw).URL + "/mcp"
	rest := httptest.NewServer(api.NewServer(gw, nil).Handler())
	t.Cleanup(rest.Close)
	for _, gen := range []generation{genHandshake, genStateless, "rest"} {
		client := newDiffClient(mcpURL, gen)
		if gen == genHandshake {
			client.handshake(t, ctx)
		}
		for _, small := range []bool{false, true} {
			params := toolParams("bound__echo", fmt.Sprintf(`{"small":%t}`, small), metaObject(gen, "", ""))
			var body []byte
			if gen == "rest" {
				resp, err := http.Post(rest.URL+"/api/tools/call", "application/json", bytes.NewReader(params))
				if err != nil {
					t.Fatal(err)
				}
				body, err = io.ReadAll(resp.Body)
				resp.Body.Close()
				if err != nil {
					t.Fatal(err)
				}
			} else {
				_, body, _ = client.post(t, ctx, "tools/call", params, true)
			}
			var reply struct {
				Result  *mcp.ToolCallResult
				Outcome mcp.CallOutcome
				Error   *struct{ Code, Message string }
			}
			if err := json.Unmarshal(body, &reply); err != nil || bytes.Contains(body, []byte("XXXX")) {
				t.Fatalf("%s: invalid or leaking reply: %.300s", gen, body)
			}
			if small {
				if reply.Result == nil || reply.Result.IsError || len(reply.Result.Content) != 1 || reply.Result.Content[0].Text != "ok" {
					t.Fatalf("%s: recovery: %.300s", gen, body)
				}
				continue
			}
			if gen == "rest" {
				if reply.Result != nil || reply.Outcome.Reason != "transport_error" || reply.Outcome.Stage != "downstream" || reply.Outcome.Completion != "unknown" || reply.Error == nil || reply.Error.Code != "transport_error" || reply.Error.Message != "downstream transport error" {
					t.Fatalf("REST refusal: %.500s", body)
				}
			} else {
				if reply.Result == nil || !reply.Result.IsError || len(reply.Result.Content) != 1 {
					t.Fatalf("%s: refusal: %.300s", gen, body)
				}
				text := reply.Result.Content[0].Text
				if !strings.HasPrefix(text, "Error calling tool: ") || !strings.Contains(text, `server "bound"`) || !strings.Contains(text, "16842752-byte") {
					t.Fatalf("%s: message: %.300s", gen, text)
				}
			}
			select {
			case n := <-written:
				if n >= 32<<20 {
					t.Fatalf("%s: wrote %d bytes", gen, n)
				}
			case <-time.After(5 * time.Second):
				t.Fatalf("%s: downstream writer did not stop", gen)
			}
		}
	}
}
