//go:build !windows

package blackbox

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/wufe/polo/internal/polotest"
)

const (
	builderToken = "builder-token-0123456789abcdef"
	viewerToken  = "viewer-token-0123456789abcdef"
)

func authEnv(t *testing.T, auth ...string) *env {
	return startEnv(t, envOptions{auth: []string{"Authorization", "Bearer " + builderToken}, globalExtra: append([]string{
		"auth:",
		"  cookie_secret: test-cookie-secret-0123456789abcdef",
		"  tokens:",
		"    - name: ci",
		"      token: " + builderToken,
		"    - name: guest",
		"      token: " + viewerToken,
		"      role: viewer",
	}, auth...)})
}

// F09/S1: with tokens configured nothing is open but the probes and the static files;
// viewers look, builders build (GETs no longer start sessions for anybody)
func TestAuthWithTokens(t *testing.T) {
	t.Parallel()
	fixedSince(t, "S1: v1 has no authentication")
	e := authEnv(t)

	// API clients get a 401, browsers the sign-in page
	if r := e.polo.Get("/_polo_/api/status"); r.StatusCode != http.StatusUnauthorized || r.Header.Get("WWW-Authenticate") == "" {
		t.Fatalf("anonymous API call: %d", r.StatusCode)
	}
	r := e.polo.Get("/_polo_/", "Accept", "text/html")
	if r.StatusCode != http.StatusFound || !strings.HasPrefix(r.Header.Get("Location"), "/_polo_/auth/login?next=") {
		t.Fatalf("anonymous browser: %d %s", r.StatusCode, r.Header.Get("Location"))
	}
	for _, open := range []string{"/_polo_/api/ping", "/_polo_/api/healthz", "/_polo_/api/readyz", "/_polo_/auth/login"} {
		if r := e.polo.Get(open); r.StatusCode != http.StatusOK {
			t.Fatalf("%s: %d", open, r.StatusCode)
		}
	}

	// Bearer tokens
	if r := e.polo.Get("/_polo_/api/status", "Authorization", "Bearer "+builderToken); r.StatusCode != http.StatusOK {
		t.Fatalf("builder token: %d", r.StatusCode)
	}
	if r := e.polo.Get("/_polo_/api/status", "Authorization", "Bearer nope-nope-nope-nope-nope"); r.StatusCode != http.StatusUnauthorized {
		t.Fatalf("wrong token: %d", r.StatusCode)
	}
	if r := e.polo.Do(nil, http.MethodPost, "/_polo_/api/session/", map[string]string{"checkout": "main", "applicationName": "app"},
		"Authorization", "Bearer "+viewerToken); r.StatusCode != http.StatusForbidden {
		t.Fatalf("viewer creating a session: %d %s", r.StatusCode, r.Body)
	}
	// A smart URL does not start a session for a viewer
	if r := e.polo.Get("/s/main/", "Cookie", signIn(t, e, viewerToken)); r.StatusCode != http.StatusForbidden {
		t.Fatalf("viewer smart URL: %d", r.StatusCode)
	}

	// The sign-in page takes tokens too: the cookie then works for the API and the sessions
	builder := signIn(t, e, builderToken)
	if r := e.polo.Get("/_polo_/api/status", "Cookie", builder); r.StatusCode != http.StatusOK {
		t.Fatalf("signed-in API call: %d", r.StatusCode)
	}
	r = e.polo.Do(nil, http.MethodPost, "/_polo_/api/session/", map[string]string{"checkout": "main", "applicationName": "app"}, "Cookie", builder)
	if r.StatusCode != http.StatusOK {
		t.Fatalf("builder creating a session: %d %s", r.StatusCode, r.Body)
	}
	uuid := asObject(t, result(t, r))["uuid"].(string)
	polotest.Eventually(t, 30*time.Second, "the session to start", func() bool {
		r := e.polo.Get("/_polo_/api/session/"+uuid+"/status", "Cookie", builder)
		return r.StatusCode == 200 && asObject(t, result(t, r))["status"] == "started"
	})

	// The viewer gets the running session through the smart URL; the application never
	// sees Polo's sign-in cookie
	viewer := signIn(t, e, viewerToken)
	if r := e.polo.Get("/s/main/echo", "Cookie", viewer); r.StatusCode != http.StatusTemporaryRedirect {
		t.Fatalf("viewer smart URL of a running session: %d", r.StatusCode)
	}
	r = e.polo.Get("/echo", "Cookie", viewer+"; PoloSession="+uuid+"; theirs=1")
	var echo struct {
		Headers map[string]string `json:"headers"`
	}
	if err := json.Unmarshal(r.Body, &echo); err != nil {
		t.Fatalf("echo: %d %s", r.StatusCode, r.Body)
	}
	if strings.Contains(echo.Headers["Cookie"], "PoloAuth") || !strings.Contains(echo.Headers["Cookie"], "theirs=1") {
		t.Fatalf("cookies reaching the application: %q", echo.Headers["Cookie"])
	}
	// Anonymous requests to the sessions are not served either
	if r := e.polo.Get("/echo", "Cookie", "PoloSession="+uuid, "Accept", "text/html"); r.StatusCode != http.StatusFound {
		t.Fatalf("anonymous session request: %d", r.StatusCode)
	}
}

