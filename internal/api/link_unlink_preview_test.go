package api

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/gridctl/gridctl/pkg/wiring"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func doUnlinkPreview(s *Server, slug, body string) *httptest.ResponseRecorder {
	target := "/api/clients/" + slug + "/unlink/preview"
	var req *http.Request
	if body == "" {
		req = loopbackRequest(http.MethodPost, target, nil)
	} else {
		req = loopbackRequest(http.MethodPost, target, strings.NewReader(body))
	}
	req.SetPathValue("slug", slug)
	w := httptest.NewRecorder()
	s.handleUnlinkPreview(w, req)
	return w
}

func lockPathForStack(stackPath string) string {
	return filepath.Join(filepath.Dir(stackPath), ".gridctl", "project.lock.yaml")
}

func assertNoBackupFiles(t *testing.T, root string) {
	t.Helper()
	err := filepath.Walk(root, func(path string, info os.FileInfo, err error) error {
		if err != nil {
			return err
		}
		if info.IsDir() {
			return nil
		}
		if strings.Contains(info.Name(), ".gridctl-backup-") {
			t.Errorf("unexpected backup %s", path)
		}
		return nil
	})
	require.NoError(t, err)
}

func TestHandleUnlinkPreview_WritesNothing(t *testing.T) {
	t.Run("existing lockfile", func(t *testing.T) {
		grok := &linkFakeProv{slug: "grok", detected: true}
		path, s := newLinkHarness(t, grok)
		linked := doLinkRequest(s, http.MethodPost, "grok", "", "")
		require.Equal(t, http.StatusOK, linked.Code, linked.Body.String())
		require.NoError(t, os.WriteFile(grok.configPath, []byte("{\n  \"keep\": true\n}\n"), 0o600))

		lockPath := lockPathForStack(path)
		beforeStack, err := os.ReadFile(path)
		require.NoError(t, err)
		beforeConfig, err := os.ReadFile(grok.configPath)
		require.NoError(t, err)
		beforeLock, err := os.ReadFile(lockPath)
		require.NoError(t, err)
		require.NotEmpty(t, beforeLock)
		linksBefore := len(grok.linkCalls)
		unlinksBefore := len(grok.unlinkNames)

		w := doUnlinkPreview(s, "grok", "")
		require.Equal(t, http.StatusOK, w.Code, w.Body.String())

		afterStack, err := os.ReadFile(path)
		require.NoError(t, err)
		afterConfig, err := os.ReadFile(grok.configPath)
		require.NoError(t, err)
		afterLock, err := os.ReadFile(lockPath)
		require.NoError(t, err)
		assert.Equal(t, beforeStack, afterStack)
		assert.Equal(t, beforeConfig, afterConfig)
		assert.Equal(t, beforeLock, afterLock)
		assert.Equal(t, unlinksBefore, len(grok.unlinkNames), "preview must not unlink")
		assert.Equal(t, linksBefore, len(grok.linkCalls), "preview must not link")
		assertNoBackupFiles(t, filepath.Dir(path))
	})

	t.Run("absent lockfile stays absent", func(t *testing.T) {
		grok := &linkFakeProv{slug: "grok", detected: true}
		path, s := newLinkHarness(t, grok)
		require.NoError(t, os.WriteFile(grok.configPath, []byte("{\n  \"keep\": true\n}\n"), 0o600))
		beforeConfig, err := os.ReadFile(grok.configPath)
		require.NoError(t, err)
		beforeStack, err := os.ReadFile(path)
		require.NoError(t, err)
		lockPath := lockPathForStack(path)
		_, err = os.Stat(lockPath)
		require.True(t, os.IsNotExist(err))

		w := doUnlinkPreview(s, "grok", "")
		require.Equal(t, http.StatusOK, w.Code, w.Body.String())

		afterConfig, err := os.ReadFile(grok.configPath)
		require.NoError(t, err)
		afterStack, err := os.ReadFile(path)
		require.NoError(t, err)
		assert.Equal(t, beforeConfig, afterConfig)
		assert.Equal(t, beforeStack, afterStack)
		_, err = os.Stat(lockPath)
		assert.True(t, os.IsNotExist(err), "preview must not create the project lockfile")
		assertNoBackupFiles(t, filepath.Dir(path))
	})
}

