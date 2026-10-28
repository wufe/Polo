package models

import (
	"strings"
	"sync"
	"testing"

	"github.com/wufe/polo/pkg/utils"
)

func testMutexBuilder() utils.RWLocker { return &sync.RWMutex{} }

func minimalConfiguration() *ApplicationConfiguration {
	return BuildApplicationConfiguration("app").
		WithRemote("https://example.com/repo.git").
		WithStartCommand("echo start").
		WithStopCommand("echo stop")
}

func TestHeaderParse(t *testing.T) {
	cases := []struct {
		header     Header
		key, value string
		ok         bool
	}{
		{"X-Powered-By=Polo", "X-Powered-By", "Polo", true},
		// Regression: values containing "=" were rejected (K11)
		{"Authorization=Basic dXNlcjpwYXNz==", "Authorization", "Basic dXNlcjpwYXNz==", true},
		{"Cookie=a=1; b=2", "Cookie", "a=1; b=2", true},
		{"X-Empty=", "X-Empty", "", true},
		{"missing-separator", "", "", false},
		{"=no-key", "", "", false},
	}
	for _, c := range cases {
		key, value, err := c.header.Parse()
		if (err == nil) != c.ok || key != c.key || value != c.value {
			t.Errorf("Parse(%q) = %q, %q, %v", c.header, key, value, err)
		}
	}
}

func TestHealthcheckIsEnabledByDefault(t *testing.T) {
	conf, err := NewApplicationConfiguration(minimalConfiguration(), testMutexBuilder)
	if err != nil {
		t.Fatal(err)
	}
	if !conf.Healthcheck.IsEnabled() {
		t.Fatal("healthcheck should be enabled unless disabled explicitly")
	}
	disabled := false
	c := minimalConfiguration()
	c.Healthcheck.Enabled = &disabled
	conf, err = NewApplicationConfiguration(c, testMutexBuilder)
	if err != nil {
		t.Fatal(err)
	}
	if conf.Healthcheck.IsEnabled() {
		t.Fatal("healthcheck.enabled: false should disable it")
	}
}

// Regression: an invalid branches[].test was compiled with MustCompile at build time,
// crashing the request (K2). It is now rejected when loading.
func TestInvalidBranchPatternIsRejected(t *testing.T) {
	c := minimalConfiguration().WithBranch(BuildBranchConfigurationMatch("feature/(unclosed"))
	_, err := NewApplicationConfiguration(c, testMutexBuilder)
	if err == nil || !strings.Contains(err.Error(), "application.branches[0].test is not a valid regex") {
		t.Fatalf("err = %v", err)
	}
}

func TestMalformedHeadersAreWarnings(t *testing.T) {
	c := minimalConfiguration()
	c.Headers.Add = []Header{"no-separator"}
	conf, err := NewApplicationConfiguration(c, testMutexBuilder)
	if err != nil {
		t.Fatalf("a malformed header should not prevent loading: %v", err)
	}
	if len(conf.Warnings) != 1 || !strings.Contains(conf.Warnings[0], "application.headers") {
		t.Fatalf("warnings = %q", conf.Warnings)
	}
}

func TestBrokenBranchForwardsAreSkipped(t *testing.T) {
	branch := BuildBranchConfigurationMatch("^feature/")
	branch.Forwards = []Forward{
		{Pattern: "(unclosed", To: "/x"},
		{Pattern: "^/api/(.*)$", To: "http://127.0.0.1:{{port}}/$1"},
	}
	conf, err := NewApplicationConfiguration(minimalConfiguration().WithBranch(branch), testMutexBuilder)
	if err != nil {
		t.Fatalf("err = %v", err)
	}
	forwards := conf.Branches[0].Forwards
	if len(forwards) != 1 || forwards[0].Pattern != "^/api/(.*)$" || forwards[0].Protocol != "HTTP" {
		t.Fatalf("forwards = %+v", forwards)
	}
	if len(conf.Warnings) != 1 || !strings.Contains(conf.Warnings[0], "application.branches[0].forwards[0].pattern") {
		t.Fatalf("warnings = %q", conf.Warnings)
	}
}

