//go:build !windows

package blackbox

import (
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/wufe/polo/internal/polotest"
)

const adminPassword = "correct horse battery"

var setupCodePattern = regexp.MustCompile(`[0-9A-Z]{4}-[0-9A-Z]{4}-[0-9A-Z]{4}`)

// setupCode is the code Polo printed in its log and wrote in its folder
func setupCode(t *testing.T, e *env) string {
	t.Helper()
	written, err := os.ReadFile(filepath.Join(e.polo.Home, "setup-code"))
	code := setupCodePattern.FindString(string(written))
	if err != nil || code == "" {
		t.Fatalf("setup code file: %q, %v", written, err)
	}
	if !strings.Contains(e.polo.Log(), "No admin yet: create one at ") || !strings.Contains(e.polo.Log(), code) {
		t.Fatalf("the log has no setup code:\n%s", e.polo.Log())
	}
	return code
}

func postForm(e *env, path string, form url.Values) *polotest.Response {
	return e.polo.Do(nil, http.MethodPost, path, form.Encode(), "Content-Type", "application/x-www-form-urlencoded", "Accept", "application/json")
}

func sessionCookie(t *testing.T, r *polotest.Response) string {
	t.Helper()
	value, ok := cookieValue(r, "PoloAuth")
	if !ok {
		t.Fatalf("no sign-in cookie: %d %s", r.StatusCode, r.Body)
	}
	return "PoloAuth=" + value
}

// A Polo nobody signs in to (as v1) prints a setup code and stays open until it is used; the
// code creates the first admin, who signs in with a password from then on, across restarts
func TestTheFirstAdminIsCreatedWithTheSetupCode(t *testing.T) {
	t.Parallel()
	fixedSince(t, "users and the setup code are new in v2")
	e := startEnv(t, envOptions{})
	code := setupCode(t, e)
	if r := e.polo.Get("/_polo_/api/status"); r.StatusCode != http.StatusOK {
		t.Fatalf("before the setup Polo is open: %d", r.StatusCode)
	}
	methods := asObject(t, result(t, e.polo.Get("/_polo_/auth/methods")))
	if methods["setup"] != true || methods["password"] != false || methods["tokens"] != false {
		t.Fatalf("methods = %v", methods)
	}

	setup := func(code string) *polotest.Response {
		return postForm(e, "/_polo_/auth/setup", url.Values{"code": {code}, "name": {"simone"}, "password": {adminPassword}})
	}
	if r := setup("0000-0000-0000"); r.StatusCode != http.StatusUnauthorized || !strings.Contains(string(r.Body), "invalid_code") {
		t.Fatalf("wrong code: %d %s", r.StatusCode, r.Body)
	}
	r := setup(code)
	if r.StatusCode != http.StatusOK {
		t.Fatalf("setup: %d %s", r.StatusCode, r.Body)
	}
	admin := sessionCookie(t, r)
	if _, err := os.Stat(filepath.Join(e.polo.Home, "setup-code")); !os.IsNotExist(err) {
		t.Fatal("the setup code file is left")
	}

	// From now on Polo asks for a sign-in, the applications too
	if r := e.polo.Get("/_polo_/api/status"); r.StatusCode != http.StatusUnauthorized {
		t.Fatalf("anonymous after the setup: %d", r.StatusCode)
	}
	if r := e.polo.Get("/", "Accept", "text/html"); r.StatusCode != http.StatusFound || !strings.HasPrefix(r.Header.Get("Location"), "/_polo_/auth/login") {
		t.Fatalf("anonymous application after the setup: %d %s", r.StatusCode, r.Header.Get("Location"))
	}
	me := asObject(t, result(t, e.polo.Get("/_polo_/auth/me", "Cookie", admin)))
	if me["name"] != "simone" || me["role"] != "admin" {
		t.Fatalf("me = %v", me)
	}
	// Admins build
	if r := e.polo.Do(nil, http.MethodPost, "/_polo_/api/session/", map[string]string{"checkout": "main", "applicationName": "app"}, "Cookie", admin); r.StatusCode != http.StatusOK {
		t.Fatalf("admin creating a session: %d %s", r.StatusCode, r.Body)
	}
	if r := setup(code); r.StatusCode != http.StatusConflict {
		t.Fatalf("a second setup: %d %s", r.StatusCode, r.Body)
	}

	// The password signs in
	methods = asObject(t, result(t, e.polo.Get("/_polo_/auth/methods")))
	if methods["setup"] != false || methods["password"] != true {
		t.Fatalf("methods after the setup = %v", methods)
	}
	signIn := func(password string) *polotest.Response {
		return postForm(e, "/_polo_/auth/password", url.Values{"name": {"Simone"}, "password": {password}, "next": {"/_polo_/"}})
	}
	if r := signIn("not the password"); r.StatusCode != http.StatusUnauthorized || !strings.Contains(string(r.Body), "invalid_password") {
		t.Fatalf("wrong password: %d %s", r.StatusCode, r.Body)
	}
	byPassword := sessionCookie(t, signIn(adminPassword))
	if r := e.polo.Get("/_polo_/api/status", "Cookie", byPassword); r.StatusCode != http.StatusOK {
		t.Fatalf("signed in with the password: %d", r.StatusCode)
	}

	// polo.db keeps the admin and the key of the cookies: no new code, nobody signed out
	e.polo.Restart()
	if r := e.polo.Get("/_polo_/api/status", "Cookie", admin); r.StatusCode != http.StatusOK {
		t.Fatalf("the cookie after a restart: %d", r.StatusCode)
	}
	if _, err := os.Stat(filepath.Join(e.polo.Home, "setup-code")); !os.IsNotExist(err) {
		t.Fatal("a setup code after a restart, with an admin")
	}
}

