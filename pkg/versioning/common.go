package versioning

import "github.com/wufe/polo/pkg/execution"

type GitClient interface {
	Clone(baseFolder string, outputFolder string, remote string, opts ...GitCloneOpt) error
	FetchAll(repoFolder string, opts ...GitFetchAllOpt) error
	HardReset(repoFolder string, commit string, opts ...GitHardResetOpt) error
	// Sparse makes the checkout of an existing repository hold paths (see sparse.go), or every
	// file again when paths is empty; nothing when it already does
	Sparse(repoFolder string, paths []string, opts ...GitSparseOpt) error
	// UpdateSubmodules checks out the submodules under paths at the commits the checkout
	// names: in a sparse checkout git would otherwise clone those outside paths too
	UpdateSubmodules(repoFolder string, paths []string, opts ...GitSubmodulesOpt) error
}

// Credentials sign the git commands Polo runs in to an http(s) remote, through a credential
// helper fed from the environment of those commands alone (credentialEnv)
type Credentials struct {
	// Remote scopes them: only its scheme and host get them, never a submodule's other host
	Remote   string
	Username string
	Password string
}

func GetGitClient(commandRunner execution.CommandRunner) GitClient {
	// Using CLI only
	return NewCLIGitClient(commandRunner)
}

// region Clone
type GitCloneConfig struct {
	disableTerminalPrompt bool
	recurseSubmodules     bool
	credentials           *Credentials
	// sparsePaths, when set, makes the clone a sparse one: nothing checked out by the clone
	// itself, and only the contents of the files its checkouts need downloaded (partial)
	sparsePaths []string
	partial     bool
}

type GitCloneOpt = func(*GitCloneConfig)

func WithCloneDisableTerminalPrompt(value bool) GitCloneOpt {
	return func(gcc *GitCloneConfig) {
		gcc.disableTerminalPrompt = value
	}
}

func WithCloneRecurseSubmodules(value bool) GitCloneOpt {
	return func(gcc *GitCloneConfig) {
		gcc.recurseSubmodules = value
	}
}

func WithCloneCredentials(credentials *Credentials) GitCloneOpt {
	return func(gcc *GitCloneConfig) {
		gcc.credentials = credentials
	}
}

// WithCloneSparse clones for a checkout of paths only (nothing when empty); partial also
// leaves the contents of the files out of the clone, for git to fetch when a checkout needs
// them (--filter=blob:none): not for a local remote (IsLocalRemote), where git ignores it
func WithCloneSparse(paths []string, partial bool) GitCloneOpt {
	return func(gcc *GitCloneConfig) {
		gcc.sparsePaths = paths
		gcc.partial = partial
	}
}

//endregion

// region FetchAll
type GitFetchAllConfig struct {
	disableTerminalPrompt bool
	credentials           *Credentials
}

type GitFetchAllOpt = func(*GitFetchAllConfig)

func WithFetchAllDisableTerminalPrompt(value bool) GitFetchAllOpt {
	return func(gfac *GitFetchAllConfig) {
		gfac.disableTerminalPrompt = value
	}
}

func WithFetchAllCredentials(credentials *Credentials) GitFetchAllOpt {
	return func(gfac *GitFetchAllConfig) {
		gfac.credentials = credentials
	}
}

//endregion

// region HardReset
type GitHardResetConfig struct {
	disableTerminalPrompt bool
	credentials           *Credentials
}

type GitHardResetOpt = func(*GitHardResetConfig)

func WithHardResetDisableTerminalPrompt(value bool) GitHardResetOpt {
	return func(ghrc *GitHardResetConfig) {
		ghrc.disableTerminalPrompt = value
	}
}

// WithHardResetCredentials: a reset in a partial clone fetches the contents it checks out
func WithHardResetCredentials(credentials *Credentials) GitHardResetOpt {
	return func(ghrc *GitHardResetConfig) {
		ghrc.credentials = credentials
	}
}

//endregion

// region Sparse
type GitSparseConfig struct {
	disableTerminalPrompt bool
	credentials           *Credentials
	partial               bool
}

type GitSparseOpt = func(*GitSparseConfig)

func WithSparseDisableTerminalPrompt(value bool) GitSparseOpt {
	return func(c *GitSparseConfig) {
		c.disableTerminalPrompt = value
	}
}

func WithSparseCredentials(credentials *Credentials) GitSparseOpt {
	return func(c *GitSparseConfig) {
		c.credentials = credentials
	}
}

// WithSparsePartial makes the repository a partial clone as well while it has paths (see
// WithCloneSparse): its next fetches leave the contents of the files out
func WithSparsePartial(value bool) GitSparseOpt {
	return func(c *GitSparseConfig) {
		c.partial = value
	}
}

//endregion

// region UpdateSubmodules
type GitSubmodulesConfig struct {
	disableTerminalPrompt bool
	credentials           *Credentials
}

type GitSubmodulesOpt = func(*GitSubmodulesConfig)

func WithSubmodulesDisableTerminalPrompt(value bool) GitSubmodulesOpt {
	return func(c *GitSubmodulesConfig) {
		c.disableTerminalPrompt = value
	}
}

func WithSubmodulesCredentials(credentials *Credentials) GitSubmodulesOpt {
	return func(c *GitSubmodulesConfig) {
		c.credentials = credentials
	}
}

//endregion
