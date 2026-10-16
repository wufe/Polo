//go:build !windows

package blackbox

import (
	"net/http"
	"testing"
)

// The probes of an orchestrator: alive, and ready once the sessions are loaded
func TestHealthAndReadinessProbes(t *testing.T) {
	t.Parallel()
	fixedSince(t, "probes are new in v2")
	e := startEnv(t, envOptions{})

	if r := e.polo.Get("/_polo_/api/healthz"); r.StatusCode != http.StatusOK {
		t.Fatalf("healthz: %d %s", r.StatusCode, r.Body)
	}
	r := e.polo.Get("/_polo_/api/readyz")
	if r.StatusCode != http.StatusOK || string(r.Body) != "ready" {
		t.Fatalf("readyz: %d %s", r.StatusCode, r.Body)
	}
	if r.Header.Get("Cache-Control") != "no-store" {
		t.Fatalf("readyz is cacheable")
	}
}
