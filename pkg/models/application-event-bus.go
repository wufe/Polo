package models

import (
	"github.com/wufe/polo/pkg/events"
	"github.com/wufe/polo/pkg/logging"
	"github.com/wufe/polo/pkg/utils"
)

const (
	ApplicationEventTypeNone                    ApplicationEventType = "none"
	ApplicationEventTypeInitializationStarted   ApplicationEventType = "initialization_started"
	ApplicationEventTypeInitializationCompleted ApplicationEventType = "initialization_completed"
	ApplicationEventTypeFetchStarted            ApplicationEventType = "fetch_started"
	ApplicationEventTypeFetchCompleted          ApplicationEventType = "fetch_completed"
	ApplicationEventTypeHotSwap                 ApplicationEventType = "hot_swap"
	ApplicationEventTypeAutoStart               ApplicationEventType = "auto_start"
	ApplicationEventTypeSessionBuild            ApplicationEventType = "session_build"
	ApplicationEventTypeSessionBuildFailed      ApplicationEventType = "session_build_failed"
	ApplicationEventTypeSessionBuildSucceeded   ApplicationEventType = "session_build_succeeded"
	ApplicationEventTypeSessionCleaned          ApplicationEventType = "session_cleaned"

	eventsBuffer = 100
)

type BusEventType string

func (t BusEventType) String() string {
	return string(t)
}

type ApplicationEventType string

func (t ApplicationEventType) String() string {
	return string(t)
}

type ApplicationEvent struct {
	EventType    ApplicationEventType
	Application  *Application
	EventPayload interface{}
}

// ApplicationEventBus carries the events of one application.
// GetChan returns a channel of them (tests read it); every event also goes to the hub,
// when there is one (the manager's event stream).
type ApplicationEventBus struct {
	utils.RWLocker
	ch  chan ApplicationEvent
	log logging.Logger
	hub *events.Hub
}

func NewApplicationEventBus(mutexBuilder utils.MutexBuilder, logger logging.Logger) *ApplicationEventBus {
	return &ApplicationEventBus{
		RWLocker: mutexBuilder(),
		ch:       make(chan ApplicationEvent, eventsBuffer),
		log:      logger,
	}
}

func (b *ApplicationEventBus) GetChan() <-chan ApplicationEvent {
	return b.ch
}

// PublishEvent never blocks: when nobody reads the channel and it is full, the oldest
// event makes room (it used to empty half of it, losing recent events)
func (b *ApplicationEventBus) PublishEvent(eventType ApplicationEventType, application *Application, payloadObjects ...interface{}) {
	b.log.Tracef("Publishing event %q", eventType)
	event := ApplicationEvent{
		EventType:    eventType,
		Application:  application,
		EventPayload: payloadObjects,
	}
	b.Lock()
	hub := b.hub
	for {
		select {
		case b.ch <- event:
			b.Unlock()
			if hub != nil && application != nil {
				hub.Publish(events.Event{
					Type:        string(eventType),
					Kind:        "application",
					Application: application.GetConfiguration().Name,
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
func (b *ApplicationEventBus) SetHub(hub *events.Hub) {
	b.Lock()
	defer b.Unlock()
	b.hub = hub
}

func (b *ApplicationEventBus) Close() {}
