//go:build !windows

// Package blackbox tests Polo from the outside: the compiled binary, real git
// repositories and a real application behind it, through HTTP only.
//
// These tests describe the interface v2 must keep: configuration in, HTTP out.
// Run them against another build with POLO_BINARY=/path/to/polo; with
// POLO_BASELINE=1 the assertions about bugs fixed since v1.4 are skipped, so
// the suite can certify that an old release behaves the same everywhere else.
//
// Golden JSON shapes live in testdata/*.shape (go test -update-shapes rewrites them).
package blackbox

import (
	"fmt"
	"net/http"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/wufe/polo/internal/polotest"
)

// isBaseline tells whether the suite runs against a build older than the fixes
func isBaseline() bool {
	return os.Getenv("POLO_BASELINE") != ""
}

// fixedSince skips the rest of a test against a baseline build: what follows
// asserts the fix of a bug the baseline still has
func fixedSince(t *testing.T, finding string) {
	t.Helper()
	if isBaseline() {
		t.Skipf("fixed in v2 (%s): skipped against the baseline build", finding)
	}
}

// object is a decoded JSON object
type object = map[string]interface{}

func asObject(t *testing.T, v interface{}) object {
	t.Helper()
	o, ok := v.(map[string]interface{})
	if !ok {
		t.Fatalf("expected a JSON object, got %T: %v", v, v)
	}
	return o
}

func asArray(t *testing.T, v interface{}) []interface{} {
	t.Helper()
	a, ok := v.([]interface{})
	if !ok {
		t.Fatalf("expected a JSON array, got %T: %v", v, v)
	}
	return a
}

// result decodes a {"message": ..., "result": ...} response and returns its result
func result(t *testing.T, r *polotest.Response) interface{} {
	t.Helper()
	var envelope object
	r.JSON(t, &envelope)
	return envelope["result"]
}

// env is one Polo instance with one repository and its applications
type env struct {
	t       *testing.T
	polo    *polotest.Instance
	repo    *polotest.Repository
	testapp string
	// auth are the headers the helpers send (with global.auth configured)
	auth []string
}

type envOptions struct {
	files map[string]string
	// prepare changes the repository before Polo starts
	prepare      func(repo *polotest.Repository)
	apps         func(remote string) []polotest.App
	globalExtra  []string
	integrations int // port of the integrations server, 0 when disabled
	// auth are the headers the helpers send (Authorization: Bearer …)
	auth []string
	// env are more environment variables for Polo (KEY=value)
	env []string
}

// startEnv creates a repository holding build.sh (plus files) and starts Polo with the
// applications returned by opts.apps (one default application named "app" when nil),
// waiting until they are ready
func startEnv(t *testing.T, opts envOptions) *env {
	t.Helper()
	_, testapp := polotest.Binaries(t)
	files := map[string]string{"build.sh": polotest.BuildScript, "README.md": "test repository\n"}
	for k, v := range opts.files {
		files[k] = v
	}
	repo := polotest.NewRepository(t, files)
	if opts.prepare != nil {
		opts.prepare(repo)
	}
	if opts.apps == nil {
		opts.apps = func(remote string) []polotest.App {
			return []polotest.App{{Name: "app", Remote: remote, IsDefault: true}}
		}
	}
	apps := opts.apps(repo.Path)
	polo := polotest.StartWithEnv(t, opts.env, func(port int, home string) string {
		// POLO_PORT in the global lines is the port of the instance
		global := make([]string, len(opts.globalExtra))
		for i, line := range opts.globalExtra {
			global[i] = strings.ReplaceAll(line, "POLO_PORT", fmt.Sprint(port))
		}
		return polotest.Configuration(port, home, testapp, global, apps...)
	})
	e := &env{t: t, polo: polo, repo: repo, testapp: testapp, auth: opts.auth}
	for _, app := range apps {
		e.waitForApp(app.Name)
	}
	return e
}

