package agent

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Autumn-27/norma/llm"
	"github.com/Autumn-27/norma/transcript"
)

// newDelayedFakeBridgeHost is newFakeBridgeHost with a fake sidecar that waits
// readyDelay before its ready line; launches counts the starts.
func newDelayedFakeBridgeHost(t *testing.T, readyDelay time.Duration) (*bridgeHost, *atomic.Int32) {
	t.Helper()
	logPath := filepath.Join(t.TempDir(), "commands.jsonl")
	var launches atomic.Int32
	launch := func() (bridgeLaunch, error) {
		launches.Add(1)
		return bridgeLaunch{
			Command: os.Args[0],
			Args:    []string{"-test.run=^$"},
			Env: append(os.Environ(), "ARTEX_CLAUDE_BRIDGE_FAKE=1", "ARTEX_CLAUDE_BRIDGE_FAKE_LOG="+logPath,
				"ARTEX_CLAUDE_BRIDGE_FAKE_READY_DELAY="+readyDelay.String()),
		}, nil
	}
	h := newBridgeHost(launch, time.Hour, 16)
	t.Cleanup(h.close)
	return h, &launches
}

// The sidecar's last stderr lines (why it died) are logged before its calls
// fail: the host reads stderr to the end before reaping the process.
func TestClaudeBridgeStderrDrainedBeforeExit(t *testing.T) {
	logs := captureBridgeLogs(t)
	h, _ := newFakeBridgeHost(t, time.Hour)
	p := newFakeBridgeProvider(t, h)
	ctx := transcript.WithSessionID(context.Background(), "exp1-worker-stderr")
	_, _, _, err := bridgeCall(ctx, p, llm.CompletionRequest{Messages: []llm.Message{llm.UserText("stderrcrash:fatal: the last words")}, Tools: []llm.ToolSchema{bridgeLookupTool}})
	if !errors.Is(err, errBridgeExited) {
		t.Fatalf("err %v", err)
	}
	if n := len(bridgeLogs(logs, "[claude-bridge] fatal: the last words")); n == 0 {
		t.Fatal("the sidecar's last stderr line was not logged before the call failed")
	}
}

// An event line over the cap stops the sidecar with an error that says so;
// the next call starts a fresh one.
func TestClaudeBridgeOversizedEventLineStopsSidecar(t *testing.T) {
	h, logPath := newFakeBridgeHost(t, time.Hour)
	h.maxLine = 4096
	p := newFakeBridgeProvider(t, h)
	ctx := transcript.WithSessionID(context.Background(), "exp1-worker-huge")
	tools := []llm.ToolSchema{bridgeLookupTool}
	_, _, _, err := bridgeCall(ctx, p, llm.CompletionRequest{Messages: []llm.Message{llm.UserText("huge:8000")}, Tools: tools})
	if !errors.Is(err, errBridgeExited) || !strings.Contains(err.Error(), "event line over 4096 bytes") {
		t.Fatalf("err %v", err)
	}
	if msg, _, _, err := bridgeCall(ctx, p, llm.CompletionRequest{Messages: []llm.Message{llm.UserText("huge:100")}, Tools: tools}); err != nil || len(msg.Text()) != 200 {
		t.Fatalf("a line under the cap: %d bytes, %v", len(msg.Text()), err)
	}
	// The reply's message_start had reached the caller, so no local retry.
	if n := len(opensOf(fakeBridgeCommands(t, logPath))); n != 2 {
		t.Fatalf("%d opens", n)
	}
}

// A sidecar start (up to bridgeReadyTimeout) does not hold h.mu, and calls
// arriving meanwhile wait for that start instead of launching their own.
func TestClaudeBridgeStartDoesNotBlockTheHost(t *testing.T) {
	h, launches := newDelayedFakeBridgeHost(t, 700*time.Millisecond)
	var wg sync.WaitGroup
	procs := make([]*bridgeProc, 4)
	errs := make([]error, 4)
	for i := range procs {
		wg.Add(1)
		go func() {
			defer wg.Done()
			procs[i], errs[i] = h.ensure(context.Background())
		}()
	}
	time.Sleep(150 * time.Millisecond)
	start := time.Now()
	h.nextID("x")
	if d := time.Since(start); d > 200*time.Millisecond {
		t.Fatalf("the host lock was held for %v during the start", d)
	}
	wg.Wait()
	for i := range procs {
		if errs[i] != nil || procs[i] == nil || procs[i] != procs[0] {
			t.Fatalf("ensure %d: %v (%p vs %p)", i, errs[i], procs[i], procs[0])
		}
	}
	if n := launches.Load(); n != 1 {
		t.Fatalf("%d sidecars launched for concurrent calls", n)
	}
}

// A caller that gives up during the start does not leave its ctx error behind
// for the next caller (it used to be cached for bridgeRestartBackoff).
func TestClaudeBridgeCancelledStartIsNotCached(t *testing.T) {
	h, launches := newDelayedFakeBridgeHost(t, 300*time.Millisecond)
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	if _, err := h.ensure(ctx); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("err %v", err)
	}
	p, err := h.ensure(context.Background())
	if err != nil || p == nil || !p.alive() {
		t.Fatalf("after a cancelled start: %v", err)
	}
	if n := launches.Load(); n != 2 {
		t.Fatalf("%d launches", n)
	}
}
