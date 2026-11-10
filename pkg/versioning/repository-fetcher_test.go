package versioning

import (
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"testing"

	"github.com/wufe/polo/pkg/execution"
)

// The tags of a fetch come from the refs: the lightweight ones with their commit's ID, the
// annotated ones with their tag object's, as when Polo looked for them among all the objects
func TestFetchListsTheTagsOfTheRefs(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not installed")
	}
	root := t.TempDir()
	origin := filepath.Join(root, "origin")
	os.Mkdir(origin, 0755)
	runGit(t, origin, "init", "-q", "-b", "main")
	os.WriteFile(filepath.Join(origin, "file.txt"), []byte("one"), 0644)
	runGit(t, origin, "add", ".")
	runGit(t, origin, "commit", "-q", "-m", "first")
	first := runGit(t, origin, "rev-parse", "HEAD")
	// An annotated tag before the others, by name: the ones after it are still read
	runGit(t, origin, "tag", "-a", "a-annotated", "-m", "the first release")
	runGit(t, origin, "tag", "light")
	runGit(t, origin, "tag", "-a", "gone", "-m", "deleted later")
	// Not the tag of a commit: left out, without stopping at it
	runGit(t, origin, "tag", "a-tree", "HEAD^{tree}")
	os.WriteFile(filepath.Join(origin, "file.txt"), []byte("two"), 0644)
	runGit(t, origin, "commit", "-q", "-am", "second")
	second := runGit(t, origin, "rev-parse", "HEAD")
	runGit(t, origin, "tag", "-a", "z-annotated", "-m", "the second release")
	firstTag := runGit(t, origin, "rev-parse", "refs/tags/a-annotated")
	secondTag := runGit(t, origin, "rev-parse", "refs/tags/z-annotated")
	goneTag := runGit(t, origin, "rev-parse", "refs/tags/gone")

	client := NewCLIGitClient(execution.NewCommandRunner())
	if err := client.Clone(root, "clone", origin, WithCloneDisableTerminalPrompt(true)); err != nil {
		t.Fatalf("clone: %v", err)
	}
	clone := filepath.Join(root, "clone")
	fetcher := NewRepositoryFetcher(client)
	fetch := func() *FetchResult {
		t.Helper()
		result, errs := fetcher.Fetch(clone, WithFetchAllDisableTerminalPrompt(true))
		for _, err := range errs {
			t.Fatalf("fetch: %v", err.Error)
		}
		return result
	}

	result := fetch()
	names := []string{}
	for name := range result.TagsMap {
		names = append(names, name)
	}
	slices.Sort(names)
	if want := []string{"a-annotated", "gone", "light", "z-annotated"}; !slices.Equal(names, want) {
		t.Fatalf("tags = %v, want %v", names, want)
	}
	for name, want := range map[string]struct{ hash, commit, message string }{
		"a-annotated": {firstTag, first, "first\n"},
		"light":       {first, first, "first\n"},
		"z-annotated": {secondTag, second, "second\n"},
	} {
		tag := result.TagsMap[name]
		if tag.Name != name || tag.Hash != want.hash || tag.Message != want.message || tag.Author != "Polo" {
			t.Errorf("tag %s = %+v, want hash %s and the message %q of its commit", name, tag.CheckoutObject, want.hash, want.message)
		}
		for _, ref := range []string{name, "refs/tags/" + name} {
			if got := result.ObjectsToHashMap[ref]; got != want.hash {
				t.Errorf("%s resolves to %q, want %s", ref, got, want.hash)
			}
		}
		if object := result.HashToObjectsMap[want.hash]; object == nil || !slices.Contains(object.Tags, name) {
			t.Errorf("%s does not list the tag %s: %+v", want.hash, name, object)
		}
		if !slices.Contains(result.AppCommits, want.hash) {
			t.Errorf("the commits leave out %s, of the tag %s", want.hash, name)
		}
	}
	// An annotated tag's object stands for its commit
	for tag, commit := range map[string]string{firstTag: first, secondTag: second} {
		if got := result.ObjectsToHashMap[tag]; got != tag {
			t.Errorf("the tag object %s resolves to %q", tag, got)
		}
		if got := result.CommitMap[tag]; got == nil || got.Hash.String() != commit {
			t.Errorf("the commit of the tag object %s = %v, want %s", tag, got, commit)
		}
	}

	// A tag deleted from the remote goes with its ref, though its object is still in the clone
	runGit(t, origin, "tag", "-d", "gone")
	result = fetch()
	if runGit(t, clone, "cat-file", "-t", goneTag) != "tag" {
		t.Fatalf("the clone no longer has the object of the deleted tag: the test proves nothing")
	}
	if _, listed := result.TagsMap["gone"]; listed {
		t.Errorf("the deleted tag is still listed")
	}
	if _, resolved := result.ObjectsToHashMap["gone"]; resolved {
		t.Errorf("the deleted tag still resolves")
	}
	if _, listed := result.HashToObjectsMap[goneTag]; listed {
		t.Errorf("the object of the deleted tag is still among the commits")
	}
	if _, listed := result.TagsMap["light"]; !listed {
		t.Errorf("the other tags are gone too: %v", result.TagsMap)
	}
}
