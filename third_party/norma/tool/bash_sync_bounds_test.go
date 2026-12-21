//go:build !windows

package tool

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// N14: the synchronous Bash path buffered output without a limit, so a command
// like `yes` grew the host's memory until the timeout. Past the cap its process
// group is killed and the call reports why.
func TestSyncBashOutputIsCapped(t *testing.T) {
	prev := maxSyncBashOutputBytes
	maxSyncBashOutputBytes = 1 << 20
	t.Cleanup(func() { maxSyncBashOutputBytes = prev })
	start := time.Now()
	res, err := runBashSync(context.Background(), &ToolContext{WorkingDir: t.TempDir(), MaxOutputChars: 200}, "yes", 60*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	if d := time.Since(start); d > 20*time.Second {
		t.Fatalf("took %v; the cap should stop the command at once", d)
	}
	out := res.Flatten()
	if !res.IsError || !strings.Contains(out, "output exceeded the 1MiB per-command output cap") {
		t.Fatalf("result: %.300s", out)
	}
}

// N14 (container test): `sleep 300 & echo hi` with a one-second timeout returned
// after five minutes, because the background sleep held the output pipe and the
// timeout killed only the shell. The whole group goes now.
func TestSyncBashTimeoutDoesNotWaitForBackgroundChildren(t *testing.T) {
	dir := t.TempDir()
	pidFile := filepath.Join(dir, "pid")
	start := time.Now()
	res, err := runBashSync(context.Background(), &ToolContext{WorkingDir: dir},
		"sleep 300 & echo $! > "+pidFile+"; echo hi; sleep 300", time.Second)
	if err != nil {
		t.Fatal(err)
	}
	if d := time.Since(start); d > 15*time.Second {
		t.Fatalf("returned after %v", d)
	}
	if !strings.Contains(res.Flatten(), "timed out after 1s") || !strings.Contains(res.Flatten(), "hi") {
		t.Fatalf("result: %s", res.Flatten())
	}
	raw, _ := os.ReadFile(pidFile)
	for _, pid := range pidsInFile(pidFile) {
		deadline := time.Now().Add(5 * time.Second)
		for processAlive(pid) && time.Now().Before(deadline) {
			time.Sleep(20 * time.Millisecond)
		}
		if processAlive(pid) {
			t.Fatalf("background sleep %d (%s) outlived the timeout", pid, raw)
		}
	}
}
