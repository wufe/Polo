//go:build !windows

package blackbox

import (
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/wufe/polo/internal/polotest"
)

// Admins read the configuration as the files write it and change it: Polo takes an application's
// change within 2 seconds (the answer waits for it), loads an application added to a file without
// a restart, refuses what it would not read, and says when global needs a restart
func TestAdminsChangeTheConfiguration(t *testing.T) {
	t.Parallel()
	fixedSince(t, "the configuration API is new in v2")
	e, admin := adminEnv(t)
	e.auth = []string{"Cookie", admin}
	file := filepath.Join(e.polo.Home, "polo.yml")
	do := func(method string, path string, body interface{}, headers ...string) *polotest.Response {
		return e.polo.Do(nil, method, path, body, append([]string{"Cookie", admin, "Content-Type", "application/json"}, headers...)...)
	}

	overview := asObject(t, result(t, do(http.MethodGet, "/_polo_/api/configuration", nil)))
	files := asArray(t, overview["files"])
	if len(files) != 1 || overview["globalFile"] != file || overview["interval"] != float64(2) {
		t.Fatalf("overview = %v", overview)
	}
	applications := asArray(t, asObject(t, files[0])["applications"])
	app := asObject(t, applications[0])
	if len(applications) != 1 || app["name"] != "app" || app["loaded"] != true || app["applied"] != true || app["isDefault"] != true {
		t.Fatalf("applications = %v", applications)
	}

	r := do(http.MethodGet, "/_polo_/api/configuration/applications/app", nil)
	detail := asObject(t, result(t, r))
	version := r.Header.Get("ETag")
	set := asObject(t, detail["set"])
	effective := asObject(t, detail["effective"])
	defaults := asObject(t, detail["defaults"])
	if set["remote"] != e.repo.Path || set["fetch"] != nil || version == "" {
		t.Fatalf("set = %v (%s)", set, version)
	}
	if asObject(t, effective["fetch"])["interval"] != float64(60) || asObject(t, defaults["healthcheck"])["max_retries"] != float64(5) || asObject(t, effective["healthcheck"])["max_retries"] != float64(10) {
		t.Fatalf("effective = %v\ndefaults = %v", effective, defaults)
	}
	if yaml := detail["yaml"].(string); !strings.HasPrefix(yaml, "applications:\n  - name: app\n") {
		t.Fatalf("yaml:\n%s", yaml)
	}

	// A change: in the file, and in Polo by the time the answer comes
	r = do(http.MethodPatch, "/_polo_/api/configuration/applications/app", `[
		{"op": "replace", "path": "/healthcheck/max_retries", "value": 12},
		{"op": "add", "path": "/recycle/inactivity_timeout", "value": 600}
	]`, "If-Match", version)
	changed := asObject(t, result(t, r))
	if changed["applied"] != true || asObject(t, asObject(t, changed["set"])["recycle"])["inactivity_timeout"] != float64(600) {
		t.Fatalf("after the change: %d %v", r.StatusCode, changed)
	}
	running := asObject(t, e.application("app")["configuration"])
	if asObject(t, running["recycle"])["inactivityTimeout"] != float64(600) || asObject(t, running["healthCheck"])["maxRetries"] != float64(12) {
		t.Fatalf("Polo runs with %v", running)
	}
	written, _ := os.ReadFile(file)
	for _, kept := range []string{"inactivity_timeout: 600", "max_retries: 12", "url: /health"} {
		if !strings.Contains(string(written), kept) {
			t.Fatalf("%q not in the file:\n%s", kept, written)
		}
	}

	// What Polo would not read is not written
	for patch, status := range map[string]int{
		`[{"op": "add", "path": "/branches/-", "value": {"test": "("}}]`:                                         http.StatusUnprocessableEntity,
		`[{"op": "add", "path": "/healthcheck/retry_timeout", "value": 1}]`:                                      http.StatusUnprocessableEntity,
		`[{"op": "remove", "path": "/commands"}]`:                                                                http.StatusUnprocessableEntity,
		`[{"op": "replace", "path": "/name", "value": "APP2"}, {"op": "replace", "path": "/name", "value": ""}]`: http.StatusUnprocessableEntity,
		`[{"op": "add", "path": "/credentials", "value": {"password": "***"}}]`:                                  http.StatusBadRequest,
		`[{"op": "remove", "path": "/commands/start/9"}]`:                                                        http.StatusBadRequest,
		`{"op": "remove", "path": "/target"}`:                                                                    http.StatusBadRequest,
	} {
		if r := do(http.MethodPatch, "/_polo_/api/configuration/applications/app", patch); r.StatusCode != status || reason(r) == "" {
			t.Errorf("%s: %d %s, want %d", patch, r.StatusCode, r.Body, status)
		}
	}
	if r := do(http.MethodPatch, "/_polo_/api/configuration/applications/app", `[{"op": "remove", "path": "/startup"}]`, "If-Match", version); r.StatusCode != http.StatusPreconditionFailed {
		t.Fatalf("an old version: %d %s", r.StatusCode, r.Body)
	}
	if after, _ := os.ReadFile(file); string(after) != string(written) {
		t.Fatalf("a refused change was written:\n%s", after)
	}

	// An application added to the file runs without a restart
	second := map[string]interface{}{"name": "second", "remote": e.repo.Path, "commands": set["commands"], "healthcheck": set["healthcheck"]}
	r = do(http.MethodPost, "/_polo_/api/configuration/applications", map[string]interface{}{"file": "polo.yml", "application": second})
	if added := asObject(t, result(t, r)); added["loaded"] != true || added["applied"] != true || added["index"] != float64(1) {
		t.Fatalf("added: %d %v", r.StatusCode, added)
	}
	e.waitForApp("second")
	second["name"] = "APP"
	if r := do(http.MethodPost, "/_polo_/api/configuration/applications", map[string]interface{}{"file": "polo.yml", "application": second}); r.StatusCode != http.StatusUnprocessableEntity {
		t.Fatalf("a name taken: %d %s", r.StatusCode, r.Body)
	}
	if r := do(http.MethodPost, "/_polo_/api/configuration/applications", map[string]interface{}{"file": "/etc/passwd", "application": second}); r.StatusCode != http.StatusUnprocessableEntity {
		t.Fatalf("another file: %d %s", r.StatusCode, r.Body)
	}

	// Global: written, taken at the next start (max_concurrent_sessions at once)
	global := asObject(t, result(t, do(http.MethodGet, "/_polo_/api/configuration/global", nil)))
	if global["path"] != file || global["restart"] != false || asObject(t, global["defaults"])["max_concurrent_sessions"] != float64(10) {
		t.Fatalf("global = %v", global)
	}
	r = do(http.MethodPatch, "/_polo_/api/configuration/global", `[{"op": "add", "path": "/max_concurrent_sessions", "value": 7}]`)
	if global := asObject(t, result(t, r)); global["restart"] != false || asObject(t, global["set"])["max_concurrent_sessions"] != float64(7) ||
		!strings.Contains(fmt.Sprint(global["warnings"]), "the applications may run 10 sessions together") {
		t.Fatalf("global after a change of max_concurrent_sessions: %d %v", r.StatusCode, global)
	}
	r = do(http.MethodPatch, "/_polo_/api/configuration/global", `[{"op": "add", "path": "/force_colors", "value": true}]`)
	if global := asObject(t, result(t, r)); global["restart"] != true || asObject(t, global["set"])["force_colors"] != true {
		t.Fatalf("global after a change: %d %v", r.StatusCode, global)
	}
	// What would stop Polo at its start is refused
	if r := do(http.MethodPatch, "/_polo_/api/configuration/global", `[{"op": "add", "path": "/auth/cookie_secret", "value": "short"}]`); r.StatusCode != http.StatusUnprocessableEntity || !strings.Contains(reason(r), "cookie_secret") {
		t.Fatalf("a short cookie secret: %d %s", r.StatusCode, r.Body)
	}

	// Only admins
	if r := do(http.MethodPost, "/_polo_/api/users", map[string]string{"name": "bob", "password": "a password for bob", "role": "builder"}); r.StatusCode != http.StatusOK {
		t.Fatalf("add bob: %d %s", r.StatusCode, r.Body)
	}
	bob := passwordSignIn(t, e, "bob", "a password for bob")
	for _, path := range []string{"/_polo_/api/configuration", "/_polo_/api/configuration/global", "/_polo_/api/configuration/applications/app"} {
		if r := e.polo.Get(path, "Cookie", bob); r.StatusCode != http.StatusForbidden {
			t.Fatalf("a builder reads %s: %d", path, r.StatusCode)
		}
	}
}
