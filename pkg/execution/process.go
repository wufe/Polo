package execution

import "os/exec"

// SetProcessGroup starts cmd in a process group of its own (nothing on Windows)
func SetProcessGroup(cmd *exec.Cmd) { setProcessGroup(cmd) }

// KillProcessGroup kills cmd and everything it started
func KillProcessGroup(cmd *exec.Cmd) { killProcessGroup(cmd) }
