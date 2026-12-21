package agent

import (
	"encoding/json"
	"fmt"
	"testing"
	"time"
)

// TestListCompaniesInsideTaskOnlyLinked: inside a task list_companies returns
// only the companies the task's approved scope links to; outside a task (Auto,
// operator chat) it lists the whole library.
func TestListCompaniesInsideTaskOnlyLinked(t *testing.T) {
	d := testDB(t)
	defer d.Close()
	suffix := fmt.Sprint(time.Now().UnixNano())
	cs := d.Companies()
	ownID, _, err := cs.UpsertCompany("x3-own-"+suffix, "")
	if err != nil {
		t.Fatal(err)
	}
	defer cs.DeleteCompany(ownID)
	otherID, _, err := cs.UpsertCompany("x3-other-"+suffix, "")
	if err != nil {
		t.Fatal(err)
	}
	defer cs.DeleteCompany(otherID)
	task, err := d.CreateTask("list companies scope", "test", nil, 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer d.DeleteTask(task.ID)
	if _, err := d.Exec(`INSERT INTO task_scope(task_id, kind, company_id, source, approved_by_operator) VALUES ($1,'company',$2,'manual',true)`, task.ID, ownID); err != nil {
		t.Fatal(err)
	}
	// An agent-written (unapproved) link does not count.
	if _, err := d.Exec(`INSERT INTO task_scope(task_id, kind, company_id, source, approved_by_operator) VALUES ($1,'company',$2,'agent',false)`, task.ID, otherID); err != nil {
		t.Fatal(err)
	}

	list := func(taskID int64) map[int64]bool {
		t.Helper()
		ts := NewToolSet(nil, "planner")
		ts.SetTaskID(taskID)
		ts.SetAssetStore(d.Assets(), cs)
		res := callGuardTool(t, ts.listCompanies(), `{"search":"x3-"}`)
		if res.IsError {
			t.Fatal(res.Flatten())
		}
		var out struct {
			Companies []struct {
				ID int64 `json:"id"`
			} `json:"companies"`
		}
		if err := json.Unmarshal([]byte(res.Flatten()), &out); err != nil {
			t.Fatal(err, res.Flatten())
		}
		got := map[int64]bool{}
		for _, c := range out.Companies {
			got[c.ID] = true
		}
		return got
	}
	if got := list(task.ID); !got[ownID] || got[otherID] {
		t.Fatalf("inside the task list_companies = %v, want only %d", got, ownID)
	}
	if got := list(0); !got[ownID] || !got[otherID] {
		t.Fatalf("outside a task list_companies = %v, want both", got)
	}
}