// Regression: a branch overriding only some healthcheck fields replaced the whole
// healthcheck, leaving status 0 and max_retries 0: it always failed (K13)
func TestBranchHealthcheckOverrideKeepsApplicationValues(t *testing.T) {
	conf, err := NewApplicationConfiguration(minimalConfiguration(), testMutexBuilder)
	if err != nil {
		t.Fatal(err)
	}
	conf.OverrideWith(SharedConfiguration{Healthcheck: Healthcheck{RequestConfiguration: RequestConfiguration{URL: "/health"}}})
	h := conf.Healthcheck
	if h.URL != "/health" || h.Status != 200 || h.Method != "GET" || h.MaxRetries != 5 || h.RetryInterval != 30 || h.Timeout != 20 {
		t.Fatalf("healthcheck = %+v", h)
	}
}

func TestBranchOverridesHelperPatternsAndForwards(t *testing.T) {
	conf, err := NewApplicationConfiguration(minimalConfiguration(), testMutexBuilder)
	if err != nil {
		t.Fatal(err)
	}
	conf.OverrideWith(SharedConfiguration{
		Helper:   Helper{Injection: HelperInjection{Only: []string{"^/only$"}}},
		Forwards: []Forward{{Protocol: "HTTP", Pattern: "^/api", To: "/v2"}},
	})
	if got := conf.CompiledHelperInjectionPatterns(); len(got) != 1 || !got[0].MatchString("/only") {
		t.Fatalf("helper patterns = %v", got)
	}
	if got := conf.CompiledForwardPatterns(); len(got) != 1 || got[0].Forward.To != "/v2" {
		t.Fatalf("forward patterns = %v", got)
	}
}

func TestConfigurationAreEqualIgnoresMutexes(t *testing.T) {
	a, _ := NewApplicationConfiguration(minimalConfiguration(), testMutexBuilder)
	b, _ := NewApplicationConfiguration(minimalConfiguration(), testMutexBuilder)
	a.RLock()
	defer a.RUnlock()
	if !ConfigurationAreEqual(*a, *b) {
		t.Fatal("equal configurations compared as different")
	}
}

func TestBranchesWithNilLogger(t *testing.T) {
	// Regression: the session mapper passes a nil logger (K14)
	branches := Branches{*BuildBranchConfigurationMatch("[").SetMain(true), *BuildBranchConfigurationMatch("^main$").SetMain(true)}
	if !branches.BranchIsMain("main", nil) {
		t.Fatal("main should be the main branch")
	}
}

func TestRecycleReplace(t *testing.T) {
	c := minimalConfiguration()
	c.Recycle.Replace = "recreate"
	if _, err := NewApplicationConfiguration(c, testMutexBuilder); err == nil || !strings.Contains(err.Error(), "application.recycle.replace") {
		t.Fatalf("unknown strategy: err = %v", err)
	}
	branch := BuildBranchConfigurationMatch("^main$")
	branch.Recycle.Replace = "stopfirst"
	if _, err := NewApplicationConfiguration(minimalConfiguration().WithBranch(branch), testMutexBuilder); err == nil ||
		!strings.Contains(err.Error(), "application.branches[0].recycle.replace") {
		t.Fatalf("unknown strategy of a branch: err = %v", err)
	}

	// A branch may stop first while the application overlaps
	branch.Recycle.Replace = ReplaceStopFirst
	conf, err := NewApplicationConfiguration(minimalConfiguration().WithBranch(branch), testMutexBuilder)
	if err != nil {
		t.Fatal(err)
	}
	if conf.Recycle.StopsFirst() {
		t.Fatal("the application stops first")
	}
	conf.OverrideWith(conf.Branches[0].SharedConfiguration)
	if !conf.Recycle.StopsFirst() {
		t.Fatal("the branch does not stop first")
	}
}

