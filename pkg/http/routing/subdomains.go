package routing

import (
	"fmt"
	"html"
	"net/http"
	"strings"

	"github.com/wufe/polo/pkg/auth"
	"github.com/wufe/polo/pkg/models"
)

// subdomainLabel returns the label of a host under domain (brave-turing for
// brave-turing.preview.example.com:8888), and whether the host is under it
func subdomainLabel(host string, domain string) (string, bool) {
	if domain == "" {
		return "", false
	}
	host = models.HostName(host)
	if !strings.HasSuffix(host, "."+domain) {
		return "", false
	}
	return strings.TrimSuffix(host, "."+domain), true
}

// sessionBySubdomain finds the session a subdomain names: the session with that alias,
// or the one of the branch or tag with that name (the default application's first),
// asking for it when there is none, like a smart URL does. Denied, the application and the
// checkout it named
func (h *Handler) sessionBySubdomain(label string, canBuild bool) (session *models.Session, denied bool, application string, checkout string) {
	for _, session := range h.sessionStorage.GetAll() {
		if models.DNSName(session.Alias) == label {
			if session.IsAlive() {
				return session, false, "", ""
			}
			if replacement := session.GetReplacedBy(); replacement != nil {
				return h.sessionStorage.GetByUUID(replacement.UUID), false, "", ""
			}
		}
	}
	applications := h.applicationStorage.GetAll()
	// The default application wins a name two applications share
	for _, preferDefault := range []bool{true, false} {
		for _, application := range applications {
			conf := application.GetConfiguration()
			if conf.IsDefault != preferDefault {
				continue
			}
			checkout := ""
			application.WithRLock(func(a *models.Application) {
				names := make([]string, 0, len(a.BranchesMap)+len(a.TagsMap))
				for name := range a.BranchesMap {
					names = append(names, name)
				}
				for name := range a.TagsMap {
					names = append(names, name)
				}
				for _, name := range names {
					if models.DNSName(name) == label {
						checkout = name
						return
					}
				}
			})
			if checkout == "" {
				continue
			}
			if !canBuild {
				if session := h.aliveSession(checkout, conf.Name); session != nil {
					return session, false, "", ""
				}
				return nil, true, conf.Name, checkout
			}
			result, err := h.request.NewSession(checkout, conf.Name, false)
			if err != nil || result == nil {
				return nil, false, "", ""
			}
			return result.Session, false, "", ""
		}
	}
	return nil, false, "", ""
}

// serveSubdomain serves a request whose host names a session
func (h *Handler) serveSubdomain(w http.ResponseWriter, r *http.Request, label string) {
	session, denied, application, checkout := h.sessionBySubdomain(label, auth.CanBuild(r))
	visitor := auth.FromRequest(r) == nil
	if denied {
		// Nothing runs there: a visitor of an application they may not see signs in first
		if visitor && !h.IsPublic(application, checkout) {
			h.signIn(w, r)
		} else {
			forbidden(w)
		}
		return
	}
	// Visitors who did not sign in use the public applications only (access); where nothing
	// answers, they learn of it only if the applications are public by default
	if (session != nil && !h.mayVisit(r, session)) || (session == nil && visitor && !h.defaultPublic()) {
		h.signIn(w, r)
		return
	}
	if session == nil {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.WriteHeader(http.StatusNotFound)
		fmt.Fprintf(w, `<!doctype html><title>No session</title><p>No session answers at <b>%s</b>.</p><p><a href="/_polo_/">Polo</a></p>`, html.EscapeString(r.Host))
		return
	}
	switch session.GetStatus() {
	case models.SessionStatusStarted:
		session.MarkAsBeingRequested()
		forward, err := h.findForwardRules(r, session)
		if err != nil {
			h.logger.Errorf("Cannot proxy to session %s: %s", session.UUID, err.Error())
			http.Error(w, "Bad gateway: the session target is not a valid URL", http.StatusBadGateway)
			return
		}
		h.serveRev(forward, h.buildSessionEnhancerProxy(session))(w, r)
	case models.SessionStatusStarting, models.SessionStatusDegraded:
		// The build page, then back here (it goes to /<path> once started)
		path := strings.TrimPrefix(r.URL.Path, "/")
		if r.URL.RawQuery != "" {
			path += "?" + r.URL.RawQuery
		}
		temporaryRedirect(w, fmt.Sprintf("/_polo_/session/%s/%s", session.UUID, path))
	default:
		temporaryRedirect(w, "/_polo_/")
	}
}
