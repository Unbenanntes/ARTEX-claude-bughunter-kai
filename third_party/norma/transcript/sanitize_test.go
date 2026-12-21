package transcript

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/Autumn-27/norma/llm"
)

// N12: a message whose tool_use Input was not valid JSON failed json.Marshal and
// the writer dropped the whole record (3 records for 4 messages in the
// container test). It is now written with the invalid text preserved.
func TestWriterKeepsMessagesWithInvalidRawJSON(t *testing.T) {
	s := NewStore(t.TempDir())
	w := s.NewWriter("sess", "")
	bad := llm.Message{Role: llm.RoleAssistant, Content: []llm.ContentBlock{
		llm.TextBlock("calling"),
		{Type: llm.BlockToolUse, ID: "call_1", Name: "Bash", Input: json.RawMessage(`{bad`)},
	}}
	msgs := []llm.Message{
		llm.UserText("go"),
		bad,
		{Role: llm.RoleUser, Content: []llm.ContentBlock{llm.ToolResultText("call_1", "result", false)}},
		{Role: llm.RoleAssistant, Content: []llm.ContentBlock{llm.TextBlock("done")}},
	}
	for _, m := range msgs {
		w.RecordMessage(m, llm.Usage{})
	}
	if err := w.Err(); err != nil {
		t.Fatalf("writer error: %v", err)
	}
	recs, err := s.Load(s.MainPath("sess"))
	if err != nil {
		t.Fatal(err)
	}
	if len(recs) != len(msgs) {
		t.Fatalf("%d records for %d messages", len(recs), len(msgs))
	}
	got := recs[1].Message.Content[1]
	if got.Type != llm.BlockToolUse || got.ID != "call_1" || !json.Valid(got.Input) || !strings.Contains(string(got.Input), `{bad`) {
		t.Fatalf("tool_use record = %+v (input %s)", got, got.Input)
	}
	// The caller's message is not modified.
	if string(bad.Content[1].Input) != `{bad` {
		t.Fatalf("caller's message changed: %s", bad.Content[1].Input)
	}
	// The chain is intact: every record points at the previous one.
	for i := 1; i < len(recs); i++ {
		if recs[i].ParentUUID != recs[i-1].UUID {
			t.Fatalf("record %d parent %q, want %q", i, recs[i].ParentUUID, recs[i-1].UUID)
		}
	}
}
