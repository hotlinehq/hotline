// Command hotline-control-plane runs Hotline's control plane, which gives
// Hotline proxies their configs. It reads its command line, then serves the
// admin API until SIGTERM or SIGINT, makes the tables in its database, makes
// its first user, or lets a user set a new password.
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
	"slices"
	"syscall"
	"time"

	"hotline-control-plane/internal/accounts"
	"hotline-control-plane/internal/adminapi"
	"hotline-control-plane/internal/postgres"
	"hotline-control-plane/internal/proxies"
)

// Exit codes.
const (
	exitOK    = 0
	exitFail  = 1
	exitUsage = 2
)

const usage = `usage: hotline-control-plane <command> [flags]

  run                  serves the admin API
  migrate              makes the tables in the database, or brings them up to date
  create-server-admin  makes the first user, who creates organizations
  password-link        prints a token with which a user sets a new password

Run "hotline-control-plane <command> --help" for the flags of a command.
`

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGTERM, syscall.SIGINT)
	// Once a stop is under way signals work as usual again, so a second one
	// ends the program at once.
	context.AfterFunc(ctx, stop)
	code := run(ctx, os.Args[1:], os.Stdout, os.Stderr)
	os.Exit(code)
}

func run(ctx context.Context, args []string, stdout, stderr io.Writer) int {
	if len(args) == 0 || !slices.Contains([]string{"run", "migrate", "create-server-admin", "password-link"}, args[0]) {
		_, _ = fmt.Fprint(stderr, usage)
		return exitUsage
	}
	flags := flag.NewFlagSet("hotline-control-plane "+args[0], flag.ContinueOnError)
	flags.SetOutput(stderr)
	databaseURL := secretFlags(flags, "database-url", "the URL of the PostgreSQL database, such as postgres://hotline@db.example:5432/hotline")
	secrets := []*secret{databaseURL}
	var command func(store *postgres.Store, logger *slog.Logger) error
	switch args[0] {
	case "migrate":
		command = func(store *postgres.Store, logger *slog.Logger) error { return migrate(ctx, store, logger) }
	case "create-server-admin":
		email := flags.String("email", "", "the server admin's email address, to log in with")
		password := secretFlags(flags, "password", "their password, of 15 to 200 characters")
		secrets = append(secrets, password)
		command = func(store *postgres.Store, logger *slog.Logger) error {
			return createServerAdmin(ctx, *email, password, store, logger)
		}
	case "password-link":
		email := flags.String("email", "", "the email address of the user")
		command = func(store *postgres.Store, logger *slog.Logger) error {
			return makePasswordLink(ctx, *email, store, stdout, logger)
		}
	case "run":
		address := flags.String("address", "127.0.0.1:8090", "where the admin API listens")
		shutdownTimeout := flags.Duration("shutdown-timeout", 25*time.Second, "how long a stop waits for the calls that are under way")
		command = func(store *postgres.Store, logger *slog.Logger) error {
			return serve(ctx, *address, *shutdownTimeout, store, logger)
		}
	}
	if err := flags.Parse(args[1:]); errors.Is(err, flag.ErrHelp) {
		return exitOK
	} else if err != nil {
		return exitUsage
	}
	if flags.NArg() > 0 {
		// It is not repeated, as it may be a secret.
		_, _ = fmt.Fprintln(stderr, "a word too many after the flags")
		flags.Usage()
		return exitUsage
	}
	for _, secret := range secrets {
		if err := secret.check(); err != nil {
			_, _ = fmt.Fprintln(stderr, err)
			flags.Usage()
			return exitUsage
		}
	}
	logger, flush, err := newLogger(ctx, stderr)
	if err != nil {
		_, _ = fmt.Fprintln(stderr, "the log cannot be sent to a collector:", err)
		return exitFail
	}
	defer flush()
	store, err := openDatabase(databaseURL)
	if err == nil {
		err = command(store, logger)
	}
	if err != nil {
		logger.Error("hotline control plane failed", "error", err.Error())
		return exitFail
	}
	// Close waits for the calls that use the store, so it has no place where a
	// stop ran out of time.
	store.Close()
	return exitOK
}

// migrate brings the database's schema up to date.
func migrate(ctx context.Context, store *postgres.Store, logger *slog.Logger) error {
	applied, err := store.Migrate(ctx)
	if err != nil {
		return err
	}
	logger.Info("the database's schema is up to date", "applied", applied)
	return nil
}

// createServerAdmin makes the one user who creates organizations. No
// operation of the admin API does it (Peter, 2026-12-22): whoever may run this
// command already has the database.
func createServerAdmin(ctx context.Context, email string, password *secret, store *postgres.Store, logger *slog.Logger) error {
	text, err := password.read()
	if err != nil {
		return err
	}
	admin, err := accounts.New(accounts.Store(store), time.Now).CreateServerAdmin(ctx, email, text)
	if err != nil {
		return err
	}
	logger.Info("server admin made", "user.id", admin.ID.String())
	return nil
}

// makePasswordLink prints the token of a password link for any user. An
// organization's admin can make one only for a user who is in no other
// organization, so everybody else needs whoever runs the control plane.
func makePasswordLink(ctx context.Context, email string, store *postgres.Store, stdout io.Writer, logger *slog.Logger) error {
	user, token, err := accounts.New(accounts.Store(store), time.Now).NewPasswordLinkOfAnyone(ctx, email)
	if err != nil {
		return err
	}
	logger.Info("password link made", "member.id", user.ID.String())
	_, err = fmt.Fprintln(stdout, token)
	return err
}

// serve serves the admin API until ctx ends, then lets the calls under way
// finish, for at most the shutdown timeout. A database that cannot be used
// yet does not stop it: it is alive and not ready until the database can.
func serve(ctx context.Context, address string, shutdownTimeout time.Duration, store *postgres.Store, logger *slog.Logger) error {
	listener, err := new(net.ListenConfig).Listen(ctx, "tcp", address)
	if err != nil {
		return err
	}
	server := &http.Server{
		Handler: adminapi.Handler(store.Ready, accounts.New(accounts.Store(store), time.Now), proxies.New(proxies.Store(store), time.Now), logger),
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
	if err != nil {
		return err
	}
	logger.Info("hotline control plane stopped")
	return nil
}
