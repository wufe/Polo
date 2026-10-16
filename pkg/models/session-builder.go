package models

import (
	"github.com/wufe/polo/pkg/events"
	"github.com/wufe/polo/pkg/logging"
	"github.com/wufe/polo/pkg/utils"
)

type SessionBuilder struct {
	mutexBuilder  utils.MutexBuilder
	logger        logging.Logger
	configuration *RootConfiguration
	clock         utils.Clock
	hub           *events.Hub
}

// WithEvents makes the sessions built from now on publish their events to hub
func (b *SessionBuilder) WithEvents(hub *events.Hub) *SessionBuilder {
	b.hub = hub
	return b
}

func NewSessionBuilder(mutexBuilder utils.MutexBuilder, logger logging.Logger, configuration *RootConfiguration) *SessionBuilder {
	return &SessionBuilder{
		mutexBuilder:  mutexBuilder,
		logger:        logger,
		configuration: configuration,
		clock:         utils.RealClock{},
	}
}

// WithClock makes the sessions built from now on tell time with clock
func (b *SessionBuilder) WithClock(clock utils.Clock) *SessionBuilder {
	b.clock = clock
	return b
}

func (b *SessionBuilder) Build(session *Session) *Session {
	b.logger.Trace("Building new session")
	session.clock = b.clock
	built := newSession(session, b.mutexBuilder, b.logger, b.configuration.Global.FeaturesPreview.AdvancedTerminalOutput)
	if b.hub != nil {
		built.GetEventBus().SetHub(b.hub)
	}
	return built
}
