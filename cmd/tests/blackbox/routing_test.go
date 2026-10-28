//go:build !windows

package blackbox

import (
	"compress/gzip"
	"encoding/base64"
	"encoding/json"
	"io"
	"net/http"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/wufe/polo/internal/polotest"
)

// echo is what the test application answers on /echo
type echo struct {
	Label   string            `json:"label"`
	Method  string            `json:"method"`
	Path    string            `json:"path"`
	Query   string            `json:"query"`
	Host    string            `json:"host"`
	Headers map[string]string `json:"headers"`
}

func decodeEcho(t *testing.T, r *polotest.Response) echo {
	t.Helper()
	if r.StatusCode != 200 {
		t.Fatalf("%s %s = %d: %s", r.Request.Method, r.Request.URL, r.StatusCode, r.Body)
	}
	var e echo
	r.JSON(t, &e)
	return e
}

func sessionUUIDFromLocation(t *testing.T, location string) string {
	t.Helper()
	match := regexp.MustCompile(`^/_polo_/session/([0-9a-f-]{36})/`).FindStringSubmatch(location)
	if match == nil {
		t.Fatalf("Location %q is not a session page", location)
	}
	return match[1]
}

func TestSmartURLBuildsTracksAndProxies(t *testing.T) {
	t.Parallel()
	e := startEnv(t, envOptions{prepare: func(repo *polotest.Repository) {
		repo.Commit("feature/x", "Feature x", map[string]string{"x.txt": "x"})
	}})
	client := e.polo.Client()

	// While the session builds, the smart URL leads to its page in the manager
	r := e.polo.Do(client, http.MethodGet, "/s/feature/x/some/page?q=1", nil)
	if r.StatusCode != 307 {
		t.Fatalf("smart URL = %d", r.StatusCode)
	}
	location := r.Header.Get("Location")
	uuid := sessionUUIDFromLocation(t, location)
	if location != "/_polo_/session/"+uuid+"/some/page?q=1" {
		t.Fatalf("Location = %q", location)
	}
	e.waitForStatus(uuid, "started")

	// Once started, it tracks the session and redirects to the path
	r = e.polo.Do(client, http.MethodGet, "/s/feature/x/echo", nil)
	if r.StatusCode != 307 || r.Header.Get("Location") != "/echo" {
		t.Fatalf("smart URL of a started session = %d, Location %q", r.StatusCode, r.Header.Get("Location"))
	}
	if value, ok := cookieValue(r, "PoloSession"); !ok || value != uuid {
		t.Fatalf("PoloSession cookie = %q", value)
	}

	// The tracked session gets the requests
	got := decodeEcho(t, e.polo.Do(client, http.MethodGet, "/echo?a=b", nil))
	session := e.sessionByCheckout("feature/x")
	if got.Label != session["alias"] || got.Path != "/echo" || got.Query != "a=b" || got.Method != "GET" {
		t.Fatalf("proxied request = %+v", got)
	}
	got = decodeEcho(t, e.polo.Do(client, http.MethodPost, "/echo", "body"))
	if got.Method != "POST" {
		t.Fatalf("proxied POST = %+v", got)
	}

	// A smart URL naming a checkout that does not exist goes to the manager
	r = e.polo.Do(e.polo.Client(), http.MethodGet, "/s/no-such-branch", nil)
	if r.StatusCode != 307 || r.Header.Get("Location") != "/_polo_/" {
		t.Fatalf("unknown smart URL = %d, Location %q", r.StatusCode, r.Header.Get("Location"))
	}

	// The query string goes along to a started session too
	fixedSince(t, "v1 drops the query string of a smart URL once its session runs")
	r = e.polo.Do(client, http.MethodGet, "/s/feature/x/echo?a=b", nil)
	if r.StatusCode != 307 || r.Header.Get("Location") != "/echo?a=b" {
		t.Fatalf("smart URL with a query = %d, Location %q", r.StatusCode, r.Header.Get("Location"))
	}
}

