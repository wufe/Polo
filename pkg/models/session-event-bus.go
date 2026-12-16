package models

import (
	"github.com/wufe/polo/pkg/events"
	"github.com/wufe/polo/pkg/utils"
)

const (
	SessionEventTypeBuildStarted             SessionEventType = "build_started"
	SessionEventTypePreparingFolders         SessionEventType = "preparing_folders"
	SessionEventTypePreparingFoldersFailed   SessionEventType = "preparing_folders_failed"
	SessionEventTypeCommandsExecutionStarted SessionEventType = "commands_execution_started"
	SessionEventTypeCommandsExecutionFailed  SessionEventType = "commands_execution_failed"
	SessionEventTypeWarmupStarted            SessionEventType = "warmup_started"
	SessionEventTypeWarmupFailed             SessionEventType = "warmup_failed"
	SessionEventTypeHealthcheckStarted       SessionEventType = "healthcheck_started"
	SessionEventTypeHealthcheckFailed        SessionEventType = "healthcheck_failed"
	SessionEventTypeHealthcheckSucceded      SessionEventType = "healthcheck_succeeded"
	SessionEventTypeBuildGettingRetried      SessionEventType = "build_getting_retried"
	SessionEventTypeFolderClean              SessionEventType = "folder_clean"
	SessionEventTypeCleanCommandExecution    SessionEventType = "clean_command_execution"
	SessionEventTypeSessionAvailable         SessionEventType = "session_available"
	SessionEventTypeSessionStarted           SessionEventType = "session_started"
	// Built, it waits for a builder to switch to it (recycle.replace: confirm); then confirmed
	SessionEventTypeHeld      SessionEventType = "held"
	SessionEventTypeConfirmed SessionEventType = "confirmed"
)

type SessionEventType string

func (t SessionEventType) String() string {
	return string(t)
}

type SessionBuildEvent struct {
	EventType SessionEventType
	Session   *Session
}

// SessionLifetimeEventBus carries the events of one session.
// GetChan returns a channel of them (tests read it); every event also goes to the hub,
// when there is one (the manager's event stream).
type SessionLifetimeEventBus struct {
	utils.RWLocker
	ch  chan SessionBuildEvent
	hub *events.Hub
}

func NewSessionBuildEventBus(mutexBuilder utils.MutexBuilder) *SessionLifetimeEventBus {
	return &SessionLifetimeEventBus{
		RWLocker: mutexBuilder(),
		ch:       make(chan SessionBuildEvent, eventsBuffer),
	}
}

func (b *SessionLifetimeEventBus) GetChan() <-chan SessionBuildEvent {
	return b.ch
}

// PublishEvent never blocks: when nobody reads the channel and it is full, the oldest
// event makes room (it used to empty half of it, losing recent events)
func (b *SessionLifetimeEventBus) PublishEvent(eventType SessionEventType, session *Session) {
	if session != nil {
		// The helper of the session it replaces says where it is
		session.noteEvent(eventType)
	}
	event := SessionBuildEvent{EventType: eventType, Session: session}
	b.Lock()
	hub := b.hub
	for {
		select {
		case b.ch <- event:
			b.Unlock()
			if hub != nil && session != nil {
				hub.Publish(events.Event{
					Type:        string(eventType),
					Kind:        "session",
					Application: session.ApplicationName,
					Session:     session.UUID,
					Checkout:    session.Checkout,
					Status:      string(session.GetStatus()),
				})
			}
			return
		default:
			select {
			case <-b.ch:
			default:
			}
		}
	}
}

// SetHub makes the bus forward its events to hub
func (b *SessionLifetimeEventBus) SetHub(hub *events.Hub) {
	b.Lock()
	defer b.Unlock()
	b.hub = hub
}

func (b *SessionLifetimeEventBus) Close() {}
