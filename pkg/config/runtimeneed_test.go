package config

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func TestDeclaredRuntimeNeed(t *testing.T) {
	// Empty, not unset: an expanding read would turn image: ${SURELY_UNSET}
	// into an empty image and classify the residual case as external.
	t.Setenv("SURELY_UNSET", "")

	const (
		external  = "version: \"1\"\nname: demo\nmcp-servers:\n  - name: ext\n    url: https://example.test\n"
		local     = "version: \"1\"\nname: demo\nmcp-servers:\n  - name: local\n    command: [npx, server]\n"
		ssh       = "version: \"1\"\nname: demo\nmcp-servers:\n  - name: remote\n    command: [server]\n    ssh:\n      host: example.test\n      user: op\n"
		openapi   = "version: \"1\"\nname: demo\nmcp-servers:\n  - name: api\n    openapi:\n      spec: spec.yaml\n"
		a2a       = "version: \"1\"\nname: demo\nmcp-servers:\n  - name: agent\n    a2a:\n      card: https://example.test/card\n"
		image     = "version: \"1\"\nname: demo\nmcp-servers:\n  - name: box\n    image: alpine:3\n"
		resource  = "version: \"1\"\nname: demo\nresources:\n  - name: db\n    image: postgres:16\n"
		parked    = "version: \"1\"\nname: demo\nmcp-servers:\n  - name: box\n    image: alpine:3\n    enabled: false\n"
		parkedDB  = "version: \"1\"\nname: demo\nresources:\n  - name: db\n    image: postgres:16\n    enabled: false\n"
		literal   = "version: \"1\"\nname: demo\nmcp-servers:\n  - name: ext\n    url: https://example.test\n    headers:\n      X-Key: \"${SURELY_UNSET}\"\n    auth:\n      type: bearer\n      token: literal-secret\n"
		residual  = "version: \"1\"\nname: demo\nmcp-servers:\n  - name: mixed\n    url: https://example.test\n    image: \"${SURELY_UNSET}\"\n"
		badEnable = "version: \"1\"\nname: demo\nmcp-servers:\n  - name: ext\n    url: https://example.test\n    enabled: \"${SURELY_UNSET}\"\n"
	)

	tests := []struct {
		name      string
		files     map[string]string
		target    string
		selection func(dir string) OverrideSelection
		cancel    bool
		want      bool
		wantErr   bool
		contrast  bool
	}{
		{name: "external", files: map[string]string{"stack.yaml": external}},
		{name: "local process", files: map[string]string{"stack.yaml": local}},
		{name: "ssh", files: map[string]string{"stack.yaml": ssh}},
		{name: "openapi", files: map[string]string{"stack.yaml": openapi}},
		{name: "a2a", files: map[string]string{"stack.yaml": a2a}},
		{name: "image", files: map[string]string{"stack.yaml": image}, want: true},
		{name: "resource", files: map[string]string{"stack.yaml": resource}, want: true},
		{name: "disabled container", files: map[string]string{"stack.yaml": parked}},
		{name: "disabled resource", files: map[string]string{"stack.yaml": parkedDB}},
		{
			name: "extends container parent",
			files: map[string]string{
				"parent.yaml": image,
				"stack.yaml":  "version: \"1\"\nname: child\nextends: parent.yaml\nmcp-servers:\n  - name: ext\n    url: https://example.test\n",
			},
			want: true,
		},
		{
			name: "sibling disables container",
			files: map[string]string{
				"stack.yaml":     image,
				OverrideFileName: "mcp-servers:\n  box:\n    enabled: false\n",
			},
		},
		{
			name: "suppress ignores disabling sibling",
			files: map[string]string{
				"stack.yaml":     image,
				OverrideFileName: "mcp-servers:\n  box:\n    enabled: false\n",
			},
			selection: func(string) OverrideSelection { return OverrideSelection{Suppress: true} },
			want:      true,
		},
		{
			name: "explicit path enables parked container",
			files: map[string]string{
				"stack.yaml":  parked,
				"enable.yaml": "mcp-servers:\n  box:\n    enabled: true\n",
			},
			selection: func(dir string) OverrideSelection {
				return OverrideSelection{Path: filepath.Join(dir, "enable.yaml")}
			},
			want: true,
		},
		{
			name:     "unset header and literal token",
			files:    map[string]string{"stack.yaml": literal},
			contrast: true,
		},
		{
			name:  "url beside unexpanded image",
			files: map[string]string{"stack.yaml": residual},
			want:  true, // accepted conservative residual: field presence, not expansion
		},
		{name: "unexpanded enabled", files: map[string]string{"stack.yaml": badEnable}, wantErr: true},
		{name: "missing file", target: "missing.yaml", wantErr: true},
		{name: "malformed yaml", files: map[string]string{"stack.yaml": "mcp-servers: [\n"}, wantErr: true},
		{name: "canceled", files: map[string]string{"stack.yaml": external}, cancel: true, wantErr: true},
		{
			name: "broken extends",
			files: map[string]string{
				"stack.yaml": "version: \"1\"\nname: child\nextends: missing.yaml\n",
			},
			wantErr: true,
		},
		{
			name: "override names unknown server",
			files: map[string]string{
				"stack.yaml": external,
				"bad.yaml":   "mcp-servers:\n  missing:\n    enabled: false\n",
			},
			selection: func(dir string) OverrideSelection {
				return OverrideSelection{Path: filepath.Join(dir, "bad.yaml")}
			},
			wantErr: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dir := t.TempDir()
			for name, body := range tt.files {
				if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			target := tt.target
			if target == "" {
				target = "stack.yaml"
			}
			path := filepath.Join(dir, target)
			var sel OverrideSelection
			if tt.selection != nil {
				sel = tt.selection(dir)
			}
			ctx := context.Background()
			if tt.cancel {
				var cancel context.CancelFunc
				ctx, cancel = context.WithCancel(ctx)
				cancel()
			}

			if tt.contrast {
				if _, err := LoadStack(path); err == nil {
					t.Fatal("LoadStack accepted a fixture it must reject (empty header after expansion)")
				}
				if _, _, err := ExportStack(context.Background(), path); err == nil {
					t.Fatal("ExportStack accepted a fixture it must reject (inline literal token)")
				}
			}

			got, err := DeclaredRuntimeNeed(ctx, path, sel)
			if tt.wantErr {
				if err == nil {
					t.Fatal("expected an error")
				}
				if tt.cancel && !errors.Is(err, context.Canceled) {
					t.Fatalf("err = %v, want context.Canceled", err)
				}
				return
			}
			if err != nil {
				t.Fatalf("DeclaredRuntimeNeed: %v", err)
			}
			if got != tt.want {
				t.Fatalf("DeclaredRuntimeNeed = %v, want %v", got, tt.want)
			}
		})
	}
}
