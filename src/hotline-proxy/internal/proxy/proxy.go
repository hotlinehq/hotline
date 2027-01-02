// Package proxy is the Hotline proxy: it forwards each call from an app to
// its vendor, measures it, and sends one record per call over OTLP.
package proxy

import (
	"cmp"
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	proxyconfig "hotline-proxy-config"
	"hotline-proxy/internal/checks"
	"hotline-proxy/internal/egress"
	"hotline-proxy/internal/ingress"
	"hotline-proxy/internal/ledger"
	"hotline-proxy/internal/logctx"
	"hotline-proxy/internal/onetime"
	"hotline-proxy/internal/probe"
	"hotline-proxy/internal/record"
	"hotline-proxy/internal/telemetry"
	"hotline-proxy/internal/vault"
	"hotline-spec/santhosh"
	"io"
	"log/slog"
	"net"
	"net/http"
	"runtime"
	"sync"
	"sync/atomic"
	"time"

	"hotline-proxy/internal/clock"
	"hotline-proxy/internal/config"
	"hotline-proxy/internal/export"
	"hotline-proxy/internal/notary"
	"hotline-proxy/internal/panics"
)

// Resolver looks up the addresses of a vendor host. *net.Resolver is one.
type Resolver = egress.Resolver

// PacketSender sends the packets of a probe's path trace.
// probe.Sender is the real one.
type PacketSender = probe.PacketSender

// probeNetwork is the plain resolver and dialer a probe uses: not the
// dialer calls use (Peter, 2026-12-07).
type probeNetwork struct {
	Resolver
	Connector
}

// OriginalDestination reads where a connection on a transparent listener
// was first sent, before the firewall redirected it.
type OriginalDestination = ingress.OriginalDestination

// Ports opens the proxy's ports. *net.ListenConfig is one.
type Ports = ingress.Ports

// Connector opens connections to vendors. *net.Dialer is one.
type Connector = egress.Connector

// Clock tells the time and waits. SystemClock is the real one.
type Clock = clock.Clock

// Timer is a wait started by Clock.AfterFunc.
type Timer = clock.Timer

// SystemClock is the computer's own clock.
type SystemClock struct{}

// Now is time.Now.
func (SystemClock) Now() time.Time { return time.Now() }

// AfterFunc is time.AfterFunc.
func (SystemClock) AfterFunc(d time.Duration, f func()) Timer { return time.AfterFunc(d, f) }

// Options hold what the proxy needs from the world. Every field is required.
type Options struct {
	// ConfigPath is the hotline-proxy.yaml file, in Files.
	ConfigPath string
	// Files hold the config, its specs and its overlays: this machine's
	// disk when not set, or the files the control plane sent.
	Files    proxyconfig.Files
	Resolver Resolver
	Dialer   Connector
	// Ports opens the listeners' ports, and
	// ExportDialer the connections to the OTLP exporters' collectors. Both
	// are the real network when not set; the simulation tests set them to
	// an in-memory one (Peter, 2026-12-14, simulation Q2).
	Ports        Ports
	ExportDialer Connector
	// Packets sends the packets of a probe's path trace; probe.Sender, the
	// real one, when not set. Tests set a fake (Peter, 2026-12-07, so cmd
	// does not import probe).
	Packets PacketSender
	// RootCAs are the trusted certificate authorities, for vendors and for
	// collectors over TLS: the system's own and any extra ones.
	RootCAs *x509.CertPool
	Clock   Clock
	Logger  *slog.Logger
	// ExportTimeout is how long one send to an exporter may take,
	// retries included.
	ExportTimeout time.Duration
	// ProcessorTime reads the processor time the proxy has used, for
	// process.cpu.time: export.SystemProcessorTime when not set, or
	// export.InMemoryProcessorTime with fixed numbers.
	ProcessorTime export.ProcessorTime
	Version       string
	InstanceID    string
	// LookupEnv reads the environment, for secrets the config reads from
	// it.
	LookupEnv func(string) (string, bool)
	// SecretStores are where the config reads secrets and has certificates
	// issued; new ones, that trust RootCAs, when not set.
	SecretStores *SecretStores
	// CheckWorkers is how many spec checks run at once: by default one
	// per processor core the proxy may use.
	CheckWorkers int
	// HostCertificates is how many certificates of each kind the proxy
	// keeps for the hosts it poses as: 4,096 by default. A test sets a
	// small number to see a certificate pushed out.
	HostCertificates int
	// OriginalDestination reads where a connection on a transparent listener was
	// first sent, before the firewall redirected it. Without it, calls
	// that name no site cannot be intercepted.
	OriginalDestination OriginalDestination
	// Console is where a console exporter prints: standard output, and
	// whether it is a terminal. Left empty, a console exporter prints
	// nothing.
	Console Console
	// DrainTimeout is how long a listener, the admin port or an exporter
	// that a reload replaced may take to finish its calls and send what it
	// holds, as a stop does (Peter, 2026-12-20): 25 seconds when not set.
	DrainTimeout time.Duration
	// AsksIntegrations says that the config came from a control plane that can
	// say whose an integration ID is that the config does not name. Without it
	// the proxy asks once one says so, and every such call before is not_known.
	AsksIntegrations bool
}