// Visitors who may use the applications (roles.anonymous: [use, watch]) open them, not the
// manager nor the builds
func TestAuthWithOpenApplications(t *testing.T) {
	t.Parallel()
	fixedSince(t, "S1: v1 has no authentication")
	e := authEnv(t, "  roles:", "    anonymous: [use, watch]")
	r := e.polo.Do(nil, http.MethodPost, "/_polo_/api/session/", map[string]string{"checkout": "main", "applicationName": "app"},
		"Authorization", "Bearer "+builderToken)
	uuid := asObject(t, result(t, r))["uuid"].(string)
	polotest.Eventually(t, 30*time.Second, "the session to start", func() bool {
		r := e.polo.Get("/_polo_/api/session/"+uuid+"/status", "Authorization", "Bearer "+builderToken)
		return r.StatusCode == 200 && asObject(t, result(t, r))["status"] == "started"
	})
	if r := e.polo.Get("/echo", "Cookie", "PoloSession="+uuid); r.StatusCode != http.StatusOK {
		t.Fatalf("anonymous request to a public session: %d", r.StatusCode)
	}
	if r := e.polo.Get("/_polo_/api/status"); r.StatusCode != http.StatusUnauthorized {
		t.Fatalf("anonymous API call: %d", r.StatusCode)
	}
	// Building still needs a builder
	if r := e.polo.Get("/s/main-does-not-run/"); r.StatusCode == http.StatusOK {
		t.Fatalf("anonymous smart URL: %d", r.StatusCode)
	}
}

// signIn posts a token to the sign-in form and returns the cookie it sets
func signIn(t *testing.T, e *env, token string) string {
	t.Helper()
	form := url.Values{"token": {token}, "next": {"/_polo_/"}}.Encode()
	r := e.polo.Do(nil, http.MethodPost, "/_polo_/auth/token", form, "Content-Type", "application/x-www-form-urlencoded")
	if r.StatusCode != http.StatusSeeOther || r.Header.Get("Location") != "/_polo_/" {
		t.Fatalf("token sign-in: %d %s", r.StatusCode, r.Header.Get("Location"))
	}
	for _, c := range r.Cookies() {
		if c.Name == "PoloAuth" {
			if !c.HttpOnly || c.SameSite != http.SameSiteLaxMode {
				t.Fatalf("sign-in cookie flags: %+v", c)
			}
			return c.Name + "=" + c.Value
		}
	}
	t.Fatalf("no sign-in cookie: %v", r.Header)
	return ""
}

