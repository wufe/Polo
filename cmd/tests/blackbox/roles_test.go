//go:build !windows

package blackbox

import (
	"net/http"
	"os"
	"path/filepath"
	"strings"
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

// Admins set what the roles may per application and for all of them (the admin page's Access):
// Polo writes the roles in the configuration files and takes them at once
func TestAdminsSetWhatTheRolesMay(t *testing.T) {
	t.Parallel()
	fixedSince(t, "roles are new in v2")
	hash := poloCommand(t, adminPassword+"\n", "hash-password")
	e := startEnv(t, envOptions{auth: []string{"Authorization", "Bearer " + builderToken}, globalExtra: []string{
		"auth:",
		"  tokens:",
		"    - name: ci",
		"      token: " + builderToken,
		"  users:",
		"    - name: simone",
		"      password_hash: " + hash,
		"      role: admin",
	}, apps: func(remote string) []polotest.App {
		return []polotest.App{{Name: "app", Remote: remote, IsDefault: true, Extra: "access: public\nbranches:\n  - test: ^main$\n    main: true"}}
	}})
	admin := passwordSignIn(t, e, "simone", adminPassword)
	if r := e.polo.Get("/_polo_/api/access", e.auth...); r.StatusCode != http.StatusForbidden {
		t.Fatalf("a builder reading the access: %d", r.StatusCode)
	}
	anonymous := func(state object) object {
		t.Helper()
		app := asObject(t, asArray(t, state["applications"])[0])
		return asObject(t, asObject(t, app["roles"])["anonymous"])
	}
	state := asObject(t, result(t, e.polo.Get("/_polo_/api/access", "Cookie", admin)))
	if role := anonymous(state); role["source"] != "access" || len(asArray(t, role["capabilities"])) != 2 {
		t.Fatalf("anonymous, from access: public: %v", role)
	}

	put := func(path string, body string) object {
		t.Helper()
		r := e.polo.Do(nil, http.MethodPut, path, body, "Cookie", admin, "Content-Type", "application/json")
		if r.StatusCode != http.StatusOK {
			t.Fatalf("PUT %s %s: %d %s", path, body, r.StatusCode, r.Body)
		}
		return asObject(t, result(t, r))
	}
	if admins := asObject(t, asObject(t, state["members"])["admin"]); admins["people"] != float64(1) {
		t.Fatalf("the admins: %v", admins)
	}
	// Given back to the level above, anonymous no longer reads the access it had
	state = put("/_polo_/api/access/applications/app", `{"roles": {"anonymous": null}}`)
	if role := anonymous(state); role["source"] == "access" || role["set"] != false {
		t.Fatalf("anonymous, inherited: %v", role)
	}
	if before, _ := os.ReadFile(filepath.Join(e.polo.Home, "polo.yml")); strings.Contains(string(before), "access:") {
		t.Fatalf("polo.yml keeps the access:\n%s", before)
	}
	state = put("/_polo_/api/access/applications/app", `{"roles": {"anonymous": ["use"], "viewer": ["use", "read_notes"]}}`)
	if role := anonymous(state); role["source"] != "application" || role["set"] != true || len(asArray(t, role["capabilities"])) != 1 {
		t.Fatalf("anonymous, from the application: %v", role)
	}
	content, _ := os.ReadFile(filepath.Join(e.polo.Home, "polo.yml"))
	if !strings.Contains(string(content), "anonymous: [use]") || strings.Contains(string(content), "access: public") {
		t.Fatalf("polo.yml after the change:\n%s", content)
	}
	if r := e.polo.Do(nil, http.MethodPut, "/_polo_/api/access/applications/app", `{"roles": {"anonymous": ["write_notes"]}}`,
		"Cookie", admin, "Content-Type", "application/json"); r.StatusCode != http.StatusConflict {
		t.Fatalf("anonymous writing notes: %d %s", r.StatusCode, r.Body)
	}

	// Back to the level above: the global roles, set now
	put("/_polo_/api/access/global", `{"roles": {"anonymous": ["use", "watch", "helper"]}}`)
	state = put("/_polo_/api/access/applications/app", `{"roles": {"anonymous": null}}`)
	if role := anonymous(state); role["source"] != "global" || len(asArray(t, role["capabilities"])) != 3 {
		t.Fatalf("anonymous, from the global roles: %v", role)
	}
	content, _ = os.ReadFile(filepath.Join(e.polo.Home, "polo.yml"))
	if !strings.Contains(string(content), "anonymous: [use, watch, helper]") || strings.Contains(string(content), "anonymous: [use]\n") {
		t.Fatalf("polo.yml after the global change:\n%s", content)
	}
}
