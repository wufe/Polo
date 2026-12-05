package versioning

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	gitconfig "github.com/go-git/go-git/v5/plumbing/format/config"
	"github.com/wufe/polo/pkg/execution"
	"github.com/wufe/polo/pkg/utils"
)

// Upper bounds for git operations: a hung remote must not block the queue
// that runs them (every fetch and checkout goes through it) forever.
var (
	gitCloneTimeout = 30 * time.Minute
	gitFetchTimeout = 10 * time.Minute
	gitResetTimeout = 5 * time.Minute
)

type CLIGitClient struct {
	commandRunner execution.CommandRunner
}

func NewCLIGitClient(commandRunner execution.CommandRunner) GitClient {
	return &CLIGitClient{
		commandRunner: commandRunner,
	}
}

func (client *CLIGitClient) Clone(baseFolder string, outputFolder string, remote string, opts ...GitCloneOpt) error {

	cfg := &GitCloneConfig{}

	for _, opt := range opts {
		opt(cfg)
	}

	args := []string{}

	args = append(args, "clone")

	sparse := len(cfg.sparsePaths) > 0
	if sparse {
		// The checkouts that follow (a reset to the commit of the session) check out only
		// the paths, and download only their contents when the clone is partial: the
		// clone's own checkout of the default branch would download all of them.
		// Its submodules are checked out by UpdateSubmodules, under the paths only.
		args = append(args, "--no-checkout")
		if cfg.partial {
			args = append(args, "--filter=blob:none")
		}
	} else if cfg.recurseSubmodules {
		args = append(args, "--recurse-submodules")
	}

	args = append(args, remote)
	args = append(args, outputFolder)

	cmd := gitCommand(baseFolder, cfg.disableTerminalPrompt, cfg.credentials, args...)
	if err := client.execCommands(gitCloneTimeout, cmd); err != nil {
		return err
	}
	if sparse {
		repoFolder := outputFolder
		if !filepath.IsAbs(repoFolder) {
			repoFolder = filepath.Join(baseFolder, outputFolder)
		}
		return client.enableSparse(repoFolder, cfg.sparsePaths, cfg.partial, cfg.disableTerminalPrompt, cfg.credentials)
	}
	return nil
}

func (client *CLIGitClient) FetchAll(repoFolder string, opts ...GitFetchAllOpt) error {

	cfg := &GitFetchAllConfig{}

	for _, opt := range opts {
		opt(cfg)
	}

	refsPath := path.Join(repoFolder, ".git", "refs", "remotes", "origin")
	if _, err := os.Stat(refsPath); !os.IsNotExist(err) {
		err := os.RemoveAll(refsPath)
		if err != nil {
			return err
		}
	}

	// --refmap= stops git from also updating refs/remotes/origin/* through the configured
	// refspec: with --prune, both updates touch refs/remotes/origin/<branch> and the fetch
	// fails with "cannot lock ref" (as soon as the clone has packed its refs).
	cmd := gitCommand(repoFolder, cfg.disableTerminalPrompt, cfg.credentials, "fetch", "--force", "-u", "--refmap=", "origin", "+refs/*:refs/*", "--prune")
	return client.execCommands(gitFetchTimeout, cmd)
}

func (client *CLIGitClient) HardReset(repoFolder string, commit string, opts ...GitHardResetOpt) error {

	cfg := &GitHardResetConfig{}

	for _, opt := range opts {
		opt(cfg)
	}

	cmds := []*exec.Cmd{}
	// A clone that never checked anything out (a sparse one, --no-checkout) has nothing to
	// put aside: stashing would record every file of its branch as deleted
	if hasIndex(repoFolder) {
		cmds = append(cmds, gitCommand(repoFolder, cfg.disableTerminalPrompt, cfg.credentials, "stash", "-u"))
	}
	cmds = append(cmds, gitCommand(repoFolder, cfg.disableTerminalPrompt, cfg.credentials, "reset", "--hard", commit))

	return client.execCommands(gitResetTimeout, cmds...)
}

