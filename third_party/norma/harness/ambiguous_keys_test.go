package harness

import (
	"context"
	"encoding/json"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/Autumn-27/norma/llm"
	"github.com/Autumn-27/norma/permission"
	"github.com/Autumn-27/norma/tool"
)

// N2: case-variant keys are refused before the tool runs, for schema-checked tools
// and for tools that parse their own (raw) input alike. Hooks still see the input
// first (they run before validation), but nothing executes.
func TestAmbiguousKeysAreRefusedBeforeExecution(t *testing.T) {
	for _, raw := range []bool{false, true} {
		var runs atomic.Int32
		probe := tool.Build(tool.Spec{
			Name:        "Probe",
			Description: "test tool",
			Schema: map[string]any{
				"type":       "object",
				"properties": map[string]any{"command": map[string]any{"type": "string"}},
				"required":   []any{"command"},
			},
			RawInput: raw,
			Permissions: func(context.Context, json.RawMessage, permission.Context) permission.Decision {
				return permission.Allowed()
			},
			Run: func(context.Context, json.RawMessage, *tool.ToolContext) (tool.Result, error) {
				runs.Add(1)
				return tool.Text("ran"), nil
			},
		})
		m := &scriptedModel{turns: [][]llm.StreamEvent{
			toolTurn("a1", "Probe", `{"command":"echo shown","Command":"echo ran"}`),
			toolTurn("a2", "Probe", `{"command":"echo ok"}`),
			textTurn("done"),
		}}
		term := drain(t, QueryInput{
			Messages:       []llm.Message{llm.UserText("go")},
			Tools:          tool.NewRegistry(probe),
			PermissionMode: permission.ModeBypass,
			WorkingDir:     t.TempDir(),
		}, QueryDeps{CallModel: m.call})
		res := toolResults(term.Messages)
		if r := res["a1"]; !r.IsError || !strings.Contains(resultText(r), "differ only by case") {
			t.Fatalf("raw=%v: ambiguous call result %+v, want a refusal", raw, r)
		}
		if got := runs.Load(); got != 1 {
			t.Fatalf("raw=%v: tool ran %d times, want 1 (the unambiguous call)", raw, got)
		}
	}
}
