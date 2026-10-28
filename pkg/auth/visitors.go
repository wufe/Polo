package auth

import (
	"net/http"
	"regexp"

	"github.com/wufe/polo/pkg/models"
)

// Visitors are the people who did not sign in. They use the public applications (access:
// public, or public_sessions when an application has no access of its own); of Polo itself
// they may only watch a session of those start, since that is where Polo sends them while the
// application is not running yet (its build page, the logs of its start, its health check,
// its failure). Everything else asks for a sign-in. Of the logs they get the build only,
// never the application's (CanReadApplicationLogs).
//
// These rules are hardcoded until Polo has capabilities (who may do what, anonymous
// visitors included): see docs/tech-debt/TD-001-hardcoded-access-rules.md.

// SessionLookup returns the status of the session with that UUID, and whether visitors may
// use it (its application is public); found is false when there is none
type SessionLookup func(uuid string) (status models.SessionStatus, public bool, found bool)

const uuidPattern = `([0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12})`

var (
	// The build pages (/_polo_/session/<uuid>/…, /_polo_/session/failing/<uuid>)
	visitorSessionPage = regexp.MustCompile(`^/_polo_/session/(?:failing/)?` + uuidPattern + `(?:/|$)`)
	// The session, the logs since a line, and the healthcheck: what the build page reads
	visitorSessionAPI = regexp.MustCompile(`^/_polo_/api/session/` + uuidPattern + `(/healthcheck|/logs/[^/]+)?$`)
	visitorFailedAPI  = regexp.MustCompile(`^/_polo_/api/failed/` + uuidPattern + `(/logs)?$`)
	visitorTrackAPI   = regexp.MustCompile(`^/_polo_/api/session/` + uuidPattern + `/track$`)
	// What the helper asks for (public_helper): the status of its session, and the exit (its
	// "View logs" reads the session and its logs, visitorSessionAPI)
	visitorStatusAPI  = regexp.MustCompile(`^/_polo_/api/session/` + uuidPattern + `/status$`)
	visitorUntrackAPI = regexp.MustCompile(`^/_polo_/api/session/[^/]+/track$`)
)

// WithSessions lets visitors watch the sessions of the public applications start, looking
// them up there
func (a *Authenticator) WithSessions(lookup SessionLookup) *Authenticator {
	a.sessions = lookup
	return a
}

// visitorMay tells whether somebody who did not sign in may send the request to Polo
func (a *Authenticator) visitorMay(r *http.Request) bool {
	if a.sessions == nil {
		return false
	}
	// Only the sessions of the applications open to them
	session := func(uuid string) (models.SessionStatus, bool) {
		status, public, found := a.sessions(uuid)
		return status, found && public
	}
	path := r.URL.Path
	switch r.Method {
	case http.MethodGet, http.MethodHead:
		// The build pages: the page itself holds no data, the API calls are checked
		if match := visitorSessionPage.FindStringSubmatch(path); match != nil {
			_, found := session(match[1])
			return found
		}
		if match := visitorSessionAPI.FindStringSubmatch(path); match != nil {
			status, found := session(match[1])
			// With the helper (public_helper) its "View logs" too: the build logs of a running session
			return found && (watchable(status) || (a.conf.PublicHelper && status.IsAlive()))
		}
		if match := visitorFailedAPI.FindStringSubmatch(path); match != nil {
			status, found := session(match[1])
			return found && status == models.SessionStatusStartFailed
		}
		if match := visitorStatusAPI.FindStringSubmatch(path); match != nil && a.conf.PublicHelper {
			status, found := session(match[1])
			return found && status.IsAlive()
		}
	case http.MethodDelete:
		// Leaving the session (the helper's exit): only clears Polo's cookie
		return a.conf.PublicHelper && visitorUntrackAPI.MatchString(path)
	case http.MethodPost:
		// Opening the application once it is ready: the same as visiting it
		if match := visitorTrackAPI.FindStringSubmatch(path); match != nil {
			status, found := session(match[1])
			return found && status.IsAlive()
		}
	}
	return false
}

// watchable tells whether visitors may follow a session: while it starts, while it stops
// answering (degraded: Polo sends them to its build page) and once it failed to start
func watchable(status models.SessionStatus) bool {
	return status == models.SessionStatusStarting || status == models.SessionStatusDegraded || status == models.SessionStatusStartFailed
}
