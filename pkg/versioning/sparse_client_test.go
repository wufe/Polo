package versioning

import (
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/wufe/polo/pkg/execution"
)

// monorepo makes an origin with two applications and two packages, serving partial clones
// over file:// (git ignores --filter for a folder)
func monorepo(t *testing.T) (root string, origin string) {
	t.Helper()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not installed")
	}
	root = t.TempDir()
	origin = filepath.Join(root, "origin")
	files := map[string]string{
		"package.json": "{}", "apps/README.md": "apps",
		"apps/web/web.txt": "web", "apps/api/api.txt": "api",
		"packages/ui/ui.txt": "ui", "packages/other/other.txt": "other",
	}
	for name, content := range files {
		os.MkdirAll(filepath.Join(origin, filepath.Dir(name)), 0755)
		os.WriteFile(filepath.Join(origin, name), []byte(content), 0644)
	}
	runGit(t, origin, "init", "-q", "-b", "main")
	runGit(t, origin, "config", "uploadpack.allowFilter", "true")
	runGit(t, origin, "add", ".")
	runGit(t, origin, "commit", "-q", "-m", "first")
	return root, origin
}

func checkedOut(t *testing.T, folder string) []string {
	t.Helper()
	files := []string{}
	filepath.WalkDir(folder, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.Name() == ".git" {
			// A submodule's is a file: SkipDir there would skip the rest of its folder
			if d.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		if !d.IsDir() {
			rel, _ := filepath.Rel(folder, path)
			files = append(files, filepath.ToSlash(rel))
		}
		return nil
	})
	slices.Sort(files)
	return files
}

func missing(t *testing.T, folder string) int {
	t.Helper()
	return strings.Count(runGit(t, folder, "rev-list", "--objects", "--missing=print", "--all"), "?")
}

func TestCLIGitClientChecksOutOnlyThePaths(t *testing.T) {
	root, origin := monorepo(t)
	head := runGit(t, origin, "rev-parse", "HEAD")
	client := NewCLIGitClient(execution.NewCommandRunner())
	paths := []string{"apps/web", "packages/ui"}

	if err := client.Clone(root, "clone", "file://"+origin, WithCloneDisableTerminalPrompt(true), WithCloneSparse(paths, true)); err != nil {
		t.Fatalf("clone: %v", err)
	}
	clone := filepath.Join(root, "clone")
	if files := checkedOut(t, clone); len(files) != 0 {
		t.Fatalf("a sparse clone checks nothing out by itself: %v", files)
	}
	if missing(t, clone) != 6 {
		t.Fatalf("a partial clone should miss the 6 contents")
	}
	if err := client.FetchAll(clone, WithFetchAllDisableTerminalPrompt(true)); err != nil {
		t.Fatalf("fetch: %v", err)
	}
	if err := client.HardReset(clone, head, WithHardResetDisableTerminalPrompt(true)); err != nil {
		t.Fatalf("reset: %v", err)
	}
	want := []string{"apps/README.md", "apps/web/web.txt", "package.json", "packages/ui/ui.txt"}
	if files := checkedOut(t, clone); !slices.Equal(files, want) {
		t.Fatalf("checkout = %v, want %v", files, want)
	}
	if got := missing(t, clone); got != 2 {
		t.Fatalf("%d contents missing, want 2 (the files outside the paths)", got)
	}
	if out := runGit(t, clone, "stash", "list"); out != "" {
		t.Fatalf("the reset of a clone with nothing checked out stashed: %s", out)
	}

	// Other paths, in place
	if err := client.Sparse(clone, []string{"apps/api"}, WithSparseDisableTerminalPrompt(true), WithSparsePartial(true)); err != nil {
		t.Fatalf("sparse: %v", err)
	}
	want = []string{"apps/README.md", "apps/api/api.txt", "package.json"}
	if files := checkedOut(t, clone); !slices.Equal(files, want) {
		t.Fatalf("after changing the paths: %v, want %v", files, want)
	}
	// None: every file again, and the next fetches unfiltered
	if err := client.Sparse(clone, nil, WithSparseDisableTerminalPrompt(true)); err != nil {
		t.Fatalf("sparse off: %v", err)
	}
	want = []string{"apps/README.md", "apps/api/api.txt", "apps/web/web.txt", "package.json", "packages/other/other.txt", "packages/ui/ui.txt"}
	if files := checkedOut(t, clone); !slices.Equal(files, want) {
		t.Fatalf("after removing the paths: %v, want %v", files, want)
	}
	if out, _ := exec.Command("git", "-C", clone, "config", "remote.origin.partialclonefilter").Output(); len(out) != 0 {
		t.Fatalf("the filter is still configured: %s", out)
	}
	// Downloaded again whole: nothing waits on the remote any more
	if got := missing(t, clone); got != 0 {
		t.Fatalf("%d contents still missing once the paths are gone", got)
	}
	// Nothing to do the second time
	if err := client.Sparse(clone, nil, WithSparseDisableTerminalPrompt(true)); err != nil {
		t.Fatalf("sparse off again: %v", err)
	}
}