func TestLongestCheckoutWinsInSmartURLs(t *testing.T) {
	t.Parallel()
	// A branch and a tag whose name starts with the branch name
	e := startEnv(t, envOptions{prepare: func(repo *polotest.Repository) {
		repo.Commit("release", "Release branch", map[string]string{"r.txt": "r"})
		repo.Commit("release-v1", "Tagged", map[string]string{"v1.txt": "v1"})
		repo.Tag("release/v1", "release-v1")
	}})
	fixedSince(t, "K8: the checkout was chosen at random among the prefixes of the URL")
	for i := 0; i < 3; i++ {
		r := e.polo.Do(nil, http.MethodGet, "/s/release/v1/page", nil)
		uuid := sessionUUIDFromLocation(t, r.Header.Get("Location"))
		r = e.polo.Get("/_polo_/api/session/" + uuid)
		if checkout := asObject(t, result(t, r))["checkout"]; checkout != "release/v1" {
			t.Fatalf("/s/release/v1/page built %v", checkout)
		}
	}
}

func TestPermalinkBuildsTheCommit(t *testing.T) {
	t.Parallel()
	var commit string
	e := startEnv(t, envOptions{prepare: func(repo *polotest.Repository) {
		commit = repo.Commit("feature/p", "Permalinked", map[string]string{"p.txt": "p"})
	}})
	client := e.polo.Client()
	r := e.polo.Do(client, http.MethodGet, "/p/"+e.appHash()+"/"+commit+"/page?x=1", nil)
	if r.StatusCode != 307 {
		t.Fatalf("permalink = %d", r.StatusCode)
	}
	uuid := sessionUUIDFromLocation(t, r.Header.Get("Location"))
	if r.Header.Get("Location") != "/_polo_/session/"+uuid+"/page?x=1" {
		t.Fatalf("Location = %q", r.Header.Get("Location"))
	}
	e.waitForStatus(uuid, "started")
	r = e.polo.Get("/_polo_/api/session/" + uuid)
	session := asObject(t, result(t, r))
	// The commit belongs to a branch: the session is named after it
	if session["checkout"] != commit || session["commitID"] != commit || session["displayName"] != "feature/p" {
		t.Fatalf("permalink session = %v / %v / %v", session["checkout"], session["commitID"], session["displayName"])
	}
	r = e.polo.Do(client, http.MethodGet, "/p/"+e.appHash()+"/"+commit+"/echo", nil)
	if r.StatusCode != 307 || r.Header.Get("Location") != "/echo" {
		t.Fatalf("permalink of a started session = %d, Location %q", r.StatusCode, r.Header.Get("Location"))
	}
	if got := decodeEcho(t, e.polo.Do(client, http.MethodGet, "/echo", nil)); got.Label != session["alias"] {
		t.Fatalf("proxied to %q, want %q", got.Label, session["alias"])
	}
	if r := e.polo.Do(e.polo.Client(), http.MethodGet, "/p/"+e.appHash()+"/0000000000000000000000000000000000000000/x", nil); r.StatusCode != 307 || r.Header.Get("Location") != "/_polo_/" {
		t.Fatalf("permalink to an unknown commit = %d, Location %q", r.StatusCode, r.Header.Get("Location"))
	}
}

func TestForwardLinkProxiesWithoutRedirecting(t *testing.T) {
	t.Parallel()
	e := startEnv(t, envOptions{prepare: func(repo *polotest.Repository) {
		repo.Commit("feature/f", "Forwarded", map[string]string{"f.txt": "f"})
	}})
	client := e.polo.Client()
	r := e.polo.Do(client, http.MethodGet, "/f/feature/f/echo", nil)
	if r.StatusCode != 307 {
		t.Fatalf("forward link while building = %d", r.StatusCode)
	}
	uuid := sessionUUIDFromLocation(t, r.Header.Get("Location"))
	if r.Header.Get("Location") != "/_polo_/session/"+uuid+"/f/feature/f/echo" {
		t.Fatalf("Location = %q", r.Header.Get("Location"))
	}
	e.waitForStatus(uuid, "started")

	got := decodeEcho(t, e.polo.Do(client, http.MethodGet, "/f/feature/f/echo?q=2", nil))
	session := e.sessionByCheckout("feature/f")
	if got.Label != session["alias"] || got.Path != "/echo" || got.Query != "q=2" {
		t.Fatalf("forward link proxied = %+v", got)
	}
	// No cookie: the next request is not tied to the session
	if _, ok := cookieValue(r, "PoloSession"); ok {
		t.Fatal("a forward link set the session cookie")
	}
	// With the application hash in front
	got = decodeEcho(t, e.polo.Do(client, http.MethodGet, "/f/"+e.appHash()+"/feature/f/echo", nil))
	if got.Label != session["alias"] || got.Path != "/echo" {
		t.Fatalf("forward link with the app hash = %+v", got)
	}
}

