package provisioner

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestDryRunUnlinkDiff_Parity(t *testing.T) {
	opts := defaultLinkOpts()
	for _, prov := range NewRegistry().clients {
		t.Run(prov.Slug(), func(t *testing.T) {
			dir := t.TempDir()
			path := filepath.Join(dir, "config"+configExt(prov))
			require.NoError(t, seedForeignEntry(prov, path))
			require.NoError(t, prov.Link(path, opts))

			raw, err := os.ReadFile(path)
			require.NoError(t, err)
			backups := backupNames(t, dir)

			_, after, err := DryRunUnlinkDiff(path, prov, opts.ServerName)
			require.NoError(t, err)
			mid, err := os.ReadFile(path)
			require.NoError(t, err)
			assert.Equal(t, string(raw), string(mid), "dry run must not write the config")
			assert.Equal(t, backups, backupNames(t, dir), "dry run must not create a backup")

			require.NoError(t, prov.Unlink(path, opts.ServerName))
			got := formatReadConfig(t, prov, path)
			assert.Equal(t, after, got)
		})
	}
}

func TestDryRunUnlinkDiff_ContinueCases(t *testing.T) {
	c := newContinueDev()
	opts := defaultLinkOpts()
	foreign := map[string]any{
		"name": "other",
		"transport": map[string]any{
			"type": "sse",
			"url":  "https://example.invalid",
		},
	}
	gateway := map[string]any{
		"name": opts.ServerName,
		"transport": map[string]any{
			"type": "streamable-http",
			"url":  opts.GatewayURL,
		},
	}

	t.Run("legacy key beside foreign", func(t *testing.T) {
		path := filepath.Join(t.TempDir(), "config.json")
		require.NoError(t, writeJSONFile(path, map[string]any{
			"experimental": map[string]any{
				continueLegacyMCPKey: []any{gateway, foreign},
			},
		}))
		assertUnlinkParity(t, c, path, opts.ServerName)
	})

	t.Run("gateway is the only entry", func(t *testing.T) {
		path := filepath.Join(t.TempDir(), "config.json")
		require.NoError(t, writeJSONFile(path, map[string]any{
			"experimental": map[string]any{
				continueMCPKey: []any{gateway},
			},
		}))
		assertUnlinkParity(t, c, path, opts.ServerName)
	})
}

func TestDryRunDiff_ContinueLinkParity(t *testing.T) {
	c := newContinueDev()
	opts := defaultLinkOpts()

	t.Run("new entry", func(t *testing.T) {
		dir := t.TempDir()
		path := filepath.Join(dir, "config.json")
		require.NoError(t, writeJSONFile(path, map[string]any{
			"keep": true,
			"experimental": map[string]any{
				continueMCPKey: []any{
					map[string]any{"name": "other", "transport": map[string]any{"type": "sse", "url": "https://example.invalid"}},
				},
			},
		}))
		assertLinkParity(t, c, path, opts)
	})

	t.Run("existing entry under legacy key", func(t *testing.T) {
		dir := t.TempDir()
		path := filepath.Join(dir, "config.json")
		require.NoError(t, writeJSONFile(path, map[string]any{
			"experimental": map[string]any{
				continueLegacyMCPKey: []any{
					c.buildEntry(opts),
					map[string]any{"name": "other", "transport": map[string]any{"type": "sse", "url": "https://example.invalid"}},
				},
			},
		}))
		assertLinkParity(t, c, path, opts)
	})
}

func TestDryRunUnlinkDiff_MissingYieldsNoChange(t *testing.T) {
	p := newClaudeDesktop()
	dir := t.TempDir()

	t.Run("missing file", func(t *testing.T) {
		path := filepath.Join(dir, "missing.json")
		before, after, err := DryRunUnlinkDiff(path, p, "gridctl")
		require.NoError(t, err)
		assert.Equal(t, before, after)
		_, statErr := os.Stat(path)
		assert.True(t, os.IsNotExist(statErr))
		assert.Empty(t, backupNames(t, dir))
	})

	t.Run("missing container", func(t *testing.T) {
		path := filepath.Join(dir, "empty.json")
		require.NoError(t, writeJSONFile(path, map[string]any{"keep": true}))
		raw, err := os.ReadFile(path)
		require.NoError(t, err)
		before, after, err := DryRunUnlinkDiff(path, p, "gridctl")
		require.NoError(t, err)
		assert.Equal(t, before, after)
		mid, err := os.ReadFile(path)
		require.NoError(t, err)
		assert.Equal(t, raw, mid)
	})

	t.Run("missing entry", func(t *testing.T) {
		path := filepath.Join(dir, "foreign.json")
		require.NoError(t, writeJSONFile(path, map[string]any{
			"mcpServers": map[string]any{"other": map[string]any{"url": "https://example.invalid"}},
		}))
		before, after, err := DryRunUnlinkDiff(path, p, "gridctl")
		require.NoError(t, err)
		assert.Equal(t, before, after)
	})
}

