package pkg

import (
	"context"
	"fmt"
	"net/http"
	"time"

	"github.com/wufe/polo/pkg/background"
	"github.com/wufe/polo/pkg/background/queues"
	"github.com/wufe/polo/pkg/http/rest"
	"github.com/wufe/polo/pkg/integrations"
	"github.com/wufe/polo/pkg/logging"
	"github.com/wufe/polo/pkg/models"
	"github.com/wufe/polo/pkg/services"
	"github.com/wufe/polo/pkg/storage"
	"go.uber.org/dig"

	_ "net/http/pprof"
)

type Startup struct {
	configuration       *models.RootConfiguration
	applications        []*models.Application
	handler             *rest.Handler
	integrationsHandler *integrations.Handler
	static              *services.StaticService
	appStorage          *storage.Application
	sesStorage          *storage.Session
	mediator            *background.Mediator
	applicationBuilder  *models.ApplicationBuilder
	sessionBuilder      *models.SessionBuilder
	log                 logging.Logger

	sessionBuildWorker       *background.SessionBuildWorker
	sessionStartWorker       *background.SessionStartWorker
	sessionCleanWorker       *background.SessionCleanWorker
	sessionFilesystemWorker  *background.SessionFilesystemWorker
	sessionDestroyWorker     *background.SessionDestroyWorker
	sessionHealthcheckWorker *background.SessionHealthcheckWorker
	applicationInitWorker    *background.ApplicationInitWorker
	applicationFetchWorker   *background.ApplicationFetchWorker
}

type StartupParams struct {
	dig.In
	Configuration *models.RootConfiguration
	// Applications is initially loaded from DI's AddConfiguration method
	Applications        []*models.Application
	Handler             *rest.Handler
	IntegrationsHandler *integrations.Handler
	Static              *services.StaticService
	AppStorage          *storage.Application
	SesStorage          *storage.Session
	Mediator            *background.Mediator
	ApplicationBuilder  *models.ApplicationBuilder
	SessionBuilder      *models.SessionBuilder
	Logger              logging.Logger

	SessionBuildWorker       *background.SessionBuildWorker
	SessionStartWorker       *background.SessionStartWorker
	SessionCleanWorker       *background.SessionCleanWorker
	SessionFilesystemWorker  *background.SessionFilesystemWorker
	SessionDestroyWorker     *background.SessionDestroyWorker
	SessionHealthcheckWorker *background.SessionHealthcheckWorker
	ApplicationInitWorker    *background.ApplicationInitWorker
	ApplicationFetchWorker   *background.ApplicationFetchWorker
}

type StartupOptions struct {
	WatchApplications bool
	LoadSessionHelper bool
	StartServer       bool
}

func NewStartup(params StartupParams) *Startup {
	return &Startup{
		configuration:       params.Configuration,
		applications:        params.Applications,
		handler:             params.Handler,
		integrationsHandler: params.IntegrationsHandler,
		static:              params.Static,
		appStorage:          params.AppStorage,
		sesStorage:          params.SesStorage,
		mediator:            params.Mediator,
		applicationBuilder:  params.ApplicationBuilder,
		sessionBuilder:      params.SessionBuilder,
		log:                 params.Logger,

		sessionBuildWorker:       params.SessionBuildWorker,
		sessionStartWorker:       params.SessionStartWorker,
		sessionCleanWorker:       params.SessionCleanWorker,
		sessionFilesystemWorker:  params.SessionFilesystemWorker,
		sessionDestroyWorker:     params.SessionDestroyWorker,
		sessionHealthcheckWorker: params.SessionHealthcheckWorker,
		applicationInitWorker:    params.ApplicationInitWorker,
		applicationFetchWorker:   params.ApplicationFetchWorker,
	}
}

