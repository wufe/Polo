//go:build !windows

package blackbox

import (
	"net/http"
	"testing"
)

// The build page shows the health check attempts: it reads how the session is checked
func TestSessionHealthcheckConfiguration(t *testing.T) {
	fixedSince(t, "the healthcheck route is new in v2")
	t.Parallel()
	e := startEnv(t, envOptions{})
	session := e.createSession("main", "app")
	uuid := session["uuid"].(string)

	r := e.polo.Get("/_polo_/api/session/" + uuid + "/healthcheck")
	if r.StatusCode != http.StatusOK {
		t.Fatalf("healthcheck: %d %s", r.StatusCode, r.Body)
	}
	h := asObject(t, result(t, r))
	if h["enabled"] != true || h["url"] != "/health" || h["maxRetries"] != float64(10) || h["retryInterval"] != float64(1) {
		t.Fatalf("healthcheck: %v", h)
	}
	e.assertShape("session-healthcheck", r)
	if r := e.polo.Get("/_polo_/api/session/00000000-0000-0000-0000-000000000000/healthcheck"); r.StatusCode != http.StatusNotFound {
		t.Fatalf("healthcheck of an unknown session: %d", r.StatusCode)
	}
}
