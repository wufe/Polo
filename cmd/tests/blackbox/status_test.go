//go:build !windows

package blackbox

import (
	"strings"
	"testing"

	"github.com/wufe/polo/internal/polotest"
)

func TestPing(t *testing.T) {
	t.Parallel()
	e := startEnv(t, envOptions{})
	r := e.polo.Get("/_polo_/api/ping")
	if r.StatusCode != 200 || string(r.Body) != "pong" || !strings.HasPrefix(r.Header.Get("Content-Type"), "text/plain") {
		t.Fatalf("ping = %d %q (%s)", r.StatusCode, r.Body, r.Header.Get("Content-Type"))
	}
}

func TestStatusListsApplicationsBranchesAndTags(t *testing.T) {
	t.Parallel()
	e := startEnv(t, envOptions{prepare: func(repo *polotest.Repository) {
		repo.Commit("feature/one", "Feature one", map[string]string{"one.txt": "1"})
		repo.Tag("v1.0.0", "main")
	}})

	r := e.polo.Get("/_polo_/api/status")
	if r.StatusCode != 200 || !strings.HasPrefix(r.Header.Get("Content-Type"), "application/json") {
		t.Fatalf("status = %d (%s)", r.StatusCode, r.Header.Get("Content-Type"))
	}
	var envelope object
	r.JSON(t, &envelope)
	if envelope["message"] != "Ok" {
		t.Fatalf("message = %v", envelope["message"])
	}
	e.assertShape("status-applications", r,
		"result.applications.branchesMap", "result.applications.tagsMap")

	app := e.application("app")
	conf := asObject(t, app["configuration"])
	if conf["isDefault"] != true || conf["id"] != "app" || len(conf["hash"].(string)) != 6 || conf["remote"] != e.repo.Path {
		t.Fatalf("configuration = %v", conf)
	}
	if conf["target"] != "http://127.0.0.1:{{port}}" {
		t.Fatalf("target = %v", conf["target"])
	}
	branches := asObject(t, app["branchesMap"])
	for _, name := range []string{"main", "feature/one"} {
		branch, ok := branches[name]
		if !ok {
			t.Fatalf("branch %s missing from %v", name, branches)
		}
		b := asObject(t, branch)
		if b["name"] != name || b["hash"] != e.repo.Head(name) || b["author"] != "Polo Tests" {
			t.Fatalf("branch %s = %v", name, b)
		}
	}
	if b := asObject(t, branches["feature/one"]); !strings.HasPrefix(b["message"].(string), "Feature one") {
		t.Fatalf("branch message = %q", b["message"])
	}
	tags := asObject(t, app["tagsMap"])
	if tag, ok := tags["v1.0.0"]; !ok || asObject(t, tag)["hash"] != e.repo.Head("main") {
		t.Fatalf("tags = %v", tags)
	}
	if app["status"] != "ready" || !strings.HasSuffix(app["filename"].(string), ".yml") {
		t.Fatalf("application = %v", app)
	}
	if n := asArray(t, app["notifications"]); len(n) != 0 {
		fixedSince(t, "git fetch failed with \"cannot lock ref\" on modern git")
		t.Fatalf("notifications = %v", n)
	}
}

func TestManagerIsServed(t *testing.T) {
	t.Parallel()
	e := startEnv(t, envOptions{})
	for _, path := range []string{"/_polo_/", "/_polo_/session/some-uuid/", "/_polo_/session/some-uuid/f/main/page"} {
		r := e.polo.Get(path)
		if r.StatusCode != 200 {
			t.Fatalf("GET %s = %d", path, r.StatusCode)
		}
		if len(r.Body) == 0 {
			t.Skip("the client is not built into this binary")
		}
		html := string(r.Body)
		mustContain(t, "the manager page", html, "<html", "/_polo_/public/")
		// The configuration is injected into the page
		mustContain(t, "the manager page", html, `"advancedTerminalOutput":false`, `"integrationsPublicURL":`)
	}
}

func TestManagerAssetsAreServed(t *testing.T) {
	t.Parallel()
	e := startEnv(t, envOptions{})
	page := e.polo.Get("/_polo_/")
	if len(page.Body) == 0 {
		t.Skip("the client is not built into this binary")
	}
	html := string(page.Body)
	start := strings.Index(html, `src="/_polo_/public/`)
	if start < 0 {
		t.Fatalf("no script in the manager page:\n%s", html)
	}
	start += len(`src="`)
	asset := html[start : start+strings.Index(html[start:], `"`)]

	r := e.polo.Get(asset)
	if r.StatusCode != 200 || !strings.Contains(r.Header.Get("Content-Type"), "javascript") {
		t.Fatalf("GET %s = %d (%s)", asset, r.StatusCode, r.Header.Get("Content-Type"))
	}
	if !strings.Contains(r.Header.Get("Cache-Control"), "immutable") {
		t.Fatalf("Cache-Control = %q", r.Header.Get("Cache-Control"))
	}
	if r := e.polo.Get("/_polo_/public/does-not-exist.js"); r.StatusCode != 404 {
		t.Fatalf("missing asset = %d", r.StatusCode)
	}
}
