// Command hotline-proxy runs the Hotline proxy. It reads its command line,
// connects the proxy to the real network, clock and log, starts it, and
// stops it on SIGTERM or SIGINT. All the proxy's logic lives in package
// proxy.
package main

import (
	"context"
	"crypto/x509"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"net"
	"os"
	"os/signal"
	"runtime/debug"
	"strings"
	"syscall"
	"time"
	"uuid"

	proxy "hotline-proxy/internal/proxy"
	"hotline-proxy/internal/verify"
	"hotline-spec/overlay"
)

// Exit codes.
const (
	exitOK    = 0
	exitFail  = 1
	exitUsage = 2
)

const usage = `usage: hotline-proxy <command> [flags]

commands:
  run       start the proxy
  validate  check a config and the specs it points to, then exit
  overlay   write an overlay that turns one spec into another
  verify    check the records in a file exporter's folder: hotline-proxy verify <folder>
  version   print the version

Every command takes --format console (the default: plain lines for a
person) or --format json (one JSON object per line).

Run "hotline-proxy <command> --help" for the flags of a command.
`

var (
	errOutOfTime = errors.New("stop ran out of time")
	errCutShort  = errors.New("stop cut short by a second signal")
	errTrustFile = errors.New("trust file")
	errFormat    = errors.New("must be console or json")
)

// format is how the program writes its own lines, and the console
// exporter its calls: console, plain lines for a person, or json, one JSON
// object per line, for log collectors (Peter, 2026-11-12).
type format string

func (f *format) String() string { return string(*f) }

func (f *format) Set(s string) error {
	if s != "console" && s != "json" {
		return errFormat
	}
	*f = format(s)
	return nil
}

// formatFlag adds --format to a command's flags.
func formatFlag(flags *flag.FlagSet) *format {
	f := format("console")
	flags.Var(&f, "format", "console, plain lines for a person, or json, one JSON object per line")
	return &f
}

// parse reads a command's flags. It gives false, and the exit code, when
// the program should stop: after --help, or for a wrong command line,
// which is then written with the usage.
func parse(flags *flag.FlagSet, args []string, stderr io.Writer) (int, bool) {
	if err := flags.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return exitOK, false
		}
		return exitUsage, false
	}
	if flags.NArg() > 0 {
		_, _ = fmt.Fprintf(stderr, "unexpected argument %q\n", flags.Arg(0))
		flags.Usage()
		return exitUsage, false
	}
	return exitOK, true
}

// newLogger writes the program's own lines to stderr: plain lines,
// coloured when stderr is a terminal and NO_COLOR is not set, or JSON.
func newLogger(f format, stderr io.Writer, level slog.Leveler) *slog.Logger {
	handler := slog.Handler(slog.NewJSONHandler(stderr, &slog.HandlerOptions{Level: level}))
	if f == "console" {
		handler = proxy.ConsoleLogger(stderr, terminal(asFile(stderr)), os.LookupEnv, handler)
	}
	return slog.New(handler)
}

// checkEvery is how often the proxy looks at its files for a change.
const checkEvery = 5 * time.Second

func main() {
	signals := make(chan os.Signal, 2)
	signal.Notify(signals, syscall.SIGTERM, syscall.SIGINT)
	reloads := make(chan os.Signal, 1)
	signal.Notify(reloads, syscall.SIGHUP)
	os.Exit(run(os.Args[1:], os.Stdout, os.Stderr, signals, reloads))
}

