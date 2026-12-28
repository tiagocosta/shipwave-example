package main

import (
	"context"
	"errors"
	"fmt"
	"github.com/tiagocosta/shipwave-example/internal/framework/commands"
	"github.com/tiagocosta/shipwave-example/internal/framework/config"
	"github.com/tiagocosta/shipwave-example/internal/framework/engine"
	"log/slog"
	"os"
	"os/signal"
	"syscall"
)

// version is the version of the build: the Dockerfile sets it with
// -ldflags "-X main.version=..." (make docker-build VERSION=v1.2.0); dev
// otherwise.
var version = "dev"

func main() {
	// With arguments, runs a command of the app instead of the servers, such
	// as: go run ./cmd roles grant john@example.com admin (see the commands
	// package)
	if len(os.Args) > 1 {
		os.Exit(runCommand(os.Args[1:]))
	}
	// Reads .env, when there is one, and the environment, opens the
	// connections and wires the app
	app, err := engine.NewApp(version)
	if err != nil {
		slog.Error("initializing the app failed", slog.Any("error", err))
		os.Exit(1)
	}
	// The logs of the whole app, the use cases' included (slog.InfoContext...),
	// go to the logger of LOG_LEVEL and LOG_FORMAT
	slog.SetDefault(app.Logger)

	// Root context that automatically cancels upon receiving SIGINT or SIGTERM
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	// Starts the expired token cleanup worker in the background
	go app.TokenCleanup.Start(ctx)

	// Publishes the events of the outbox to RabbitMQ in the background, when
	// RABBITMQ_URL is set
	if app.Relay != nil {
		go app.Relay.Start(ctx)
	}

	// Starts the HTTP server, and the gRPC server when GRPC_SERVER_PORT is set,
	// in goroutines. The gRPC services are registered by the engine
	// (registerGrpcServices)
	serverErr := make(chan error, 3)
	go func() {
		serverErr <- app.HTTP.Serve()
	}()
	if app.GRPC != nil {
		go func() {
			serverErr <- app.GRPC.Serve()
		}()
	}

	// Starts the consumers when RABBITMQ_URL is set. Their handlers are
	// registered by the engine (registerConsumers)
	if app.Consumers != nil {
		go func() {
			serverErr <- app.Consumers.Serve()
		}()
	}

	// Waits for a shutdown signal (Ctrl+C / SIGTERM) or for a server to fail
	var runErr error
	select {
	case <-ctx.Done():
		app.Logger.Info("shutting down")
		// Out of the load balancer first, still serving, for
		// APP_SHUTDOWN_DELAY
		app.Drain()
	case runErr = <-serverErr:
		app.Logger.Error("a server stopped unexpectedly", slog.Any("error", runErr))
	}

	// Stops the background workers before the connections they use close
	stop()

	// Gives the in-flight requests (HTTP and gRPC) and messages up to APP_SHUTDOWN_TIMEOUT
	// to finish, then closes the database and Redis connections
	app.Shutdown(context.Background())

	if runErr != nil {
		os.Exit(1)
	}
}

// runCommand runs the command of args on the database of .env, and returns
// the exit code: 0 when it succeeded, 2 for wrong arguments, 1 for any other
// failure.
func runCommand(args []string) int {
	cfg, err := config.Load(".env")
	if err != nil {
		fmt.Fprintf(os.Stderr, "error: %v\n", err)
		return 1
	}

	cmds, closeDB, err := engine.NewCommands(cfg)
	if err != nil {
		fmt.Fprintf(os.Stderr, "error: %v\n", err)
		return 1
	}
	defer closeDB()

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	if err := cmds.Run(ctx, args, os.Stdout); err != nil {
		fmt.Fprintf(os.Stderr, "error: %v\n", err)
		if errors.Is(err, commands.ErrUsage) {
			fmt.Fprintln(os.Stderr, commands.Usage())
			return 2
		}
		return 1
	}
	return 0
}
