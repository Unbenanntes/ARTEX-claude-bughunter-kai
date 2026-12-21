package server

import (
	"os"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/Autumn-27/artex/db"
)

// The recording proxy's tunnel host check uses the task's scope and block
// rules as the sandbox egress proxy does: the tunnel target itself, an
// allowed domain or address, nothing blocked or outside the scope, and nothing
// for a task it cannot read.
func TestTunnelHostCheckUsesTaskPolicy(t *testing.T) {
	dsn := strings.TrimSpace(os.Getenv("ARTEX_PG_DSN"))
	if dsn == "" {
		t.Skip("ARTEX_PG_DSN not set")
	}
	pg, err := db.Open(dsn)
	if err != nil {
		db.SkipPGUnavailable(t, err)
	}
	t.Cleanup(func() { _ = pg.Close() })

	suffix := strconv.FormatInt(time.Now().UnixNano(), 36)
	scope := "scope-" + suffix + ".test"
	task, err := pg.CreateTaskWithOptions("tunnel-host-"+suffix, "goal", db.TaskCreateOptions{
		InterceptRules: []db.TaskInterceptRuleInput{
			{Action: "allow", Kind: "domain_suffix", Pattern: scope, Enabled: true},
			{Action: "allow", Kind: "cidr", Pattern: "198.51.100.0/24", Enabled: true},
			{Action: "block", Kind: "exact_domain", Pattern: "blocked." + scope, Enabled: true},
		},
	})
	if err != nil {
		t.Fatalf("CreateTaskWithOptions: %v", err)
	}
	t.Cleanup(func() { _ = pg.DeleteTask(task.ID) })
	check := tunnelHostCheck(pg)
	id := strconv.FormatInt(task.ID, 10)

	for _, tc := range []struct {
		target, name string
		want         bool
	}{
		{"edge.cdn.test", "edge.cdn.test", true},
		{"edge.cdn.test", "app." + scope, true},
		{"edge.cdn.test", "198.51.100.7", true},
		{"app." + scope, "blocked." + scope, false},
		{"app." + scope, "out-of-scope.test", false},
		{"app." + scope, "203.0.113.7", false},
	} {
		if got := check(id, tc.target, tc.name); got != tc.want {
			t.Errorf("check(%s, %s) = %v, want %v", tc.target, tc.name, got, tc.want)
		}
	}
	if check("not-a-task", "app."+scope, "app."+scope) {
		t.Error("a task id that does not parse allowed a name")
	}
}
