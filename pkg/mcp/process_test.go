package mcp

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/gridctl/gridctl/pkg/jsonrpc"
	"github.com/gridctl/gridctl/pkg/logging"
)

// newTestProcessClient creates a ProcessClient for testing with the given name and logger.
// The transport field is not set since tests calling this construct the client
// to test low-level methods (readResponses, readStderr, call) directly.
func newTestProcessClient(name string, logger *slog.Logger) *ProcessClient {
	c := &ProcessClient{
		stdioResponses: newStdioResponses(),
	}
	c.name = name
	c.logger = logger
	return c
}

func TestProcessClient_ReadStderr(t *testing.T) {
	// Test that readStderr reads lines and logs them at WARN level
	buffer := logging.NewLogBuffer(10)
	handler := logging.NewBufferHandler(buffer, nil)
	logger := slog.New(handler).With("server", "test-process")

	client := newTestProcessClient("test-process", logger)

	// Simulate stderr output
	stderrContent := "error: something failed\nwarning: disk space low\n"
	reader := strings.NewReader(stderrContent)

	// Run readStderr (it will read until EOF)
	done := make(chan struct{})
	go func() {
		client.readStderr(context.Background(), reader)
		close(done)
	}()

	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("readStderr did not complete in time")
	}

	entries := buffer.GetRecent(10)
	if len(entries) != 2 {
		t.Fatalf("expected 2 log entries, got %d", len(entries))
	}

	// Verify first entry
	if entries[0].Level != "WARN" {
		t.Errorf("expected WARN level, got %s", entries[0].Level)
	}
	if entries[0].Message != "server stderr" {
		t.Errorf("expected message 'server stderr', got %s", entries[0].Message)
	}
	if entries[0].Attrs["output"] != "error: something failed" {
		t.Errorf("expected stderr output in attrs, got %v", entries[0].Attrs["output"])
	}

	// Verify second entry
	if entries[1].Attrs["output"] != "warning: disk space low" {
		t.Errorf("expected stderr output in attrs, got %v", entries[1].Attrs["output"])
	}
}

func TestProcessClient_ReadStderr_Empty(t *testing.T) {
	buffer := logging.NewLogBuffer(10)
	handler := logging.NewBufferHandler(buffer, nil)
	logger := slog.New(handler)

	client := newTestProcessClient("test-process", logger)

	// Empty reader should produce no log entries
	reader := bytes.NewReader(nil)
	done := make(chan struct{})
	go func() {
		client.readStderr(context.Background(), reader)
		close(done)
	}()

	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("readStderr did not complete in time")
	}

	entries := buffer.GetRecent(10)
	if len(entries) != 0 {
		t.Errorf("expected 0 log entries for empty stderr, got %d", len(entries))
	}
}

