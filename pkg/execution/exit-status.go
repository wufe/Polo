package execution

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strconv"
	"strings"
)

// ExitStatus is how a process ended, as far as Polo can tell
type ExitStatus struct {
	// Known is false when nothing said: Polo was not its parent any more (it restarted since it
	// started it), and no status file was written (see StatusPath)
	Known bool
	// Code is its exit code, -1 when a signal ended it directly; a shell says 128+n of a command
	// signal n ended
	Code int
	// Signal is the signal that ended it (SIGKILL), when one did
	Signal string
}

// Failed tells whether it ended otherwise than with status 0 (not knowing how is a failure too)
func (s ExitStatus) Failed() bool {
	return !s.Known || s.Code != 0 || s.Signal != ""
}

// String is how Polo writes it: exit status 2, exit status 137 (SIGKILL), killed by SIGTERM
func (s ExitStatus) String() string {
	switch {
	case !s.Known:
		return "exit status unknown"
	case s.Code < 0:
		return "killed by " + s.Signal
	case s.Signal != "":
		return fmt.Sprintf("exit status %d (%s)", s.Code, s.Signal)
	default:
		return fmt.Sprintf("exit status %d", s.Code)
	}
}

// StatusOfWait is the status of a process as its Wait returned it
func StatusOfWait(err error) ExitStatus {
	if err == nil {
		return ExitStatus{Known: true}
	}
	var exitErr *exec.ExitError
	if !errors.As(err, &exitErr) || exitErr.ProcessState == nil {
		return ExitStatus{}
	}
	return statusOf(exitErr.ProcessState)
}

func statusOf(state *os.ProcessState) ExitStatus {
	if code := state.ExitCode(); code >= 0 {
		return statusOfCode(code)
	}
	return ExitStatus{Known: true, Code: -1, Signal: signalOf(state)}
}

// statusOfCode is an exit code, with the signal a shell meant by it (128+n)
func statusOfCode(code int) ExitStatus {
	status := ExitStatus{Known: true, Code: code}
	if code > 128 {
		status.Signal = shellSignal(code - 128)
	}
	return status
}

// StatusPath is the file the exit code of the background process whose output goes to logPath
// is written into when it ends (see the shell of session-command-execution.go, backgroundCommand)
func StatusPath(logPath string) string {
	return strings.TrimSuffix(logPath, ".log") + ".status"
}

// ReadExitStatus reads a status file (StatusPath): not Known when there is none
func ReadExitStatus(path string) ExitStatus {
	content, err := os.ReadFile(path)
	if err != nil {
		return ExitStatus{}
	}
	code, err := strconv.Atoi(strings.TrimSpace(string(content)))
	if err != nil {
		return ExitStatus{}
	}
	return statusOfCode(code)
}