func TestHandleUnlinkPreview_UnknownSlug(t *testing.T) {
	_, s := newLinkHarness(t, &linkFakeProv{slug: "grok", detected: true})
	w := doUnlinkPreview(s, "nope", "")
	require.Equal(t, http.StatusNotFound, w.Code)
	assert.Contains(t, w.Body.String(), errCodeUnknownClient)
}

func TestHandleUnlinkPreview_NeitherLinkedNorDeclared(t *testing.T) {
	grok := &linkFakeProv{slug: "grok", detected: true}
	_, s := newLinkHarness(t, grok)
	w := doUnlinkPreview(s, "grok", "")
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	var resp unlinkPreviewResponse
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &resp))
	assert.Equal(t, wiring.ActionNotLinked, resp.Action)
	assert.False(t, resp.Declared)
	assert.Empty(t, resp.StackDiff)
	assert.True(t, resp.Detected)
}

func TestHandleUnlinkPreview_NotDetected(t *testing.T) {
	claude := &linkFakeProv{slug: "claude", detected: false}
	_, s := newLinkHarness(t, claude)
	w := doUnlinkPreview(s, "claude", "")
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	var resp unlinkPreviewResponse
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &resp))
	assert.Equal(t, actionNotDetected, resp.Action)
	assert.False(t, resp.Detected)
	assert.True(t, resp.Declared)
	assert.Empty(t, resp.ConfigPath)
	assert.NotEmpty(t, resp.StackDiff)
	assert.NotContains(t, resp.StackDiff, "---")
	assert.NotContains(t, resp.StackDiff, "+++")
}

func TestHandleUnlinkPreview_GroupName(t *testing.T) {
	cursor := &linkFakeProv{
		slug:     "cursor",
		detected: true,
		entries:  map[string]map[string]any{"gridctl-dev": {"url": "https://example.invalid/foreign"}},
	}
	_, s := newLinkHarness(t, cursor)
	w := doUnlinkPreview(s, "cursor", `{"name":"other"}`)
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	var resp unlinkPreviewResponse
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &resp))
	assert.Equal(t, "gridctl-dev", resp.ServerName)
	assert.Equal(t, wiring.ActionSkippedForeign, resp.Action)
	assert.True(t, resp.Declared)
	assert.NotEmpty(t, resp.Detail)
	assert.NotEmpty(t, resp.Remediation)
	assert.Equal(t, resp.Before, resp.After)
	assert.NotEmpty(t, resp.StackDiff)
}

func TestHandleUnlinkPreview_BrokenStack(t *testing.T) {
	claude := &linkFakeProv{slug: "claude", detected: true}
	path, s := newLinkHarness(t, claude)
	require.NoError(t, os.WriteFile(s.stackFile, []byte(":\n  broken: [\n"), 0o600))
	before, err := os.ReadFile(path)
	require.NoError(t, err)

	w := doUnlinkPreview(s, "claude", "")
	require.Equal(t, http.StatusInternalServerError, w.Code, w.Body.String())
	after, err := os.ReadFile(path)
	require.NoError(t, err)
	assert.Equal(t, before, after)
	assert.Empty(t, claude.unlinkNames)
	_, err = os.Stat(lockPathForStack(path))
	assert.True(t, os.IsNotExist(err))
}

func TestHandleUnlinkPreview_SkippedDrift(t *testing.T) {
	grok := &linkFakeProv{slug: "grok", detected: true}
	path, s := newLinkHarness(t, grok)
	linked := doLinkRequest(s, http.MethodPost, "grok", "", "")
	require.Equal(t, http.StatusOK, linked.Code, linked.Body.String())
	grok.entries["gridctl"] = map[string]any{"url": "https://example.invalid/edited"}
	beforeLock, err := os.ReadFile(lockPathForStack(path))
	require.NoError(t, err)

	w := doUnlinkPreview(s, "grok", "")
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	var resp unlinkPreviewResponse
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &resp))
	assert.Equal(t, wiring.ActionSkippedDrift, resp.Action)
	assert.NotEmpty(t, resp.Detail)
	assert.NotEmpty(t, resp.Remediation)
	assert.Equal(t, resp.Before, resp.After)
	afterLock, err := os.ReadFile(lockPathForStack(path))
	require.NoError(t, err)
	assert.Equal(t, beforeLock, afterLock)
}