func TestProcessClient_ReadResponses(t *testing.T) {
	client := newTestProcessClient("test-process", logging.NewDiscardLogger())

	// Create a response channel for request ID 1
	respCh := make(chan *jsonrpc.Response, 1)
	client.responsesMu.Lock()
	client.responses[1] = respCh
	client.responsesMu.Unlock()

	// Build a valid JSON-RPC response
	result, _ := json.Marshal(map[string]string{"status": "ok"})
	idBytes := json.RawMessage(`1`)
	resp := jsonrpc.Response{
		JSONRPC: "2.0",
		ID:      &idBytes,
		Result:  result,
	}
	line, _ := json.Marshal(resp)

	// Set up a pipe for stdout
	pr, pw := io.Pipe()
	client.stdout = pr

	done := make(chan struct{})
	ctx, cancel := context.WithCancel(context.Background())
	go func() {
		client.readResponses(ctx, client.stdout)
		close(done)
	}()

	// Write response line
	_, err := pw.Write(append(line, '\n'))
	if err != nil {
		t.Fatalf("failed to write: %v", err)
	}
	pw.Close()

	// Wait for response to be routed
	select {
	case got := <-respCh:
		if got.Error != nil {
			t.Errorf("expected no error, got: %v", got.Error)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for response")
	}

	cancel()
	<-done
}

func TestProcessClient_ServerPingDoesNotCorrelate(t *testing.T) {
	client := newTestProcessClient("test-process", logging.NewDiscardLogger())
	respCh := make(chan *jsonrpc.Response, 1)
	client.responsesMu.Lock()
	client.responses[1] = respCh
	client.responsesMu.Unlock()

	ping, err := classifyPeerMessage([]byte(`{"jsonrpc":"2.0","id":1,"method":"ping"}`))
	if err != nil {
		t.Fatalf("classify ping: %v", err)
	}
	if ping.kind != stdioRequest || ping.reply == nil || string(ping.reply.Result) != `{}` {
		t.Fatalf("ping reply = %#v", ping.reply)
	}
	select {
	case got := <-respCh:
		t.Fatalf("ping completed pending call: %#v", got)
	default:
	}
	client.responsesMu.Lock()
	_, pending := client.responses[1]
	client.responsesMu.Unlock()
	if !pending {
		t.Fatal("ping removed pending call")
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan struct{})
	go func() {
		client.readResponses(ctx, strings.NewReader(`{"jsonrpc":"2.0","id":1,"result":{"token":"expected"}}`+"\n"))
		close(done)
	}()
	select {
	case got := <-respCh:
		if string(got.Result) != `{"token":"expected"}` {
			t.Fatalf("result = %s", got.Result)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for real response")
	}
	<-done
}

func TestProcessClient_ReadResponses_NonJSON(t *testing.T) {
	logBuffer := logging.NewLogBuffer(10)
	handler := logging.NewBufferHandler(logBuffer, nil)
	logger := slog.New(handler)

	client := newTestProcessClient("test-process", logger)

	// Simulate non-JSON output (e.g., debug prints from the server)
	output := "DEBUG: starting up\nsome random text\n"
	pr, pw := io.Pipe()
	client.stdout = pr

	done := make(chan struct{})
	ctx, cancel := context.WithCancel(context.Background())
	go func() {
		client.readResponses(ctx, client.stdout)
		close(done)
	}()

	_, _ = pw.Write([]byte(output))
	pw.Close()

	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("readResponses did not complete in time")
	}
	cancel()

	// Non-JSON lines should be logged at INFO level
	entries := logBuffer.GetRecent(10)
	if len(entries) != 2 {
		t.Fatalf("expected 2 log entries for non-JSON lines, got %d", len(entries))
	}
	if entries[0].Level != "INFO" {
		t.Errorf("expected INFO level for non-JSON output, got %s", entries[0].Level)
	}
	if entries[0].Message != "server output" {
		t.Errorf("expected message 'server output', got %s", entries[0].Message)
	}
}

func TestProcessClient_ReadResponses_EmptyLines(t *testing.T) {
	client := newTestProcessClient("test-process", logging.NewDiscardLogger())

	// Empty lines should be skipped
	pr, pw := io.Pipe()
	client.stdout = pr

	done := make(chan struct{})
	ctx, cancel := context.WithCancel(context.Background())
	go func() {
		client.readResponses(ctx, client.stdout)
		close(done)
	}()

	// Write empty lines followed by close
	_, _ = pw.Write([]byte("\n\n\n"))
	pw.Close()

	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("readResponses did not complete in time")
	}
	cancel()
}

