//go:build integration

package integration

import (
	"bytes"
	"encoding/json"
	"fmt"
	"sort"
	"strings"
	"testing"
)

type generation string

const (
	genHandshake generation = "handshake"
	genStateless generation = "stateless"
)

type generationPair struct {
	Client generation
	Server generation
}

func (p generationPair) String() string {
	return string(p.Client) + "->" + string(p.Server)
}

// difference is one divergent leaf or one missing key. A key present on
// only one side is not walked into: result versus error stays two
// presence differences.
//
// Segments keeps each object key intact. Path joins keys with ".", which
// is ambiguous for MCP keys that themselves contain dots.
type difference struct {
	Path                          string
	Segments                      []string
	Direct, Gateway               any
	DirectPresent, GatewayPresent bool
}

type caseContext struct {
	Name             string
	Method           string
	Pair             generationPair
	Server           string
	Group            string
	Features         map[string]bool
	Expected         []string
	Rename           map[string]string // original tool name -> exposed alias
	DescOverride     map[string]string // original tool name -> override text
	OutputFormat     string
	RequestedVersion string
	DirectRoot       any
	GatewayRoot      any
}

func (c caseContext) label() string {
	parts := []string{c.Pair.String()}
	if c.Method != "" {
		parts = append(parts, c.Method)
	}
	if c.Name != "" {
		parts = append(parts, c.Name)
	}
	return strings.Join(parts, " ")
}

func (c caseContext) feature(name string) bool {
	return c.Features != nil && c.Features[name]
}

// arrayKeyFunc matches elements of a keyed array. side is "direct" or "gateway".
type arrayKeyFunc func(elem any, side string) (string, bool)

type compareSpec struct {
	Context  caseContext
	Keys     map[string]arrayKeyFunc
	Envelope bool
}

type reporter interface {
	Report(line string)
}

type recordingReporter struct {
	lines []string
}

func (r *recordingReporter) Report(line string) {
	r.lines = append(r.lines, line)
}

func compareJSON(directRaw, gatewayRaw []byte, spec compareSpec, rep reporter) error {
	direct, err := decodeUseNumber(directRaw)
	if err != nil {
		return fmt.Errorf("decode direct: %w", err)
	}
	gateway, err := decodeUseNumber(gatewayRaw)
	if err != nil {
		return fmt.Errorf("decode gateway: %w", err)
	}
	if spec.Envelope {
		direct = stripEnvelope(direct)
		gateway = stripEnvelope(gateway)
	}
	spec.Context.DirectRoot = direct
	spec.Context.GatewayRoot = gateway
	diffs := walkValue("", nil, direct, gateway, true, true, spec.Keys)
	sort.Slice(diffs, func(i, j int) bool { return diffs[i].Path < diffs[j].Path })
	return reportClaims(diffs, spec.Context, rep)
}

func decodeUseNumber(raw []byte) (any, error) {
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	var v any
	if err := dec.Decode(&v); err != nil {
		return nil, err
	}
	return v, nil
}

func stripEnvelope(v any) any {
	obj, ok := v.(map[string]any)
	if !ok {
		return v
	}
	delete(obj, "id")
	delete(obj, "jsonrpc")
	return obj
}

func walkValue(path string, segments []string, direct, gateway any, directOK, gatewayOK bool, keys map[string]arrayKeyFunc) []difference {
	if !directOK || !gatewayOK {
		return []difference{leafDiff(path, segments, direct, gateway, directOK, gatewayOK)}
	}
	if dn, dok := direct.(json.Number); dok {
		gn, gok := gateway.(json.Number)
		if !gok || dn.String() != gn.String() {
			return []difference{leafDiff(path, segments, direct, gateway, true, true)}
		}
		return nil
	}
	if _, gok := gateway.(json.Number); gok {
		return []difference{leafDiff(path, segments, direct, gateway, true, true)}
	}
	dObj, dOK := direct.(map[string]any)
	gObj, gOK := gateway.(map[string]any)
	if dOK || gOK {
		if !dOK || !gOK {
			return []difference{leafDiff(path, segments, direct, gateway, true, true)}
		}
		return walkObject(path, segments, dObj, gObj, keys)
	}
	dArr, dOK := direct.([]any)
	gArr, gOK := gateway.([]any)
	if dOK || gOK {
		if !dOK || !gOK {
			return []difference{leafDiff(path, segments, direct, gateway, true, true)}
		}
		if keyFn := keys[path]; keyFn != nil {
			return walkKeyed(path, segments, dArr, gArr, keyFn, keys)
		}
		return walkIndex(path, segments, dArr, gArr, keys)
	}
	if !scalarsEqual(direct, gateway) {
		return []difference{leafDiff(path, segments, direct, gateway, true, true)}
	}
	return nil
}

func leafDiff(path string, segments []string, direct, gateway any, directOK, gatewayOK bool) difference {
	return difference{
		Path: path, Segments: segments,
		Direct: direct, Gateway: gateway,
		DirectPresent: directOK, GatewayPresent: gatewayOK,
	}
}