func TestMainBranchIsServedWithoutACookie(t *testing.T) {
	t.Parallel()
	e := startEnv(t, envOptions{})
	// No main branch configured: the manager
	r := e.polo.Get("/anything")
	if r.StatusCode != 307 || r.Header.Get("Location") != "/_polo_/" {
		t.Fatalf("no main branch: %d, Location %q", r.StatusCode, r.Header.Get("Location"))
	}

	e = startEnv(t, envOptions{apps: func(remote string) []polotest.App {
		return []polotest.App{{Name: "app", Remote: remote, IsDefault: true,
			Extra: "fetch:\n  interval: 1\nbranches:\n  - test: ^main$\n    main: true\n    watch: true"}}
	}})
	// The watched main branch gets built on its own
	var main object
	polotest.Eventually(t, 60*time.Second, "the main branch to start", func() bool {
		main = e.sessionByCheckout("main")
		return main != nil && main["status"] == "started"
	})
	got := decodeEcho(t, e.polo.Get("/echo"))
	if got.Label != main["alias"] {
		t.Fatalf("/echo served by %q, want the main session %q", got.Label, main["alias"])
	}
	// A cookie naming a session that does not exist falls back to the main branch
	got = decodeEcho(t, e.polo.Get("/echo", "Cookie", "PoloSession=00000000-0000-0000-0000-000000000000"))
	if got.Label != main["alias"] {
		t.Fatalf("/echo with an unknown cookie served by %q", got.Label)
	}
	// Watched sessions never expire
	if age := e.sessionStatus(main["uuid"].(string))["age"]; age != float64(-1) {
		t.Fatalf("age of a watched session = %v", age)
	}
	if main["forwardLink"] != "/f/" {
		t.Fatalf("forward link of the main branch = %v", main["forwardLink"])
	}
}

// default_hosts: on its hosts an application's main branch serves what no session claims,
// the default application's everywhere else, never on a host another application owns
func TestDefaultHostsPickTheMainApplication(t *testing.T) {
	t.Parallel()
	fixedSince(t, "default_hosts is new in v2")
	watched := "fetch:\n  interval: 1\nbranches:\n  - test: ^main$\n    main: true\n    watch: true"
	e := startEnv(t, envOptions{apps: func(remote string) []polotest.App {
		return []polotest.App{
			{Name: "app", Remote: remote, IsDefault: true, Extra: watched},
			{Name: "dev", Remote: remote, Extra: "default_hosts:\n  - dev.example.test\n" + watched},
			// Owns its host, but builds nothing on its own
			{Name: "idle", Remote: remote, Extra: "default_hosts:\n  - idle.example.test\nbranches:\n  - test: ^main$\n    main: true"},
		}
	}})
	mainOf := func(application string) object {
		for _, s := range e.aliveSessions() {
			if s["checkout"] == "main" && s["applicationName"] == application && s["status"] == "started" {
				return s
			}
		}
		return nil
	}
	var app, dev object
	polotest.Eventually(t, 60*time.Second, "both main branches to start", func() bool {
		app, dev = mainOf("app"), mainOf("dev")
		return app != nil && dev != nil
	})
	for host, want := range map[string]object{"dev.example.test": dev, "DEV.example.test:8443": dev, "other.example.test": app, "": app} {
		headers := []string{}
		if host != "" {
			headers = append(headers, "Host", host)
		}
		if got := decodeEcho(t, e.polo.Get("/echo", headers...)); got.Label != want["alias"] {
			t.Errorf("/echo on %q served by %q, want %q", host, got.Label, want["alias"])
		}
	}
	// Nothing runs for the host's application: the manager, not the default application
	r := e.polo.Get("/echo", "Host", "idle.example.test")
	if r.StatusCode != 307 || r.Header.Get("Location") != "/_polo_/" {
		t.Fatalf("idle host: %d, Location %q", r.StatusCode, r.Header.Get("Location"))
	}
	// The manager opens on the host's application: the status says which hosts each one has
	hosts := map[string]interface{}{}
	for _, a := range asArray(t, e.status()["applications"]) {
		conf := asObject(t, asObject(t, a)["configuration"])
		hosts[conf["name"].(string)] = conf["defaultHosts"]
	}
	if dev, _ := hosts["dev"].([]interface{}); len(dev) != 1 || dev[0] != "dev.example.test" || hosts["app"] != nil {
		t.Fatalf("defaultHosts in the status: %v", hosts)
	}
}

