package main

import (
	"context"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/wufe/polo/pkg"
	"github.com/wufe/polo/pkg/commands"
)

// shutdownTimeout bounds the wait for the requests in progress on shutdown
const shutdownTimeout = 10 * time.Second

func main() {
	// polo users …, polo hash-password: the commands; any other arguments start the server, as
	// they always did
	if code, ok := commands.Run(os.Args[1:], commands.IO{In: os.Stdin, Out: os.Stdout, Err: os.Stderr}); ok {
		os.Exit(code)
	}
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
