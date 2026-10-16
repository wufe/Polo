package main

import (
	"context"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/wufe/polo/pkg"
)

// shutdownTimeout bounds the wait for the requests in progress on shutdown
const shutdownTimeout = 10 * time.Second

func main() {

	container := pkg.NewDIContainer()

	// Environment

	container.AddEnvironment()

	// Logs

	container.AddLog()

	// Factories

	container.AddMutexBuilder()
	container.AddSessionBuilder()
	container.AddApplicationBuilder()

	// Git

	container.AddGitClient()
	container.AddRepositoryFetcher()

	// Configuration

	container.AddConfiguration()

	// Instance

	container.AddInstance()

	// Storage

	container.AddDatabase()
	container.AddApplicationStorage()
	container.AddSessionStorage()

	// Command

	container.AddCommandRunner()

	// Mediator

	container.AddSessionBuildQueue()
	container.AddSessionDestroyQueue()
	container.AddSessionFilesystemQueue()
	container.AddSessionCleanupQueue()
	container.AddSessionStartQueue()
	container.AddSessionHealthCheckQueue()
	container.AddApplicationInitQueue()
	container.AddApplicationFetchQueue()
	container.AddMediator()

	// Workers command execution

	container.AddSessionCommandExecution()

	// Workers

	container.AddSessionBuildWorker()
	container.AddSessionStartWorker()
	container.AddSessionCleanWorker()
	container.AddSessionFilesystemWorker()
	container.AddSessionDestroyWorker()
	container.AddSessionHealthcheckWorker()
	container.AddApplicationInitWorker()
	container.AddApplicationFetchWorker()

	// Services

	container.AddStaticService()
	container.AddQueryService()
	container.AddIntegrationsStatusRetriever()
	container.AddRequestService()
	container.AddAliasingService()

	// HTTP

	container.AddPortRetriever()
	container.AddHTTPProxy()
	container.AddHTTPRouter()
	container.AddHTTPRestHandler()
	container.AddIntegrationsHTTPHandler()

	// Startup

	container.AddStartup()

	// Third party

	container.AddThirdPartyInterfaces()

	startup := container.GetStartup()

	signals, stopSignals := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stopSignals()
	stopped := make(chan struct{})
	go func() {
		<-signals.Done()
		// A second signal terminates right away
		stopSignals()
		ctx, cancel := context.WithTimeout(context.Background(), shutdownTimeout)
		defer cancel()
		startup.Shutdown(ctx)
		close(stopped)
	}()

	// Returns once the server has been shut down
	startup.Start(&pkg.StartupOptions{
		WatchApplications: true,
		LoadSessionHelper: true,
		StartServer:       true,
	})
	<-stopped
}
