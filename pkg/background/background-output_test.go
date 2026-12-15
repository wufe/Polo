//go:build !windows

package background

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/wufe/polo/pkg/execution"
)

// The shell around a fire_and_forget command writes its exit code, which Polo reads when it is
// not the parent of the process any more (after a restart)
func TestBackgroundCommandsWriteTheirExitCode(t *testing.T) {
	for command, want := range map[string]string{
		"exit 0":                "exit status 0",
		"echo out; exit 3":      "exit status 3",
		"kill -KILL $$":         "exit status 137 (SIGKILL)",
		"sh -c 'kill -TERM $$'": "exit status 143 (SIGTERM)",
		"printf '%s' \"$HOME\"": "exit status 0",
	} {
		logPath := filepath.Join(t.TempDir(), "uuid-0.log")
		_, exited, err := execution.StartBackground(backgroundCommand(command, execution.StatusPath(logPath)), logPath)
		if err != nil {
			t.Fatal(err)
		}
		// The shell around exits with it
		if status := execution.StatusOfWait(<-exited); status.String() != want {
			t.Errorf("%s: its shell ended with %s, want %s", command, status, want)
		}
		if status := execution.ReadExitStatus(execution.StatusPath(logPath)); status.String() != want {
			t.Errorf("%s: wrote %s, want %s", command, status, want)
		}
	}
}

// The files of the processes of sessions not alive any more go once untouched for an hour; those
// of alive sessions stay, and the recent ones (a process being started)
func TestSweepBackgroundOutputs(t *testing.T) {
	sessions := t.TempDir()
	folder := filepath.Join(sessions, "app", ".polo-background")
	os.MkdirAll(folder, 0755)
	alive := "11111111-1111-1111-1111-111111111111"
	dead := "22222222-2222-2222-2222-222222222222"
	recent := "33333333-3333-3333-3333-333333333333"
	old := time.Now().Add(-2 * time.Hour)
	files := map[string]bool{
		alive + "-0.log": true, alive + "-0.log.1": true,
		dead + "-0.log": false, dead + "-0.log.1": false, dead + "-0.status": false, dead + "-1.log": false,
		recent + "-0.log": true,
	}
	for name := range files {
		path := filepath.Join(folder, name)
		os.WriteFile(path, []byte("x"), 0644)
		if name[:36] != recent {
			os.Chtimes(path, old, old)
		}
	}
	removed := SweepBackgroundOutputs(sessions, map[string]bool{alive: true}, time.Now())
	if removed != 4 {
		t.Errorf("removed %d files, want 4", removed)
	}
	for name, kept := range files {
		_, err := os.Stat(filepath.Join(folder, name))
		if (err == nil) != kept {
			t.Errorf("%s: kept %v, want %v", name, err == nil, kept)
		}
	}
}
