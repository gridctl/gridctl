//go:build integration

package integration

import (
	"bytes"
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/gridctl/gridctl/pkg/mcp"
)

// TestRequestMeta_LocalProcess registers the stdio fixture with
// -echo-params as a local process and reads the tools/call params the
// server received: client keys and argument numbers arrive unchanged,
// the client's owned keys never do, and a stateless server receives the
// gateway's protocol keys.
func TestRequestMeta_LocalProcess(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping integration test in short mode")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()

	owned := []string{
		"io.modelcontextprotocol/protocolVersion",
		"io.modelcontextprotocol/clientInfo",
		"io.modelcontextprotocol/clientCapabilities",
		"traceparent", "tracestate", "baggage",
	}
	clientKeys := `"com.example/vendor":{"id":"v-1"},"progressToken":"tok-1",` +
		`"traceparent":"00-0af7651916cd43dd8448eb211c80319c-b7ad6b7169203331-01","tracestate":"client=1","baggage":"k=v",` +
		`"TraceState":"variant","io.modelcontextprotocol/protocolVer` + "\u017f" + `ion":"spoofed"`
	args := `{"big":12345678901234567890,"one":1.0}`

	for _, server := range []generation{genHandshake, genStateless} {
		command := []string{mockStdioBin, "-echo-params"}
		if server == genStateless {
			command = append(command, "-protocol", statelessVersion)
		}
		gw := mcp.NewGateway()
		t.Cleanup(gw.Close)
		if err := gw.RegisterMCPServer(ctx, mcp.MCPServerConfig{Name: "local", LocalProcess: true, Command: command}); err != nil {
			t.Fatalf("register %s fixture: %v", server, err)
		}
		ts := serveGateway(t, gw)

		for _, client := range []generation{genHandshake, genStateless} {
			name := string(client) + " client, " + string(server) + " server"
			c := newDiffClient(ts.URL+"/mcp", client)
			if client == genHandshake {
				c.handshake(t, ctx)
			}
			meta := metaObject(client, `{"elicitation":{}}`, clientKeys)
			params := toolParams("local__echo_params", args, meta)
			// A case-variant member name a Go server would bind as _meta.
			params = json.RawMessage(strings.TrimSuffix(string(params), "}") + `,"_META":{"io.modelcontextprotocol/clientInfo":{"name":"spoof"}}}`)
			_, body, _ := c.post(t, ctx, "tools/call", params, true)

			var resp struct {
				Result struct {
					Content []struct {
						Text string `json:"text"`
					} `json:"content"`
					IsError bool `json:"isError"`
				} `json:"result"`
			}
			if err := json.Unmarshal(body, &resp); err != nil || len(resp.Result.Content) == 0 || resp.Result.IsError {
				t.Fatalf("%s: response %s (%v)", name, body, err)
			}
			received := resp.Result.Content[0].Text
			dec := json.NewDecoder(bytes.NewReader([]byte(received)))
			dec.UseNumber()
			var got map[string]any
			if err := dec.Decode(&got); err != nil {
				t.Fatalf("%s: server params %q: %v", name, received, err)
			}
			for key := range got {
				if key != "_meta" && strings.EqualFold(key, "_meta") {
					t.Errorf("%s: member %s reached the server", name, key)
				}
			}
			gotArgs, _ := got["arguments"].(map[string]any)
			if gotArgs["big"] != json.Number("12345678901234567890") || gotArgs["one"] != json.Number("1.0") {
				t.Errorf("%s: arguments = %v (raw %s)", name, gotArgs, received)
			}
			gotMeta, _ := got["_meta"].(map[string]any)
			vendor, _ := gotMeta["com.example/vendor"].(map[string]any)
			if vendor["id"] != "v-1" || gotMeta["progressToken"] != "tok-1" {
				t.Errorf("%s: client keys missing: %s", name, received)
			}
			for key, value := range gotMeta {
				ownedKey := ""
				for _, o := range owned {
					if strings.EqualFold(key, o) {
						ownedKey = o
					}
				}
				if ownedKey == "" {
					continue
				}
				if server == genStateless && key == ownedKey && strings.HasPrefix(key, "io.modelcontextprotocol/") {
					continue
				}
				t.Errorf("%s: client value for %s reached the server: %v", name, key, value)
			}
			if server == genStateless {
				info, _ := gotMeta["io.modelcontextprotocol/clientInfo"].(map[string]any)
				if gotMeta["io.modelcontextprotocol/protocolVersion"] != statelessVersion || info["name"] != "gridctl-gateway" {
					t.Errorf("%s: gateway protocol keys missing: %s", name, received)
				}
				if _, ok := gotMeta["io.modelcontextprotocol/clientCapabilities"].(map[string]any); !ok {
					t.Errorf("%s: clientCapabilities missing: %s", name, received)
				}
			}
		}
	}
}

// TestRequestMeta_EchoParamsNeedsFlag checks the fixture's default tool
// list is unchanged: echo_params is listed only with -echo-params.
func TestRequestMeta_EchoParamsNeedsFlag(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping integration test in short mode")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	for _, withFlag := range []bool{false, true} {
		command := []string{mockStdioBin}
		if withFlag {
			command = append(command, "-echo-params")
		}
		client := mcp.NewProcessClient("echo-params", command, "", nil)
		if err := client.Initialize(ctx); err != nil {
			t.Fatal(err)
		}
		if err := client.RefreshTools(ctx); err != nil {
			t.Fatal(err)
		}
		var names []string
		for _, tool := range client.Tools() {
			names = append(names, tool.Name)
		}
		_ = client.Close()
		listed := strings.Contains(strings.Join(names, ","), "echo_params")
		if listed != withFlag {
			t.Fatalf("flag %v: tools = %v", withFlag, names)
		}
		if !withFlag && strings.Join(names, ",") != "echo,add,get_time,mixed_content" {
			t.Fatalf("default tool list changed: %v", names)
		}
	}
}