// Console is standard output, for a console exporter, and the width of
// the terminal it is, or false when it is not a terminal.
type Console struct {
	Out      io.Writer
	Terminal func() (int, bool)
	// JSON makes the console exporter print each call as one line of
	// JSON, as for --format json.
	JSON bool
}

// export is the console as the console exporter takes it. A program that
// starts the proxy without saying where the console is gets one that is no
// terminal and prints nothing, so a console exporter in its config cannot
// stop the proxy.
func (c Console) export(lookupEnv func(string) (string, bool)) export.Console {
	out := export.Console{Out: c.Out, Terminal: c.Terminal, LookupEnv: lookupEnv, JSON: c.JSON}
	if out.Out == nil {
		out.Out = io.Discard
	}
	if out.Terminal == nil {
		out.Terminal = func() (int, bool) { return 0, false }
	}
	return out
}

// Proxy is a running proxy.
type Proxy struct {
	// listeners are the config's listeners, open and served, by name, and
	// sockets the ports and socket files they take calls from, by address,
	// kept open across reloads. ports opens new ones. partsMu guards
	// listeners, which a reload changes while the own
	// telemetry reads their certificates from its goroutine.
	partsMu   sync.Mutex
	listeners []*ingress.Listening
	sockets   map[string]*ingress.Socket
	ports     Ports
	// newServer makes the HTTP server of a listener, and where reads where
	// a redirected connection was first sent.
	newServer func(http.Handler) *http.Server
	where     OriginalDestination
	// drainTimeout is how long a part a reload replaced may take to
	// finish, and draining are those still finishing. drainsEnd ends
	// them all when a stop runs out of time, as their time is the stop's
	// too.
	drainTimeout time.Duration
	draining     sync.WaitGroup
	drainsEnd    *onetime.Event
	// tunnelServer serves the calls inside tunnels opened by CONNECT.
	tunnelServer *http.Server
	// config is the config in use. The handler has the one calls run
	// under, which is the same, or while the proxy is idle the last one
	// with listeners.
	config  atomic.Pointer[config.Config]
	handler *ingress.Handler
	// probes are stopped at shutdown, after the last call.
	probes *probe.Probes
	// notary and checks are stopped at shutdown and resized on a reload;
	// ingress knows them only through its own interfaces.
	notary *notary.Notary
	// keys are the keys the notary signs with.
	keys hourlyKeys
	// learned are the integrations the control plane told of.
	learned    *config.Learned
	checks     *checks.Line
	transports []*http.Transport
	exporters  *exporting
	// telemetry sends the proxy's own numbers.
	telemetry    *export.Own
	tunnelServed chan struct{}
	logger       *slog.Logger
	// stopping is set from the first stop signal on, so /readyz says no.
	stopping atomic.Bool
	reload   *reloader
}

