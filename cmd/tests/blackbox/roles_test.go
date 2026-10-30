//go:build !windows

package blackbox

import (
	"net/http"
	"testing"

	"github.com/wufe/polo/internal/polotest"
)

// The roles say what each role may do with each application: anonymous may nothing unless a role
// says so, a branch rule may say otherwise, a builder may be kept from building somewhere, and
// /_polo_/auth/me tells each role what it may
func TestRolesGiveCapabilitiesPerApplication(t *testing.T) {
	t.Parallel()
	fixedSince(t, "roles are new in v2")
	e := startEnv(t, envOptions{prepare: func(repo *polotest.Repository) {
		repo.Commit("feature/api", "API feature", map[string]string{"api.txt": "api"})
	}, auth: []string{"Authorization", "Bearer " + builderToken}, globalExtra: []string{
		"auth:",
		"  cookie_secret: test-cookie-secret-0123456789abcdef",
		"  public_sessions: true", // replaced by global roles below: anonymous may nothing
		"  roles:",
		"    anonymous: []",
		"  tokens:",
		"    - name: ci",
		"      token: " + builderToken,
		"    - name: guest",
		"      token: " + viewerToken,
		"      role: viewer",
	}, apps: func(remote string) []polotest.App {
		return []polotest.App{
			{Name: "app", Remote: remote, IsDefault: true,
				Extra: "roles:\n  anonymous: [use]\n  viewer: [use, read_notes]\nbranches:\n  - test: ^main$\n    main: true\n  - test: ^feature/\n    roles:\n      anonymous: []"},
			{Name: "frozen", Remote: remote, Extra: "roles:\n  builder: [use, watch]"},
		}
	}})
	// Nobody may build in frozen, not even a builder
	r := e.polo.Do(nil, http.MethodPost, "/_polo_/api/session/", map[string]string{"checkout": "main", "applicationName": "frozen"}, e.auth...)
	if r.StatusCode != http.StatusForbidden {
		t.Fatalf("a builder building in frozen: %d %s", r.StatusCode, r.Body)
	}

	main := e.createSession("main", "app")["uuid"].(string)
	// anonymous: use, not watch
	if r := e.polo.Get("/_polo_/api/session/" + main); r.StatusCode != http.StatusUnauthorized {
		t.Fatalf("a visitor watching a start (no watch): %d", r.StatusCode)
	}
	e.waitForStatus(main, "started")
	if r := e.polo.Get("/echo"); r.StatusCode != http.StatusOK {
		t.Fatalf("a visitor of the main branch (use): %d", r.StatusCode)
	}
	// No helper for them: the page comes without it
	if r := e.polo.Get("/page"); r.StatusCode != http.StatusOK || hasHelper(string(r.Body)) {
		t.Fatalf("a visitor's page: %d, helper %v", r.StatusCode, hasHelper(string(r.Body)))
	}
	// The branch rule of feature/ takes use away
	feature := e.createSession("feature/api", "app")["uuid"].(string)
	e.waitForStatus(feature, "started")
	if r := e.polo.Get("/echo", "Cookie", "PoloSession="+feature, "Accept", "text/html"); r.StatusCode != http.StatusFound {
		t.Fatalf("a visitor of a feature branch: %d", r.StatusCode)
	}

	// The viewer: use and read_notes, not the logs of the application
	viewer := signIn(t, e, viewerToken)
	me := asObject(t, result(t, e.polo.Get("/_polo_/auth/me", "Cookie", viewer)))
	capabilities := asObject(t, me["capabilities"])
	if got := asArray(t, capabilities["app"]); len(got) != 2 || got[0] != "use" || got[1] != "read_notes" {
		t.Fatalf("the viewer's capabilities in app: %v", got)
	}
	if got := asArray(t, capabilities["frozen"]); len(got) != 5 {
		t.Fatalf("the viewer's capabilities in frozen (the default): %v", got)
	}
	builder := asObject(t, asObject(t, result(t, e.polo.Get("/_polo_/auth/me", e.auth...)))["capabilities"])
	if got := asArray(t, builder["frozen"]); len(got) != 2 {
		t.Fatalf("the builder's capabilities in frozen: %v", got)
	}
}