// A clone that cannot download what it lacks (the remote is down) keeps its paths, and the next
// call tries again
func TestCLIGitClientRemovesThePathsOnceItHasEverything(t *testing.T) {
	root, origin := monorepo(t)
	head := runGit(t, origin, "rev-parse", "HEAD")
	client := NewCLIGitClient(execution.NewCommandRunner())
	paths := []string{"apps/web"}
	if err := client.Clone(root, "clone", "file://"+origin, WithCloneDisableTerminalPrompt(true), WithCloneSparse(paths, true)); err != nil {
		t.Fatalf("clone: %v", err)
	}
	clone := filepath.Join(root, "clone")
	if err := client.HardReset(clone, head, WithHardResetDisableTerminalPrompt(true)); err != nil {
		t.Fatalf("reset: %v", err)
	}

	away := origin + ".away"
	if err := os.Rename(origin, away); err != nil {
		t.Fatal(err)
	}
	if err := client.Sparse(clone, nil, WithSparseDisableTerminalPrompt(true)); err == nil {
		t.Fatal("the paths were removed without the contents they lacked")
	}
	if SparsePatterns(clone) == "" {
		t.Fatal("a failed download dropped the paths: the next call would not try again")
	}
	if err := os.Rename(away, origin); err != nil {
		t.Fatal(err)
	}
	if err := client.Sparse(clone, nil, WithSparseDisableTerminalPrompt(true)); err != nil {
		t.Fatalf("sparse off: %v", err)
	}
	if got := missing(t, clone); got != 0 || SparsePatterns(clone) != "" || len(checkedOut(t, clone)) != 6 {
		t.Fatalf("missing %d, patterns %q, checkout %v", got, SparsePatterns(clone), checkedOut(t, clone))
	}
}

// A full clone given paths becomes a sparse checkout, and a partial clone for what it fetches next
func TestCLIGitClientMakesAFullCloneSparse(t *testing.T) {
	root, origin := monorepo(t)
	client := NewCLIGitClient(execution.NewCommandRunner())
	if err := client.Clone(root, "clone", "file://"+origin, WithCloneDisableTerminalPrompt(true)); err != nil {
		t.Fatalf("clone: %v", err)
	}
	clone := filepath.Join(root, "clone")
	if err := client.Sparse(clone, []string{"apps/web"}, WithSparseDisableTerminalPrompt(true), WithSparsePartial(true)); err != nil {
		t.Fatalf("sparse: %v", err)
	}
	want := []string{"apps/README.md", "apps/web/web.txt", "package.json"}
	if files := checkedOut(t, clone); !slices.Equal(files, want) {
		t.Fatalf("checkout = %v, want %v", files, want)
	}
	os.WriteFile(filepath.Join(origin, "apps", "api", "api.txt"), []byte("api 2"), 0644)
	runGit(t, origin, "commit", "-q", "-am", "second")
	if err := client.FetchAll(clone, WithFetchAllDisableTerminalPrompt(true)); err != nil {
		t.Fatalf("fetch: %v", err)
	}
	if got := missing(t, clone); got != 1 {
		t.Fatalf("%d contents missing after a fetch, want 1 (the new one, outside the paths)", got)
	}
}

func TestCLIGitClientUpdatesOnlyTheSubmodulesUnderThePaths(t *testing.T) {
	root, origin := monorepo(t)
	// Submodules of local folders: git refuses them unless the file protocol is allowed
	t.Setenv("GIT_CONFIG_COUNT", "1")
	t.Setenv("GIT_CONFIG_KEY_0", "protocol.file.allow")
	t.Setenv("GIT_CONFIG_VALUE_0", "always")
	sub := filepath.Join(root, "sub")
	os.Mkdir(sub, 0755)
	runGit(t, sub, "init", "-q", "-b", "main")
	os.WriteFile(filepath.Join(sub, "sub.txt"), []byte("sub"), 0644)
	runGit(t, sub, "add", ".")
	runGit(t, sub, "commit", "-q", "-m", "sub")
	runGit(t, origin, "submodule", "add", "-q", sub, "apps/web/vendor")
	runGit(t, origin, "submodule", "add", "-q", sub, "apps/api/vendor")
	runGit(t, origin, "commit", "-q", "-m", "submodules")
	head := runGit(t, origin, "rev-parse", "HEAD")

	client := NewCLIGitClient(execution.NewCommandRunner())
	paths := []string{"apps/web", "packages/ui"}
	if err := client.Clone(root, "clone", "file://"+origin, WithCloneDisableTerminalPrompt(true), WithCloneRecurseSubmodules(true), WithCloneSparse(paths, true)); err != nil {
		t.Fatalf("clone: %v", err)
	}
	clone := filepath.Join(root, "clone")
	if err := client.HardReset(clone, head, WithHardResetDisableTerminalPrompt(true)); err != nil {
		t.Fatalf("reset: %v", err)
	}
	if err := client.UpdateSubmodules(clone, paths, WithSubmodulesDisableTerminalPrompt(true)); err != nil {
		t.Fatalf("submodules: %v", err)
	}
	files := checkedOut(t, clone)
	if !slices.Contains(files, "apps/web/vendor/sub.txt") || slices.Contains(files, "apps/api/vendor/sub.txt") {
		t.Fatalf("checkout = %v", files)
	}
	if _, err := os.Stat(filepath.Join(clone, ".git", "modules", "apps", "api")); !os.IsNotExist(err) {
		t.Fatalf("the submodule outside the paths was cloned: %v", err)
	}
}
