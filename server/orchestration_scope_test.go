package server

import (
	"context"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/Autumn-27/artex/agent"
	"github.com/Autumn-27/artex/db"
	"github.com/Autumn-27/artex/intercept"
	actool "github.com/Autumn-27/norma/tool"
)

func orchestrationScopeServer(t *testing.T) (*Server, context.Context) {
	t.Helper()
	skipWithoutDSN(t)
	m, err := NewManager(t.TempDir(), "")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = m.Close() })
	if m.pg == nil {
		db.SkipNoPG(t)
	}
	ctx, cancel := context.WithCancel(context.Background())
	s := New(ctx, m, "", m.dir, m.dir)
	t.Cleanup(func() { stopTestServer(t, s, cancel) })
	return s, ctx
}

func orchestrationScopeTask(t *testing.T, s *Server, name string, opts db.TaskCreateOptions) (*Task, int64) {
	t.Helper()
	task, err := s.m.CreateTaskWithOptions(name, "fixture", opts)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = s.m.DeleteTask(task.ID, DeleteTaskOptions{}) })
	id, err := strconv.ParseInt(task.ID, 10, 64)
	if err != nil {
		t.Fatal(err)
	}
	return task, id
}

func callOrchestration(t *testing.T, ctx context.Context, tool actool.CoreTool, in map[string]any) actool.Result {
	t.Helper()
	raw, _ := json.Marshal(in)
	res, err := tool.Call(ctx, raw, nil)
	if err != nil {
		t.Fatalf("%s: %v", tool.Name(), err)
	}
	return res
}

// TestOrchestrationToolsTaskContext (X2): a run inside a task (RunInfo,
// trigger source tasks, gate scope) reaches only its own task and that task's
// declared sources through the task_id tools; an operator-facing run with no
// task context keeps cross-task access.
func TestOrchestrationToolsTaskContext(t *testing.T) {
	s, ctx := orchestrationScopeServer(t)
	source, sourceID := orchestrationScopeTask(t, s, "x2 source", db.TaskCreateOptions{})
	other, _ := orchestrationScopeTask(t, s, "x2 other program", db.TaskCreateOptions{})
	child, childID := orchestrationScopeTask(t, s, "x2 child", db.TaskCreateOptions{SourceTaskIDs: []int64{sourceID}})

	inChild := agent.WithRunInfo(ctx, agent.RunInfo{TaskID: childID})
	reporter := agent.WithSourceTasks(ctx, []int64{sourceID})
	gated := intercept.WithTargetScope(ctx, intercept.TargetScope{TaskID: child.ID})

	readTools := []actool.CoreTool{s.toolGetTaskGraph(), s.toolListTaskFindings(), s.toolListWorkerTraces()}
	for _, tool := range readTools {
		for _, tc := range []struct {
			name   string
			ctx    context.Context
			taskID string
			ok     bool
		}{
			{"in-task own", inChild, child.ID, true},
			{"in-task declared source", inChild, source.ID, true},
			{"in-task other program", inChild, other.ID, false},
			{"gate scope other program", gated, other.ID, false},
			{"reporter own", reporter, source.ID, true},
			{"reporter other program", reporter, other.ID, false},
			{"reporter not a source of its task", reporter, child.ID, false},
			{"operator-facing", ctx, other.ID, true},
		} {
			res := callOrchestration(t, tc.ctx, tool, map[string]any{"task_id": tc.taskID})
			if tc.ok == res.IsError {
				t.Errorf("%s %s (task %s): IsError=%v: %s", tool.Name(), tc.name, tc.taskID, res.IsError, res.Flatten())
			}
			if !tc.ok && !strings.Contains(res.Flatten(), "outside this run's task context") {
				t.Errorf("%s %s: unexpected refusal text: %s", tool.Name(), tc.name, res.Flatten())
			}
		}
	}

	hint := callOrchestration(t, inChild, s.toolAddHint(), map[string]any{"task_id": other.ID, "text": "planted"})
	if !hint.IsError {
		t.Fatalf("add_task_hint into another program's task was accepted: %s", hint.Flatten())
	}
	pause := callOrchestration(t, inChild, s.toolPauseTask(), map[string]any{"task_id": " " + other.ID + " "})
	if !pause.IsError {
		t.Fatalf("pause_task on another program's task was accepted: %s", pause.Flatten())
	}
}

// TestSpawnTaskSourceTasksRestricted (X5): spawn_task source_task_ids from a
// run inside a task are limited to its own task, its sources or tasks of the
// same company, and requested company_ids must match every source's company.
func TestSpawnTaskSourceTasksRestricted(t *testing.T) {
	s, ctx := orchestrationScopeServer(t)
	suffix := fmt.Sprint(time.Now().UnixNano())
	companyA, _, err := s.m.pg.Companies().UpsertCompany("x5-a-"+suffix, "")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.m.pg.Companies().DeleteCompany(companyA) })
	companyB, _, err := s.m.pg.Companies().UpsertCompany("x5-b-"+suffix, "")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.m.pg.Companies().DeleteCompany(companyB) })

	_, callerID := orchestrationScopeTask(t, s, "x5 caller", db.TaskCreateOptions{CompanyIDs: []int64{companyA}})
	_, sameCompanyID := orchestrationScopeTask(t, s, "x5 same company", db.TaskCreateOptions{CompanyIDs: []int64{companyA}})
	_, otherID := orchestrationScopeTask(t, s, "x5 other program", db.TaskCreateOptions{CompanyIDs: []int64{companyB}})
	_, plainID := orchestrationScopeTask(t, s, "x5 no company", db.TaskCreateOptions{})

	inCaller := agent.WithRunInfo(ctx, agent.RunInfo{TaskID: callerID})
	spawn := func(ctx context.Context, sources []int64, companies []int64) actool.Result {
		t.Helper()
		ids := make([]string, len(sources))
		for i, id := range sources {
			ids[i] = strconv.FormatInt(id, 10)
		}
		in := map[string]any{"description": "x5 child", "goal": "fixture", "source_task_ids": ids}
		if len(companies) > 0 {
			in["company_ids"] = companies
		}
		res := callOrchestration(t, ctx, s.toolSpawnTask(), in)
		if !res.IsError {
			id := strings.TrimSpace(strings.TrimPrefix(res.Flatten(), "task created:"))
			t.Cleanup(func() { _, _ = s.m.DeleteTask(id, DeleteTaskOptions{}) })
		}
		return res
	}

	for _, tc := range []struct {
		name      string
		ctx       context.Context
		sources   []int64
		companies []int64
		ok        bool
	}{
		{"own task", inCaller, []int64{callerID}, nil, true},
		{"same company", inCaller, []int64{sameCompanyID}, nil, true},
		{"other program", inCaller, []int64{otherID}, nil, false},
		{"company-less unrelated task", inCaller, []int64{plainID}, nil, false},
		{"own task into another company", inCaller, []int64{callerID}, []int64{companyB}, false},
		{"operator-facing, no companies", ctx, []int64{otherID}, nil, true},
		{"operator-facing, mismatched company", ctx, []int64{otherID}, []int64{companyA}, false},
		{"operator-facing, matching company", ctx, []int64{otherID}, []int64{companyB}, true},
	} {
		res := spawn(tc.ctx, tc.sources, tc.companies)
		if tc.ok == res.IsError {
			t.Errorf("%s: IsError=%v: %s", tc.name, res.IsError, res.Flatten())
		}
	}
}
