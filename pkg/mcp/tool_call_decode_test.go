package mcp

import (
	"encoding/json"
	"testing"
)

func TestDecodeUpstreamToolCall(t *testing.T) {
	var params ToolCallParams
	if err := decodeUpstreamToolCall([]byte(`{"name":"echo__echo","arguments":{"message":"hello"}}`), &params); err != nil {
		t.Fatal(err)
	}
	if params.Name != "echo__echo" || params.Arguments["message"] != "hello" {
		t.Fatalf("params = %+v", params)
	}
	if params.meta != nil {
		t.Fatalf("meta = %s, want none", params.meta)
	}
}

func TestDecodeUpstreamToolCall_PreservesNumbers(t *testing.T) {
	var params ToolCallParams
	body := `{"name":"t","arguments":{"big":12345678901234567890,"one":1.0,"huge":1e400,"nested":{"n":9007199254740993}}}`
	if err := decodeUpstreamToolCall([]byte(body), &params); err != nil {
		t.Fatal(err)
	}
	for key, want := range map[string]json.Number{"big": "12345678901234567890", "one": "1.0", "huge": "1e400"} {
		if got := params.Arguments[key]; got != want {
			t.Errorf("%s = %#v, want %s", key, got, want)
		}
	}
	nested, _ := params.Arguments["nested"].(map[string]any)
	if nested["n"] != json.Number("9007199254740993") {
		t.Errorf("nested = %#v", nested)
	}
	encoded, err := json.Marshal(params.Arguments)
	if err != nil {
		t.Fatal(err)
	}
	if string(encoded) != `{"big":12345678901234567890,"huge":1e400,"nested":{"n":9007199254740993},"one":1.0}` {
		t.Fatalf("re-encoded = %s", encoded)
	}
}

func TestDecodeUpstreamToolCall_CapturesMeta(t *testing.T) {
	var params ToolCallParams
	body := `{"name":"t","arguments":{},"_meta":{"progressToken":"p","com.example/v":{"n":12345678901234567890}}}`
	if err := decodeUpstreamToolCall([]byte(body), &params); err != nil {
		t.Fatal(err)
	}
	if string(params.meta) != `{"progressToken":"p","com.example/v":{"n":12345678901234567890}}` {
		t.Fatalf("meta = %s", params.meta)
	}
}

func TestDecodeUpstreamToolCall_NonObjectMetaDropped(t *testing.T) {
	for _, meta := range []string{`null`, `"x"`, `7`, `[{"a":1}]`, `true`} {
		var params ToolCallParams
		if err := decodeUpstreamToolCall([]byte(`{"name":"t","_meta":`+meta+`}`), &params); err != nil {
			t.Fatalf("%s: %v", meta, err)
		}
		if params.meta != nil {
			t.Fatalf("%s: meta kept as %s", meta, params.meta)
		}
	}
}

func TestDecodeUpstreamToolCall_Arguments(t *testing.T) {
	for _, body := range []string{`{"name":"t","arguments":null}`, `{"name":"t"}`} {
		var params ToolCallParams
		if err := decodeUpstreamToolCall([]byte(body), &params); err != nil {
			t.Fatalf("%s: %v", body, err)
		}
		if len(params.Arguments) != 0 {
			t.Fatalf("%s: arguments = %v", body, params.Arguments)
		}
	}
	for _, body := range []string{`{"name":"t","arguments":[1]}`, `{"name":"t","arguments":"x"}`, `{"name":"t","arguments":7}`} {
		var params ToolCallParams
		if err := decodeUpstreamToolCall([]byte(body), &params); err == nil {
			t.Fatalf("%s: accepted", body)
		}
	}
}

func TestDecodeUpstreamToolCall_RejectsTrailingInput(t *testing.T) {
	for _, body := range []string{
		`{"name":"t"} {}`,
		`{"name":"t"}x`,
		`{"name":"t"}]`,
		`{"name":"t"} "more"`,
		``,
		`{"name":`,
	} {
		var params ToolCallParams
		if err := decodeUpstreamToolCall([]byte(body), &params); err == nil {
			t.Fatalf("%q: accepted", body)
		}
	}
	var params ToolCallParams
	if err := decodeUpstreamToolCall([]byte(" {\"name\":\"t\"} \n\t "), &params); err != nil {
		t.Fatalf("trailing whitespace refused: %v", err)
	}
}

func TestDecodeUpstreamToolCall_KeepsMRTRFields(t *testing.T) {
	var params ToolCallParams
	body := `{"name":"t","requestState":"s","inputResponses":{"q":{"n":12345678901234567890}}}`
	if err := decodeUpstreamToolCall([]byte(body), &params); err != nil {
		t.Fatal(err)
	}
	if params.RequestState != "s" || string(params.InputResponses) != `{"q":{"n":12345678901234567890}}` {
		t.Fatalf("params = %+v", params)
	}
}

func TestDecodeUpstreamToolCall_CarriesOnlyExactMetaMember(t *testing.T) {
	tests := []struct{ body, want string }{
		{`{"name":"t","_meta":{"v":1},"_META":{"w":2}}`, `{"v":1}`},
		{`{"name":"t","_META":{"w":2},"_meta":{"v":1}}`, `{"v":1}`},
		{`{"name":"t","_Meta":{"w":2}}`, ``},
		{`{"name":"t","_m\u0065ta":{"v":1}}`, `{"v":1}`},
		{`{"name":"t","arguments":{"s":"\u003c"},"_meta":{"v":1}}`, `{"v":1}`},
		{`{"name":"t","_meta":{"v":1},"_meta":{"v":2}}`, `{"v":2}`},
	}
	for _, tt := range tests {
		var params ToolCallParams
		if err := decodeUpstreamToolCall([]byte(tt.body), &params); err != nil {
			t.Fatalf("%s: %v", tt.body, err)
		}
		if string(params.meta) != tt.want {
			t.Errorf("%s: meta = %s, want %s", tt.body, params.meta, tt.want)
		}
	}
}

func TestMayHoldMetaVariant(t *testing.T) {
	for in, want := range map[string]bool{
		`{"_meta":{}}`:             false,
		`{"a":1}`:                  false,
		`{"_meta":{},"_META":{}}`:  true,
		`{"x":"_mEta"}`:            true,
		`{"_m\u0065ta":{}}`:        true,
		`{"_meta":{"s":"\u003c"}}`: true,
	} {
		if got := mayHoldMetaVariant([]byte(in)); got != want {
			t.Errorf("mayHoldMetaVariant(%s) = %v, want %v", in, got, want)
		}
	}
}
