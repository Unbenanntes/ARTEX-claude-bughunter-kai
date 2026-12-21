package server

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"testing"

	"github.com/Autumn-27/artex/intercept"
)

// The persistence tools (create/update a skill, custom tool or MCP server) are
// bound to no agent by default; the other platform tools keep their defaults.
func TestPlatformToolDefaultAgents(t *testing.T) {
	s := &Server{}
	for _, tool := range s.platformTools() {
		name := tool.Name()
		var agents []string
		if err := json.Unmarshal(platformToolDefaultAgents(name), &agents); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		persistence := intercept.IsPersistenceTool(name)
		if persistence && len(agents) != 0 {
			t.Errorf("%s: default agents %v, want none", name, agents)
		}
		if persistence && slices.Contains(platformToolKeys, name) {
			t.Errorf("%s is a persistence tool but in platformToolKeys", name)
		}
		if slices.Contains(platformToolKeys, name) && !slices.Contains(agents, "auto") {
			t.Errorf("%s: in platformToolKeys but not bound to auto by default (%v)", name, agents)
		}
	}
	var names []string
	for _, tool := range s.platformTools() {
		names = append(names, tool.Name())
	}
	for _, name := range intercept.PersistenceTools {
		if !slices.Contains(names, name) {
			t.Errorf("persistence tool %s is not a platform tool", name)
		}
	}
}

// On a fresh database the persistence tools are seeded unbound, an operator's
// later binding survives a restart, and "reset to default" unbinds them again.
func TestPersistenceToolsUnboundOnNewInstall(t *testing.T) {
	m, s, h, tok := newTimeoutTestHarness(t)
	pg := m.pg

	agentsOf := func(key string) []string {
		t.Helper()
		row, err := pg.GetTool(key)
		if err != nil || row == nil {
			t.Fatalf("tool %s: row=%v err=%v", key, row, err)
		}
		return row.Agents
	}
	for _, key := range intercept.PersistenceTools {
		if got := agentsOf(key); len(got) != 0 {
			t.Errorf("fresh install: %s bound to %v, want none", key, got)
		}
	}
	for _, key := range platformToolKeys {
		if got := agentsOf(key); !slices.Contains(got, "auto") {
			t.Errorf("fresh install: %s bound to %v, want auto", key, got)
		}
	}
	if got := agentsOf("mcp_status"); !slices.Equal(got, []string{"auto", "worker", "pentest"}) {
		t.Errorf("fresh install: mcp_status bound to %v", got)
	}

	// The operator opts in through the tool binding; restarting keeps it.
	row, _ := pg.GetTool("create_mcp")
	if err := pg.UpdateTool("create_mcp", row.Description, row.Schema, json.RawMessage(`["auto"]`), true); err != nil {
		t.Fatal(err)
	}
	s.seedOrchestrationTools()
	if got := agentsOf("create_mcp"); !slices.Equal(got, []string{"auto"}) {
		t.Fatalf("after reseeding: create_mcp bound to %v, want the operator's [auto]", got)
	}

	for key, want := range map[string][]string{"create_mcp": {}, "mcp_status": {"auto", "worker", "pentest"}, "set_finding_status": {"auto"}} {
		req := httptest.NewRequest("POST", "/api/tools/"+key+"/reset", nil)
		req.Header.Set("Authorization", "Bearer "+tok)
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("reset %s: %d %s", key, rec.Code, rec.Body.String())
		}
		if got := agentsOf(key); !slices.Equal(got, want) {
			t.Errorf("after reset: %s bound to %v, want %v", key, got, want)
		}
	}
}
