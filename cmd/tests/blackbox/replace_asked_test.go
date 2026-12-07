//go:build !windows

package blackbox

import (
	"net/http"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/wufe/polo/internal/polotest"
)

// The watch replaces the running session of a branch when a new commit comes (a branch with a
// session alive is watched), but it builds a commit once: when its session is stopped while it
// builds (from the manager), a session asked for at that commit is the only one to come. It has to
// replace the running session of the branch too, or it starts next to it (dev.verve.bminds.io,
// 2026-12-07: two Postgres servers on one data folder).

// askedForAfterAStop makes a new commit on dev, stops the session the watch builds for it, then
// asks for a session of dev: the one of that commit
func (e *env) askedForAfterAStop() (commit string, uuid string) {
	e.t.Helper()
	commit = e.repo.Commit("dev", "Dev, second commit", map[string]string{"dev.txt": "2"})
	var watched object
	polotest.Eventually(e.t, 30*time.Second, "the watch to build the new commit", func() bool {
		for _, s := range e.aliveSessions() {
			if s["commitID"] == commit {
				watched = s
			}
		}
		return watched != nil
	})
	if watched["status"] != "starting" {
		e.t.Fatalf("the session of the new commit is not building: %v", watched)
	}
	e.polo.Do(nil, http.MethodDelete, "/_polo_/api/session/"+watched["uuid"].(string), nil, e.auth...)
	e.waitForStatus(watched["uuid"].(string), "stopped")
	asked := e.createSession("dev", "app")
	if asked["commitID"] != commit || asked["uuid"] == watched["uuid"] {
		e.t.Fatalf("asked for dev, got %v", asked)
	}
	return commit, asked["uuid"].(string)
}

// replaceApp is an application whose dev branch is built on request (not watched), that refuses to
// run next to another instance of itself, and builds slowly enough to be stopped meanwhile
func replaceApp(instance string, replace string) func(remote string) []polotest.App {
	return func(remote string) []polotest.App {
		extra := "fetch:\n  interval: 1"
		if replace != "" {
			extra = "max_concurrent_sessions: 1\nrecycle:\n  replace: " + replace + "\n" + extra
		}
		flags := ""
		if instance != "" {
			flags = "-single " + instance
		}
		return []polotest.App{{Name: "app", Remote: remote, IsDefault: true,
			TestappFlags: flags, ExtraCommands: []string{"sleep 4"}, StartHealthchecking: true, Extra: extra}}
	}
}

func devBranch(repo *polotest.Repository) {
	repo.Commit("dev", "Dev branch", map[string]string{"dev.txt": "1"})
}

// With recycle.replace: stop_first, a session asked for stops the running session of its branch
// right before it serves, as the watch's does
func TestStopFirstReplacesTheRunningSessionOfASessionAskedFor(t *testing.T) {
	t.Parallel()
	fixedSince(t, "a session asked for started next to the running one of its branch")
	instance := filepath.Join(t.TempDir(), "instance.pid")
	e := startEnv(t, envOptions{prepare: devBranch, apps: replaceApp(instance, "stop_first")})
	first := e.createSession("dev", "app")["uuid"].(string)
	e.waitForStatus(first, "started")

	_, second := e.askedForAfterAStop()
	e.waitForStatus(second, "started")
	if old := e.sessionStatus(first); old["status"] != "stopped" || old["replacedBy"] != second || old["killReason"] != "replaced" {
		t.Fatalf("old session = %v", old)
	}
	assertInOrder(t, strings.Join(e.sessionLogs(second), "\n"), []string{
		"build: done",
		"Stopping session " + first + ", which this one replaces",
		"Session " + first + " stopped",
		"-single " + instance,
	})
	if alive := e.aliveSessions(); len(alive) != 1 || alive[0]["uuid"] != second {
		t.Fatalf("alive sessions = %v", alive)
	}
}

// With recycle.replace: confirm, a session asked for waits, built, for a builder to switch to it,
// as the watch's does
func TestConfirmHoldsASessionAskedFor(t *testing.T) {
	t.Parallel()
	fixedSince(t, "a session asked for started next to the running one of its branch")
	instance := filepath.Join(t.TempDir(), "instance.pid")
	e := startEnv(t, envOptions{prepare: devBranch, apps: replaceApp(instance, "confirm")})
	first := e.createSession("dev", "app")["uuid"].(string)
	e.waitForStatus(first, "started")

	commit, second := e.askedForAfterAStop()
	if held := e.heldSession(commit)["uuid"]; held != second {
		t.Fatalf("held session %v, asked for %s", held, second)
	}
	if s := e.sessionStatus(first); s["status"] != "started" || s["pendingReplacement"] != second {
		t.Fatalf("old session while the new one waits = %v", s)
	}
	if status := e.confirm(second); status != http.StatusOK {
		t.Fatalf("confirming: %d", status)
	}
	e.waitForStatus(second, "started")
	if s := e.sessionStatus(first); s["status"] != "stopped" || s["replacedBy"] != second {
		t.Fatalf("old session after the switch = %v", s)
	}
}

// With recycle.replace: overlap (the default), a session asked for starts next to the running
// session of its branch, as it always did: nothing stops the old one
func TestASessionAskedForRunsNextToTheRunningOneWithOverlap(t *testing.T) {
	t.Parallel()
	// v1 starts it next to the old one too, but the clean of the stopped session deletes the folder
	// of their commit under it (66a29eb)
	fixedSince(t, "a session asked for at the commit of a stopped one lost its folder to the stopped one's clean")
	e := startEnv(t, envOptions{prepare: devBranch, apps: replaceApp("", "")})
	first := e.createSession("dev", "app")["uuid"].(string)
	e.waitForStatus(first, "started")

	_, second := e.askedForAfterAStop()
	e.waitForStatus(second, "started")
	time.Sleep(2 * time.Second)
	if s := e.sessionStatus(first); s["status"] != "started" {
		t.Fatalf("the running session of the branch = %v", s)
	}
	if alive := e.aliveSessions(); len(alive) != 2 {
		t.Fatalf("alive sessions = %v", alive)
	}
}