func TestProcessClient_ReadResponses_ErrorResponse(t *testing.T) {
	client := newTestProcessClient("test-process", logging.NewDiscardLogger())

	respCh := make(chan *jsonrpc.Response, 1)
	client.responsesMu.Lock()
	client.responses[1] = respCh
	client.responsesMu.Unlock()

	// Build an error JSON-RPC response
	idBytes := json.RawMessage(`1`)
	resp := jsonrpc.Response{
		JSONRPC: "2.0",
		ID:      &idBytes,
		Error:   &jsonrpc.Error{Code: -32600, Message: "invalid request"},
	}
	line, _ := json.Marshal(resp)

	pr, pw := io.Pipe()
	client.stdout = pr

	done := make(chan struct{})
	ctx, cancel := context.WithCancel(context.Background())
	go func() {
		client.readResponses(ctx, client.stdout)
		close(done)
	}()

	_, _ = pw.Write(append(line, '\n'))
	pw.Close()

	select {
	case got := <-respCh:
		if got.Error == nil {
			t.Fatal("expected error response")
		}
		if got.Error.Code != -32600 {
			t.Errorf("expected error code -32600, got %d", got.Error.Code)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for error response")
	}

	cancel()
	<-done
}

func TestProcessClient_ReadResponses_UnmatchedID(t *testing.T) {
	client := newTestProcessClient("test-process", logging.NewDiscardLogger())

	// Register a channel for ID 1, but send response for ID 99
	respCh := make(chan *jsonrpc.Response, 1)
	client.responsesMu.Lock()
	client.responses[1] = respCh
	client.responsesMu.Unlock()

	idBytes := json.RawMessage(`99`)
	resp := jsonrpc.Response{
		JSONRPC: "2.0",
		ID:      &idBytes,
		Result:  json.RawMessage(`{}`),
	}
	line, _ := json.Marshal(resp)

	pr, pw := io.Pipe()
	client.stdout = pr

	done := make(chan struct{})
	ctx, cancel := context.WithCancel(context.Background())
	go func() {
		client.readResponses(ctx, client.stdout)
		close(done)
	}()

	_, _ = pw.Write(append(line, '\n'))
	pw.Close()

	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("readResponses did not complete in time")
	}
	cancel()

	// After EOF, drainPendingRequests sends error to unmatched channel
	select {
	case got := <-respCh:
		if got.Error == nil {
			t.Error("expected error response from drain, got success")
		} else if got.Error.Message != "connection lost" {
			t.Errorf("expected 'connection lost' error, got '%s'", got.Error.Message)
		}
	default:
		t.Error("expected channel to receive drain error after EOF")
	}

	// Channel should be removed from the map after drain
	client.responsesMu.Lock()
	_, exists := client.responses[1]
	client.responsesMu.Unlock()
	if exists {
		t.Error("expected channel for ID 1 to be removed after drain")
	}
}

func TestProcessClient_Connect_EmptyCommand(t *testing.T) {
	client := NewProcessClient("test", nil, "", nil)

	err := client.Connect(context.Background())
	if err == nil {
		t.Fatal("expected error for empty command")
	}
	if !strings.Contains(err.Error(), "no command specified") {
		t.Errorf("expected 'no command specified' error, got: %v", err)
	}
}

func TestProcessClient_Connect_Idempotent(t *testing.T) {
	// Use "cat" as a simple command that reads stdin
	client := NewProcessClient("test", []string{"cat"}, "", nil)

	err := client.Connect(context.Background())
	if err != nil {
		t.Fatalf("first Connect failed: %v", err)
	}
	defer client.Close()

	// Second Connect should be a no-op
	err = client.Connect(context.Background())
	if err != nil {
		t.Fatalf("second Connect should succeed (idempotent), got: %v", err)
	}
}

func TestProcessClient_SendStdio_NotConnected(t *testing.T) {
	client := NewProcessClient("test", []string{"cat"}, "", nil)

	req := jsonrpc.Request{
		JSONRPC: "2.0",
		Method:  "ping",
	}

	err := client.sendStdio(req)
	if err == nil {
		t.Fatal("expected error when sending to unconnected client")
	}
	if !strings.Contains(err.Error(), "not connected") {
		t.Errorf("expected 'not connected' error, got: %v", err)
	}
}

func TestProcessClient_Name(t *testing.T) {
	client := NewProcessClient("my-server", []string{"cat"}, "", nil)
	if client.Name() != "my-server" {
		t.Errorf("expected name 'my-server', got '%s'", client.Name())
	}
}

