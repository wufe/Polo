//go:build !windows

package blackbox

import (
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/wufe/polo/internal/polotest"
)

func TestSessionLifecycleThroughTheAPI(t *testing.T) {
	t.Parallel()
	e := startEnv(t, envOptions{prepare: func(repo *polotest.Repository) {
		repo.Commit("feature/api", "API feature", map[string]string{"api.txt": "api"})
	}})

	r := e.polo.Do(nil, http.MethodPost, "/_polo_/api/session/", map[string]string{"checkout": "feature/api", "applicationName": "app"})
	if r.StatusCode != 200 {
		t.Fatalf("POST session = %d: %s", r.StatusCode, r.Body)
	}
	e.assertShape("session-created", r)
	created := asObject(t, result(t, r))
	uuid := created["uuid"].(string)
	if created["checkout"] != "feature/api" || created["displayName"] != "feature/api" || created["applicationName"] != "app" {
		t.Fatalf("created session = %v", created)
	}
	if created["status"] != "starting" || created["commitID"] != e.repo.Head("feature/api") {
		t.Fatalf("created session = %v", created)
	}
	if created["smartURL"] != "/s/feature/api" || created["permalink"] != "/p/"+e.appHash()+"/"+e.repo.Head("feature/api") {
		t.Fatalf("links: smartURL %v, permalink %v", created["smartURL"], created["permalink"])
	}
	if created["forwardLink"] != "/f/feature/api" {
		t.Fatalf("forwardLink = %v", created["forwardLink"])
	}

	status := e.waitForStatus(uuid, "started")
	if status["killReason"] != "" || status["replacedBy"] != "" {
		t.Fatalf("status = %v", status)
	}

	r = e.polo.Get("/_polo_/api/session/" + uuid + "/status")
	e.assertShape("session-status", r)

	r = e.polo.Get("/_polo_/api/session/" + uuid)
	if r.StatusCode != 200 {
		t.Fatalf("GET session = %d", r.StatusCode)
	}
	e.assertShape("session", r)
	session := asObject(t, result(t, r))
	if session["status"] != "started" || session["alias"] == "" || session["port"].(float64) <= 0 {
		t.Fatalf("session = %v", session)
	}
	if !strings.HasPrefix(session["commitMessage"].(string), "API feature") || session["commitAuthorName"] != "Polo Tests" {
		t.Fatalf("session commit = %v / %v", session["commitMessage"], session["commitAuthorName"])
	}
	variables := asObject(t, session["variables"])
	if variables["uuid"] != uuid || variables["name"] != session["alias"] || variables["commit"] != e.repo.Head("feature/api") || variables["testapp_pid"] == nil {
		t.Fatalf("variables = %v", variables)
	}

	// Logs: all of them, then the ones after a given log
	r = e.polo.Get("/_polo_/api/session/" + uuid + "/logs/<none>")
	if r.StatusCode != 200 {
		t.Fatalf("GET logs = %d", r.StatusCode)
	}
	e.assertShape("session-logs", r)
	logs := asObject(t, result(t, r))
	if logs["status"] != "started" {
		t.Fatalf("logs status = %v", logs["status"])
	}
	entries := asArray(t, logs["logs"])
	var messages []string
	for _, entry := range entries {
		messages = append(messages, asObject(t, entry)["message"].(string))
	}
	all := strings.Join(messages, "\n")
	mustContain(t, "the session logs", all, "./build.sh", "build: installing dependencies", "build: done", "Session available")
	first := asObject(t, entries[0])
	if first["type"] == "" || first["when"] == "" {
		t.Fatalf("log entry = %v", first)
	}
	r = e.polo.Get("/_polo_/api/session/" + uuid + "/logs/" + first["uuid"].(string))
	if after := asArray(t, asObject(t, result(t, r))["logs"]); len(after) != len(entries)-1 {
		t.Fatalf("logs after the first one: %d, want %d", len(after), len(entries)-1)
	}

	// Build metrics, in milliseconds (the "pro" build had this route alone)
	if !isBaseline() {
		r = e.polo.Get("/_polo_/api/session/" + uuid + "/metrics")
		if r.StatusCode != 200 {
			t.Fatalf("GET metrics = %d", r.StatusCode)
		}
		e.assertShape("session-metrics", r)
		var names []string
		for _, m := range asArray(t, result(t, r)) {
			names = append(names, asObject(t, m)["object"].(string))
		}
		mustContain(t, "the metrics", strings.Join(names, ","), "Prepare folder", "Startup commands", "Build (total)")
	}

	r = e.polo.Get("/_polo_/api/session/" + uuid + "/status/integrations")
	if r.StatusCode != 200 {
		t.Fatalf("GET integrations = %d", r.StatusCode)
	}
	e.assertShape("session-integrations", r)

	// The status lists the session
	if s := e.sessionByCheckout("feature/api"); s == nil || s["uuid"] != uuid {
		t.Fatalf("session not listed by the status")
	}

	r = e.polo.Do(nil, http.MethodDelete, "/_polo_/api/session/"+uuid, nil)
	if r.StatusCode != 200 {
		t.Fatalf("DELETE session = %d: %s", r.StatusCode, r.Body)
	}
	e.assertShape("ok-empty", r)
	status = e.waitForStatus(uuid, "stopped")
	if status["killReason"] != "stopped" {
		t.Fatalf("status after delete = %v", status)
	}
	if s := e.sessionByCheckout("feature/api"); s != nil {
		t.Fatalf("a stopped session is still listed: %v", s)
	}
	// Deleting it again: it is not alive anymore
	r = e.polo.Do(nil, http.MethodDelete, "/_polo_/api/session/"+uuid, nil)
	if r.StatusCode != 500 {
		t.Fatalf("DELETE stopped session = %d: %s", r.StatusCode, r.Body)
	}
	if r := e.polo.Get("/_polo_/api/session/" + uuid + "/logs/<none>"); r.StatusCode != 404 {
		t.Fatalf("logs of a stopped session = %d", r.StatusCode)
	}

	fixedSince(t, "K9: GET of a session that is not alive panicked")
	r = e.polo.Get("/_polo_/api/session/" + uuid)
	if r.StatusCode != 404 {
		t.Fatalf("GET stopped session = %d", r.StatusCode)
	}
	e.assertShape("not-found", r)
}

