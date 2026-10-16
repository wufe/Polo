//go:build !windows

package blackbox

import (
	"net/http"
	"testing"
)

// The router's own behaviour, visible to clients: redirects to the canonical path,
// 405 with Allow, automatic OPTIONS, and anything unknown handed to the proxy
func TestRouterRedirectsAndMethods(t *testing.T) {
	t.Parallel()
	e := startEnv(t, envOptions{})
	cases := []struct {
		method, path string
		status       int
		location     string
		allow        string
	}{
		{"GET", "/_polo_", 301, "/_polo_/", ""},
		{"GET", "/_polo_/api/status/", 301, "/_polo_/api/status", ""},
		{"GET", "/_POLO_/api/status", 301, "/_polo_/api/status", ""},
		{"GET", "/_polo_//api/status", 301, "/_polo_/api/status", ""},
		{"GET", "/_polo_/public", 301, "/_polo_/public/", ""},
		{"GET", "/_polo_/session", 301, "/_polo_/session/", ""},
		{"POST", "/_polo_/api/session", 307, "/_polo_/api/session/", ""},
		{"PUT", "/_polo_/api/status", 405, "", "GET, OPTIONS"},
		{"HEAD", "/_polo_/api/ping", 405, "", "GET, OPTIONS"},
		{"OPTIONS", "/_polo_/api/status", 200, "", "GET, OPTIONS"},
		// Unknown Polo paths: no session, the manager
		{"GET", "/_polo_/api/nothing", 307, "/_polo_/", ""},
		{"GET", "/_polo_/api/session", 307, "/_polo_/", ""},
	}
	for _, c := range cases {
		r := e.polo.Do(nil, c.method, c.path, nil)
		if r.StatusCode != c.status || r.Header.Get("Location") != c.location || r.Header.Get("Allow") != c.allow {
			t.Errorf("%s %s = %d, Location %q, Allow %q; want %d, %q, %q", c.method, c.path,
				r.StatusCode, r.Header.Get("Location"), r.Header.Get("Allow"), c.status, c.location, c.allow)
		}
	}
}

// Paths of the proxied application are passed on as they are: not cleaned, not redirected
func TestProxiedPathsAreNotCleaned(t *testing.T) {
	t.Parallel()
	e := startEnv(t, envOptions{})
	session := e.createSession("main", "app")
	uuid := session["uuid"].(string)
	e.waitForStatus(uuid, "started")
	client := e.polo.Client()
	e.polo.Do(client, http.MethodPost, "/_polo_/api/session/"+uuid+"/track", nil)
	for _, path := range []string{"/echo//double", "/echo/", "/ECHO", "/echo/./dot"} {
		r := e.polo.Do(client, http.MethodGet, path, nil)
		if r.StatusCode != 200 {
			t.Errorf("GET %s = %d, Location %q", path, r.StatusCode, r.Header.Get("Location"))
			continue
		}
		if got := decodeEcho(t, r); got.Path != path {
			t.Errorf("GET %s reached the application as %s", path, got.Path)
		}
	}
	for _, method := range []string{"PUT", "PATCH", "DELETE", "HEAD", "OPTIONS"} {
		r := e.polo.Do(client, method, "/echo", nil)
		if r.StatusCode != 200 {
			t.Errorf("%s /echo = %d", method, r.StatusCode)
		}
	}
}