// Visitors who may use and watch the application use it: while it starts
// they watch its build page (the session, its logs, its health check), once it failed its
// failure; nothing else of Polo, and no helper in the pages (TD-001)
func TestVisitorsWatchASessionStart(t *testing.T) {
	t.Parallel()
	fixedSince(t, "visitors' access to the build pages is new in v2")
	builder := []string{"Authorization", "Bearer " + builderToken}
	e := startEnv(t, envOptions{auth: builder, globalExtra: []string{
		"auth:",
		"  cookie_secret: test-cookie-secret-0123456789abcdef",
		"  roles:",
		"    anonymous: [use, watch]",
		"  tokens:",
		"    - name: ci",
		"      token: " + builderToken,
	}, apps: func(remote string) []polotest.App {
		return []polotest.App{{Name: "app", Remote: remote, IsDefault: true, ExtraCommands: []string{"sleep 3"},
			Extra: "branches:\n  - test: ^main$\n    main: true"}}
	}})
	// Nothing runs yet: visitors wait for the application, they never get the sign-in page;
	// signed in, the manager as before
	r := e.polo.Get("/", "Accept", "text/html")
	if r.StatusCode != http.StatusServiceUnavailable || r.Header.Get("Retry-After") == "" || !strings.Contains(string(r.Body), `http-equiv="refresh"`) {
		t.Fatalf("visitor before any session: %d %s", r.StatusCode, r.Body)
	}
	if r := e.polo.Get("/api/users"); r.StatusCode != http.StatusServiceUnavailable {
		t.Fatalf("visitor API call before any session: %d", r.StatusCode)
	}
	if r := e.polo.Get("/", "Accept", "text/html", "Cookie", signIn(t, e, builderToken)); r.StatusCode != http.StatusTemporaryRedirect || r.Header.Get("Location") != "/_polo_/" {
		t.Fatalf("builder before any session: %d %s", r.StatusCode, r.Header.Get("Location"))
	}

	uuid := e.createSession("main", "app")["uuid"].(string)

	// The application is starting: visitors are sent to its build page, and may read it
	r = e.polo.Get("/", "Accept", "text/html")
	if r.StatusCode != http.StatusTemporaryRedirect || r.Header.Get("Location") != "/_polo_/session/"+uuid+"/" {
		t.Fatalf("visitor while starting: %d %s", r.StatusCode, r.Header.Get("Location"))
	}
	if r := e.polo.Get("/_polo_/session/"+uuid+"/", "Accept", "text/html"); r.StatusCode == http.StatusFound || r.StatusCode == http.StatusUnauthorized {
		t.Fatalf("build page: %d %s", r.StatusCode, r.Header.Get("Location"))
	}
	for _, path := range []string{"", "/healthcheck", "/logs/<none>"} {
		if r := e.polo.Get("/_polo_/api/session/" + uuid + path); r.StatusCode != http.StatusOK {
			t.Fatalf("visitor GET session%s while starting: %d %s", path, r.StatusCode, r.Body)
		}
	}
	// Of the session, its build: not where it runs, nor what its commands printed
	seen := asObject(t, result(t, e.polo.Get("/_polo_/api/session/"+uuid)))
	if seen["folder"] != "" || seen["target"] != "" || seen["port"] != float64(0) || len(asObject(t, seen["variables"])) != 0 || seen["checkout"] != "main" {
		t.Fatalf("the session a visitor reads: %v", seen)
	}
	if whole := asObject(t, result(t, e.polo.Get("/_polo_/api/session/"+uuid, builder...))); whole["target"] == "" || whole["port"] == float64(0) {
		t.Fatalf("the session a builder reads: %v", whole)
	}
	// Nothing else
	for _, path := range []string{"/_polo_/api/status", "/_polo_/api/session/" + uuid + "/status", "/_polo_/api/session/" + uuid + "/metrics",
		"/_polo_/api/events", "/_polo_/api/application/app/graph"} {
		if r := e.polo.Get(path); r.StatusCode != http.StatusUnauthorized {
			t.Fatalf("visitor GET %s: %d", path, r.StatusCode)
		}
	}
	if r := e.polo.Do(nil, http.MethodDelete, "/_polo_/api/session/"+uuid, nil); r.StatusCode != http.StatusUnauthorized {
		t.Fatalf("visitor DELETE: %d", r.StatusCode)
	}
	if r := e.polo.Get("/_polo_/", "Accept", "text/html"); r.StatusCode != http.StatusFound || !strings.HasPrefix(r.Header.Get("Location"), "/_polo_/auth/login") {
		t.Fatalf("visitor opening the manager: %d %s", r.StatusCode, r.Header.Get("Location"))
	}

	// Started: the build data is closed again, the application opens (without the helper)
	e.waitForStatus(uuid, "started")
	if r := e.polo.Get("/_polo_/api/session/" + uuid + "/logs/<none>"); r.StatusCode != http.StatusUnauthorized {
		t.Fatalf("visitor reading the logs of a running session: %d", r.StatusCode)
	}
	if r := e.polo.Do(nil, http.MethodPost, "/_polo_/api/session/"+uuid+"/track", nil); r.StatusCode != http.StatusOK {
		t.Fatalf("visitor opening the application: %d %s", r.StatusCode, r.Body)
	}
	page := e.polo.Get("/page")
	if page.StatusCode != http.StatusOK || !strings.Contains(string(page.Body), `<h1>`) || hasHelper(string(page.Body)) {
		t.Fatalf("visitor page: %d %s", page.StatusCode, page.Body)
	}
	if signedIn := e.polo.Get("/page", "Cookie", signIn(t, e, builderToken)); !hasHelper(string(signedIn.Body)) &&
		len(e.polo.Get("/_polo_/public/session-helper.html").Body) > 0 {
		t.Fatalf("no helper for a signed-in builder: %s", signedIn.Body)
	}

	// The main session failed to start: visitors get its failure page
	e.polo.Do(nil, http.MethodDelete, "/_polo_/api/session/"+uuid, nil, builder...)
	e.waitForStatus(uuid, "stopped")
	broken := e.repo.Commit("main", "Broken build", map[string]string{"FAIL": "yes"})
	e.polo.Do(nil, http.MethodPost, "/_polo_/api/application/app/fetch", nil, builder...)
	polotest.Eventually(t, 30*time.Second, "the broken commit to be fetched", func() bool {
		main, _ := e.application("app")["branchesMap"].(map[string]interface{})["main"].(map[string]interface{})
		return main != nil && main["hash"] == broken
	})
	failed := e.createSession("main", "app")["uuid"].(string)
	polotest.Eventually(t, 60*time.Second, "the failure to be listed", func() bool {
		return e.polo.Get("/_polo_/api/failed/"+failed, builder...).StatusCode == http.StatusOK
	})
	r = e.polo.Get("/", "Accept", "text/html")
	if r.StatusCode != http.StatusTemporaryRedirect || r.Header.Get("Location") != "/_polo_/session/failing/"+failed {
		t.Fatalf("visitor after the failure: %d %s", r.StatusCode, r.Header.Get("Location"))
	}
	for _, path := range []string{"/_polo_/api/failed/" + failed, "/_polo_/api/failed/" + failed + "/logs"} {
		if r := e.polo.Get(path); r.StatusCode != http.StatusOK {
			t.Fatalf("visitor GET %s: %d", path, r.StatusCode)
		}
	}
	if r := e.polo.Do(nil, http.MethodPost, "/_polo_/api/failed/"+failed+"/ack", nil); r.StatusCode != http.StatusUnauthorized {
		t.Fatalf("visitor acknowledging the failure: %d", r.StatusCode)
	}
	// Signed in, the manager as before
	if r := e.polo.Get("/", "Accept", "text/html", "Cookie", signIn(t, e, builderToken)); r.Header.Get("Location") != "/_polo_/" {
		t.Fatalf("builder after the failure: %d %s", r.StatusCode, r.Header.Get("Location"))
	}
}

