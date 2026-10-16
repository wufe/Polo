//go:build !windows

package execution

import (
	"os/exec"
	"syscall"
)

// setProcessGroup starts the command in a process group of its own,
// so that killing it also kills whatever it started.
func setProcessGroup(cmd *exec.Cmd) {
	if cmd.SysProcAttr == nil {
		cmd.SysProcAttr = &syscall.SysProcAttr{}
	}
	if !cmd.SysProcAttr.Setsid {
		// A new session (as a pty does) is a new process group already
		cmd.SysProcAttr.Setpgid = true
	}
}

// killProcessGroup kills the command and every process in its group
func killProcessGroup(cmd *exec.Cmd) {
	if cmd.Process == nil {
		return
	}
	if err := syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL); err != nil {
		cmd.Process.Kill()
	}
}

func terminateGroup(pid int) {
	syscall.Kill(-pid, syscall.SIGTERM)
}

func killGroup(pid int) {
	syscall.Kill(-pid, syscall.SIGKILL)
}

func groupAlive(pid int) bool {
	// Signal 0 checks for existence; EPERM means it exists but belongs to someone else
	err := syscall.Kill(-pid, 0)
	return err == nil || err == syscall.EPERM
}
