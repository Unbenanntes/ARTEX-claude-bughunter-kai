package agent

import (
	"context"
	"iter"
	"sync"

	"github.com/Autumn-27/norma/harness"
	"github.com/Autumn-27/norma/llm"
)

// toolNotOfferedRefusal ends the refusal of a call to a tool the model was not
// offered. The fail-loop guard recognises it: a refused call never ran.
const toolNotOfferedRefusal = "was not offered to the model on this turn, so the call was not executed. During the wrap-up phase the shell tools are hidden; write back what you found with the tools you were given. A deferred tool runs only through ExecuteExtraTool."

// offeredToolGate remembers which tools the latest model request of one session
// offered. Norma hides a tool by leaving its schema out of the request (the
// wrap-up phase's Settlement.DisabledTools, and every deferred tool), but runs
// any registered tool a response names. The gate closes that gap: a call to a
// tool the request did not offer is refused in the hook, before any other hook
// sees it. Only the session's own loop requests are tracked (QueryDeps); the
// compaction summarizer calls the provider directly and offers no tools.
type offeredToolGate struct {
	mu      sync.Mutex
	names   map[string]bool
	tracked bool // a model request has been seen
}

func (o *offeredToolGate) record(req llm.CompletionRequest) {
	names := make(map[string]bool, len(req.Tools))
	for _, t := range req.Tools {
		names[t.Name] = true
	}
	o.mu.Lock()
	o.names, o.tracked = names, true
	o.mu.Unlock()
}

// offered reports whether the latest request offered name. Before any request
// nothing is offered: a tool call can only come from a model response.
func (o *offeredToolGate) offered(name string) bool {
	o.mu.Lock()
	defer o.mu.Unlock()
	return o.tracked && o.names[name]
}

// track wraps the loop's model calls so each request is recorded before it is
// sent. A nil call falls back to the provider, as Norma's own defaults do.
func (o *offeredToolGate) track(deps harness.QueryDeps, prov llm.Provider) harness.QueryDeps {
	stream, complete := deps.CallModel, deps.CallModelSync
	if stream == nil && prov != nil {
		stream = prov.Stream
	}
	if complete == nil && prov != nil {
		complete = prov.Complete
	}
	if stream != nil {
		deps.CallModel = func(ctx context.Context, req llm.CompletionRequest) iter.Seq2[llm.StreamEvent, error] {
			o.record(req)
			return stream(ctx, req)
		}
	}
	if complete != nil {
		deps.CallModelSync = func(ctx context.Context, req llm.CompletionRequest) (llm.Message, string, llm.Usage, error) {
			o.record(req)
			return complete(ctx, req)
		}
	}
	return deps
}

// offeredToolHooks refuses a call to a tool the latest request did not offer
// and hands every other call to inner (which may be nil).
type offeredToolHooks struct {
	inner harness.HookRunner
	gate  *offeredToolGate
}

func (h offeredToolHooks) PreToolUse(ctx context.Context, name string, input []byte) (bool, string, []byte) {
	if !h.gate.offered(name) {
		return true, platformControlBanner + " Tool " + name + " " + toolNotOfferedRefusal, nil
	}
	if h.inner == nil {
		return false, "", nil
	}
	return h.inner.PreToolUse(ctx, name, input)
}

func (h offeredToolHooks) PostToolUse(ctx context.Context, name string, input, result []byte, isErr bool) {
	if h.inner != nil {
		h.inner.PostToolUse(ctx, name, input, result, isErr)
	}
}

func (h offeredToolHooks) Stop(ctx context.Context, messages []llm.Message) (bool, []string, string) {
	if h.inner == nil {
		return false, nil, ""
	}
	return h.inner.Stop(ctx, messages)
}