// The session the helper gets in a page: base64 JSON, in a data block (v2: script policies of the
// pages block inline scripts), or in an inline script (v1)
var helperData = regexp.MustCompile(`id="polo-session-data">"([^"]*)"</script>|atob\(` + "`([^`]*)`" + `\)`)

// hasHelper tells whether the helper was injected into a page
func hasHelper(html string) bool {
	return helperData.MatchString(html)
}

// helperSession decodes the session embedded by the helper into a page
func helperSession(t *testing.T, html string) object {
	t.Helper()
	match := helperData.FindStringSubmatch(html)
	if match == nil {
		t.Fatalf("no session in the helper:\n%s", html)
	}
	decoded, err := base64.StdEncoding.DecodeString(match[1] + match[2])
	if err != nil {
		t.Fatalf("helper session is not base64: %v", err)
	}
	var session object
	if err := json.Unmarshal(decoded, &session); err != nil {
		t.Fatalf("helper session is not JSON: %v: %s", err, decoded)
	}
	return session
}

func TestHelperIsInjectedIntoHTMLPages(t *testing.T) {
	t.Parallel()
	e := startEnv(t, envOptions{})
	if page := e.polo.Get("/_polo_/"); len(page.Body) == 0 {
		t.Skip("the client is not built into this binary")
	}
	session := e.createSession("main", "app")
	uuid := session["uuid"].(string)
	e.waitForStatus(uuid, "started")
	client := e.polo.Client()
	e.polo.Do(client, http.MethodPost, "/_polo_/api/session/"+uuid+"/track", nil)

	r := e.polo.Do(client, http.MethodGet, "/page", nil)
	html := string(r.Body)
	mustContain(t, "the proxied page", html, `<body class="app"><div`, `id="polo-session-helper"`, `/_polo_/public/`, "<h1>")
	if !strings.Contains(html, `data-pos-x="left"`) || !strings.Contains(html, `data-pos-y="bottom"`) {
		t.Fatalf("helper position missing:\n%s", html)
	}
	if embedded := helperSession(t, html); embedded["uuid"] != uuid {
		t.Fatalf("helper session = %v", embedded["uuid"])
	}
	if r.Header.Get("Content-Length") != "" && r.Header.Get("Content-Length") != itoa(len(r.Body)) {
		t.Fatalf("Content-Length %s for %d bytes", r.Header.Get("Content-Length"), len(r.Body))
	}

	// Gzip-encoded pages are decoded, injected and encoded again
	req, _ := http.NewRequest(http.MethodGet, e.polo.URL+"/gzip.html", nil)
	req.Header.Set("Accept-Encoding", "gzip")
	resp, err := client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.Header.Get("Content-Encoding") != "gzip" {
		t.Fatalf("Content-Encoding = %q", resp.Header.Get("Content-Encoding"))
	}
	gz, err := gzip.NewReader(resp.Body)
	if err != nil {
		t.Fatalf("not gzip: %v", err)
	}
	body, _ := io.ReadAll(gz)
	mustContain(t, "the gzip page", string(body), `id="polo-session-helper"`, "<h1>")

	// Other content types are left alone
	if r := e.polo.Do(client, http.MethodGet, "/plain.txt", nil); strings.Contains(string(r.Body), "polo-session-helper") {
		t.Fatalf("helper injected into text/plain: %s", r.Body)
	}
}