func TestProcessClient_SetLogger(t *testing.T) {
	client := NewProcessClient("test", []string{"cat"}, "", nil)

	// Setting nil logger should not panic
	client.SetLogger(nil)

	// Setting non-nil logger should work
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	client.SetLogger(logger)
}

func TestProcessClient_Connect_InvalidCommand(t *testing.T) {
	client := NewProcessClient("test", []string{"/nonexistent/binary"}, "", nil)

	err := client.Connect(context.Background())
	if err == nil {
		t.Fatal("expected error for nonexistent binary")
	}
	if !strings.Contains(err.Error(), "starting process") {
		t.Errorf("expected 'starting process' error, got: %v", err)
	}
}

func TestProcessClient_Close_NotStarted(t *testing.T) {
	client := NewProcessClient("test", []string{"cat"}, "", nil)

	// Close without starting should not panic
	err := client.Close()
	if err != nil {
		t.Errorf("expected no error closing unstarted client, got: %v", err)
	}
}

func TestProcessClient_StartAndClose(t *testing.T) {
	client := NewProcessClient("test", []string{"cat"}, "", nil)

	err := client.Connect(context.Background())
	if err != nil {
		t.Fatalf("Connect failed: %v", err)
	}

	err = client.Close()
	if err != nil {
		t.Errorf("Close failed: %v", err)
	}
}

func TestProcessClient_CallTimeout(t *testing.T) {
	// Create pipes that simulate a process that accepts input but never responds
	stdinR, stdinW := io.Pipe()
	stdoutR, stdoutW := io.Pipe()

	client := newTestProcessClient("test", logging.NewDiscardLogger())
	client.command = []string{"cat"}
	client.started = true
	client.stdin = stdinW
	client.stdout = stdoutR

	// Drain stdin so send() doesn't block
	go func() {
		buf := make([]byte, 4096)
		for {
			_, err := stdinR.Read(buf)
			if err != nil {
				return
			}
		}
	}()

	// Start reader goroutine
	readerCtx, readerCancel := context.WithCancel(context.Background())
	client.cancel = readerCancel
	go client.readResponses(readerCtx, client.stdout)

	defer func() {
		readerCancel()
		stdinR.Close()
		stdinW.Close()
		stdoutW.Close()
	}()

	// Use a short context timeout
	ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer cancel()

	var result ToolCallResult
	err := client.call(ctx, "tools/list", nil, &result)
	if err == nil {
		t.Fatal("expected timeout error")
	}
	if !strings.Contains(err.Error(), "context deadline exceeded") {
		t.Errorf("expected context deadline error, got: %v", err)
	}
}

func TestProcessClient_NewProcessClient_EnvMerge(t *testing.T) {
	t.Setenv("CUSTOM_VAR", "ambient")
	t.Setenv("ORDINARY_AMBIENT", "kept")
	t.Setenv("GRIDCTL_VAULT_PASSPHRASE", "blocked")
	t.Setenv("GRIDCTL_FUTURE_KEY", "blocked")
	t.Setenv("OP_CONNECT_TOKEN", "blocked")
	t.Setenv("OP_SERVICE_ACCOUNT_TOKEN", "blocked")
	t.Setenv("GRIDCTL_SSH_KEY_PASSPHRASE", "blocked")
	client := NewProcessClient("test", []string{"cat"}, "/tmp", map[string]string{
		"CUSTOM_VAR":         "value1",
		"ANOTHER":            "value2",
		"GRIDCTL_CONFIGURED": "blocked",
	})

	got := make(map[string]string)
	for _, env := range client.env {
		key, value, ok := strings.Cut(env, "=")
		if ok {
			if _, duplicate := got[key]; duplicate {
				t.Fatalf("duplicate environment key %q", key)
			}
			got[key] = value
		}
	}
	if got["CUSTOM_VAR"] != "value1" || got["ANOTHER"] != "value2" || got["ORDINARY_AMBIENT"] != "kept" {
		t.Fatalf("merged environment missing expected values: %v", got)
	}
	for _, key := range []string{
		"GRIDCTL_VAULT_PASSPHRASE", "GRIDCTL_SSH_KEY_PASSPHRASE", "GRIDCTL_FUTURE_KEY",
		"GRIDCTL_CONFIGURED", "OP_CONNECT_TOKEN", "OP_SERVICE_ACCOUNT_TOKEN",
	} {
		if _, present := got[key]; present {
			t.Errorf("internal credential %q reached child environment", key)
		}
	}
}

