package execution

import (
	"context"
	"io"
	"os"
	"os/exec"
	"time"
)

// Background processes are the commands left running for a session (fire_and_forget).
// Their output goes to a file instead of a pipe: a pipe would kill them (SIGPIPE) when
// Polo exits, and the file can be followed again after Polo restarts.

// StartBackground starts cmd in a process group of its own, appending its output to logPath.
// It returns once the command is started; exited receives the result of its Wait.
func StartBackground(cmd *exec.Cmd, logPath string) (pid int, exited <-chan error, err error) {
	logFile, err := os.OpenFile(logPath, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0644)
	if err != nil {
		return 0, nil, err
	}
	cmd.Stdout = logFile
	cmd.Stderr = logFile
	cmd.Stdin = nil
	setProcessGroup(cmd)
	// Cancelling a context must not reach it: the session stops it
	cmd.Cancel = nil
	if err := cmd.Start(); err != nil {
		logFile.Close()
		return 0, nil, err
	}
	// The child holds its own copy of the file
	logFile.Close()
	result := make(chan error, 1)
	go func() {
		result <- cmd.Wait()
	}()
	return cmd.Process.Pid, result, nil
}

// KillProcessTree stops the process group led by pid: a termination signal first,
// then a kill once grace is over
func KillProcessTree(pid int, grace time.Duration) {
	if pid <= 0 {
		return
	}
	terminateGroup(pid)
	deadline := time.Now().Add(grace)
	for ProcessTreeAlive(pid) && time.Now().Before(deadline) {
		time.Sleep(50 * time.Millisecond)
	}
	if ProcessTreeAlive(pid) {
		killGroup(pid)
	}
}

// ProcessTreeAlive tells whether a process of the group led by pid is still running
func ProcessTreeAlive(pid int) bool {
	return pid > 0 && groupAlive(pid)
}

// followInterval is how often Follow looks for new output
const followInterval = 200 * time.Millisecond

// Follow passes to onData what gets written to path from offset on, until ctx is done;
// it then reads what is left one last time. It returns the offset it got to.
func Follow(ctx context.Context, path string, offset int64, onData func([]byte)) int64 {
	buffer := make([]byte, 32*1024)
	read := func() {
		file, err := os.Open(path)
		if err != nil {
			return
		}
		defer file.Close()
		if info, err := file.Stat(); err == nil && info.Size() < offset {
			// Truncated: start over
			offset = 0
		}
		if _, err := file.Seek(offset, io.SeekStart); err != nil {
			return
		}
		for {
			n, err := file.Read(buffer)
			if n > 0 {
				offset += int64(n)
				onData(buffer[:n])
			}
			if err != nil || n == 0 {
				// io.EOF: everything written so far has been read
				return
			}
		}
	}
	ticker := time.NewTicker(followInterval)
	defer ticker.Stop()
	for {
		read()
		select {
		case <-ctx.Done():
			read()
			return offset
		case <-ticker.C:
		}
	}
}