// Visitors with the helper capability get the helper too, and what it asks for
func TestTheHelperCapabilityShowsTheHelperToVisitors(t *testing.T) {
	t.Parallel()
	fixedSince(t, "the helper for visitors is new in v2")
	e := authEnv(t, "  roles:", "    anonymous: [use, watch, helper]")
	if page := e.polo.Get("/_polo_/public/session-helper.html"); len(page.Body) == 0 {
		t.Skip("the client is not built into this binary")
	}
	uuid := e.createSession("main", "app")["uuid"].(string)
	e.waitForStatus(uuid, "started")
	page := e.polo.Get("/page", "Cookie", "PoloSession="+uuid)
	if !hasHelper(string(page.Body)) {
		t.Fatalf("no helper for a visitor: %s", page.Body)
	}
	// The session it carries is without where it runs; its Logs is there (watch)
	if seen := helperSession(t, string(page.Body)); seen["folder"] != "" || seen["port"] != float64(0) || seen["uuid"] != uuid ||
		!strings.Contains(string(page.Body), `data-logs="true"`) {
		t.Fatalf("the helper of a visitor: %v", seen)
	}
	if whole := helperSession(t, string(e.polo.Get("/page", "Cookie", "PoloSession="+uuid+"; "+signIn(t, e, builderToken)).Body)); whole["port"] == float64(0) {
		t.Fatalf("the helper of a builder: %v", whole)
	}
	if r := e.polo.Get("/_polo_/api/session/" + uuid + "/status"); r.StatusCode != http.StatusOK {
		t.Fatalf("visitor status of the session: %d", r.StatusCode)
	}
	// Its "View logs": the logs of the running session
	if r := e.polo.Get("/_polo_/api/session/" + uuid + "/logs/<none>"); r.StatusCode != http.StatusOK {
		t.Fatalf("visitor reading the logs of a running session (helper): %d", r.StatusCode)
	}
	if r := e.polo.Do(nil, http.MethodDelete, "/_polo_/api/session/<none>/track", nil); r.StatusCode != http.StatusOK {
		t.Fatalf("visitor leaving the session: %d", r.StatusCode)
	}
	if r := e.polo.Do(nil, http.MethodDelete, "/_polo_/api/session/"+uuid, nil); r.StatusCode != http.StatusUnauthorized {
		t.Fatalf("visitor stopping the session: %d", r.StatusCode)
	}
}