// The setup of a Polo that was open can keep its applications open to visitors
func TestTheSetupCanKeepTheApplicationsPublic(t *testing.T) {
	t.Parallel()
	fixedSince(t, "users and the setup code are new in v2")
	e := startEnv(t, envOptions{})
	r := postForm(e, "/_polo_/auth/setup", url.Values{"code": {setupCode(t, e)}, "name": {"simone"}, "password": {adminPassword}, "public": {"true"}})
	if r.StatusCode != http.StatusOK {
		t.Fatalf("setup: %d %s", r.StatusCode, r.Body)
	}
	if r := e.polo.Get("/_polo_/api/status"); r.StatusCode != http.StatusUnauthorized {
		t.Fatalf("anonymous manager after the setup: %d", r.StatusCode)
	}
	if r := e.polo.Get("/", "Accept", "text/html"); r.StatusCode == http.StatusFound && strings.HasPrefix(r.Header.Get("Location"), "/_polo_/auth/login") {
		t.Fatalf("the public application asks for a sign-in: %s", r.Header.Get("Location"))
	}
}

// Tokens without an admin: the code is offered next to them, and they keep working
func TestTheSetupIsOfferedNextToTokens(t *testing.T) {
	t.Parallel()
	fixedSince(t, "users and the setup code are new in v2")
	e := authEnv(t)
	code := setupCode(t, e)
	if r := e.polo.Get("/_polo_/api/status", "Authorization", "Bearer "+builderToken); r.StatusCode != http.StatusOK {
		t.Fatalf("builder token: %d", r.StatusCode)
	}
	r := postForm(e, "/_polo_/auth/setup", url.Values{"code": {code}, "name": {"simone"}, "password": {adminPassword}})
	if r.StatusCode != http.StatusOK {
		t.Fatalf("setup: %d %s", r.StatusCode, r.Body)
	}
	if r := e.polo.Get("/_polo_/api/status", "Authorization", "Bearer "+builderToken); r.StatusCode != http.StatusOK {
		t.Fatalf("builder token after the setup: %d", r.StatusCode)
	}
}
