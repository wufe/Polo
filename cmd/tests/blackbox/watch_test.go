//go:build !windows

package blackbox

import (
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/wufe/polo/internal/polotest"
)

func TestWatchedBranchesAreRebuiltAndHotSwapped(t *testing.T) {
	t.Parallel()
	e := startEnv(t, envOptions{
		prepare: func(repo *polotest.Repository) {
			repo.Commit("dev", "Dev branch", map[string]string{"dev.txt": "1"})
		},
		apps: func(remote string) []polotest.App {
			return []polotest.App{{Name: "app", Remote: remote, IsDefault: true,
				Extra: "fetch:\n  interval: 1\nbranches:\n  - test: ^dev$\n    watch: true"}}
		},
	})

	// A watched branch starts on its own
	var first object
	polotest.Eventually(t, 60*time.Second, "the watched branch to start", func() bool {
		first = e.sessionByCheckout("dev")
		return first != nil && first["status"] == "started"
	})
	firstUUID := first["uuid"].(string)
	client := e.polo.Client()
	e.polo.Do(client, http.MethodPost, "/_polo_/api/session/"+firstUUID+"/track", nil)
	if got := decodeEcho(t, e.polo.Do(client, http.MethodGet, "/echo", nil)); got.Label != first["alias"] {
		t.Fatalf("served by %q", got.Label)
	}

	// A new commit builds a new session, which replaces the first one once started
	newCommit := e.repo.Commit("dev", "Dev, second commit", map[string]string{"dev.txt": "2"})
	var second object
	polotest.Eventually(t, 90*time.Second, "the new commit to replace the session", func() bool {
		for _, s := range e.aliveSessions() {
			if s["checkout"] == "dev" && s["commitID"] == newCommit && s["status"] == "started" {
				second = s
			}
		}
		if second == nil {
			return false
		}
		old := e.sessionStatus(firstUUID)
		return old != nil && old["replacedBy"] == second["uuid"]
	})
	old := e.waitForStatus(firstUUID, "stopped")
	if old["replacedBy"] != second["uuid"] {
		t.Fatalf("old session status = %v", old)
	}
	// The cookie of the replaced session leads to the new one
	if got := decodeEcho(t, e.polo.Do(client, http.MethodGet, "/echo", nil)); got.Label != second["alias"] {
		t.Fatalf("after the swap, served by %q instead of %q", got.Label, second["alias"])
	}
	if len(e.aliveSessions()) != 1 {
		t.Fatalf("alive sessions = %v", e.aliveSessions())
	}
}

func TestStoppedWatchedBranchesAreNotRebuiltUntilANewCommit(t *testing.T) {
	t.Parallel()
	e := startEnv(t, envOptions{
		prepare: func(repo *polotest.Repository) {
			repo.Commit("dev", "Dev branch", map[string]string{"dev.txt": "1"})
		},
		apps: func(remote string) []polotest.App {
			return []polotest.App{{Name: "app", Remote: remote, IsDefault: true,
				Extra: "fetch:\n  interval: 1\nbranches:\n  - test: ^dev$\n    watch: true"}}
		},
	})
	var first object
	polotest.Eventually(t, 60*time.Second, "the watched branch to start", func() bool {
		first = e.sessionByCheckout("dev")
		return first != nil && first["status"] == "started"
	})
	uuid := first["uuid"].(string)
	e.polo.Do(nil, http.MethodDelete, "/_polo_/api/session/"+uuid, nil)
	e.waitForStatus(uuid, "stopped")

	// Several fetches later, it is still stopped
	time.Sleep(4 * time.Second)
	if s := e.sessionByCheckout("dev"); s != nil {
		t.Fatalf("a stopped watched branch was rebuilt without a new commit: %v", s)
	}

	newCommit := e.repo.Commit("dev", "Dev, second commit", map[string]string{"dev.txt": "2"})
	polotest.Eventually(t, 60*time.Second, "the new commit to be built", func() bool {
		s := e.sessionByCheckout("dev")
		return s != nil && s["commitID"] == newCommit
	})
}

