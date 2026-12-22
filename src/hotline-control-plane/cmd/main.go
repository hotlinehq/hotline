// Command hotline-control-plane runs Hotline's control plane, which gives
// Hotline proxies their configs. It reads its command line, serves the admin
// API, and stops on SIGTERM or SIGINT.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"hotline-control-plane/internal/adminapi"
)

// Exit codes.
const (
	exitOK    = 0
	exitFail  = 1
	exitUsage = 2
)

const usage = `usage: hotline-control-plane run [flags]

Run "hotline-control-plane run --help" for the flags.
`

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGTERM, syscall.SIGINT)
	// Once a stop is under way signals work as usual again, so a second one
	// ends the program at once.
	context.AfterFunc(ctx, stop)
	code := run(ctx, os.Args[1:], os.Stderr)
	os.Exit(code)
}

func run(ctx context.Context, args []string, stderr io.Writer) int {
	if len(args) == 0 || args[0] != "run" {
		_, _ = fmt.Fprint(stderr, usage)
		return exitUsage
	}
	flags := flag.NewFlagSet("hotline-control-plane run", flag.ContinueOnError)
	flags.SetOutput(stderr)
	address := flags.String("address", "127.0.0.1:8090", "where the admin API listens")
	shutdownTimeout := flags.Duration("shutdown-timeout", 25*time.Second, "how long a stop waits for the calls that are under way")
	if err := flags.Parse(args[1:]); errors.Is(err, flag.ErrHelp) {
		return exitOK
	} else if err != nil {
		return exitUsage
	}
	if flags.NArg() > 0 {
		_, _ = fmt.Fprintf(stderr, "unexpected argument %q\n", flags.Arg(0))
		flags.Usage()
		return exitUsage
	}
	logger := slog.New(slog.NewJSONHandler(stderr, nil))
	if err := serve(ctx, *address, *shutdownTimeout, logger); err != nil {
		logger.Error("hotline control plane failed", "error", err.Error())
		return exitFail
	}
	logger.Info("hotline control plane stopped")
	return exitOK
}

// serve serves the admin API until ctx ends, then lets the calls under way
// finish, for at most the shutdown timeout.
func serve(ctx context.Context, address string, shutdownTimeout time.Duration, logger *slog.Logger) error {
	listener, err := new(net.ListenConfig).Listen(ctx, "tcp", address)
	if err != nil {
		return err
	}
	server := &http.Server{
		Handler: adminapi.Handler(logger),
		// A caller that is slow on purpose holds a connection this long at
		// most.
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       30 * time.Second,
		WriteTimeout:      30 * time.Second,
		IdleTimeout:       2 * time.Minute,
		MaxHeaderBytes:    64 << 10,
		ErrorLog:          slog.NewLogLogger(logger.Handler(), slog.LevelWarn),
	}
	stopped := make(chan error, 1)
	context.AfterFunc(ctx, func() {
		logger.Info("hotline control plane stopping", "timeout", shutdownTimeout.String())
		within, cancel := context.WithTimeout(context.WithoutCancel(ctx), shutdownTimeout)
		defer cancel()
		stopped <- server.Shutdown(within)
	})
	logger.Info("hotline control plane started", "address", listener.Addr().String())
	err = server.Serve(listener)
	if errors.Is(err, http.ErrServerClosed) {
		err = <-stopped
	}
	return err
}