func itoa(n int) string {
	b, _ := json.Marshal(n)
	return string(b)
}

func TestHeadersHostAndForwardRules(t *testing.T) {
	t.Parallel()
	e := startEnv(t, envOptions{apps: func(remote string) []polotest.App {
		return []polotest.App{{Name: "app", Remote: remote, IsDefault: true, Extra: `host: app.example.test
headers:
  add:
    - X-Added=added
    - X-Base64=dXNlcjpwYXNz==
  set:
    - X-Set=set
  del:
    - X-Deleted
  replace:
    - X-Replaced=replaced
    - X-Absent=never
forwards:
  - pattern: ^/api/(.*)$
    to: /echo?api=$1
    host: api.example.test
    headers:
      add:
        - X-Forward=yes`}}
	}})
	session := e.createSession("main", "app")
	uuid := session["uuid"].(string)
	e.waitForStatus(uuid, "started")
	client := e.polo.Client()
	e.polo.Do(client, http.MethodPost, "/_polo_/api/session/"+uuid+"/track", nil)

	got := decodeEcho(t, e.polo.Do(client, http.MethodGet, "/echo", nil,
		"X-Deleted", "gone", "X-Replaced", "original", "X-Set", "original"))
	if got.Host != "app.example.test" {
		t.Fatalf("Host = %q", got.Host)
	}
	if got.Headers["X-Added"] != "added" || got.Headers["X-Set"] != "set" || got.Headers["X-Replaced"] != "replaced" {
		t.Fatalf("headers = %v", got.Headers)
	}
	if _, present := got.Headers["X-Deleted"]; present {
		t.Fatalf("X-Deleted was not removed: %v", got.Headers)
	}
	if _, present := got.Headers["X-Absent"]; present {
		t.Fatalf("replace added a header that was not there: %v", got.Headers)
	}

	got = decodeEcho(t, e.polo.Do(client, http.MethodGet, "/api/users", nil))
	if got.Path != "/echo" || got.Query != "api=users" || got.Host != "api.example.test" || got.Headers["X-Forward"] != "yes" {
		t.Fatalf("forwarded request = %+v", got)
	}

	fixedSince(t, "K11: header values containing \"=\" were dropped")
	got = decodeEcho(t, e.polo.Do(client, http.MethodGet, "/echo", nil))
	if got.Headers["X-Base64"] != "dXNlcjpwYXNz==" {
		t.Fatalf("X-Base64 = %q", got.Headers["X-Base64"])
	}
}

// preserve_host gives the session the Host the client asked for; every session learns where
// the request came from (X-Forwarded-*): a proxy in front of Polo on this host is trusted
func TestPreserveHostAndForwardedHeaders(t *testing.T) {
	t.Parallel()
	fixedSince(t, "preserve_host and the X-Forwarded-Host/-Proto headers are new in v2")
	e := startEnv(t, envOptions{apps: func(remote string) []polotest.App {
		return []polotest.App{
			{Name: "app", Remote: remote, IsDefault: true, Extra: "preserve_host: true"},
			{Name: "plain", Remote: remote},
		}
	}})
	preserving := e.createSession("main", "app")["uuid"].(string)
	plain := e.createSession("main", "plain")["uuid"].(string)
	e.waitForStatus(preserving, "started")
	e.waitForStatus(plain, "started")

	// Caddy in front: its headers reach the session, X-Forwarded-For gets Polo's client appended
	got := decodeEcho(t, e.polo.Get("/echo", "Cookie", "PoloSession="+preserving, "Host", "ibis.example.test",
		"X-Forwarded-For", "198.51.100.4", "X-Forwarded-Proto", "https", "X-Forwarded-Host", "ibis.example.test"))
	if got.Host != "ibis.example.test" {
		t.Fatalf("preserve_host: Host = %q", got.Host)
	}
	if got.Headers["X-Forwarded-Proto"] != "https" || got.Headers["X-Forwarded-Host"] != "ibis.example.test" ||
		got.Headers["X-Forwarded-For"] != "198.51.100.4, 127.0.0.1" {
		t.Fatalf("headers of a trusted proxy: %v", got.Headers)
	}

	// Without preserve_host: the host of the target, as before; the forwarded headers say
	// what the client asked for
	got = decodeEcho(t, e.polo.Get("/echo", "Cookie", "PoloSession="+plain, "Host", "ibis.example.test"))
	if !strings.HasPrefix(got.Host, "127.0.0.1:") {
		t.Fatalf("default: Host = %q", got.Host)
	}
	if got.Headers["X-Forwarded-Proto"] != "http" || got.Headers["X-Forwarded-Host"] != "ibis.example.test" || got.Headers["X-Forwarded-For"] != "127.0.0.1" {
		t.Fatalf("forwarded headers filled in: %v", got.Headers)
	}
}

