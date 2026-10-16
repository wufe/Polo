//go:build !windows

package execution

import (
	"context"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestBackgroundProcessesWriteToTheirLogAndStopWithTheirChildren(t *testing.T) {
	logPath := filepath.Join(t.TempDir(), "bg.log")
	pid, exited, err := StartBackground(exec.Command("/bin/sh", "-c", "echo started; sleep 30 & wait"), logPath)
	if err != nil {
		t.Fatal(err)
	}
	if !ProcessTreeAlive(pid) {
		t.Fatal("not running")
	}

	var mutex sync.Mutex
	var output strings.Builder
	ctx, cancel := context.WithCancel(context.Background())
	followed := make(chan struct{})
	go func() {
		defer close(followed)
		Follow(ctx, logPath, 0, func(b []byte) {
			mutex.Lock()
			defer mutex.Unlock()
			output.Write(b)
		})
	}()
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		mutex.Lock()
		done := strings.Contains(output.String(), "started")
		mutex.Unlock()
		if done {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	cancel()
	<-followed
	if !strings.Contains(output.String(), "started") {
		t.Fatalf("output = %q", output.String())
	}

	// The shell and its sleep go together
	KillProcessTree(pid, time.Second)
	select {
	case <-exited:
	case <-time.After(3 * time.Second):
		t.Fatal("did not exit")
	}
	if ProcessTreeAlive(pid) {
		t.Fatal("a process of the group survived")
	}
}

func TestFollowStartsFromTheOffset(t *testing.T) {
	logPath := filepath.Join(t.TempDir(), "bg.log")
	_, exited, err := StartBackground(exec.Command("/bin/sh", "-c", "printf 'before\\nafter\\n'"), logPath)
	if err != nil {
		t.Fatal(err)
	}
	<-exited
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	var output strings.Builder
	offset := Follow(ctx, logPath, int64(len("before\n")), func(b []byte) { output.Write(b) })
	if output.String() != "after\n" || offset != int64(len("before\nafter\n")) {
		t.Fatalf("output = %q, offset %d", output.String(), offset)
	}
}
