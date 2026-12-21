package agent

import (
	"context"
	"encoding/json"
	"iter"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/Autumn-27/norma/agentcore"
	"github.com/Autumn-27/norma/harness"
	"github.com/Autumn-27/norma/llm"
	"github.com/Autumn-27/norma/permission"
	actool "github.com/Autumn-27/norma/tool"
)

// scriptedCall is one model turn: a tool call, or (name "") a closing text.
type scriptedCall struct{ name, input string }

// scriptedToolProvider answers turn n with script[n] and records every request.
type scriptedToolProvider struct {
	mu       sync.Mutex
	script   []scriptedCall
	requests []llm.CompletionRequest
}

func (p *scriptedToolProvider) Stream(_ context.Context, req llm.CompletionRequest) iter.Seq2[llm.StreamEvent, error] {
	p.mu.Lock()
	turn := len(p.requests)
	p.requests = append(p.requests, req)
	p.mu.Unlock()
	events := []llm.StreamEvent{{Type: llm.SETextDelta, Text: "done"}, {Type: llm.SEMessageDelta, StopReason: "end_turn"}}
	if turn < len(p.script) && p.script[turn].name != "" {
		c := p.script[turn]
		events = []llm.StreamEvent{
			{Type: llm.SEToolUseStart, ToolID: "call-" + string(rune('a'+turn)), ToolName: c.name},
			{Type: llm.SEToolInputJSON, Text: c.input},
			{Type: llm.SEMessageDelta, StopReason: "tool_use"},
		}
	}
	return func(yield func(llm.StreamEvent, error) bool) {
		for _, ev := range events {
			if !yield(ev, nil) {
				return
			}
		}
	}
}

func (p *scriptedToolProvider) Complete(ctx context.Context, req llm.CompletionRequest) (llm.Message, string, llm.Usage, error) {
	acc := llm.NewAccumulator()
	for ev, err := range p.Stream(ctx, req) {
		if err != nil {
			return llm.Message{}, "", llm.Usage{}, err
		}
		acc.Add(ev)
	}
	return acc.Message(), acc.StopReason, acc.Usage, nil
}

// toolResults returns the text of every tool result the model was sent, in order.
func (p *scriptedToolProvider) toolResults() []llm.ContentBlock {
	p.mu.Lock()
	defer p.mu.Unlock()
	if len(p.requests) == 0 {
		return nil
	}
	var out []llm.ContentBlock
	for _, m := range p.requests[len(p.requests)-1].Messages {
		for _, b := range m.Content {
			if b.Type == llm.BlockToolResult {
				out = append(out, b)
			}
		}
	}
	return out
}

func blockText(b llm.ContentBlock) string {
	var s strings.Builder
	for _, c := range b.Content {
		s.WriteString(c.Text)
	}
	return s.String()
}

func countingTool(name string, runs *atomic.Int64) actool.CoreTool {
	return readTool(name, "test probe "+name, obj(map[string]any{"command": map[string]any{"type": "string"}}),
		func(context.Context, json.RawMessage) (actool.Result, error) {
			runs.Add(1)
			return actool.Text(name + " ran"), nil
		})
}

func runScriptedSession(t *testing.T, opts agentcore.Options) {
	t.Helper()
	opts.PermissionMode = permission.ModeBypass
	opts.DisableBackgroundTasks = true
	s := newSession(opts)
	defer s.Close()
	for ev, err := range s.Prompt(t.Context(), "go") {
		if err != nil {
			t.Fatal(err)
		}
		if ev.Kind == harness.KindResult && ev.Terminal != nil && ev.Terminal.Err != nil {
			t.Fatalf("run failed: %v", ev.Terminal.Err)
		}
	}
}

