//go:build !windows

package blackbox

import (
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/wufe/polo/internal/polotest"
)

// F08: with subdomains.domain set, the host names the session: a branch
// (built on demand, like a smart URL) or a session alias, side by side in one browser
func TestSubdomainsRouteByHost(t *testing.T) {
	t.Parallel()
	fixedSince(t, "F08: subdomain routing is new in v2")
	e := startEnv(t, envOptions{
		globalExtra: []string{"subdomains:", "  domain: preview.test"},
		prepare: func(repo *polotest.Repository) {
			repo.Commit("feature/login", "login page", map[string]string{"login.txt": "login\n"})
		},
	})
	client := e.polo.Client()

	// A branch nobody started: the subdomain asks for its session and shows its build
	r := e.polo.Do(client, http.MethodGet, "/page", nil, "Host", "feature-login.preview.test")
	if r.StatusCode != http.StatusTemporaryRedirect || !strings.HasPrefix(r.Header.Get("Location"), "/_polo_/session/") {
		t.Fatalf("first request: %d %s", r.StatusCode, r.Header.Get("Location"))
	}
	login := e.sessionByCheckout("feature/login")
	if login == nil {
		t.Fatal("no session for feature/login")
	}
	e.waitForStatus(login["uuid"].(string), "started")

	// The session of main, by its alias
	mainSession := e.createSession("main", "app")
	e.waitForStatus(mainSession["uuid"].(string), "started")
	mainHost := strings.ReplaceAll(mainSession["alias"].(string), "_", "-") + ".preview.test"

	// Both at once, no cookie involved
	polotest.Eventually(t, 10*time.Second, "both sessions served by host", func() bool {
		a := e.polo.Do(client, http.MethodGet, "/page", nil, "Host", "feature-login.preview.test:8888")
		b := e.polo.Do(client, http.MethodGet, "/page", nil, "Host", mainHost)
		return a.StatusCode == 200 && strings.Contains(string(a.Body), "<h1>"+login["alias"].(string)+"</h1>") &&
			b.StatusCode == 200 && strings.Contains(string(b.Body), "<h1>"+mainSession["alias"].(string)+"</h1>")
	})
	if cookies := client.Jar.Cookies(mustParseURL(t, e.polo.URL)); len(cookies) != 0 {
		t.Fatalf("subdomains set cookies: %v", cookies)
	}

	// The manager and the API answer on any host
	if r := e.polo.Do(client, http.MethodGet, "/_polo_/api/status", nil, "Host", mainHost); r.StatusCode != 200 {
		t.Fatalf("API on a subdomain: %d", r.StatusCode)
	}
	// Nothing by that name
	if r := e.polo.Do(client, http.MethodGet, "/", nil, "Host", "nobody.preview.test"); r.StatusCode != http.StatusNotFound {
		t.Fatalf("unknown subdomain: %d", r.StatusCode)
	}
	// Other hosts route as before (the main session: none here, so the manager)
	if r := e.polo.Do(client, http.MethodGet, "/page", nil); r.StatusCode != http.StatusTemporaryRedirect {
		t.Fatalf("without subdomain: %d", r.StatusCode)
	}
}

func mustParseURL(t *testing.T, raw string) *url.URL {
	t.Helper()
	u, err := url.Parse(raw)
	if err != nil {
		t.Fatal(err)
	}
	return u
}
