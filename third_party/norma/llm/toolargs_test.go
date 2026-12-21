package llm

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestToolUseBlockArguments(t *testing.T) {
	for _, c := range []struct {
		raw, want string
		invalid   bool
	}{
		{"", "{}", false},
		{"  ", "{}", false},
		{`{"command":"id"}`, `{"command":"id"}`, false},
		{` {"a":1} `, `{"a":1}`, false},
		{`{bad`, "{}", true},
		{`{"command":"id"`, "{}", true}, // cut off mid-stream
	} {
		b := ToolUseBlock("id", "Bash", c.raw)
		if string(b.Input) != c.want || b.InvalidInput() != c.invalid {
			t.Errorf("ToolUseBlock(%q) = %s invalid=%v, want %s invalid=%v", c.raw, b.Input, b.InvalidInput(), c.want, c.invalid)
		}
	}
	// The flag never reaches the wire.
	raw, _ := json.Marshal(ToolUseBlock("id", "Bash", "{bad"))
	if string(raw) != `{"type":"tool_use","id":"id","name":"Bash","input":{}}` {
		t.Fatalf("marshalled block: %s", raw)
	}
}

// N12: the non-streaming OpenAI paths stored "arguments":"{bad" verbatim, and a
// strict server then rejected every following request that replayed it.
func TestNonStreamingInvalidToolArgumentsAreReplaced(t *testing.T) {
	for _, format := range []Format{FormatOpenAI, FormatOpenAIResponses} {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			if format == FormatOpenAI {
				fmt.Fprint(w, `{"id":"c1","choices":[{"index":0,"finish_reason":"tool_calls","message":{"role":"assistant","content":"","tool_calls":[{"id":"call_1","type":"function","function":{"name":"Bash","arguments":"{bad"}}]}}],"usage":{"prompt_tokens":1,"completion_tokens":1}}`)
				return
			}
			fmt.Fprint(w, `{"id":"r1","status":"completed","output":[{"type":"function_call","call_id":"call_1","name":"Bash","arguments":"{bad"}],"usage":{"input_tokens":1,"output_tokens":1}}`)
		}))
		p, err := NewProvider(Config{Format: format, BaseURL: srv.URL, APIKey: "k", Model: "m", MaxRetries: -1})
		if err != nil {
			t.Fatal(err)
		}
		msg, _, _, err := p.Complete(context.Background(), CompletionRequest{Messages: []Message{UserText("go")}})
		srv.Close()
		if err != nil {
			t.Fatalf("%s: %v", format, err)
		}
		uses := msg.ToolUses()
		if len(uses) != 1 || string(uses[0].Input) != "{}" || !uses[0].InvalidInput() {
			t.Fatalf("%s: tool uses %+v, want one with input {} marked invalid", format, uses)
		}
	}
}
