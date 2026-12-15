package models

import (
	"slices"
	"strings"
	"testing"
)

func TestNormalizeWatchIgnore(t *testing.T) {
	patterns, warnings := NormalizeWatchIgnore([]string{
		"*.md", "", "   ", "# the docs", "docs/", "!docs/api.md", "\\#hash", "[oops", "src/[x/*.go", "/", "!", "**",
	})
	want := []string{"*.md", "docs/", "!docs/api.md", "\\#hash", "**"}
	if !slices.Equal(patterns, want) {
		t.Errorf("patterns %q, want %q", patterns, want)
	}
	if len(warnings) != 4 {
		t.Fatalf("warnings: %q", warnings)
	}
	for i, w := range []string{"[oops", "src/[x/*.go", "/", "!"} {
		if !strings.HasPrefix(warnings[i], "\""+w+"\":") || !strings.HasSuffix(warnings[i], "(skipped)") {
			t.Errorf("warning %d: %q", i, warnings[i])
		}
	}

	if patterns, warnings := NormalizeWatchIgnore([]string{"# only a comment", ""}); patterns != nil || len(warnings) != 0 {
		t.Errorf("nothing to ignore: %q, %q", patterns, warnings)
	}
}

// An application's watch_ignore is read at load, and what Polo leaves out is warned about
func TestApplicationWatchIgnore(t *testing.T) {
	c := minimalConfiguration()
	c.WatchIgnore = []string{"*.md", "[oops"}
	conf, err := NewApplicationConfiguration(c, testMutexBuilder)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(conf.WatchIgnore, []string{"*.md"}) {
		t.Errorf("watch_ignore %q", conf.WatchIgnore)
	}
	found := false
	for _, w := range conf.Warnings {
		if strings.HasPrefix(w, "application.watch_ignore: \"[oops\"") {
			found = true
		}
	}
	if !found {
		t.Errorf("no warning for an invalid pattern: %q", conf.Warnings)
	}
}

// A repository's polo.yaml may set watch_ignore: it replaces the application's, [] included
func TestRepositoryWatchIgnore(t *testing.T) {
	apply := func(content string) ([]string, []string) {
		t.Helper()
		repository, warnings, err := ParseRepositoryConfiguration([]byte(content), "apps/web")
		if err != nil {
			t.Fatal(err)
		}
		c := minimalConfiguration()
		c.WatchIgnore = []string{"*.txt"}
		conf, err := NewApplicationConfiguration(c, testMutexBuilder)
		if err != nil {
			t.Fatal(err)
		}
		conf.ApplyRepository(repository)
		return conf.WatchIgnore, warnings
	}

	got, warnings := apply("watch_ignore:\n  - '*.md'\n  - '[oops'\n  - '# a comment'\n")
	if !slices.Equal(got, []string{"*.md"}) {
		t.Errorf("the file's watch_ignore: %q", got)
	}
	if len(warnings) != 1 || !strings.HasPrefix(warnings[0], "watch_ignore: \"[oops\"") {
		t.Errorf("warnings: %q", warnings)
	}
	if got, _ := apply("watch_ignore: []\n"); got == nil || len(got) != 0 {
		t.Errorf("an empty watch_ignore: %q, want none (every change builds)", got)
	}
	if got, _ := apply("healthcheck:\n  url: /\n"); !slices.Equal(got, []string{"*.txt"}) {
		t.Errorf("a file without watch_ignore: %q, want the application's", got)
	}
}

// The polo.yaml of the application's folder is never ignored, while the sessions take it
func TestRepositoryManifests(t *testing.T) {
	c := minimalConfiguration()
	c.Paths = []string{"apps/web", "apps/lib"}
	conf, err := NewApplicationConfiguration(c, testMutexBuilder)
	if err != nil {
		t.Fatal(err)
	}
	if got := conf.RepositoryManifests(); !slices.Equal(got, []string{"apps/web/polo.yaml", "apps/web/polo.yml"}) {
		t.Errorf("manifests with paths: %q", got)
	}
	conf.Paths, conf.RepositoryPath = nil, ""
	if got := conf.RepositoryManifests(); !slices.Equal(got, []string{"polo.yaml", "polo.yml"}) {
		t.Errorf("manifests at the root: %q", got)
	}
	off := false
	conf.RepositoryConfiguration = &off
	if got := conf.RepositoryManifests(); got != nil {
		t.Errorf("manifests with repository_configuration: false: %q", got)
	}
}