// Start loads the config, opens its listeners and serves calls until
// Shutdown. A config with problems is refused with all of them listed.
func Start(ctx context.Context, o Options) (*Proxy, error) {
	// Every line written with a call's or a probe's context carries its
	// names (Peter, 2026-12-08, Q31 and Q34).
	o.Logger = slog.New(logctx.NewHandler(o.Logger.Handler()))
	if o.Files == nil {
		o.Files = config.Disk{}
	}
	if o.SecretStores == nil {
		o.SecretStores = NewSecretStores(o.RootCAs, o.Clock, o.Logger)
	}
	cfg, err := loadConfig(o.Files, o.ConfigPath, o.Clock.Now(), o.LookupEnv, o.SecretStores, nil)
	if err != nil {
		return nil, err
	}
	if o.Ports == nil {
		o.Ports = &net.ListenConfig{}
	}
	sockets, err := openSockets(ctx, o.Ports, nil, cfg)
	if err != nil {
		return nil, err
	}
	service := export.Service{Version: o.Version, InstanceID: o.InstanceID}
	timing := export.Timing{Timeout: o.ExportTimeout}
	processorTime := o.ProcessorTime
	if processorTime == nil {
		processorTime = export.SystemProcessorTime
	}
	ownExport := export.NewOwn(cfg.Telemetry, o.RootCAs, service, timing, processorTime)
	out := o.Console.export(o.LookupEnv)
	exporters, err := newExporting(cfg, func(cfg *config.Config) (*export.Exporters, error) {
		return export.New(export.Setup{
			OTLP: cfg.Exporters, Files: cfg.FileExporters, Console: cfg.Console, Out: out,
			Roots: o.RootCAs, Dialer: o.ExportDialer, Service: service, Labels: cfg.Records.Labels, Timing: timing, Logger: o.Logger, Meter: ownExport.Meter(), Clock: o.Clock,
		})
	}, o.Logger)
	if err != nil {
		closeSockets(sockets)
		// A proxy that never ran has no numbers worth waiting for.
		none, cancel := context.WithCancel(ctx)
		cancel()
		_ = ownExport.Shutdown(none)
		return nil, err
	}
	h := &ingress.Handler{Services: &ingress.Services{
		CutOpenConnections: onetime.NewEvent(),
		Clock:              o.Clock,
		Logger:             o.Logger,
		Hashes:             ledgerHashes{&ledger.Hasher{}},
		Issuer:             ingress.Issuer(o.SecretStores),
	}, HostCertificates: ingress.HostCertificates(o.HostCertificates)}
	own := telemetry.New(ownExport.Meter())
	h.Own = own
	h.Catcher = panics.Catcher{Logger: o.Logger, Caught: own.Caught()}
	h.Forward.Buffers = &h.Buffers
	learned := config.NewLearned(o.Clock.Now, o.Logger)
	if o.AsksIntegrations {
		learned.Offered()
	}
	h.Learned = learned
	h.Config.Store(cfg)
	// Each service is handed over as the receiver's own interface, such as
	// probe.Recorder(notaries), so the arch lint's deep scan sees no arrow
	// from the receiver to the service's package (packages.md, rule 1b).
	keys := newHourlyKeys(exporters.ServiceName, cfg, h.Config.Load, vault.Issuer(o.SecretStores), o.Logger, o.Clock.Now())
	notaries := notary.New(o.Clock, notary.Exporter(exporters), notary.Keys(keys), cfg, o.Version, h.Config.Load, o.Logger)
	h.Notary = notaries
	learned.Use(h.Config.Load, notaries.End)
	// Probes look up and connect with the plain resolver and dialer (see
	// probeNetwork), and check certificates with the same authorities as
	// calls.
	packets := o.Packets
	if packets == nil {
		packets = probe.Sender{}
	}
	probes := probe.New(o.Clock, probe.Network(probeNetwork{o.Resolver, o.Dialer}), packets, o.RootCAs, h.Config.Load, probe.Recorder(notaries), egress.Internal, h.Catcher)
	h.Probes = probes
	o.Logger.Info("ledger batches", "every", cfg.Ledger.Every.String(), "max_records", cfg.Ledger.MaxRecords)
	workers := o.CheckWorkers
	if workers == 0 {
		workers = runtime.GOMAXPROCS(0)
	}
	line := checks.NewLine(workers, cfg.CheckQueueMemory, o.Clock, own.CheckDropped, h.Catcher)
	h.Checks = line
	// Transparent and connect listeners relay passthrough sites.
	h.Relays = egress.NewDialer(o.Resolver, o.Dialer, o.Clock, false)
	// Calls that may reach internal IPs get their own connections, so a
	// connection opened for them is never reused for a call that may not.
	vendorTLS := &tls.Config{RootCAs: o.RootCAs, MinVersion: proxyconfig.MinTLSVersion, CurvePreferences: proxyconfig.CurvesWithP384()}
	h.Transport = egress.NewTransport(o.Resolver, o.Dialer, o.Clock, vendorTLS, false)
	h.Internal = egress.NewTransport(o.Resolver, o.Dialer, o.Clock, vendorTLS, true)
	h.Tunnels = ingress.NewTunnels()
	newServer := func(handler http.Handler) *http.Server { return ingress.NewHTTPServer(handler, o.Logger) }
	p := &Proxy{
		handler:      h,
		probes:       probes,
		notary:       notaries,
		keys:         keys,
		learned:      learned,
		checks:       line,
		tunnelServer: newServer(h),
		transports:   []*http.Transport{h.Transport, h.Internal},
		exporters:    exporters,
		telemetry:    ownExport,
		tunnelServed: make(chan struct{}),
		sockets:      sockets,
		ports:        o.Ports,
		newServer:    newServer,
		where:        o.OriginalDestination,
		drainTimeout: cmp.Or(o.DrainTimeout, 25*time.Second),
		drainsEnd:    onetime.NewEvent(),
		logger:       o.Logger,
	}
	p.config.Store(cfg)
	for _, c := range cfg.Listeners {
		p.listeners = append(p.listeners, h.NewListening(c, sockets[c.URL()].Take(), newServer))
	}
	p.reload = &reloader{files: o.Files, path: o.ConfigPath, clock: o.Clock, lookupEnv: o.LookupEnv, stores: o.SecretStores, logger: o.Logger}
	o.SecretStores.Use(cfg.SecretStores)
	// From now on the own telemetry reads the listeners' certificates from a goroutine of its own, under partsMu, as
	// a reload may change them.
	own.Observe(p.certificates, line.Held)
	// The files as the load found them, just before it read them: a
	// change made since, even while the listeners opened, is seen by the
	// first check.
	p.reload.seen = p.reload.watched(cfg)
	// uncaught: the server's loop, which catches a panic in a call.
	go func() {
		defer close(p.tunnelServed)
		_ = p.tunnelServer.Serve(h.Tunnels)
	}()
	addresses := make([]any, 0, 2*len(cfg.Listeners))
	for _, li := range p.listeners {
		li.Serve(h, o.OriginalDestination)
		addresses = append(addresses, "listener."+li.Name, li.Addr())
	}
	for _, w := range cfg.Warnings {
		o.Logger.Warn("config warning", "reason", w)
	}
	o.Logger.Info("hotline proxy started", append(addresses, "config_version", cfg.Label())...)
	return p, nil
}

