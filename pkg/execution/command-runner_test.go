//go:build !windows

package execution

import (
	"context"
	"errors"
	"os/exec"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"
)

type recordedLines struct {
	sync.Mutex
	lines []StdLine
}

func (r *recordedLines) callback(line *StdLine) {
	r.Lock()
	defer r.Unlock()
	r.lines = append(r.lines, *line)
}

func (r *recordedLines) get(stdType StdType) []string {
	r.Lock()
	defer r.Unlock()
	ret := []string{}
	for _, l := range r.lines {
		if l.Type == stdType {
			ret = append(ret, l.Line)
		}
	}
	return ret
}

func shell(ctx context.Context, script string) *exec.Cmd {
	return exec.CommandContext(ctx, "/bin/sh", "-c", script)
}

// runWithin fails the test if f does not return within d
func runWithin(t *testing.T, d time.Duration, f func() error) error {
	t.Helper()
	result := make(chan error, 1)
	go func() { result <- f() }()
	select {
	case err := <-result:
		return err
	case <-time.After(d):
		t.Fatalf("did not return within %s", d)
		return nil
	}
}

func processIsAlive(pid int) bool {
	return syscall.Kill(pid, 0) == nil
}

func TestExecCmdsCollectsStdoutAndStderr(t *testing.T) {
	var rec recordedLines
	err := NewCommandRunner().ExecCmds(context.Background(), rec.callback,
		shell(context.Background(), "echo one; echo two 1>&2; printf 'three'"))
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if got := strings.Join(rec.get(StdTypeOut), ","); got != "one,three" {
		t.Errorf("stdout = %q", got)
	}
	if got := strings.Join(rec.get(StdTypeErr), ","); got != "two" {
		t.Errorf("stderr = %q", got)
	}
}

func TestExecCmdsReportsExitCode(t *testing.T) {
	err := NewCommandRunner().ExecCmds(context.Background(), nil, shell(context.Background(), "exit 3"))
	if err == nil || err.Error() != "command exited with code 3" {
		t.Fatalf("err = %v", err)
	}
}

// Regression: cancelling the context used to deadlock the runner (C1)
func TestExecCmdsReturnsWhenContextIsCancelled(t *testing.T) {
	for i := 0; i < 5; i++ {
		ctx, cancel := context.WithCancel(context.Background())
		time.AfterFunc(200*time.Millisecond, cancel)
		err := runWithin(t, 3*time.Second, func() error {
			return NewCommandRunner().ExecCmds(ctx, nil, shell(ctx, "sleep 5"))
		})
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("err = %v, want context.Canceled", err)
		}
	}
}

// The command was built without a context: the runner still honours its own
func TestExecCmdsCancelsCommandsBuiltWithoutContext(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
	defer cancel()
	err := runWithin(t, 3*time.Second, func() error {
		return NewCommandRunner().ExecCmds(ctx, nil, exec.Command("sleep", "5"))
	})
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("err = %v, want context.DeadlineExceeded", err)
	}
}

func TestExecCmdsKillsTheWholeProcessGroup(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	var rec recordedLines
	pids := make(chan int, 1)
	err := runWithin(t, 3*time.Second, func() error {
		return NewCommandRunner().ExecCmds(ctx, func(line *StdLine) {
			rec.callback(line)
			if pid, err := strconv.Atoi(line.Line); err == nil {
				pids <- pid
				cancel()
			}
		}, shell(ctx, "sleep 30 & echo $!; wait"))
	})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("err = %v", err)
	}
	pid := <-pids
	deadline := time.Now().Add(time.Second)
	for processIsAlive(pid) && time.Now().Before(deadline) {
		time.Sleep(20 * time.Millisecond)
	}
	if processIsAlive(pid) {
		syscall.Kill(pid, syscall.SIGKILL)
		t.Fatalf("background process %d survived the cancellation", pid)
	}
}

// A background process keeps the output pipes open: the runner must not wait for it
func TestExecCmdsDoesNotWaitForBackgroundProcesses(t *testing.T) {
	var rec recordedLines
	err := runWithin(t, waitDelay+3*time.Second, func() error {
		return NewCommandRunner().ExecCmds(context.Background(), rec.callback,
			shell(context.Background(), "sleep 30 & echo $!"))
	})
	if err != nil {
		t.Fatalf("err = %v", err)
	}
	lines := rec.get(StdTypeOut)
	if len(lines) == 1 {
		if pid, err := strconv.Atoi(lines[0]); err == nil {
			syscall.Kill(pid, syscall.SIGKILL)
		}
	}
}