// The X-Forwarded-* headers of a client that is not a trusted proxy are replaced
func TestUntrustedForwardedHeadersAreReplaced(t *testing.T) {
	t.Parallel()
	fixedSince(t, "global.trusted_proxies is new in v2")
	e := startEnv(t, envOptions{globalExtra: []string{"trusted_proxies:", "  - 10.0.0.0/8"}})
	uuid := e.createSession("main", "app")["uuid"].(string)
	e.waitForStatus(uuid, "started")
	got := decodeEcho(t, e.polo.Get("/echo", "Cookie", "PoloSession="+uuid, "Host", "polo.example.test",
		"X-Forwarded-For", "10.9.9.9", "X-Forwarded-Proto", "https", "X-Forwarded-Host", "admin.example.test"))
	if got.Headers["X-Forwarded-Proto"] != "http" || got.Headers["X-Forwarded-Host"] != "polo.example.test" || got.Headers["X-Forwarded-For"] != "127.0.0.1" {
		t.Fatalf("headers of an untrusted client: %v", got.Headers)
	}
}

func TestHelperSessionSurvivesQuotesAndUnicode(t *testing.T) {
	t.Parallel()
	fixedSince(t, "S5: backslashes in the session given to the helper were doubled")
	message := `Fix "quotes", a C:\path and ünïcødé`
	e := startEnv(t, envOptions{prepare: func(repo *polotest.Repository) {
		repo.Commit("feature/quotes", message, map[string]string{"q.txt": "q"})
	}})
	if page := e.polo.Get("/_polo_/"); len(page.Body) == 0 {
		t.Skip("the client is not built into this binary")
	}
	session := e.createSession("feature/quotes", "app")
	uuid := session["uuid"].(string)
	e.waitForStatus(uuid, "started")
	client := e.polo.Client()
	e.polo.Do(client, http.MethodPost, "/_polo_/api/session/"+uuid+"/track", nil)
	embedded := helperSession(t, string(e.polo.Do(client, http.MethodGet, "/page", nil).Body))
	if embedded["commitMessage"] != message+"\n" {
		t.Fatalf("commit message in the helper = %q", embedded["commitMessage"])
	}
}

// A request that is not a browser's (git, a page's own fetch) to a session still starting gets
// a 503 to try again, not the build page; a browser's still goes to the build page
func TestNonBrowsersWaitForAStartingSession(t *testing.T) {
	t.Parallel()
	fixedSince(t, "v1 redirected every request to the build page")
	e := startEnv(t, envOptions{apps: func(remote string) []polotest.App {
		return []polotest.App{{Name: "app", Remote: remote, IsDefault: true, ExtraCommands: []string{"sleep 3"}}}
	}})
	uuid := e.createSession("main", "app")["uuid"].(string)
	r := e.polo.Get("/info/refs", "Cookie", "PoloSession="+uuid)
	if r.StatusCode != http.StatusServiceUnavailable || r.Header.Get("Retry-After") == "" {
		t.Fatalf("git while starting: %d %s", r.StatusCode, r.Header.Get("Location"))
	}
	r = e.polo.Get("/page", "Cookie", "PoloSession="+uuid, "Accept", "text/html")
	if r.StatusCode != http.StatusTemporaryRedirect || !strings.HasPrefix(r.Header.Get("Location"), "/_polo_/session/"+uuid+"/") {
		t.Fatalf("browser while starting: %d %s", r.StatusCode, r.Header.Get("Location"))
	}
}
