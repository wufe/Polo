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

// Regression: with prompts disabled (the default) git ran with an empty environment,
// without PATH, HOME or SSH_AUTH_SOCK (K1)
func TestGitCommandInheritsTheEnvironment(t *testing.T) {
	t.Setenv("POLO_TEST_MARKER", "present")
	// The go command may export it to tests: the test needs an environment without it
	t.Setenv("GIT_TERMINAL_PROMPT", "")
	os.Unsetenv("GIT_TERMINAL_PROMPT")

	cmd := gitCommand(t.TempDir(), true, "status")
	if !slices.Contains(cmd.Env, "POLO_TEST_MARKER=present") {
		t.Errorf("environment not inherited: %q", cmd.Env)
	}
	if !slices.Contains(cmd.Env, "GIT_TERMINAL_PROMPT=0") {
		t.Errorf("GIT_TERMINAL_PROMPT=0 missing")
	}

	cmd = gitCommand(t.TempDir(), false, "status")
	if !slices.Contains(cmd.Env, "POLO_TEST_MARKER=present") {
		t.Errorf("environment not inherited: %q", cmd.Env)
	}
	if slices.Contains(cmd.Env, "GIT_TERMINAL_PROMPT=0") {
		t.Errorf("GIT_TERMINAL_PROMPT=0 set although prompts are enabled")
	}
}

func runGit(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(),
		"GIT_AUTHOR_NAME=Polo", "GIT_AUTHOR_EMAIL=polo@example.com",
		"GIT_COMMITTER_NAME=Polo", "GIT_COMMITTER_EMAIL=polo@example.com")
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %s: %v\n%s", strings.Join(args, " "), err, out)
	}
	return strings.TrimSpace(string(out))
}

func TestCLIGitClientClonesFetchesAndResets(t *testing.T) {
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

	client := NewCLIGitClient(execution.NewCommandRunner())
	if err := client.Clone(root, "clone", origin, WithCloneDisableTerminalPrompt(true)); err != nil {
		t.Fatalf("clone: %v", err)
	}
	clone := filepath.Join(root, "clone")

	os.WriteFile(filepath.Join(origin, "file.txt"), []byte("two"), 0644)
	runGit(t, origin, "commit", "-q", "-am", "second")
	second := runGit(t, origin, "rev-parse", "HEAD")

	if err := client.FetchAll(clone, WithFetchAllDisableTerminalPrompt(true)); err != nil {
		t.Fatalf("fetch: %v", err)
	}
	if err := client.HardReset(clone, second, WithHardResetDisableTerminalPrompt(true)); err != nil {
		t.Fatalf("reset: %v", err)
	}
	if content, _ := os.ReadFile(filepath.Join(clone, "file.txt")); string(content) != "two" {
		t.Fatalf("file.txt = %q after reset to %s", content, second)
	}
	if err := client.HardReset(clone, first, WithHardResetDisableTerminalPrompt(true)); err != nil {
		t.Fatalf("reset: %v", err)
	}
	if content, _ := os.ReadFile(filepath.Join(clone, "file.txt")); string(content) != "one" {
		t.Fatalf("file.txt = %q after reset to %s", content, first)
	}
}

func TestCLIGitClientReportsGitErrors(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not installed")
	}
	client := NewCLIGitClient(execution.NewCommandRunner())
	err := client.Clone(t.TempDir(), "clone", filepath.Join(t.TempDir(), "missing"), WithCloneDisableTerminalPrompt(true))
	if err == nil || !strings.Contains(err.Error(), "command exited with code") {
		t.Fatalf("err = %v", err)
	}
}
