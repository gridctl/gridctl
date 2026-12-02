package controller

import (
	"context"
	"log/slog"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"testing"
	"time"

	"github.com/gridctl/gridctl/pkg/config"
	"github.com/gridctl/gridctl/pkg/logging"
	"github.com/gridctl/gridctl/pkg/runtime"
)

func TestGatewayBuilder_RegisterAuthorizedAfterReload(t *testing.T) {
	closed := closedLoopbackURL(t)
	edited := closedLoopbackURL(t)
	tests := []struct {
		name     string
		initial  string
		reloaded string
		wantURL  string
	}{
		{
			name:     "added",
			initial:  hookStack("echo", closed, false, false),
			reloaded: hookStack("echo", closed, false, false) + hookServer("n8n", closed, true, false),
			wantURL:  closed,
		},
		{
			name:     "edited_url",
			initial:  hookStack("n8n", closed, true, false),
			reloaded: hookStack("n8n", edited, true, false),
			wantURL:  edited,
		},
		{
			name:     "enabled",
			initial:  hookStack("n8n", closed, true, true),
			reloaded: hookStack("n8n", closed, true, false),
			wantURL:  closed,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			b, inst, loaded, cancel := oauthHookFixture(t, tt.initial)
			defer cancel()
			path := b.stackPath
			if err := os.WriteFile(path, []byte(tt.reloaded), 0o644); err != nil {
				t.Fatal(err)
			}
			ctx, reloadCancel := context.WithTimeout(context.Background(), 15*time.Second)
			defer reloadCancel()
			result, err := inst.APIServer.ReloadHandler().Reload(ctx)
			if err != nil {
				t.Fatal(err)
			}
			if result.Code != "" {
				t.Fatalf("reload rejected: %#v", result)
			}
			// The applied-config hook assigned b.stack to the literal. Point
			// it back at startup so a lookup through b.stack misses the reload.
			b.stack = loaded
			var got config.MCPServer
			var calls int
			b.registerAuthorized(context.Background(), "n8n", discardLogger(), func(_ context.Context, srv config.MCPServer, replicas []ReplicaRuntime, stackPath string) error {
				calls++
				got = srv
				if replicas != nil {
					t.Errorf("replicas = %#v, want nil", replicas)
				}
				if stackPath != path {
					t.Errorf("stackPath = %q, want %q", stackPath, path)
				}
				return nil
			})
			if calls != 1 {
				t.Fatalf("register calls = %d, want 1 (reload %#v)", calls, result)
			}
			if got.Name != "n8n" || got.URL != tt.wantURL || got.Auth == nil || got.Auth.Type != "oauth" {
				t.Fatalf("registered %#v", got)
			}
			if !got.IsEnabled() {
				t.Fatal("registered a disabled server")
			}
		})
	}
}

func TestGatewayBuilder_RegisterAuthorizedWarnsWhenMissing(t *testing.T) {
	disabled := false
	applied := &config.Stack{MCPServers: []config.MCPServer{{
		Name:    "parked",
		URL:     "http://127.0.0.1:9/mcp",
		Auth:    &config.ServerAuth{Type: "oauth"},
		Enabled: &disabled,
	}}}
	// b.stack has the name enabled. The applied pointer does not, so a
	// lookup through b.stack would register.
	b := &GatewayBuilder{stack: &config.Stack{MCPServers: []config.MCPServer{{
		Name: "parked",
		URL:  "http://127.0.0.1:9/mcp",
		Auth: &config.ServerAuth{Type: "oauth"},
	}}}}
	b.SetResolved(applied, nil, nil)

	assertNoRegisterWarn := func(t *testing.T, name string) {
		t.Helper()
		buf := logging.NewLogBuffer(20)
		logger := slog.New(logging.NewBufferHandler(buf, nil))
		calls := 0
		b.registerAuthorized(context.Background(), name, logger, func(context.Context, config.MCPServer, []ReplicaRuntime, string) error {
			calls++
			return nil
		})
		if calls != 0 {
			t.Fatalf("register calls = %d, want 0", calls)
		}
		warns := buf.GetRecentMatching(0, func(e logging.BufferedEntry) bool {
			return e.Level == "WARN"
		})
		if len(warns) != 1 {
			t.Fatalf("warn records = %#v, want 1", warns)
		}
		if warns[0].Message != "authorized server is not an enabled server in the applied stack; not registering" {
			t.Fatalf("message = %q", warns[0].Message)
		}
		if warns[0].Attrs["server"] != name {
			t.Fatalf("server attr = %#v", warns[0].Attrs)
		}
	}
	assertNoRegisterWarn(t, "missing")
	assertNoRegisterWarn(t, "parked")
}

