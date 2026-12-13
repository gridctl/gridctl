package config

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestValidateStackFile_KnownHostsLookup(t *testing.T) {
	t.Chdir(t.TempDir())
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	t.Setenv("GRIDCTL_HOME", t.TempDir())
	require.NoError(t, os.Mkdir("sub", 0o700))
	absolute := filepath.Join(home, "hosts")
	for _, file := range []string{absolute, "sub/near", "decoy"} {
		require.NoError(t, os.WriteFile(file, nil, 0o600))
	}
	const path = "sub/stack.yaml"
	for _, tc := range []struct {
		input string
		valid bool
	}{
		{"~/hosts", true}, {"near", true}, {absolute, true},
		{"missing", false}, {"~/missing", false}, {"decoy", false},
	} {
		t.Run(tc.input, func(t *testing.T) {
			body := fmt.Sprintf(`name: demo
mcp-servers:
  - name: remote
    command: [test]
    ssh: {host: example.org, user: deploy, identityFile: key, knownHostsFile: '%s'}
`, tc.input)
			require.NoError(t, os.WriteFile(path, []byte(body), 0o600))
			stack, result, err := ValidateStackFile(path)
			require.NoError(t, err)
			require.Equal(t, tc.input, stack.MCPServers[0].SSH.KnownHostsFile)
			require.Equal(t, "key", stack.MCPServers[0].SSH.IdentityFile)
			_, err = LoadStack(path)
			require.Equal(t, tc.valid, err == nil, "%v", err)
			require.Equal(t, tc.valid, result.Valid, "%+v", result)
			if tc.valid {
				require.Empty(t, result.Issues)
			} else {
				require.Equal(t, 1, result.ErrorCount)
				require.Len(t, result.Issues, 1)
				issue := result.Issues[0]
				require.Equal(t, SeverityError, issue.Severity)
				require.Equal(t, "mcp-servers[0].ssh.knownHostsFile", issue.Field)
				require.Contains(t, issue.Message, tc.input)
				require.NotContains(t, issue.Message, home)
				require.NotContains(t, issue.Message, "sub")
			}
		})
	}
}

func checkOfflineAuth(t *testing.T, server, warning, failure string) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "stack.yaml")
	body := "name: demo\nmcp-servers:\n  - name: first\n    command: [test]\n  - name: second\n    " + server + "\n"
	require.NoError(t, os.WriteFile(path, []byte(body), 0o600))
	_, result, err := ValidateStackFile(path)
	require.NoError(t, err)
	_, err = LoadStack(path)
	require.Equal(t, failure == "", err == nil, "%v", err)
	require.Equal(t, failure == "", result.Valid, "%+v", result)
	var errors, warnings int
	if failure != "" {
		errors++
		require.NotEmpty(t, result.Issues)
		require.Equal(t, SeverityError, result.Issues[0].Severity)
		require.Equal(t, "mcp-servers[1]"+failure, result.Issues[0].Field)
	}
	if warning != "" {
		warnings++
		require.Len(t, result.Issues, errors+warnings)
		issue := result.Issues[errors]
		require.Equal(t, SeverityWarning, issue.Severity)
		require.Equal(t, "mcp-servers[1]."+warning, issue.Field)
		require.NotContains(t, issue.Message, "SENTINEL")
		if warning == "source.auth.method" {
			for _, method := range []string{"none", "token", "ssh-agent", "ssh-key"} {
				require.Contains(t, issue.Message, method)
			}
		}
	}
	require.Equal(t, errors, result.ErrorCount)
	require.Equal(t, warnings, result.WarningCount)
	require.Len(t, result.Issues, errors+warnings)
}

func TestValidateStackFile_GitAuth(t *testing.T) {
	t.Setenv("SSH_AUTH_SOCK", "")
	const git = "transport: stdio\n    source: {type: git, url: https://SENTINEL.invalid/test.git"
	const ssh = "transport: stdio\n    source: {type: git, url: git@SENTINEL.invalid:test.git"
	for _, tc := range []struct{ name, server, warning, failure string }{
		{"omitted", git + "}", "", ""},
		{"empty", git + ", auth: {}}", "", ""},
		{"empty method", git + ", auth: {method: ''}}", "", ""},
		{"none", git + ", auth: {method: none}}", "", ""},
		{"agent", ssh + ", auth: {method: ssh-agent}}", "", ""},
		{"key", ssh + ", auth: {method: ssh-key, ssh_key_path: nonexistent}}", "", ""},
		{"current", git + ", auth: {method: token, credential_ref: '${var:SENTINEL}'}}", "", ""},
		{"legacy", git + ", auth: {method: token, credential_ref: '${vault:SENTINEL}'}}", "", ""},
		{"opaque", git + ", auth: {method: token, credential_ref: SENTINEL}}", "", ""},
		{"unknown", git + ", auth: {method: SENTINEL}}", "source.auth.method", ""},
		{"token", git + ", auth: {method: token}}", "source.auth.credential_ref", ""},
		{"missing key", ssh + ", auth: {method: ssh-key}}", "source.auth.ssh_key_path", ""},
		{"disabled", "enabled: false\n    " + git + ", auth: {method: SENTINEL}}", "source.auth.method", ""},
		{"python", git + ", runtime: python, auth: {method: token}}", "source.auth.credential_ref", ""},
		{"ignored", "a2a: {}\n    " + git + ", auth: {method: token}}", "source.auth.credential_ref", ".a2a"},
		{"local", "transport: stdio\n    source: {type: local, path: ., auth: {method: SENTINEL}}", "", ""},
		{"pypi", "source: {type: pypi, package: demo, ref: 1.2.3, auth: {method: SENTINEL}}", "", ".source"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			checkOfflineAuth(t, tc.server, tc.warning, tc.failure)
		})
	}
}

func TestValidateStackFile_OpenAPIAuth(t *testing.T) {
	const spec = "openapi: {spec: https://SENTINEL.invalid/spec.json"
	for _, field := range []string{"tokenEnv", "header", "valueEnv", "paramName", "clientIdEnv",
		"clientSecretEnv", "tokenUrl", "usernameEnv", "passwordEnv"} {
		t.Run(field, func(t *testing.T) {
			checkOfflineAuth(t, spec+", auth: {"+field+": SENTINEL}}", "openapi.auth.type", "")
		})
	}
	for _, tc := range []struct{ name, server, warning, failure string }{
		{"omitted", spec + "}", "", ""},
		{"null", spec + ", auth: null}", "", ""},
		{"empty", spec + ", auth: {}}", "", ""},
		{"blank", spec + ", auth: {tokenEnv: '', scopes: []}}", "", ""},
		{"scopes", spec + ", auth: {scopes: [SENTINEL]}}", "openapi.auth.type", ""},
		{"disabled", "enabled: false\n    " + spec + ", auth: {header: SENTINEL, valueEnv: SENTINEL}}", "openapi.auth.type", ""},
		{"bearer", spec + ", auth: {type: bearer, tokenEnv: SENTINEL}}", "", ""},
		{"invalid", spec + ", auth: {type: bad, tokenEnv: SENTINEL}}", "", ".openapi.auth.type"},
		{"missing", spec + ", auth: {type: bearer}}", "", ".openapi.auth.tokenEnv"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			checkOfflineAuth(t, tc.server, tc.warning, tc.failure)
		})
	}
}
