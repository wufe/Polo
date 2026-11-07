package versioning

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// inspectedRemote is a repository with a monorepo's folders on main, and a branch
func inspectedRemote(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	run := func(args ...string) {
		t.Helper()
		cmd := exec.Command("git", args...)
		cmd.Dir = dir
		cmd.Env = append(os.Environ(), "GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@t", "GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@t")
		if output, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %s", args, output)
		}
	}
	write := func(name string, content string) {
		t.Helper()
		if err := os.MkdirAll(filepath.Join(dir, filepath.Dir(name)), 0755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0644); err != nil {
			t.Fatal(err)
		}
	}
	run("init", "-q", "-b", "main")
	run("config", "uploadpack.allowFilter", "true")
	write("README.md", "root\n")
	write("Docs/guide/package.json", `{"name": "guide"}`)
	write("Docs/guide/src/main.ts", "export {}\n")
	write("Docs/other/index.html", "<html></html>\n")
	run("add", ".")
	run("commit", "-q", "-m", "first")
	run("checkout", "-q", "-b", "feature/x")
	write("Docs/third/polo.yaml", "commands: {}\n")
	run("add", ".")
	run("commit", "-q", "-m", "second")
	run("checkout", "-q", "main")
	return dir
}

func TestInspectorReadsARemote(t *testing.T) {
	remote := inspectedRemote(t)
	inspector := NewInspector(filepath.Join(t.TempDir(), ".inspect"))
	for _, url := range []string{remote, "file://" + remote} {
		repository, err := inspector.Open(url, nil)
		if err != nil {
			t.Fatalf("%s: %v", url, err)
		}
		branches, err := repository.Branches()
		if err != nil || strings.Join(branches, ",") != "feature/x,main" {
			t.Fatalf("branches = %v %v", branches, err)
		}
		if branch := repository.DefaultBranch(); branch != "main" {
			t.Errorf("default branch = %q", branch)
		}
		folders, _ := repository.Folders("main")
		if strings.Join(folders, ",") != "Docs,Docs/guide,Docs/guide/src,Docs/other" {
			t.Errorf("folders of main = %v", folders)
		}
		if folders, _ := repository.Folders("feature/x"); !slices.Contains(folders, "Docs/third") {
			t.Errorf("folders of feature/x = %v", folders)
		}
		entries, _ := repository.Entries("main", "Docs/guide")
		if len(entries) != 2 || entries[0] != (InspectedEntry{Name: "package.json"}) || entries[1] != (InspectedEntry{Name: "src", Folder: true}) {
			t.Errorf("entries of Docs/guide = %+v", entries)
		}
		if root, _ := repository.Entries("main", ""); len(root) != 2 {
			t.Errorf("entries of the root = %+v", root)
		}
		content, err := repository.Read("main", "Docs/guide/package.json")
		if err != nil || string(content) != `{"name": "guide"}` {
			t.Errorf("package.json = %q %v", content, err)
		}
		if content, err := repository.Read("main", "Docs/third/polo.yaml"); content != nil || err != nil {
			t.Errorf("a file main does not have = %q %v", content, err)
		}
		if _, err := repository.Read("main", "../etc/passwd"); err == nil {
			t.Error("a path out of the repository was read")
		}
		if _, err := repository.Entries("--upload-pack=x", ""); !errors.Is(err, ErrUnknownBranch) {
			t.Errorf("a branch that is not one: %v", err)
		}
	}
	if _, err := inspector.Open("-oops", nil); err == nil {
		t.Error("a remote starting with - was taken")
	}
}
