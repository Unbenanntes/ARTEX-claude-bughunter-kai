package harness

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/Autumn-27/norma/hook"
	"github.com/Autumn-27/norma/llm"
	"github.com/Autumn-27/norma/permission"
	"github.com/Autumn-27/norma/tool"
)

func panickingTool(name string) tool.CoreTool {
	return tool.Build(tool.Spec{
		Name:        name,
		Description: "panics",
		Schema:      map[string]any{"type": "object", "properties": map[string]any{}},
		Permissions: func(context.Context, json.RawMessage, permission.Context) permission.Decision {
			return permission.Allowed()
		},
		Run: func(context.Context, json.RawMessage, *tool.ToolContext) (tool.Result, error) {
			var m map[string]int
			m["boom"] = 1 // assignment to entry in nil map, as in the container test
			return tool.Text("unreachable"), nil
		},
	})
}

// N4: a tool runs on its own goroutine, so its panic used to kill the process
// (exit 2). It is now an error result and the loop carries on.
func TestPanickingToolBecomesErrorResult(t *testing.T) {
	var postSaw []bool
	hooks := hook.NewRegistry().On(hook.PostToolUse, func(_ context.Context, ev hook.Event) hook.Result {
		postSaw = append(postSaw, ev.IsError)
		return hook.Result{}
	})
	m := &scriptedModel{turns: [][]llm.StreamEvent{
		toolTurn("p1", "Boom", `{}`),
		textTurn("done"),
	}}
	term := drain(t, QueryInput{
		Messages:       []llm.Message{llm.UserText("go")},
		Tools:          tool.NewRegistry(panickingTool("Boom")),
		PermissionMode: permission.ModeBypass,
		WorkingDir:     t.TempDir(),
		Hooks:          hooks,
	}, QueryDeps{CallModel: m.call})
	if term.Reason != ReasonCompleted {
		t.Fatalf("reason = %v, want completed", term.Reason)
	}
	r := toolResults(term.Messages)["p1"]
	if !r.IsError || !strings.Contains(resultText(r), "panicked") || !strings.Contains(resultText(r), "nil map") {
		t.Fatalf("result = %+v, want a panic error", r)
	}
	if len(postSaw) != 1 || !postSaw[0] {
		t.Fatalf("PostToolUse saw %v, want one error call", postSaw)
	}
}

// panicRunner is a host HookRunner whose hooks panic, chosen per method.
type panicRunner struct{ pre, post, stop bool }

func (p panicRunner) PreToolUse(context.Context, string, []byte) (bool, string, []byte) {
	if p.pre {
		panic("pre")
	}
	return false, "", nil
}
func (p panicRunner) PostToolUse(context.Context, string, []byte, []byte, bool) {
	if p.post {
		panic("post")
	}
}
func (p panicRunner) Stop(context.Context, []llm.Message) (bool, []string, string) {
	if p.stop {
		panic("stop")
	}
	return false, nil, ""
}

// N4: PostToolUse and Stop hooks were not panic-guarded (only PreToolUse hooks in
// hook.Registry were). Both the registry and a host HookRunner are covered now;
// a panicking PreToolUse still fails closed.
func TestPanickingHooksDoNotCrashTheLoop(t *testing.T) {
	var runs int
	countTool := tool.Build(tool.Spec{
		Name:        "Count",
		Description: "counts",
		Schema:      map[string]any{"type": "object", "properties": map[string]any{}},
		Permissions: func(context.Context, json.RawMessage, permission.Context) permission.Decision {
			return permission.Allowed()
		},
		Run: func(context.Context, json.RawMessage, *tool.ToolContext) (tool.Result, error) {
			runs++
			return tool.Text("counted"), nil
		},
	})
	registry := hook.NewRegistry().
		On(hook.PostToolUse, func(context.Context, hook.Event) hook.Result { panic("post hook") }).
		On(hook.Stop, func(context.Context, hook.Event) hook.Result { panic("stop hook") })
	for name, runner := range map[string]HookRunner{
		"registry":         registry,
		"host post+stop":   panicRunner{post: true, stop: true},
		"host pre (block)": panicRunner{pre: true},
	} {
		runs = 0
		m := &scriptedModel{turns: [][]llm.StreamEvent{toolTurn("c1", "Count", `{}`), textTurn("done")}}
		term := drain(t, QueryInput{
			Messages:       []llm.Message{llm.UserText("go")},
			Tools:          tool.NewRegistry(countTool),
			PermissionMode: permission.ModeBypass,
			WorkingDir:     t.TempDir(),
			Hooks:          runner,
		}, QueryDeps{CallModel: m.call})
		if term.Reason != ReasonCompleted {
			t.Fatalf("%s: reason = %v, want completed", name, term.Reason)
		}
		r := toolResults(term.Messages)["c1"]
		if name == "host pre (block)" {
			if runs != 0 || !r.IsError {
				t.Fatalf("%s: tool ran %d times, result %+v; a panicking PreToolUse must block", name, runs, r)
			}
			continue
		}
		if runs != 1 || r.IsError || !strings.Contains(resultText(r), "counted") {
			t.Fatalf("%s: tool ran %d times, result %+v", name, runs, r)
		}
	}
}
