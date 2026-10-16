//go:build !windows

package blackbox

import (
	"encoding/json"
	"net/http"
	"net/url"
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

// public_sessions: true leaves the applications open, not the manager nor the builds
func TestAuthWithPublicSessions(t *testing.T) {
	t.Parallel()
	fixedSince(t, "S1: v1 has no authentication")
	e := authEnv(t, "  public_sessions: true")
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
