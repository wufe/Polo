package pkg

import (
	"path/filepath"

	"github.com/wufe/polo/pkg/auth"
	"github.com/wufe/polo/pkg/background"
	"github.com/wufe/polo/pkg/background/queues"
	"github.com/wufe/polo/pkg/events"
	"github.com/wufe/polo/pkg/execution"
	"github.com/wufe/polo/pkg/http/net"
	"github.com/wufe/polo/pkg/http/proxy"
	"github.com/wufe/polo/pkg/http/rest"
	"github.com/wufe/polo/pkg/http/routing"
	"github.com/wufe/polo/pkg/http/webhooks"
	"github.com/wufe/polo/pkg/integrations"
	"github.com/wufe/polo/pkg/logging"
	"github.com/wufe/polo/pkg/mcp"
	"github.com/wufe/polo/pkg/models"
	"github.com/wufe/polo/pkg/runtime"
	"github.com/wufe/polo/pkg/runtime/kubernetes"
	"github.com/wufe/polo/pkg/services"
	"github.com/wufe/polo/pkg/storage"
	"github.com/wufe/polo/pkg/utils"
	"github.com/wufe/polo/pkg/versioning"
)

// ConfigurationLoader returns the root configuration and the applications it defines
type ConfigurationLoader func(environment utils.Environment, applicationBuilder *models.ApplicationBuilder, logger logging.Logger) (*models.RootConfiguration, []*models.Application)

// AppOptions replace parts of Polo. Every field left empty gets the production one:
// the server uses AppOptions{}, the tests swap in what they need.
type AppOptions struct {
	Environment       utils.Environment
	Logger            logging.Logger
	Configuration     ConfigurationLoader
	Database          storage.Database
	CommandRunner     execution.CommandRunner
	GitClient         versioning.GitClient
	RepositoryFetcher versioning.RepositoryFetcher
	PortRetriever     net.PortRetriever
	Clock             utils.Clock
}

// App is Polo, wired together. NewApp is the one place where its parts are built,
// for the server and for the tests alike.
type App struct {
	Environment        utils.Environment
	Logger             logging.Logger
	Configuration      *models.RootConfiguration
	Applications       []*models.Application
	Database           storage.Database
	ApplicationStorage *storage.Application
	SessionStorage     *storage.Session
	Mediator           *background.Mediator
	Events             *events.Hub
	QueryService       *services.QueryService
	RequestService     *services.RequestService
	Startup            *Startup
}

