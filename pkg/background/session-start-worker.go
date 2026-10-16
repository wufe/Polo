package background

import (
	"fmt"
	"math"
	"time"

	"github.com/wufe/polo/pkg/logging"
	"github.com/wufe/polo/pkg/models"
	"github.com/wufe/polo/pkg/storage"
	"github.com/wufe/polo/pkg/utils"
)

type SessionStartWorker struct {
	sessionStorage *storage.Session
	mediator       *Mediator
	logger         logging.Logger
	clock          utils.Clock
}

func NewSessionStartWorker(
	sessionStorage *storage.Session,
	mediator *Mediator,
	logger logging.Logger,
) *SessionStartWorker {
	worker := &SessionStartWorker{
		sessionStorage: sessionStorage,
		mediator:       mediator,
		logger:         logger,
		clock:          utils.RealClock{},
	}
	return worker
}

// WithClock makes the worker tell time (and wait) with clock
func (w *SessionStartWorker) WithClock(clock utils.Clock) *SessionStartWorker {
	w.clock = clock
	return w
}

func (w *SessionStartWorker) Start() {
	w.startAcceptingSessionStartRequests()
}

func (w *SessionStartWorker) startAcceptingSessionStartRequests() {
	go func() {
		for {
			request := <-w.mediator.StartSession.Chan
			w.MarkSessionAsStarted(request.Session)
		}
	}()
}

func (w *SessionStartWorker) MarkSessionAsStarted(session *models.Session) {
	session.SetStatus(models.SessionStatusStarted)
	session.ResetStartupRetriesCount()
	conf := session.GetConfiguration()
	if conf.Branches.BranchIsBeingWatched(session.Checkout, w.logger) {
		session.SetMaxAge(-1)
	} else {
		session.SetMaxAge(conf.Recycle.InactivityTimeout)
		if session.GetMaxAge() > 0 {
			w.startSessionInactivityTimer(session)
		}
	}

	// FEATURE: Hot swap
	// Checks if this session replaces something else
	replaces := session.GetReplaces()
	if len(replaces) > 0 {
		for _, replaced := range replaces {
			// Notify the previous one that it has been replaced
			replaced.SetReplacedBy(session)
			// And destroy it
			w.mediator.DestroySession.Enqueue(replaced, nil)
		}
	}
	// Reset status of current session
	session.SetReplaces(nil)

	w.sessionStorage.Update(session)

	for _, f := range session.L4Forwards {
		f.RefreshWithVariables(session.Variables)

		err := f.Activate(func(address string) {
			session.MarkAsBeingRequested()
		})

		forwarding := fmt.Sprintf(
			"[%s:%s]->[%s:%s]",
			f.SourceHost,
			f.SourcePort,
			f.DestinationHost,
			f.DestinationPort,
		)

		if err != nil {
			session.LogError([]byte(fmt.Sprintf("Cannot forward %s: %v", forwarding, err)))
		} else {
			session.LogInfo([]byte(fmt.Sprintf("Forwarding %s", forwarding)))
		}
	}

	session.GetEventBus().PublishEvent(models.SessionEventTypeSessionStarted, session)
}

// startSessionInactivityTimer destroys the session once nobody has used it for
// recycle.inactivity_timeout seconds (requests push the deadline, see MarkAsBeingRequested).
// Every second, the age of the session becomes the seconds left.
func (w *SessionStartWorker) startSessionInactivityTimer(session *models.Session) {
	conf := session.GetConfiguration()
	session.SetInactiveAt(w.clock.Now().Add(time.Second * time.Duration(conf.Recycle.InactivityTimeout)))
	go func() {
		for {
			status := session.GetStatus()
			if status != models.SessionStatusStarted {
				return
			}

			left := session.GetInactiveAt().Sub(w.clock.Now())
			if left < 0 {
				w.mediator.DestroySession.Enqueue(session, nil)
				return
			}
			session.SetMaxAge(int(math.Ceil(left.Seconds())))
			<-w.clock.After(time.Second)
		}
	}()
}
