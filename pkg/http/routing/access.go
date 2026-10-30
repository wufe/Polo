package routing

import (
	"net/http"
	"strings"

	"github.com/wufe/polo/pkg/auth"
	"github.com/wufe/polo/pkg/models"
)

// Who may use the sessions of an application, and its helper: what the role of the sender may
// (auth.Can: per application and branch, anonymous included). The authenticator lets the
// requests for the applications through to here, which knows the application only once it has
// found the session (or the main branch) a request goes to.

// WithAuth gives the router the authenticator: what the roles may, and the sign-in a visitor who
// may not see an application gets (its challenge)
func (h *Handler) WithAuth(authenticator *auth.Authenticator) *Handler {
	h.auth = authenticator
	return h
}

// anonymousMay tells whether people who did not sign in may do that with a checkout of an
// application (everything while nobody has to sign in); one Polo no longer has, nothing
func (h *Handler) anonymousMay(application string, checkout string, capability auth.Capability) bool {
	if h.auth == nil {
		return true
	}
	return h.auth.Can(nil, application, checkout, capability)
}

// SessionPlace is the application and the checkout of a session
func SessionPlace(session *models.Session) (application string, checkout string) {
	session.RLock()
	defer session.RUnlock()
	return session.ApplicationName, session.Checkout
}

// mayOnSession tells whether the sender of r may do that with the session
func mayOnSession(r *http.Request, session *models.Session, capability auth.Capability) bool {
	application, checkout := SessionPlace(session)
	return auth.Can(r, application, checkout, capability)
}

// mainMay tells whether the sender of r may do that with what no session claims: the main
// branch of the main application (see isMainApplication); with none, as the roles say of every
// application
func (h *Handler) mainMay(r *http.Request, owner string, capability auth.Capability) bool {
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
		return auth.Can(r, conf.Name, main, capability)
	}
	return auth.Can(r, "", "", capability)
}

// refuse answers a request its sender may not send: the sign-in for a visitor who did not sign
// in (a browser's page, else a 401), 403 for anybody else
func (h *Handler) refuse(w http.ResponseWriter, r *http.Request) {
	if auth.FromRequest(r) != nil {
		forbidden(w)
		return
	}
	h.signIn(w, r)
}

// signIn answers a visitor who may not see the application: the sign-in page for a browser,
// a 401 otherwise
func (h *Handler) signIn(w http.ResponseWriter, r *http.Request) {
	if h.auth == nil {
		http.Error(w, "Sign in required", http.StatusUnauthorized)
		return
	}
	h.auth.Challenge(w, r)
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
