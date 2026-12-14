package mcp

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/docker/docker/pkg/stdcopy"
	"github.com/gridctl/gridctl/pkg/jsonrpc"
)

const (
	wantStdoutOverflow = "downstream stdout line exceeds 1048576 bytes including LF; reduce output and reconnect"
	stdoutMarker       = "private-stdout-marker"
)

func TestStdioResponseBoundHelper(t *testing.T) {
	if os.Getenv("STDOUT_BOUND_FIXTURE") == "1" {
		serveBoundResponses(os.Stdin, os.Stdout)
		os.Exit(0)
	}
}

// Hold the oversized reply until both requests have arrived. Leave stdin
// open even if the gateway stops reading the response.
func serveBoundResponses(in io.Reader, out io.Writer) {
	scan := bufio.NewScanner(in)
	held := false
	for scan.Scan() {
		var req struct {
			ID     int64
			Params struct{ Size int }
		}
		if json.Unmarshal(scan.Bytes(), &req) != nil || req.ID == 0 {
			continue
		}
		size := req.Params.Size
		if size < 128 || size > 1048577 {
			return
		}
		if size > 1<<20 && !held {
			held = true
			continue
		}
		prefix := fmt.Sprintf(`{"jsonrpc":"2.0","id":%d,"result":{"content":[{"type":"text","text":"%s`, req.ID, stdoutMarker)
		const suffix = "\"}]}}\n"
		line := prefix + strings.Repeat("x", size-len(prefix)-len(suffix)) + suffix
		if len(line) != size {
			return
		}
		_, _ = io.WriteString(out, line)
	}
}

type boundInput struct {
	io.WriteCloser
	writes atomic.Int32
}

func (w *boundInput) Write(p []byte) (int, error) {
	w.writes.Add(1)
	return w.WriteCloser.Write(p)
}

type boundClient interface {
	transporter
	Connect(context.Context) error
	Close() error
	SetLogger(*slog.Logger)
}

type boundFixture struct {
	boundClient
	state *stdioResponses
	mu    *sync.Mutex
	stdin *io.WriteCloser
}

func (f boundFixture) trackInput() *boundInput {
	f.mu.Lock()
	defer f.mu.Unlock()
	w := &boundInput{WriteCloser: *f.stdin}
	*f.stdin = w
	return w
}

func (f boundFixture) pending() int {
	f.state.responsesMu.Lock()
	defer f.state.responsesMu.Unlock()
	return len(f.state.responses)
}

func newBoundFixture(t *testing.T, transport string) boundFixture {
	if transport == "process" {
		exe, err := os.Executable()
		if err != nil {
			t.Fatal(err)
		}
		c := NewProcessClient("fixture", []string{exe, "-test.run=^TestStdioResponseBoundHelper$"}, "", map[string]string{"STDOUT_BOUND_FIXTURE": "1"})
		return boundFixture{c, &c.stdioResponses, &c.procMu, &c.stdin}
	}
	c := NewStdioClient("fixture", "id", attachDocker{t: t, running: true, attach: func() net.Conn {
		client, server := net.Pipe()
		go func() {
			defer server.Close()
			serveBoundResponses(server, stdcopy.NewStdWriter(server, stdcopy.Stdout))
		}()
		return client
	}})
	return boundFixture{c, &c.stdioResponses, &c.connMu, &c.stdin}
}

func checkStdoutFailure(t *testing.T, err error, want string) {
	t.Helper()
	var rpc *RPCError
	if !errors.As(err, &rpc) || rpc.Code != -32603 || rpc.Message != want || strings.Contains(err.Error(), stdoutMarker) {
		t.Errorf("got %v, want RPC -32603: %s", err, want)
	}
	if out := classifyCall(nil, err, t.Context()); out.Completion != CompletionUnknown || out.Reason != "transport_error" {
		t.Errorf("unexpected outcome: %+v", out)
	}
}

