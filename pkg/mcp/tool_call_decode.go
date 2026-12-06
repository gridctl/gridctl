package mcp

import "encoding/json"

func decodeUpstreamToolCall(body []byte, params *ToolCallParams) error {
	return json.Unmarshal(body, params)
}
