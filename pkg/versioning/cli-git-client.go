package versioning

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path"
	"strings"
	"time"

	"github.com/wufe/polo/pkg/execution"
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

	if cfg.recurseSubmodules {
		args = append(args, "--recurse-submodules")
	}

	args = append(args, remote)
	args = append(args, outputFolder)

	cmd := gitCommand(baseFolder, cfg.disableTerminalPrompt, args...)
	return client.execCommands(gitCloneTimeout, cmd)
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
	cmd := gitCommand(repoFolder, cfg.disableTerminalPrompt, "fetch", "--force", "-u", "--refmap=", "origin", "+refs/*:refs/*", "--prune")
	return client.execCommands(gitFetchTimeout, cmd)
}

func (client *CLIGitClient) HardReset(repoFolder string, commit string, opts ...GitHardResetOpt) error {

	cfg := &GitHardResetConfig{}

	for _, opt := range opts {
		opt(cfg)
	}

	stash := gitCommand(repoFolder, cfg.disableTerminalPrompt, "stash", "-u")
	reset := gitCommand(repoFolder, cfg.disableTerminalPrompt, "reset", "--hard", commit)

	return client.execCommands(gitResetTimeout, stash, reset)
}

// gitCommand builds a git command running in dir.
// It inherits Polo's environment (PATH, HOME, SSH_AUTH_SOCK, credential helpers):
// only GIT_TERMINAL_PROMPT is added when prompts are disabled.
func gitCommand(dir string, disableTerminalPrompt bool, args ...string) *exec.Cmd {
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	cmd.Env = os.Environ()
	if disableTerminalPrompt {
		cmd.Env = append(cmd.Env, "GIT_TERMINAL_PROMPT=0")
	} else {
		execution.AllowTerminal(cmd)
	}
	return cmd
}

// execCommands runs cmds one after the other, each one within timeout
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
			return fmt.Errorf("%s\n%s", strings.Join(errorLines, "\n"), err.Error())
		}
	}
	return nil
}
