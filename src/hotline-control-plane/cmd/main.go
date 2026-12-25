// Command hotline-control-plane runs Hotline's control plane, which gives
// Hotline proxies their configs. It reads its command line, then serves the
// browser app, the admin API and the proxies until SIGTERM or SIGINT, makes the
// tables in its database, makes its first user, lets a user set a new password
// or an admin get past a broken login service, or changes the key of the
// secrets it keeps.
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
	"net/url"
	"os"
	"os/signal"
	"slices"
	"strings"
	"syscall"
	"time"

	"go.opentelemetry.io/otel/sdk/resource"

	"hotline-control-plane/internal/accounts"
	"hotline-control-plane/internal/adminapi"
	"hotline-control-plane/internal/apikeys"
	"hotline-control-plane/internal/browserapp"
	"hotline-control-plane/internal/googlelogin"
	"hotline-control-plane/internal/integrations"
	"hotline-control-plane/internal/loginservice"
	"hotline-control-plane/internal/observabilitysource"
	"hotline-control-plane/internal/opampserver"
	"hotline-control-plane/internal/postgres"
	"hotline-control-plane/internal/proxies"
	"hotline-control-plane/internal/proxyconfigs"
	"hotline-control-plane/internal/secrets"
	"hotline-control-plane/internal/speccheck"
	"hotline-control-plane/internal/specdiff"
	"hotline-control-plane/internal/specfetch"
	"hotline-control-plane/internal/specs"
)

// Exit codes.
const (
	exitOK    = 0
	exitFail  = 1
	exitUsage = 2
)

