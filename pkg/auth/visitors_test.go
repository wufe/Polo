package auth

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/wufe/polo/pkg/models"
)

func TestVisitorsMayOnlyWatchSessionsStart(t *testing.T) {
	const (
		starting = "00000000-0000-0000-0000-000000000001"
		degraded = "00000000-0000-0000-0000-000000000002"
		failed   = "00000000-0000-0000-0000-000000000003"
		running  = "00000000-0000-0000-0000-000000000004"
		stopped  = "00000000-0000-0000-0000-000000000005"
		// Of an application whose visitors may nothing (roles.anonymous: [])
		private = "00000000-0000-0000-0000-000000000006"
	)
	statuses := map[string]models.SessionStatus{
		starting: models.SessionStatusStarting, degraded: models.SessionStatusDegraded, failed: models.SessionStatusStartFailed,
		running: models.SessionStatusStarted, stopped: models.SessionStatusStopped, private: models.SessionStatusStarting,
	}
	lookup := func(uuid string) (models.SessionStatus, string, string, bool) {
		status, found := statuses[uuid]
		if uuid == private {
			return status, "private", "main", found
		}
		return status, "app", "main", found
	}
	conf := models.AuthConfiguration{Tokens: []models.AuthToken{{Name: "ci", Token: "0123456789abcdef0123"}}, Roles: models.Roles{"anonymous": {"use", "watch"}}}
	a := withApplications(newTestAuthenticator(t, conf)).WithSessions(lookup)
	cases := []struct {
		method, path string
		want         bool
	}{
		{"GET", "/_polo_/session/" + starting + "/", true},
		{"GET", "/_polo_/session/" + running + "/logs/page", true}, // the page: its data is checked
		{"GET", "/_polo_/session/failing/" + failed, true},
		{"GET", "/_polo_/api/session/" + starting, true},
		{"GET", "/_polo_/api/session/" + starting + "/healthcheck", true},
		{"GET", "/_polo_/api/session/" + starting + "/logs/<none>", true},
		{"GET", "/_polo_/api/session/" + degraded + "/logs/<none>", true},
		{"GET", "/_polo_/api/session/" + failed, true},
		{"GET", "/_polo_/api/failed/" + failed, true},
		{"GET", "/_polo_/api/failed/" + failed + "/logs", true},
		{"POST", "/_polo_/api/session/" + running + "/track", true},
		{"POST", "/_polo_/api/session/" + starting + "/track", true},

		// The build log of a running session is the helper's Logs: watch and helper
		{"GET", "/_polo_/api/session/" + running, false},
		{"GET", "/_polo_/api/session/" + running + "/logs/<none>", false},
		{"GET", "/_polo_/api/session/" + stopped + "/logs/<none>", false},
		{"GET", "/_polo_/api/session/" + starting + "/status", false},
		{"GET", "/_polo_/api/session/" + starting + "/metrics", false},
		{"GET", "/_polo_/api/session/" + starting + "/logs", false}, // the terminal stream
		{"GET", "/_polo_/api/session/00000000-0000-0000-0000-000000000099", false},
		{"GET", "/_polo_/api/failed/" + running, false},
		{"POST", "/_polo_/api/failed/" + failed + "/ack", false},
		{"POST", "/_polo_/api/session/" + stopped + "/track", false},
		{"DELETE", "/_polo_/api/session/" + starting, false},
		{"POST", "/_polo_/api/session/", true}, // the application is in the body: the handler checks build
		{"GET", "/_polo_/", false},
		{"GET", "/_polo_/api/status", false},
		{"GET", "/_polo_/api/events", false},

		// The sessions of an application whose visitors may nothing, even while they start
		{"GET", "/_polo_/session/" + private + "/", false},
		{"GET", "/_polo_/api/session/" + private, false},
		{"GET", "/_polo_/api/session/" + private + "/logs/<none>", false},
		{"POST", "/_polo_/api/session/" + private + "/track", false},
		{"GET", "/_polo_/session/00000000-0000-0000-0000-000000000099/", false},
	}
	for _, c := range cases {
		if got := a.visitorMay(httptest.NewRequest(c.method, "http://polo.test"+c.path, nil)); got != c.want {
			t.Errorf("%s %s: %v, want %v", c.method, c.path, got, c.want)
		}
	}

	// The application decides, else every application: "app" lets visitors watch itself
	conf.Roles = nil
	closed := withApplications(newTestAuthenticator(t, conf)).WithSessions(lookup)
	if !closed.visitorMay(httptest.NewRequest(http.MethodGet, "http://polo.test/_polo_/api/session/"+starting, nil)) {
		t.Fatal("visitors cannot watch the start of an application whose roles let them")
	}
	if closed.visitorMay(httptest.NewRequest(http.MethodGet, "http://polo.test/_polo_/api/session/"+private, nil)) {
		t.Fatal("visitors watch the start of an application whose roles do not let them")
	}
}

