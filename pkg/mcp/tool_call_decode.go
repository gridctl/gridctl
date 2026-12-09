package mcp

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
)

var errTrailingToolCallInput = errors.New("trailing input after tools/call params")

// decodeUpstreamToolCall decodes client tools/call params in one pass.
// Argument numbers stay json.Number so an integer beyond float64's
// mantissa reaches the server exact. The client's request _meta is kept
// for the downstream call only when it is a JSON object.
func decodeUpstreamToolCall(body []byte, params *ToolCallParams) error {
	type toolCallParams ToolCallParams
	var wire struct {
		toolCallParams
		Meta json.RawMessage `json:"_meta"`
	}
	dec := json.NewDecoder(bytes.NewReader(body))
	dec.UseNumber()
	if err := dec.Decode(&wire); err != nil {
		return err
	}
	if _, err := dec.Token(); !errors.Is(err, io.EOF) {
		return errTrailingToolCallInput
	}
	*params = ToolCallParams(wire.toolCallParams)
	meta := wire.Meta
	// encoding/json binds a case variant such as _META to the field, so
	// a variant could replace the client's _meta. Only the member spelled
	// exactly _meta is carried.
	if len(meta) > 0 && mayHoldMetaVariant(body) {
		var members map[string]json.RawMessage
		if err := json.Unmarshal(body, &members); err != nil {
			return err
		}
		meta = members[metaMember]
	}
	params.meta = nil
	if trimmed := bytes.TrimLeft(meta, " \t\r\n"); len(trimmed) > 0 && trimmed[0] == '{' {
		params.meta = meta
	}
	return nil
}
