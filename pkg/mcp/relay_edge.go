package mcp

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"sort"

	"github.com/gridctl/gridctl/pkg/jsonrpc"
)

func statelessRelayRaw(outcome relayResult) json.RawMessage {
	if outcome.passThrough {
		return outcome.raw
	}
	return mergeStatelessFields(outcome.raw, outcome.fields)
}

// patchRawObject is the key-level merge every relay rewrite shares. It
// sets each key in set and drops each key in remove; every other member
// keeps its value bytes and its position. Keys added by set are
// appended in sorted order. A duplicate key collapses to its last
// value at its first position, matching what encoding/json keeps. ok is
// false when raw is not exactly one JSON object.
func patchRawObject(raw json.RawMessage, set map[string]json.RawMessage, remove []string) (json.RawMessage, bool) {
	type member struct {
		key   string
		value json.RawMessage
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	tok, err := dec.Token()
	if err != nil || tok != json.Delim('{') {
		return nil, false
	}
	var members []member
	index := make(map[string]int)
	for dec.More() {
		keyTok, err := dec.Token()
		if err != nil {
			return nil, false
		}
		key, ok := keyTok.(string)
		if !ok {
			return nil, false
		}
		var value json.RawMessage
		if err := dec.Decode(&value); err != nil {
			return nil, false
		}
		if i, seen := index[key]; seen {
			members[i].value = value
			continue
		}
		index[key] = len(members)
		members = append(members, member{key: key, value: value})
	}
	if end, err := dec.Token(); err != nil || end != json.Delim('}') {
		return nil, false
	}
	var extra json.RawMessage
	if err := dec.Decode(&extra); err != io.EOF {
		return nil, false
	}

	dropped := make(map[string]struct{}, len(remove))
	for _, key := range remove {
		dropped[key] = struct{}{}
	}
	var buf bytes.Buffer
	buf.WriteByte('{')
	first := true
	write := func(key string, value json.RawMessage) bool {
		encodedKey, err := json.Marshal(key)
		if err != nil {
			return false
		}
		if !first {
			buf.WriteByte(',')
		}
		first = false
		buf.Write(encodedKey)
		buf.WriteByte(':')
		buf.Write(value)
		return true
	}
	for _, m := range members {
		if _, drop := dropped[m.key]; drop {
			continue
		}
		value := m.value
		if replacement, ok := set[m.key]; ok {
			value = replacement
		}
		if !write(m.key, value) {
			return nil, false
		}
	}
	added := make([]string, 0, len(set))
	for key := range set {
		if _, exists := index[key]; exists {
			continue
		}
		if _, drop := dropped[key]; drop {
			continue
		}
		added = append(added, key)
	}
	sort.Strings(added)
	for _, key := range added {
		if !write(key, set[key]) {
			return nil, false
		}
	}
	buf.WriteByte('}')
	return buf.Bytes(), true
}

// writeStatelessMissingInputCapability writes the HTTP 400 refusal for
// a missing client capability. noun is "prompt" or "resource". The
// status, code, and wording match tools/call, which keeps its own call site.
func writeStatelessMissingInputCapability(w http.ResponseWriter, req *jsonrpc.Request, noun, capability string) {
	writeStatelessResponse(w, http.StatusBadRequest, jsonrpc.NewErrorResponse(
		req.ID, ErrCodeMissingRequiredClientCapability,
		fmt.Sprintf("%s requires the %q client capability, which the request did not declare", noun, capability)))
}

func writeStatelessRelayError(w http.ResponseWriter, req *jsonrpc.Request, err error) {
	if resp, ok := downstreamRelayResponse(req.ID, err); ok {
		writeStatelessResponse(w, http.StatusOK, resp)
		return
	}
	writeStatelessResponse(w, http.StatusOK, jsonrpc.NewErrorResponse(req.ID, jsonrpc.InternalError, err.Error()))
}

func writeStatelessResourceError(w http.ResponseWriter, req *jsonrpc.Request, uri string, err error) {
	var nf *ResourceNotFoundError
	if errors.As(err, &nf) {
		writeStatelessResponse(w, http.StatusOK, jsonrpc.NewErrorResponseWithData(
			req.ID, jsonrpc.InvalidParams, nf.Error(), map[string]string{"uri": uri}))
		return
	}
	if resp, ok := downstreamRelayResponse(req.ID, err); ok {
		writeStatelessResponse(w, http.StatusOK, resp)
		return
	}
	writeStatelessResponse(w, http.StatusOK, jsonrpc.NewErrorResponseWithData(
		req.ID, jsonrpc.InvalidParams, err.Error(), map[string]string{"uri": uri}))
}

func handshakeRelayError(id *json.RawMessage, err error) jsonrpc.Response {
	if resp, ok := downstreamRelayResponse(id, err); ok {
		return resp
	}
	return jsonrpc.NewErrorResponse(id, jsonrpc.InternalError, err.Error())
}

func handshakeResourceError(id *json.RawMessage, uri string, err error) jsonrpc.Response {
	var nf *ResourceNotFoundError
	if errors.As(err, &nf) {
		return jsonrpc.NewErrorResponseWithData(id, ErrCodeResourceNotFound, nf.Error(), map[string]string{"uri": uri})
	}
	if resp, ok := downstreamRelayResponse(id, err); ok {
		return resp
	}
	return jsonrpc.NewErrorResponseWithData(id, ErrCodeResourceNotFound, err.Error(), map[string]string{"uri": uri})
}

func downstreamRelayResponse(id *json.RawMessage, err error) (jsonrpc.Response, bool) {
	var de *DownstreamRelayError
	if !errors.As(err, &de) {
		return jsonrpc.Response{}, false
	}
	if de.RPC != nil {
		return jsonrpc.Response{
			JSONRPC: "2.0",
			ID:      id,
			Error:   &jsonrpc.Error{Code: de.RPC.Code, Message: de.RPC.Message, Data: de.RPC.Data},
		}, true
	}
	return jsonrpc.NewErrorResponse(id, jsonrpc.InternalError, de.Error()), true
}
