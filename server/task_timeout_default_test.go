package server

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
)

func TestResolveTaskTimeout(t *testing.T) {
	for _, tc := range []struct {
		env             string
		requested       int
		allowNoDeadline bool
		want            int
	}{
		// No default configured: the behaviour before the default existed.
		{"", 0, true, 0},
		{"", -1, true, 0},
		{"", -1, false, 0},
		{"", 600, true, 600},
		{"0", 0, true, 0},
		// A default applies to 0/omitted only; an explicit value wins.
		{"14400", 0, true, 14400},
		{"14400", 600, true, 600},
		{"14400", 86400, false, 86400},
		// Negative: no deadline for the operator, the default for an agent.
		{"14400", -1, true, 0},
		{"14400", -1, false, 14400},
		// Invalid values configure no default.
		{"4h", 0, true, 0},
		{"-5", 0, true, 0},
		{" 3600 ", 0, false, 3600},
	} {
		t.Setenv(defaultTaskTimeoutEnv, tc.env)
		if got := resolveTaskTimeout(tc.requested, tc.allowNoDeadline); got != tc.want {
			t.Errorf("env=%q resolveTaskTimeout(%d, %v) = %d, want %d", tc.env, tc.requested, tc.allowNoDeadline, got, tc.want)
		}
	}
}

// POST /api/tasks applies the default to an omitted or zero timeout, keeps an
// explicit one, and stores no deadline for a negative one; GET /api/settings
// reports the default for the console form.
func TestCreateTaskDefaultTimeout(t *testing.T) {
	t.Setenv(defaultTaskTimeoutEnv, "7200")
	g := newGateServer(t)

	if code, body := g.do(t, "GET", "/api/settings", ""); code != 200 || body["default_task_timeout_seconds"] != float64(7200) {
		t.Fatalf("GET /api/settings: %d default_task_timeout_seconds=%v", code, body["default_task_timeout_seconds"])
	}
	for _, tc := range []struct {
		field string
		want  int
	}{
		{"", 7200},
		{`,"timeout_seconds":0`, 7200},
		{`,"timeout_seconds":900`, 900},
		{`,"timeout_seconds":-1`, 0},
	} {
		code, body := g.do(t, "POST", "/api/tasks", `{"description":"default timeout","goal":"[targetless] Check that a task created through the API gets the operator default deadline when it names none."`+tc.field+`}`)
		id, _ := body["id"].(string)
		if code != 201 || id == "" {
			t.Fatalf("create task%s: %d %v", tc.field, code, body)
		}
		g.cleanupTask(t, id)
		task, ok := g.m.Task(id)
		if !ok {
			t.Fatalf("task %s not found", id)
		}
		if got := task.lifecycleSnapshot().TimeoutSeconds; got != tc.want {
			t.Errorf("create task%s: TimeoutSeconds = %d, want %d", tc.field, got, tc.want)
		}
	}
}

// spawn_task takes the default for an omitted, zero or negative timeout: an
// agent cannot create a task without the operator's deadline.
func TestSpawnTaskDefaultTimeout(t *testing.T) {
	t.Setenv(defaultTaskTimeoutEnv, "7200")
	g := newGateServer(t)

	for _, tc := range []struct {
		field string
		want  int
	}{
		{"", 7200},
		{`,"timeout_seconds":-1`, 7200},
		{`,"timeout_seconds":1800`, 1800},
	} {
		res, err := g.s.toolSpawnTask().Call(context.Background(), json.RawMessage(`{"description":"spawned","goal":"check the default task deadline"`+tc.field+`}`), nil)
		if err != nil || res.IsError {
			t.Fatalf("spawn_task%s: err=%v res=%s", tc.field, err, res.Flatten())
		}
		id := strings.TrimSpace(strings.TrimPrefix(res.Flatten(), "task created:"))
		g.cleanupTask(t, id)
		task, ok := g.m.Task(id)
		if !ok {
			t.Fatalf("spawned task %q not found", id)
		}
		if got := task.lifecycleSnapshot().TimeoutSeconds; got != tc.want {
			t.Errorf("spawn_task%s: TimeoutSeconds = %d, want %d", tc.field, got, tc.want)
		}
	}
}
