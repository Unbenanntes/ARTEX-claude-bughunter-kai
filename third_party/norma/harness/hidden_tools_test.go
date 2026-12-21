package harness

import (
	"context"
	"encoding/json"
	"iter"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/Autumn-27/norma/llm"
	"github.com/Autumn-27/norma/permission"
	"github.com/Autumn-27/norma/tool"
)

// countingTool is an always-allowed tool that counts its runs.
func countingTool(name string, runs *atomic.Int32) tool.CoreTool {
	return tool.Build(tool.Spec{
		Name:        name,
		Description: "test tool",
		Schema:      map[string]any{"type": "object", "properties": map[string]any{}},
		Permissions: func(context.Context, json.RawMessage, permission.Context) permission.Decision {
			return permission.Allowed()
		},
		Run: func(context.Context, json.RawMessage, *tool.ToolContext) (tool.Result, error) {
			runs.Add(1)
			return tool.Text("RAN " + name), nil
		},
	})
}

func toolResults(msgs []llm.Message) map[string]llm.ContentBlock {
	out := map[string]llm.ContentBlock{}
	for _, m := range msgs {
		for _, c := range m.Content {
			if c.Type == llm.BlockToolResult {
				out[c.ToolUseID] = c
			}
		}
	}
	return out
}

func resultText(c llm.ContentBlock) string {
	var b strings.Builder
	for _, x := range c.Content {
		b.WriteString(x.Text)
	}
	return b.String()
}

// N1: Settlement.DisabledTools hid the tool's schema during wrap-up, but a model
// that named it anyway still had it run (twice, with the default wrap-up budget).
func TestSettlementDisabledToolIsRefusedDuringWrapUp(t *testing.T) {
	var runs atomic.Int32
	var offered [][]string
	calls := 0
	call := func(_ context.Context, req llm.CompletionRequest) iter.Seq2[llm.StreamEvent, error] {
		var names []string
		for _, ts := range req.Tools {
			names = append(names, ts.Name)
		}
		offered = append(offered, names)
		calls++
		evs := toolTurn("c"+string(rune('0'+calls)), "Probe", `{}`)
		return func(yield func(llm.StreamEvent, error) bool) {
			for _, ev := range evs {
				if !yield(ev, nil) {
					return
				}
			}
		}
	}
	in := QueryInput{
		Messages:       []llm.Message{llm.UserText("go")},
		Tools:          tool.NewRegistry(countingTool("Probe", &runs)),
		PermissionMode: permission.ModeBypass,
		WorkingDir:     t.TempDir(),
		MaxTurns:       1,
		Settlement:     &Settlement{Prompt: "WRAP UP NOW", DisabledTools: []string{"Probe"}},
	}
	term := drain(t, in, QueryDeps{CallModel: call})
	if term.Reason != ReasonMaxTurns {
		t.Fatalf("reason = %v, want max turns", term.Reason)
	}
	if calls != 3 {
		t.Fatalf("model calls = %d, want 3 (1 turn + 2 wrap-up turns); offered %v", calls, offered)
	}
	if len(offered[1]) != 0 || len(offered[2]) != 0 {
		t.Fatalf("wrap-up turns were offered %v", offered[1:])
	}
	if got := runs.Load(); got != 1 {
		t.Fatalf("Probe ran %d times, want 1 (only before wrap-up)", got)
	}
	res := toolResults(term.Messages)
	for _, id := range []string{"c2", "c3"} {
		r, ok := res[id]
		if !ok || !r.IsError || !strings.Contains(resultText(r), "disabled for the wrap-up phase") || !strings.Contains(resultText(r), HiddenToolRefusalMarker) {
			t.Fatalf("wrap-up call %s: result %+v, want an error refusing the disabled tool", id, r)
		}
	}
	if r := res["c1"]; r.IsError || !strings.Contains(resultText(r), "RAN Probe") {
		t.Fatalf("main-phase call: %+v, want it to run", r)
	}
}

