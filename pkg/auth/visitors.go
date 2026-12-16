package auth

import (
	"net/http"
	"regexp"

	"github.com/wufe/polo/pkg/models"
)

// Visitors are the people who did not sign in: the role anonymous. Of the applications they
// get what their roles say (capabilities.go: nothing by default); of Polo itself only what goes
// with those capabilities: following a session (watch: its build page, the log of its start, its
// health check, its failure; with helper too, the build log of a running session, the helper's
// Logs), its helper (helper: the status of its session, stopped too, its exit),
// its notes and their images (read_notes), opening it (use: tracking it), and starting or stopping sessions (build:
// the handlers check the application). Everything else asks for a sign-in. Of the logs they get
// the build only, unless logs; of the session not where it runs (output.Session.WithoutRuntime).

// SessionLookup returns the status of the session with that UUID, its application and its
// checkout; found is false when there is none
type SessionLookup func(uuid string) (status models.SessionStatus, application string, checkout string, found bool)

// NoteLookup returns the application and the checkout of the note with that ID
type NoteLookup func(id string) (application string, checkout string, found bool)

const uuidPattern = `([0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12})`

var (
	// The build pages (/_polo_/session/<uuid>/…, /_polo_/session/failing/<uuid>)
	visitorSessionPage = regexp.MustCompile(`^/_polo_/session/(?:failing/)?` + uuidPattern + `(?:/|$)`)
	// The session, the logs since a line, and the healthcheck: what the build page reads
	visitorSessionAPI = regexp.MustCompile(`^/_polo_/api/session/` + uuidPattern + `(/healthcheck|/logs/[^/]+)?$`)
	visitorFailedAPI  = regexp.MustCompile(`^/_polo_/api/failed/` + uuidPattern + `(/logs)?$`)
	visitorTrackAPI   = regexp.MustCompile(`^/_polo_/api/session/` + uuidPattern + `/track$`)
	// What the helper asks for: the status of its session, and the exit (its "Logs" opens the
	// build page, for who may watch)
	visitorStatusAPI  = regexp.MustCompile(`^/_polo_/api/session/` + uuidPattern + `/status$`)
	visitorUntrackAPI = regexp.MustCompile(`^/_polo_/api/session/[^/]+/track$`)
	visitorNotesAPI   = regexp.MustCompile(`^/_polo_/api/session/` + uuidPattern + `/notes$`)
	visitorNoteImage  = regexp.MustCompile(`^/_polo_/api/notes/` + uuidPattern + `/images/[0-9a-f-]+$`)
	// Starting, stopping and switching sessions, fetching: the handlers check build
	visitorNewSession = regexp.MustCompile(`^/_polo_/api/session/?$`)
	visitorSession    = regexp.MustCompile(`^/_polo_/api/session/` + uuidPattern + `$`)
	visitorConfirmAPI = regexp.MustCompile(`^/_polo_/api/session/` + uuidPattern + `/confirm$`)
	visitorFetchAPI   = regexp.MustCompile(`^/_polo_/api/application/([^/]+)/fetch$`)
)

// WithSessions lets visitors reach the sessions their roles let them, looking them up there
func (a *Authenticator) WithSessions(lookup SessionLookup) *Authenticator {
	a.sessions = lookup
	return a
}

// WithNotes lets visitors see the images of the notes their roles let them read
func (a *Authenticator) WithNotes(lookup NoteLookup) *Authenticator {
	a.notes = lookup
	return a
}

// visitorMay tells whether somebody who did not sign in may send the request to Polo
func (a *Authenticator) visitorMay(r *http.Request) bool {
	if a.sessions == nil {
		return false
	}
	// What visitors may with a session, and its status
	may := func(uuid string, capability Capability) (models.SessionStatus, bool) {
		status, application, checkout, found := a.sessions(uuid)
		return status, found && a.Can(nil, application, checkout, capability)
	}
	path := r.URL.Path
	switch r.Method {
	case http.MethodGet, http.MethodHead:
		// The build pages: the page itself holds no data, the API calls are checked
		if match := visitorSessionPage.FindStringSubmatch(path); match != nil {
			_, watch := may(match[1], Watch)
			return watch
		}
		if match := visitorSessionAPI.FindStringSubmatch(path); match != nil {
			status, watch := may(match[1], Watch)
			_, helper := may(match[1], Helper)
			// A running session's build log is the helper's Logs: watch and helper
			return watch && (watchable(status) || (helper && status.IsAlive()))
		}
		if match := visitorFailedAPI.FindStringSubmatch(path); match != nil {
			status, watch := may(match[1], Watch)
			return watch && status == models.SessionStatusStartFailed
		}
		if match := visitorStatusAPI.FindStringSubmatch(path); match != nil {
			// Also once it stopped: the helper of a page whose session a new commit replaced
			// (recycle.replace: stop_first) follows the switch there, until the new one serves
			_, helper := may(match[1], Helper)
			return helper
		}
		if match := visitorNotesAPI.FindStringSubmatch(path); match != nil {
			_, read := may(match[1], ReadNotes)
			return read
		}
		if match := visitorNoteImage.FindStringSubmatch(path); match != nil && a.notes != nil {
			application, checkout, found := a.notes(match[1])
			return found && a.Can(nil, application, checkout, ReadNotes)
		}
	case http.MethodDelete:
		// Leaving the session (the helper's exit) only clears Polo's cookie
		if visitorUntrackAPI.MatchString(path) {
			return true
		}
		if match := visitorSession.FindStringSubmatch(path); match != nil {
			_, build := may(match[1], Build)
			return build
		}
	case http.MethodPost:
		// Opening the application once it is ready: the same as visiting it
		if match := visitorTrackAPI.FindStringSubmatch(path); match != nil {
			status, use := may(match[1], Use)
			return use && status.IsAlive()
		}
		if match := visitorConfirmAPI.FindStringSubmatch(path); match != nil {
			_, build := may(match[1], Build)
			return build
		}
		if match := visitorFetchAPI.FindStringSubmatch(path); match != nil {
			return a.Can(nil, match[1], "", Build)
		}
		// The application is in the body: the handler checks build
		if visitorNewSession.MatchString(path) {
			return true
		}
	}
	return false
}

// watchable tells whether visitors may follow a session: while it starts, while it stops
// answering (degraded: Polo sends them to its build page) and once it failed to start
func watchable(status models.SessionStatus) bool {
	return status == models.SessionStatusStarting || status == models.SessionStatusDegraded || status == models.SessionStatusStartFailed
}