func TestStdioResponseBound(t *testing.T) {
	for _, transport := range []string{"process", "attach"} {
		for _, size := range []int{1048575, 1048576, 1048577} {
			t.Run(fmt.Sprintf("%s/%d", transport, size), func(t *testing.T) {
				ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
				defer cancel()
				c := newBoundFixture(t, transport)
				var logs bytes.Buffer
				c.SetLogger(slog.New(slog.NewTextHandler(&logs, nil)))
				if err := c.Connect(ctx); err != nil {
					t.Fatal(err)
				}
				defer func() {
					if err := c.Close(); err != nil {
						t.Error(err)
					}
				}()
				input := c.trackInput()
				type reply struct {
					result json.RawMessage
					err    error
				}
				replies := make(chan reply, 2)
				call := func(n int) {
					var r json.RawMessage
					err := c.call(ctx, "tools/call", map[string]int{"size": n}, &r)
					replies <- reply{r, err}
				}
				next := func() reply {
					select {
					case r := <-replies:
						return r
					case <-time.After(4 * time.Second):
						t.Fatal("call stalled")
					}
					return reply{}
				}
				success := func(n int) {
					go call(n)
					r := next()
					if r.err != nil || len(r.result)+len("{\"jsonrpc\":\"2.0\",\"id\":1,\"result\":}\n") != n || !bytes.Contains(r.result, []byte(stdoutMarker)) {
						t.Fatalf("size %d: got %d result bytes, err %v", n, len(r.result), r.err)
					}
				}
				if size <= 1<<20 {
					success(size)
					success(128)
					return
				}
				refused := func() {
					r := next()
					if r.result != nil {
						t.Fatal("partial result")
					}
					checkStdoutFailure(t, r.err, wantStdoutOverflow)
				}
				go call(size)
				go call(size)
				refused()
				refused()
				// An idempotent Connect must not reopen a dead reader.
				if err := c.Connect(ctx); err != nil {
					t.Fatal(err)
				}
				go call(128)
				refused()
				checkStdoutFailure(t, c.send(ctx, "notifications/initialized", nil), wantStdoutOverflow)
				if input.writes.Load() != 2 || c.pending() != 0 {
					t.Fatal("extra write or leaked waiter")
				}
				if err := c.Close(); err != nil {
					t.Fatal(err)
				}
				log := logs.String()
				if strings.Count(log, "level=WARN") != 1 || !strings.Contains(log, "server=fixture") || !strings.Contains(log, "category=line_too_long") || !strings.Contains(log, "limit=1048576") || strings.Contains(log, stdoutMarker) {
					t.Errorf("unexpected diagnostics (%d bytes)", len(log))
				}
				if err := c.Connect(ctx); err != nil {
					t.Fatal(err)
				}
				fresh := c.trackInput()
				success(128)
				if fresh.writes.Load() != 1 {
					t.Fatal("unexpected replay")
				}
			})
		}
	}
}

func TestStdioResponseBoundGateway(t *testing.T) {
	g := NewGateway()
	defer g.Close()
	c := NewProcessClient("fixture", nil, "", nil)
	c.SetTools([]Tool{{Name: "echo"}})
	g.Router().AddClient(c)
	g.Router().RefreshTools()
	c.readResponses(t.Context(), strings.NewReader(strings.Repeat("x", 1<<20)))
	result, err := g.HandleToolsCall(t.Context(), ToolCallParams{Name: "fixture__echo"})
	if err != nil || result == nil || !result.IsError || len(result.Content) != 1 || !strings.Contains(result.Content[0].Text, wantStdoutOverflow) {
		t.Fatalf("unexpected tool error: %+v, %v", result, err)
	}
}

type failedStdout string

func (s failedStdout) Read(p []byte) (int, error) {
	return copy(p, s), errors.New(stdoutMarker)
}

func TestStdioResponseBoundExits(t *testing.T) {
	for name, factory := range map[string]responseLoopFactory{"process": newProcessResponseLoopFixture, "attach": newContainerResponseLoopFixture} {
		for _, mode := range []string{"eof", "read", "idle", "cancel"} {
			t.Run(name+"/"+mode, func(t *testing.T) {
				var logs, input bytes.Buffer
				f := factory(slog.New(slog.NewTextHandler(&logs, nil)), nopStdioWriteCloser{Writer: &input})
				ctx, cancel := context.WithCancel(t.Context())
				defer cancel()
				const complete = `{"jsonrpc":"2.0","id":1,"result":true}` + "\n"
				var stream io.Reader = failedStdout(complete + `{"jsonrpc":"2.0","id":2,"result":"` + stdoutMarker + `"}`)
				want := "downstream stdout read failed; reconnect"
				if mode == "eof" {
					stream = strings.NewReader(complete)
					want = "connection lost"
				}
				if mode == "cancel" {
					cancel()
					want = "connection lost"
				}
				if mode == "idle" {
					f.read(ctx, failedStdout(stdoutMarker))
				} else {
					first, second := f.addPending(1), f.addPending(2)
					f.read(ctx, stream)
					if f.hasPending(1) || f.hasPending(2) || len(first) != 1 || len(second) != 1 {
						t.Fatal("missing drain")
					}
					if got := <-first; mode != "cancel" && string(got.Result) != "true" {
						t.Fatal("lost complete reply")
					}
					if got := <-second; got.Error == nil || got.Error.Code != -32603 || got.Error.Message != want || got.Result != nil {
						t.Error("wrong drain cause or routed tail")
					}
				}
				checkStdoutFailure(t, f.send(t.Context(), jsonrpc.Request{Method: "ping"}), want)
				if input.Len() != 0 || strings.Contains(logs.String(), stdoutMarker) {
					t.Error("wrote after exit or leaked marker")
				}
				if want == "connection lost" {
					if logs.Len() != 0 {
						t.Error("unexpected warning")
					}
				} else if strings.Count(logs.String(), "level=WARN") != 1 || !strings.Contains(logs.String(), "category=read_failed") || !strings.Contains(logs.String(), "server=test-") {
					t.Error("missing safe read warning")
				}
			})
		}
	}
}
