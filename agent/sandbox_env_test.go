package agent

import (
	"testing"

	"github.com/Autumn-27/artex/sandbox"
)

// The Bash env an agent run hands to tools (ToolContext.Env) is what
// ExecInSandbox filters for the worker. Its proxy and CA variables name panel
// addresses and paths, and ARTEX_EXEC_TASK is a panel-side tag: none of it may
// reach the worker, which sets its own. Only NODE_USE_ENV_PROXY passes.
func TestPanelBashEnvReachingWorker(t *testing.T) {
	for _, env := range [][]string{
		append(proxyEnvForTask("http://127.0.0.1:8080", "/data/traffic/_ca/ca.crt", 7), taskEnv(7)), // worker / planner
		proxyEnv("http://127.0.0.1:8080", "/data/traffic/_ca/ca.crt"),                               // chat, capture on
		proxyEnv("socks5://u:p@proxy.example:1080", ""),                                             // chat, global proxy
	} {
		got := sandbox.FilterPanelEnv(env)
		if len(got) != 1 || got["NODE_USE_ENV_PROXY"] != "1" {
			t.Fatalf("FilterPanelEnv(%q) = %v, want only NODE_USE_ENV_PROXY", env, got)
		}
	}
}
