package auth

import (
	"context"
	"net/http"
	"strings"

	"github.com/wufe/polo/pkg/models"
)

// What each role may do, per application. A request has a role: anonymous when nobody signed in,
// else the role of its credential. Admins may everything, always; the other roles get what the
// configuration says at the checkout: the branch rule's roles.<role>, else the application's,
// else global.auth.roles.<role>, else the built-in default. Still read for anonymous, where its
// roles are not set: access (public: use and watch, plus helper with public_helper; signed_in:
// nothing) and public_sessions (or the setup's choice). An API key restricts its user's role to
// its own capabilities (Identity.Scopes). While nobody has to sign in, everybody may everything,
// as Polo always did.

// Capability is something a role may do with an application (models.Capabilities)
type Capability string

const (
	// Use: open its sessions (pages, smart URLs, its main branch, subdomains) and track them
	Use Capability = "use"
	// Watch: follow the start of a session, and its failure (the build page, its log, the health check)
	Watch Capability = "watch"
	// Helper: the session helper in its pages
	Helper Capability = "helper"
	// Logs: the application's own output (what the commands left running print)
	Logs Capability = "logs"
	// Build: start, stop and switch sessions; fetch the remote
	Build Capability = "build"
	// The review notes: read, write, answer, resolve (or reopen), delete
	ReadNotes    Capability = "read_notes"
	WriteNotes   Capability = "write_notes"
	ReplyNotes   Capability = "reply_notes"
	ResolveNotes Capability = "resolve_notes"
	DeleteNotes  Capability = "delete_notes"
	// Manager: the manager, its status, events and graphs. Every signed-in role has it; an API key
	// needs it among its capabilities
	Manager Capability = "manager"
)

// Anonymous is the role of whoever did not sign in
const Anonymous Role = "anonymous"

// applicationCapabilities are the capabilities roles get per application
var applicationCapabilities = func() []Capability {
	all := []Capability{}
	for _, capability := range models.Capabilities {
		all = append(all, Capability(capability))
	}
	return all
}()

// defaultGrants are what the roles may where nothing is configured: as before roles existed
var defaultGrants = map[Role][]Capability{
	Builder:   applicationCapabilities,
	Viewer:    {Use, Watch, Helper, Logs, ReadNotes},
	Anonymous: {},
}

type grants map[Capability]bool

func grantsOf(capabilities []Capability) grants {
	g := grants{}
	for _, capability := range capabilities {
		g[capability] = true
	}
	return g
}

func grantsOfNames(names []string) grants {
	g := grants{}
	for _, name := range names {
		g[Capability(name)] = true
	}
	return g
}

// ApplicationLookup returns the configuration of a checkout of an application ("" for the
// application itself); found is false when Polo has no such application
type ApplicationLookup func(application string, checkout string) (configuration models.ApplicationConfiguration, found bool)

// WithApplications tells the authenticator where the configurations of the applications are,
// and which applications there are (for /_polo_/auth/me)
func (a *Authenticator) WithApplications(lookup ApplicationLookup, names func() []string) *Authenticator {
	a.applications = lookup
	a.applicationNames = names
	return a
}

// legacyPublic is what access: public (and public_sessions) gave the visitors
func (a *Authenticator) legacyPublic() grants {
	if a.conf.PublicHelper {
		return grantsOf([]Capability{Use, Watch, Helper})
	}
	return grantsOf([]Capability{Use, Watch})
}

// grantsNames writes grants as the configuration does: [use, watch]
func grantsNames(g grants) string {
	names := []string{}
	for _, capability := range applicationCapabilities {
		if g[capability] {
			names = append(names, string(capability))
		}
	}
	return "[" + strings.Join(names, ", ") + "]"
}

// Where the capabilities of a role come from, at a checkout of an application (Explain)
const (
	FromAdmin          = "admin"           // admins may everything
	FromApplication    = "application"     // its roles (or its branch rule's)
	FromAccess         = "access"          // its access, still read
	FromGlobal         = "global"          // global.auth.roles
	FromPublicSessions = "public_sessions" // public_sessions or the setup's choice, still read
	FromDefault        = "default"         // the built-in default
)