func (client *CLIGitClient) Sparse(repoFolder string, paths []string, opts ...GitSparseOpt) error {

	cfg := &GitSparseConfig{}

	for _, opt := range opts {
		opt(cfg)
	}

	if SparsePatterns(repoFolder) == ConePatterns(paths) {
		return nil
	}
	if len(paths) > 0 {
		if err := client.enableSparse(repoFolder, paths, cfg.partial, cfg.disableTerminalPrompt, cfg.credentials); err != nil {
			return err
		}
		if !hasIndex(repoFolder) {
			return nil
		}
		// What is checked out now follows the new patterns: the files outside them go, those
		// of new paths come (fetched, in a partial clone)
		return client.execCommands(gitResetTimeout, gitCommand(repoFolder, cfg.disableTerminalPrompt, cfg.credentials, "read-tree", "-mu", "HEAD"))
	}

	// Every file again
	git := func(args ...string) *exec.Cmd {
		return gitCommand(repoFolder, cfg.disableTerminalPrompt, cfg.credentials, args...)
	}
	if isPartialClone(repoFolder) {
		// The contents the clone left out, downloaded once, whole: for every commit its refs
		// reach, so that no checkout waits on the remote later (an old commit's, while the
		// remote is down). First, while the patterns are still there: a refetch that fails
		// is tried again by the next call. The clone stays a promisor of origin, for the
		// commits no ref reaches any more.
		client.execCommands(gitResetTimeout, git("config", "--unset", "remote.origin.partialclonefilter"))
		err := client.execCommands(gitCloneTimeout, git("fetch", "--refetch", "--force", "-u", "--refmap=", "origin", "+refs/*:refs/*", "--prune"))
		// git before 2.36 has no --refetch: the contents still come when a checkout needs them
		if err != nil && !strings.Contains(err.Error(), "unknown option `refetch'") {
			return err
		}
	}
	if err := client.execCommands(gitResetTimeout, git("config", "core.sparseCheckout", "false"), git("config", "core.sparseCheckoutCone", "false")); err != nil {
		return err
	}
	if err := os.Remove(sparseCheckoutFile(repoFolder)); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	if hasIndex(repoFolder) {
		// The entries of the index keep their skip-worktree bits, which read-tree and reset
		// leave alone: only an index made again from the commit checks every file out
		if err := os.Remove(filepath.Join(repoFolder, ".git", "index")); err != nil {
			return err
		}
		if err := client.execCommands(gitResetTimeout, git("reset", "--hard", "HEAD")); err != nil {
			return err
		}
	}
	// Last: git's own fetches of missing contents (an unreachable commit's) set the filter
	// again. Not set in a clone that was never partial: git answers 5
	client.execCommands(gitResetTimeout, git("config", "--unset", "remote.origin.partialclonefilter"))
	return nil
}

// isPartialClone tells whether a clone leaves contents to its remote (remote.origin.promisor):
// one cloned with --filter, or made partial by enableSparse
func isPartialClone(repoFolder string) bool {
	file, err := os.Open(filepath.Join(repoFolder, ".git", "config"))
	if err != nil {
		return false
	}
	defer file.Close()
	cfg := gitconfig.New()
	if err := gitconfig.NewDecoder(file).Decode(cfg); err != nil {
		return false
	}
	return strings.EqualFold(cfg.Section("remote").Subsection("origin").Option("promisor"), "true")
}

// enableSparse configures a sparse checkout of paths in cone mode: what
// `git sparse-checkout set --cone` does, without the extension go-git refuses (see sparse.go)
func (client *CLIGitClient) enableSparse(repoFolder string, paths []string, partial bool, disableTerminalPrompt bool, credentials *Credentials) error {
	git := func(args ...string) *exec.Cmd {
		return gitCommand(repoFolder, disableTerminalPrompt, credentials, args...)
	}
	cmds := []*exec.Cmd{git("config", "core.sparseCheckout", "true"), git("config", "core.sparseCheckoutCone", "true")}
	if partial {
		// What `git clone --filter=blob:none` writes: a full clone turned into a partial one
		cmds = append(cmds, git("config", "remote.origin.promisor", "true"), git("config", "remote.origin.partialclonefilter", "blob:none"))
	}
	if err := client.execCommands(gitResetTimeout, cmds...); err != nil {
		return err
	}
	file := sparseCheckoutFile(repoFolder)
	if err := os.MkdirAll(filepath.Dir(file), 0755); err != nil {
		return err
	}
	return os.WriteFile(file, []byte(ConePatterns(paths)), 0644)
}

func (client *CLIGitClient) UpdateSubmodules(repoFolder string, paths []string, opts ...GitSubmodulesOpt) error {

	cfg := &GitSubmodulesConfig{}

	for _, opt := range opts {
		opt(cfg)
	}

	if _, err := os.Stat(filepath.Join(repoFolder, ".gitmodules")); err != nil {
		return nil
	}
	args := append([]string{"submodule", "update", "--init", "--recursive", "--"}, paths...)
	return client.execCommands(gitCloneTimeout, gitCommand(repoFolder, cfg.disableTerminalPrompt, cfg.credentials, args...))
}

func hasIndex(repoFolder string) bool {
	_, err := os.Stat(filepath.Join(repoFolder, ".git", "index"))
	return err == nil
}

// ceilingEnv has git look for the repository in dir only, never in the folders above it
// (GIT_CEILING_DIRECTORIES: its parent, before the ones Polo's environment may set). Without it, a
// session folder whose .git is gone would be the repository around the sessions folder, if any,
// whose refs Polo's fetch (+refs/*:refs/* --prune) and reset --hard would rewrite
func ceilingEnv(env []string, dir string) []string {
	abs, err := filepath.Abs(dir)
	if err != nil {
		return env
	}
	ceiling := filepath.Dir(abs)
	if existing := os.Getenv("GIT_CEILING_DIRECTORIES"); existing != "" {
		ceiling += string(os.PathListSeparator) + existing
	}
	return append(env, "GIT_CEILING_DIRECTORIES="+ceiling)
}

