package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/gridctl/gridctl/pkg/config"
	"github.com/stretchr/testify/require"
)

const offlineSSH = `name: demo
mcp-servers:
  - name: remote
    command: [test]
    ssh: {host: example.org, user: deploy, knownHostsFile: `

func TestValidateCLI_OfflineDiagnostics(t *testing.T) {
	bin := buildValidateBinary(t)
	env := append(withoutHomeEnv(t), "HOME="+t.TempDir(), "GRIDCTL_HOME="+t.TempDir(), "NO_COLOR=1")
	const base = "name: demo\nmcp-servers:\n"
	const git = "  - name: repo\n    transport: stdio\n    source: {type: git, url: https://example.org/test.git, auth: {method: SENTINEL}}\n"
	const api = "  - name: api\n    openapi: {spec: https://example.org/spec.json, auth: {tokenEnv: SENTINEL}}\n"
	const missing = offlineSSH + "missing}\n"
	for _, tc := range []struct {
		name, body, field      string
		exit, errors, warnings int
	}{
		{"clean", base + "  - name: test\n    command: [test]\n", "", 0, 0, 0},
		{"git", base + git, "source.auth.method", 2, 0, 1},
		{"api", base + api, "openapi.auth.type", 2, 0, 1},
		{"ssh", missing, "ssh.knownHostsFile", 1, 1, 0},
		{"mixed", missing + git + api, "ssh.knownHostsFile", 1, 1, 2},
		{"omitted mode", "gateway: {code_mode_timeout: -1}\n" + base + "  - name: test\n    command: [test]\n", "gateway.auth", 2, 0, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			path := writeValidateStack(t, tc.body)
			for _, format := range []string{"text", "json"} {
				out, stderr, code := runValidateBinEnv(t, bin, env, path, "--format", format)
				require.Equal(t, tc.exit, code, "%s%s", out, stderr)
				require.NotContains(t, out+stderr, "SENTINEL")
				if tc.field != "" {
					require.Contains(t, out, tc.field)
				}
				if format == "json" {
					var result config.ValidationResult
					require.NoError(t, json.Unmarshal([]byte(out), &result))
					require.Equal(t, tc.errors == 0, result.Valid)
					require.Equal(t, tc.errors, result.ErrorCount)
					require.Equal(t, tc.warnings, result.WarningCount)
				}
			}
		})
	}
	policy := writeValidateStack(t, "version: \"1\"\nenabled: [explicit-image-digests]\n")
	const pinned = "  - name: pinned\n    image: alpine:3.22@sha256:14358309a308569c32bdc37e2e0e9694be33a9d99e68afb0f5ff33cc1f695dce\n    port: 1\n"
	out, stderr, code := runValidateBinEnv(t, bin, env, writeValidateStack(t, missing+git+api+pinned), "--policy", policy)
	require.Equal(t, 0, code, "%s%s", out, stderr)
}

func TestStackEdits_KnownHosts(t *testing.T) {
	t.Chdir(t.TempDir())
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	t.Setenv("GRIDCTL_HOME", t.TempDir())
	require.NoError(t, os.WriteFile(filepath.Join(home, "hosts"), nil, 0o600))
	require.NoError(t, os.WriteFile("decoy", nil, 0o600))
	for _, kind := range []string{"stack", "override", "append"} {
		for _, hosts := range []string{"~/hosts", "near", "decoy"} {
			t.Run(kind+"/"+hosts, func(t *testing.T) {
				dir := t.TempDir()
				path := filepath.Join(dir, "stack.yaml")
				require.NoError(t, os.WriteFile(filepath.Join(dir, "near"), nil, 0o600))
				body := offlineSSH + hosts + "}\n  - name: other\n    command: [test]\n"
				require.NoError(t, os.WriteFile(path, []byte(body), 0o600))
				target := path
				var opts []config.LoadOption
				if kind == "override" {
					target = filepath.Join(t.TempDir(), "override.yaml")
					opts = append(opts, config.WithOverride(target))
				}
				var err error
				if kind == "append" {
					_, err = writeServersToStack(path, []config.MCPServer{{Name: "added", Command: []string{"test"}}}, nil)
				} else {
					_, err = writeEnabled(path, target, kind, "other", false)
				}
				if hosts == "decoy" {
					require.ErrorContains(t, err, "decoy")
					if kind == "override" {
						require.NoFileExists(t, target)
					}
				} else {
					require.NoError(t, err)
					stack, result, err := config.ValidateStackFile(path, opts...)
					require.NoError(t, err)
					require.True(t, result.Valid)
					if kind == "override" {
						require.Equal(t, target, result.Override)
						require.Equal(t, target, stack.OverridePath)
					}
					require.Equal(t, hosts, stack.MCPServers[0].SSH.KnownHostsFile)
					require.True(t, stack.MCPServers[0].IsEnabled())
					if kind == "append" {
						require.Len(t, stack.MCPServers, 3)
						require.Equal(t, "added", stack.MCPServers[2].Name)
						require.True(t, stack.MCPServers[1].IsEnabled())
						return
					}
					require.False(t, stack.MCPServers[1].IsEnabled())
					_, err = writeEnabled(path, target, kind, "other", true)
					require.NoError(t, err)
					stack, err = config.LoadStack(path, opts...)
					require.NoError(t, err)
					require.True(t, stack.MCPServers[1].IsEnabled())
				}
				data, err := os.ReadFile(path)
				require.NoError(t, err)
				require.Equal(t, body, string(data))
			})
		}
	}
}