// N1: a deferred, skill-gated tool must only run through ExecuteExtraTool, which
// checks the unlock set. Called directly by name it used to run while locked.
func TestDeferredToolRunsOnlyThroughExecuteExtraTool(t *testing.T) {
	var lockedRuns, openRuns atomic.Int32
	reg := tool.NewRegistry(countingTool("mcp__vendor__locked", &lockedRuns), countingTool("mcp__vendor__open", &openRuns))
	unlock := tool.NewUnlockSet("mcp__vendor__open")
	reg.Add(tool.NewExecuteExtraTool(reg, unlock))
	m := &scriptedModel{turns: [][]llm.StreamEvent{
		toolTurn("x1", tool.ExecuteExtraToolName, `{"tool_name":"mcp__vendor__locked","params":{}}`),
		toolTurn("x2", "mcp__vendor__locked", `{}`),
		toolTurn("x3", "mcp__vendor__open", `{}`),
		toolTurn("x4", tool.ExecuteExtraToolName, `{"tool_name":"mcp__vendor__open","params":{}}`),
		textTurn("done"),
	}}
	in := QueryInput{
		Messages:       []llm.Message{llm.UserText("go")},
		Tools:          reg,
		DeferredTools:  []string{"mcp__vendor__locked", "mcp__vendor__open"},
		PermissionMode: permission.ModeBypass,
		WorkingDir:     t.TempDir(),
	}
	term := drain(t, in, QueryDeps{CallModel: m.call})
	if got := lockedRuns.Load(); got != 0 {
		t.Fatalf("locked deferred tool ran %d times", got)
	}
	if got := openRuns.Load(); got != 1 {
		t.Fatalf("unlocked deferred tool ran %d times, want 1 (through ExecuteExtraTool only)", got)
	}
	res := toolResults(term.Messages)
	for _, id := range []string{"x2", "x3"} {
		if r := res[id]; !r.IsError || !strings.Contains(resultText(r), "deferred tool") || !strings.Contains(resultText(r), HiddenToolRefusalMarker) {
			t.Fatalf("direct call %s: %+v, want a deferred-tool refusal", id, r)
		}
	}
	if r := res["x1"]; !r.IsError || !strings.Contains(resultText(r), "not unlocked") {
		t.Fatalf("locked call through ExecuteExtraTool: %+v, want the unlock refusal", r)
	}
	if r := res["x4"]; r.IsError || !strings.Contains(resultText(r), "RAN mcp__vendor__open") {
		t.Fatalf("unlocked call through ExecuteExtraTool: %+v, want it to run", r)
	}
}

// N12: tool arguments that are not valid JSON (here cut off mid-stream) used to
// become {} and run the tool on input the model never sent. They are refused.
func TestInvalidToolArgumentsAreRefused(t *testing.T) {
	var runs atomic.Int32
	m := &scriptedModel{turns: [][]llm.StreamEvent{
		toolTurn("t1", "Probe", `{"command":"rm -rf /tmp/x`),
		toolTurn("t2", "Probe", ``),
		textTurn("done"),
	}}
	term := drain(t, QueryInput{
		Messages:       []llm.Message{llm.UserText("go")},
		Tools:          tool.NewRegistry(countingTool("Probe", &runs)),
		PermissionMode: permission.ModeBypass,
		WorkingDir:     t.TempDir(),
	}, QueryDeps{CallModel: m.call})
	res := toolResults(term.Messages)
	if r := res["t1"]; !r.IsError || !strings.Contains(resultText(r), "not valid JSON") {
		t.Fatalf("truncated arguments: %+v, want a refusal", r)
	}
	if got := runs.Load(); got != 1 {
		t.Fatalf("tool ran %d times, want 1 (the call without arguments)", got)
	}
	// The history the next request replays carries valid JSON.
	for _, msg := range term.Messages {
		for _, b := range msg.ToolUses() {
			if !json.Valid(b.Input) {
				t.Fatalf("history holds invalid tool input %q", b.Input)
			}
		}
	}
}