// scalarsEqual compares the JSON scalars left after number, object, and
// array handling. A type change (true versus "true", null versus a string)
// is a difference.
func scalarsEqual(direct, gateway any) bool {
	switch d := direct.(type) {
	case string:
		g, ok := gateway.(string)
		return ok && d == g
	case bool:
		g, ok := gateway.(bool)
		return ok && d == g
	case nil:
		return gateway == nil
	default:
		return false
	}
}

func walkObject(path string, segments []string, direct, gateway map[string]any, keys map[string]arrayKeyFunc) []difference {
	names := make([]string, 0, len(direct)+len(gateway))
	seen := map[string]bool{}
	for name := range direct {
		seen[name] = true
		names = append(names, name)
	}
	for name := range gateway {
		if !seen[name] {
			names = append(names, name)
		}
	}
	sort.Strings(names)
	var diffs []difference
	for _, name := range names {
		child := joinPath(path, name)
		dv, dok := direct[name]
		gv, gok := gateway[name]
		diffs = append(diffs, walkValue(child, withSegment(segments, name), dv, gv, dok, gok, keys)...)
	}
	return diffs
}

func walkIndex(path string, segments []string, direct, gateway []any, keys map[string]arrayKeyFunc) []difference {
	n := len(direct)
	if len(gateway) > n {
		n = len(gateway)
	}
	var diffs []difference
	for i := 0; i < n; i++ {
		marker := fmt.Sprintf("[%d]", i)
		child := path + marker
		var dv, gv any
		dok, gok := i < len(direct), i < len(gateway)
		if dok {
			dv = direct[i]
		}
		if gok {
			gv = gateway[i]
		}
		diffs = append(diffs, walkValue(child, withSegment(segments, marker), dv, gv, dok, gok, keys)...)
	}
	return diffs
}

func walkKeyed(path string, segments []string, direct, gateway []any, keyFn arrayKeyFunc, keys map[string]arrayKeyFunc) []difference {
	directKeys := indexByKey(direct, "direct", keyFn)
	gatewayKeys := indexByKey(gateway, "gateway", keyFn)
	names := make([]string, 0, len(directKeys)+len(gatewayKeys))
	seen := map[string]bool{}
	var directOrder, gatewayOrder []string
	for _, item := range directKeys {
		if !seen[item.key] {
			seen[item.key] = true
			names = append(names, item.key)
		}
		directOrder = append(directOrder, item.key)
	}
	seen = map[string]bool{}
	for _, item := range gatewayKeys {
		if _, ok := directKeysLookup(directKeys, item.key); !ok && !seen[item.key] {
			names = append(names, item.key)
		}
		seen[item.key] = true
		gatewayOrder = append(gatewayOrder, item.key)
	}
	sort.Strings(names)
	var diffs []difference
	for _, name := range names {
		child := fmt.Sprintf("%s[%s]", path, name)
		dItem, dok := directKeysLookup(directKeys, name)
		gItem, gok := directKeysLookup(gatewayKeys, name)
		var dv, gv any
		if dok {
			dv = dItem.elem
		}
		if gok {
			gv = gItem.elem
		}
		diffs = append(diffs, walkValue(child, withSegment(segments, "["+name+"]"), dv, gv, dok, gok, keys)...)
	}
	if !stringSliceEqual(directOrder, gatewayOrder) && len(directOrder) > 0 && len(gatewayOrder) > 0 {
		diffs = append(diffs, leafDiff(path+".$order", withSegment(segments, "$order"), directOrder, gatewayOrder, true, true))
	}
	diffs = append(diffs, duplicateKeyDiffs(path, segments, directKeys, gatewayKeys)...)
	return diffs
}

// duplicateKeyDiffs reports a key that occurs more than once on either
// side. The first element is what the keyed walk compares; a later copy
// with the same key would otherwise disappear.
func duplicateKeyDiffs(path string, segments []string, direct, gateway []keyedElem) []difference {
	directCounts := keyCounts(direct)
	gatewayCounts := keyCounts(gateway)
	names := make([]string, 0, len(directCounts)+len(gatewayCounts))
	seen := map[string]bool{}
	for name, n := range directCounts {
		if n > 1 {
			seen[name] = true
			names = append(names, name)
		}
	}
	for name, n := range gatewayCounts {
		if n > 1 && !seen[name] {
			names = append(names, name)
		}
	}
	sort.Strings(names)
	var diffs []difference
	for _, name := range names {
		diffs = append(diffs, leafDiff(
			fmt.Sprintf("%s.$duplicate[%s]", path, name),
			withSegment(withSegment(segments, "$duplicate"), name),
			directCounts[name], gatewayCounts[name],
			directCounts[name] > 0, gatewayCounts[name] > 0,
		))
	}
	return diffs
}

func keyCounts(items []keyedElem) map[string]int {
	counts := map[string]int{}
	for _, item := range items {
		counts[item.key]++
	}
	return counts
}

