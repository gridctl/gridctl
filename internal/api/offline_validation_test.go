package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/gridctl/gridctl/pkg/config"
	"github.com/stretchr/testify/require"
)

func previewServer(t *testing.T, s *Server, fragment bool, server string) config.ValidationResult {
	t.Helper()
	w := httptest.NewRecorder()
	if fragment {
		body, err := json.Marshal(map[string]string{"resourceType": "mcp-server", "yaml": server})
		require.NoError(t, err)
		s.handleStackResourceValidate(w, loopbackRequest(http.MethodPost, "/api/stack/resource/validate", strings.NewReader(string(body))))
	} else {
		body := "name: demo\nmcp-servers:\n  - " + strings.ReplaceAll(server, "\n", "\n    ")
		s.handleStackValidate(w, loopbackRequest(http.MethodPost, "/api/stack/validate", strings.NewReader(body)))
	}
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	var result config.ValidationResult
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &result))
	return result
}

func TestStackPreviews_OfflineDiagnostics(t *testing.T) {
	t.Chdir(t.TempDir())
	t.Setenv("GRIDCTL_HOME", "invalid-relative-home")
	active, saved := t.TempDir(), t.TempDir()
	for _, path := range []string{filepath.Join(active, "active"), filepath.Join(saved, "saved"), "decoy"} {
		require.NoError(t, os.WriteFile(path, nil, 0o600))
	}
	for _, fragment := range []bool{false, true} {
		prefix := "mcp-servers[0]."
		if fragment {
			prefix = ""
		}
		for _, tc := range []struct {
			s    *Server
			want string
		}{
			{&Server{stackFile: filepath.Join(active, "absent.yaml"), stacksDir: saved}, "active"},
			{&Server{stacksDir: saved}, "saved"},
			{&Server{}, ""},
		} {
			for _, hosts := range []string{"active", "saved", "decoy", filepath.Join(saved, "saved")} {
				server := "name: remote\ncommand: [test]\nssh: {host: example.org, user: deploy, knownHostsFile: '" + hosts + "'}"
				result := previewServer(t, tc.s, fragment, server)
				valid := hosts == tc.want || filepath.IsAbs(hosts)
				require.Equal(t, valid, result.Valid, "fragment=%t base=%q hosts=%q: %+v", fragment, tc.want, hosts, result)
				if !valid {
					require.Len(t, result.Issues, 1)
					require.Equal(t, prefix+"ssh.knownHostsFile", result.Issues[0].Field)
					require.Equal(t, 1, result.ErrorCount)
				}
			}
		}
		for field, server := range map[string]string{
			"source.auth.method": "transport: stdio\nsource: {type: git, url: https://example.org/test.git, auth: {method: SENTINEL}}",
			"openapi.auth.type":  "openapi: {spec: https://example.org/spec.json, auth: {tokenEnv: SENTINEL}}",
		} {
			result := previewServer(t, &Server{}, fragment, "name: demo\n"+server)
			require.True(t, result.Valid)
			require.Zero(t, result.ErrorCount)
			require.Equal(t, 1, result.WarningCount)
			require.Len(t, result.Issues, 1)
			require.Equal(t, prefix+field, result.Issues[0].Field)
			require.Equal(t, config.SeverityWarning, result.Issues[0].Severity)
			require.NotContains(t, result.Issues[0].Message, "SENTINEL")
		}
	}
}

func TestStackPatch_KnownHosts(t *testing.T) {
	t.Chdir(t.TempDir())
	t.Setenv("GRIDCTL_HOME", t.TempDir())
	dir := t.TempDir()
	s := &Server{stackFile: filepath.Join(dir, "stack.yaml"), stackName: "demo"}
	require.NoError(t, os.WriteFile(filepath.Join(dir, "near"), nil, 0o600))
	require.NoError(t, os.WriteFile("decoy", nil, 0o600))
	for _, hosts := range []string{"near", "decoy"} {
		t.Run(hosts, func(t *testing.T) {
			body := "name: demo\nmcp-servers:\n  - name: remote\n    command: [test]\n    ssh: {host: example.org, user: deploy, knownHostsFile: " + hosts + "}\n"
			require.NoError(t, os.WriteFile(s.stackFile, []byte(body), 0o600))
			w := httptest.NewRecorder()
			s.handlePatchStackRuns(w, loopbackRequest(http.MethodPatch, "/api/stack/runs", strings.NewReader(`{"enabled":true}`)))
			got := dirSnapshot(t, dir)["stack.yaml"]
			if hosts == "decoy" {
				require.Equal(t, http.StatusUnprocessableEntity, w.Code)
				require.Contains(t, w.Body.String(), "ssh.knownHostsFile")
				require.Equal(t, body, got)
				return
			}
			require.Equal(t, http.StatusOK, w.Code, w.Body.String())
			require.Contains(t, got, "enabled: true")
			require.Contains(t, got, "knownHostsFile: near")
		})
	}
}

func TestStackHealthAndAppend_KnownHosts(t *testing.T) {
	t.Chdir(t.TempDir())
	require.NoError(t, os.WriteFile("decoy", nil, 0o600))
	for _, hosts := range []string{"near", "decoy"} {
		t.Run(hosts, func(t *testing.T) {
			dir := t.TempDir()
			s := &Server{stackFile: filepath.Join(dir, "stack.yaml"), stacksDir: t.TempDir()}
			require.NoError(t, os.WriteFile(filepath.Join(dir, "near"), nil, 0o600))
			body := "name: demo\nmcp-servers:\n  - name: remote\n    command: [test]\n    ssh: {host: example.org, user: deploy, knownHostsFile: " + hosts + "}\n"
			require.NoError(t, os.WriteFile(s.stackFile, []byte(body), 0o600))
			before := dirSnapshot(t, dir)
			w := httptest.NewRecorder()
			s.handleStackHealth(w, loopbackRequest(http.MethodGet, "/api/stack/health", nil))
			var health config.SpecHealth
			require.NoError(t, json.Unmarshal(w.Body.Bytes(), &health))
			req := map[string]string{"resourceType": "mcp-server", "yaml": "name: added\ncommand: [test]\n"}
			preview := previewRequest(t, s, req)
			require.Equal(t, before, dirSnapshot(t, dir))
			write := appendRequest(t, s, req)
			require.Equal(t, preview.Code, write.Code)
			if hosts == "decoy" {
				require.Equal(t, "errors", health.Validation.Status)
				require.Equal(t, http.StatusUnprocessableEntity, write.Code)
				require.Contains(t, write.Body.String(), "ssh.knownHostsFile")
				require.Equal(t, before, dirSnapshot(t, dir))
				return
			}
			require.Equal(t, "valid", health.Validation.Status)
			require.Equal(t, http.StatusOK, write.Code, write.Body.String())
			var diff appendPreviewBody
			require.NoError(t, json.Unmarshal(preview.Body.Bytes(), &diff))
			require.Equal(t, body, diff.Before)
			require.Contains(t, diff.After, "knownHostsFile: near")
			require.Contains(t, diff.After, "name: added")
			require.Equal(t, diff.After, dirSnapshot(t, dir)["stack.yaml"])
		})
	}
}
