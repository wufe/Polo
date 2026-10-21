package background

import (
	"context"
	"time"

	"github.com/wufe/polo/pkg/models"
	"github.com/wufe/polo/pkg/runtime"
)

type SessionDestroyWorker struct {
	mediator *Mediator
	runtimes *runtime.Registry
}

func NewSessionDestroyWorker(mediator *Mediator, runtimes *runtime.Registry) *SessionDestroyWorker {
	worker := &SessionDestroyWorker{
		mediator: mediator,
		runtimes: runtimes,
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

// sessionStopTimeout bounds the stop of a session (all of its stop commands)
const sessionStopTimeout = 300 * time.Second

func (w *SessionDestroyWorker) DestroySession(session *models.Session, callback func(*models.Session)) {
	if !session.IsAlive() {
		return
	}

	for _, f := range session.L4Forwards {
		f.Deactivate()
	}

	session.SetStatus(models.SessionStatusStopping)
	if _, cancel, ok := session.Context.TryGet(models.SessionBuildContextKey); ok {
		cancel()
	}

	// A held session never served: nothing of it runs (recycle.replace: confirm)
	if session.Unhold() {
		session.LogInfo([]byte("Stopped while it waited for a confirmation"))
		go func() {
			w.mediator.CleanSession.Enqueue(session, models.SessionStatusStopped)
			if callback != nil {
				callback(session)
			}
		}()
		return
	}

	go func() {
		sessionStopContext, cancelSessionStop := context.WithTimeout(context.Background(), sessionStopTimeout)
		defer cancelSessionStop()

		// Destroy the session here
		// The runtime logs why it could not stop the session
		sessionRuntime, err := w.runtimes.For(session)
		if err != nil {
			session.LogError([]byte(err.Error()))
		} else {
			err = sessionRuntime.Stop(sessionStopContext, session)
		}
		if err != nil || sessionStopContext.Err() != nil {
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
