// Package runtime is where sessions run. Polo's lifecycle (which commit, when to build,
// retry, replace or stop) is the same everywhere; only running a session depends on
// where it runs. The shell runtime (the default) runs the commands of the configuration
// on this host; the kubernetes runtime installs each session as a Helm release, in a
// namespace of its own.
package runtime

import (
	"context"
	"errors"
	"fmt"
	"net/url"

	"github.com/wufe/polo/pkg/models"
)

// ErrWrongSessionState is returned when the session stopped while starting
var ErrWrongSessionState = errors.New("Wrong session state")

// Runtime runs the sessions of an application
type Runtime interface {
	// Start starts the session in its folder (where its commit is checked out)
	Start(ctx context.Context, session *models.Session, hooks StartHooks) error
	// Probe checks once whether the session at target is healthy
	Probe(ctx context.Context, session *models.Session, target *url.URL) (bool, error)
	// Stop stops a session that is alive
	Stop(ctx context.Context, session *models.Session) error
	// Clean removes what is left of a session that stopped or failed to start
	Clean(ctx context.Context, session *models.Session) error
	// Resume picks up again a session that was alive when Polo stopped
	Resume(session *models.Session)
}

// StartHooks let the lifecycle follow a start
type StartHooks struct {
	// StepDone is called after each step that succeeded (a start command)
	StepDone func()
	// StartHealthchecking tells the healthcheck it may begin before Start returns
	// (start_healthchecking, with the shell runtime)
	StartHealthchecking func()
	// BeforeServing is called once, right before the session starts serving: before the
	// first fire_and_forget or start_healthchecking command with the shell runtime (before
	// the first command when there is neither), before the release install with kubernetes.
	// Start fails with its error.
	BeforeServing func() error
	// FromServing starts at that point: what comes before it ran already (a session that waited
	// there for a confirmation, recycle.replace: confirm, and resumes after Polo restarted)
	FromServing bool
}

// Done calls StepDone, if set
func (h StartHooks) Done() {
	if h.StepDone != nil {
		h.StepDone()
	}
}

// Healthcheck calls StartHealthchecking, if set
func (h StartHooks) Healthcheck() {
	if h.StartHealthchecking != nil {
		h.StartHealthchecking()
	}
}

// Serving calls BeforeServing, if set
func (h StartHooks) Serving() error {
	if h.BeforeServing != nil {
		return h.BeforeServing()
	}
	return nil
}

// Commands runs commands for a session, logged into its logs (background.SessionCommandExecution)
type Commands interface {
	ExecCommand(ctx context.Context, command *models.Command, session *models.Session) error
	ResumeBackground(session *models.Session)
	StopBackground(session *models.Session)
}

// Names of the runtimes, as in the configuration (runtime: shell)
const (
	Shell      = "shell"
	Kubernetes = "kubernetes"
)

// Registry holds the runtimes, by name
type Registry struct {
	runtimes map[string]Runtime
}

func NewRegistry(shell Runtime) *Registry {
	return &Registry{runtimes: map[string]Runtime{Shell: shell}}
}

// Register adds (or replaces) a runtime
func (r *Registry) Register(name string, runtime Runtime) {
	r.runtimes[name] = runtime
}

// For returns the runtime of a session: the one of its configuration, the shell one by default
func (r *Registry) For(session *models.Session) (Runtime, error) {
	name := session.GetConfiguration().Runtime
	if name == "" {
		name = Shell
	}
	runtime, ok := r.runtimes[name]
	if !ok {
		return nil, fmt.Errorf("unknown runtime %q", name)
	}
	return runtime, nil
}