// The helper gives visitors the status of their session and its exit; its Logs (the build page)
// needs watch too
func TestTheHelperCapabilityLetsVisitorsUseTheHelper(t *testing.T) {
	const (
		running = "00000000-0000-0000-0000-000000000004"
		// Replaced by a new commit (stop_first): the helper of its page follows the switch
		stopping = "00000000-0000-0000-0000-000000000005"
		stopped  = "00000000-0000-0000-0000-000000000006"
	)
	statuses := map[string]models.SessionStatus{running: models.SessionStatusStarted, stopping: models.SessionStatusStopping, stopped: models.SessionStatusStopped}
	lookup := func(uuid string) (models.SessionStatus, string, string, bool) {
		status, found := statuses[uuid]
		return status, "app", "main", found
	}
	conf := models.AuthConfiguration{Tokens: []models.AuthToken{{Name: "ci", Token: "0123456789abcdef0123"}}, Roles: models.Roles{"anonymous": {"use"}}}
	without := newTestAuthenticator(t, conf).WithSessions(lookup)
	conf.Roles = models.Roles{"anonymous": {"use", "helper"}}
	with := newTestAuthenticator(t, conf).WithSessions(lookup)
	cases := []struct {
		method, path string
		want         bool
	}{
		{"GET", "/_polo_/api/session/" + running + "/status", true},
		{"GET", "/_polo_/api/session/" + stopping + "/status", true},
		{"GET", "/_polo_/api/session/" + stopped + "/status", true},
		{"DELETE", "/_polo_/api/session/<none>/track", true},
		{"GET", "/_polo_/api/session/00000000-0000-0000-0000-000000000099/status", false},
		{"DELETE", "/_polo_/api/session/" + running, false}, // stopping it is for builders
		{"POST", "/_polo_/api/session/" + stopped + "/track", false},
		{"GET", "/_polo_/api/session/" + stopped + "/logs/<none>", false},
		// Its Logs is the build page: watch
		{"GET", "/_polo_/session/" + running + "/logs/page", false},
		{"GET", "/_polo_/api/session/" + running + "/logs/<none>", false},
		{"GET", "/_polo_/api/session/" + running, false},
	}
	for _, c := range cases {
		r := httptest.NewRequest(c.method, "http://polo.test"+c.path, nil)
		if got := with.visitorMay(r); got != c.want {
			t.Errorf("with helper, %s %s: %v, want %v", c.method, c.path, got, c.want)
		}
		// Leaving a session only clears Polo's cookie: anybody may
		if c.want && without.visitorMay(r) && c.method != "DELETE" {
			t.Errorf("without helper, %s %s is open", c.method, c.path)
		}
	}
	// With watch too, its Logs opens the build log of the running session
	conf.Roles = models.Roles{"anonymous": {"use", "watch", "helper"}}
	both := newTestAuthenticator(t, conf).WithSessions(lookup)
	for _, path := range []string{"/_polo_/session/" + running + "/logs/page", "/_polo_/api/session/" + running + "/logs/<none>", "/_polo_/api/session/" + running} {
		if !both.visitorMay(httptest.NewRequest(http.MethodGet, "http://polo.test"+path, nil)) {
			t.Errorf("with watch and helper, GET %s is closed", path)
		}
	}
}

// withApplications gives the authenticator two applications: app, whose visitors may use and
// watch it, and private, whose visitors may nothing
func withApplications(a *Authenticator) *Authenticator {
	return a.WithApplications(func(name string, checkout string) (models.ApplicationConfiguration, bool) {
		switch name {
		case "app":
			return models.ApplicationConfiguration{SharedConfiguration: models.SharedConfiguration{Roles: models.Roles{"anonymous": {"use", "watch"}}}}, true
		case "private":
			return models.ApplicationConfiguration{SharedConfiguration: models.SharedConfiguration{Roles: models.Roles{"anonymous": {}}}}, true
		}
		return models.ApplicationConfiguration{}, false
	}, func() []string { return []string{"app", "private"} })
}