func withSegment(segments []string, key string) []string {
	out := make([]string, len(segments)+1)
	copy(out, segments)
	out[len(segments)] = key
	return out
}

type keyedElem struct {
	key  string
	elem any
}

func indexByKey(elems []any, side string, keyFn arrayKeyFunc) []keyedElem {
	var out []keyedElem
	for i, elem := range elems {
		key, ok := keyFn(elem, side)
		if !ok || key == "" {
			key = fmt.Sprintf("$unkeyed-%s-%d", side, i)
		}
		out = append(out, keyedElem{key: key, elem: elem})
	}
	return out
}

func directKeysLookup(items []keyedElem, key string) (keyedElem, bool) {
	for _, item := range items {
		if item.key == key {
			return item, true
		}
	}
	return keyedElem{}, false
}

func stringSliceEqual(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

func joinPath(parent, key string) string {
	if parent == "" {
		return key
	}
	return parent + "." + key
}

func reportClaims(diffs []difference, ctx caseContext, rep reporter) error {
	if rep == nil {
		return fmt.Errorf("reporter is nil")
	}
	expected := map[string]bool{}
	for _, id := range ctx.Expected {
		if rowByID(id) == nil {
			return fmt.Errorf("case %s expects unknown row %s", ctx.Name, id)
		}
		expected[id] = true
	}
	claimed := map[string]bool{}
	var lines []string
	for _, diff := range diffs {
		var listed, unlisted []string
		for i := range differentialRows {
			row := &differentialRows[i]
			if !rowApplies(row, ctx.Pair) || row.Claims == nil || !row.Claims(diff, ctx) {
				continue
			}
			if expected[row.ID] {
				listed = append(listed, row.ID)
				claimed[row.ID] = true
			} else {
				unlisted = append(unlisted, row.ID)
			}
		}
		sort.Strings(listed)
		sort.Strings(unlisted)
		if len(listed) == 0 {
			lines = append(lines, fmt.Sprintf("undeclared difference [%s] at %s: direct=%s gateway=%s; add a row or fix the relay",
				ctx.label(), diff.Path, formatValue(diff.DirectPresent, diff.Direct), formatValue(diff.GatewayPresent, diff.Gateway)))
		}
		if len(listed) == 0 && len(unlisted) > 0 {
			lines = append(lines, fmt.Sprintf("row %s claimed a difference in a case that does not list it [%s] at %s: direct=%s gateway=%s",
				strings.Join(unlisted, ","), ctx.label(), diff.Path, formatValue(diff.DirectPresent, diff.Direct), formatValue(diff.GatewayPresent, diff.Gateway)))
		}
	}
	var missing, inapplicable []string
	for _, id := range ctx.Expected {
		row := rowByID(id)
		if row != nil && !rowApplies(row, ctx.Pair) {
			inapplicable = append(inapplicable, id)
			continue
		}
		if !claimed[id] {
			missing = append(missing, id)
		}
	}
	sort.Strings(inapplicable)
	for _, id := range inapplicable {
		lines = append(lines, fmt.Sprintf("row %s is not applicable to %s [%s]", id, ctx.Pair, ctx.label()))
	}
	sort.Strings(missing)
	for _, id := range missing {
		row := rowByID(id)
		owner := ""
		if row != nil && row.Owner != "" {
			owner = " (" + row.Owner + ")"
		}
		lines = append(lines, fmt.Sprintf("row %s%s expected but claimed nothing [%s]; the gap may be closed: remove the expectation",
			id, owner, ctx.label()))
	}
	sort.SliceStable(lines, func(i, j int) bool {
		return findingPath(lines[i]) < findingPath(lines[j])
	})
	for _, line := range lines {
		rep.Report(line)
	}
	return nil
}

func findingPath(line string) string {
	if i := strings.Index(line, " at "); i >= 0 {
		rest := line[i+4:]
		if j := strings.Index(rest, ":"); j >= 0 {
			return rest[:j]
		}
	}
	return line
}

func formatValue(present bool, v any) string {
	if !present {
		return "absent"
	}
	switch n := v.(type) {
	case json.Number:
		return n.String()
	case string:
		return n
	}
	b, err := json.Marshal(v)
	if err != nil {
		return fmt.Sprint(v)
	}
	return string(b)
}

func rowByID(id string) *diffRow {
	for i := range differentialRows {
		if differentialRows[i].ID == id {
			return &differentialRows[i]
		}
	}
	return nil
}

func nameKey(server string, aliasToOriginal map[string]string) arrayKeyFunc {
	prefix := server + "__"
	return func(elem any, side string) (string, bool) {
		name, ok := objectString(elem, "name")
		if !ok || name == "" {
			return "", false
		}
		if side == "gateway" {
			if original, ok := aliasToOriginal[name]; ok {
				return original, true
			}
			if strings.HasPrefix(name, prefix) {
				return strings.TrimPrefix(name, prefix), true
			}
		}
		return name, true
	}
}

func uriKey() arrayKeyFunc {
	return func(elem any, side string) (string, bool) {
		return objectString(elem, "uri")
	}
}

func defaultArrayKeys(server string, aliasToOriginal map[string]string) map[string]arrayKeyFunc {
	return map[string]arrayKeyFunc{
		"result.tools":     nameKey(server, aliasToOriginal),
		"result.prompts":   nameKey(server, aliasToOriginal),
		"result.resources": uriKey(),
	}
}

func objectString(v any, key string) (string, bool) {
	obj, ok := v.(map[string]any)
	if !ok {
		return "", false
	}
	s, ok := obj[key].(string)
	return s, ok
}

func objectField(v any, key string) any {
	obj, ok := v.(map[string]any)
	if !ok {
		return nil
	}
	return obj[key]
}

func objectBool(v any, key string) bool {
	b, _ := objectField(v, key).(bool)
	return b
}

func numberText(v any) string {
	switch n := v.(type) {
	case json.Number:
		return n.String()
	case string:
		return n
	default:
		return ""
	}
}

func rowApplies(row *diffRow, pair generationPair) bool {
	if row == nil {
		return false
	}
	for _, allowed := range row.Pairs {
		if allowed == pair {
			return true
		}
	}
	return false
}

func segmentIndex(segments []string, key string) int {
	for i, seg := range segments {
		if seg == key {
			return i
		}
	}
	return -1
}

func elementKey(path string) string {
	i := strings.LastIndex(path, "[")
	j := strings.LastIndex(path, "]")
	if i < 0 || j <= i {
		return ""
	}
	return path[i+1 : j]
}

func contentText(v any) string {
	switch elem := v.(type) {
	case map[string]any:
		s, _ := elem["text"].(string)
		return s
	case []any:
		if len(elem) == 0 {
			return ""
		}
		return contentText(elem[0])
	default:
		return ""
	}
}

// TestDifferentialComparator_Negative exercises the claim engine without a
// subprocess or a network call. Failures are recorded, not fatal, so the
// test can assert on them.
func TestDifferentialComparator_Negative(t *testing.T) {
	if testing.Short() {
		t.Skip("integration test")
	}
	server := "fixture"
	base := caseContext{Name: "negative", Method: "tools/call", Pair: generationPair{genStateless, genStateless}, Server: server}

	t.Run("undeclared difference", func(t *testing.T) {
		rep := &recordingReporter{}
		spec := compareSpec{Context: base, Envelope: true}
		if err := compareJSON([]byte(`{"jsonrpc":"2.0","id":1,"result":{"extra":1}}`), []byte(`{"jsonrpc":"2.0","id":2,"result":{"extra":2}}`), spec, rep); err != nil {
			t.Fatal(err)
		}
		if !hasPrefix(rep.lines, "undeclared difference") {
			t.Fatalf("lines = %v", rep.lines)
		}
	})

	t.Run("declared difference passes", func(t *testing.T) {
		ctx := base
		ctx.Method = "tools/list"
		ctx.Expected = []string{"R01"}
		direct := `{"jsonrpc":"2.0","id":1,"result":{"tools":[{"name":"echo","description":"Echoes"}]}}`
		gateway := `{"jsonrpc":"2.0","id":9,"result":{"tools":[{"name":"fixture__echo","description":"MCP server: fixture. Call using the exact tool name \"fixture__echo\". Echoes","title":"fixture__echo"}]}}`
		rep := &recordingReporter{}
		spec := compareSpec{Context: ctx, Keys: defaultArrayKeys(server, nil), Envelope: true}
		if err := compareJSON([]byte(direct), []byte(gateway), spec, rep); err != nil {
			t.Fatal(err)
		}
		if len(rep.lines) != 0 {
			t.Fatalf("expected a clean claim, got %v", rep.lines)
		}
	})

	for name, gateway := range map[string]string{
		"missing result": `{}`,
		"string flag":    `{"result":{"isError":"true","content":[{"type":"text","text":"Error calling tool: conflict"}]}}`,
		"false flag":     `{"result":{"isError":false}}`,
	} {
		t.Run("G05 rejects "+name, func(t *testing.T) {
			ctx := base
			ctx.Expected = []string{"G05"}
			direct := `{"error":{"code":4101,"message":"conflict","data":{"revision":2}}}`
			rep := &recordingReporter{}
			if err := compareJSON([]byte(direct), []byte(gateway), compareSpec{Context: ctx, Envelope: true}, rep); err != nil {
				t.Fatal(err)
			}
			if !hasPrefix(rep.lines, "undeclared difference") {
				t.Fatalf("lines = %v", rep.lines)
			}
		})
	}

	t.Run("expected row claims nothing", func(t *testing.T) {
		ctx := base
		ctx.Expected = []string{"R01"}
		rep := &recordingReporter{}
		spec := compareSpec{Context: ctx, Envelope: true}
		if err := compareJSON([]byte(`{"jsonrpc":"2.0","id":1,"result":{"ok":true}}`), []byte(`{"jsonrpc":"2.0","id":2,"result":{"ok":true}}`), spec, rep); err != nil {
			t.Fatal(err)
		}
		if !hasPrefix(rep.lines, "row R01") || !linesContain(rep.lines, "claimed nothing") {
			t.Fatalf("lines = %v", rep.lines)
		}
	})

	t.Run("unlisted row cannot claim", func(t *testing.T) {
		ctx := base
		ctx.Method = "tools/list"
		direct := `{"jsonrpc":"2.0","id":1,"result":{"tools":[{"name":"echo","description":"Echoes"}]}}`
		gateway := `{"jsonrpc":"2.0","id":2,"result":{"tools":[{"name":"fixture__echo","description":"MCP server: fixture. Call using the exact tool name \"fixture__echo\". Echoes"}]}}`
		rep := &recordingReporter{}
		spec := compareSpec{Context: ctx, Keys: defaultArrayKeys(server, nil), Envelope: true}
		if err := compareJSON([]byte(direct), []byte(gateway), spec, rep); err != nil {
			t.Fatal(err)
		}
		if !linesContain(rep.lines, "row R01 claimed a difference in a case that does not list it") {
			t.Fatalf("lines = %v", rep.lines)
		}
	})

	t.Run("result versus error", func(t *testing.T) {
		direct := `{"jsonrpc":"2.0","id":1,"result":{"isError":true,"content":[{"type":"text","text":"Unknown tool: x"}]}}`
		gateway := `{"jsonrpc":"2.0","id":7,"error":{"code":-32602,"message":"Unknown tool: x"}}`
		diffs := differencesOf(t, []byte(direct), []byte(gateway), true, nil)
		paths := map[string]difference{}
		for _, d := range diffs {
			paths[d.Path] = d
		}
		result, ok := paths["result"]
		if !ok || !result.DirectPresent || result.GatewayPresent {
			t.Fatalf("result presence = %+v in %v", result, diffPaths(diffs))
		}
		errDiff, ok := paths["error"]
		if !ok || errDiff.DirectPresent || !errDiff.GatewayPresent {
			t.Fatalf("error presence = %+v in %v", errDiff, diffPaths(diffs))
		}
		if len(diffs) != 2 {
			t.Fatalf("want two presence differences, got %v", diffPaths(diffs))
		}
	})

	t.Run("rename map yields leaves", func(t *testing.T) {
		keys := defaultArrayKeys(server, map[string]string{"shout": "echo"})
		direct := `{"result":{"tools":[{"name":"echo","description":"Echoes"}]}}`
		gateway := `{"result":{"tools":[{"name":"shout","description":"rewritten"}]}}`
		diffs := differencesOf(t, []byte(direct), []byte(gateway), false, keys)
		for _, d := range diffs {
			if !d.DirectPresent || !d.GatewayPresent {
				t.Fatalf("rename produced a presence difference at %s (%s / %s)", d.Path, formatValue(d.DirectPresent, d.Direct), formatValue(d.GatewayPresent, d.Gateway))
			}
			if !strings.Contains(d.Path, "[echo].") {
				t.Fatalf("path %s is not a leaf under the matched element", d.Path)
			}
		}
		if len(diffs) != 2 {
			t.Fatalf("want name and description leaves, got %v", diffPaths(diffs))
		}
	})

	t.Run("number reencoding", func(t *testing.T) {
		diffs := differencesOf(t, []byte(`{"n":9007199254740993,"f":1.0,"z":1}`), []byte(`{"z":1,"f":1,"n":9007199254740992}`), false, nil)
		got := map[string]bool{}
		for _, d := range diffs {
			got[d.Path] = true
			dn, _ := d.Direct.(json.Number)
			gn, _ := d.Gateway.(json.Number)
			if dn.String() == gn.String() {
				t.Fatalf("path %s compared equal number text %s", d.Path, dn)
			}
		}
		if !got["n"] || !got["f"] || got["z"] {
			t.Fatalf("paths = %v", diffPaths(diffs))
		}
	})

	t.Run("key order is not a difference", func(t *testing.T) {
		diffs := differencesOf(t, []byte(`{"a":1,"b":2}`), []byte(`{"b":2,"a":1}`), false, nil)
		if len(diffs) != 0 {
			t.Fatalf("key order produced %v", diffPaths(diffs))
		}
	})

	t.Run("near miss R01", func(t *testing.T) {
		ctx := base
		ctx.Method = "tools/list"
		ctx.Expected = []string{"R01"}
		direct := `{"result":{"tools":[{"name":"echo","description":"Echoes"}]}}`
		gateway := `{"result":{"tools":[{"name":"fixture_echo","description":"MCP server: other. Call using the exact tool name \"fixture__echo\". Echoes"}]}}`
		rep := &recordingReporter{}
		if err := compareJSON([]byte(direct), []byte(gateway), compareSpec{Context: ctx, Keys: defaultArrayKeys(server, nil)}, rep); err != nil {
			t.Fatal(err)
		}
		if !hasPrefix(rep.lines, "undeclared difference") {
			t.Fatalf("near-miss was claimed: %v", rep.lines)
		}
	})

	t.Run("near miss R04", func(t *testing.T) {
		ctx := base
		ctx.Pair = generationPair{genStateless, genHandshake}
		ctx.Method = "tools/call"
		ctx.Expected = []string{"R04"}
		rep := &recordingReporter{}
		direct := `{"result":{"resultType":"partial"}}`
		gateway := `{"result":{"resultType":"complete"}}`
		if err := compareJSON([]byte(direct), []byte(gateway), compareSpec{Context: ctx}, rep); err != nil {
			t.Fatal(err)
		}
		if !hasPrefix(rep.lines, "undeclared difference") {
			t.Fatalf("near-miss was claimed: %v", rep.lines)
		}
	})

	t.Run("near miss R10", func(t *testing.T) {
		ctx := base
		ctx.Expected = []string{"R10"}
		rep := &recordingReporter{}
		direct := `{"result":{"content":[{"type":"text","text":"abcdefghij"}]}}`
		gateway := `{"result":{"content":[{"type":"text","text":"abc [truncated]"}]}}`
		if err := compareJSON([]byte(direct), []byte(gateway), compareSpec{Context: ctx}, rep); err != nil {
			t.Fatal(err)
		}
		if !hasPrefix(rep.lines, "undeclared difference") {
			t.Fatalf("near-miss was claimed: %v", rep.lines)
		}
	})

	t.Run("truncation shape passes", func(t *testing.T) {
		ctx := base
		ctx.Expected = []string{"R10"}
		text := strings.Repeat("a", 70000)
		truncated, ok := truncateForTest(text)
		if !ok {
			t.Fatal("fixture text was not truncated")
		}
		direct := `{"result":{"content":[{"type":"text","text":"` + text + `"}]}}`
		gateway := `{"result":{"content":[{"type":"text","text":` + jsonString(truncated) + `}]}}`
		rep := &recordingReporter{}
		if err := compareJSON([]byte(direct), []byte(gateway), compareSpec{Context: ctx}, rep); err != nil {
			t.Fatal(err)
		}
		if len(rep.lines) != 0 {
			t.Fatalf("truncation was not claimed: %v", rep.lines)
		}
	})

	t.Run("scalar type mismatch", func(t *testing.T) {
		diffs := differencesOf(t, []byte(`{"a":true,"b":null,"c":false}`), []byte(`{"a":"true","b":"<nil>","c":"false"}`), false, nil)
		got := map[string]bool{}
		for _, d := range diffs {
			got[d.Path] = true
		}
		if !got["a"] || !got["b"] || !got["c"] {
			t.Fatalf("paths = %v", diffPaths(diffs))
		}
	})

	t.Run("duplicate keyed element", func(t *testing.T) {
		keys := defaultArrayKeys(server, nil)
		direct := `{"result":{"tools":[{"name":"a","x":1},{"name":"a","x":2}]}}`
		gateway := `{"result":{"tools":[{"name":"a","x":1},{"name":"a","x":3}]}}`
		diffs := differencesOf(t, []byte(direct), []byte(gateway), false, keys)
		if !pathsContain(diffs, ".$duplicate[") {
			t.Fatalf("duplicate key was ignored: %v", diffPaths(diffs))
		}
	})

	t.Run("near miss R14 protocol version", func(t *testing.T) {
		// A stateless server must receive the gateway's protocol version,
		// so a dropped one is a relay fault, not the strip.
		ctx := base
		ctx.Expected = []string{"R14"}
		rep := compareRaw(t, ctx, []byte(`{"_meta":{"io.modelcontextprotocol/protocolVersion":"2026-07-28","v":1}}`), []byte(`{"_meta":{"v":1}}`))
		if !hasPrefix(rep.lines, "undeclared difference") || !linesContain(rep.lines, "row R14") {
			t.Fatalf("protocol version drop on a stateless server was claimed by R14: %v", rep.lines)
		}
	})

	t.Run("near miss R14 capability", func(t *testing.T) {
		ctx := base
		ctx.Expected = []string{"R14"}
		direct := `{"_meta":{"io.modelcontextprotocol/clientCapabilities":{"experimental":{"diff":true},"extensions":{"io.modelcontextprotocol/ui":{}}}}}`
		gateway := `{"_meta":{"io.modelcontextprotocol/clientCapabilities":{"extensions":{}}}}`
		rep := compareRaw(t, ctx, []byte(direct), []byte(gateway))
		if !hasPrefix(rep.lines, "undeclared difference") || !linesContain(rep.lines, "row R14") {
			t.Fatalf("capability drop was claimed by R14: %v", rep.lines)
		}
	})

	legacy := base
	legacy.Pair = generationPair{genStateless, genHandshake}

	t.Run("R14 claims owned keys stripped for a handshake server", func(t *testing.T) {
		ctx := legacy
		ctx.Expected = []string{"R14"}
		direct := `{"_meta":{"io.modelcontextprotocol/protocolVersion":"2026-07-28","io.modelcontextprotocol/clientInfo":{"name":"c"},` +
			`"io.modelcontextprotocol/clientCapabilities":{},"traceparent":"t","tracestate":"s","baggage":"b","IO.ModelContextProtocol/ProtocolVersion":"x","v":1}}`
		rep := compareRaw(t, ctx, []byte(direct), []byte(`{"_meta":{"v":1}}`))
		if len(rep.lines) != 0 {
			t.Fatalf("owned key strip was not claimed: %v", rep.lines)
		}
	})

	t.Run("R14 claims trace keys stripped for a stateless server", func(t *testing.T) {
		ctx := base
		ctx.Expected = []string{"R14"}
		rep := compareRaw(t, ctx, []byte(`{"_meta":{"traceparent":"t","tracestate":"s","baggage":"b","v":1}}`), []byte(`{"_meta":{"v":1}}`))
		if len(rep.lines) != 0 {
			t.Fatalf("trace key strip was not claimed: %v", rep.lines)
		}
	})

	t.Run("R14 claims a whole meta of owned keys", func(t *testing.T) {
		ctx := legacy
		ctx.Expected = []string{"R14"}
		rep := compareRaw(t, ctx, []byte(`{"_meta":{"io.modelcontextprotocol/protocolVersion":"2026-07-28","baggage":"b"}}`), []byte(`{}`))
		if len(rep.lines) != 0 {
			t.Fatalf("whole _meta of owned keys was not claimed: %v", rep.lines)
		}
	})

	t.Run("near miss R14 vendor key", func(t *testing.T) {
		ctx := legacy
		ctx.Expected = []string{"R14"}
		rep := compareRaw(t, ctx, []byte(`{"_meta":{"com.example/trace":"abc","v":1}}`), []byte(`{"_meta":{"v":1}}`))
		if !hasPrefix(rep.lines, "undeclared difference") || !linesContain(rep.lines, "row R14") {
			t.Fatalf("dropped vendor key was claimed by R14: %v", rep.lines)
		}
	})

	t.Run("R14 claims withheld progress tokens", func(t *testing.T) {
		ctx := base
		ctx.Expected = []string{"R14"}
		for _, pair := range allPairs {
			ctx.Pair = pair
			rep := compareRaw(t, ctx, []byte(`{"_meta":{"progressToken":"tok-1","v":1}}`), []byte(`{"_meta":{"v":1}}`))
			if len(rep.lines) != 0 {
				t.Fatalf("%v: progress strip was not claimed: %v", pair, rep.lines)
			}
			rep = compareRaw(t, ctx, []byte(`{"_meta":{"progres\u017fTo\u212aen":7,"baggage":"b"}}`), []byte(`{}`))
			if len(rep.lines) != 0 {
				t.Fatalf("%v: emptied _meta was not claimed: %v", pair, rep.lines)
			}
		}
	})

	t.Run("near miss R14 progress look-alike", func(t *testing.T) {
		ctx := legacy
		ctx.Expected = []string{"R14"}
		rep := compareRaw(t, ctx, []byte(`{"_meta":{"progressTokens":"tok-1","v":1}}`), []byte(`{"_meta":{"v":1}}`))
		if !hasPrefix(rep.lines, "undeclared difference") || !linesContain(rep.lines, "row R14") {
			t.Fatalf("dropped progressTokens was claimed by R14: %v", rep.lines)
		}
	})

	t.Run("near miss R14 whole meta with a vendor key", func(t *testing.T) {
		ctx := legacy
		ctx.Expected = []string{"R14"}
		direct := `{"_meta":{"io.modelcontextprotocol/protocolVersion":"2026-07-28","com.example/trace":"abc"}}`
		rep := compareRaw(t, ctx, []byte(direct), []byte(`{}`))
		if !hasPrefix(rep.lines, "undeclared difference") || !linesContain(rep.lines, "row R14") {
			t.Fatalf("whole _meta with a vendor key was claimed by R14: %v", rep.lines)
		}
	})

	t.Run("near miss R09 ui", func(t *testing.T) {
		ctx := base
		ctx.Expected = []string{"R09"}
		direct := `{"_meta":{"io.modelcontextprotocol/clientCapabilities":{"extensions":{"io.modelcontextprotocol/ui":{}}}}}`
		gateway := `{"_meta":{"io.modelcontextprotocol/clientCapabilities":{}}}`
		rep := compareRaw(t, ctx, []byte(direct), []byte(gateway))
		if !hasPrefix(rep.lines, "undeclared difference") || !linesContain(rep.lines, "row R09") {
			t.Fatalf("ui extension was claimed by R09: %v", rep.lines)
		}
	})

	t.Run("R09 claims a Tasks strip", func(t *testing.T) {
		ctx := base
		ctx.Expected = []string{"R09"}
		for _, gateway := range []string{
			`{"_meta":{"io.modelcontextprotocol/clientCapabilities":{"extensions":{"io.modelcontextprotocol/ui":{}}}}}`,
			`{"_meta":{"io.modelcontextprotocol/clientCapabilities":{}}}`,
		} {
			direct := `{"_meta":{"io.modelcontextprotocol/clientCapabilities":{"extensions":{"io.modelcontextprotocol/ui":{},"io.modelcontextprotocol/tasks":{}}}}}`
			if gateway == `{"_meta":{"io.modelcontextprotocol/clientCapabilities":{}}}` {
				direct = `{"_meta":{"io.modelcontextprotocol/clientCapabilities":{"extensions":{"io.modelcontextprotocol/tasks":{}}}}}`
			}
			rep := compareRaw(t, ctx, []byte(direct), []byte(gateway))
			if len(rep.lines) != 0 {
				t.Fatalf("Tasks strip was not claimed by R09: %v", rep.lines)
			}
		}
	})

	t.Run("near miss R09 Tasks for the caller's task server", func(t *testing.T) {
		ctx := base
		ctx.Expected = []string{"R09"}
		ctx.Features = map[string]bool{"tasks": true}
		direct := `{"_meta":{"io.modelcontextprotocol/clientCapabilities":{"extensions":{"io.modelcontextprotocol/tasks":{}}}}}`
		gateway := `{"_meta":{"io.modelcontextprotocol/clientCapabilities":{}}}`
		rep := compareRaw(t, ctx, []byte(direct), []byte(gateway))
		if !hasPrefix(rep.lines, "undeclared difference") || !linesContain(rep.lines, "row R09") {
			t.Fatalf("a Tasks strip on the caller's task server was claimed by R09: %v", rep.lines)
		}
	})

	t.Run("R13 claims a task result on a handshake client", func(t *testing.T) {
		ctx := base
		ctx.Pair = generationPair{genHandshake, genStateless}
		ctx.Method = "tools/call"
		ctx.Expected = []string{"R13"}
		direct := `{"result":{"resultType":"task","taskId":"t1","status":"working"}}`
		gateway := `{"result":{"content":[{"type":"text","text":` + jsonString(handshakeReplacementText("task")) + `}],"isError":true}}`
		rep := compareRaw(t, ctx, []byte(direct), []byte(gateway))
		if len(rep.lines) != 0 {
			t.Fatalf("task replacement was not claimed by R13: %v", rep.lines)
		}
	})

	t.Run("near miss R13 complete result", func(t *testing.T) {
		ctx := base
		ctx.Pair = generationPair{genHandshake, genStateless}
		ctx.Method = "tools/call"
		ctx.Expected = []string{"R13"}
		direct := `{"result":{"resultType":"complete","content":[{"type":"text","text":"ok"}]}}`
		gateway := `{"result":{"content":[{"type":"text","text":` + jsonString(handshakeReplacementText("task")) + `}],"isError":true}}`
		rep := compareRaw(t, ctx, []byte(direct), []byte(gateway))
		if !hasPrefix(rep.lines, "undeclared difference") {
			t.Fatalf("a replaced complete result was claimed by R13: %v", rep.lines)
		}
	})

	t.Run("row outside its pairs", func(t *testing.T) {
		ctx := base
		ctx.Pair = generationPair{genHandshake, genHandshake}
		ctx.Expected = []string{"R02"}
		direct := `{"result":{"requestState":"origin"}}`
		gateway := `{"result":{"requestState":"gridctl-mrtr-v1:abc"}}`
		rep := compareRaw(t, ctx, []byte(direct), []byte(gateway))
		if !linesContain(rep.lines, "row R02 is not applicable") {
			t.Fatalf("lines = %v", rep.lines)
		}
	})
}

func compareRaw(t *testing.T, ctx caseContext, direct, gateway []byte) *recordingReporter {
	t.Helper()
	rep := &recordingReporter{}
	if err := compareJSON(direct, gateway, compareSpec{Context: ctx}, rep); err != nil {
		t.Fatal(err)
	}
	return rep
}

func pathsContain(diffs []difference, fragment string) bool {
	for _, d := range diffs {
		if strings.Contains(d.Path, fragment) {
			return true
		}
	}
	return false
}

func differencesOf(t *testing.T, direct, gateway []byte, envelope bool, keys map[string]arrayKeyFunc) []difference {
	t.Helper()
	dv, err := decodeUseNumber(direct)
	if err != nil {
		t.Fatal(err)
	}
	gv, err := decodeUseNumber(gateway)
	if err != nil {
		t.Fatal(err)
	}
	if envelope {
		dv = stripEnvelope(dv)
		gv = stripEnvelope(gv)
	}
	return walkValue("", nil, dv, gv, true, true, keys)
}

func diffPaths(diffs []difference) []string {
	var paths []string
	for _, d := range diffs {
		paths = append(paths, d.Path)
	}
	return paths
}

func hasPrefix(lines []string, prefix string) bool {
	for _, line := range lines {
		if strings.HasPrefix(line, prefix) {
			return true
		}
	}
	return false
}

func linesContain(lines []string, fragment string) bool {
	for _, line := range lines {
		if strings.Contains(line, fragment) {
			return true
		}
	}
	return false
}

func jsonString(s string) string {
	b, _ := json.Marshal(s)
	return string(b)
}
