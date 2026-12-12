package mcp

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
)

// ownedMetaKeys are the request _meta keys the gateway writes for itself
// on a downstream request. A client's values for them are never copied
// downstream: the protocol keys describe the gateway's own hop, and the
// trace keys come from the gateway's propagator.
var ownedMetaKeys = []string{
	metaKeyProtocolVersion,
	metaKeyClientInfo,
	metaKeyClientCapabilities,
	"traceparent",
	"tracestate",
	"baggage",
}

// withheldMetaKeys are removed without replacement. The gateway does not
// relay progress, and client tokens can collide on a shared connection.
var withheldMetaKeys = []string{"progressToken"}

const metaMember = "_meta"

var errMetaNotObject = errors.New("_meta is not a JSON object")

// isOwnedMetaKey matches with strings.EqualFold, the fold encoding/json
// uses to bind struct fields, so a variant a Go server would bind (for
// example U+017F for s) is treated as the owned key.
func isOwnedMetaKey(key string) bool {
	for _, owned := range ownedMetaKeys {
		if strings.EqualFold(key, owned) {
			return true
		}
	}
	return false
}

func isRemovedMetaKey(key string) bool {
	if isOwnedMetaKey(key) {
		return true
	}
	for _, withheld := range withheldMetaKeys {
		if strings.EqualFold(key, withheld) {
			return true
		}
	}
	return false
}

// stripOwnedMeta returns downstream request params with gateway-owned keys
// and progressToken removed from _meta. Non-object params are returned
// unchanged. It fails closed: when a _meta member may be present and
// the params cannot be decoded or re-encoded, it returns an error and
// never the unstripped bytes.
func stripOwnedMeta(params json.RawMessage) (json.RawMessage, error) {
	trimmed := bytes.TrimLeft(params, " \t\r\n")
	if len(trimmed) == 0 || trimmed[0] != '{' {
		return params, nil
	}
	if !mayHoldMetaMember(trimmed) {
		return params, nil
	}
	var obj map[string]json.RawMessage
	if err := json.Unmarshal(trimmed, &obj); err != nil {
		return nil, fmt.Errorf("stripping request _meta: %w", err)
	}
	found := false
	for name := range obj {
		if name == metaMember {
			found = true
			continue
		}
		// A Go server binds a case variant of the member name to its
		// _meta field, so the variant is removed whole, never merged.
		if strings.EqualFold(name, metaMember) {
			delete(obj, name)
			found = true
		}
	}
	if !found {
		return params, nil
	}
	if raw, ok := obj[metaMember]; ok {
		meta, err := decodeMetaObject(raw)
		if err != nil {
			delete(obj, metaMember)
		} else {
			for key := range meta {
				if isRemovedMetaKey(key) {
					delete(meta, key)
				}
			}
			if len(meta) == 0 {
				delete(obj, metaMember)
			} else {
				encoded, err := json.Marshal(meta)
				if err != nil {
					return nil, fmt.Errorf("stripping request _meta: %w", err)
				}
				obj[metaMember] = encoded
			}
		}
	}
	out, err := json.Marshal(obj)
	if err != nil {
		return nil, fmt.Errorf("stripping request _meta: %w", err)
	}
	return out, nil
}

// mayHoldMetaMember is the sound skip check for stripOwnedMeta: params
// hold no _meta member when the bytes contain no "_meta" under ASCII
// case folding and no JSON unicode escape. ASCII folding is enough here
// because "_meta" has no letter with a non-ASCII fold.
func mayHoldMetaMember(params []byte) bool {
	if bytes.Contains(params, []byte(`\u`)) {
		return true
	}
	found, _ := scanMetaSpellings(params)
	return found
}

// mayHoldMetaVariant reports whether params may hold a member that
// encoding/json binds to a _meta field but is not spelled exactly
// _meta: a case variant, or any name written with a unicode escape.
func mayHoldMetaVariant(params []byte) bool {
	if bytes.Contains(params, []byte(`\u`)) {
		return true
	}
	_, variant := scanMetaSpellings(params)
	return variant
}

