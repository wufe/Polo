//go:build !windows

package blackbox

import (
	"testing"
	"time"

	"github.com/wufe/polo/internal/polotest"
)

// A watched branch is not built again for commits that change only the files watch_ignore lists
func TestWatchedBranchesSkipIgnoredChanges(t *testing.T) {
	fixedSince(t, "watch_ignore is new in v2")
	t.Parallel()
	e := startEnv(t, envOptions{
		files: map[string]string{"docs/guide.md": "guide 1\n", "docs/api.md": "api 1\n", "src/app.txt": "app 1\n"},
		prepare: func(repo *polotest.Repository) {
			repo.Commit("dev", "Dev branch", map[string]string{"src/app.txt": "app dev\n"})
		},
		apps: func(remote string) []polotest.App {
			return []polotest.App{{Name: "app", Remote: remote, IsDefault: true,
				Extra: "fetch:\n  interval: 1\nwatch_ignore:\n  - '*.md'\n  - docs/\n  - '!docs/api.md'\nbranches:\n  - test: ^dev$\n    watch: true"}}
		}})

	var first object
	polotest.Eventually(t, 60*time.Second, "the watched branch to start", func() bool {
		first = e.sessionByCheckout("dev")
		return first != nil && first["status"] == "started"
	})
	sessionAt := func(commit string) bool {
		for _, s := range e.aliveSessions() {
			if s["commitID"] == commit {
				return true
			}
		}
		return false
	}
	if ignore, _ := e.graph()["watchIgnore"].([]interface{}); len(ignore) != 3 {
		t.Fatalf("watchIgnore of the graph: %v", e.graph()["watchIgnore"])
	}

	// Two commits of ignored files, fetched together: the running session keeps serving
	readme := e.repo.Commit("dev", "The readme", map[string]string{"README.md": "test repository, again\n"})
	guide := e.repo.Commit("dev", "The guide", map[string]string{"docs/guide.md": "guide 2\n"})
	polotest.Eventually(t, 20*time.Second, "the commits on the board", func() bool {
		return e.graphCommit("dev", guide) != nil
	})
	never(t, 4*time.Second, "a commit of ignored files was built", func() bool {
		return sessionAt(readme) || sessionAt(guide)
	})
	for _, commit := range []string{readme, guide} {
		c := e.graphCommit("dev", commit)
		if c["watchIgnored"] != true {
			t.Fatalf("watchIgnored of %s = %v", commit, c["watchIgnored"])
		}
		if _, ok := c["touchesPaths"]; ok {
			t.Fatalf("touchesPaths of %s without paths: %v", commit, c["touchesPaths"])
		}
	}
	if s := e.sessionByCheckout("dev"); s == nil || s["uuid"] != first["uuid"] {
		t.Fatalf("the session of dev changed: %v", s)
	}

	// A file the patterns take back: built, and it replaces the first one
	api := e.repo.Commit("dev", "The api", map[string]string{"docs/api.md": "api 2\n"})
	polotest.Eventually(t, 90*time.Second, "a commit of a file taken back to be built", func() bool {
		s := e.sessionByCheckout("dev")
		return s != nil && s["commitID"] == api && s["status"] == "started"
	})
	if c := e.graphCommit("dev", api); c["watchIgnored"] != false {
		t.Fatalf("watchIgnored of %s = %v", api, c["watchIgnored"])
	}

	// An ignored change, then another file: the head is built, with both
	e.repo.Commit("dev", "The guide again", map[string]string{"docs/guide.md": "guide 3\n"})
	code := e.repo.Commit("dev", "The app", map[string]string{"src/app.txt": "app 2\n"})
	polotest.Eventually(t, 90*time.Second, "a commit of another file to be built", func() bool {
		s := e.sessionByCheckout("dev")
		return s != nil && s["commitID"] == code && s["status"] == "started"
	})
}

// The repository's polo.yaml may say watch_ignore: the one of the session's commit decides, and a
// change of the file itself always builds
func TestWatchIgnoreOfTheRepository(t *testing.T) {
	fixedSince(t, "watch_ignore is new in v2")
	t.Parallel()
	e := startEnv(t, envOptions{
		files: map[string]string{"polo.yaml": "watch_ignore:\n  - '*.md'\n  - '*.yaml'\n", "src/app.txt": "app 1\n"},
		prepare: func(repo *polotest.Repository) {
			repo.Commit("dev", "Dev branch", map[string]string{"src/app.txt": "app dev\n"})
		},
		apps: func(remote string) []polotest.App {
			return []polotest.App{{Name: "app", Remote: remote, IsDefault: true,
				Extra: "fetch:\n  interval: 1\nbranches:\n  - test: ^dev$\n    watch: true"}}
		}})

	var first object
	polotest.Eventually(t, 60*time.Second, "the watched branch to start", func() bool {
		first = e.sessionByCheckout("dev")
		return first != nil && first["status"] == "started"
	})
	sessionAt := func(commit string) bool {
		for _, s := range e.aliveSessions() {
			if s["commitID"] == commit {
				return true
			}
		}
		return false
	}

	// Files the polo.yaml lists: not built
	readme := e.repo.Commit("dev", "The readme", map[string]string{"README.md": "test repository, again\n"})
	other := e.repo.Commit("dev", "Another yaml", map[string]string{"config.yaml": "a: 1\n"})
	polotest.Eventually(t, 20*time.Second, "the commits on the board", func() bool {
		return e.graphCommit("dev", other) != nil
	})
	never(t, 4*time.Second, "a commit of files the polo.yaml lists was built", func() bool {
		return sessionAt(readme) || sessionAt(other)
	})
	for _, commit := range []string{readme, other} {
		if c := e.graphCommit("dev", commit); c["watchIgnored"] != true {
			t.Fatalf("watchIgnored of %s = %v", commit, c["watchIgnored"])
		}
	}
	if s := e.sessionByCheckout("dev"); s == nil || s["uuid"] != first["uuid"] {
		t.Fatalf("the session of dev changed: %v", s)
	}

	// The polo.yaml itself, though it is a yaml file: built
	manifest := e.repo.Commit("dev", "Build the docs", map[string]string{"polo.yaml": "watch_ignore:\n  - '*.yaml'\n"})
	polotest.Eventually(t, 90*time.Second, "a change of the polo.yaml to be built", func() bool {
		s := e.sessionByCheckout("dev")
		return s != nil && s["commitID"] == manifest && s["status"] == "started"
	})
	if c := e.graphCommit("dev", manifest); c["watchIgnored"] != false {
		t.Fatalf("watchIgnored of %s = %v", manifest, c["watchIgnored"])
	}

	// Its new watch_ignore lists no .md: a readme builds now
	again := e.repo.Commit("dev", "The readme again", map[string]string{"README.md": "test repository, third\n"})
	polotest.Eventually(t, 90*time.Second, "a readme to be built", func() bool {
		s := e.sessionByCheckout("dev")
		return s != nil && s["commitID"] == again && s["status"] == "started"
	})
}
