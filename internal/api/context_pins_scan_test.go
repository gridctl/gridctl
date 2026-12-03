package api

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/gridctl/gridctl/pkg/ctxpins"
	"github.com/gridctl/gridctl/pkg/state"
)

func TestRefreshContextPinScan_UpdatesExistingStore(t *testing.T) {
	home := t.TempDir()
	t.Setenv(state.HomeEnv, home)
	stackPath := filepath.Join(home, "stack.yaml")
	body := "version: \"1\"\nname: demo\ngateway:\n  security:\n    schema_pinning:\n      scan: false\n      scan_ignore: [P004]\nmcp-servers:\n  - name: echo\n    command: [\"true\"]\n"
	if err := os.WriteFile(stackPath, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := state.Save(&state.DaemonState{StackName: "demo", StackFile: stackPath, PID: os.Getpid(), Port: 9, StartedAt: time.Now()}); err != nil {
		t.Fatal(err)
	}
	store := ctxpins.NewWithPath(t.TempDir())
	store.SetScanConfig(true, nil)
	srv := &Server{}
	srv.SetContextPinStore(store)
	srv.RefreshContextPinScan()
	enabled, ignore := store.ScanConfig()
	if enabled || len(ignore) != 1 || ignore[0] != "P004" {
		t.Fatalf("scan = %v %v", enabled, ignore)
	}
}
