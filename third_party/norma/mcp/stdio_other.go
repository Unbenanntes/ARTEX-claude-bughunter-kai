//go:build !unix

package mcp

import "os/exec"

// setProcessGroup does nothing here: there are no POSIX process groups.
func setProcessGroup(*exec.Cmd) {}

// killProcessGroup kills the server process.
func killProcessGroup(cmd *exec.Cmd) {
	if cmd.Process != nil {
		_ = cmd.Process.Kill()
	}
}
