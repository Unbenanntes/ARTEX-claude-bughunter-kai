package agent

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/Autumn-27/artex/db"
)

// TestIntentAssetIDsRespectApprovedScope: an intent's asset_ids are scoped to
// the task's operator-approved scope. add_intent refuses an out-of-scope id with
// a tool error, and the worker/brief loaders never return another program's
// asset (with its auth/params) even when an intent already carries its id.
func TestIntentAssetIDsRespectApprovedScope(t *testing.T) {
	d := testDB(t)
	defer d.Close()
	task, err := d.CreateTask("intent asset scope", "test", nil, 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer d.DeleteTask(task.ID)
	other, err := d.CreateTask("other program", "test", nil, 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer d.DeleteTask(other.ID)

	if _, err := d.Exec(`INSERT INTO task_scope(task_id, kind, domain, source, approved_by_operator) VALUES ($1, 'root_domain', 'x1-in.example', 'manual', true)`, task.ID); err != nil {
		t.Fatalf("insert approved scope: %v", err)
	}
	assets := d.Assets()
	inID, err := assets.UpsertRootDomain(db.UpsertRootDomainReq{Domain: "x1-in.example", TaskID: task.ID})
	if err != nil {
		t.Fatal(err)
	}
	outID, err := assets.UpsertRootDomain(db.UpsertRootDomainReq{Domain: "x1-other-program.example", TaskID: other.ID})
	if err != nil {
		t.Fatal(err)
	}
	defer assets.DeleteByIDs([]int64{inID, outID})

	tools := NewToolSet(d.Exploration(task.ExplorationID), "planner")
	tools.SetTaskID(task.ID)
	tools.SetAssetStore(assets, d.Companies())

	refused := callGuardTool(t, tools.addIntent(), fmt.Sprintf(`{"summary":"Probe the admin panel","asset_ids":[%d,%d]}`, inID, outID))
	if !refused.IsError || !strings.Contains(refused.Flatten(), "approved scope") || !strings.Contains(refused.Flatten(), fmt.Sprint(outID)) {
		t.Fatalf("out-of-scope asset id was not refused: %s", refused.Flatten())
	}
	if intents, _ := d.Exploration(task.ExplorationID).ListByKind(db.KindIntent, 50); len(intents) != 0 {
		t.Fatalf("refused add_intent still created %d intent(s)", len(intents))
	}

	created := callGuardTool(t, tools.addIntent(), fmt.Sprintf(`{"summary":"Probe the admin panel","asset_ids":[%d]}`, inID))
	if created.IsError {
		t.Fatalf("in-scope asset id refused: %s", created.Flatten())
	}

	// Worker / task brief loaders: an intent that already carries a foreign id
	// (e.g. written before this check) only ever resolves in-scope assets.
	got, err := loadIntentAssets(assets, task.ID, []int64{inID, outID})
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[0].ID != inID {
		t.Fatalf("loadIntentAssets returned %+v, want only %d", got, inID)
	}
	if got, _ := loadIntentAssets(assets, 0, []int64{inID, outID}); len(got) != 0 {
		t.Fatalf("loadIntentAssets without a task must load nothing, got %d", len(got))
	}
	hosts := tools.extractIntentTargetHosts(intentItem{Summary: "x", AssetIDs: rawIDs(inID, outID)})
	for _, h := range hosts {
		if h == "x1-other-program.example" {
			t.Fatalf("task brief resolved an out-of-scope asset host: %v", hosts)
		}
	}
}

func rawIDs(ids ...int64) []json.RawMessage {
	out := make([]json.RawMessage, 0, len(ids))
	for _, id := range ids {
		out = append(out, json.RawMessage(fmt.Sprint(id)))
	}
	return out
}