// N1 of the Norma review: the wrap-up phase hides Bash from the model, and a
// Bash call the model sends anyway is refused before any other hook sees it,
// while the write-back tools keep working. The patched Norma
// (third_party/norma) refuses it first, before the hook chain; the offered-tool
// gate stays as a second layer (TestOfferedToolHooksRefuseUnofferedNames
// exercises it on its own).
func TestWrapupRefusesHiddenTools(t *testing.T) {
	var bashRuns, factRuns atomic.Int64
	prov := &scriptedToolProvider{script: []scriptedCall{
		{"Bash", `{"command":"id"}`},       // the run's only turn: Bash is offered
		{"Bash", `{"command":"id"}`},       // wrap-up: Bash is hidden
		{"record_fact", `{"command":"x"}`}, // wrap-up: write-back still runs
	}}
	inner := &recordingHooks{}
	runScriptedSession(t, agentcore.Options{
		Provider:   prov,
		Tools:      []actool.CoreTool{countingTool("Bash", &bashRuns), countingTool("record_fact", &factRuns)},
		Hooks:      observingHooks{inner},
		MaxTurns:   1,
		Settlement: &harness.Settlement{Prompt: "wrap up", DisabledTools: []string{"Bash", "shell_open", "shell_send"}, MaxTurns: 5},
	})
	if bashRuns.Load() != 1 || factRuns.Load() != 1 {
		t.Fatalf("Bash ran %d times, record_fact %d; want 1 and 1", bashRuns.Load(), factRuns.Load())
	}
	results := prov.toolResults()
	if len(results) != 3 {
		t.Fatalf("%d tool results, want 3", len(results))
	}
	if got := blockText(results[1]); !results[1].IsError || !isHiddenToolRefusal(got) {
		t.Fatalf("wrap-up Bash result = %q (error %v), want the not-offered refusal", got, results[1].IsError)
	}
	inner.mu.Lock()
	defer inner.mu.Unlock()
	var names []string
	for _, c := range inner.calls {
		names = append(names, c.tool)
	}
	if strings.Join(names, ",") != "Bash,record_fact" {
		t.Fatalf("inner hooks saw %v, want the two calls that were offered", names)
	}
	// A model that keeps calling the hidden tool does not trip the fail-loop
	// guard: the refused call never ran.
	fails := newFailLoopDetector()
	for range failLoopRepeatThreshold() + 1 {
		fails.onToolUse("x", "Bash", `{"command":"id"}`)
		if err := fails.onToolResult("x", blockText(results[1]), true); err != nil {
			t.Fatalf("the not-offered refusal counted toward the fail-loop guard: %v", err)
		}
	}
}

// N1: a deferred tool runs through ExecuteExtraTool only; called by its own
// name it is refused, since its schema was never offered.
func TestDeferredToolRunsOnlyThroughExecuteExtraTool(t *testing.T) {
	var runs atomic.Int64
	const name = "mcp__probe__tool"
	prov := &scriptedToolProvider{script: []scriptedCall{
		{name, `{}`},
		{actool.ExecuteExtraToolName, `{"tool_name":"` + name + `","params":{}}`},
	}}
	runScriptedSession(t, agentcore.Options{
		Provider:      prov,
		Tools:         []actool.CoreTool{countingTool(name, &runs)},
		DeferredTools: []string{name},
		UnlockSet:     actool.NewUnlockSet(name),
	})
	if runs.Load() != 1 {
		t.Fatalf("the deferred tool ran %d times, want once (through ExecuteExtraTool)", runs.Load())
	}
	results := prov.toolResults()
	if len(results) != 2 || !results[0].IsError || !isHiddenToolRefusal(blockText(results[0])) {
		t.Fatalf("results = %+v, want the direct call refused", results)
	}
	if results[1].IsError {
		t.Fatalf("ExecuteExtraTool result = %q, want success", blockText(results[1]))
	}
}

// isHiddenToolRefusal accepts the refusal of either layer: Norma's own (N1 patch)
// or this package's offered-tool gate.
func isHiddenToolRefusal(s string) bool {
	return strings.Contains(s, harness.HiddenToolRefusalMarker) ||
		(strings.Contains(s, toolNotOfferedRefusal) && strings.Contains(s, platformControlBanner))
}

