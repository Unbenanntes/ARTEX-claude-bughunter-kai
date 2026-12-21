//go:build !unix

package agent

import "os/exec"

// setBridgeProcGroup: no process groups here; the CLIs exit when their stdin
// (held by the sidecar) closes.
func setBridgeProcGroup(*exec.Cmd) {}

// killBridgeProc kills the sidecar process.
func killBridgeProc(cmd *exec.Cmd) {
	if cmd == nil || cmd.Process == nil {
		return
	}
	_ = cmd.Process.Kill()
}