func TestProcessClient_ReadStderr_ContextCancel(t *testing.T) {
	buffer := logging.NewLogBuffer(10)
	handler := logging.NewBufferHandler(buffer, nil)
	logger := slog.New(handler)

	client := newTestProcessClient("test-process", logger)

	// Use a pipe that blocks on read until context cancellation
	pr, pw := io.Pipe()
	defer pw.Close()

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		client.readStderr(ctx, pr)
		close(done)
	}()

	// Write one line then cancel
	_, _ = fmt.Fprintln(pw, "first line")
	time.Sleep(10 * time.Millisecond)
	cancel()
	pr.Close()

	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("readStderr did not exit on context cancel")
	}
}

func TestProcessClient_FullLifecycle(t *testing.T) {
	// Use "cat" as a simple MCP server simulator
	// cat echoes stdin to stdout, so we can write a response and read it back
	client := NewProcessClient("test", []string{"cat"}, "", nil)

	err := client.Connect(context.Background())
	if err != nil {
		t.Fatalf("Connect failed: %v", err)
	}

	// Send a JSON-RPC request; cat will echo it back as if it were a response
	// This tests the full write -> read -> route path
	idBytes, _ := json.Marshal(int64(1))
	rawID := json.RawMessage(idBytes)
	resultBytes, _ := json.Marshal(map[string]string{"status": "ok"})

	// Manually construct what we want "cat" to echo back
	fakeResp := jsonrpc.Response{
		JSONRPC: "2.0",
		ID:      &rawID,
		Result:  resultBytes,
	}
	respLine, _ := json.Marshal(fakeResp)

	// Create response channel
	respCh := make(chan *jsonrpc.Response, 1)
	client.responsesMu.Lock()
	client.responses[1] = respCh
	client.responsesMu.Unlock()

	// Write directly to stdin (bypassing send() which would add a request)
	client.procMu.Lock()
	_, err = client.stdin.Write(append(respLine, '\n'))
	client.procMu.Unlock()
	if err != nil {
		t.Fatalf("write to stdin failed: %v", err)
	}

	// Wait for response
	select {
	case got := <-respCh:
		if got.Error != nil {
			t.Errorf("unexpected error in response: %v", got.Error)
		}
		var result map[string]string
		if err := json.Unmarshal(got.Result, &result); err != nil {
			t.Fatalf("failed to unmarshal result: %v", err)
		}
		if result["status"] != "ok" {
			t.Errorf("expected status 'ok', got '%s'", result["status"])
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for response")
	}

	err = client.Close()
	if err != nil {
		t.Errorf("Close failed: %v", err)
	}
}

func TestProcessClient_DrainPendingRequests(t *testing.T) {
	client := newTestProcessClient("test-process", logging.NewDiscardLogger())

	// Register pending response channels
	ch1 := make(chan *jsonrpc.Response, 1)
	ch2 := make(chan *jsonrpc.Response, 1)
	client.responsesMu.Lock()
	client.responses[1] = ch1
	client.responses[2] = ch2
	client.responsesMu.Unlock()

	// Simulate readResponses exiting by piping then closing stdout
	pr, pw := io.Pipe()
	client.stdout = pr

	done := make(chan struct{})
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go func() {
		client.readResponses(ctx, client.stdout)
		close(done)
	}()

	// Close the pipe to simulate EOF (process crash)
	pw.Close()

	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("readResponses did not exit on EOF")
	}

	// Both channels should receive error responses
	for id, ch := range map[int64]chan *jsonrpc.Response{1: ch1, 2: ch2} {
		select {
		case resp := <-ch:
			if resp.Error == nil {
				t.Errorf("channel %d: expected error response", id)
			} else if resp.Error.Message != "connection lost" {
				t.Errorf("channel %d: expected 'connection lost', got '%s'", id, resp.Error.Message)
			}
		case <-time.After(time.Second):
			t.Errorf("channel %d: timed out waiting for drain", id)
		}
	}

	// Response map should be empty
	client.responsesMu.Lock()
	remaining := len(client.responses)
	client.responsesMu.Unlock()
	if remaining != 0 {
		t.Errorf("expected 0 remaining response channels after drain, got %d", remaining)
	}
}