// An application whose visitors may nothing keeps itself to the people signed in to Polo while
// every application lets them use and watch: visitors are asked to sign in for its pages, its smart URLs, its main
// branch and its build pages, and no shared cache keeps what it answers
func TestAnApplicationCanAskVisitorsToSignIn(t *testing.T) {
	t.Parallel()
	fixedSince(t, "roles are new in v2")
	e := startEnv(t, envOptions{auth: []string{"Authorization", "Bearer " + builderToken}, globalExtra: []string{
		"auth:",
		"  cookie_secret: test-cookie-secret-0123456789abcdef",
		"  roles:",
		"    anonymous: [use, watch]",
		"  tokens:",
		"    - name: ci",
		"      token: " + builderToken,
		"    - name: guest",
		"      token: " + viewerToken,
		"      role: viewer",
	}, apps: func(remote string) []polotest.App {
		return []polotest.App{
			{Name: "secret", Remote: remote, IsDefault: true, ExtraCommands: []string{"sleep 2"},
				Extra: "roles:\n  anonymous: []\nbranches:\n  - test: ^main$\n    main: true"},
			{Name: "open", Remote: remote},
		}
	}})
	signInPage := func(what string, r *polotest.Response) {
		t.Helper()
		if r.StatusCode != http.StatusFound || !strings.HasPrefix(r.Header.Get("Location"), "/_polo_/auth/login?next=") {
			t.Fatalf("%s: %d %s", what, r.StatusCode, r.Header.Get("Location"))
		}
	}
	// Nothing runs: no waiting page for it, the sign-in
	signInPage("visitor before any session", e.polo.Get("/", "Accept", "text/html"))
	signInPage("visitor smart URL with nothing running", e.polo.Get("/s/main/", "Accept", "text/html"))

	secret := e.createSession("main", "secret")["uuid"].(string)
	open := e.createSession("main", "open")["uuid"].(string)
	// While it starts: neither its build page nor its data
	signInPage("visitor opening its build page", e.polo.Get("/_polo_/session/"+secret+"/", "Accept", "text/html"))
	if r := e.polo.Get("/_polo_/api/session/" + secret); r.StatusCode != http.StatusUnauthorized {
		t.Fatalf("visitor reading it while it starts: %d", r.StatusCode)
	}
	e.waitForStatus(secret, "started")
	e.waitForStatus(open, "started")

	signInPage("visitor of its session", e.polo.Get("/echo", "Cookie", "PoloSession="+secret, "Accept", "text/html"))
	signInPage("visitor of its main branch", e.polo.Get("/echo", "Accept", "text/html"))
	signInPage("visitor smart URL", e.polo.Get("/s/main/echo", "Accept", "text/html"))
	if r := e.polo.Get("/echo", "Cookie", "PoloSession="+secret); r.StatusCode != http.StatusUnauthorized {
		t.Fatalf("API client of its session: %d", r.StatusCode)
	}
	if r := e.polo.Get("/_polo_/api/session/" + secret + "/status"); r.StatusCode != http.StatusUnauthorized {
		t.Fatalf("visitor reading its status: %d", r.StatusCode)
	}

	// Signed in, as a viewer too: served, kept out of shared caches
	r := e.polo.Get("/echo", "Cookie", signIn(t, e, viewerToken)+"; PoloSession="+secret)
	if r.StatusCode != http.StatusOK || !strings.HasPrefix(r.Header.Get("Cache-Control"), "private") {
		t.Fatalf("viewer of its session: %d %q", r.StatusCode, r.Header.Get("Cache-Control"))
	}
	// The other application stays open, as it was
	r = e.polo.Get("/echo", "Cookie", "PoloSession="+open)
	if r.StatusCode != http.StatusOK || strings.Contains(r.Header.Get("Cache-Control"), "private") {
		t.Fatalf("visitor of the public application: %d %q", r.StatusCode, r.Header.Get("Cache-Control"))
	}
}

