package background

import (
	"errors"
	"testing"

	"github.com/go-git/go-git/v5/plumbing/object"
	"github.com/wufe/polo/pkg/logging"
	"github.com/wufe/polo/pkg/versioning"
)

// comparingFetcher counts the comparisons it is asked for
type comparingFetcher struct {
	versioning.RepositoryFetcher
	files map[string][]string
	asked int
}

func (f *comparingFetcher) ChangedFiles(baseFolder string, from string, to string) ([]string, error) {
	f.asked++
	if files, ok := f.files[from+".."+to]; ok {
		return files, nil
	}
	return nil, errors.New("object not found")
}

func (f *comparingFetcher) Commit(string, string) (*object.Commit, error) { return nil, nil }

// A branch whose head moved outside the application's paths stays ahead of its session: the
// two commits are compared once, not at every fetch
func TestTheSameCommitsAreComparedOnce(t *testing.T) {
	fetcher := &comparingFetcher{files: map[string][]string{
		"a..b": {"docs/other/readme.md"},
		"a..c": {"docs/guide/index.md"},
		"a..d": {"docs/guide/notes.md", "docs/other/readme.md"},
		"a..e": {"docs/guide/notes.md", "docs/guide/index.html"},
		"a..f": {"README.md", "docs/a.md"},
		"a..g": {},
		"a..h": {"polo.yaml", "config.yaml"},
	}}
	w := &ApplicationFetchWorker{repositoryFetcher: fetcher, log: logging.Discard()}
	paths := []string{"docs/guide"}
	check := func(what string, got bool, want bool, asked int) {
		t.Helper()
		if got != want || fetcher.asked != asked {
			t.Fatalf("%s: changes %v after %d comparisons, want %v after %d", what, got, fetcher.asked, want, asked)
		}
	}

	check("a head outside the paths", changes(t, w, "app\x00main", paths, nil, "a", "b"), false, 1)
	check("the same head, at the next fetch", changes(t, w, "app\x00main", paths, nil, "a", "b"), false, 1)
	check("another branch of the application", changes(t, w, "app\x00dev", paths, nil, "a", "b"), false, 2)
	check("other paths", changes(t, w, "app\x00main", []string{"docs/other"}, nil, "a", "b"), true, 3)
	check("the first paths again", changes(t, w, "app\x00main", paths, nil, "a", "b"), false, 4)
	check("a new head, under the paths", changes(t, w, "app\x00main", paths, nil, "a", "c"), true, 5)
	check("the same new head", changes(t, w, "app\x00main", paths, nil, "a", "c"), true, 5)
	// Two commits that cannot be compared build the branch, and are tried again
	check("a commit that is gone", changes(t, w, "app\x00main", paths, nil, "gone", "c"), true, 6)
	check("the same, at the next fetch", changes(t, w, "app\x00main", paths, nil, "gone", "c"), true, 7)
	// No paths: everything is the application's, nothing is compared
	check("no paths", changes(t, w, "app\x00main", nil, nil, "a", "b"), true, 7)

	// Ignored files: under the paths, only the ones watch_ignore does not list build
	ignore := []string{"*.md"}
	check("only ignored files under the paths", changes(t, w, "app\x00main", paths, ignore, "a", "d"), false, 8)
	check("the same, at the next fetch", changes(t, w, "app\x00main", paths, ignore, "a", "d"), false, 8)
	check("other ignored files", changes(t, w, "app\x00main", paths, []string{"/docs/guide/index.md"}, "a", "d"), true, 9)
	check("a file that is not ignored", changes(t, w, "app\x00main", paths, ignore, "a", "e"), true, 10)
	// Without paths: the ignored files alone, and an empty change builds nothing
	check("no paths, ignored files", changes(t, w, "app\x00main", nil, ignore, "a", "f"), false, 11)
	check("no paths, nothing changed", changes(t, w, "app\x00main", nil, ignore, "a", "g"), false, 12)
	check("no paths, a file taken back", changes(t, w, "app\x00main", nil, []string{"*.md", "!/README.md"}, "a", "f"), true, 13)
	// The repository's polo.yaml always builds, listed or not
	check("an ignored polo.yaml", changes(t, w, "app\x00main", nil, []string{"*.yaml"}, "a", "h"), false, 14)
	check("the polo.yaml, kept", changes(t, w, "app\x00main", nil, []string{"*.yaml"}, "a", "h", "polo.yaml", "polo.yml"), true, 15)
	check("the same, at the next fetch", changes(t, w, "app\x00main", nil, []string{"*.yaml"}, "a", "h", "polo.yaml", "polo.yml"), true, 15)
}

// changes asks the worker, and checks that it says it knew the answer only when it did not compare
func changes(t *testing.T, w *ApplicationFetchWorker, key string, paths []string, ignore []string, from string, to string, keep ...string) bool {
	before := w.repositoryFetcher.(*comparingFetcher).asked
	changed, known := w.changesToBuild(key, "base", paths, versioning.WatchIgnore{Patterns: ignore, Keep: keep}, from, to)
	if compared := w.repositoryFetcher.(*comparingFetcher).asked != before; known == compared && (len(paths) > 0 || len(ignore) > 0) {
		t.Helper()
		t.Fatalf("changesToBuild of %s..%s: known %v, compared %v", from, to, known, compared)
	}
	return changed
}