func TestProcessClient_DrainPendingRequests_Empty(t *testing.T) {
	client := newTestProcessClient("test-process", logging.NewDiscardLogger())

	// Drain with no pending requests should not panic
	client.drainPendingRequests("connection lost")

	client.responsesMu.Lock()
	remaining := len(client.responses)
	client.responsesMu.Unlock()
	if remaining != 0 {
		t.Errorf("expected 0 remaining response channels, got %d", remaining)
	}
}

func TestProcessClient_Reconnect(t *testing.T) {
	// Use "cat" as a simple command — it echoes stdin to stdout
	client := NewProcessClient("test", []string{"cat"}, "", nil)

	// Initial connect
	if err := client.Connect(context.Background()); err != nil {
		t.Fatalf("initial Connect failed: %v", err)
	}

	// Verify connected
	client.procMu.Lock()
	if !client.started {
		t.Fatal("expected started=true after Connect")
	}
	client.procMu.Unlock()

	// Close and reconnect
	// Note: Reconnect calls Initialize which calls Connect, then tools/list
	// Since "cat" doesn't speak MCP, Reconnect will fail at the initialize step.
	// This is expected — we test that the reconnection lifecycle works correctly
	// up to the point where it needs a real MCP server.
	err := client.Reconnect(context.Background())
	if err == nil {
		// cat doesn't speak MCP, so initialize should fail
		t.Log("reconnect succeeded (unexpected for cat, but not fatal)")
	} else {
		// Expected: initialize will fail because cat echoes back the request as non-JSON
		if !strings.Contains(err.Error(), "reinitialize") {
			t.Errorf("expected reinitialize error, got: %v", err)
		}
	}

	// A failed handshake closes the replacement process rather than leaving a
	// process that never initialized attached to the client.
	client.procMu.Lock()
	started := client.started
	client.procMu.Unlock()
	if started {
		t.Error("failed reconnect left replacement process started")
	}

	client.Close()
}

func TestProcessClient_Reconnect_NotStarted(t *testing.T) {
	// Reconnect on a client that was never started should work like a fresh connect
	client := NewProcessClient("test", []string{"cat"}, "", nil)

	// Reconnect calls Close (no-op) then Connect
	err := client.Reconnect(context.Background())
	// Will fail at Initialize since cat doesn't speak MCP, but Connect should succeed
	if err != nil && !strings.Contains(err.Error(), "reinitialize") {
		t.Errorf("expected reinitialize error or nil, got: %v", err)
	}

	client.Close()
}

