package server

import (
	"context"
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/Autumn-27/artex/agent"
	"github.com/Autumn-27/artex/intercept"
)

// Cross-task access for the orchestration tools (get_task_graph,
// list_task_findings, get_task_node_detail, the *_task_worker_trace(s) tools,
// add_task_hint, pause_task, the task_id forms of set_goals/set_constraints)
// and spawn_task's source_task_ids.
//
// The task_id these tools take is written by the model. An agent that runs
// inside a task (planner, workers, the main agent, and any chat run fired by a
// task event such as the reporter) reads target-controlled content, so a
// prompt-injected model could otherwise read another program's nodes, findings
// and worker traces (commands with cookies and tokens) or plant a hint in
// another task. Such a run may address only the tasks its run context names
// (RunInfo.TaskID, the trigger's source tasks, the gate scope's task) and their
// declared source tasks (task_relations).
//
// A run that carries none of these is operator-facing: the Auto agent or a
// manual chat started by the operator. It keeps unrestricted cross-task access
// by design (it exists to operate every task); see docs/security/sandbox.md.

// callerTaskIDs returns the task ids the current run is bound to, read only from
// server-owned context values, never from tool arguments. Empty means the run is
// not bound to a task.
func callerTaskIDs(ctx context.Context) []int64 {
	var ids []int64
	add := func(id int64) {
		if id > 0 && !slices.Contains(ids, id) {
			ids = append(ids, id)
		}
	}
	add(agent.RunInfoFrom(ctx).TaskID)
	for _, id := range agent.SourceTasksFrom(ctx) {
		add(id)
	}
	if scope, ok := intercept.TargetScopeFromContext(ctx); ok {
		if id, err := strconv.ParseInt(strings.TrimSpace(scope.TaskID), 10, 64); err == nil {
			add(id)
		}
	}
	return ids
}

// callerTaskContext returns the set of task ids (as registry keys) a task-bound
// run may address: its own tasks plus their direct source tasks. bound=false
// means an operator-facing run with no task context (unrestricted).
func (s *Server) callerTaskContext(ctx context.Context) (allowed map[string]bool, own []int64, bound bool) {
	own = callerTaskIDs(ctx)
	if len(own) == 0 {
		return nil, nil, false
	}
	allowed = make(map[string]bool, len(own))
	for _, id := range own {
		key := strconv.FormatInt(id, 10)
		allowed[key] = true
		if s.m == nil {
			continue
		}
		if t, ok := s.m.Task(key); ok {
			for _, src := range t.lifecycleSnapshot().SourceTaskIDs {
				allowed[strconv.FormatInt(src, 10)] = true
			}
		}
	}
	return allowed, own, true
}

// checkCrossTaskAccess refuses a task_id outside the caller's task context. It
// is a no-op for operator-facing runs (no task context).
func (s *Server) checkCrossTaskAccess(ctx context.Context, taskID string) error {
	allowed, own, bound := s.callerTaskContext(ctx)
	if !bound || allowed[strings.TrimSpace(taskID)] {
		return nil
	}
	ownStr := make([]string, len(own))
	for i, id := range own {
		ownStr[i] = strconv.FormatInt(id, 10)
	}
	return fmt.Errorf("task %s is outside this run's task context: an agent running inside a task may only address its own task (%s) and that task's declared source tasks", strings.TrimSpace(taskID), strings.Join(ownStr, ", "))
}

// checkSpawnSources limits the source tasks spawn_task may inherit from.
// Inheritance gives the child's planner and workers read access to the
// sources' assets, nodes and findings, and those workers can reach the
// child's targets, so a source from another program would leak its data.
//
//   - A run inside a task may name only its own task, that task's declared
//     sources, or a task linked to one of the same operator-approved companies.
//   - When company_ids are requested (from any caller, Auto included), every
//     source must be linked to at least one of them.
//
// An operator-facing run (Auto) without company_ids keeps inheriting freely:
// the child then carries no company scope of its own.
func (s *Server) checkSpawnSources(ctx context.Context, sources, companyIDs []int64) error {
	if len(sources) == 0 {
		return nil
	}
	allowed, own, bound := s.callerTaskContext(ctx)
	callerCompanies := map[int64]bool{}
	if bound {
		for _, id := range own {
			ids, err := s.m.pg.TaskCompanyIDs(id)
			if err != nil {
				return fmt.Errorf("read the calling task's companies: %w", err)
			}
			for _, c := range ids {
				callerCompanies[c] = true
			}
		}
	}
	requested := map[int64]bool{}
	for _, c := range companyIDs {
		requested[c] = true
	}
	for _, src := range sources {
		srcCompanies, err := s.m.pg.TaskCompanyIDs(src)
		if err != nil {
			return fmt.Errorf("read source task #%d's companies: %w", src, err)
		}
		if bound && !allowed[strconv.FormatInt(src, 10)] && !anyIn(srcCompanies, callerCompanies) {
			return fmt.Errorf("source task #%d is not this run's task, one of its declared source tasks, or a task of the same company; a subtask may only inherit from those", src)
		}
		if len(requested) > 0 && !anyIn(srcCompanies, requested) {
			return fmt.Errorf("source task #%d is not linked to any of the requested company_ids; a subtask may only inherit from tasks of the same company", src)
		}
	}
	return nil
}

func anyIn(ids []int64, set map[int64]bool) bool {
	for _, id := range ids {
		if set[id] {
			return true
		}
	}
	return false
}