func TestDefaultHostsAreHostNames(t *testing.T) {
	c := minimalConfiguration()
	c.DefaultHosts = []string{"Dev.Bembi.dev", "ibis.bminds.io:443", "app.example.com.", "https://ibis.bminds.io/", ""}
	conf, err := NewApplicationConfiguration(c, testMutexBuilder)
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"dev.bembi.dev", "ibis.bminds.io", "app.example.com"}
	if strings.Join(conf.DefaultHosts, " ") != strings.Join(want, " ") {
		t.Fatalf("default_hosts = %q, want %q", conf.DefaultHosts, want)
	}
	if len(conf.Warnings) != 2 || !strings.Contains(conf.Warnings[0], "https://ibis.bminds.io/") {
		t.Fatalf("a URL and an empty host should be skipped with a warning: %q", conf.Warnings)
	}
	for host, want := range map[string]bool{"dev.bembi.dev": true, "DEV.bembi.dev:8443": true, "ibis.bminds.io": true, "bembi.dev": false, "x.dev.bembi.dev": false} {
		if got := conf.IsDefaultOn(host); got != want {
			t.Errorf("IsDefaultOn(%q) = %v", host, got)
		}
	}
}

func TestPathsAreNormalized(t *testing.T) {
	c := minimalConfiguration()
	c.Paths = []string{"packages/ui/", "./apps/web", "apps/web", "apps/web/src", "/abs", "docs/*", "../up", "a/../b", "", "."}
	conf, err := NewApplicationConfiguration(c, testMutexBuilder)
	if err != nil {
		t.Fatal(err)
	}
	if want := "apps/web packages/ui"; strings.Join(conf.Paths, " ") != want {
		t.Fatalf("paths = %q, want %q", conf.Paths, want)
	}
	// apps/web/src (inside), /abs, docs/*, ../up, a/../b, "" and "."
	if len(conf.Warnings) != 7 {
		t.Fatalf("warnings: %q", conf.Warnings)
	}

	c = minimalConfiguration()
	c.Paths = []string{"/"}
	if conf, _ = NewApplicationConfiguration(c, testMutexBuilder); conf.Paths != nil {
		t.Fatalf("no valid path left should mean the whole repository: %q", conf.Paths)
	}
}

// The variables the secrets of the configuration read, for the builds to go without them
func TestSecretVariables(t *testing.T) {
	global := GlobalConfiguration{
		Auth: AuthConfiguration{
			Tokens:       []AuthToken{{Name: "owner", Token: "${POLO_OWNER_TOKEN}"}, {Name: "ci", Token: "literal-token"}},
			CookieSecret: " ${POLO_COOKIE_SECRET} ",
			OIDC:         &OIDCConfiguration{ClientSecret: "${OIDC_SECRET}"},
		},
		Webhooks: WebhooksConfiguration{GitHub: WebhookConfiguration{Secret: "${GITHUB_WEBHOOK}"}},
	}
	if got, want := strings.Join(global.SecretVariables(), " "), "POLO_COOKIE_SECRET GITHUB_WEBHOOK POLO_OWNER_TOKEN OIDC_SECRET"; got != want {
		t.Errorf("global: %q, want %q", got, want)
	}
	app := ApplicationConfiguration{Credentials: &Credentials{Password: "${IBIS_GIT_KEY}"}}
	if got := app.SecretVariables(); len(got) != 1 || got[0] != "IBIS_GIT_KEY" {
		t.Errorf("application: %q", got)
	}
	if got := (ApplicationConfiguration{}).SecretVariables(); len(got) != 0 {
		t.Errorf("no credentials: %q", got)
	}
}

