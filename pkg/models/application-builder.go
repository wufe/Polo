package models

import (
	"github.com/wufe/polo/pkg/events"
	"github.com/wufe/polo/pkg/logging"
	"github.com/wufe/polo/pkg/utils"
)

type ApplicationBuilder struct {
	mutexBuilder utils.MutexBuilder
	logger       logging.Logger
	hub          *events.Hub
}

// WithEvents makes the applications built from now on publish their events to hub
func (b *ApplicationBuilder) WithEvents(hub *events.Hub) *ApplicationBuilder {
	b.hub = hub
	return b
}

func NewApplicationBuilder(mutexBuilder utils.MutexBuilder, logger logging.Logger) *ApplicationBuilder {
	return &ApplicationBuilder{
		mutexBuilder: mutexBuilder,
		logger:       logger,
	}
}

func (b *ApplicationBuilder) Build(configuration *ApplicationConfiguration, filename string) (*Application, error) {
	application, err := newApplication(configuration, filename, b.mutexBuilder, b.logger)
	if err == nil && b.hub != nil {
		application.GetEventBus().SetHub(b.hub)
	}
	return application, err
}

func (b *ApplicationBuilder) BuildConfiguration(configuration *ApplicationConfiguration) (*ApplicationConfiguration, error) {
	return NewApplicationConfiguration(configuration, b.mutexBuilder)
}