func assertUnlinkParity(t *testing.T, prov ClientProvisioner, path, serverName string) {
	t.Helper()
	raw, err := os.ReadFile(path)
	require.NoError(t, err)
	_, after, err := DryRunUnlinkDiff(path, prov, serverName)
	require.NoError(t, err)
	mid, err := os.ReadFile(path)
	require.NoError(t, err)
	assert.Equal(t, string(raw), string(mid))
	require.NoError(t, prov.Unlink(path, serverName))
	assert.Equal(t, after, formatReadConfig(t, prov, path))
}

func assertLinkParity(t *testing.T, prov ClientProvisioner, path string, opts LinkOptions) {
	t.Helper()
	raw, err := os.ReadFile(path)
	require.NoError(t, err)
	dir := filepath.Dir(path)
	backups := backupNames(t, dir)
	_, after, err := DryRunDiff(path, prov, opts)
	require.NoError(t, err)
	mid, err := os.ReadFile(path)
	require.NoError(t, err)
	assert.Equal(t, string(raw), string(mid), "link dry run must not write")
	assert.Equal(t, backups, backupNames(t, dir))
	require.NoError(t, prov.Link(path, opts))
	assert.Equal(t, after, formatReadConfig(t, prov, path))
}

func seedForeignEntry(prov ClientProvisioner, path string) error {
	foreign := map[string]any{"url": "https://example.invalid"}
	switch prov.(type) {
	case *VSCode:
		return writeJSONFile(path, map[string]any{"servers": map[string]any{"other": foreign}})
	case *Zed:
		return writeJSONFile(path, map[string]any{"context_servers": map[string]any{"other": foreign}})
	case *OpenCode:
		return writeJSONFile(path, map[string]any{"mcp": map[string]any{"other": foreign}})
	case *Goose:
		return writeYAMLFile(path, map[string]any{"extensions": map[string]any{"other": map[string]any{"uri": "https://example.invalid"}}})
	case *GrokBuild:
		return writeTOMLFile(path, map[string]any{"mcp_servers": map[string]any{"other": foreign}})
	case *ContinueDev:
		return writeJSONFile(path, map[string]any{
			"experimental": map[string]any{
				continueMCPKey: []any{
					map[string]any{"name": "other", "transport": map[string]any{"type": "sse", "url": "https://example.invalid"}},
				},
			},
		})
	default:
		return writeJSONFile(path, map[string]any{"mcpServers": map[string]any{"other": foreign}})
	}
}

func formatReadConfig(t *testing.T, prov ClientProvisioner, path string) string {
	t.Helper()
	switch prov.(type) {
	case *Goose:
		data, err := readYAMLFile(path)
		require.NoError(t, err)
		return formatYAML(data)
	case *GrokBuild:
		data, err := readTOMLFile(path)
		require.NoError(t, err)
		return formatTOML(data)
	default:
		data, _, err := readJSONFile(path)
		require.NoError(t, err)
		return formatJSON(data)
	}
}

func configExt(prov ClientProvisioner) string {
	switch prov.(type) {
	case *Goose:
		return ".yaml"
	case *GrokBuild:
		return ".toml"
	default:
		return ".json"
	}
}

func backupNames(t *testing.T, dir string) []string {
	t.Helper()
	entries, err := os.ReadDir(dir)
	require.NoError(t, err)
	var names []string
	for _, e := range entries {
		if strings.Contains(e.Name(), backupSuffix) {
			names = append(names, e.Name())
		}
	}
	return names
}
