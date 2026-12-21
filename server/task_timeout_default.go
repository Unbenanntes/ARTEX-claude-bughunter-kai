package server

import (
	"log"
	"os"
	"strconv"
	"strings"
	"sync"
)

// defaultTaskTimeoutEnv names the operator's default task deadline in seconds.
// A task created without a timeout (timeout_seconds omitted or 0) gets this
// deadline, so a goal that never converges does not run, and spend, forever.
// Unset, empty, 0 or invalid = no default: such a task has no deadline, as
// before.
const defaultTaskTimeoutEnv = "ARTEX_DEFAULT_TASK_TIMEOUT_SECONDS"

var warnDefaultTaskTimeout sync.Once

// defaultTaskTimeoutSeconds returns the configured default task deadline, or 0
// when none is configured. Read on each call so a test can use t.Setenv.
func defaultTaskTimeoutSeconds() int {
	raw := strings.TrimSpace(os.Getenv(defaultTaskTimeoutEnv))
	if raw == "" {
		return 0
	}
	n, err := strconv.Atoi(raw)
	if err != nil || n < 0 {
		warnDefaultTaskTimeout.Do(func() {
			log.Printf("[config] %s=%q is not a non-negative number of seconds; tasks get no default deadline", defaultTaskTimeoutEnv, raw)
		})
		return 0
	}
	return n
}

// resolveTaskTimeout maps a requested timeout_seconds to the value stored on a
// new task:
//   - > 0 is kept;
//   - 0 (or omitted) takes the default deadline, 0 when none is configured;
//   - < 0 asks for no deadline. Only the operator (HTTP API and console) may
//     ask for that (allowNoDeadline); an agent's negative value takes the
//     default like 0, so an agent cannot lift the operator's deadline.
//
// Before the default existed a negative value was stored as 0, so a client
// that sends -1 keeps its meaning.
func resolveTaskTimeout(requested int, allowNoDeadline bool) int {
	switch {
	case requested > 0:
		return requested
	case requested < 0 && allowNoDeadline:
		return 0
	default:
		return defaultTaskTimeoutSeconds()
	}
}
