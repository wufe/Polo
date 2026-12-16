package background

import (
	"context"
	"net/url"
	"path"

	"github.com/wufe/polo/pkg/models"
	"github.com/wufe/polo/pkg/runtime"
)

// shellRuntime runs sessions on this host: the start, stop and clean commands of the
// configuration, in the folder of the session, and an HTTP healthcheck of its target
type shellRuntime struct {
	commands SessionCommandExecution
}

func NewShellRuntime(commands SessionCommandExecution) runtime.Runtime {
	return &shellRuntime{commands: commands}
}

func (r *shellRuntime) Start(ctx context.Context, session *models.Session, hooks runtime.StartHooks) error {
	return runCommands(ctx, r.commands, session, session.GetConfiguration().Commands.Start, hooks)
}

// runCommands runs the start commands of a session, one after the other
func runCommands(ctx context.Context, commands SessionCommandExecution, session *models.Session, list []models.Command, hooks runtime.StartHooks) error {
	serving := servingCommand(list)
	for i, command := range list {
		if hooks.FromServing && i < serving {
			continue
		}
		if ctx.Err() != nil {
			return context.Canceled
		}
		status := session.GetStatus()
		// The command execution is permitted while the session is building or available
		if status != models.SessionStatusStarting && status != models.SessionStatusStarted {
			return runtime.ErrWrongSessionState
		}
		if i == serving {
			if err := hooks.Serving(); err != nil {
				return err
			}
		}
		session.NoteStep(i+1, len(list), command.Command)
		if err := commands.ExecCommand(ctx, &command, session); err != nil {
			if !command.ContinueOnError {
				return err
			}
			session.LogError([]byte(err.Error()))
			continue
		}
		hooks.Done()
		if command.StartHealthchecking {
			hooks.Healthcheck()
		}
	}
	return nil
}

// servingCommand is the index of the command that starts the server: the first one left
// running (fire_and_forget) or followed by the healthcheck (start_healthchecking); the
// first command when no command says so
func servingCommand(list []models.Command) int {
	for i, command := range list {
		if command.FireAndForget || command.StartHealthchecking {
			return i
		}
	}
	return 0
}

func (r *shellRuntime) Probe(ctx context.Context, session *models.Session, target *url.URL) (bool, error) {
	return probeHealthcheck(session, target)
}

// probeHealthcheck requests the healthcheck URL of the session, relative to target
func probeHealthcheck(session *models.Session, target *url.URL) (bool, error) {
	conf := session.GetConfiguration()
	healthcheckURL := *target
	healthcheckURL.Path = path.Join(healthcheckURL.Path, conf.Healthcheck.URL)
	return probe(conf.Healthcheck.RequestConfiguration, healthcheckURL.String(), conf.Headers, conf.Host)
}

func (r *shellRuntime) Stop(ctx context.Context, session *models.Session) error {
	err := stopCommands(ctx, r.commands, session, session.GetConfiguration().Commands.Stop)
	// What the stop commands did not stop
	r.commands.StopBackground(session)
	return err
}

// stopCommands runs stop (or clean) commands, all of them unless one fails without continue_on_error
func stopCommands(ctx context.Context, commands SessionCommandExecution, session *models.Session, list []models.Command) error {
	for _, command := range list {
		if err := ctx.Err(); err != nil {
			return err
		}
		if err := commands.ExecCommand(ctx, &command, session); err != nil {
			session.LogError([]byte(err.Error()))
			if !command.ContinueOnError {
				session.LogError([]byte("Halting"))
				return err
			}
		}
	}
	return nil
}

func (r *shellRuntime) Clean(ctx context.Context, session *models.Session) error {
	// A failed build may have left background processes running
	r.commands.StopBackground(session)
	bus := session.GetEventBus()
	for _, command := range session.GetConfiguration().Commands.Clean {
		if err := ctx.Err(); err != nil {
			return err
		}
		bus.PublishEvent(models.SessionEventTypeCleanCommandExecution, session)
		if err := r.commands.ExecCommand(ctx, &command, session); err != nil {
			session.LogError([]byte(err.Error()))
			if !command.ContinueOnError {
				session.LogError([]byte("Halting"))
				return err
			}
		}
	}
	return nil
}

func (r *shellRuntime) Resume(session *models.Session) {
	r.commands.ResumeBackground(session)
}