func run(args []string, stdout, stderr io.Writer, signals, reloads <-chan os.Signal) int {
	if len(args) == 0 {
		_, _ = fmt.Fprint(stderr, usage)
		return exitUsage
	}
	command := args[0]
	switch command {
	case "version":
		return printVersion(args[1:], stdout, stderr)
	case "overlay":
		return makeOverlay(args[1:], stdout, stderr)
	case "verify":
		return runVerify(args[1:], stdout, stderr)
	case "run", "validate":
	default:
		_, _ = fmt.Fprintf(stderr, "unknown command %q\n\n%s", command, usage)
		return exitUsage
	}

	flags := flag.NewFlagSet("hotline-proxy "+command, flag.ContinueOnError)
	flags.SetOutput(stderr)
	configPath := flags.String("config", "", "the hotline-proxy.yaml file; required unless --opamp-server gives the config")
	trustFile := flags.String("trust-file", "", "a PEM file of extra trusted certificate authorities for vendor certificates, on top of the system's own")
	level := slog.LevelInfo
	flags.TextVar(&level, "log-level", slog.LevelInfo, "the lowest level logged: debug, info, warn or error")
	shutdownTimeout := flags.Duration("shutdown-timeout", 25*time.Second, "how long a stop may take (run only)")
	adminAddress := flags.String("admin-address", "tcp://:8081", "answer the health checks /livez and /readyz here, over plain HTTP, as tcp://host:port or unix://path; empty for none (run only)")
	profileAddress := flags.String("profile-address", "", "serve Go's profile pages at this address, such as 127.0.0.1:6060; they have no password, so keep it private (run only)")
	drainDelay := flags.Duration("drain-delay", 5*time.Second, "how long new calls are still taken after the stop signal, while Kubernetes stops sending them; part of the shutdown timeout (run only)")
	f := formatFlag(flags)
	server := controlPlaneFlags(flags)
	if code, ok := parse(flags, args[1:], stderr); !ok {
		return code
	}
	if wrong := sourceProblem(command, *configPath, server); wrong != "" {
		_, _ = fmt.Fprintln(stderr, wrong)
		flags.Usage()
		return exitUsage
	}

	logger := newLogger(*f, stderr, level)
	roots, err := trustPool(*trustFile)
	if err != nil {
		logger.Error("trust file refused", "error", err.Error())
		return exitFail
	}
	stores := proxy.NewSecretStores(roots, proxy.SystemClock{}, logger)
	if command == "validate" {
		warnings, err := proxy.Validate(*configPath, proxy.SystemClock{}, os.LookupEnv, stores)
		if err != nil {
			logProblems(logger, "config refused", err)
			return exitFail
		}
		for _, w := range warnings {
			logger.Warn("config warning", "reason", w)
		}
		logger.Info("config is valid", "config", *configPath)
		return exitOK
	}
	// The health checks answer from now on, for the program's whole life,
	// so Kubernetes finds it alive, but not ready until a proxy runs.
	health, err := proxy.ServeHealth(context.Background(), *adminAddress, os.LookupEnv, logger)
	if errors.Is(err, proxy.ErrWrongAddress) {
		_, _ = fmt.Fprintln(stderr, err)
		flags.Usage()
		return exitUsage
	}
	if err != nil {
		logger.Error("hotline proxy did not start", "problem", err.Error())
		return exitFail
	}
	defer health.Close()
	if err := serveProfilePages(*profileAddress, logger); err != nil {
		logger.Error(err.Error())
		return exitFail
	}
	o := proxy.Options{
		ConfigPath:    *configPath,
		Resolver:      net.DefaultResolver,
		Dialer:        &net.Dialer{},
		RootCAs:       roots,
		Clock:         proxy.SystemClock{},
		Logger:        logger,
		ExportTimeout: 10 * time.Second,
		Version:       version(),
		InstanceID:    uuid.NewV7().String(),
		LookupEnv:     os.LookupEnv,
		SecretStores:  stores,

		OriginalDestination: originalDestination,
		Console:             proxy.Console{Out: stdout, Terminal: terminal(asFile(stdout)), JSON: *f == "json"},
	}
	stop := stopping{timeout: *shutdownTimeout, drainDelay: *drainDelay}
	if server.server != "" {
		return serveFromServer(logger, server, o, stop, health, signals, reloads)
	}
	return serve(logger, o, stop, health, signals, reloads)
}