func TestProcessClient_CallFailsFastOnConnectionDrop(t *testing.T) {
	// Verify that call() returns a "connection lost" error quickly when the
	// underlying reader closes (simulating a process crash), rather than
	// waiting for the full 30s DefaultRequestTimeout.
	stdinR, stdinW := io.Pipe()
	stdoutR, stdoutW := io.Pipe()

	client := newTestProcessClient("test", logging.NewDiscardLogger())
	client.command = []string{"cat"}
	client.started = true
	client.stdin = stdinW
	client.stdout = stdoutR

	// Drain stdin so sendStdio doesn't block
	go func() {
		buf := make([]byte, 4096)
		for {
			if _, err := stdinR.Read(buf); err != nil {
				return
			}
		}
	}()

	// Start reader goroutine
	readerCtx, readerCancel := context.WithCancel(context.Background())
	go client.readResponses(readerCtx, client.stdout)

	defer func() {
		readerCancel()
		stdinR.Close()
		stdinW.Close()
	}()

	// Launch call() in background — it will register a pending request and block
	errCh := make(chan error, 1)
	go func() {
		errCh <- client.call(context.Background(), "tools/list", nil, nil)
	}()

	// Give call() a moment to register the pending request
	time.Sleep(20 * time.Millisecond)

	// Close stdout to simulate process crash (EOF to readResponses)
	stdoutW.Close()

	// call() should fail fast with "connection lost" — well under the 30s timeout
	select {
	case err := <-errCh:
		if err == nil {
			t.Fatal("expected error from call()")
		}
		if !strings.Contains(err.Error(), "connection lost") {
			t.Errorf("expected 'connection lost' error, got: %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("call() did not fail fast on connection drop (waited >2s)")
	}
}

func TestProcessClient_DrainOnContextCancel(t *testing.T) {
	// Verify that drainPendingRequests runs even when readResponses exits
	// via context cancellation (not just scanner EOF).
	client := newTestProcessClient("test-process", logging.NewDiscardLogger())

	ch := make(chan *jsonrpc.Response, 1)
	client.responsesMu.Lock()
	client.responses[1] = ch
	client.responsesMu.Unlock()

	// Use a pipe that won't EOF — only context cancel will cause exit
	pr, pw := io.Pipe()
	defer pw.Close()
	client.stdout = pr

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		client.readResponses(ctx, client.stdout)
		close(done)
	}()

	// Cancel context and close the pipe to unblock Scan()
	cancel()
	pr.Close()

	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("readResponses did not exit on context cancel")
	}

	// Pending request should have been drained via defer
	select {
	case resp := <-ch:
		if resp.Error == nil {
			t.Error("expected error response from drain")
		} else if resp.Error.Message != "connection lost" {
			t.Errorf("expected 'connection lost', got '%s'", resp.Error.Message)
		}
	default:
		t.Error("expected channel to receive drain error after context cancel")
	}
}

func TestProcessClient_ReadResponses_MultipleResponses(t *testing.T) {
	client := newTestProcessClient("test-process", logging.NewDiscardLogger())

	// Create channels for IDs 1, 2, 3
	channels := make(map[int64]chan *jsonrpc.Response)
	for i := int64(1); i <= 3; i++ {
		ch := make(chan *jsonrpc.Response, 1)
		channels[i] = ch
		client.responsesMu.Lock()
		client.responses[i] = ch
		client.responsesMu.Unlock()
	}

	pr, pw := io.Pipe()
	client.stdout = pr

	done := make(chan struct{})
	ctx, cancel := context.WithCancel(context.Background())
	go func() {
		client.readResponses(ctx, client.stdout)
		close(done)
	}()

	// Write 3 responses in sequence
	var buf bytes.Buffer
	for i := int64(1); i <= 3; i++ {
		idBytes := json.RawMessage(fmt.Sprintf("%d", i))
		resp := jsonrpc.Response{
			JSONRPC: "2.0",
			ID:      &idBytes,
			Result:  json.RawMessage(fmt.Sprintf(`{"id":%d}`, i)),
		}
		line, _ := json.Marshal(resp)
		buf.Write(line)
		buf.WriteByte('\n')
	}
	_, _ = pw.Write(buf.Bytes())
	pw.Close()

	// All three responses should arrive
	for i := int64(1); i <= 3; i++ {
		select {
		case got := <-channels[i]:
			if got.Error != nil {
				t.Errorf("response %d: unexpected error: %v", i, got.Error)
			}
		case <-time.After(2 * time.Second):
			t.Fatalf("timed out waiting for response %d", i)
		}
	}

	cancel()
	<-done

	// All channels should be cleaned up from the map
	client.responsesMu.Lock()
	remaining := len(client.responses)
	client.responsesMu.Unlock()
	if remaining != 0 {
		t.Errorf("expected 0 remaining response channels, got %d", remaining)
	}
}