// status returns the result of GET /_polo_/api/status
func (e *env) status() object {
	e.t.Helper()
	r := e.polo.Get("/_polo_/api/status", e.auth...)
	if r.StatusCode != 200 {
		e.t.Fatalf("GET /_polo_/api/status = %d", r.StatusCode)
	}
	return asObject(e.t, result(e.t, r))
}

// application returns the application named name from the status
func (e *env) application(name string) object {
	e.t.Helper()
	for _, a := range asArray(e.t, e.status()["applications"]) {
		app := asObject(e.t, a)
		if asObject(e.t, app["configuration"])["name"] == name {
			return app
		}
	}
	return nil
}

func (e *env) waitForApp(name string) {
	e.t.Helper()
	polotest.Eventually(e.t, 30*time.Second, "application "+name+" to be ready", func() bool {
		app := e.application(name)
		if app == nil || app["status"] != "ready" {
			return false
		}
		branches, _ := app["branchesMap"].(map[string]interface{})
		return len(branches) > 0
	})
}

// sessionStatus returns the result of GET /_polo_/api/session/<uuid>/status, nil on 404
func (e *env) sessionStatus(uuid string) object {
	e.t.Helper()
	r := e.polo.Get("/_polo_/api/session/"+uuid+"/status", e.auth...)
	if r.StatusCode == 404 {
		return nil
	}
	if r.StatusCode != 200 {
		e.t.Fatalf("GET status of %s = %d: %s", uuid, r.StatusCode, r.Body)
	}
	return asObject(e.t, result(e.t, r))
}

// waitForStatus waits until the session reaches status
func (e *env) waitForStatus(uuid string, status string) object {
	e.t.Helper()
	var last object
	polotest.Eventually(e.t, 60*time.Second, fmt.Sprintf("session %s to be %s", uuid, status), func() bool {
		last = e.sessionStatus(uuid)
		return last != nil && last["status"] == status
	})
	return last
}

// createSession asks for a session of checkout through the REST API and returns it
func (e *env) createSession(checkout string, app string) object {
	e.t.Helper()
	r := e.polo.Do(nil, http.MethodPost, "/_polo_/api/session/", map[string]string{"checkout": checkout, "applicationName": app}, e.auth...)
	if r.StatusCode != 200 {
		e.t.Fatalf("POST /_polo_/api/session/ %s = %d: %s", checkout, r.StatusCode, r.Body)
	}
	return asObject(e.t, result(e.t, r))
}

// aliveSessions returns the sessions listed by the status
func (e *env) aliveSessions() []object {
	e.t.Helper()
	ret := []object{}
	for _, s := range asArray(e.t, e.status()["sessions"]) {
		ret = append(ret, asObject(e.t, s))
	}
	return ret
}

// sessionByCheckout returns the alive session of checkout, nil if none
func (e *env) sessionByCheckout(checkout string) object {
	e.t.Helper()
	for _, s := range e.aliveSessions() {
		if s["checkout"] == checkout {
			return s
		}
	}
	return nil
}

func (e *env) assertShape(name string, r *polotest.Response, dataKeyedPaths ...string) {
	e.t.Helper()
	shape, err := polotest.MapShape(r.Body, dataKeyedPaths...)
	if err != nil {
		e.t.Fatalf("%s: invalid JSON: %v: %s", name, err, r.Body)
	}
	polotest.AssertShape(e.t, name, shape)
}

func cookieValue(r *polotest.Response, name string) (string, bool) {
	for _, c := range r.Cookies() {
		if c.Name == name {
			return c.Value, true
		}
	}
	return "", false
}

func mustContain(t *testing.T, what string, haystack string, needles ...string) {
	t.Helper()
	for _, needle := range needles {
		if !strings.Contains(haystack, needle) {
			t.Fatalf("%s does not contain %q:\n%s", what, needle, haystack)
		}
	}
}
