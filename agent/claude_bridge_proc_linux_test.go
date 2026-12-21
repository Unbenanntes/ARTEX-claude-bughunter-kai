package agent

import (
	"context"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/Autumn-27/norma/llm"
	"github.com/Autumn-27/norma/transcript"
)

// Killing the sidecar takes its children (the Claude Code CLIs) with it: it
// runs in a process group of its own and the whole group is killed.
func TestClaudeBridgeKillTakesTheProcessGroup(t *testing.T) {
	h, _ := newFakeBridgeHost(t, time.Hour)
	p := newFakeBridgeProvider(t, h)
	ctx := transcript.WithSessionID(context.Background(), "exp1-worker-child")
	msg, _, _, err := bridgeCall(ctx, p, llm.CompletionRequest{Messages: []llm.Message{llm.UserText("child")}, Tools: []llm.ToolSchema{bridgeLookupTool}})
	if err != nil || !strings.HasPrefix(msg.Text(), "child ") {
		t.Fatalf("%q %v", msg.Text(), err)
	}
	pid, err := strconv.Atoi(strings.TrimPrefix(msg.Text(), "child "))
	if err != nil {
		t.Fatal(err)
	}
	if !processRunning(pid) {
		t.Fatalf("child %d is not running", pid)
	}
	h.mu.Lock()
	proc := h.proc
	h.mu.Unlock()
	killBridgeProc(proc.cmd)
	deadline := time.Now().Add(5 * time.Second)
	for processRunning(pid) {
		if time.Now().After(deadline) {
			t.Fatalf("child %d of the killed sidecar is still running", pid)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

// processRunning reports a live process (not gone, not a zombie).
func processRunning(pid int) bool {
	raw, err := os.ReadFile("/proc/" + strconv.Itoa(pid) + "/stat")
	if err != nil {
		return false
	}
	// The state follows the parenthesized command name.
	s := string(raw)
	i := strings.LastIndexByte(s, ')')
	return i < 0 || i+2 >= len(s) || s[i+2] != 'Z' && s[i+2] != 'X'
}