// openSockets opens the ports and socket files of cfg's listeners, by
// address, taking those already in open as they are. When
// one cannot be opened, those it opened are closed again and the error
// says why.
func openSockets(ctx context.Context, ports Ports, open map[string]*ingress.Socket, cfg *config.Config) (map[string]*ingress.Socket, error) {
	sockets := map[string]*ingress.Socket{}
	opened := map[string]*ingress.Socket{}
	for _, c := range cfg.Listeners {
		if s, kept := open[c.URL()]; kept {
			sockets[c.URL()] = s
			continue
		}
		l, err := ingress.OpenListener(ctx, ports, c)
		if err != nil {
			closeSockets(opened)
			return nil, err
		}
		opened[c.URL()] = ingress.NewSocket(l)
		sockets[c.URL()] = opened[c.URL()]
	}
	return sockets, nil
}

// closeSockets closes each socket.
func closeSockets(sockets map[string]*ingress.Socket) {
	for _, s := range sockets {
		_ = s.Close()
	}
}

// Validate checks a config and every spec and certificate it points to,
// without starting anything. It reads what the secret stores keep and logs
// in to those that issue certificates, as a start does. A config with problems is refused with all of
// them listed. A valid config may still come with warnings, as at start.
func Validate(configPath string, clock Clock, lookupEnv func(string) (string, bool), stores *SecretStores) ([]string, error) {
	cfg, err := loadConfig(config.Disk{}, configPath, clock.Now(), lookupEnv, stores, nil)
	if err != nil {
		return nil, err
	}
	return cfg.Warnings, nil
}