const usage = `usage: hotline-control-plane <command> [flags]

  run                  serves the browser app, the admin API and the proxies that connect
  migrate              makes the tables in the database, or brings them up to date
  create-server-admin  makes the first user, who creates organizations
  password-link        prints a token with which a user sets a new password
  recovery-codes       prints new codes to get into an organization whose login service is broken
  change-secrets-key   encrypts the secrets of all organizations with a new key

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
	// The name is from our list and not from the command line. Otherwise gosec
	// takes every flag, and each file that one names, for something a stranger
	// chose.
	name := ""
	for _, known := range []string{"run", "migrate", "create-server-admin", "password-link", "recovery-codes", "change-secrets-key"} {
		if len(args) > 0 && args[0] == known {
			name = known
		}
	}
	if name == "" {
		_, _ = fmt.Fprint(stderr, usage)
		return exitUsage
	}
	flags := flag.NewFlagSet("hotline-control-plane "+name, flag.ContinueOnError)
	flags.SetOutput(stderr)
	databaseURL := secretFlags(flags, "database-url", "the URL of the PostgreSQL database, such as postgres://hotline@db.example:5432/hotline")
	given := []*secret{databaseURL}
	about := thisRun()
	check := func() error { return nil }
	var command func(store *postgres.Store, logger *slog.Logger) error
	switch name {
	case "migrate":
		command = func(store *postgres.Store, logger *slog.Logger) error { return migrate(ctx, store, logger) }
	case "create-server-admin":
		email := flags.String("email", "", "the server admin's email address, to log in with")
		password := secretFlags(flags, "password", "their password, of 15 to 200 characters")
		given = append(given, password)
		command = func(store *postgres.Store, logger *slog.Logger) error {
			return createServerAdmin(ctx, *email, password, store, logger)
		}
	case "password-link":
		email := flags.String("email", "", "the email address of the user")
		command = func(store *postgres.Store, logger *slog.Logger) error {
			return makePasswordLink(ctx, *email, store, stdout, logger)
		}
	case "recovery-codes":
		loginName := flags.String("login-name", "", "the short name of the organization, from the address where its users log in: /login/NAME")
		command = func(store *postgres.Store, logger *slog.Logger) error {
			return makeRecoveryCodes(ctx, *loginName, store, stdout, logger)
		}
	case "change-secrets-key":
		key, old := secretsKeyFlags(flags)
		given = append(given, key, old)
		command = func(store *postgres.Store, logger *slog.Logger) error {
			return changeSecretsKey(ctx, key, old, store, logger)
		}
	case "run":
		address := flags.String("address", "127.0.0.1:8090", "where the browser app and the admin API listen")
		opampAddress := flags.String("opamp-address", "127.0.0.1:4320", "where proxies connect, at the path /v1/opamp")
		opampURL := flags.String("opamp-url", "", "the public address proxies reach --opamp-address at, such as wss://hotline.acme.example/v1/opamp; the browser app shows it")
		key, old := secretsKeyFlags(flags)
		key.optional, old.optional = true, true
		given = append(given, key, old)
		check = func() error {
			if old.given() && !key.given() {
				return errOldKeyAlone
			}
			return checkOpampURL(*opampURL)
		}
		googleFile := flags.String("google-client-file", "", "the JSON file that Google gives for a client of the type web application; with it, users can log in with Google")
		shutdownTimeout := flags.Duration("shutdown-timeout", 25*time.Second, "how long a stop waits for the calls that are under way")
		command = func(store *postgres.Store, logger *slog.Logger) error {
			var keys []secrets.Key
			for _, given := range []*secret{key, old} {
				if !given.given() {
					continue
				}
				read, err := given.readSecretsKey()
				if err != nil {
					return err
				}
				keys = append(keys, read)
			}
			var google adminapi.Google
			if *googleFile != "" {
				file, err := (&secret{name: "google-client", file: *googleFile}).read()
				if err != nil {
					return err
				}
				if google, err = googlelogin.New([]byte(file), googlelogin.Real(), time.Now); err != nil {
					return err
				}
			}
			return serve(ctx, about, *address, *opampAddress, *opampURL, google, keys, *shutdownTimeout, store, logger)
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
	for _, secret := range given {
		if err := secret.check(); err != nil {
			_, _ = fmt.Fprintln(stderr, err)
			flags.Usage()
			return exitUsage
		}
	}
	if err := check(); err != nil {
		_, _ = fmt.Fprintln(stderr, err)
		flags.Usage()
		return exitUsage
	}
	logger, flush, err := newLogger(ctx, about, stderr)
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

// makeRecoveryCodes prints codes for an organization whose admins have none left
// and cannot use its login service. One still needs the email of an admin.
func makeRecoveryCodes(ctx context.Context, loginName string, store *postgres.Store, stdout io.Writer, logger *slog.Logger) error {
	organization, codes, err := accounts.New(accounts.Store(store), time.Now).NewRecoveryCodesOfAnyone(ctx, loginName)
	if err != nil {
		return err
	}
	logger.Info("recovery codes made", "organization.id", organization.String())
	_, err = fmt.Fprintln(stdout, strings.Join(codes, "\n"))
	return err
}

// changeSecretsKey encrypts every secret with the new key.
func changeSecretsKey(ctx context.Context, key, old *secret, store *postgres.Store, logger *slog.Logger) error {
	newKey, err := key.readSecretsKey()
	if err != nil {
		return err
	}
	oldKey, err := old.readSecretsKey()
	if err != nil {
		return err
	}
	if newKey == oldKey {
		return errSameKeys
	}
	changed, err := secrets.New(secrets.Store(store), time.Now, newKey, oldKey).ChangeKey(ctx)
	if err != nil {
		return fmt.Errorf("%d secrets were encrypted with the new key, but not all: %w", changed, err)
	}
	logger.Info("secrets encrypted with the new key", "changed", changed)
	return nil
}

var (
	errOldKeyAlone = errors.New("--old-secrets-key-env and --old-secrets-key-file need the new key too, with --secrets-key-env or --secrets-key-file")
	errSameKeys    = errors.New("the new and the old key for secrets are the same")
)

var errOpampURL = errors.New("--opamp-url has to be a full address with ws, wss, http or https, such as wss://hotline.acme.example/v1/opamp")

// checkOpampURL finds what no proxy could connect to. The error does not
// repeat it, as it may be a database's URL with its password.
func checkOpampURL(text string) error {
	if text == "" {
		return nil
	}
	address, err := url.Parse(text)
	if err != nil || address.Hostname() == "" || address.User != nil || address.Fragment != "" || !slices.Contains([]string{"ws", "wss", "http", "https"}, address.Scheme) {
		return errOpampURL
	}
	return nil
}

// proxiesFollowEvery is how often we look for proxy tokens that were deleted, and
// for proxies whose config changed. The connections of a deleted token have to be
// closed within 10 seconds (rule 14).
const proxiesFollowEvery = 5 * time.Second

// specWorkEvery is how often we look for imports and checks of specs that were asked of
// another copy of the control plane, which may have stopped.
const specWorkEvery = 5 * time.Second

// serve serves the admin API, the browser app and the proxies until ctx ends,
// then lets the calls under way finish, for at most the shutdown timeout. A
// database that cannot be used yet does not stop it: it is alive and not ready
// until the database can.
func serve(ctx context.Context, about *resource.Resource, address, opampAddress, opampURL string, google adminapi.Google, keys []secrets.Key, shutdownTimeout time.Duration, store *postgres.Store, logger *slog.Logger) error {
	kept := secrets.New(secrets.Store(store), time.Now, keys...)
	sources := observabilitysource.New(observabilitysource.Secrets(kept), specfetch.PublicOnly(), time.Now, logger)
	configs := proxyconfigs.New(proxyconfigs.Store(store), time.Now, sources.PushAddress)
	fleet := proxies.New(proxies.Store(store), proxies.Configs(configs), time.Now)
	stopMetrics, err := sendMetrics(ctx, about, fleet)
	if err != nil {
		return err
	}
	defer stopMetrics()
	listener, err := new(net.ListenConfig).Listen(ctx, "tcp", address)
	if err != nil {
		return err
	}
	opampListener, err := new(net.ListenConfig).Listen(ctx, "tcp", opampAddress)
	if err != nil {
		return errors.Join(err, listener.Close())
	}
	apiSpecs := specs.New(specs.Store(store), time.Now, speccheck.Check, speccheck.Join, specdiff.Compare, specfetch.New(specfetch.PublicOnly()).Fetch)
	users := accounts.New(accounts.Store(store), time.Now)
	services := loginservice.New(users, loginservice.Secrets(kept), specfetch.PublicOnly(), time.Now, logger)
	api := adminapi.Handler(store.Ready, users, google, services, fleet, apiSpecs, integrations.New(integrations.Store(store), time.Now), configs, apikeys.New(apikeys.Store(store), time.Now), sources, opampURL, logger)
	admin := newServer(browserapp.Handler(browserapp.Files(), api, adminapi.SessionCookie), logger)
	proxyConnections := opampserver.New(fleet, logger)
	opamp := newServer(proxyConnections.Handler, logger)
	opamp.ConnContext = proxyConnections.ConnContext

	// When one of the two ends by itself, the other has to end too.
	ctx, end := context.WithCancel(ctx)
	defer end()
	// uncaught: it only compares what the store has with what each proxy was told,
	// and reads nothing a proxy sent.
	go proxyConnections.FollowEvery(ctx, proxiesFollowEvery)
	specWorkEnded := make(chan struct{})
	// uncaught: the work on each spec catches its own panic.
	go func() {
		defer close(specWorkEnded)
		apiSpecs.Run(ctx, specWorkEvery, logger)
	}()
	endSpecWork := func(within context.Context) error {
		select {
		case <-specWorkEnded:
		case <-within.Done():
			// The version fails after 2 minutes, and says to ask again.
		}
		return nil
	}
	stopped := make(chan error, 1)
	context.AfterFunc(ctx, func() {
		// First of all, so that no count sees proxies that were just cut off.
		stopMetrics()
		logger.Info("hotline control plane stopping", "timeout", shutdownTimeout.String())
		within, cancel := context.WithTimeout(context.WithoutCancel(ctx), shutdownTimeout)
		defer cancel()
		failures := make(chan error)
		for _, stop := range []func(context.Context) error{admin.Shutdown, opamp.Shutdown, proxyConnections.Stop, endSpecWork} {
			// uncaught: it only waits for one server to stop.
			go func() { failures <- stop(within) }()
		}
		stopped <- errors.Join(<-failures, <-failures, <-failures, <-failures)
	})
	logger.Info("hotline control plane started", "address", listener.Addr().String(), "opamp_address", opampListener.Addr().String())
	ended := make(chan error)
	for server, listener := range map[*http.Server]net.Listener{admin: listener, opamp: opampListener} {
		// uncaught: a server's loop, which catches a panic in a call.
		go func() {
			err := server.Serve(listener)
			if errors.Is(err, http.ErrServerClosed) {
				err = nil
			}
			end()
			ended <- err
		}()
	}
	if err := errors.Join(<-ended, <-ended, <-stopped); err != nil {
		return err
	}
	logger.Info("hotline control plane stopped")
	return nil
}

// newServer gives a server on which a caller that is slow on purpose holds a
// connection for a while at most.
func newServer(handler http.Handler, logger *slog.Logger) *http.Server {
	return &http.Server{
		Handler:           handler,
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       30 * time.Second,
		WriteTimeout:      30 * time.Second,
		IdleTimeout:       2 * time.Minute,
		MaxHeaderBytes:    64 << 10,
		ErrorLog:          slog.NewLogLogger(logger.Handler(), slog.LevelWarn),
	}
}