func TestExecCmdsHandlesLinesLongerThan64KiB(t *testing.T) {
	var rec recordedLines
	err := NewCommandRunner().ExecCmds(context.Background(), rec.callback,
		shell(context.Background(), "head -c 200000 /dev/zero | tr '\\0' 'a'; echo; echo after"))
	if err != nil {
		t.Fatalf("err = %v", err)
	}
	lines := rec.get(StdTypeOut)
	if len(lines) != 2 || len(lines[0]) != 200000 || lines[1] != "after" {
		t.Fatalf("got %d lines, first one %d bytes", len(lines), len(lines[0]))
	}
}

func TestExecCmdsPipesCommands(t *testing.T) {
	var rec recordedLines
	err := NewCommandRunner().ExecCmds(context.Background(), rec.callback,
		exec.Command("printf", "a\\nb\\nc\\n"),
		exec.Command("wc", "-l"))
	if err != nil {
		t.Fatalf("err = %v", err)
	}
	if got := rec.get(StdTypeOut); len(got) != 1 || strings.TrimSpace(got[0]) != "3" {
		t.Fatalf("stdout = %q", got)
	}
}

func TestExecCmdsReportsStartErrors(t *testing.T) {
	err := NewCommandRunner().ExecCmds(context.Background(), nil, exec.Command("/nonexistent/binary"))
	if err == nil {
		t.Fatal("expected an error")
	}
}

func TestExecPTYStreamsOutputAndReportsExitCode(t *testing.T) {
	var mutex sync.Mutex
	var output strings.Builder
	err := runWithin(t, 5*time.Second, func() error {
		return NewCommandRunner().ExecPTY(context.Background(), shell(context.Background(), "echo hello; exit 2"), func(b []byte) {
			mutex.Lock()
			defer mutex.Unlock()
			output.Write(b)
		})
	})
	if err == nil || err.Error() != "command exited with code 2" {
		t.Fatalf("err = %v", err)
	}
	mutex.Lock()
	defer mutex.Unlock()
	if !strings.Contains(output.String(), "hello") {
		t.Fatalf("output = %q", output.String())
	}
}

func TestExecPTYReturnsWhenContextIsCancelled(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	time.AfterFunc(200*time.Millisecond, cancel)
	err := runWithin(t, 3*time.Second, func() error {
		return NewCommandRunner().ExecPTY(ctx, shell(ctx, "sleep 30"), nil)
	})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("err = %v", err)
	}
}

func TestExecPTYDoesNotWaitForBackgroundProcesses(t *testing.T) {
	err := runWithin(t, waitDelay+3*time.Second, func() error {
		return NewCommandRunner().ExecPTY(context.Background(), shell(context.Background(), "nohup sleep 30 >/dev/null 2>&1 & exit 0"), nil)
	})
	if err != nil {
		t.Fatalf("err = %v", err)
	}
}

func TestKillAllKillsRunningCommandsAndRefusesNewOnes(t *testing.T) {
	runner := NewCommandRunner()
	started := make(chan struct{})
	result := make(chan error, 1)
	go func() {
		result <- runner.ExecCmds(context.Background(), func(*StdLine) { close(started) },
			shell(context.Background(), "echo started; sleep 30"))
	}()
	<-started
	if killed := runner.KillAll(); killed != 1 {
		t.Fatalf("KillAll killed %d commands", killed)
	}
	select {
	case err := <-result:
		if err == nil {
			t.Fatal("a killed command reported success")
		}
	case <-time.After(3 * time.Second):
		t.Fatal("the command survived KillAll")
	}
	if err := runner.ExecCmds(context.Background(), nil, exec.Command("true")); !errors.Is(err, ErrShuttingDown) {
		t.Fatalf("after KillAll: %v", err)
	}
	// Another runner is not affected
	if err := NewCommandRunner().ExecCmds(context.Background(), nil, exec.Command("true")); err != nil {
		t.Fatalf("another runner: %v", err)
	}
}