// scanMetaSpellings finds "_meta" under ASCII case folding and reports
// whether any occurrence is not spelled exactly.
func scanMetaSpellings(params []byte) (found, variant bool) {
	n := len(metaMember)
	for i := 0; i+n <= len(params); i++ {
		if params[i] != '_' {
			continue
		}
		match := true
		for j := 1; j < n; j++ {
			c := params[i+j]
			if 'A' <= c && c <= 'Z' {
				c += 'a' - 'A'
			}
			if c != metaMember[j] {
				match = false
				break
			}
		}
		if match {
			found = true
			if string(params[i:i+n]) != metaMember {
				return true, true
			}
		}
	}
	return found, false
}

// decodeMetaObject decodes a _meta value that must be a JSON object.
// Values stay raw so numbers are never rewritten.
func decodeMetaObject(raw json.RawMessage) (map[string]json.RawMessage, error) {
	trimmed := bytes.TrimLeft(raw, " \t\r\n")
	if len(trimmed) == 0 || trimmed[0] != '{' {
		return nil, errMetaNotObject
	}
	var meta map[string]json.RawMessage
	if err := json.Unmarshal(trimmed, &meta); err != nil {
		return nil, err
	}
	return meta, nil
}

// prepareDownstreamParams is the one writer for downstream request
// params on every transport: it strips gateway-owned keys and progressToken
// from client _meta, then writes trace keys and, on a stateless
// server, its protocol keys. A strip failure fails the request.
func prepareDownstreamParams(ctx context.Context, params json.RawMessage, era ProtocolEra, server, version string, extensions func() []string, onStrip func([]string)) (json.RawMessage, error) {
	stripped, err := stripOwnedMeta(params)
	if err != nil {
		return nil, err
	}
	return writeGatewayMeta(ctx, stripped, era, server, version, extensions, onStrip), nil
}

// writeGatewayMeta writes the gateway's trace keys and, on a stateless
// server, its protocol keys. The two writers touch disjoint keys.
func writeGatewayMeta(ctx context.Context, params json.RawMessage, era ProtocolEra, server, version string, extensions func() []string, onStrip func([]string)) json.RawMessage {
	out := injectMetaTraceparent(ctx, params)
	if era == EraStateless {
		out = stampStatelessMeta(ctx, out, server, version, extensions(), onStrip)
	}
	return out
}

// gatewayMetaParams marks params whose _meta the gateway wrote itself:
// the server/discover probes, which declare the stateless protocol keys
// before the server's generation is known. They hold no client input,
// so the transport writer does not strip them.
type gatewayMetaParams map[string]any

// encodeParams marshals params for a downstream request and prepares
// them with this client's generation, identity, and strip reporting.
func (r *RPCClient) encodeParams(ctx context.Context, params any) (json.RawMessage, error) {
	var raw json.RawMessage
	if params != nil {
		encoded, err := json.Marshal(params)
		if err != nil {
			return nil, fmt.Errorf("marshaling params: %w", err)
		}
		raw = encoded
	}
	if _, own := params.(gatewayMetaParams); own {
		return writeGatewayMeta(ctx, raw, r.Era(), r.Name(), r.ProtocolVersion(), r.copyProtocolExtensions, r.notifyCapabilityStrip), nil
	}
	prepared, err := prepareDownstreamParams(ctx, raw, r.Era(), r.Name(), r.ProtocolVersion(), r.copyProtocolExtensions, r.notifyCapabilityStrip)
	if err != nil {
		return nil, fmt.Errorf("preparing params: %w", err)
	}
	return prepared, nil
}

// carriedMetaKey holds a client's tools/call request _meta for the one
// downstream call that dispatch makes on its behalf.
type carriedMetaKey struct{}

func withCarriedMeta(ctx context.Context, meta json.RawMessage) context.Context {
	if len(meta) == 0 {
		return ctx
	}
	return context.WithValue(ctx, carriedMetaKey{}, meta)
}

func carriedMetaFromContext(ctx context.Context) json.RawMessage {
	v, _ := ctx.Value(carriedMetaKey{}).(json.RawMessage)
	return v
}
