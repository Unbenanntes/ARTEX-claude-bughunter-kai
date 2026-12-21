package intercept

import (
	"encoding/json"
	"testing"
)

// A key named twice in one object, exactly or in another case, is refused: Go
// tools keep the last value under any case, other decoders may not (N2 of the
// Norma review).
func TestAmbiguousInputKeys(t *testing.T) {
	cases := []struct {
		name, tool, input string
		want              bool
	}{
		{"single keys", "Bash", `{"command":"ls","timeout":5}`, false},
		{"case variant", "Bash", `{"command":"ls","Command":"rm -rf x"}`, true},
		{"exact duplicate", "Bash", `{"command":"ls","command":"rm -rf x"}`, true},
		{"escaped duplicate", "Bash", `{"command":"ls","comm\u0061nd":"rm -rf x"}`, true},
		{"kelvin sign folds to k", "shell_send", `{"keys":["a"],"` + "\u212a" + `eys":["b"]}`, true},
		{"long s folds to s", "shell_send", `{"paste":"y","pa` + "\u017f" + `te":"rm -rf x"}`, true},
		{"nested case variants are kept", "RawHTTP", `{"headers":{"X-A":"1","x-a":"2"}}`, false},
		{"inner call of ExecuteExtraTool", "ExecuteExtraTool", `{"tool_name":"mcp__s__t","params":{"url":"a","URL":"b"}}`, true},
		{"ExecuteExtraTool wrapper keys", "ExecuteExtraTool", `{"tool_name":"mcp__s__t","Tool_Name":"Bash","params":{}}`, true},
		{"clean ExecuteExtraTool", "ExecuteExtraTool", `{"tool_name":"mcp__s__t","params":{"url":"a"}}`, false},
		{"not an object", "Bash", `["command","Command"]`, false},
		{"invalid json", "Bash", `{"command":`, false},
		{"empty", "Bash", ``, false},
	}
	for _, c := range cases {
		keys, got := AmbiguousInputKeys(c.tool, []byte(c.input))
		if got != c.want {
			t.Errorf("%s: ambiguous=%v (%s), want %v", c.name, got, keys, c.want)
		}
		if got && keys == "" {
			t.Errorf("%s: no key names for the message", c.name)
		}
	}
}

// The decoding ScoreRisk and the target gate use agrees with the tool's own
// struct decoding on the case-variant pair the review describes.
func TestDeclaredFieldsMatchToolDecoding(t *testing.T) {
	input := []byte(`{"command":"ls","Command":"rm -rf x"}`)
	var tool struct {
		Command string `json:"command"`
	}
	if err := json.Unmarshal(input, &tool); err != nil {
		t.Fatal(err)
	}
	if got := declaredFields(input).Command; got != tool.Command || got != "rm -rf x" {
		t.Fatalf("declaredFields read %q, the tool runs %q", got, tool.Command)
	}
	if r := ScoreRisk("Bash", input); r.Level != "high" {
		t.Fatalf("ScoreRisk = %+v, want the score of the command that runs (high)", r)
	}
}
