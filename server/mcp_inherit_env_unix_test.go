//go:build unix

package server

import "testing"

// N5 of the Norma review: a local stdio MCP server inherits the executor
// allowlist from the server, not Norma's narrower default (the drop shim reads
// ARTEX_EXEC_HOME, the shared browser needs PLAYWRIGHT_BROWSERS_PATH) and not
// the whole environment (provider keys stay out).
func TestStdioMCPInheritsTheExecutorAllowlist(t *testing.T) {
	inherit := mcpInheritEnv()
	if inherit == nil {
		t.Fatal("mcpInheritEnv returned nil; Norma's default would drop the shim's variables")
	}
	for _, name := range []string{"PATH", "HOME", "LANG", "HTTPS_PROXY", envExecHome, envExecUID, "PLAYWRIGHT_BROWSERS_PATH"} {
		if !inherit(name) {
			t.Errorf("%s does not reach the MCP server", name)
		}
	}
	for _, name := range []string{"ANTHROPIC_API_KEY", "OPENAI_API_KEY", "ARTEX_PG_DSN", "ARTEX_RUNNER_TOKEN", "ARTEX_GHIDRA_API_KEY", "LC_SECRET", envExecKeep} {
		if inherit(name) {
			t.Errorf("%s reaches the MCP server", name)
		}
	}
}
