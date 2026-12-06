package config

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
	"gopkg.in/yaml.v3"
)

func TestValidate_A2ARemoved(t *testing.T) {
	const token = "synthetic-a2a-bearer"
	cases := []struct {
		name string
		body string
	}{
		{
			name: "full block",
			body: "version: \"1\"\nname: demo\nmcp-servers:\n  - name: agent\n    a2a:\n      card: https://agent.example/card\n      endpoint: https://agent.example/rpc\n      dialect: \"1.0\"\n      profile: bedrock\n      include: [chat]\n      timeout: 5m\n      auth:\n        type: bearer\n        token: " + token + "\n",
		},
		{
			name: "session id",
			body: "version: \"1\"\nname: demo\nmcp-servers:\n  - name: agent\n    a2a:\n      card: https://agent.example/card\n      auth:\n        type: bearer\n        token: " + token + "\n        session_id: caller-picked\n",
		},
		{
			name: "unknown nested key",
			body: "version: \"1\"\nname: demo\nmcp-servers:\n  - name: agent\n    a2a:\n      card: https://agent.example/card\n      auth:\n        type: bearer\n        token: " + token + "\n        extra: 1\n",
		},
		{
			name: "empty mapping",
			body: "version: \"1\"\nname: demo\nmcp-servers:\n  - name: agent\n    a2a: {}\n",
		},
		{
			name: "beside url",
			body: "version: \"1\"\nname: demo\nmcp-servers:\n  - name: agent\n    url: https://example.test/mcp\n    a2a: {}\n",
		},
		{
			name: "beside execution",
			body: "version: \"1\"\nname: demo\nmcp-servers:\n  - name: agent\n    a2a: {}\n    execution:\n      mode: hardened\n",
		},
		{
			name: "scalar",
			body: "version: \"1\"\nname: demo\nmcp-servers:\n  - name: agent\n    a2a: hello\n",
		},
		{
			name: "sequence",
			body: "version: \"1\"\nname: demo\nmcp-servers:\n  - name: agent\n    a2a: [1, 2]\n",
		},
	}
	for _, tc := range cases {
		for _, experimental := range []bool{false, true} {
			name := tc.name
			body := tc.body
			if experimental {
				name += "/flag"
				body = strings.Replace(body, "name: demo\n", "name: demo\nexperimental:\n  a2a: true\n", 1)
			}
			t.Run(name, func(t *testing.T) {
				stack, err := DecodeStack([]byte(body))
				require.NoError(t, err)
				require.NotNil(t, stack.MCPServers[0].A2A)
				err = Validate(stack)
				require.Error(t, err)
				var ve ValidationErrors
				require.ErrorAs(t, err, &ve)
				var forServer []ValidationError
				for _, item := range ve {
					if strings.HasPrefix(item.Field, "mcp-servers[0]") {
						forServer = append(forServer, item)
					}
				}
				require.Len(t, forServer, 1)
				require.Equal(t, "mcp-servers[0].a2a", forServer[0].Field)
				require.Equal(t, a2aRemovedMessage, forServer[0].Message)
				for _, item := range ve {
					require.NotContains(t, item.Message, "unknown field")
					require.NotContains(t, item.Field, ".execution")
					require.NotContains(t, item.Message, "must have")
					require.NotContains(t, item.Message, "can only have one of")
				}
				require.NotContains(t, err.Error(), token)

				result := ValidateWithIssues(stack)
				require.False(t, result.Valid)
				var issues []ValidationIssue
				for _, issue := range result.Issues {
					if issue.Field == "mcp-servers[0].a2a" {
						issues = append(issues, issue)
					}
				}
				require.Len(t, issues, 1)
				require.Equal(t, SeverityError, issues[0].Severity)
				require.Equal(t, a2aRemovedMessage, issues[0].Message)
			})
		}
	}
}

