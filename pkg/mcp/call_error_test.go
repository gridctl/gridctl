package mcp

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"log/slog"
	"strings"
	"testing"

	"go.uber.org/mock/gomock"
)

func sensitiveSentinel(t *testing.T) string {
	t.Helper()
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		t.Fatal(err)
	}
	return "gca2a_t1_" + base64.RawURLEncoding.EncodeToString(b)
}

func TestGateway_OrdinaryErrorDeliveryPreserved(t *testing.T) {
	secret := sensitiveSentinel(t)
	var logs bytes.Buffer
	g := NewGateway()
	g.SetLogger(slog.New(slog.NewJSONHandler(&logs, nil)))
	ctrl := gomock.NewController(t)
	client := setupMockAgentClient(ctrl, "agent", []Tool{{Name: "send"}})
	client.EXPECT().CallTool(gomock.Any(), "send", gomock.Any()).Return(nil, errors.New(secret))
	g.Router().AddClient(client)
	g.Router().RefreshTools()
	result, err := g.HandleToolsCall(context.Background(), ToolCallParams{Name: "agent__send"})
	if err != nil || !result.IsError || !strings.Contains(result.Content[0].Text, secret) {
		t.Fatal("ordinary caller error changed")
	}
	if strings.Contains(logs.String(), secret) {
		t.Fatal("ordinary error leaked into diagnostics")
	}
}
