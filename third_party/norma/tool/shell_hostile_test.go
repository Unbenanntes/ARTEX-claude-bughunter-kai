package tool

import (
	"context"
	"encoding/json"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/hinshun/vt10x"
)

// callWithin runs a tool call and fails the test if it does not return in time.
func callWithin(t *testing.T, ct CoreTool, tc *ToolContext, in string, limit time.Duration) Result {
	t.Helper()
	done := make(chan Result, 1)
	go func() {
		res, err := ct.Call(context.Background(), json.RawMessage(in), tc)
		if err != nil {
			res = Errorf(err.Error())
		}
		done <- res
	}()
	select {
	case r := <-done:
		return r
	case <-time.After(limit):
		t.Fatalf("%s %s did not return within %v", ct.Name(), in, limit)
		return Result{}
	}
}

func openHostileSession(t *testing.T, m *Manager, command string) string {
	t.Helper()
	tc := &ToolContext{Tasks: m, WorkingDir: t.TempDir()}
	res := callWithin(t, NewShellOpen(), tc, `{"command":`+strconvQuote(command)+`,"mode":"hands-free"}`, 20*time.Second)
	var o struct {
		SessionID string `json:"session_id"`
	}
	if err := json.Unmarshal([]byte(res.Flatten()), &o); err != nil || o.SessionID == "" {
		t.Fatalf("shell_open: %s", res.Flatten())
	}
	// Wait for the program's output to reach the session.
	s, _ := m.session(o.SessionID)
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) && !strings.Contains(s.tailStr(4096), "after") {
		time.Sleep(20 * time.Millisecond)
	}
	return o.SessionID
}

func strconvQuote(s string) string { b, _ := json.Marshal(s); return string(b) }

// N4 end to end: program output with the sequences that crashed the process
// ("\x1b[-1@") and wedged every shell tool ("\x1b[<2^63-1>I") goes through the
// patched emulator; shell_read view=screen answers and shell_close works.
func TestShellScreenSurvivesHostileEscapes(t *testing.T) {
	if !ptySupported() {
		t.Skip("no PTY on this platform")
	}
	m, err := NewManager("test-hostile")
	if err != nil {
		t.Fatal(err)
	}
	defer m.Cleanup()
	tc := &ToolContext{Tasks: m}
	id := openHostileSession(t, m, `printf 'x\033[-1@y\033[9223372036854775807Iz\033[9223372036854775807Zafter\n'; exec sleep 30`)
	res := callWithin(t, NewShellRead(), tc, `{"session_id":"`+id+`","view":"screen"}`, 10*time.Second)
	if res.IsError || !strings.Contains(res.Flatten(), "after") {
		t.Fatalf("screen view: %s", res.Flatten())
	}
	res = callWithin(t, NewShellClose(), tc, `{"session_id":"`+id+`"}`, 10*time.Second)
	if res.IsError {
		t.Fatalf("shell_close: %s", res.Flatten())
	}
}

// fakeEmulator wraps a real emulator and lets a test make Write panic or block.
type fakeEmulator struct {
	vt10x.Terminal
	write func(p []byte) (int, error)
}

func (f *fakeEmulator) Write(p []byte) (int, error) { return f.write(p) }

func withEmulator(t *testing.T, write func(p []byte) (int, error), timeout time.Duration) {
	t.Helper()
	prevNew, prevTimeout := newEmulator, sessEmuWriteTimeout
	newEmulator = func(cols, rows int) vt10x.Terminal {
		return &fakeEmulator{Terminal: vt10x.New(vt10x.WithSize(cols, rows)), write: write}
	}
	sessEmuWriteTimeout = timeout
	t.Cleanup(func() { newEmulator, sessEmuWriteTimeout = prevNew, prevTimeout })
}

// N4 defence in depth: whatever the emulator does with program output — panic or
// never return — the session's other tools keep working and the process lives.
func TestShellSessionSurvivesEmulatorFailure(t *testing.T) {
	if !ptySupported() {
		t.Skip("no PTY on this platform")
	}
	release := make(chan struct{})
	var once sync.Once
	defer once.Do(func() { close(release) })
	cases := []struct {
		name  string
		write func(p []byte) (int, error)
		want  string
	}{
		{"panic", func([]byte) (int, error) { panic("slice bounds out of range [-1:]") }, "panicked"},
		{"hang", func([]byte) (int, error) { <-release; return 0, nil }, "did not finish a write"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			withEmulator(t, c.write, 300*time.Millisecond)
			m, err := NewManager("test-emu-" + c.name)
			if err != nil {
				t.Fatal(err)
			}
			defer m.Cleanup()
			tc := &ToolContext{Tasks: m}
			id := openHostileSession(t, m, `printf 'before after\n'; while :; do sleep 0.05; printf 'more\n'; done`)
			for i := 0; i < 2; i++ { // the second read takes the "already failed" path
				res := callWithin(t, NewShellRead(), tc, `{"session_id":"`+id+`","view":"screen"}`, 5*time.Second)
				if !res.IsError || !strings.Contains(res.Flatten(), c.want) {
					t.Fatalf("screen read %d: %s, want an error containing %q", i+1, res.Flatten(), c.want)
				}
			}
			res := callWithin(t, NewShellRead(), tc, `{"session_id":"`+id+`"}`, 5*time.Second)
			if res.IsError || !strings.Contains(res.Flatten(), "after") {
				t.Fatalf("stream read after the emulator failed: %s", res.Flatten())
			}
			res = callWithin(t, NewShellSend(), tc, `{"session_id":"`+id+`","text":"x","wait":false}`, 5*time.Second)
			if res.IsError {
				t.Fatalf("shell_send after the emulator failed: %s", res.Flatten())
			}
			res = callWithin(t, NewShellClose(), tc, `{"session_id":"`+id+`"}`, 5*time.Second)
			if res.IsError {
				t.Fatalf("shell_close after the emulator failed: %s", res.Flatten())
			}
		})
	}
}
