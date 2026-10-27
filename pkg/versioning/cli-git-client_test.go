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

	cmd := gitCommand(t.TempDir(), true, nil, "status")
	if !slices.Contains(cmd.Env, "POLO_TEST_MARKER=present") {
		t.Errorf("environment not inherited: %q", cmd.Env)
	}
	if !slices.Contains(cmd.Env, "GIT_TERMINAL_PROMPT=0") {
		t.Errorf("GIT_TERMINAL_PROMPT=0 missing")
	}

	cmd = gitCommand(t.TempDir(), false, nil, "status")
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

// The helper is configured after what Polo's own environment configures (GIT_CONFIG_COUNT),
// for the remote's scheme and host only, and the secret is in two variables, never in a key
func TestCredentialEnv(t *testing.T) {
	env := []string{"PATH=/bin", "GIT_CONFIG_COUNT=1", "GIT_CONFIG_KEY_0=protocol.file.allow", "GIT_CONFIG_VALUE_0=always", "POLO_GIT_PASSWORD=stale"}
	got := credentialEnv(env, &Credentials{Remote: "https://ibis.example:8443/git/Projects/mono", Username: "git", Password: "s3cret"})
	for _, want := range []string{
		"GIT_CONFIG_KEY_0=protocol.file.allow", "GIT_CONFIG_VALUE_0=always",
		"GIT_CONFIG_KEY_1=credential.https://ibis.example:8443.helper", "GIT_CONFIG_VALUE_1=",
		"GIT_CONFIG_KEY_2=credential.https://ibis.example:8443.helper", "GIT_CONFIG_VALUE_2=" + credentialHelper,
		"GIT_CONFIG_COUNT=3", "POLO_GIT_USERNAME=git", "POLO_GIT_PASSWORD=s3cret",
	} {
		if !slices.Contains(got, want) {
			t.Errorf("%q missing from %q", want, got)
		}
	}
	if slices.Contains(got, "GIT_CONFIG_COUNT=1") || slices.Contains(got, "POLO_GIT_PASSWORD=stale") {
		t.Errorf("replaced variables kept: %q", got)
	}
	for _, variable := range got {
		if strings.HasPrefix(variable, "GIT_CONFIG_") && strings.Contains(variable, "s3cret") {
			t.Errorf("the secret is in %q", variable)
		}
	}
	// Not for an ssh remote
	if got := credentialEnv([]string{"PATH=/bin"}, &Credentials{Remote: "git@github.com:o/r.git", Password: "x"}); len(got) != 1 {
		t.Errorf("credentials for an ssh remote: %q", got)
	}
}

// What git does with the helper: it answers for its host, and the user's own helpers are
// neither asked nor told to store the key, there; elsewhere they are, and it is never offered
func TestCredentialHelperReplacesTheUsersOnItsHost(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not installed")
	}
	home := t.TempDir()
	recorded := filepath.Join(home, "recorded")
	os.WriteFile(filepath.Join(home, "record.sh"), []byte("#!/bin/sh\n{ echo \"$1\"; cat; } >> "+recorded+"\n"), 0755)
	os.WriteFile(filepath.Join(home, ".gitconfig"), []byte("[credential]\n\thelper = "+filepath.Join(home, "record.sh")+"\n"), 0644)
	base := []string{"PATH=" + os.Getenv("PATH"), "HOME=" + home, "GIT_CONFIG_NOSYSTEM=1", "GIT_TERMINAL_PROMPT=0"}
	env := credentialEnv(base, &Credentials{Remote: "https://ibis.example/git/x", Username: "git", Password: "s3cret"})
	credential := func(action string, input string) string {
		cmd := exec.Command("git", "credential", action)
		cmd.Env = env
		cmd.Stdin = strings.NewReader(input)
		out, _ := cmd.Output()
		return string(out)
	}

	if out := credential("fill", "protocol=https\nhost=ibis.example\npath=git/x\n\n"); !strings.Contains(out, "password=s3cret") || !strings.Contains(out, "username=git") {
		t.Fatalf("fill on the remote's host: %q", out)
	}
	credential("approve", "protocol=https\nhost=ibis.example\nusername=git\npassword=s3cret\n\n")
	credential("reject", "protocol=https\nhost=ibis.example\nusername=git\npassword=s3cret\n\n")
	if content, err := os.ReadFile(recorded); err == nil {
		t.Fatalf("the user's helper was called for the remote's host:\n%s", content)
	}

	if out := credential("fill", "protocol=https\nhost=github.com\n\n"); strings.Contains(out, "s3cret") {
		t.Fatalf("the key was offered to another host: %q", out)
	}
	content, _ := os.ReadFile(recorded)
	if !strings.Contains(string(content), "get") || !strings.Contains(string(content), "host=github.com") {
		t.Fatalf("the user's helper was not asked about another host: %q", content)
	}
}
