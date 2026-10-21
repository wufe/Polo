//go:build !windows

package blackbox

import (
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/wufe/polo/internal/polotest"
)

// heldSession waits for the session of commit to be built and waiting for a confirmation
func (e *env) heldSession(commit string) object {
	e.t.Helper()
	var held object
	polotest.Eventually(e.t, 60*time.Second, "the session of "+commit[:7]+" to wait for a confirmation", func() bool {
		held = nil
		for _, s := range e.aliveSessions() {
			if s["commitID"] == commit && s["awaitingConfirmation"] == true {
				held = s
			}
		}
		return held != nil
	})
	return held
}

func (e *env) confirm(uuid string, headers ...string) int {
	e.t.Helper()
	return e.polo.Do(nil, http.MethodPost, "/_polo_/api/session/"+uuid+"/confirm", nil, append(e.auth, headers...)...).StatusCode
}

// recycle.replace: confirm is stop_first waiting for a builder: a new commit builds, then waits
// (the old session serves) until somebody switches to it; a restart waits again, a newer commit
// takes its place, and with nothing left to replace it starts by itself
func TestConfirmHoldsTheNewCommitUntilTheSwitch(t *testing.T) {
	t.Parallel()
	fixedSince(t, "recycle.replace: confirm is new in v2")
	instance := filepath.Join(t.TempDir(), "instance.pid")
	e := startEnv(t, envOptions{apps: func(remote string) []polotest.App {
		return []polotest.App{{Name: "app", Remote: remote, IsDefault: true,
			// One instance at a time (like ibis on its vault), and it outlives Polo's restart
			TestappFlags:        fmt.Sprintf("-single %s -ppid %d", instance, os.Getpid()),
			StartHealthchecking: true,
			Extra:               "max_concurrent_sessions: 1\nrecycle:\n  replace: confirm\n" + watchedMain}}
	}})
	first := e.startedSession("main", "")
	a := first["uuid"].(string)
	servedBy := func() string {
		t.Helper()
		return decodeEcho(t, e.polo.Get("/echo")).Label
	}

	// Built, the new commit waits: the old session keeps serving and knows it is waited on
	commit := e.repo.Commit("main", "Second commit", map[string]string{"second.txt": "2"})
	b := e.heldSession(commit)["uuid"].(string)
	time.Sleep(3 * time.Second) // it does not start by itself
	if s := e.sessionStatus(b); s["status"] != "starting" || s["awaitingConfirmation"] != true {
		t.Fatalf("held session = %v", s)
	}
	if s := e.sessionStatus(a); s["status"] != "started" || s["pendingReplacement"] != b {
		t.Fatalf("old session = %v", s)
	}
	if label := servedBy(); label != first["alias"] {
		t.Fatalf("served by %q while the new commit waits", label)
	}
	mustContain(t, "the held session's log", strings.Join(e.sessionLogs(b), "\n"), "build: done", "Built: waiting for a builder to switch to it")

	// A restart waits again: the old session resumes, the held one builds nothing more
	e.polo.Restart()
	e.waitForApp("app")
	e.waitForStatus(a, "started")
	time.Sleep(3 * time.Second)
	if s := e.sessionStatus(b); s == nil || s["status"] != "starting" || s["awaitingConfirmation"] != true {
		t.Fatalf("held session after a restart = %v", s)
	}
	if s := e.sessionStatus(a); s["pendingReplacement"] != b {
		t.Fatalf("old session after a restart = %v", s)
	}
	if alive := e.aliveSessions(); len(alive) != 2 {
		t.Fatalf("alive sessions after a restart: %v", alive)
	}
	if label := servedBy(); label != first["alias"] {
		t.Fatalf("served by %q after a restart", label)
	}

	// A newer commit takes the place of the held one
	newer := e.repo.Commit("main", "Third commit", map[string]string{"third.txt": "3"})
	c := e.heldSession(newer)["uuid"].(string)
	e.waitForStatus(b, "stopped")
	if s := e.sessionStatus(a); s["status"] != "started" || s["pendingReplacement"] != c {
		t.Fatalf("old session with a newer commit waiting = %v", s)
	}
	for uuid, want := range map[string]int{b: http.StatusConflict, a: http.StatusConflict, "00000000-0000-0000-0000-000000000000": http.StatusNotFound} {
		if status := e.confirm(uuid); status != want {
			t.Fatalf("confirming %s: %d, want %d", uuid, status, want)
		}
	}

	// The switch: the old session stops, then the new one starts serving
	if status := e.confirm(c); status != http.StatusOK {
		t.Fatalf("confirming: %d", status)
	}
	e.waitForStatus(c, "started")
	if s := e.sessionStatus(a); s["status"] != "stopped" || s["replacedBy"] != c || s["killReason"] != "replaced" {
		t.Fatalf("old session after the switch = %v", s)
	}
	assertInOrder(t, strings.Join(e.sessionLogs(c), "\n"), []string{
		"build: done",
		"Built: waiting for a builder to switch to it",
		"Switching to this session: confirmed",
		"Stopping session " + a + ", which this one replaces",
		"Session " + a + " stopped",
		"-single " + instance,
	})
	if label, alias := servedBy(), e.sessionStatus(c); label == first["alias"] || alias == nil {
		t.Fatalf("served by %q after the switch", label)
	}

	// Nothing left to replace (the running session crashed, and has no startup retries left):
	// the held one starts by itself
	last := e.repo.Commit("main", "Fourth commit", map[string]string{"fourth.txt": "4"})
	d := e.heldSession(last)["uuid"].(string)
	var running object
	for _, s := range e.aliveSessions() {
		if s["uuid"] == c {
			running = s
		}
	}
	pid, err := strconv.Atoi(asObject(t, running["variables"])["testapp_pid"].(string))
	if err != nil {
		t.Fatalf("testapp_pid of %s: %v", c, err)
	}
	syscall.Kill(pid, syscall.SIGKILL)
	e.waitForStatus(d, "started")
	mustContain(t, "the log of the session that started by itself", strings.Join(e.sessionLogs(d), "\n"), "The session it waited to replace is gone: starting")

	// Stopping the running session stops the one waiting to replace it (as with any hot swap)
	fifth := e.repo.Commit("main", "Fifth commit", map[string]string{"fifth.txt": "5"})
	f := e.heldSession(fifth)["uuid"].(string)
	if r := e.polo.Do(nil, http.MethodDelete, "/_polo_/api/session/"+d, nil, e.auth...); r.StatusCode != http.StatusOK {
		t.Fatalf("DELETE the running session: %d", r.StatusCode)
	}
	if s := e.waitForStatus(f, "stopped"); s["killReason"] != "stopped" {
		t.Fatalf("held session after the running one was stopped = %v", s)
	}
}

func TestConfirmNeedsABuilder(t *testing.T) {
	t.Parallel()
	fixedSince(t, "recycle.replace: confirm is new in v2")
	e := authEnv(t)
	uuid := e.createSession("main", "app")["uuid"].(string)
	if status := e.confirm(uuid, "Authorization", "Bearer "+viewerToken); status != http.StatusForbidden {
		t.Fatalf("a viewer confirming: %d", status)
	}
	if status := e.confirm(uuid); status != http.StatusConflict {
		t.Fatalf("confirming a session that waits for nothing: %d", status)
	}
}