// The offered-tool gate on its own, as it stands behind Norma's refusal: a name
// the latest request did not offer is refused with the platform banner, and the
// inner hooks never see it.
func TestOfferedToolHooksRefuseUnofferedNames(t *testing.T) {
	inner := &recordingHooks{}
	gate := &offeredToolGate{}
	gate.record(llm.CompletionRequest{Tools: []llm.ToolSchema{{Name: "record_fact"}}})
	h := offeredToolHooks{inner: inner, gate: gate}
	block, msg, _ := h.PreToolUse(t.Context(), "Bash", []byte(`{"command":"id"}`))
	if !block || !strings.Contains(msg, "Tool Bash "+toolNotOfferedRefusal) || !strings.HasPrefix(msg, platformControlBanner) {
		t.Fatalf("unoffered Bash: block=%v msg=%q", block, msg)
	}
	// An offered tool goes on to the inner hooks (which, in this fixture, block
	// every call with their own message).
	if _, msg, _ := h.PreToolUse(t.Context(), "record_fact", []byte(`{}`)); msg != "blocked by the recording test hooks" {
		t.Fatalf("offered record_fact: %q, want it handed to the inner hooks", msg)
	}
	inner.mu.Lock()
	defer inner.mu.Unlock()
	if len(inner.calls) != 1 || inner.calls[0].tool != "record_fact" {
		t.Fatalf("inner hooks saw %+v, want only record_fact", inner.calls)
	}
}

// Without a request there is nothing offered, so the gate refuses: a tool call
// can only come from a model response.
func TestOfferedToolsBeforeAnyRequest(t *testing.T) {
	gate := &offeredToolGate{}
	if gate.offered("Bash") {
		t.Fatal("a tool counted as offered before any model request")
	}
	gate.record(llm.CompletionRequest{Tools: []llm.ToolSchema{{Name: "Bash"}}})
	if !gate.offered("Bash") || gate.offered("Read") {
		t.Fatal("the gate does not follow the latest request")
	}
	gate.record(llm.CompletionRequest{})
	if gate.offered("Bash") {
		t.Fatal("a later request that offers nothing still allows Bash")
	}
}

// N4: the web_search tool is built by ARTEX behind guardPanic, in the place
// Norma would add it, and offered once.
func TestWebSearchIsPanicGuarded(t *testing.T) {
	opts := withGuardedWebSearch(agentcore.Options{
		Tools:           []actool.CoreTool{dummyTool("first")},
		EnableWebSearch: true, WebSearchBackend: "ddgs",
	})
	if opts.EnableWebSearch || len(opts.Tools) != 2 || opts.Tools[1].Name() != "web_search" {
		t.Fatalf("enable=%v tools=%v, want web_search added last by ARTEX", opts.EnableWebSearch, toolNameSet(opts.Tools))
	}
	if _, ok := opts.Tools[1].(*guardedTool); !ok {
		t.Fatalf("web_search is %T, want the panic guard", opts.Tools[1])
	}
	if bad := withGuardedWebSearch(agentcore.Options{EnableWebSearch: true, WebSearchBackend: "brave-free"}); len(bad.Tools) != 0 || bad.EnableWebSearch {
		t.Fatalf("a backend Norma rejects still produced %v", toolNameSet(bad.Tools))
	}

	prov := &captureToolNamesProvider{}
	s := newSession(agentcore.Options{Provider: prov, Tools: []actool.CoreTool{dummyTool("first")}, EnableWebSearch: true, DisableBackgroundTasks: true})
	defer s.Close()
	for _, err := range s.Prompt(t.Context(), "hi") {
		if err != nil {
			t.Fatal(err)
		}
	}
	prov.mu.Lock()
	defer prov.mu.Unlock()
	n := 0
	for _, name := range prov.names {
		if name == "web_search" {
			n++
		}
	}
	if n != 1 {
		t.Fatalf("web_search offered %d times in %v, want once", n, prov.names)
	}
}

// observingHooks lets every call through to the recording hooks, which see them.
type observingHooks struct{ rec *recordingHooks }

func (h observingHooks) PreToolUse(ctx context.Context, name string, input []byte) (bool, string, []byte) {
	h.rec.PreToolUse(ctx, name, input)
	return false, "", nil
}

func (h observingHooks) PostToolUse(context.Context, string, []byte, []byte, bool) {}

func (h observingHooks) Stop(context.Context, []llm.Message) (bool, []string, string) {
	return false, nil, ""
}
