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
	}}
	w := &ApplicationFetchWorker{repositoryFetcher: fetcher, log: logging.Discard()}
	paths := []string{"docs/guide"}
	check := func(what string, got bool, want bool, asked int) {
		t.Helper()
		if got != want || fetcher.asked != asked {
			t.Fatalf("%s: changes %v after %d comparisons, want %v after %d", what, got, fetcher.asked, want, asked)
		}
	}

	check("a head outside the paths", w.changesUnderPaths("app\x00main", "base", paths, "a", "b"), false, 1)
	check("the same head, at the next fetch", w.changesUnderPaths("app\x00main", "base", paths, "a", "b"), false, 1)
	check("another branch of the application", w.changesUnderPaths("app\x00dev", "base", paths, "a", "b"), false, 2)
	check("other paths", w.changesUnderPaths("app\x00main", "base", []string{"docs/other"}, "a", "b"), true, 3)
	check("the first paths again", w.changesUnderPaths("app\x00main", "base", paths, "a", "b"), false, 4)
	check("a new head, under the paths", w.changesUnderPaths("app\x00main", "base", paths, "a", "c"), true, 5)
	check("the same new head", w.changesUnderPaths("app\x00main", "base", paths, "a", "c"), true, 5)
	// Two commits that cannot be compared build the branch, and are tried again
	check("a commit that is gone", w.changesUnderPaths("app\x00main", "base", paths, "gone", "c"), true, 6)
	check("the same, at the next fetch", w.changesUnderPaths("app\x00main", "base", paths, "gone", "c"), true, 7)
	// No paths: everything is the application's, nothing is compared
	check("no paths", w.changesUnderPaths("app\x00main", "base", nil, "a", "b"), true, 7)
}