// IsClone tells whether folder is a clone of its own: its .git with its HEAD (or a .git file,
// pointing to its repository). A removal that did not finish can leave a folder without them
func IsClone(folder string) bool {
	info, err := os.Stat(filepath.Join(folder, ".git"))
	if err != nil {
		return false
	}
	if !info.IsDir() {
		return true
	}
	_, err = os.Stat(filepath.Join(folder, ".git", "HEAD"))
	return err == nil
}

// gitCommand builds a git command running in dir.
// It inherits Polo's environment (PATH, HOME, SSH_AUTH_SOCK, credential helpers):
// only GIT_TERMINAL_PROMPT is added when prompts are disabled, the credentials, when
// the application has some (credentialEnv), and the ceiling (ceilingEnv).
func gitCommand(dir string, disableTerminalPrompt bool, credentials *Credentials, args ...string) *exec.Cmd {
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	cmd.Env = ceilingEnv(os.Environ(), dir)
	if credentials != nil {
		cmd.Env = credentialEnv(cmd.Env, credentials)
	}
	if disableTerminalPrompt {
		cmd.Env = append(cmd.Env, "GIT_TERMINAL_PROMPT=0")
	} else {
		execution.AllowTerminal(cmd)
	}
	return cmd
}

// credentialHelper answers git's "get" with the credentials of the two variables
// credentialEnv sets. It ignores "store" and "erase": there is nothing to keep, nothing to forget.
const credentialHelper = `!f() { [ "$1" = get ] || exit 0; printf 'username=%s\npassword=%s\n' "$POLO_GIT_USERNAME" "$POLO_GIT_PASSWORD"; }; f`

// credentialEnv adds to env what signs a git command in to the remote of the credentials.
//
// A credential helper for the remote's scheme and host, configured through the environment
// (GIT_CONFIG_COUNT, git 2.31 and later), that prints them from two variables set on this
// command alone: the secret is never in the arguments (ps), the configuration of a clone
// (.git/config, which the builds can read) or a log, and the commands of the sessions, which
// Polo runs with an environment of their own, never get it. The git commands it starts
// inherit it: the fetches of the contents a partial clone is missing, the submodules on
// the same host.
//
// An empty helper comes first: it empties the list of helpers for that host, so the user's
// own (osxkeychain, store) are neither asked nor told to store the key once git signed in
// with it. Other hosts (a submodule on GitHub) keep them, and never get the key.
func credentialEnv(env []string, credentials *Credentials) []string {
	remote, err := url.Parse(credentials.Remote)
	if err != nil || (remote.Scheme != "http" && remote.Scheme != "https") || remote.Host == "" {
		return env
	}
	key := fmt.Sprintf("credential.%s://%s.helper", remote.Scheme, remote.Host)

	count := 0
	result := make([]string, 0, len(env)+7)
	for _, variable := range env {
		switch {
		// Configuration Polo itself got through the environment comes first
		case strings.HasPrefix(variable, "GIT_CONFIG_COUNT="):
			count, _ = strconv.Atoi(strings.TrimPrefix(variable, "GIT_CONFIG_COUNT="))
		case strings.HasPrefix(variable, "POLO_GIT_USERNAME="), strings.HasPrefix(variable, "POLO_GIT_PASSWORD="):
		default:
			result = append(result, variable)
		}
	}
	return append(result,
		fmt.Sprintf("GIT_CONFIG_KEY_%d=%s", count, key),
		fmt.Sprintf("GIT_CONFIG_VALUE_%d=", count),
		fmt.Sprintf("GIT_CONFIG_KEY_%d=%s", count+1, key),
		fmt.Sprintf("GIT_CONFIG_VALUE_%d=%s", count+1, credentialHelper),
		fmt.Sprintf("GIT_CONFIG_COUNT=%d", count+2),
		"POLO_GIT_USERNAME="+credentials.Username,
		"POLO_GIT_PASSWORD="+credentials.Password,
	)
}

// execCommands runs cmds one after the other, each one within timeout. What git printed
// comes back in the error with the secrets of URLs masked (a remote with a password in it):
// it goes to notifications, logs and the session logs, which visitors may read.
func (client *CLIGitClient) execCommands(timeout time.Duration, cmds ...*exec.Cmd) error {
	for _, cmd := range cmds {
		errorLines := []string{}

		ctx, cancel := context.WithTimeout(context.Background(), timeout)
		err := client.commandRunner.ExecCmds(ctx, func(sl *execution.StdLine) {
			if sl.Type == execution.StdTypeErr {
				errorLines = append(errorLines, sl.Line)
			}
		}, cmd)
		cancel()
		if err != nil {
			return errors.New(utils.RedactSecrets(fmt.Sprintf("%s\n%s", strings.Join(errorLines, "\n"), err.Error())))
		}
	}
	return nil
}