func TestValidate_A2ARemovedKeepsNameErrors(t *testing.T) {
	missing, err := DecodeStack([]byte("version: \"1\"\nname: demo\nmcp-servers:\n  - a2a: {}\n"))
	require.NoError(t, err)
	err = Validate(missing)
	require.Error(t, err)
	require.ErrorContains(t, err, "mcp-servers[0].name: is required")
	require.ErrorContains(t, err, "mcp-servers[0].a2a: "+a2aRemovedMessage)

	dup, err := DecodeStack([]byte("version: \"1\"\nname: demo\nmcp-servers:\n  - name: agent\n    a2a: {}\n  - name: agent\n    a2a: {}\n"))
	require.NoError(t, err)
	err = Validate(dup)
	require.ErrorContains(t, err, "duplicate MCP server name 'agent'")
	require.ErrorContains(t, err, "mcp-servers[1].a2a: "+a2aRemovedMessage)
}

func TestValidate_A2AFlagWarns(t *testing.T) {
	for _, env := range []string{"", "true"} {
		t.Run("env="+env, func(t *testing.T) {
			if env != "" {
				t.Setenv("GRIDCTL_EXPERIMENTAL_A2A", env)
			}
			stack, err := DecodeStack([]byte("version: \"1\"\nname: demo\nexperimental:\n  a2a: true\nnetwork:\n  name: demo\nmcp-servers:\n  - name: ext\n    url: https://example.test/mcp\n"))
			require.NoError(t, err)
			require.NoError(t, Validate(stack))
			result := ValidateWithIssues(stack)
			require.True(t, result.Valid)
			var warnings []ValidationIssue
			for _, issue := range result.Issues {
				if issue.Severity == SeverityWarning {
					warnings = append(warnings, issue)
				}
			}
			require.Len(t, warnings, 1)
			require.Equal(t, "experimental.a2a", warnings[0].Field)
			require.Contains(t, warnings[0].Message, "was removed")
			require.Equal(t, 1, result.WarningCount)
			require.Zero(t, result.ErrorCount)
		})
	}
}

func TestDecodeStack_A2AUnknownNestedKey(t *testing.T) {
	stack, err := DecodeStack([]byte("version: \"1\"\nname: demo\nexperimental:\n  a2a: true\nmcp-servers:\n  - name: agent\n    a2a:\n      card: https://example.test/card\n      auth:\n        type: bearer\n        token: ${var:TOKEN}\n        extra: 1\n"))
	require.NoError(t, err)
	require.NotNil(t, stack.MCPServers[0].A2A)
}

func TestRemovedA2A_DiscardsNode(t *testing.T) {
	var server MCPServer
	require.NoError(t, yaml.Unmarshal([]byte("name: agent\na2a:\n  auth:\n    token: synthetic-a2a-bearer\n    session_id: picked\n    extra: 1\n"), &server))
	require.NotNil(t, server.A2A)
	encoded, err := yaml.Marshal(server)
	require.NoError(t, err)
	require.NotContains(t, string(encoded), "synthetic-a2a-bearer")
	require.Contains(t, string(encoded), "a2a: {}")

	var absent MCPServer
	require.NoError(t, yaml.Unmarshal([]byte("name: agent\na2a: ~\n"), &absent))
	require.Nil(t, absent.A2A)
}

func TestExportStack_A2ARefused(t *testing.T) {
	path := filepath.Join(t.TempDir(), "stack.yaml")
	const token = "synthetic-a2a-bearer"
	source := "name: demo\nmcp-servers:\n  - name: agent\n    a2a:\n      auth:\n        token: " + token + "\n"
	require.NoError(t, os.WriteFile(path, []byte(source), 0o600))
	stack, sources, err := ExportStack(context.Background(), path)
	require.Nil(t, stack)
	require.Empty(t, sources)
	require.ErrorContains(t, err, "mcp-servers[0].a2a: "+a2aRemovedMessage)
	require.NotContains(t, err.Error(), token)
	require.NotContains(t, err.Error(), "a2a: {}")
}