func TestHandleUnlinkPreview_WouldRemoveWhenKeyGone(t *testing.T) {
	grok := &linkFakeProv{slug: "grok", detected: true}
	_, s := newLinkHarness(t, grok)
	linked := doLinkRequest(s, http.MethodPost, "grok", "", "")
	require.Equal(t, http.StatusOK, linked.Code, linked.Body.String())
	delete(grok.entries, "gridctl")

	w := doUnlinkPreview(s, "grok", "")
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	var resp unlinkPreviewResponse
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &resp))
	assert.Equal(t, wiring.ActionWouldRemove, resp.Action)
	assert.Equal(t, resp.Before, resp.After)
	assert.Empty(t, grok.unlinkNames)
}

func TestHandleUnlinkPreview_ActionError(t *testing.T) {
	listErr := errors.New("cannot read config")

	t.Run("readable file still includes the diff", func(t *testing.T) {
		grok := &linkFakeProv{slug: "grok", detected: true, listErr: listErr}
		path, s := newLinkHarness(t, grok)
		beforeConfig, err := os.ReadFile(grok.configPath)
		require.NoError(t, err)
		beforeStack, err := os.ReadFile(path)
		require.NoError(t, err)

		w := doUnlinkPreview(s, "grok", "")
		require.Equal(t, http.StatusOK, w.Code, w.Body.String())
		var resp unlinkPreviewResponse
		require.NoError(t, json.Unmarshal(w.Body.Bytes(), &resp))
		assert.Equal(t, wiring.ActionError, resp.Action)
		assert.Equal(t, listErr.Error(), resp.Detail)
		assert.NotEmpty(t, resp.Before)
		assert.Equal(t, resp.Before, resp.After)
		assert.Empty(t, grok.unlinkNames)

		afterConfig, err := os.ReadFile(grok.configPath)
		require.NoError(t, err)
		afterStack, err := os.ReadFile(path)
		require.NoError(t, err)
		assert.Equal(t, beforeConfig, afterConfig)
		assert.Equal(t, beforeStack, afterStack)
		_, err = os.Stat(lockPathForStack(path))
		assert.True(t, os.IsNotExist(err))
	})

	t.Run("unreadable file is the engine error, not a 500", func(t *testing.T) {
		grok := &linkFakeProv{slug: "grok", detected: true, listErr: listErr}
		path, s := newLinkHarness(t, grok)
		require.NoError(t, os.WriteFile(grok.configPath, []byte("{"), 0o600))
		beforeConfig, err := os.ReadFile(grok.configPath)
		require.NoError(t, err)
		beforeStack, err := os.ReadFile(path)
		require.NoError(t, err)

		w := doUnlinkPreview(s, "grok", "")
		require.Equal(t, http.StatusOK, w.Code, w.Body.String())
		assert.NotContains(t, w.Body.String(), "Failed to compute config diff")
		var resp unlinkPreviewResponse
		require.NoError(t, json.Unmarshal(w.Body.Bytes(), &resp))
		assert.Equal(t, wiring.ActionError, resp.Action)
		assert.Equal(t, listErr.Error(), resp.Detail)
		assert.True(t, resp.Detected)
		assert.Empty(t, resp.Before)
		assert.Empty(t, resp.After)
		assert.Empty(t, grok.unlinkNames)

		afterConfig, err := os.ReadFile(grok.configPath)
		require.NoError(t, err)
		afterStack, err := os.ReadFile(path)
		require.NoError(t, err)
		assert.Equal(t, beforeConfig, afterConfig)
		assert.Equal(t, beforeStack, afterStack)
		_, err = os.Stat(lockPathForStack(path))
		assert.True(t, os.IsNotExist(err))
		assertNoBackupFiles(t, filepath.Dir(path))
	})
}
