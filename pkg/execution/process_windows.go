//go:build windows

package execution

import (
	"fmt"
	"os"
	"os/exec"
	"strings"
)

func setProcessGroup(cmd *exec.Cmd) {}

// killProcessGroup kills the command; Windows has no process groups to signal
func killProcessGroup(cmd *exec.Cmd) {
	if cmd.Process == nil {
		return
	}
	cmd.Process.Kill()
}

// Windows has no process groups: taskkill /T stops the process and its children

func terminateGroup(pid int) {
	exec.Command("taskkill", "/T", "/PID", fmt.Sprint(pid)).Run()
}

func killGroup(pid int) {
	exec.Command("taskkill", "/T", "/F", "/PID", fmt.Sprint(pid)).Run()
}

func groupAlive(pid int) bool {
	out, err := exec.Command("tasklist", "/FI", fmt.Sprintf("PID eq %d", pid), "/NH").Output()
	return err == nil && strings.Contains(string(out), fmt.Sprint(pid))
}

// GroupProcesses: Windows has no process groups (nor ps) to list
func GroupProcesses(_ int) []GroupProcess {
	return nil
}

// signalOf: Windows ends processes without signals
func signalOf(_ *os.ProcessState) string {
	return "a signal"
}

// shellSignal: cmd.exe means nothing by an exit code past 128
func shellSignal(_ int) string {
	return ""
}