// Integrations are the ones that a control plane tells the proxy of. It asks
// about none until one says that it can answer.
func (p *Proxy) Integrations() *config.Learned { return p.learned }

// answerWithin is how long a stop waits for the control plane to say whose the
// last calls are.
const answerWithin = time.Second

// Drain makes /readyz say no, so Kubernetes stops sending new calls, while
// the proxy still takes the calls that come.
func (p *Proxy) Drain() {
	p.stopping.Store(true)
}

// Shutdown stops taking calls, lets calls in flight finish, then sends every
// queued record, all within the time ctx allows. The health checks, which
// the program serves, answer until the end, /readyz with no.
func (p *Proxy) Shutdown(ctx context.Context) error {
	p.Drain()
	// Calls, WebSockets, streamed responses and relayed tunnels still open
	// run until they end on their own. Four fifths into the time ctx
	// leaves, those left are cut, which keeps the last fifth to record
	// them (Peter, 2026-11-23, as HAProxy's hard-stop-after does).
	cutAt, cancel := cutContext(ctx)
	defer cancel()
	defer context.AfterFunc(cutAt, p.handler.CutOpenConnections.Fire)()
	// Every server stops at once: a tunnel opened over HTTP/2 is a call on
	// a listener that lasts until the tunnels' server closes the tunnel.
	// Tunnels still being set up are cut short.
	stopped := make(chan error, len(p.listeners))
	for _, li := range p.listeners {
		// uncaught: the stop of one listener, with no call data.
		go func() { stopped <- li.Shutdown(ctx) }()
	}
	// The ports close at once, so apps find them closed and go elsewhere.
	for _, s := range p.sockets {
		_ = s.Close()
	}
	err := p.tunnelServer.Shutdown(ctx)
	for range p.listeners {
		err = errors.Join(err, <-stopped)
	}
	<-p.tunnelServed
	// Every call is over. Those that still wait to hear whose they are wait a
	// moment longer, and are then recorded as not confirmed.
	defer p.handler.Clock.AfterFunc(answerWithin, p.learned.Stop).Stop()
	defer context.AfterFunc(cutAt, p.learned.Stop)()
	// Parts an earlier reload replaced finish alongside, and end when
	// the stop's time does, so they never take the time of what is in use.
	defer context.AfterFunc(ctx, p.drainsEnd.Fire)()
	finished := make(chan struct{})
	// uncaught: it only waits for the calls.
	go func() {
		p.handler.Calls.Wait()
		close(finished)
	}()
	select {
	case <-finished:
		p.checks.Stop(false)
	case <-ctx.Done():
		// Checks still waiting are skipped, so their calls hand over their
		// records now.
		skipped := p.checks.Stop(true)
		p.handler.Logger.Warn("stop ran out of time, skipped the spec checks still waiting", "skipped", skipped)
	}
	// Every call is recorded, so no failure makes a probe due any more;
	// those already due finish, and their records go in the ledger too.
	p.probes.Stop(ctx)
	for _, t := range p.transports {
		t.CloseIdleConnections()
	}
	// Every record is in, so each chain ends with its last batch.
	p.notary.Stop()
	p.keys.vault.Stop()
	// The proxy's own numbers go last, so they count the final sends.
	err = errors.Join(err, p.exporters.shutdown(ctx))
	p.draining.Wait()
	err = errors.Join(err, p.telemetry.Shutdown(ctx))
	return err
}