// An application whose visitors may use and watch it opens itself to them while the others stay
// to the people signed in: its main branch, and its start
func TestAnApplicationCanBePublicAlone(t *testing.T) {
	t.Parallel()
	fixedSince(t, "roles are new in v2")
	e := startEnv(t, envOptions{auth: []string{"Authorization", "Bearer " + builderToken}, globalExtra: []string{
		"auth:",
		"  cookie_secret: test-cookie-secret-0123456789abcdef",
		"  tokens:",
		"    - name: ci",
		"      token: " + builderToken,
	}, apps: func(remote string) []polotest.App {
		return []polotest.App{
			{Name: "app", Remote: remote, IsDefault: true, ExtraCommands: []string{"sleep 2"},
				Extra: "roles:\n  anonymous: [use, watch]\nbranches:\n  - test: ^main$\n    main: true"},
			{Name: "closed", Remote: remote},
		}
	}})
	// Nothing runs: visitors wait for it
	if r := e.polo.Get("/", "Accept", "text/html"); r.StatusCode != http.StatusServiceUnavailable {
		t.Fatalf("visitor before any session: %d %s", r.StatusCode, r.Header.Get("Location"))
	}
	uuid := e.createSession("main", "app")["uuid"].(string)
	closed := e.createSession("main", "closed")["uuid"].(string)
	if r := e.polo.Get("/_polo_/api/session/" + uuid); r.StatusCode != http.StatusOK {
		t.Fatalf("visitor watching it start: %d", r.StatusCode)
	}
	e.waitForStatus(uuid, "started")
	e.waitForStatus(closed, "started")
	if r := e.polo.Get("/echo"); r.StatusCode != http.StatusOK {
		t.Fatalf("visitor of its main branch: %d", r.StatusCode)
	}
	if r := e.polo.Get("/echo", "Cookie", "PoloSession="+closed, "Accept", "text/html"); r.StatusCode != http.StatusFound {
		t.Fatalf("visitor of the other application: %d", r.StatusCode)
	}
	if r := e.polo.Get("/_polo_/api/status"); r.StatusCode != http.StatusUnauthorized {
		t.Fatalf("visitor reading Polo's status: %d", r.StatusCode)
	}
}

