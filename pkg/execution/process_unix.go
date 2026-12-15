//go:build !windows

package execution

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"regexp"
	"strconv"
	"strings"
	"syscall"
	"time"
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

// psLine is a line of ps -o pgid=,pid=,etime=,time=,args=
var psLine = regexp.MustCompile(`^\s*(\d+)\s+(\d+)\s+(\S+)\s+(\S+)\s+(.*)$`)

// GroupProcesses lists the processes of the group of pid as ps sees them, nil when it cannot
// tell: what a command left running was doing when Polo stopped it
func GroupProcesses(pid int) []GroupProcess {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	// -ww: whole command lines, whatever the width
	out, err := exec.CommandContext(ctx, "ps", "-A", "-ww", "-o", "pgid=,pid=,etime=,time=,args=").Output()
	if err != nil {
		return nil
	}
	group := strconv.Itoa(pid)
	var processes []GroupProcess
	for line := range strings.SplitSeq(string(out), "\n") {
		fields := psLine.FindStringSubmatch(line)
		if fields == nil || fields[1] != group {
			continue
		}
		member, _ := strconv.Atoi(fields[2])
		processes = append(processes, GroupProcess{PID: member, Elapsed: fields[3], CPU: fields[4], Command: cutLine(fields[5])})
	}
	return processes
}

// signals are the names of the signals that end processes
var signals = map[syscall.Signal]string{
	syscall.SIGHUP: "SIGHUP", syscall.SIGINT: "SIGINT", syscall.SIGQUIT: "SIGQUIT", syscall.SIGILL: "SIGILL",
	syscall.SIGTRAP: "SIGTRAP", syscall.SIGABRT: "SIGABRT", syscall.SIGBUS: "SIGBUS", syscall.SIGFPE: "SIGFPE",
	syscall.SIGKILL: "SIGKILL", syscall.SIGUSR1: "SIGUSR1", syscall.SIGSEGV: "SIGSEGV", syscall.SIGUSR2: "SIGUSR2",
	syscall.SIGPIPE: "SIGPIPE", syscall.SIGALRM: "SIGALRM", syscall.SIGTERM: "SIGTERM", syscall.SIGXCPU: "SIGXCPU",
	syscall.SIGXFSZ: "SIGXFSZ", syscall.SIGSYS: "SIGSYS",
}

func signalName(signal syscall.Signal) string {
	if name, ok := signals[signal]; ok {
		return name
	}
	return fmt.Sprintf("signal %d", int(signal))
}

// signalOf is the signal that ended a process
func signalOf(state *os.ProcessState) string {
	if status, ok := state.Sys().(syscall.WaitStatus); ok && status.Signaled() {
		return signalName(status.Signal())
	}
	return "a signal"
}

// shellSignal is the signal n a shell means by the exit code 128+n ("" past the signals there are)
func shellSignal(n int) string {
	if n < 1 || n > 64 {
		return ""
	}
	return signalName(syscall.Signal(n))
}