// NewApp builds Polo. Nothing runs until App.Startup.Start is called.
func NewApp(options AppOptions) *App {
	environment := options.Environment
	if environment == nil {
		environment = utils.DetectEnvironment()
	}
	logger := options.Logger
	if logger == nil {
		logger = logging.NewLogger(environment)
		// What the standard library logs (net/http's servers) gets Polo's format too
		logging.RedirectStandardLog(logger)
	}
	mutexBuilder := utils.MutexBuilder(func() utils.RWLocker {
		return utils.GetMutex(environment)
	})
	clock := options.Clock
	if clock == nil {
		clock = utils.RealClock{}
	}

	// Git
	commandRunner := options.CommandRunner
	if commandRunner == nil {
		commandRunner = execution.NewCommandRunner()
	}
	gitClient := options.GitClient
	if gitClient == nil {
		gitClient = versioning.GetGitClient(commandRunner)
	}
	repositoryFetcher := options.RepositoryFetcher
	if repositoryFetcher == nil {
		repositoryFetcher = versioning.NewRepositoryFetcher(gitClient)
	}

	// Events of applications and sessions, for the manager's stream
	hub := events.NewHub()

	// Configuration (.yml)
	applicationBuilder := models.NewApplicationBuilder(mutexBuilder, logger).WithEvents(hub)
	loadConfiguration := options.Configuration
	if loadConfiguration == nil {
		loadConfiguration = storage.LoadConfigurations
	}
	configuration, applications := loadConfiguration(environment, applicationBuilder, logger)
	if configuration.Global.Debug {
		// global.debug: the debug lines too (the output of the commands of the sessions)
		logging.EnableDebug(logger)
	}
	sessionBuilder := models.NewSessionBuilder(mutexBuilder, logger, configuration).WithClock(clock).WithEvents(hub)
	// global.max_concurrent_sessions, which Polo takes again when the file changes
	sessionsLimit := models.NewSessionsLimit(configuration.Global.MaxConcurrentSessions)

	// Storage
	database := options.Database
	if database == nil {
		database = storage.NewDB(environment.GetExecutableFolder(), logger)
	}
	applicationStorage := storage.NewApplication(environment)
	sessionStorage := storage.NewSession(database, mutexBuilder, logger)

	// Queues and workers
	mediator := background.NewMediator(
		queues.NewSessionBuild(),
		queues.NewSessionDestroy(),
		queues.NewSessionFilesystem(),
		queues.NewSessionCleanup(),
		queues.NewSessionStart(),
		queues.NewSessionHealthCheck(),
		queues.NewApplicationInit(),
		queues.NewApplicationFetch(),
	)
	portRetriever := options.PortRetriever
	if portRetriever == nil {
		portRetriever = net.NewPortRetriever(logger)
	}
	// How the commands left running for the sessions went wrong, with their last lines
	backgroundExits := storage.NewBackgroundExits(database)
	sessionCommandExecution := background.NewSessionCommandExecution(portRetriever, commandRunner, configuration, applicationStorage, backgroundExits, logger)
	// Where sessions run: the commands on this host by default
	shellRuntime := background.NewShellRuntime(sessionCommandExecution)
	runtimes := runtime.NewRegistry(shellRuntime)
	runtimes.Register(runtime.Kubernetes, kubernetes.New(shellRuntime, sessionCommandExecution, commandRunner))

	// Services
	// Development only: the Vite server of the client
	devServer := services.NewDevServer(environment, logger)
	staticService := services.NewStaticService(environment, logger, configuration, devServer)
	queryService := services.NewQueryService(environment, sessionStorage, applicationStorage, logger)
	requestService := services.NewRequestService(environment, sessionStorage, applicationStorage, mediator)
	graphService := services.NewGraphService(applicationStorage, sessionStorage, logger)
	notesService := services.NewNotesService(storage.NewNotes(database), applicationStorage, clock, logger)
	// Detect and the sub-applications read the remotes in clones of their own, next to the
	// applications'; the last folders of each template are kept there too
	inspect := filepath.Join(configuration.Global.SessionsFolder, ".inspect")
	inspector := versioning.NewInspector(inspect)
	subApplications := services.NewSubApplications(inspector, applicationBuilder, filepath.Join(inspect, "templates"), logger)

	// HTTP
	proxyHandler := proxy.NewHandler(environment, logger, configuration, devServer)
	routingHandler := routing.NewHandler(environment, &configuration.Global, proxyHandler, sessionStorage, applicationStorage, queryService, requestService, staticService, logger)
	health := services.NewHealth()
	// A broken auth configuration stops Polo: it must not start open by mistake
	authenticator, err := auth.New(configuration.Global.Auth, database, logger)
	if err != nil {
		logger.Fatalf("Authentication: %s", err)
	}
	authenticator.WithSessions(func(uuid string) (models.SessionStatus, string, string, bool) {
		session := sessionStorage.GetByUUID(uuid)
		if session == nil {
			// Failures outlive the dead sessions kept in the storage
			if failed, err := queryService.GetFailedSession(uuid); err == nil {
				session = failed
			}
		}
		if session == nil {
			return "", "", "", false
		}
		application, checkout := routing.SessionPlace(session)
		return session.GetStatus(), application, checkout, true
	})
	authenticator.WithNotes(func(id string) (string, string, bool) {
		note, err := notesService.Find(id)
		if err != nil {
			return "", "", false
		}
		return note.Application, note.Checkout, true
	})
	// What each role may with an application: its configuration of now (the files are read again)
	authenticator.WithApplications(func(name string, checkout string) (models.ApplicationConfiguration, bool) {
		application := applicationStorage.Get(name)
		if application == nil {
			return models.ApplicationConfiguration{}, false
		}
		if checkout == "" {
			return application.GetConfiguration(), true
		}
		return application.ConfigurationFor(checkout), true
	}, func() []string {
		names := []string{}
		for _, application := range applicationStorage.GetAll() {
			names = append(names, application.GetConfiguration().Name)
		}
		return names
	})
	// The applications ask for a sign-in once routed, as their roles say
	routingHandler.WithAuth(authenticator)
	// The limits on sign-in attempts count by client address; promoted users leave this file
	authenticator.WithClientAddress(routingHandler.ClientAddress).WithConfigurationFile(configuration.GlobalFile)
	restHandler := rest.NewHandler(environment, staticService, routingHandler, proxyHandler, queryService, requestService, graphService, notesService, hub, health, authenticator, logger)
	restHandler.RegisterConfiguration(configuration, environment.GetExecutableFolder(), applicationBuilder, authenticator, inspector, subApplications)
	restHandler.RegisterBackgroundExits(backgroundExits)
	webhooks.NewHandler(configuration.Global.Webhooks, applicationStorage, sessionStorage, mediator, logger).WithTemplates(subApplications.Kick).Register(restHandler.Router)
	if configuration.Global.MCP.Enabled {
		mcp.NewHandler(notesService, applicationStorage, authenticator.Enabled).Register(restHandler.Router)
		restHandler.WithMCP()
		logger.Infof("MCP server at %s", mcp.Path)
	}
	integrationsHandler := integrations.NewHandler(configuration, queryService, environment, logger)

	startup := NewStartup(StartupParams{
		Configuration:       configuration,
		Applications:        applications,
		Handler:             restHandler,
		IntegrationsHandler: integrationsHandler,
		Static:              staticService,
		DevServer:           devServer,
		Health:              health,
		Runtimes:            runtimes,
		AppStorage:          applicationStorage,
		SesStorage:          sessionStorage,
		Mediator:            mediator,
		ApplicationBuilder:  applicationBuilder,
		SessionBuilder:      sessionBuilder,
		Database:            database,
		CommandRunner:       commandRunner,
		Events:              hub,
		Notes:               notesService,
		BackgroundExits:     backgroundExits,
		Auth:                authenticator,
		Folder:              environment.GetExecutableFolder(),
		SessionsLimit:       sessionsLimit,
		SubApplications:     subApplications,
		Logger:              logger,

		SessionBuildWorker:       background.NewSessionBuildWorker(sessionsLimit, applicationStorage, sessionStorage, mediator, sessionBuilder, logger, runtimes, portRetriever),
		SessionStartWorker:       background.NewSessionStartWorker(sessionStorage, mediator, logger).WithClock(clock),
		SessionCleanWorker:       background.NewSessionCleanWorker(sessionStorage, mediator, runtimes),
		SessionFilesystemWorker:  background.NewSessionFilesystemWorker(gitClient, mediator),
		SessionDestroyWorker:     background.NewSessionDestroyWorker(mediator, runtimes),
		SessionHealthcheckWorker: background.NewSessionHealthcheckWorker(mediator, runtimes, logger),
		ApplicationInitWorker:    background.NewApplicationInitWorker(&configuration.Global, gitClient, mediator, logger),
		ApplicationFetchWorker:   background.NewApplicationFetchWorker(sessionStorage, repositoryFetcher, gitClient, mediator, logger),
	})

	return &App{
		Environment:        environment,
		Logger:             logger,
		Configuration:      configuration,
		Applications:       applications,
		Database:           database,
		ApplicationStorage: applicationStorage,
		SessionStorage:     sessionStorage,
		Mediator:           mediator,
		Events:             hub,
		QueryService:       queryService,
		RequestService:     requestService,
		Startup:            startup,
	}
}
