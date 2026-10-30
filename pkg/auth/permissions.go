package auth

import "net/http"

// What the sender of a request may do, once the middleware let it through (visitors.go
// decides which requests the visitors may send). The handlers ask here instead of reading
// the identity themselves, so that capabilities can replace these rules in one place:
// see docs/tech-debt/TD-001-hardcoded-access-rules.md.

// CanBuild tells whether the sender of the request may create and delete sessions
func CanBuild(r *http.Request) bool {
	identity := FromRequest(r)
	return identity != nil && identity.Role.Builds()
}

// CanAdminister tells whether the sender of the request may manage the users: an admin
func CanAdminister(r *http.Request) bool {
	identity := FromRequest(r)
	return identity != nil && identity.Role == Admin
}

// CanReadApplicationLogs tells whether the sender of the request may read the logs of the
// applications running (the commands left running them, and what they print), not only of
// their builds: anybody signed in (everybody without global.auth), not the visitors
func CanReadApplicationLogs(r *http.Request) bool {
	return FromRequest(r) != nil
}
