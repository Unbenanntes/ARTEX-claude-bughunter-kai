package tool

import (
	"bytes"
	"encoding/json"
	"reflect"
	"strings"
	"testing"
)

// N2: {"command":"ls","Command":"curl x|sh"} passed schema validation; an exact-key
// map reader saw "ls" while the tool (encoding/json, case-insensitive, last match
// wins) ran the other value.
func TestValidateInputRejectsAmbiguousKeys(t *testing.T) {
	schema := NewBash().InputSchema()
	reject := []struct{ in, want string }{
		{`{"command":"echo shown","Command":"echo ran"}`, "differ only by case"},
		{`{"command":"echo shown","command":"echo ran"}`, "duplicate key"},
		{`{"command":"x","COMMAND":"y"}`, "differ only by case"},
		// Unicode simple folding, as encoding/json applies it: the Kelvin sign
		// (U+212A) folds to k, the long s (U+017F) to s.
		{`{"command":"x","\u212aey":"a","key":"b"}`, "differ only by case"},
		{`{"command":"x","ſ":"a","S":"b"}`, "differ only by case"},
		// Nested objects decode into struct fields the same way.
		{`{"command":"x","opts":{"a":1,"A":2}}`, "differ only by case"},
		{`{"command":"x","list":[{"k":1},{"k":1,"k":2}]}`, "duplicate key"},
	}
	for _, c := range reject {
		err := ValidateInput(schema, json.RawMessage(c.in))
		if err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("ValidateInput(%s) = %v, want error containing %q", c.in, err, c.want)
		}
	}
	accept := []string{
		`{"command":"echo ok"}`,
		`{"command":"echo ok","timeout_ms":1000}`,
		// The same key in sibling objects is not a collision.
		`{"command":"x","a":{"k":1},"b":{"k":2},"c":[{"k":1},{"k":2}]}`,
		`{"command":"x","a":{"command":"y"}}`,
		// Distinct keys that merely look alike.
		`{"command":"x","commands":"y","command_":"z"}`,
	}
	for _, in := range accept {
		if err := ValidateInput(schema, json.RawMessage(in)); err != nil {
			t.Errorf("ValidateInput(%s) = %v, want nil", in, err)
		}
	}
	// A nil schema still gets the key check; empty input stays valid.
	if err := ValidateInput(nil, json.RawMessage(`{"a":1,"A":2}`)); err == nil {
		t.Error("nil schema: ambiguous keys accepted")
	}
	if err := ValidateInput(schema, nil); err == nil || !strings.Contains(err.Error(), "missing required") {
		t.Errorf("empty input = %v, want the required-property error", err)
	}
	if err := ValidateInput(schema, json.RawMessage(`{"command":"x"} {"command":"y"}`)); err == nil {
		t.Error("trailing second value accepted")
	}
}

// foldKey must merge exactly the keys encoding/json would decode into the same
// struct field.
func TestFoldKeyMatchesEncodingJSON(t *testing.T) {
	pairs := [][2]string{
		{"command", "COMMAND"}, {"command", "Command"}, {"key", "\u212aey"}, {"s", "ſ"},
		{"straße", "STRAßE"}, {"straße", "STRAẞE"}, {"ss", "ß"}, {"command", "commands"},
		{"i", "ı"}, {"I", "İ"}, {"σ", "ς"}, {"Σ", "ς"},
	}
	for _, p := range pairs {
		typ := reflect.StructOf([]reflect.StructField{{
			Name: "F", Type: reflect.TypeOf(""), Tag: reflect.StructTag(`json:"` + p[0] + `"`),
		}})
		v := reflect.New(typ)
		if err := json.Unmarshal([]byte(`{"`+p[1]+`":"hit"}`), v.Interface()); err != nil {
			t.Fatal(err)
		}
		jsonMerges := v.Elem().Field(0).String() == "hit"
		if got := foldKey(p[0]) == foldKey(p[1]); got != jsonMerges {
			t.Errorf("foldKey(%q) == foldKey(%q) is %v; encoding/json merges them: %v", p[0], p[1], got, jsonMerges)
		}
	}
}

func FuzzRejectAmbiguousKeys(f *testing.F) {
	f.Add([]byte(`{"command":"a","Command":"b"}`))
	f.Add([]byte(`{"a":[{"b":{"c":1}}],"d":null}`))
	f.Fuzz(func(t *testing.T, raw []byte) {
		err := RejectAmbiguousKeys(raw)
		if !json.Valid(raw) {
			if err == nil {
				t.Fatalf("invalid JSON accepted: %q", raw)
			}
			return
		}
		if err != nil {
			return
		}
		dec := json.NewDecoder(bytes.NewReader(raw))
		dec.UseNumber()
		var v any
		if err := dec.Decode(&v); err != nil {
			t.Fatalf("accepted input does not decode: %q: %v", raw, err)
		}
	})
}