func (s *Startup) Start(options *StartupOptions) {
	if options == nil {
		options = &StartupOptions{
			WatchApplications: true,
			LoadSessionHelper: true,
			StartServer:       true,
		}
	}

	s.sessionBuildWorker.Start()
	s.sessionStartWorker.Start()
	s.sessionCleanWorker.Start()
	s.sessionFilesystemWorker.Start()
	s.sessionDestroyWorker.Start()
	s.sessionHealthcheckWorker.Start()
	s.applicationInitWorker.Start()
	s.applicationFetchWorker.Start()

	s.loadApplications()
	s.storeApplications()
	if options.WatchApplications {
		s.watchApplications(context.Background())
	}
	s.loadSessions()
	s.startSessions()
	if options.LoadSessionHelper {
		s.static.LoadSessionHelper()
	}

	if s.configuration.Global.Debug {
		s.startDebugServer()
	}

	if s.configuration.Global.Integrations.Enabled {
		s.startIntegrationServer()
	}

	if options.StartServer {
		s.startServer()
	}
}

func (s *Startup) loadApplications() {
	for _, application := range s.applications {
		go func(a *models.Application) {
			err := s.mediator.ApplicationInit.Enqueue(a)
			if err != nil {
				s.log.Errorf("Error while loading application: %s", err.Error())
			}
		}(application)
	}
}

func (s *Startup) storeApplications() {
	for _, application := range s.applications {
		s.appStorage.Add(application)
	}
}

func (s *Startup) watchApplications(ctx context.Context) {
	for _, application := range s.applications {
		var filename string
		application.WithRLock(func(a *models.Application) {
			filename = a.Filename
		})
		conf := application.GetConfiguration()
		s.log.Infof("Watching file %s for app %s", filename, conf.Name)
		go func(filename string, application *models.Application, conf models.ApplicationConfiguration) {
			for {
				select {
				case <-ctx.Done():
					return
				default:
					time.Sleep(2 * time.Second)
					// Read quietly: problems get logged once, when the configuration changes
					rootConfig, warnings, err := storage.ReadConfiguration(filename, s.applicationBuilder)
					if err != nil {
						continue
					}
					if rootConfig.ApplicationConfigurations != nil {
						for _, c := range rootConfig.ApplicationConfigurations {
							if c.Name == conf.Name {
								newConf := *c
								if !models.ConfigurationAreEqual(conf, newConf) {
									s.log.Infof("[APP:%s] Configuration changed", newConf.Name)
									for _, warning := range warnings {
										s.log.Warnf("Configuration file %s: %s", filename, warning)
									}
									application.SetConfiguration(newConf)
									conf = newConf
									sessions := s.sesStorage.GetByApplicationName(conf.Name)
									for _, session := range sessions {
										session.InitializeConfiguration()
									}
								}
							}
						}
					}
				}
			}
		}(filename, application, conf)
	}
}

func (s *Startup) loadSessions() {
	s.sesStorage.LoadSessions(s.appStorage, s.sessionBuilder)
}

func (s *Startup) startSessions() {
	for _, session := range s.sesStorage.GetAllAliveSessions() {
		s.mediator.HealthcheckSession.Enqueue(queues.SessionHealthcheckInput{
			Session: session,
		})
	}
}

func (s *Startup) startServer() {
	address := fmt.Sprintf("%s:%d", s.configuration.Global.Host, s.configuration.Global.Port)

	server := &http.Server{
		Addr:    address,
		Handler: s.handler.Router,
	}

	s.log.Infof("Server started on address %s", address)
	if s.configuration.Global.Port == 443 {
		if err := server.ListenAndServeTLS(s.configuration.Global.TLSCertFile, s.configuration.Global.TLSKeyFile); err != http.ErrServerClosed {
			panic(err)
		}
	} else {
		if err := server.ListenAndServe(); err != http.ErrServerClosed {
			panic(err)
		}
	}
}

func (s *Startup) startDebugServer() {
	address := "0.0.0.0:7779"
	s.log.Infof("Starting debug server on address %s", address)

	go func() {
		s.log.Infof("running debug server: %s", http.ListenAndServe(address, nil))
	}()
}

func (s *Startup) startIntegrationServer() {
	address := fmt.Sprintf("%s:%d", s.configuration.Global.Integrations.Server.Host, s.configuration.Global.Integrations.Server.Port)

	server := &http.Server{
		Addr:    address,
		Handler: s.integrationsHandler.Router,
	}

	s.log.Infof("Starting integrations server on address %s", address)
	go func() {
		if err := server.ListenAndServe(); err != http.ErrServerClosed {
			panic(err)
		}
	}()
}
