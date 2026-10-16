package tests

import (
	"github.com/wufe/polo/internal/tests/storage_fixture"
	"github.com/wufe/polo/internal/tests/utils_fixture"
	"github.com/wufe/polo/pkg"
	"github.com/wufe/polo/pkg/background"
	"github.com/wufe/polo/pkg/execution"
	"github.com/wufe/polo/pkg/http/net"
	"github.com/wufe/polo/pkg/logging"
	"github.com/wufe/polo/pkg/models"
	"github.com/wufe/polo/pkg/services"
	"github.com/wufe/polo/pkg/storage"
	"github.com/wufe/polo/pkg/utils"
	"github.com/wufe/polo/pkg/versioning"
)

// InjectableServices are the test doubles a test can swap in; nil fields get the real ones
type InjectableServices struct {
	RepositoryFetcher versioning.RepositoryFetcher
	GitClient         versioning.GitClient
	CommandRunner     execution.CommandRunner
	PortRetriever     net.PortRetriever
}

// DI is a Polo built by pkg.NewApp, the same wiring as the server's,
// with test doubles, an in-memory database and the given applications
type DI struct {
	app *pkg.App
}

// Fixture builds and starts Polo for a test: workers and applications, no HTTP server
func Fixture(injectable *InjectableServices, applicationConfigurations ...*models.ApplicationConfiguration) *DI {
	if injectable == nil {
		injectable = &InjectableServices{}
	}
	environment := utils_fixture.BuildTestEnvironment()
	app := pkg.NewApp(pkg.AppOptions{
		Environment:       environment,
		Configuration:     testConfiguration(applicationConfigurations),
		Database:          storage_fixture.NewDB(logging.NewLogger(environment)),
		CommandRunner:     injectable.CommandRunner,
		GitClient:         injectable.GitClient,
		RepositoryFetcher: injectable.RepositoryFetcher,
		PortRetriever:     injectable.PortRetriever,
	})

	app.Startup.Start(&pkg.StartupOptions{
		WatchApplications: false,
		LoadSessionHelper: false,
		StartServer:       false,
	})

	return &DI{app: app}
}

// testConfiguration returns a configuration made of the given applications
func testConfiguration(applicationConfigurations []*models.ApplicationConfiguration) pkg.ConfigurationLoader {
	return func(environment utils.Environment, applicationBuilder *models.ApplicationBuilder, logger logging.Logger) (*models.RootConfiguration, []*models.Application) {
		configuration := &models.RootConfiguration{
			Global: models.GlobalConfiguration{
				SessionsFolder:        environment.GetExecutableFolder() + "/.sessions",
				MaxConcurrentSessions: 999,
			},
			ApplicationConfigurations: applicationConfigurations,
		}

		applications := []*models.Application{}
		for _, conf := range configuration.ApplicationConfigurations {
			application, err := applicationBuilder.Build(conf, "")
			if err != nil {
				panic(err)
			}
			applications = append(applications, application)
		}

		return configuration, applications
	}
}

func (d *DI) GetStartup() *pkg.Startup                    { return d.app.Startup }
func (d *DI) GetApplications() []*models.Application      { return d.app.Applications }
func (d *DI) GetMediator() *background.Mediator           { return d.app.Mediator }
func (d *DI) GetRequestService() *services.RequestService { return d.app.RequestService }
func (d *DI) GetEnvironment() utils.Environment           { return d.app.Environment }
func (d *DI) GetSessionStorage() *storage.Session         { return d.app.SessionStorage }