func (e *env) appHash() string {
	return asObject(e.t, e.application("app")["configuration"])["hash"].(string)
}

func TestSessionRequestsForAnExistingCheckoutReturnTheSameSession(t *testing.T) {
	t.Parallel()
	e := startEnv(t, envOptions{})
	first := e.createSession("main", "app")
	second := e.createSession("main", "app")
	if first["uuid"] != second["uuid"] {
		t.Fatalf("two sessions for the same checkout: %v and %v", first["uuid"], second["uuid"])
	}
}

func TestUnknownSessionsAndApplications(t *testing.T) {
	t.Parallel()
	e := startEnv(t, envOptions{})
	unknown := "00000000-0000-0000-0000-000000000000"
	for _, path := range []string{
		"/_polo_/api/session/" + unknown + "/status",
		"/_polo_/api/session/" + unknown + "/status/integrations",
		"/_polo_/api/session/" + unknown + "/logs/<none>",
		"/_polo_/api/failed/" + unknown,
		"/_polo_/api/failed/" + unknown + "/logs",
	} {
		r := e.polo.Get(path)
		if r.StatusCode != 404 {
			t.Fatalf("GET %s = %d", path, r.StatusCode)
		}
		e.assertShape("not-found", r)
	}
	if r := e.polo.Do(nil, http.MethodDelete, "/_polo_/api/session/"+unknown, nil); r.StatusCode != 404 {
		t.Fatalf("DELETE unknown session = %d", r.StatusCode)
	}
	if r := e.polo.Do(nil, http.MethodPost, "/_polo_/api/session/", map[string]string{"checkout": "main", "applicationName": "nope"}); r.StatusCode != 404 {
		t.Fatalf("POST session of an unknown application = %d", r.StatusCode)
	}
	r := e.polo.Do(nil, http.MethodPost, "/_polo_/api/session/", "not json")
	if r.StatusCode != 400 {
		t.Fatalf("POST invalid body = %d", r.StatusCode)
	}
	e.assertShape("bad-request", r)
	r = e.polo.Do(nil, http.MethodPost, "/_polo_/api/session/", map[string]string{"checkout": "no-such-branch", "applicationName": "app"})
	if r.StatusCode != 500 {
		t.Fatalf("POST unknown checkout = %d: %s", r.StatusCode, r.Body)
	}
	e.assertShape("server-error", r)
	var envelope object
	r.JSON(t, &envelope)
	mustContain(t, "the error", envelope["reason"].(string), "no-such-branch")

	fixedSince(t, "K9: GET of an unknown session panicked")
	if r := e.polo.Get("/_polo_/api/session/" + unknown); r.StatusCode != 404 {
		t.Fatalf("GET unknown session = %d", r.StatusCode)
	}
}