// recycle.replace: stop_first stops the running session right before its replacement starts
// its server (after the build, during which the old one still serves): an application that
// cannot run twice at once never does, even with max_concurrent_sessions: 1
func TestStopFirstReplacesWithoutOverlap(t *testing.T) {
	t.Parallel()
	fixedSince(t, "recycle.replace is new in v2")
	instance := filepath.Join(t.TempDir(), "instance.pid")
	e := startEnv(t, envOptions{
		prepare: func(repo *polotest.Repository) {
			repo.Commit("dev", "Dev branch", map[string]string{"dev.txt": "1"})
		},
		apps: func(remote string) []polotest.App {
			return []polotest.App{{Name: "app", Remote: remote, IsDefault: true,
				// Like an application owning its data: it refuses to run next to another instance
				TestappFlags:        "-single " + instance,
				ExtraCommands:       []string{"sleep 2"},
				StartHealthchecking: true,
				Extra:               "max_concurrent_sessions: 1\nrecycle:\n  replace: stop_first\nfetch:\n  interval: 1\nbranches:\n  - test: ^dev$\n    watch: true"}}
		},
	})
	var first object
	polotest.Eventually(t, 60*time.Second, "the watched branch to start", func() bool {
		first = e.sessionByCheckout("dev")
		return first != nil && first["status"] == "started"
	})
	firstUUID := first["uuid"].(string)

	// The replacement builds while the old session serves
	newCommit := e.repo.Commit("dev", "Dev, second commit", map[string]string{"dev.txt": "2"})
	var second object
	polotest.Eventually(t, 60*time.Second, "the replacement to be building", func() bool {
		for _, s := range e.aliveSessions() {
			if s["checkout"] == "dev" && s["commitID"] == newCommit {
				second = s
			}
		}
		return second != nil
	})
	if old := e.sessionStatus(firstUUID); old == nil || old["status"] != "started" {
		t.Fatalf("the old session stopped before the build of its replacement: %v", old)
	}
	secondUUID := second["uuid"].(string)
	e.waitForStatus(secondUUID, "started")
	old := e.sessionStatus(firstUUID)
	if old["status"] != "stopped" || old["replacedBy"] != secondUUID || old["killReason"] != "replaced" {
		t.Fatalf("old session = %v", old)
	}
	assertInOrder(t, strings.Join(e.sessionLogs(secondUUID), "\n"), []string{
		"build: done",
		"Stopping session " + firstUUID + ", which this one replaces",
		"Session " + firstUUID + " stopped",
		"-single " + instance,
	})
	if alive := e.aliveSessions(); len(alive) != 1 || alive[0]["uuid"] != secondUUID {
		t.Fatalf("alive sessions = %v", alive)
	}
}

// A watched branch starts with Polo, not one fetch.interval later: until then nothing served it
// (visitors of a public main branch got the sign-in page). A restart resumes it and starts no
// second session next to it.
func TestWatchedBranchesStartWithPolo(t *testing.T) {
	t.Parallel()
	fixedSince(t, "watched branches waited for the first fetch.interval")
	e := startEnv(t, envOptions{
		prepare: func(repo *polotest.Repository) {
			repo.Commit("dev", "Dev branch", map[string]string{"dev.txt": "1"})
		},
		apps: func(remote string) []polotest.App {
			// The test application outlives Polo (see survivingApps): the restart resumes it
			return []polotest.App{{Name: "app", Remote: remote, IsDefault: true, TestappFlags: fmt.Sprintf("-ppid %d", os.Getpid()),
				Extra: "fetch:\n  interval: 600\nbranches:\n  - test: ^dev$\n    watch: true"}}
		},
	})
	var first object
	polotest.Eventually(t, 30*time.Second, "the watched branch to start with Polo", func() bool {
		first = e.sessionByCheckout("dev")
		return first != nil
	})
	uuid := first["uuid"].(string)
	e.waitForStatus(uuid, "started")

	e.polo.Restart()
	e.waitForApp("app")
	e.waitForStatus(uuid, "started")
	time.Sleep(3 * time.Second)
	if alive := e.aliveSessions(); len(alive) != 1 || alive[0]["uuid"] != uuid {
		t.Fatalf("after a restart, alive sessions = %v", alive)
	}
}
