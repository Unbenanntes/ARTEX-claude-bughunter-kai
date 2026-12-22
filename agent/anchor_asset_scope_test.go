package agent

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/Autumn-27/artex/db"
)

// TestAnchorAssetIDsStayInTask: facts, hints, capabilities and findings can
// only anchor assets of this task: its approved scope, or assets the task
// recorded itself. Another task's asset would otherwise count in this
// task's coverage, archive and deletion cleanup.
func TestAnchorAssetIDsStayInTask(t *testing.T) {
	d := testDB(t)
	defer d.Close()
	task, err := d.CreateTask("anchor asset scope", "test", nil, 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer d.DeleteTask(task.ID)
	other, err := d.CreateTask("other program", "test", nil, 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer d.DeleteTask(other.ID)
	if _, err := d.Exec(`INSERT INTO task_scope(task_id, kind, domain, source, approved_by_operator) VALUES ($1, 'root_domain', 'anchor-in.example', 'manual', true)`, task.ID); err != nil {
		t.Fatal(err)
	}
	assets := d.Assets()
	add := func(domain string, taskID int64) int64 {
		t.Helper()
		id, err := assets.UpsertRootDomain(db.UpsertRootDomainReq{Domain: domain, TaskID: taskID})
		if err != nil {
			t.Fatal(err)
		}
		return id
	}
	// In the approved scope although another task recorded it.
	inScope := add("anchor-in.example", other.ID)
	// Discovered by this task, not approved yet.
	found := add("anchor-found.example", task.ID)
	foreign := add("anchor-foreign.example", other.ID)
	defer assets.DeleteByIDs([]int64{inScope, found, foreign})

	ts := d.Exploration(task.ExplorationID)
	tools := NewToolSet(ts, "worker")
	tools.SetTaskID(task.ID)
	tools.SetAssetStore(assets, d.Companies())

	const missing = int64(1) << 60
	got, err := assets.AnchorableIDs(task.ID, []int64{foreign, found, missing, inScope})
	if err != nil || !slices.Equal(got, []int64{found, inScope}) {
		t.Fatalf("AnchorableIDs = %v, %v; want %v", got, err, []int64{found, inScope})
	}

	count := func(kind string) int {
		t.Helper()
		nodes, err := ts.ListByKind(kind, 50)
		if err != nil {
			t.Fatal(err)
		}
		return len(nodes)
	}
	facts, hints := count(db.KindFact), count(db.KindHint)
	for name, write := range map[string]func(ids ...int64) error{
		"fact": func(ids ...int64) error {
			_, err := tools.recordOneFact(factItem{Summary: "port 443 is open", AssetIDs: rawIDs(ids...)}, 0)
			return err
		},
		"tested alias": func(ids ...int64) error {
			_, err := tools.recordOneFact(factItem{Summary: "port 443 is open", TestedAssetIDs: rawIDs(ids...)}, 0)
			return err
		},
		"hint": func(ids ...int64) error {
			_, err := tools.addOneHint(hintItem{Text: "look here", AssetIDs: rawIDs(ids...)})
			return err
		},
		"capability": func(ids ...int64) error {
			res := callGuardTool(t, tools.recordCapability(), fmt.Sprintf(
				`{"status":"required","holder":"anonymous","verb":"read","object":"admin panel","evidence":"goal","confidence":"inferred","asset_ids":%s}`,
				strings.ReplaceAll(fmt.Sprint(ids), " ", ",")))
			if res.IsError {
				return fmt.Errorf("%s", res.Flatten())
			}
			return nil
		},
	} {
		if err := write(found, foreign); err == nil || !strings.Contains(err.Error(), fmt.Sprint(foreign)) || strings.Contains(err.Error(), fmt.Sprintf("[%d", found)) {
			t.Errorf("%s with another task's asset: err = %v, want a refusal naming %d only", name, err, foreign)
		}
	}
	if count(db.KindFact) != facts || count(db.KindHint) != hints {
		t.Fatal("a refused write still created a node")
	}
	if _, err := tools.recordOneFact(factItem{Summary: "both are up", AssetIDs: rawIDs(inScope, found)}, 0); err != nil {
		t.Fatalf("assets of this task refused: %v", err)
	}

	// A finding is kept, without the foreign asset.
	res := callGuardTool(t, tools.addFinding(), fmt.Sprintf(
		`{"vulnclass":"xss","name":"Reflected XSS","severity":"medium","summary":"q is reflected","asset_ids":[%d,%d]}`, found, foreign))
	if res.IsError || !strings.Contains(res.Flatten(), fmt.Sprintf(`"ignored_asset_ids":[%d]`, foreign)) {
		t.Fatalf("report_finding = %s, want it saved with the foreign id ignored", res.Flatten())
	}
	hosts, err := assets.HostsByTaskWithSources(task.ID)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Contains(hosts, "anchor-found.example") || slices.Contains(hosts, "anchor-foreign.example") {
		t.Fatalf("task hosts = %v, want this task's assets only", hosts)
	}
}
