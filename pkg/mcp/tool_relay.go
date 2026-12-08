package mcp

import (
	"bytes"
	"encoding/json"
	"fmt"
	"strings"
)

// maxToolCallResultBytes is the largest tools/call result the gateway
// relays. Both the origin bytes and the decoded view are held for every
// in-flight call, so the bound caps that memory. It is not configurable.
const maxToolCallResultBytes = 16 << 20

// toolResultTooLargeError refuses a tools/call result over
// maxToolCallResultBytes before it is decoded. The text names the sizes
// and nothing from the result.
type toolResultTooLargeError struct {
	Size  int
	Limit int
}

func (e *toolResultTooLargeError) Error() string {
	return fmt.Sprintf("tools/call result is %d bytes, which exceeds the gateway's %d-byte relay limit; nothing was relayed", e.Size, e.Limit)
}

// taskNotNegotiatedError refuses a task result the gateway did not
// negotiate for this caller. The server has already accepted the work,
// so the text says the operation may still be running.
type taskNotNegotiatedError struct{}

func (taskNotNegotiatedError) Error() string {
	return "the server started a task that this caller cannot poll through the gateway, so the task result was not relayed; the operation may still be running, and the gateway did not cancel it and keeps no record of it"
}

// toolResultModeledKeys are the top-level keys ToolCallResult decodes.
// encoding/json matches struct fields under Unicode simple case folding,
// so a key that folds to one of these without being it would be decoded
// into the field while a client's parser sees a different key.
var toolResultModeledKeys = []string{
	"content", "isError", "structuredContent", "_meta",
	"resultType", "inputRequests", "requestState",
}

// toolRelayEligible reports whether raw can be relayed as the origin
// bytes. It must be exactly one JSON object with no duplicate top-level
// key, no top-level key that folds to a modeled key without being it,
// and no duplicate key inside an object element of content. Otherwise
// the gateway and a client's parser could read different values, and a
// rewrite deciding from the decoded view could miss the value relayed.
// The walk goes no deeper than content elements.
func toolRelayEligible(raw json.RawMessage) bool {
	occurrences, ok := jsonObjectOccurrences(raw)
	if !ok {
		return false
	}
	for key, values := range occurrences {
		if len(values) != 1 {
			return false
		}
		for _, modeled := range toolResultModeledKeys {
			if key != modeled && strings.EqualFold(key, modeled) {
				return false
			}
		}
	}
	content, ok := occurrences["content"]
	if !ok {
		return true
	}
	var blocks []json.RawMessage
	if err := json.Unmarshal(content[0], &blocks); err != nil {
		// Not an array: the struct decode fails or yields no blocks, so
		// there is no block a rewrite could read.
		return true
	}
	for _, block := range blocks {
		trimmed := bytes.TrimSpace(block)
		if len(trimmed) == 0 || trimmed[0] != '{' {
			continue
		}
		keys, ok := jsonObjectOccurrences(trimmed)
		if !ok {
			return false
		}
		for _, values := range keys {
			if len(values) != 1 {
				return false
			}
		}
	}
	return true
}

// attachToolRelay keeps raw beside result when it is eligible.
func attachToolRelay(result *ToolCallResult, raw json.RawMessage) {
	if result == nil || !toolRelayEligible(raw) {
		return
	}
	result.relay = &toolRelay{raw: raw}
}

// toolResultWire is the one place that decides the bytes an MCP edge
// writes for a tools/call result. With no origin bytes it encodes the
// decoded view. With origin bytes and no rewrite it returns them
// unchanged. Otherwise it replaces only the rewritten top-level keys,
// with values from the decoded view, and removes a rewritten key whose
// decoded value is empty. A patch that cannot be applied is an error:
// the origin bytes are never written in place of a rewrite.
func toolResultWire(result *ToolCallResult) (json.RawMessage, error) {
	if result == nil || result.relay == nil || len(result.relay.raw) == 0 {
		return json.Marshal(result)
	}
	if len(result.relay.patched) == 0 {
		return result.relay.raw, nil
	}
	decoded, err := json.Marshal(result)
	if err != nil {
		return nil, err
	}
	view, ok := jsonObject(decoded)
	if !ok {
		return nil, fmt.Errorf("tools/call result view is not an object")
	}
	set := make(map[string]json.RawMessage, len(result.relay.patched))
	var remove []string
	for key := range result.relay.patched {
		value, present := view[key]
		if !present || bytes.Equal(bytes.TrimSpace(value), []byte("null")) {
			remove = append(remove, key)
			continue
		}
		set[key] = value
	}
	out, ok := patchRawObject(result.relay.raw, set, remove)
	if !ok {
		return nil, fmt.Errorf("tools/call result could not be patched")
	}
	return out, nil
}

// statelessToolResultWire is toolResultWire for the stateless edge: a
// result with no resultType gets resultType complete as a key-level
// merge on the bytes the wire function chose, so unknown keys survive.
func statelessToolResultWire(result *ToolCallResult) (json.RawMessage, error) {
	wire, err := toolResultWire(result)
	if err != nil {
		return nil, err
	}
	if result != nil && result.ResultType != "" {
		return wire, nil
	}
	out, ok := patchRawObject(wire, map[string]json.RawMessage{"resultType": json.RawMessage(`"` + ResultTypeComplete + `"`)}, nil)
	if !ok {
		return nil, fmt.Errorf("tools/call result could not be patched")
	}
	return out, nil
}

// boundResultType returns resultType when it is printable ASCII of at
// most 64 bytes, else "". A server-supplied string enters a message only
// in that form.
func boundResultType(resultType string) string {
	if len(resultType) == 0 || len(resultType) > 64 || !printableASCII(resultType) {
		return ""
	}
	return resultType
}
