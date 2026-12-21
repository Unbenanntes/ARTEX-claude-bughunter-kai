package server

import (
	"sync"
	"testing"

	"github.com/Autumn-27/artex/db"
)

// Goal (RetargetTask) and PlanQuietMode (UpdateTaskMetadata) change mid-run
// while the planner loop reads them; run with -race to check the accessors.
func TestTaskLiveFieldsConcurrentAccess(t *testing.T) {
	skipWithoutDSN(t)
	m, err := NewManager(t.TempDir(), "")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = m.Close() })
	if m.pg == nil {
		db.SkipNoPG(t)
	}
	created, err := m.CreateTaskWithOptions("live fields", "goal a", db.TaskCreateOptions{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = m.DeleteTask(created.ID, DeleteTaskOptions{}) })
	task, ok := m.Task(created.ID)
	if !ok {
		t.Fatal("task not found after creation")
	}

	var wg sync.WaitGroup
	wg.Add(2)
	go func() {
		defer wg.Done()
		for i := range 20 {
			m.mu.Lock()
			task.setGoal([]string{"goal a", "goal b"}[i%2])
			m.mu.Unlock()
			on := i%2 == 0
			if _, err := m.UpdateTaskMetadata(task.ID, db.TaskPatch{PlanQuietMode: &on}); err != nil {
				t.Error(err)
				return
			}
		}
	}()
	go func() {
		defer wg.Done()
		for range 200 {
			_ = task.CurrentGoal()
			_ = task.QuietModeEnabled()
		}
	}()
	wg.Wait()

	off := false
	if _, err := m.UpdateTaskMetadata(task.ID, db.TaskPatch{PlanQuietMode: &off}); err != nil {
		t.Fatal(err)
	}
	if task.QuietModeEnabled() {
		t.Fatal("quiet mode still on after it was switched off")
	}
	task.setGoal("goal c")
	if got := task.CurrentGoal(); got != "goal c" {
		t.Fatalf("CurrentGoal = %q, want goal c", got)
	}
}
