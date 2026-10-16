package background

import (
	"context"
	"time"

	"github.com/wufe/polo/pkg/models"
)

type SessionDestroyWorker struct {
	mediator                *Mediator
	sessionCommandExecution SessionCommandExecution
}

func NewSessionDestroyWorker(mediator *Mediator, sessionCommandExecution SessionCommandExecution) *SessionDestroyWorker {
	worker := &SessionDestroyWorker{
		mediator:                mediator,
		sessionCommandExecution: sessionCommandExecution,
	}
	return worker
}

func (w *SessionDestroyWorker) Start() {
	w.startAcceptingDestroyRequests()
}

func (w *SessionDestroyWorker) startAcceptingDestroyRequests() {
	go func() {
		for {

			sessionDestroyInput := <-w.mediator.DestroySession.Chan
			w.DestroySession(sessionDestroyInput.Session, sessionDestroyInput.Callback)
		}
	}()
}

// sessionStopTimeout bounds the execution of all the stop commands of a session
const sessionStopTimeout = 300 * time.Second

func (w *SessionDestroyWorker) DestroySession(session *models.Session, callback func(*models.Session)) {
	if !session.IsAlive() {
		return
	}

	conf := session.GetConfiguration()
	appStopCommands := conf.Commands.Stop

	for _, f := range session.L4Forwards {
		f.Deactivate()
	}

	session.SetStatus(models.SessionStatusStopping)
	if _, cancel, ok := session.Context.TryGet(models.SessionBuildContextKey); ok {
		cancel()
	}

	go func() {
		sessionStopContext, cancelSessionStop := context.WithTimeout(context.Background(), sessionStopTimeout)
		defer cancelSessionStop()

		// Destroy the session here
		aborted := false
		for _, command := range appStopCommands {
			if sessionStopContext.Err() != nil {
				aborted = true
				break
			}
			err := w.sessionCommandExecution.ExecCommand(sessionStopContext, &command, session)
			if err != nil {
				session.LogError([]byte(err.Error()))
				if !command.ContinueOnError {
					session.LogError([]byte("Halting"))
					aborted = true
					break
				}
			}
		}

		// What the stop commands did not stop
		w.sessionCommandExecution.StopBackground(session)

		if aborted || sessionStopContext.Err() != nil {
			session.LogWarn([]byte("Destruction aborted"))
			w.mediator.CleanSession.Enqueue(session, models.SessionStatusStopFailed)
			return
		}

		// In the end
		w.mediator.CleanSession.Enqueue(session, models.SessionStatusStopped)

		if callback != nil {
			callback(session)
		}
	}()
}
