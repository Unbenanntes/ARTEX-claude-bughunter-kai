package agent

import (
	"fmt"
	"strings"

	"github.com/Autumn-27/norma/agentcore"
	actool "github.com/Autumn-27/norma/tool"
)

// newSession builds every Norma session ARTEX runs. Norma's background-task
// tools (Monitor, TaskOutput, TaskStop, TaskList) start commands in the panel
// process, outside the sandbox that Bash goes through, so no session gets them
// while the sandbox is required. With the sandbox off, a session that has no
// shell tool still must not gain one through Monitor: orchestration agents get
// no background tools at all. A session that does have Bash or the interactive
// shell keeps the task manager when the sandbox is off: Bash backgrounds long
// commands, the pause kill switch ends a command's whole process group, and the
// interactive shell keeps its PTY sessions on the same manager.
// A nil tool list makes Norma install its own unconfined file and shell tools,
// so nil becomes an empty list.
//
// Every session also refuses calls to tools its latest model request did not
// offer (offeredToolGate): Norma hides the wrap-up phase's disabled tools and the
// deferred tools only from the model, and would run them if named.
func newSession(opts agentcore.Options) *agentcore.Session {
	if opts.Tools == nil {
		opts.Tools = []actool.CoreTool{}
	}
	if SandboxRequired() || !hasShellTool(opts.Tools) {
		opts.DisableBackgroundTasks = true
	}
	opts = withGuardedWebSearch(opts)
	gate := &offeredToolGate{}
	opts.Deps = gate.track(opts.Deps, opts.Provider)
	opts.Hooks = wrapHookRefusalTracking(offeredToolHooks{inner: opts.Hooks, gate: gate})
	return agentcore.NewSession(opts)
}

// withGuardedWebSearch builds the web_search tool that EnableWebSearch asks
// Norma for, and adds it to the session's own tools behind guardPanic: the
// tools Norma adds itself run unguarded, and a panic on a tool goroutine ends
// the process. It goes last, where Norma would put it, so the tool list keeps
// its order. A configuration Norma would reject drops the tool, as Norma does.
func withGuardedWebSearch(opts agentcore.Options) agentcore.Options {
	if !opts.EnableWebSearch {
		return opts
	}
	opts.EnableWebSearch = false
	ws, err := actool.NewWebSearch(actool.WebSearchConfig{Backend: opts.WebSearchBackend, BraveAPIKey: opts.BraveSearchAPIKey,
		TavilyAPIKey: opts.TavilySearchAPIKey, KeenableAPIKey: opts.KeenableSearchAPIKey, KeenableTitle: opts.KeenableSearchTitle,
		DeepSeekBaseURL: opts.DeepSeekSearchBaseURL, DeepSeekAPIKey: opts.DeepSeekSearchAPIKey, DeepSeekModel: opts.DeepSeekSearchModel,
		Proxy: opts.WebSearchProxy, CACert: opts.WebSearchCACert, InsecureTLS: opts.WebSearchInsecureTLS})
	if err == nil {
		opts.Tools = append(opts.Tools[:len(opts.Tools):len(opts.Tools)], guardPanic(ws))
	}
	return opts
}

// hasShellTool reports whether the session offers Bash or the interactive shell
// (shell_open and its companions), the session tools that need the task manager.
func hasShellTool(tools []actool.CoreTool) bool {
	for _, tool := range tools {
		if name := tool.Name(); name == "Bash" || strings.HasPrefix(name, "shell_") {
			return true
		}
	}
	return false
}

// resumeSession reloads the persisted conversation of session id into s. Norma's
// transcript.Store.Load treats a missing file as a fresh session (no records, no
// error); any other failure, such as a corrupt line or an unreadable path, is
// returned so the caller stops before the first model or tool call instead of
// appending a new conversation to the damaged file.
func resumeSession(s *agentcore.Session, id string) error {
	if err := s.Resume(id); err != nil {
		return fmt.Errorf("restore Norma session %q: %w", id, err)
	}
	return nil
}