func TestConcurrentSessionsLimits(t *testing.T) {
	t.Parallel()
	e := startEnv(t, envOptions{
		prepare: func(repo *polotest.Repository) {
			repo.Commit("feature/a", "A", map[string]string{"a.txt": "a"})
			repo.Commit("feature/b", "B", map[string]string{"b.txt": "b"})
		},
		apps: func(remote string) []polotest.App {
			return []polotest.App{{Name: "app", Remote: remote, IsDefault: true, Extra: "max_concurrent_sessions: 1"}}
		},
	})
	first := e.createSession("feature/a", "app")
	r := e.polo.Do(nil, http.MethodPost, "/_polo_/api/session/", map[string]string{"checkout": "feature/b", "applicationName": "app"})
	if r.StatusCode != 500 {
		t.Fatalf("second session beyond the limit = %d: %s", r.StatusCode, r.Body)
	}
	var envelope object
	r.JSON(t, &envelope)
	mustContain(t, "the error", envelope["reason"].(string), "Reached maximum concurrent sessions for this application")

	fixedSince(t, "K12: at the limit, asking for an existing session failed")
	again := e.createSession("feature/a", "app")
	if again["uuid"] != first["uuid"] {
		t.Fatalf("asking again for feature/a = %v, want %v", again["uuid"], first["uuid"])
	}
}

func TestTrackAndUntrack(t *testing.T) {
	t.Parallel()
	e := startEnv(t, envOptions{})
	session := e.createSession("main", "app")
	uuid := session["uuid"].(string)
	e.waitForStatus(uuid, "started")

	r := e.polo.Do(nil, http.MethodPost, "/_polo_/api/session/"+uuid+"/track", nil)
	if value, ok := cookieValue(r, "PoloSession"); r.StatusCode != 200 || !ok || value != uuid {
		t.Fatalf("track = %d, cookie %q", r.StatusCode, value)
	}
	e.assertShape("ok-empty", r)
	r = e.polo.Do(nil, http.MethodDelete, "/_polo_/api/session/"+uuid+"/track", nil)
	var expired bool
	for _, c := range r.Cookies() {
		if c.Name == "PoloSession" && c.MaxAge < 0 {
			expired = true
		}
	}
	if r.StatusCode != 200 || !expired {
		t.Fatalf("untrack = %d, cookies %v", r.StatusCode, r.Cookies())
	}
	if r := e.polo.Do(nil, http.MethodPost, "/_polo_/api/session/00000000-0000-0000-0000-000000000000/track", nil); r.StatusCode != 404 {
		t.Fatalf("track unknown session = %d", r.StatusCode)
	}
}