// sourceProblem says what is wrong with where the config comes from: a
// file with --config, or the OpAMP server with --opamp-server, never both
// (Peter, 2026-12-20, Q9); empty when nothing is.
func sourceProblem(command, configPath string, server *controlPlane) string {
	usesServer := server.server != "" || server.tokenEnv != "" || server.tokenFile != "" || server.trustFile != "" || len(server.tags) > 0
	switch {
	case configPath != "" && usesServer:
		return "give --config or the --opamp- flags, not both"
	case command == "validate" && usesServer:
		return "validate checks a config file: give --config"
	case usesServer && server.server == "":
		return "the --opamp- flags need --opamp-server"
	case configPath == "" && !usesServer:
		return "--config or --opamp-server is required"
	case server.check() != nil:
		return server.check().Error()
	}
	return ""
}

// makeOverlay writes to stdout an overlay that turns the --from spec into
// the --to spec.
func makeOverlay(args []string, stdout, stderr io.Writer) int {
	flags := flag.NewFlagSet("hotline-proxy overlay", flag.ContinueOnError)
	flags.SetOutput(stderr)
	from := flags.String("from", "", "the spec as it is (required)")
	to := flags.String("to", "", "the spec as it should be (required)")
	title := flags.String("title", "Hotline overlay", "the overlay's title")
	f := formatFlag(flags)
	if code, ok := parse(flags, args, stderr); !ok {
		return code
	}
	if *from == "" || *to == "" {
		_, _ = fmt.Fprintln(stderr, "--from and --to are required")
		flags.Usage()
		return exitUsage
	}
	logger := newLogger(*f, stderr, slog.LevelInfo)
	files := [2]overlay.File{{Name: *from}, {Name: *to}}
	for i := range files {
		var err error
		files[i].Data, err = os.ReadFile(files[i].Name)
		if err != nil {
			logger.Error("overlay not made", "problem", fmt.Sprintf("%s cannot be read: %v", files[i].Name, err))
			return exitFail
		}
	}
	out, err := overlay.Make(*title, files[0], files[1])
	if err != nil {
		logger.Error("overlay not made", "problem", err.Error())
		return exitFail
	}
	_, _ = stdout.Write(out)
	return exitOK
}

// rootAuthorities are the files --root-authority names, each time it is
// given.
type rootAuthorities []string

func (r *rootAuthorities) String() string { return strings.Join(*r, ",") }

func (r *rootAuthorities) Set(path string) error {
	*r = append(*r, path)
	return nil
}

// runVerify checks the records a file exporter wrote to a folder. It needs no
// config, no key and no network. The folder comes first, then the flags.
func runVerify(args []string, stdout, stderr io.Writer) int {
	flags := flag.NewFlagSet("hotline-proxy verify <folder>", flag.ContinueOnError)
	flags.SetOutput(stderr)
	integration := flags.String("integration", "", "check this integration's records alone")
	body := flags.String("body", "", "a body someone kept, to check against the hash in a record (with --span and --side)")
	span := flags.String("span", "", "the span id of the record whose body hash --body is checked against")
	side := flags.String("side", "", "which body --body is: request or response")
	require := flags.String("require", "", "facts that must hold, separated by commas: authority, clean-stop, post-quantum, all-batched")
	var roots rootAuthorities
	flags.Var(&roots, "root-authority", "a file of root authority certificates in PEM to trust; may be given again")
	public := flags.Bool("public-root-authorities", false, "also trust the computer's own public root authorities")
	service := flags.String("service", "", "the service the batches must name")
	f := formatFlag(flags)
	folder := ""
	if len(args) > 0 && !strings.HasPrefix(args[0], "-") {
		folder, args = args[0], args[1:]
	}
	if code, ok := parse(flags, args, stderr); !ok {
		return code
	}
	if folder == "" {
		_, _ = fmt.Fprintln(stderr, "the folder to verify is required")
		flags.Usage()
		return exitUsage
	}
	if *body != "" && (*span == "" || *side != "request" && *side != "response") {
		_, _ = fmt.Fprintln(stderr, "--body needs --span and --side request or response")
		flags.Usage()
		return exitUsage
	}
	return verify.Run(stdout, verify.Options{
		Folder: folder, Integration: *integration,
		Body: *body, Span: *span, Side: *side,
		JSON: *f == "json", RootAuthorities: roots, Require: requiredFacts(*require),
		PublicRootAuthorities: *public, Service: *service,
	})
}

