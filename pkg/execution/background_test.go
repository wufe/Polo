//go:build !windows

package execution

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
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

// The file starts over once past the size, the part before kept in RotatedPath, and nothing read
// twice nor skipped (the process writes in bursts here: what it writes during a rotation, a few
// microseconds, could be lost, see TD-014)
func TestFollowRotatingStartsTheFileOver(t *testing.T) {
	logPath := filepath.Join(t.TempDir(), "bg.log")
	script := "for i in 1 2 3 4; do seq $((i*1000)) $((i*1000+299)); sleep 0.5; done"
	_, exited, err := StartBackground(exec.Command("/bin/sh", "-c", script), logPath)
	if err != nil {
		t.Fatal(err)
	}
	var output strings.Builder
	ctx, cancel := context.WithCancel(context.Background())
	followed := make(chan struct{})
	go func() {
		defer close(followed)
		FollowRotating(ctx, logPath, 0, func() int64 { return 1024 }, func(b []byte) { output.Write(b) })
	}()
	<-exited
	time.Sleep(3 * followInterval)
	cancel()
	<-followed

	want := []string{}
	for i := 1; i <= 4; i++ {
		for n := i * 1000; n <= i*1000+299; n++ {
			want = append(want, strconv.Itoa(n))
		}
	}
	if got := strings.Fields(output.String()); strings.Join(got, ",") != strings.Join(want, ",") {
		t.Fatalf("followed %d lines, want %d: %v…", len(got), len(want), got[:min(len(got), 10)])
	}
	if info, err := os.Stat(logPath); err != nil || info.Size() > 1024 {
		t.Fatalf("the file did not start over: %v %v", info, err)
	}
	previous, err := os.ReadFile(RotatedPath(logPath))
	if err != nil || !strings.HasPrefix(string(previous), "4000\n") {
		t.Fatalf("the part before is %q (%v), want the last burst", previous, err)
	}
	if tail := Tail(logPath, 3); strings.Join(tail, ",") != "4297,4298,4299" {
		t.Fatalf("Tail = %v", tail)
	}
}

func TestTailReadsThePartBeforeTheRotation(t *testing.T) {
	logPath := filepath.Join(t.TempDir(), "bg.log")
	os.WriteFile(RotatedPath(logPath), []byte("a\nb\r\nc\n"), 0644)
	os.WriteFile(logPath, []byte("d\ne\n"), 0644)
	for n, want := range map[int]string{1: "e", 2: "d,e", 4: "b,c,d,e", 10: "a,b,c,d,e"} {
		if got := strings.Join(Tail(logPath, n), ","); got != want {
			t.Errorf("Tail(%d) = %q, want %q", n, got, want)
		}
	}
	if got := Tail(filepath.Join(t.TempDir(), "none.log"), 5); got != nil {
		t.Errorf("Tail of nothing = %v", got)
	}
	os.WriteFile(logPath, []byte(strings.Repeat("x", maxTailLine+10)+"\n"), 0644)
	if got := Tail(logPath, 1); len(got) != 1 || !strings.HasSuffix(got[0], "…") || len(got[0]) > maxTailLine+len("…") {
		t.Errorf("a long line is not cut: %d bytes", len(got[0]))
	}
}

func TestExitStatuses(t *testing.T) {
	run := func(script string) ExitStatus {
		_, exited, err := StartBackground(exec.Command("/bin/sh", "-c", script), filepath.Join(t.TempDir(), "bg.log"))
		if err != nil {
			t.Fatal(err)
		}
		return StatusOfWait(<-exited)
	}
	for script, want := range map[string]string{"exit 0": "exit status 0", "exit 3": "exit status 3", "kill -KILL $$": "killed by SIGKILL"} {
		if got := run(script); got.String() != want {
			t.Errorf("%s: %s, want %s", script, got, want)
		}
	}
	if status := run("exit 0"); status.Failed() {
		t.Error("exit 0 failed")
	}
	if status := run("kill -TERM $$"); !status.Failed() || status.Signal != "SIGTERM" {
		t.Errorf("killed: %+v", status)
	}

	statusPath := StatusPath(filepath.Join(t.TempDir(), "bg.log"))
	if status := ReadExitStatus(statusPath); status.Known || !status.Failed() || status.String() != "exit status unknown" {
		t.Errorf("no file: %+v", status)
	}
	os.WriteFile(statusPath, []byte("137\n"), 0644)
	if status := ReadExitStatus(statusPath); status.String() != "exit status 137 (SIGKILL)" {
		t.Errorf("137: %s", status)
	}
}

func TestTheProcessesOfAGroupAreListed(t *testing.T) {
	logPath := filepath.Join(t.TempDir(), "bg.log")
	pid, _, err := StartBackground(exec.Command("/bin/sh", "-c", "sleep 31 & wait"), logPath)
	if err != nil {
		t.Fatal(err)
	}
	defer KillProcessTree(pid, time.Second)
	var processes []GroupProcess
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		processes = GroupProcesses(pid)
		if len(processes) == 2 {
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	found := false
	for _, process := range processes {
		if process.Command == "sleep 31" && process.PID != pid && process.Elapsed != "" && process.CPU != "" {
			found = true
		}
	}
	if !found || len(processes) != 2 || !strings.HasPrefix(processes[0].String(), "pid ") {
		t.Fatalf("listed %v", processes)
	}
	if GroupProcesses(1<<22) != nil {
		t.Fatal("listed a group nobody has")
	}
}