func TestStatusShapeWithSessionsAndFailures(t *testing.T) {
	t.Parallel()
	e := startEnv(t, envOptions{
		prepare: func(repo *polotest.Repository) {
			repo.Commit("broken", "Broken build", map[string]string{"FAIL": "yes"})
		},
		apps: func(remote string) []polotest.App {
			return []polotest.App{{Name: "app", Remote: remote, IsDefault: true, Extra: richApplicationYAML}}
		},
	})
	ok := e.createSession("main", "app")
	e.waitForStatus(ok["uuid"].(string), "started")
	broken := e.createSession("broken", "app")
	polotest.Eventually(t, 60e9, "the broken build to be listed among the failures", func() bool {
		failures := asObject(t, e.status()["failures"])
		return len(asArray(t, failures["unacknowledged"])) == 1
	})
	r := e.polo.Get("/_polo_/api/status")
	e.assertShape("status-full", r,
		"result.applications.branchesMap", "result.applications.tagsMap",
		"result.sessions.variables", "result.failures.unacknowledged.variables")
	failure := asObject(t, asArray(t, asObject(t, e.status()["failures"])["unacknowledged"])[0])
	if failure["uuid"] != broken["uuid"] || failure["status"] != "start_failed" || failure["killReason"] != "build_failed" {
		t.Fatalf("failure = %v", failure)
	}
	if _, listed := failure["logs"]; listed {
		t.Fatalf("the status lists the logs of the failures")
	}
}

// richApplicationYAML fills every list of the configuration, so that the shape
// of their elements is part of the golden shapes
const richApplicationYAML = `fetch:
  interval: 30
host: ""
headers:
  add:
    - X-Added=added
  set:
    - X-Set=set
  del:
    - X-Deleted
  replace:
    - X-Replaced=replaced
forwards:
  - pattern: ^/forwarded/(.*)$
    to: /echo?forwarded=$1
    headers:
      add:
        - X-Forward=yes
helper:
  position: top-right
  injection:
    always: false
    only:
      - ^/only$
port:
  except: [9]
warmup:
  max_retries: 2
  urls:
    - url: http://127.0.0.1:{{port}}/health
recycle:
  inactivity_timeout: 600
branches:
  - test: ^main$
    main: true
`

// global.max_concurrent_sessions is taken at once when the file changes, and Polo warns when the
// applications' own limits add up to more
func TestTheGlobalSessionsLimitIsTakenAtOnce(t *testing.T) {
	t.Parallel()
	fixedSince(t, "v1 reads global.max_concurrent_sessions at its start only")
	e := startEnv(t, envOptions{
		prepare: func(repo *polotest.Repository) {
			repo.Commit("feature/a", "A", map[string]string{"a.txt": "a"})
			repo.Commit("feature/b", "B", map[string]string{"b.txt": "b"})
		},
		globalExtra: []string{"max_concurrent_sessions: 1"},
	})
	// The application may run 5 (the default): more than global's 1
	mustContain(t, "the log", e.polo.Log(), "the applications may run 5 sessions together (max_concurrent_sessions: app 5), more than global.max_concurrent_sessions (1)")
	e.createSession("feature/a", "app")
	r := e.polo.Do(nil, http.MethodPost, "/_polo_/api/session/", map[string]string{"checkout": "feature/b", "applicationName": "app"})
	var envelope object
	r.JSON(t, &envelope)
	if r.StatusCode != 500 {
		t.Fatalf("second session beyond the global limit = %d: %s", r.StatusCode, r.Body)
	}
	mustContain(t, "the error", envelope["reason"].(string), "Reached global maximum concurrent sessions")

	file := filepath.Join(e.polo.Home, "polo.yml")
	content, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(file, []byte(strings.Replace(string(content), "max_concurrent_sessions: 1", "max_concurrent_sessions: 5", 1)), 0644); err != nil {
		t.Fatal(err)
	}
	polotest.Eventually(t, 10*time.Second, "the new limit in the log", func() bool {
		return strings.Contains(e.polo.Log(), "global.max_concurrent_sessions is 5 (it was 1): taken at once")
	})
	e.createSession("feature/b", "app")
}
