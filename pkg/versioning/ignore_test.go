package versioning

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

// The patterns read as in a .gitignore at the root of the repository
func TestIgnoredFiles(t *testing.T) {
	cases := []struct {
		patterns []string
		file     string
		ignored  bool
	}{
		// A name without a slash: anywhere
		{[]string{"*.md"}, "README.md", true},
		{[]string{"*.md"}, "docs/guide/intro.md", true},
		{[]string{"*.md"}, "docs/guide/intro.mdx", false},
		// A folder, anywhere, and what it holds
		{[]string{"docs/"}, "docs/intro.md", true},
		{[]string{"docs/"}, "apps/web/docs/intro.md", true},
		{[]string{"docs/"}, "docs", false},
		{[]string{"docs"}, "docs", true},
		// A slash at the start or in the middle: from the root
		{[]string{"/CHANGELOG.md"}, "CHANGELOG.md", true},
		{[]string{"/CHANGELOG.md"}, "apps/web/CHANGELOG.md", false},
		{[]string{"apps/web/*.md"}, "apps/web/README.md", true},
		{[]string{"apps/web/*.md"}, "apps/web/src/README.md", false},
		{[]string{"apps/web/*.md"}, "x/apps/web/README.md", false},
		// **
		{[]string{"**/fixtures/**"}, "apps/web/fixtures/a/b.json", true},
		{[]string{"apps/**/test"}, "apps/web/src/test/a.ts", true},
		{[]string{"apps/**/test"}, "apps/web/src/tests/a.ts", false},
		{[]string{".github/**"}, ".github/workflows/ci.yml", true},
		// The last pattern a file matches decides; ! takes a file back, in an ignored folder too
		{[]string{"*.md", "!/README.md"}, "README.md", false},
		{[]string{"*.md", "!/README.md"}, "docs/README.md", true},
		{[]string{"docs/", "!docs/api.md"}, "docs/api.md", false},
		{[]string{"docs/", "!docs/api.md"}, "docs/intro.md", true},
		{[]string{"!docs/api.md", "docs/"}, "docs/api.md", true},
		// Character classes, escapes
		{[]string{"*.[oa]"}, "lib/x.o", true},
		{[]string{"*.[oa]"}, "lib/x.c", false},
		{[]string{"\\!important.txt"}, "!important.txt", true},
		// Kept files are never ignored
		{[]string{"*.yaml"}, "apps/web/polo.yaml", true},
		// Nothing
		{nil, "README.md", false},
	}
	for _, c := range cases {
		if got := NewIgnoredFiles(c.patterns).Ignores(c.file); got != c.ignored {
			t.Errorf("%q ignores %s: %v, want %v", c.patterns, c.file, got, c.ignored)
		}
	}
	kept := NewIgnoredFiles([]string{"*.yaml"}, "apps/web/polo.yaml")
	if kept.Ignores("apps/web/polo.yaml") || !kept.Ignores("apps/api/polo.yaml") {
		t.Errorf("the kept polo.yaml: %v, another: %v", kept.Ignores("apps/web/polo.yaml"), kept.Ignores("apps/api/polo.yaml"))
	}
}

func TestChangesToBuild(t *testing.T) {
	paths := []string{"apps/web"}
	md := NewIgnoredFiles([]string{"*.md", "apps/web/stories/"})
	cases := []struct {
		what    string
		changed []string
		paths   []string
		ignored IgnoredFiles
		build   bool
	}{
		{"neither paths nor ignored files", []string{"README.md"}, nil, IgnoredFiles{}, true},
		{"an empty change, neither", nil, nil, IgnoredFiles{}, true},
		{"only ignored files", []string{"README.md", "docs/a.md"}, nil, md, false},
		{"an ignored file and another", []string{"README.md", "src/main.go"}, nil, md, true},
		{"an empty change, with ignored files", nil, nil, md, false},
		{"under the paths, ignored", []string{"apps/web/README.md", "apps/web/stories/button.tsx"}, paths, md, false},
		{"under the paths, not ignored", []string{"apps/web/README.md", "apps/web/src/app.tsx"}, paths, md, true},
		{"outside the paths, not ignored", []string{"apps/api/main.go", "apps/web/README.md"}, paths, md, false},
		{"a root file, not ignored", []string{"package.json"}, paths, md, true},
		{"paths only, as ChangesUnderPaths", []string{"apps/web/README.md"}, paths, IgnoredFiles{}, true},
		{"paths only, outside", []string{"apps/api/main.go"}, paths, IgnoredFiles{}, false},
	}
	for _, c := range cases {
		if got := ChangesToBuild(c.changed, c.paths, c.ignored); got != c.build {
			t.Errorf("%s: builds %v, want %v", c.what, got, c.build)
		}
	}
}

