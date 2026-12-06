package mcp

import "testing"

func TestDecodeUpstreamToolCall(t *testing.T) {
	var params ToolCallParams
	if err := decodeUpstreamToolCall([]byte(`{"name":"echo__echo","arguments":{"message":"hello"}}`), &params); err != nil {
		t.Fatal(err)
	}
	if params.Name != "echo__echo" || params.Arguments["message"] != "hello" {
		t.Fatalf("params = %+v", params)
	}
}
