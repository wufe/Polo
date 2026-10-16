//go:build !windows

package blackbox

import (
	"net/http"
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
