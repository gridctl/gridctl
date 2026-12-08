package mcp

import (
	"bytes"
	"encoding/json"
	"io"
)

// carriedClientCapabilityKeys and carriedClientExtensions are the
// allowlist of upstream client capabilities the gateway can relay end
// to end on a stateless downstream leg. One table for every stateless
// transport (HTTP, stdio, and local process; SSH uses ProcessClient and
// the same stamp). It takes no server configuration. Handshake-era
// servers and OpenAPI adapters never receive the upstream
// declaration.
//
// Tasks is deliberately absent. A static entry would carry it to every
// stateless server, so a caller who sees two Tasks servers could create
// a task on either and then fail to poll it. Tasks is kept only for the
// server a request's carriage grant names (withTasksCarriage). Any other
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
// identifiers with their value bytes unchanged. carryTasks also keeps
// the Tasks extension; the caller sets it only when the request's
// carriage grant names the server being stamped. stripped names a
// removed top-level key by its name and a removed extension as
// extensions/<identifier>, sorted. When nothing is stripped and the
// object has no duplicate keys, the input bytes are returned
// unchanged. A duplicate key is a change: encoding/json keeps the last
// value, so the original bytes would forward an earlier value the
// filter did not keep. Strips are the union of every occurrence, so a
// capability present only in an earlier duplicate is still reported.
// Input that is not a JSON object, or an extensions value that is not
// an object, degrades to an object at that level. The result is never
// null and never omitted: the spec requires clientCapabilities to be
// present.
func filterClientCapabilities(raw json.RawMessage, carryTasks bool) (filtered json.RawMessage, stripped []string) {
	obj, ok := jsonObject(raw)
	if !ok {
		return json.RawMessage(`{}`), nil
	}
	occurrences, duplicate := objectDuplicates(raw, obj)
	kept := make(map[string]json.RawMessage, len(obj))
	changed := duplicate
	for key, value := range obj {
		if key == "extensions" {
			ext, removed, extChanged := filterClientExtensions(value, carryTasks)
			stripped = append(stripped, removed...)
			if extChanged {
				changed = true
			}
			for _, earlier := range earlierOccurrences(occurrences, key) {
				_, removedEarlier, _ := filterClientExtensions(earlier, carryTasks)
				for _, name := range removedEarlier {
					// A non-object earlier value is named "extensions".
					// Skip that when the last value is still relayed, so
					// status does not say the key was withheld.
					if name == "extensions" && len(ext) > 0 {
						continue
					}
					stripped = append(stripped, name)
				}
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
	stripped = uniqueSorted(stripped)
	if len(stripped) > 0 {
		changed = true
	}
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
// top-level key. An object that strips nothing and has no duplicate
// keys is returned unchanged so the parent can stay byte-identical.
// Duplicate keys are re-encoded from the last value.
func filterClientExtensions(raw json.RawMessage, carryTasks bool) (kept json.RawMessage, stripped []string, changed bool) {
	obj, ok := jsonObject(raw)
	if !ok {
		return nil, []string{"extensions"}, true
	}
	_, duplicate := objectDuplicates(raw, obj)
	changed = duplicate
	out := make(map[string]json.RawMessage, len(obj))
	for key, value := range obj {
		if _, allow := carriedClientExtensions[key]; allow || (carryTasks && key == TasksExtensionID) {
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
// non-objects report ok false. Duplicate keys collapse to the last
// value, matching encoding/json.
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

// objectDuplicates reports every value of each key, in encounter
// order, and whether the object has a duplicate key. A walk that
// fails, or that disagrees with the map decode, is reported as a
// duplicate so the caller does not return bytes it did not inspect.
func objectDuplicates(raw json.RawMessage, obj map[string]json.RawMessage) (map[string][]json.RawMessage, bool) {
	occurrences, ok := jsonObjectOccurrences(raw)
	if !ok || len(occurrences) != len(obj) {
		return occurrences, true
	}
	for key, seq := range occurrences {
		if len(seq) != 1 {
			return occurrences, true
		}
		if _, exists := obj[key]; !exists {
			return occurrences, true
		}
	}
	return occurrences, false
}

// jsonObjectOccurrences walks one JSON object without collapsing
// duplicate keys. ok is false when raw is not exactly one object.
// Trailing whitespace is allowed, matching json.Unmarshal.
func jsonObjectOccurrences(raw json.RawMessage) (map[string][]json.RawMessage, bool) {
	dec := json.NewDecoder(bytes.NewReader(raw))
	tok, err := dec.Token()
	if err != nil || tok != json.Delim('{') {
		return nil, false
	}
	values := make(map[string][]json.RawMessage)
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
		values[key] = append(values[key], value)
	}
	end, err := dec.Token()
	if err != nil || end != json.Delim('}') {
		return nil, false
	}
	var extra json.RawMessage
	if err := dec.Decode(&extra); err != io.EOF {
		return nil, false
	}
	return values, true
}

// earlierOccurrences returns every value of key except the last.
// The last value is the one encoding/json keeps.
func earlierOccurrences(occurrences map[string][]json.RawMessage, key string) []json.RawMessage {
	seq := occurrences[key]
	if len(seq) < 2 {
		return nil
	}
	return seq[:len(seq)-1]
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
