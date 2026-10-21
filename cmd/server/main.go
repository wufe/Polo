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
	startup := pkg.NewApp(pkg.AppOptions{}).Startup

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
		StartDevServer:    true,
		WatchAtStart:      true,
	})
	<-stopped
}