// Each commit of the graph tells whether it changes only ignored files, in the checkout of the paths
func TestGraphTellsTheCommitsOfIgnoredFiles(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not installed")
	}
	dir := t.TempDir()
	commit := func(message string, files ...string) string {
		for _, f := range files {
			os.MkdirAll(filepath.Join(dir, filepath.Dir(f)), 0755)
			os.WriteFile(filepath.Join(dir, f), []byte(message), 0644)
			runGit(t, dir, "add", f)
		}
		runGit(t, dir, "commit", "-q", "--allow-empty", "-m", message)
		return runGit(t, dir, "rev-parse", "HEAD")
	}
	runGit(t, dir, "init", "-q", "-b", "main")
	first := commit("first", "apps/web/index.ts", "apps/api/main.go")
	readme := commit("readme", "apps/web/README.md")
	code := commit("code", "apps/web/index.ts", "apps/web/README.md")
	outside := commit("outside", "apps/api/main.go")
	empty := commit("empty")

	type answer struct{ touches, ignored *bool }
	read := func(opts GraphOptions) map[string]answer {
		t.Helper()
		opts.Main, opts.Branches = "main", map[string]string{"main": empty}
		graph, err := BuildGraph(dir, opts)
		if err != nil {
			t.Fatal(err)
		}
		answers := map[string]answer{}
		for _, c := range graph.Refs[0].Commits {
			answers[c.Hash] = answer{c.TouchesPaths, c.WatchIgnored}
		}
		return answers
	}
	yes, no := true, false
	check := func(what string, got answer, touches, ignored *bool) {
		t.Helper()
		same := func(a, b *bool) bool { return (a == nil) == (b == nil) && (a == nil || *a == *b) }
		if !same(got.touches, touches) || !same(got.ignored, ignored) {
			show := func(b *bool) any {
				if b == nil {
					return nil
				}
				return *b
			}
			t.Errorf("%s: touchesPaths %v, watchIgnored %v; want %v, %v", what, show(got.touches), show(got.ignored), show(touches), show(ignored))
		}
	}

	ignore := []string{"*.md"}
	onMain := func(patterns []string, keep ...string) map[string]WatchIgnore {
		return map[string]WatchIgnore{"main": {Patterns: patterns, Keep: keep}}
	}
	withPaths := read(GraphOptions{Paths: []string{"apps/web"}, Ignore: onMain(ignore)})
	check("the first commit", withPaths[first], &yes, &no)
	check("a readme", withPaths[readme], &yes, &yes)
	check("code and a readme", withPaths[code], &yes, &no)
	check("outside the paths", withPaths[outside], &no, &no)
	check("an empty commit", withPaths[empty], &no, &no)

	withoutPaths := read(GraphOptions{Ignore: onMain(ignore)})
	check("a readme, no paths", withoutPaths[readme], nil, &yes)
	check("another folder, no paths", withoutPaths[outside], nil, &no)
	check("an empty commit, no paths", withoutPaths[empty], nil, &yes)

	neither := read(GraphOptions{})
	check("a readme, neither", neither[readme], nil, nil)
	otherRef := read(GraphOptions{Ignore: map[string]WatchIgnore{"dev": {Patterns: ignore}}})
	check("a readme, patterns of another ref", otherRef[readme], nil, nil)

	// The repository's polo.yaml is never ignored
	manifest := commit("manifest", "apps/web/polo.yaml", "apps/web/notes.yaml")
	read = func(opts GraphOptions) map[string]answer {
		t.Helper()
		opts.Main, opts.Branches = "main", map[string]string{"main": manifest}
		graph, err := BuildGraph(dir, opts)
		if err != nil {
			t.Fatal(err)
		}
		answers := map[string]answer{}
		for _, c := range graph.Refs[0].Commits {
			answers[c.Hash] = answer{c.TouchesPaths, c.WatchIgnored}
		}
		return answers
	}
	check("yaml files, ignored", read(GraphOptions{Ignore: onMain([]string{"*.yaml"})})[manifest], nil, &yes)
	check("yaml files, the polo.yaml kept", read(GraphOptions{Ignore: onMain([]string{"*.yaml"}, "apps/web/polo.yaml", "apps/web/polo.yml")})[manifest], nil, &no)
}