func TestCredentials(t *testing.T) {
	c := minimalConfiguration()
	c.Credentials = &Credentials{Password: "${IBIS_GIT_KEY}"}
	conf, err := NewApplicationConfiguration(c, testMutexBuilder)
	if err != nil {
		t.Fatal(err)
	}
	if conf.Credentials == nil || conf.Credentials.Username != "git" || conf.Credentials.Password != "${IBIS_GIT_KEY}" {
		t.Fatalf("credentials: %+v", conf.Credentials)
	}
	if len(conf.Warnings) != 0 {
		t.Fatalf("warnings: %q", conf.Warnings)
	}

	// Not for an ssh remote, nor without a password
	c = minimalConfiguration()
	c.Remote = "git@github.com:wufe/polo.git"
	c.Credentials = &Credentials{Password: "x"}
	if conf, _ = NewApplicationConfiguration(c, testMutexBuilder); conf.Credentials != nil || len(conf.Warnings) != 1 {
		t.Fatalf("ssh remote: %+v %q", conf.Credentials, conf.Warnings)
	}
	c = minimalConfiguration()
	c.Credentials = &Credentials{Username: "git"}
	if conf, _ = NewApplicationConfiguration(c, testMutexBuilder); conf.Credentials != nil || len(conf.Warnings) != 1 {
		t.Fatalf("no password: %+v %q", conf.Credentials, conf.Warnings)
	}
	c = minimalConfiguration()
	c.Credentials = &Credentials{Password: "a\nb"}
	if _, err := NewApplicationConfiguration(c, testMutexBuilder); err == nil {
		t.Fatal("a line break in the password should be refused")
	}
}

// A secret left in a remote's URL is warned about once, at load, and masked where Polo
// shows the remote; a remote without one comes out as it is
func TestSecretInRemote(t *testing.T) {
	c := minimalConfiguration()
	c.Remote = "https://git:s3cret-key@ibis.example/git/Projects/mono"
	conf, err := NewApplicationConfiguration(c, testMutexBuilder)
	if err != nil {
		t.Fatal(err)
	}
	if len(conf.Warnings) != 1 || !strings.Contains(conf.Warnings[0], "credentials.password") || strings.Contains(conf.Warnings[0], "s3cret") {
		t.Fatalf("warnings: %q", conf.Warnings)
	}
	if got := conf.ToOutput().Remote; got != "https://git:***@ibis.example/git/Projects/mono" {
		t.Fatalf("output remote: %q", got)
	}
	plain, err := NewApplicationConfiguration(minimalConfiguration(), testMutexBuilder)
	if err != nil {
		t.Fatal(err)
	}
	if got := plain.ToOutput().Remote; got != "https://example.com/repo.git" {
		t.Fatalf("a remote without a secret changed: %q", got)
	}
}

// access: signed_in or public, per application and per branch; unset, auth.public_sessions
// decides
func TestAccess(t *testing.T) {
	c := minimalConfiguration()
	c.Access = "private"
	if _, err := NewApplicationConfiguration(c, testMutexBuilder); err == nil || !strings.Contains(err.Error(), "application.access") {
		t.Fatalf("unknown access: err = %v", err)
	}
	branch := BuildBranchConfigurationMatch("^preview/")
	branch.Access = "everybody"
	if _, err := NewApplicationConfiguration(minimalConfiguration().WithBranch(branch), testMutexBuilder); err == nil ||
		!strings.Contains(err.Error(), "application.branches[0].access") {
		t.Fatalf("unknown access of a branch: err = %v", err)
	}

	branch.Access = AccessSignedIn
	conf, err := NewApplicationConfiguration(minimalConfiguration().WithBranch(branch), testMutexBuilder)
	if err != nil {
		t.Fatal(err)
	}
	if !conf.IsPublic(true) || conf.IsPublic(false) {
		t.Fatal("unset: public_sessions decides")
	}
	conf.OverrideWith(conf.Branches[0].SharedConfiguration)
	if conf.IsPublic(true) {
		t.Fatal("the branch's signed_in is public")
	}
	conf.OverrideWith(SharedConfiguration{Access: AccessPublic})
	if !conf.IsPublic(false) {
		t.Fatal("public needs public_sessions")
	}
}
