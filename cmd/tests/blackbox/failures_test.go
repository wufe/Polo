//go:build !windows

package blackbox

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/wufe/polo/internal/polotest"
)

func TestFailedBuildsAreListedAndCanBeAcknowledged(t *testing.T) {
	t.Parallel()
	e := startEnv(t, envOptions{prepare: func(repo *polotest.Repository) {
		repo.Commit("broken", "Broken build", map[string]string{"FAIL": "yes"})
	}})
	session := e.createSession("broken", "app")
	uuid := session["uuid"].(string)

	polotest.Eventually(t, 60*time.Second, "the failure to be listed", func() bool {
		return len(asArray(t, asObject(t, e.status()["failures"])["unacknowledged"])) == 1
	})
	status := e.sessionStatus(uuid)
	if status == nil || status["status"] != "start_failed" || status["killReason"] != "build_failed" {
		t.Fatalf("status of the failed session = %v", status)
	}
	if e.sessionByCheckout("broken") != nil {
		t.Fatal("a failed session is listed among the alive ones")
	}

	r := e.polo.Get("/_polo_/api/failed/" + uuid)
	if r.StatusCode != 200 {
		t.Fatalf("GET failed session = %d", r.StatusCode)
	}
	e.assertShape("failed-session", r)
	if f := asObject(t, result(t, r)); f["uuid"] != uuid || f["checkout"] != "broken" {
		t.Fatalf("failed session = %v", f)
	}

	r = e.polo.Get("/_polo_/api/failed/" + uuid + "/logs")
	if r.StatusCode != 200 {
		t.Fatalf("GET failed session logs = %d", r.StatusCode)
	}
	e.assertShape("failed-session-logs", r)
	encoded, _ := json.Marshal(result(t, r))
	mustContain(t, "the failure logs", string(encoded), "build: failing on purpose", "command exited with code 1")

	r = e.polo.Do(nil, http.MethodPost, "/_polo_/api/failed/"+uuid+"/ack", nil)
	if r.StatusCode != 200 {
		t.Fatalf("ack = %d", r.StatusCode)
	}
	e.assertShape("ok-empty", r)
	failures := asObject(t, e.status()["failures"])
	if len(asArray(t, failures["unacknowledged"])) != 0 || len(asArray(t, failures["acknowledged"])) != 1 {
		t.Fatalf("failures after ack = %v", failures)
	}
	// Acknowledged failures are still served
	if r := e.polo.Get("/_polo_/api/failed/" + uuid + "/logs"); r.StatusCode != 200 {
		t.Fatalf("GET acknowledged failure logs = %d", r.StatusCode)
	}
}

func TestFailedBuildsAreRetried(t *testing.T) {
	t.Parallel()
	e := startEnv(t, envOptions{
		prepare: func(repo *polotest.Repository) {
			repo.Commit("broken", "Broken build", map[string]string{"FAIL": "yes"})
		},
		apps: func(remote string) []polotest.App {
			return []polotest.App{{Name: "app", Remote: remote, IsDefault: true, Extra: "startup:\n  timeout: 60\n  retries: 2"}}
		},
	})
	session := e.createSession("broken", "app")
	uuid := session["uuid"].(string)
	polotest.Eventually(t, 90*time.Second, "the failure to be listed", func() bool {
		return len(asArray(t, asObject(t, e.status()["failures"])["unacknowledged"])) == 1
	})
	r := e.polo.Get("/_polo_/api/failed/" + uuid + "/logs")
	encoded, _ := json.Marshal(result(t, r))
	mustContain(t, "the failure logs", string(encoded), "[1/2] Retrying session startup.", "[2/2] Retrying session startup.", "Max startup retries exceeded.")
	// The same session (same UUID) is retried: one failure only
	failure := asObject(t, asArray(t, asObject(t, e.status()["failures"])["unacknowledged"])[0])
	if failure["uuid"] != uuid {
		t.Fatalf("failure = %v", failure["uuid"])
	}
	fixedSince(t, "K15: the alias changed at every retry")
	if failure["alias"] != session["alias"] {
		t.Fatalf("alias changed from %v to %v", session["alias"], failure["alias"])
	}
}

func TestFailingHealthcheckKillsTheSession(t *testing.T) {
	t.Parallel()
	e := startEnv(t, envOptions{apps: func(remote string) []polotest.App {
		return []polotest.App{{
			Name: "app", Remote: remote, IsDefault: true,
			TestappFlags: "-unhealthy",
			Extra:        "healthcheck:\n  url: /health\n  retry_interval: 1\n  max_retries: 2",
		}}
	}})
	session := e.createSession("main", "app")
	uuid := session["uuid"].(string)
	// The healthcheck destroys the session: it ends stopped, killed by the healthcheck,
	// and is listed among the failures
	polotest.Eventually(t, 60*time.Second, "the session to fail its healthcheck", func() bool {
		s := e.sessionStatus(uuid)
		return s != nil && s["status"] == "stopped" && s["killReason"] == "healthcheck_failed" &&
			len(asArray(t, asObject(t, e.status()["failures"])["unacknowledged"])) == 1
	})
	r := e.polo.Get("/_polo_/api/failed/" + uuid + "/logs")
	encoded, _ := json.Marshal(result(t, r))
	mustContain(t, "the failure logs", string(encoded), "[1/2] Session healthcheck failed", "Session healthcheck failed. Destroying session")
}

// A retried session (startup.retries) measures its new attempt only: its metrics used to pile up,
// and the build page took those of the first attempt for the current one
func TestARetriedSessionStartsItsMetricsOver(t *testing.T) {
	t.Parallel()
	fixedSince(t, "the metrics of a retried session piled up")
	e := startEnv(t, envOptions{apps: func(remote string) []polotest.App {
		return []polotest.App{{Name: "app", Remote: remote, IsDefault: true, TestappFlags: "-unhealthy",
			Extra: "healthcheck:\n  retry_interval: 0.5\n  max_retries: 2\nstartup:\n  retries: 1"}}
	}})
	uuid := e.createSession("main", "app")["uuid"].(string)
	var failed object
	polotest.Eventually(t, 60*time.Second, "both attempts to fail", func() bool {
		r := e.polo.Get("/_polo_/api/failed/" + uuid)
		if r.StatusCode != 200 {
			return false
		}
		failed = asObject(t, result(t, r))
		return true
	})
	prepares := 0
	for _, m := range asArray(t, failed["metrics"]) {
		if asObject(t, m)["object"] == "Prepare folder" {
			prepares++
		}
	}
	if !e.logsOfFailedContain(uuid, "Retrying session startup") || prepares != 1 {
		t.Fatalf("after a retry: %d \"Prepare folder\" metrics (want 1), metrics %v", prepares, failed["metrics"])
	}
}

func (e *env) logsOfFailedContain(uuid string, text string) bool {
	return strings.Contains(string(e.polo.Get("/_polo_/api/failed/"+uuid+"/logs").Body), text)
}
