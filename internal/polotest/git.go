//go:build !windows

package polotest

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// Repository is a local git repository used as an application remote
type Repository struct {
	t    testing.TB
	Path string
}

// NewRepository creates a repository with one commit on main
func NewRepository(t testing.TB, files map[string]string) *Repository {
	t.Helper()
	repo := &Repository{t: t, Path: filepath.Join(t.TempDir(), "remote")}
	if err := os.MkdirAll(repo.Path, 0755); err != nil {
		t.Fatal(err)
	}
	repo.Git("init", "-q", "-b", "main")
	repo.Commit("main", "Initial commit", files)
	return repo
}

// Git runs git in the repository and returns its trimmed output
func (r *Repository) Git(args ...string) string {
	r.t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = r.Path
	cmd.Env = append(os.Environ(),
		"GIT_AUTHOR_NAME=Polo Tests", "GIT_AUTHOR_EMAIL=tests@polo.dev",
		"GIT_COMMITTER_NAME=Polo Tests", "GIT_COMMITTER_EMAIL=tests@polo.dev")
	out, err := cmd.CombinedOutput()
	if err != nil {
		r.t.Fatalf("git %s: %v\n%s", strings.Join(args, " "), err, out)
	}
	return strings.TrimSpace(string(out))
}

// Commit writes files on branch (creating it from main if needed), commits them
// and returns the new commit hash. The repository is left on main.
func (r *Repository) Commit(branch string, message string, files map[string]string) string {
	r.t.Helper()
	if branch != "main" {
		if r.Git("branch", "--list", branch) == "" {
			r.Git("branch", branch, "main")
		}
		r.Git("checkout", "-q", branch)
		defer r.Git("checkout", "-q", "main")
	}
	for name, content := range files {
		path := filepath.Join(r.Path, name)
		os.MkdirAll(filepath.Dir(path), 0755)
		mode := os.FileMode(0644)
		if strings.HasSuffix(name, ".sh") {
			mode = 0755
		}
		if err := os.WriteFile(path, []byte(content), mode); err != nil {
			r.t.Fatal(err)
		}
	}
	r.Git("add", "-A")
	r.Git("commit", "-q", "--allow-empty", "-m", message)
	return r.Git("rev-parse", "HEAD")
}

// Tag creates a lightweight tag on the head of branch
func (r *Repository) Tag(name string, branch string) {
	r.t.Helper()
	r.Git("tag", name, branch)
}

// Head returns the commit hash branch points to
func (r *Repository) Head(branch string) string {
	r.t.Helper()
	return r.Git("rev-parse", branch)
}