// requiredFacts are the fact names --require gives, none when it is not
// given.
func requiredFacts(list string) []string {
	if list == "" {
		return nil
	}
	return strings.Split(list, ",")
}

// asFile is standard output or error as a file, so it can be asked
// whether it is a terminal, or nil when it is not a file.
func asFile(w io.Writer) *os.File {
	f, _ := w.(*os.File)
	return f
}

// stopping is how the program stops: within timeout, still taking new
// calls for drainDelay first.
type stopping struct {
	timeout    time.Duration
	drainDelay time.Duration
}

// serve runs the proxy until the first signal, then stops it within the
// timeout. Until then it checks the config's files every few seconds, and
// SIGHUP reloads the config at once. For the drain delay it still takes
// new calls while /readyz says no, so Kubernetes has time to stop sending
// them. A second signal cuts the stop short.
func serve(logger *slog.Logger, o proxy.Options, stop stopping, health *proxy.Health, signals, reloads <-chan os.Signal) int {
	p, sig, err := startWhenStoresAnswer(logger, o, signals)
	if err != nil {
		logProblems(logger, "hotline proxy did not start", err)
		return exitFail
	}
	if p == nil {
		logger.Info("hotline proxy stopped before it started", "signal", sig.String())
		return exitOK
	}
	health.AnswerFor(p)
	return stopWhenAsked(logger, p, stop, signals, func() os.Signal { return watch(p, signals, reloads) })
}

// startWhenStoresAnswer starts the proxy, and while a secret store that it
// needs is down tries again every few seconds, for as long as it takes
// (Peter, 2027-01-01). It gives no proxy, but the signal, when asked to
// stop first.
func startWhenStoresAnswer(logger *slog.Logger, o proxy.Options, signals <-chan os.Signal) (*proxy.Proxy, os.Signal, error) {
	waiting := ""
	for {
		p, err := proxy.Start(context.Background(), o)
		if !errors.Is(err, proxy.ErrSecretStoreDown) {
			return p, nil, err
		}
		if err.Error() != waiting {
			waiting = err.Error()
			logger.Warn("waiting for a secret store before the proxy starts", "problem", waiting)
		}
		select {
		case sig := <-signals:
			return nil, sig, nil
		case <-time.After(checkEvery):
		}
	}
}

// stopWhenAsked runs watch until it gives the stop signal, then stops the
// proxy within the stop's time, and gives the exit code.
func stopWhenAsked(logger *slog.Logger, p *proxy.Proxy, stop stopping, signals <-chan os.Signal, watch func() os.Signal) int {
	sig := watch()
	p.Drain()
	logger.Info("hotline proxy stopping", "signal", sig.String(), "timeout", stop.timeout.String(), "drain_delay", stop.drainDelay.String())
	ctx, cancel := context.WithTimeoutCause(context.Background(), stop.timeout, errOutOfTime)
	defer cancel()
	ctx, cutShort := context.WithCancelCause(ctx)
	defer cutShort(nil)
	// uncaught: it only waits for a second signal.
	go func() {
		select {
		case <-signals:
			cutShort(errCutShort)
		case <-ctx.Done():
		}
	}()
	drained := time.NewTimer(stop.drainDelay)
	defer drained.Stop()
	select {
	case <-drained.C:
	case <-ctx.Done():
	}
	if err := p.Shutdown(ctx); err != nil {
		logger.Error("hotline proxy stopped with calls or records left", "reason", fmt.Sprint(context.Cause(ctx)), "error", err.Error())
		return exitFail
	}
	if cause := context.Cause(ctx); cause != nil {
		// A stop that was cut short or ran out of time fails, even when
		// nothing was left to send.
		logger.Error("hotline proxy stopped early", "reason", cause.Error())
		return exitFail
	}
	logger.Info("hotline proxy stopped")
	return exitOK
}

