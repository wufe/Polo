package models

import (
	"net/http/httptest"
	"testing"
)

func TestVariablesApplyTo(t *testing.T) {
	v := Variables{"port": "8080", "name": "brave_turing", "unused": "x"}
	if got := v.ApplyTo("http://127.0.0.1:{{port}}/{{name}}/{{port}}?{{missing}}"); got != "http://127.0.0.1:8080/brave_turing/8080?{{missing}}" {
		t.Fatalf("ApplyTo = %q", got)
	}
}

func TestHeadersApplyTo(t *testing.T) {
	headers := Headers{
		Add:     []Header{"X-Multi=1", "X-Multi=2"},
		Set:     []Header{"X-Set=set"},
		Del:     []string{"X-Gone"},
		Replace: []Header{"X-Present=new", "X-Missing=never"},
	}
	req := httptest.NewRequest("GET", "/", nil)
	req.Header.Set("X-Gone", "1")
	req.Header.Set("X-Present", "old")
	req.Header.Set("X-Set", "old")
	if err := headers.ApplyTo(req); err != nil {
		t.Fatal(err)
	}
	if got := req.Header.Values("X-Multi"); len(got) != 2 {
		t.Fatalf("X-Multi = %v", got)
	}
	if req.Header.Get("X-Set") != "set" || req.Header.Get("X-Present") != "new" || req.Header.Get("X-Missing") != "" || req.Header.Get("X-Gone") != "" {
		t.Fatalf("headers = %v", req.Header)
	}
	// A malformed header is skipped, and reported
	bad := Headers{Add: []Header{"broken", "X-Ok=1"}}
	req = httptest.NewRequest("GET", "/", nil)
	bad.ApplyTo(req)
	if req.Header.Get("X-Ok") != "1" {
		t.Fatalf("valid headers after a malformed one were not applied: %v", req.Header)
	}
}

func TestHelperPositions(t *testing.T) {
	cases := map[HelperPosition][2]string{
		"bottom-right": {"right", "bottom"}, "right-bottom": {"right", "bottom"},
		"top-right": {"right", "top"}, "left-top": {"left", "top"},
		"bottom-left": {"left", "bottom"}, "": {"left", "bottom"}, "nonsense": {"left", "bottom"},
	}
	for position, want := range cases {
		x, y := position.GetStyle()
		if x != want[0] || y != want[1] {
			t.Errorf("%q = %s %s", position, x, y)
		}
	}
}

func TestSessionLinks(t *testing.T) {
	conf, err := NewApplicationConfiguration(minimalConfiguration().
		SetAsDefault(true).
		WithBranch(BuildBranchConfigurationMatch("^main$").SetMain(true)), testMutexBuilder)
	if err != nil {
		t.Fatal(err)
	}
	feature := &Session{Checkout: "feature/x", CommitID: "abc"}
	main := &Session{Checkout: "main", CommitID: "def"}

	if got := mapForwardLink(feature, *conf); got != "/f/feature/x" {
		t.Errorf("forward link of the default app = %q", got)
	}
	if got := mapForwardLink(main, *conf); got != "/f/" {
		t.Errorf("forward link of the main branch = %q", got)
	}
	if got := mapPermalink(feature, *conf); got != "/p/"+conf.Hash+"/abc" {
		t.Errorf("permalink = %q", got)
	}
	if got := mapSmartURL(feature, *conf); got != "/s/feature/x" {
		t.Errorf("smart URL = %q", got)
	}

	conf.IsDefault = false
	if got := mapForwardLink(feature, *conf); got != "/f/"+conf.Hash+"/feature/x" {
		t.Errorf("forward link of another app = %q", got)
	}
	if got := mapForwardLink(main, *conf); got != "/f/"+conf.Hash {
		t.Errorf("forward link of the main branch of another app = %q", got)
	}
	if got := mapSmartURL(feature, *conf); got != "" {
		t.Errorf("smart URL of another app = %q", got)
	}
}

func TestApplicationHashIsStable(t *testing.T) {
	a, _ := NewApplicationConfiguration(minimalConfiguration(), testMutexBuilder)
	if a.ID != "app" || a.Hash != newConfigurationHashFromAppID("app") || len(a.Hash) != 6 {
		t.Fatalf("id %q, hash %q", a.ID, a.Hash)
	}
}

func TestApplicationConfigurationDefaults(t *testing.T) {
	conf, err := NewApplicationConfiguration(minimalConfiguration(), testMutexBuilder)
	if err != nil {
		t.Fatal(err)
	}
	if conf.Target != "http://127.0.0.1:{{port}}" || conf.Fetch.Interval != 60 || conf.MaxConcurrentSessions != 5 ||
		conf.Startup.Timeout != 300 || conf.Recycle.InactivityTimeout != 3600 || !*conf.CleanOnExit ||
		!*conf.DisableTerminalPrompt || !*conf.RecurseSubmodules || conf.Warmup.RetryInterval != 5 {
		t.Fatalf("defaults = %+v", conf)
	}
	for _, missing := range []func(*ApplicationConfiguration){
		func(c *ApplicationConfiguration) { c.Name = "" },
		func(c *ApplicationConfiguration) { c.Remote = "" },
		func(c *ApplicationConfiguration) { c.Commands.Start = nil },
		func(c *ApplicationConfiguration) { c.Commands.Stop = nil },
	} {
		c := minimalConfiguration()
		missing(c)
		if _, err := NewApplicationConfiguration(c, testMutexBuilder); err == nil {
			t.Fatalf("a configuration missing a required field was accepted: %+v", c)
		}
	}
}
