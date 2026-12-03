package mcp

import (
	"encoding/json"
	"sort"
)

// carriedClientCapabilityKeys and carriedClientExtensions are the
// allowlist of upstream client capabilities the gateway can relay end
// to end on a stateless downstream leg. One table for every stateless
// transport (HTTP, stdio, and local process; SSH uses ProcessClient and
// the same stamp). It takes no server configuration. Handshake-era
// servers, OpenAPI adapters, and A2A sources never receive the upstream
// declaration.
//
// Tasks returns only when the raw-relay round-trip test passes.
// CreateTaskResult is truncated on tools/call until then, so the
// gateway must not advertise Tasks in either direction. Any other
// extension, including file uploads, and any other top-level key,
// including experimental, is not implemented.
var carriedClientCapabilityKeys = map[string]struct{}{
	"elicitation": {},
	"sampling":    {},
	"roots":       {},
}

var carriedClientExtensions = map[string]struct{}{
	UIExtensionID: {},
}

const (
	// maxStrippedCapabilityNames is the number of distinct bounded names
	// stored per server. Further new names collapse into moreStripName.
	maxStrippedCapabilityNames = 32
	// maxStripNameBytes is the longest client-supplied name stored as
	// itself. Longer names, and names outside printable ASCII, are
	// recorded as invalidStripName.
	maxStripNameBytes = 128
	invalidStripName  = "(invalid name)"
	moreStripName     = "(more)"
)

// strippedCapabilityLogMessage is the Warn line emitted the first time
// a bounded name is recorded for a server. Repeats are not logged.
const strippedCapabilityLogMessage = "client capability was not relayed because the gateway does not carry it"

// filterClientCapabilities keeps allowlisted keys and extension
// identifiers with their value bytes unchanged. stripped names a
// removed top-level key by its name and a removed extension as
// extensions/<identifier>, sorted. When nothing is stripped the input
// bytes are returned unchanged. Input that is not a JSON object, or an
// extensions value that is not an object, degrades to an object at that
// level. The result is never null and never omitted: the spec requires
// clientCapabilities to be present.
func filterClientCapabilities(raw json.RawMessage) (filtered json.RawMessage, stripped []string) {
	obj, ok := jsonObject(raw)
	if !ok {
		return json.RawMessage(`{}`), nil
	}
	kept := make(map[string]json.RawMessage, len(obj))
	changed := false
	for key, value := range obj {
		if key == "extensions" {
			ext, removed, extChanged := filterClientExtensions(value)
			stripped = append(stripped, removed...)
			if extChanged {
				changed = true
			}
			if len(ext) > 0 {
				kept[key] = ext
			}
			continue
		}
		if _, allow := carriedClientCapabilityKeys[key]; allow {
			kept[key] = value
			continue
		}
		stripped = append(stripped, key)
		changed = true
	}
	sort.Strings(stripped)
	if !changed {
		return raw, nil
	}
	if len(kept) == 0 {
		return json.RawMessage(`{}`), stripped
	}
	encoded, err := json.Marshal(kept)
	if err != nil {
		return json.RawMessage(`{}`), stripped
	}
	return encoded, stripped
}

// filterClientExtensions keeps allowlisted extension identifiers.
// A non-object value yields no extensions object and records the
// top-level key. An empty object that strips nothing is returned
// unchanged so the parent can stay byte-identical.
func filterClientExtensions(raw json.RawMessage) (kept json.RawMessage, stripped []string, changed bool) {
	obj, ok := jsonObject(raw)
	if !ok {
		return nil, []string{"extensions"}, true
	}
	out := make(map[string]json.RawMessage, len(obj))
	for key, value := range obj {
		if _, allow := carriedClientExtensions[key]; allow {
			out[key] = value
			continue
		}
		stripped = append(stripped, "extensions/"+key)
		changed = true
	}
	if !changed {
		return raw, nil, false
	}
	if len(out) == 0 {
		return nil, stripped, true
	}
	encoded, err := json.Marshal(out)
	if err != nil {
		return nil, stripped, true
	}
	return encoded, stripped, true
}

// jsonObject decodes raw as a JSON object. Null, arrays, and other
// non-objects report ok false.
func jsonObject(raw json.RawMessage) (map[string]json.RawMessage, bool) {
	if len(raw) == 0 {
		return nil, false
	}
	var obj map[string]json.RawMessage
	if err := json.Unmarshal(raw, &obj); err != nil || obj == nil {
		return nil, false
	}
	return obj, true
}

// boundStripName returns name when it is printable ASCII and at most
// maxStripNameBytes. Anything else is the fixed invalidStripName, so
// logs and status never carry raw client bytes.
func boundStripName(name string) string {
	if len(name) > maxStripNameBytes || !printableASCII(name) {
		return invalidStripName
	}
	return name
}

func printableASCII(name string) bool {
	for i := 0; i < len(name); i++ {
		if name[i] < 0x20 || name[i] > 0x7e {
			return false
		}
	}
	return true
}