// cutContext ends when a stop cuts what is still open: four fifths into
// the time ctx leaves, which keeps the last fifth to record them. A ctx
// with no time limit cuts at once.
func cutContext(ctx context.Context) (context.Context, context.CancelFunc) {
	deadline, ok := ctx.Deadline()
	if !ok {
		cut, cancel := context.WithCancel(ctx)
		cancel()
		return cut, cancel
	}
	return context.WithDeadline(ctx, deadline.Add(-time.Until(deadline)/5))
}

// certificates are when each certificate of the proxy's own expires, by
// where it is used: the listener's name and part, or ledger.signing.
func (p *Proxy) certificates() map[string]time.Time {
	at := map[string]time.Time{}
	p.partsMu.Lock()
	defer p.partsMu.Unlock()
	for _, li := range p.listeners {
		li.Certificates(at)
	}
	// What a secret store issues with is the store's to watch; its last
	// fallback may be here.
	if a := p.handler.Config.Load().Ledger.Signing.Authority; a != nil && a.Last().Certificate != nil {
		at["ledger.signing"] = a.Last().Certificate.Leaf.NotAfter
	}
	return at
}

// ConsoleLogger is the program's own log on the console: plain lines to
// out in place of next, which still decides the levels written, coloured
// when out is a terminal and NO_COLOR is not set, as the console exporter
// prints. terminal gives the terminal's width, and false when out is not
// one. It
// is here so the program does not import the exporters and the config
// only to format its log (Peter, 2026-12-07, package review).
func ConsoleLogger(out io.Writer, terminal func() (int, bool), lookupEnv func(string) (string, bool), next slog.Handler) slog.Handler {
	plain := export.Console{Out: out, Terminal: terminal, LookupEnv: lookupEnv}
	return export.ConsoleLogs(&proxyconfig.ConsoleExporter{Color: "auto"}, plain, next)
}

// loadConfig loads the config at path, its specs checked with the
// santhosh schema engine: the proxy is where the engine is chosen. Every
// certificate it needs can then be had, or is in use already, in running.
func loadConfig(files proxyconfig.Files, path string, now time.Time, lookupEnv func(string) (string, bool), stores *SecretStores, running map[string]*proxyconfig.Cert) (*config.Config, error) {
	cfg, err := config.Load(files, path, now, lookupEnv, stores.Read, santhosh.NewEngine)
	if err == nil {
		err = reachIssuers(cfg, stores, running)
	}
	return cfg, err
}

// ledgerHashes is the ledger's hasher as a record and an ingress know it:
// its body hash given as record.Hash, which Go does not do by itself.
type ledgerHashes struct{ *ledger.Hasher }

// Body is the ledger's hash of a body, salted with its trace and span.
func (h ledgerHashes) Body(side string, traceID [16]byte, spanID [8]byte) record.Hash {
	return h.Hasher.Body(side, traceID, spanID)
}
