package auth

import (
	"net/http"
	"regexp"
	"strings"

	"github.com/wufe/polo/pkg/models"
)

// Visitors are the people who did not sign in. With public_sessions they use the
// applications; of Polo itself they may only watch a session start, since that is where
// Polo sends them while the application is not running yet (its build page, the logs of
// its start, its health check, its failure). Everything else asks for a sign-in. Of the
// logs they get the build only, never the application's (CanReadApplicationLogs).
//
// These rules are hardcoded until Polo has capabilities (who may do what, anonymous
// visitors included): see docs/tech-debt/TD-001-hardcoded-access-rules.md.

// SessionStatus returns the status of the session with that UUID (false when there is none)
type SessionStatus func(uuid string) (models.SessionStatus, bool)

const uuidPattern = `([0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12})`

var (
	// The session, the logs since a line, and the healthcheck: what the build page reads
	visitorSessionAPI = regexp.MustCompile(`^/_polo_/api/session/` + uuidPattern + `(/healthcheck|/logs/[^/]+)?$`)
	visitorFailedAPI  = regexp.MustCompile(`^/_polo_/api/failed/` + uuidPattern + `(/logs)?$`)
	visitorTrackAPI   = regexp.MustCompile(`^/_polo_/api/session/` + uuidPattern + `/track$`)
	// What the helper asks for (public_helper): the status of its session, and the exit (its
	// "View logs" reads the session and its logs, visitorSessionAPI)
	visitorStatusAPI  = regexp.MustCompile(`^/_polo_/api/session/` + uuidPattern + `/status$`)
	visitorUntrackAPI = regexp.MustCompile(`^/_polo_/api/session/[^/]+/track$`)
)

// WithSessions lets visitors watch sessions start (public_sessions), looking their status up there
func (a *Authenticator) WithSessions(status SessionStatus) *Authenticator {
	a.sessions = status
	return a
}

// visitorMay tells whether somebody who did not sign in may send the request to Polo
func (a *Authenticator) visitorMay(r *http.Request) bool {
	if !a.conf.PublicSessions || a.sessions == nil {
		return false
	}
	path := r.URL.Path
	switch r.Method {
	case http.MethodGet, http.MethodHead:
		// The build pages: the page itself holds no data, the API calls are checked
		if strings.HasPrefix(path, "/_polo_/session/") {
			return true
		}
		if match := visitorSessionAPI.FindStringSubmatch(path); match != nil {
			status, found := a.sessions(match[1])
			// With the helper (public_helper) its "View logs" too: the build logs of a running session
			return found && (watchable(status) || (a.conf.PublicHelper && status.IsAlive()))
		}
		if match := visitorFailedAPI.FindStringSubmatch(path); match != nil {
			status, found := a.sessions(match[1])
			return found && status == models.SessionStatusStartFailed
		}
		if match := visitorStatusAPI.FindStringSubmatch(path); match != nil && a.conf.PublicHelper {
			status, found := a.sessions(match[1])
			return found && status.IsAlive()
		}
	case http.MethodDelete:
		// Leaving the session (the helper's exit): only clears Polo's cookie
		return a.conf.PublicHelper && visitorUntrackAPI.MatchString(path)
	case http.MethodPost:
		// Opening the application once it is ready: the same as visiting it
		if match := visitorTrackAPI.FindStringSubmatch(path); match != nil {
			status, found := a.sessions(match[1])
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