// watch keeps the config up to date until a stop signal comes, and gives
// that signal.
func watch(p *proxy.Proxy, signals, reloads <-chan os.Signal) os.Signal {
	check := time.NewTicker(checkEvery)
	defer check.Stop()
	for {
		select {
		case sig := <-signals:
			return sig
		case <-reloads:
			// A failed reload is logged; the config before stays in use.
			_ = p.Reload()
		case <-check.C:
			_, _ = p.CheckForChanges()
		}
	}
}

// trustPool is the system's trusted certificate authorities plus those in the trust file,
// if there is one.
func trustPool(path string) (*x509.CertPool, error) {
	pool, poolErr := x509.SystemCertPool()
	if path == "" {
		return pool, poolErr
	}
	data, readErr := os.ReadFile(path) //nolint:gosec // the operator chooses the trust file
	if err := errors.Join(poolErr, readErr); err != nil {
		return nil, fmt.Errorf("%w %s: %w", errTrustFile, path, err)
	}
	if !pool.AppendCertsFromPEM(data) {
		return nil, fmt.Errorf("%w %s holds no certificate", errTrustFile, path)
	}
	return pool, nil
}

// logProblems logs one line per problem, so a config with many problems
// lists each of them.
func logProblems(logger *slog.Logger, msg string, err error) {
	problems := []error{err}
	var joined interface{ Unwrap() []error }
	if errors.As(err, &joined) {
		problems = joined.Unwrap()
	}
	for _, problem := range problems {
		logger.Error(msg, "problem", problem.Error())
	}
}

// version is the module version Go records when it builds the program.
// buildVersion is the release's git tag, such as v0.1.0, set when the
// program is built: go build -ldflags "-X main.buildVersion=v0.1.0".
var buildVersion string //nolint:gochecknoglobals // go build -ldflags -X can only set a package variable

// buildCommit is the git commit the program was built from, set the same
// way: go build -ldflags "-X main.buildCommit=<hash>". Without it, the commit
// Go itself recorded is used, when the build was made inside a git checkout.
var buildCommit string //nolint:gochecknoglobals // go build -ldflags -X can only set a package variable

// commitLength is how many characters of the commit the version line shows.
const commitLength = 12

// printVersion prints the version: as a line, or with --format json as
// {"version": ..., "commit": ...}.
func printVersion(args []string, stdout, stderr io.Writer) int {
	flags := flag.NewFlagSet("hotline-proxy version", flag.ContinueOnError)
	flags.SetOutput(stderr)
	f := formatFlag(flags)
	// Words after the flags are ignored, as before --format was added.
	if err := flags.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return exitOK
		}
		return exitUsage
	}
	if *f == "json" {
		_ = json.NewEncoder(stdout).Encode(struct { //nolint:errchkjson // two strings always encode, and a failed write to standard output is ignored, as for the line
			Version string `json:"version"`
			Commit  string `json:"commit,omitempty"`
		}{version(), commit()})
		return exitOK
	}
	_, _ = fmt.Fprintln(stdout, versionLine())
	return exitOK
}

// versionLine is what the version command prints: the program's name, its
// version and, when known, the commit it was built from. A version that
// already is the commit (the edge build) is not followed by it again.
func versionLine() string {
	line := "hotline-proxy " + version()
	commit := commit()
	if commit == "" || strings.HasPrefix(version(), commit) {
		return line
	}
	return line + " (commit " + commit + ")"
}

// commit is the first characters of the commit the program was built
// from, or nothing when it is not known.
func commit() string {
	commit := buildCommit
	if commit == "" {
		if info, ok := debug.ReadBuildInfo(); ok {
			for _, setting := range info.Settings {
				if setting.Key == "vcs.revision" {
					commit = setting.Value
				}
			}
		}
	}
	return commit[:min(commitLength, len(commit))]
}

// version is buildVersion, or else the version Go recorded at build time.
func version() string {
	if buildVersion != "" {
		return buildVersion
	}
	info, _ := debug.ReadBuildInfo()
	return info.Main.Version
}