func TestGatewayBuilder_RegisterAuthorizedLogsRegistrationError(t *testing.T) {
	b := &GatewayBuilder{stackPath: "/tmp/stack.yaml"}
	b.SetResolved(&config.Stack{MCPServers: []config.MCPServer{{
		Name: "n8n",
		URL:  "http://127.0.0.1:9/mcp",
		Auth: &config.ServerAuth{Type: "oauth"},
	}}}, nil, nil)
	buf := logging.NewLogBuffer(20)
	logger := slog.New(logging.NewBufferHandler(buf, nil))
	b.registerAuthorized(context.Background(), "n8n", logger, func(context.Context, config.MCPServer, []ReplicaRuntime, string) error {
		return errHook("dial refused")
	})
	warns := buf.GetRecentMatching(0, func(e logging.BufferedEntry) bool {
		return e.Level == "WARN"
	})
	if len(warns) != 1 || warns[0].Message != "re-registration after authorization failed" {
		t.Fatalf("warns = %#v", warns)
	}
	if warns[0].Attrs["server"] != "n8n" || warns[0].Attrs["error"] == nil {
		t.Fatalf("attrs = %#v", warns[0].Attrs)
	}
}

func TestGatewayBuilder_RegisterAuthorizedStackless(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("GRIDCTL_HOME", home)
	closed := closedLoopbackURL(t)
	stack := &config.Stack{Name: "gridctl"}
	b := NewGatewayBuilder(Config{Port: 8180}, stack, "", runtime.NewOrchestrator(nil, nil), &runtime.UpResult{})
	b.registryDir = t.TempDir()
	b.homeDir = home
	inst, err := b.Build(false)
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	handler := logging.NewRedactingHandler(logging.NewBufferHandler(logging.NewLogBuffer(100), nil))
	b.setupHotReload(ctx, inst, NewServerRegistrar(inst.Gateway, false), handler, false)

	// No stack has been applied. b.stack holds an enabled copy so a
	// fallthrough lookup would register.
	b.stack = &config.Stack{Name: "gridctl", MCPServers: []config.MCPServer{{
		Name: "n8n",
		URL:  closed,
		Auth: &config.ServerAuth{Type: "oauth"},
	}}}
	buf := logging.NewLogBuffer(20)
	logger := slog.New(logging.NewBufferHandler(buf, nil))
	calls := 0
	b.registerAuthorized(context.Background(), "n8n", logger, func(context.Context, config.MCPServer, []ReplicaRuntime, string) error {
		calls++
		return nil
	})
	if calls != 0 {
		t.Fatalf("register calls before load = %d", calls)
	}
	warns := buf.GetRecentMatching(0, func(e logging.BufferedEntry) bool { return e.Level == "WARN" })
	if len(warns) != 1 || warns[0].Attrs["server"] != "n8n" {
		t.Fatalf("warns before load = %#v", warns)
	}

	path := filepath.Join(t.TempDir(), "stack.yaml")
	if err := os.WriteFile(path, []byte(hookStack("n8n", closed, true, false)), 0o644); err != nil {
		t.Fatal(err)
	}
	loadCtx, loadCancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer loadCancel()
	result, err := inst.APIServer.ReloadHandler().Initialize(loadCtx, path)
	if err != nil {
		t.Fatal(err)
	}
	if result.Code != "" {
		t.Fatalf("initialize rejected: %#v", result)
	}
	b.stack = &config.Stack{Name: "gridctl"}
	var got config.MCPServer
	b.registerAuthorized(context.Background(), "n8n", discardLogger(), func(_ context.Context, srv config.MCPServer, _ []ReplicaRuntime, _ string) error {
		calls++
		got = srv
		return nil
	})
	if calls != 1 {
		t.Fatalf("register calls after initialize = %d, want 1 (result %#v)", calls, result)
	}
	if got.Name != "n8n" || got.URL != closed || got.Auth == nil || got.Auth.Type != "oauth" {
		t.Fatalf("registered %#v", got)
	}
}

func oauthHookFixture(t *testing.T, body string) (*GatewayBuilder, *GatewayInstance, *config.Stack, context.CancelFunc) {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("GRIDCTL_HOME", home)
	path := filepath.Join(t.TempDir(), "stack.yaml")
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	loaded, err := config.LoadStack(path)
	if err != nil {
		t.Fatal(err)
	}
	b := NewGatewayBuilder(Config{Port: 8180}, loaded, path, runtime.NewOrchestrator(nil, nil), &runtime.UpResult{})
	b.registryDir = t.TempDir()
	b.homeDir = home
	b.SetResolved(loaded, nil, nil)
	inst, err := b.Build(false)
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	handler := logging.NewRedactingHandler(logging.NewBufferHandler(logging.NewLogBuffer(100), nil))
	b.setupHotReload(ctx, inst, NewServerRegistrar(inst.Gateway, false), handler, false)
	return b, inst, loaded, cancel
}

func hookStack(name, url string, oauth, parked bool) string {
	return "version: \"1\"\nname: hook-demo\nmcp-servers:\n" + hookServer(name, url, oauth, parked)
}

func hookServer(name, url string, oauth, parked bool) string {
	body := "  - name: " + name + "\n"
	if parked {
		body += "    enabled: false\n"
	}
	if oauth {
		body += "    url: " + url + "\n    auth:\n      type: oauth\n"
		return body
	}
	return body + "    command: [\"true\"]\n"
}

func closedLoopbackURL(t *testing.T) string {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := ln.Addr().(*net.TCPAddr).Port
	if err := ln.Close(); err != nil {
		t.Fatal(err)
	}
	return "http://127.0.0.1:" + strconv.Itoa(port) + "/mcp"
}

func discardLogger() *slog.Logger {
	return logging.NewDiscardLogger()
}

type errHook string

func (e errHook) Error() string { return string(e) }
