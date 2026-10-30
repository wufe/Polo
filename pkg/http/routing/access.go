package routing

import (
	"net/http"
	"strings"

	"github.com/wufe/polo/pkg/auth"
	"github.com/wufe/polo/pkg/models"
)

// Who may use the sessions of an application (access, per application and per branch):
// anybody signed in to Polo (everybody while global.auth is off), and the people who did not
// sign in when it is public (access: public, or auth.public_sessions when access is unset).
// The authenticator lets their requests through to here, which knows the application only
// once it has found the session (or the main branch) a request goes to.

// WithAuth tells the router whether Polo asks for a sign-in (it may start to, while it runs),
// whether the setup opened the applications to visitors, and what a visitor who may not see an
// application gets: the sign-in (the authenticator's challenge)
func (h *Handler) WithAuth(enabled func() bool, publicByDefault func() bool, challenge http.HandlerFunc) *Handler {
	h.authEnabled = enabled
	h.publicByDefault = publicByDefault
	h.challenge = challenge
	return h
}

// defaultPublic tells whether the applications without an access of their own are open to
// visitors: public_sessions, or the choice made at the setup
func (h *Handler) defaultPublic() bool {
	return h.publicSessions || h.publicByDefault()
}

// IsPublic tells whether people who did not sign in may use a checkout of an application;
// one Polo no longer has, never
func (h *Handler) IsPublic(applicationName string, checkout string) bool {
	application := h.applicationStorage.Get(applicationName)
	if application == nil {
		return false
	}
	return application.ConfigurationFor(checkout).IsPublic(h.defaultPublic())
}

// SessionIsPublic tells whether people who did not sign in may use the session, as its
// application's configuration says now
func (h *Handler) SessionIsPublic(session *models.Session) bool {
	session.RLock()
	name, checkout := session.ApplicationName, session.Checkout
	session.RUnlock()
	return h.IsPublic(name, checkout)
}

// mayVisit tells whether the sender of r may use the session
func (h *Handler) mayVisit(r *http.Request, session *models.Session) bool {
	return auth.FromRequest(r) != nil || h.SessionIsPublic(session)
}

// mainIsPublic tells whether people who did not sign in may use what no session claims: the
// main branch of the main application (see isMainApplication); with none, as
// auth.public_sessions says
func (h *Handler) mainIsPublic(owner string) bool {
	for _, application := range h.applicationStorage.GetAll() {
		conf := application.GetConfiguration()
		if !isMainApplication(conf, owner) {
			continue
		}
		main := ""
		application.WithRLock(func(a *models.Application) {
			for name := range a.BranchesMap {
				if conf.Branches.BranchIsMain(name, h.logger) {
					main = name
					return
				}
			}
		})
		return application.ConfigurationFor(main).IsPublic(h.defaultPublic())
	}
	return h.defaultPublic()
}

// signIn answers a visitor who may not see the application: the sign-in page for a browser,
// a 401 otherwise
func (h *Handler) signIn(w http.ResponseWriter, r *http.Request) {
	if h.challenge == nil {
		http.Error(w, "Sign in required", http.StatusUnauthorized)
		return
	}
	h.challenge(w, r)
}

// privateCacheControl keeps what only signed-in people may see out of shared caches (a CDN, a
// proxy in front): private in place of public, and no s-maxage; no-store stays as it is
func privateCacheControl(value string) string {
	directives := []string{}
	private := false
	for _, directive := range strings.Split(value, ",") {
		directive = strings.TrimSpace(directive)
		name := strings.ToLower(directive)
		switch {
		case name == "", name == "public", strings.HasPrefix(name, "s-maxage"):
			continue
		case name == "private", name == "no-store", strings.HasPrefix(name, "private="):
			private = true
		}
		directives = append(directives, directive)
	}
	if !private {
		directives = append([]string{"private"}, directives...)
	}
	return strings.Join(directives, ", ")
}
