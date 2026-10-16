package execution

import (
	"context"
	"errors"
	"fmt"
	"os/exec"
	"sync"
	"sync/atomic"
	"time"

	"github.com/creack/pty"
)

// waitDelay bounds how long a finished command may keep its output open.
// A command that starts a background process (`server &`) hands it
// its stdout and stderr: without a bound, reading them never ends.
const waitDelay = 2 * time.Second

type CommandRunner interface {
	// ExecCmds runs cmds as a pipeline (the stdout of each one is the stdin of the next)
	// and calls callback, one call at a time, for every line the commands print.
	// Cancelling ctx kills the commands and every process they started.
	ExecCmds(ctx context.Context, callback func(*StdLine), cmds ...*exec.Cmd) error
	// ExecPTY runs cmd attached to a pseudo-terminal and passes its raw output to onOutput.
	// Cancelling ctx kills the command and every process it started.
	ExecPTY(ctx context.Context, cmd *exec.Cmd, onOutput func([]byte)) error
}

type commandRunnerImpl struct {
}

func NewCommandRunner() CommandRunner {
	return &commandRunnerImpl{}
}

func (r *commandRunnerImpl) ExecCmds(ctx context.Context, callback func(*StdLine), cmds ...*exec.Cmd) error {
	if len(cmds) == 0 {
		return nil
	}

	var callbackMutex sync.Mutex
	emit := func(stdType StdType) func(string) {
		return func(line string) {
			if callback == nil {
				return
			}
			callbackMutex.Lock()
			defer callbackMutex.Unlock()
			callback(&StdLine{Type: stdType, Line: line})
		}
	}

	writers := []*LineWriter{}
	for i, cmd := range cmds {
		if i > 0 {
			stdin, err := cmds[i-1].StdoutPipe()
			if err != nil {
				return err
			}
			cmd.Stdin = stdin
		}
		stderr := NewLineWriter(emit(StdTypeErr))
		writers = append(writers, stderr)
		cmd.Stderr = stderr
		prepareCmd(cmd)
	}
	stdout := NewLineWriter(emit(StdTypeOut))
	writers = append(writers, stdout)
	cmds[len(cmds)-1].Stdout = stdout

	if shuttingDown.Load() {
		return ErrShuttingDown
	}
	for i, cmd := range cmds {
		if err := cmd.Start(); err != nil {
			for _, started := range cmds[:i] {
				killProcessGroup(started)
				started.Wait()
				untrack(started)
			}
			return err
		}
		track(cmd)
	}

	stopKilling := context.AfterFunc(ctx, func() {
		for _, cmd := range cmds {
			killProcessGroup(cmd)
		}
	})
	defer stopKilling()

	var lastErr error
	for i, cmd := range cmds {
		err := cmd.Wait()
		untrack(cmd)
		if i == len(cmds)-1 {
			lastErr = err
		}
	}
	for _, w := range writers {
		w.Flush()
	}

	return commandError(ctx, cmds[len(cmds)-1], lastErr)
}

func (r *commandRunnerImpl) ExecPTY(ctx context.Context, cmd *exec.Cmd, onOutput func([]byte)) error {
	if cmd.Cancel != nil {
		cmd.Cancel = func() error {
			killProcessGroup(cmd)
			return nil
		}
	}
	if shuttingDown.Load() {
		return ErrShuttingDown
	}
	tty, err := pty.Start(cmd)
	if err != nil {
		return fmt.Errorf("error starting pty: %w", err)
	}
	track(cmd)
	defer untrack(cmd)

	stopKilling := context.AfterFunc(ctx, func() {
		killProcessGroup(cmd)
	})
	defer stopKilling()

	readDone := make(chan struct{})
	go func() {
		defer close(readDone)
		buffer := make([]byte, 4096)
		for {
			n, err := tty.Read(buffer)
			if n > 0 && onOutput != nil {
				onOutput(buffer[:n])
			}
			if err != nil {
				// io.EOF on macOS, EIO on Linux: every process holding the terminal is gone,
				// or the terminal has been closed below
				return
			}
		}
	}()

	waitErr := cmd.Wait()

	// Background processes started by the command may still hold the terminal open:
	// give the remaining output a moment to arrive, then close it.
	select {
	case <-readDone:
	case <-time.After(waitDelay):
	}
	tty.Close()
	<-readDone

	return commandError(ctx, cmd, waitErr)
}

// commandError turns the result of cmd.Wait into the error returned by the runner
func commandError(ctx context.Context, cmd *exec.Cmd, err error) error {
	if ctxErr := ctx.Err(); ctxErr != nil && err != nil {
		return fmt.Errorf("command interrupted: %w", ctxErr)
	}
	if errors.Is(err, exec.ErrWaitDelay) {
		// The command succeeded, but left a background process holding its output
		return nil
	}
	if cmd.ProcessState != nil {
		if exitCode := cmd.ProcessState.ExitCode(); exitCode > 0 {
			return fmt.Errorf("command exited with code %d", exitCode)
		}
	}
	return err
}

func prepareCmd(cmd *exec.Cmd) {
	if _, keepTerminal := terminalCmds.LoadAndDelete(cmd); !keepTerminal {
		setProcessGroup(cmd)
	}
	if cmd.WaitDelay == 0 {
		cmd.WaitDelay = waitDelay
	}
	if cmd.Cancel != nil {
		// Created with exec.CommandContext: by default only the direct child gets killed
		cmd.Cancel = func() error {
			killProcessGroup(cmd)
			return nil
		}
	}
}

// terminalCmds are the commands that stay in Polo's process group (see AllowTerminal)
var terminalCmds sync.Map

// AllowTerminal keeps cmd in Polo's process group, so it can prompt on Polo's terminal
// (git asking for credentials). Killing it then kills that process only.
func AllowTerminal(cmd *exec.Cmd) {
	terminalCmds.Store(cmd, struct{}{})
}

var running = struct {
	sync.Mutex
	cmds map[*exec.Cmd]struct{}
}{cmds: map[*exec.Cmd]struct{}{}}

// ErrShuttingDown is returned for commands asked to run once Polo is shutting down
var ErrShuttingDown = errors.New("not running the command: Polo is shutting down")

var shuttingDown atomic.Bool

func track(cmd *exec.Cmd) {
	running.Lock()
	defer running.Unlock()
	running.cmds[cmd] = struct{}{}
	if shuttingDown.Load() {
		// Started while KillRunning was running: it must not outlive Polo either
		killProcessGroup(cmd)
	}
}

func untrack(cmd *exec.Cmd) {
	running.Lock()
	defer running.Unlock()
	delete(running.cmds, cmd)
}

// KillRunning kills every command being executed by a runner, and what they started,
// and refuses to start new ones from then on. Commands run in process groups of
// their own, so they don't receive the signals sent to Polo: call this when shutting down.
func KillRunning() int {
	running.Lock()
	defer running.Unlock()
	shuttingDown.Store(true)
	for cmd := range running.cmds {
		killProcessGroup(cmd)
	}
	return len(running.cmds)
}

type StdLine struct {
	Type StdType
	Line string
}

type StdType string

const StdTypeOut StdType = "stdout"
const StdTypeErr StdType = "stderr"
