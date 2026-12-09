package pins

import (
	"encoding/json"
	"testing"

	"github.com/gridctl/gridctl/pkg/mcp"
)

// The older schemes ignore every field h3 added; changing that would make h2
// and legacy pins drift on upgrade.
func TestHashToolOlderSchemes_OpaqueFieldsIgnored(t *testing.T) {
	base := mcp.Tool{Name: "t", Description: "d", InputSchema: json.RawMessage(`{}`)}
	readOnly := true
	with := base
	with.Title = "Display"
	with.Icons = json.RawMessage(`[{"src":"icon.png"}]`)
	with.Execution = json.RawMessage(`{"taskSupport":"optional"}`)
	with.Meta = json.RawMessage(`{"ui":{"resourceUri":"ui://app"}}`)
	with.Extra = map[string]json.RawMessage{"future": json.RawMessage(`1`)}
	with.Annotations = &mcp.ToolAnnotations{
		ReadOnlyHint: &readOnly,
		Extra:        map[string]json.RawMessage{"x-custom": json.RawMessage(`"keep"`)},
	}

	for name, fn := range map[string]func(mcp.Tool) (string, error){
		"h2":     hashToolV2,
		"legacy": hashToolLegacy,
	} {
		a, err := fn(base)
		if err != nil {
			t.Fatal(err)
		}
		b, err := fn(with)
		if err != nil {
			t.Fatal(err)
		}
		if a != b {
			t.Errorf("%s hash changed for fields it does not cover: %s vs %s", name, a, b)
		}
	}
}

// h3 ignores icons, unpinned _meta keys, and Tool.Extra.
func TestHashTool_UnpinnedFieldsIgnored(t *testing.T) {
	base := mcp.Tool{
		Name:        "t",
		Description: "d",
		InputSchema: json.RawMessage(`{}`),
		Meta:        json.RawMessage(`{"ui":{"resourceUri":"ui://app"}}`),
	}
	with := base
	with.Icons = json.RawMessage(`[{"src":"icon.png"}]`)
	with.Meta = json.RawMessage(`{"ui":{"resourceUri":"ui://app","prefersBorder":true},"openai/outputTemplate":"ui://other","x":1}`)
	with.Extra = map[string]json.RawMessage{"future": json.RawMessage(`1`)}

	a, err := hashTool(base)
	if err != nil {
		t.Fatal(err)
	}
	b, err := hashTool(with)
	if err != nil {
		t.Fatal(err)
	}
	if a != b {
		t.Fatalf("h3 changed for unpinned fields: %s vs %s", a, b)
	}
}