// Visitors read the build of a session, not the application running: neither the command left
// running it (its arguments may be secrets) nor its output, alive or failed; anybody signed in
// reads them (TD-001)
func TestVisitorsReadTheBuildLogsOnly(t *testing.T) {
	t.Parallel()
	fixedSince(t, "visitors read the logs of the applications running in v1")
	_, testapp := polotest.Binaries(t)
	repo := polotest.NewRepository(t, map[string]string{"build.sh": polotest.BuildScript})
	// Its server starts, then its start fails
	repo.Commit("broken", "Broken after the start", map[string]string{"BREAK_AFTER_START": "yes"})
	polo := polotest.Start(t, func(port int, home string) string {
		return polotest.GlobalConfiguration(port, home,
			"auth:",
			"  cookie_secret: test-cookie-secret-0123456789abcdef",
			"  roles:",
			"    anonymous: [use, watch, helper]",
			"  tokens:",
			"    - name: ci",
			"      token: "+builderToken,
			"    - name: guest",
			"      token: "+viewerToken,
			"      role: viewer",
		) + fmt.Sprintf(`applications:
  - name: app
    remote: %s
    is_default: true
    target: http://127.0.0.1:{{port}}
    healthcheck:
      url: /health
      retry_interval: 0.5
      max_retries: 20
    startup:
      timeout: 60
    commands:
      start:
        - command: ./build.sh
        - command: %s -port {{port}} -label secret-{{name}} -ppid %d
          fire_and_forget: true
        - command: test ! -f BREAK_AFTER_START
`, repo.Path, testapp, os.Getpid())
	})
	builder := []string{"Authorization", "Bearer " + builderToken}
	e := &env{t: t, polo: polo, repo: repo, testapp: testapp, auth: builder}
	e.waitForApp("app")

	uuid := e.createSession("main", "app")["uuid"].(string)
	e.waitForStatus(uuid, "started")
	polotest.Eventually(t, 10*time.Second, "the server output in the logs", func() bool {
		return strings.Contains(strings.Join(e.sessionLogs(uuid, builder...), "\n"), "listening on 127.0.0.1")
	})
	// The helper's "View logs" (helper): the build, and Polo's lines
	visitor := strings.Join(e.sessionLogs(uuid), "\n")
	if !strings.Contains(visitor, "build: done") || !strings.Contains(visitor, "Running in the background") {
		t.Fatalf("visitor without the build logs:\n%s", visitor)
	}
	if strings.Contains(visitor, "secret-") || strings.Contains(visitor, "listening on") {
		t.Fatalf("visitor reading the logs of the application:\n%s", visitor)
	}
	viewer := strings.Join(e.sessionLogs(uuid, "Authorization", "Bearer "+viewerToken), "\n")
	if !strings.Contains(viewer, "build: done") || !strings.Contains(viewer, "-label secret-") || !strings.Contains(viewer, "listening on") {
		t.Fatalf("viewer without the logs of the application:\n%s", viewer)
	}

	broken := e.createSession("broken", "app")["uuid"].(string)
	polotest.Eventually(t, 60*time.Second, "the failure to be listed", func() bool {
		return e.polo.Get("/_polo_/api/failed/"+broken, builder...).StatusCode == http.StatusOK
	})
	failedLogs := func(headers ...string) string {
		r := e.polo.Get("/_polo_/api/failed/"+broken+"/logs", headers...)
		if r.StatusCode != http.StatusOK {
			t.Fatalf("logs of the failure: %d %s", r.StatusCode, r.Body)
		}
		messages := []string{}
		for _, log := range asArray(t, result(t, r)) {
			messages = append(messages, asObject(t, log)["message"].(string))
		}
		return strings.Join(messages, "\n")
	}
	if logs := failedLogs(); !strings.Contains(logs, "build: done") || strings.Contains(logs, "secret-") {
		t.Fatalf("visitor reading the failure:\n%s", logs)
	}
	if logs := failedLogs(builder...); !strings.Contains(logs, "-label secret-") {
		t.Fatalf("builder without the logs of the application in the failure:\n%s", logs)
	}
}

// The sign-in page is the manager app: it reads what Polo offers, and signs in with JSON
// (a plain form still gets redirects)
func TestSignInPageAPI(t *testing.T) {
	t.Parallel()
	fixedSince(t, "S1: v1 has no authentication")
	e := authEnv(t)
	if r := e.polo.Get("/_polo_/auth/login?next=%2F_polo_%2F", "Accept", "text/html"); r.StatusCode != http.StatusOK || r.Header.Get("Cache-Control") != "no-store" {
		t.Fatalf("sign-in page: %d %v", r.StatusCode, r.Header)
	}
	methods := asObject(t, result(t, e.polo.Get("/_polo_/auth/methods")))
	if methods["tokens"] != true || methods["oidc"] != false {
		t.Fatalf("methods = %v", methods)
	}
	post := func(token string, accept string) *polotest.Response {
		form := url.Values{"token": {token}, "next": {"/_polo_/session/x"}}.Encode()
		return e.polo.Do(nil, http.MethodPost, "/_polo_/auth/token", form, "Content-Type", "application/x-www-form-urlencoded", "Accept", accept)
	}
	if r := post("nope-nope-nope-nope", "application/json"); r.StatusCode != http.StatusUnauthorized || !strings.Contains(string(r.Body), "invalid_token") {
		t.Fatalf("wrong token, JSON: %d %s", r.StatusCode, r.Body)
	}
	r := post(builderToken, "application/json")
	if next := asObject(t, result(t, r))["next"]; r.StatusCode != http.StatusOK || next != "/_polo_/session/x" {
		t.Fatalf("token, JSON: %d %s", r.StatusCode, r.Body)
	}
	if _, ok := cookieValue(r, "PoloAuth"); !ok {
		t.Fatalf("no sign-in cookie: %v", r.Header)
	}
	if r := post("nope-nope-nope-nope", "text/html"); r.StatusCode != http.StatusSeeOther || r.Header.Get("Location") != "/_polo_/auth/login?error=token&next=%2F_polo_%2Fsession%2Fx" {
		t.Fatalf("wrong token, form: %d %s", r.StatusCode, r.Header.Get("Location"))
	}
}
