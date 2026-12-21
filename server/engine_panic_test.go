package server

import (
	"context"
	"testing"
	"time"

	"github.com/Autumn-27/artex/db"
)

// A panic in one task goroutine is recovered: the process survives, the
// WaitGroup is released (Wait/StopTask do not hang), and only that task is
// settled into failed.
func TestTaskRoutinePanicFailsOnlyThatTask(t *testing.T) {
	m, err := NewManager(t.TempDir(), "")
	if err != nil {
		db.SkipPGUnavailable(t, err)
	}
	defer m.Close()
	bad, err := m.CreateTask("panicking task", "goroutine panics", nil, 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _, _ = m.DeleteTask(bad.ID, DeleteTaskOptions{}) }()
	good, err := m.CreateTask("healthy task", "keeps running", nil, 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _, _ = m.DeleteTask(good.ID, DeleteTaskOptions{}) }()

	e := NewEngine(m)
	badRT := e.registerTaskRoutines(context.Background(), bad.ID, 1)
	goodRT := e.registerTaskRoutines(context.Background(), good.ID, 1)
	goodStopped := make(chan struct{})
	runTaskRoutine(goodRT, func(ctx context.Context) {
		<-ctx.Done()
		close(goodStopped)
	})
	runTaskRoutine(badRT, func(context.Context) {
		panic("boom")
	})

	wgCtx, wgCancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer wgCancel()
	if err := waitGroup(wgCtx, &badRT.wg); err != nil {
		t.Fatal("panicked routine never released its WaitGroup slot")
	}
	if got := m.TaskStatus(bad.ID); got != "failed" {
		t.Fatalf("panicked task status = %q, want failed", got)
	}
	if got := m.TaskStatus(good.ID); isTerminalStatus(got) {
		t.Fatalf("healthy task status = %q, want it untouched", got)
	}
	select {
	case <-goodStopped:
		t.Fatal("a panic in one task cancelled another task's runtime")
	default:
	}

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := e.Wait(ctx); err != nil {
		t.Fatalf("Wait after a recovered panic: %v", err)
	}
	<-goodStopped
}

// Without a Manager the recovered panic is only logged; Wait still returns.
func TestTaskRoutinePanicWithoutManagerReleasesWait(t *testing.T) {
	e := NewEngine(nil)
	rt := e.registerTaskRoutines(context.Background(), "t1", 1)
	runTaskRoutine(rt, func(context.Context) { panic("boom") })
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := e.Wait(ctx); err != nil {
		t.Fatalf("Wait after a recovered panic: %v", err)
	}
}
