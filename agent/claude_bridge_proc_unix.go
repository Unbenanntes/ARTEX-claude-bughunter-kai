//go:build unix

package agent

import (
	"os/exec"
	"syscall"
)

// setBridgeProcGroup starts the sidecar as the leader of a process group of
// its own, so killBridgeProc reaches the Claude Code CLIs it spawned (the SDK
// does not detach them) instead of leaving them to notice their stdin closing.
func setBridgeProcGroup(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
}

// killBridgeProc kills the sidecar and everything in its process group,
// falling back to the sidecar alone.
func killBridgeProc(cmd *exec.Cmd) {
	if cmd == nil || cmd.Process == nil {
		return
	}
	if err := syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL); err != nil {
		_ = cmd.Process.Kill()
	}
}