// Grants returns what a role may do at a checkout of an application
func (a *Authenticator) Grants(role Role, application string, checkout string) map[Capability]bool {
	g, _ := a.explain(role, application, checkout)
	return g
}

// Explain returns what a role may do with an application (as a whole), and where it comes from
func (a *Authenticator) Explain(role Role, application string) ([]Capability, string) {
	g, source := a.explain(role, application, "")
	capabilities := []Capability{}
	for _, capability := range applicationCapabilities {
		if g[capability] {
			capabilities = append(capabilities, capability)
		}
	}
	return capabilities, source
}

func (a *Authenticator) explain(role Role, application string, checkout string) (grants, string) {
	if role == Admin {
		return grantsOf(applicationCapabilities), FromAdmin
	}
	if a.applications != nil && application != "" {
		if conf, found := a.applications(application, checkout); found {
			if names, set := conf.Roles[string(role)]; set {
				return grantsOfNames(names), FromApplication
			}
			if role == Anonymous && conf.Access != "" {
				if conf.Access == models.AccessPublic {
					return a.legacyPublic(), FromAccess
				}
				return grants{}, FromAccess
			}
		}
	}
	if names, set := a.GlobalRoles()[string(role)]; set {
		return grantsOfNames(names), FromGlobal
	}
	if role == Anonymous && (a.conf.PublicSessions || a.PublicByDefault()) {
		return a.legacyPublic(), FromPublicSessions
	}
	return grantsOf(defaultGrants[role]), FromDefault
}

// GlobalRoles are global.auth.roles, as they are now
func (a *Authenticator) GlobalRoles() models.Roles {
	a.rolesMutex.RLock()
	defer a.rolesMutex.RUnlock()
	return a.roles
}

// SetGlobalRoles changes global.auth.roles while Polo runs (the admin page wrote them in the file)
func (a *Authenticator) SetGlobalRoles(roles models.Roles) {
	a.rolesMutex.Lock()
	a.roles = roles
	a.rolesMutex.Unlock()
}

// Can tells whether identity (nil: anonymous) may do that with a checkout of an application
func (a *Authenticator) Can(identity *Identity, application string, checkout string, capability Capability) bool {
	if !a.Enabled() {
		return true
	}
	if capability == Manager {
		return identity != nil && identity.allows(Manager, application)
	}
	role := Anonymous
	if identity != nil {
		role = identity.Role
	}
	return a.Grants(role, application, checkout)[capability] && (identity == nil || identity.allows(capability, application))
}

// allows tells whether the credential itself lets the identity do that: an API key only what it
// was given (its capabilities, its applications), every other credential what its role may
func (i *Identity) allows(capability Capability, application string) bool {
	if i.Scopes == nil {
		return true
	}
	if len(i.Applications) > 0 && application != "" {
		found := false
		for _, name := range i.Applications {
			if name == application {
				found = true
			}
		}
		if !found {
			return false
		}
	}
	for _, scope := range i.Scopes {
		if scope == capability {
			return true
		}
	}
	return false
}

type policyKey struct{}

func withPolicy(ctx context.Context, a *Authenticator) context.Context {
	return context.WithValue(ctx, policyKey{}, a)
}

// Can tells whether the sender of the request may do that with a checkout of an application
// ("" for the application itself). Without the middleware (tests of a handler alone): the
// built-in defaults of the sender's role
func Can(r *http.Request, application string, checkout string, capability Capability) bool {
	identity := FromRequest(r)
	if a, ok := r.Context().Value(policyKey{}).(*Authenticator); ok {
		return a.Can(identity, application, checkout, capability)
	}
	if identity == nil {
		return false
	}
	if identity.Role == Admin {
		return true
	}
	return grantsOf(defaultGrants[identity.Role])[capability] && identity.allows(capability, application)
}

// Capabilities are what identity may do with each application (as a whole), for the client
func (a *Authenticator) Capabilities(identity *Identity) map[string][]Capability {
	result := map[string][]Capability{}
	if a.applicationNames == nil {
		return result
	}
	for _, name := range a.applicationNames() {
		capabilities := []Capability{}
		for _, capability := range applicationCapabilities {
			if a.Can(identity, name, "", capability) {
				capabilities = append(capabilities, capability)
			}
		}
		result[name] = capabilities
	}
	return result
}
