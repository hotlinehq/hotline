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
	"strings"
	"time"

	"hotline-proxy/internal/opamp"
	proxy "hotline-proxy/internal/proxy"
)

var (
	errTag        = errors.New("must be name=value")
	errTokenFlags = errors.New("give --opamp-token-env or --opamp-token-file, not both")
	errTokenEnv   = errors.New("the environment variable is not set")
)

// tags are the --opamp-tag flags, each name=value.
type tags map[string]string

// String is for the flag package, which shows no default for tags. Maps
// print in name order.
func (t tags) String() string { return fmt.Sprint(map[string]string(t)) }

func (t tags) Set(s string) error {
	name, value, ok := strings.Cut(s, "=")
	if !ok || name == "" {
		return errTag
	}
	t[name] = value
	return nil
}

// controlPlane are the flags that get the config from Hotline's control
// plane over OpAMP, in place of --config.
type controlPlane struct {
	server, tokenEnv, tokenFile, trustFile string
	tags                                   tags
}

// controlPlaneFlags adds the OpAMP flags to a command's flags.
func controlPlaneFlags(flags *flag.FlagSet) *controlPlane {
	c := &controlPlane{tags: tags{}}
	flags.StringVar(&c.server, "opamp-server", "", "get the config from this OpAMP server, in place of --config: ws:// or http:// plain, wss:// or https:// with TLS")
	flags.StringVar(&c.tokenEnv, "opamp-token-env", "", "the environment variable that holds the bearer token for the OpAMP server")
	flags.StringVar(&c.tokenFile, "opamp-token-file", "", "the file that holds the bearer token for the OpAMP server, read again for each connection")
	flags.StringVar(&c.trustFile, "opamp-trust-file", "", "a PEM file of extra trusted certificate authorities for the OpAMP server, on top of the system's own")
	flags.Var(c.tags, "opamp-tag", "a name=value tag the OpAMP server picks the config by; may be given more than once")
	return c
}

// check says what is wrong with the flags, for a command that gets its
// config from the server.
func (c *controlPlane) check() error {
	if c.tokenEnv != "" && c.tokenFile != "" {
		return errTokenFlags
	}
	return nil
}

// token reads the bearer token, as the flags say where it is, each time it
// is called; nil when there is none.
func (c *controlPlane) token() func() (string, error) {
	switch {
	case c.tokenEnv != "":
		return func() (string, error) {
			value, set := os.LookupEnv(c.tokenEnv)
			if !set {
				return "", fmt.Errorf("%w: %s", errTokenEnv, c.tokenEnv)
			}
			return strings.TrimSpace(value), nil
		}
	case c.tokenFile != "":
		return func() (string, error) {
			data, err := os.ReadFile(c.tokenFile)
			return strings.TrimSpace(string(data)), err
		}
	}
	return nil
}

// goodbyeTimeout is how long the last word to the OpAMP server may take.
const goodbyeTimeout = time.Second

// serveFromServer connects to the OpAMP server, starts the proxy on the
// first config of it that starts, and serves until a stop signal, taking
// each new config the server sends.
func serveFromServer(logger *slog.Logger, c *controlPlane, o proxy.Options, stop stopping, signals, reloads <-chan os.Signal) int {
	roots, err := trustPool(c.trustFile)
	if err != nil {
		logger.Error("OpAMP trust file refused", "error", err.Error())
		return exitFail
	}
	agent, err := opamp.Connect(opamp.Settings{
		Server: c.server, Token: c.token(), RootCAs: roots, Tags: c.tags,
		InstanceID: o.InstanceID, Version: o.Version, Logger: logger,
	})
	if err != nil {
		logger.Error("hotline proxy did not start", "problem", err.Error())
		return exitFail
	}
	defer func() {
		// A server that takes the connection and says nothing must not hold
		// up the stop.
		ctx, cancel := context.WithTimeout(context.Background(), goodbyeTimeout)
		defer cancel()
		_ = agent.Stop(ctx)
	}()
	configs, letGo := receive(agent)
	defer letGo()
	logger.Info("waiting for a config from the OpAMP server", "server", c.server)
	p, sig := startFromServer(logger, agent, configs, o, signals, reloads)
	if p == nil {
		logger.Info("hotline proxy stopped before it had a config", "signal", sig.String())
		return exitOK
	}
	asking, stopAsking := context.WithCancel(context.Background())
	defer stopAsking()
	// uncaught: it asks about IDs whose form was checked, and hands on what the
	// server answers.
	go agent.Ask(asking, opamp.Integrations(p.Integrations()))
	return stopWhenAsked(logger, p, stop, signals, func() os.Signal { return watchServer(p, agent, configs, signals, reloads) })
}

// sent is a config the server sent, or why it cannot be read.
type sent struct {
	cfg opamp.Config
	err error
}

// receive hands over each config the server sends, until letGo.
func receive(agent *opamp.Agent) (configs <-chan sent, letGo func()) {
	received := make(chan sent)
	ctx, cancel := context.WithCancel(context.Background())
	// uncaught: it only hands over what the server sends, until cancelled.
	go func() {
		defer close(received)
		for {
			cfg, err := agent.Next(ctx)
			if ctx.Err() != nil {
				return
			}
			received <- sent{cfg, err}
		}
	}()
	return received, func() {
		// A config sent while stopping is let go, so the goroutine ends.
		cancel()
		for range received {
		}
	}
}

// startFromServer waits for a config from the server that starts the
// proxy, for as long as it takes (Peter, 2026-12-22), and replies to each
// one. A config that does not start is tried again every few seconds: what
// was missing on this machine, such as a key file or a free port, may be
// there by then. It gives no proxy, but the signal, when asked to stop
// first.
func startFromServer(logger *slog.Logger, agent *opamp.Agent, configs <-chan sent, o proxy.Options, signals, reloads <-chan os.Signal) (*proxy.Proxy, os.Signal) {
	health := waitingHealth{logger: logger}
	defer health.close()
	// Most proxies have their config at once, and never open the port.
	late := time.NewTimer(time.Second)
	defer late.Stop()
	again := time.NewTicker(checkEvery)
	defer again.Stop()
	var hash []byte
	refused := ""
	for {
		select {
		case sig := <-signals:
			return nil, sig
		case <-late.C:
			health.open()
			continue
		case s := <-configs:
			hash, refused = s.cfg.Hash, ""
			o.Files, o.ConfigPath = nil, s.cfg.Path
			if s.err != nil {
				logProblems(logger, "the OpAMP server's config is refused", s.err)
				agent.Failed(hash, s.err)
				continue
			}
			o.Files = s.cfg.Files
		case <-reloads:
		case <-again.C:
		}
		if o.Files == nil {
			// The port may have been taken before.
			health.open()
			continue
		}
		// The config may use the same port.
		health.close()
		o.AsksIntegrations = agent.CanAnswer()
		p, err := proxy.Start(context.Background(), o)
		if err == nil {
			agent.Applied(hash, p.ConfigVersion())
			return p, nil
		}
		health.open()
		again.Reset(checkEvery)
		if err.Error() != refused {
			refused = err.Error()
			logProblems(logger, "the OpAMP server's config is refused", err)
			agent.Failed(hash, err)
		}
	}
}

// waitingAddress is where a proxy with no config yet answers health
// checks: the port of the control plane's idle config, and of our examples.
const waitingAddress = ":8081"

// waitingHealth answers health checks while the proxy has no config, which
// names the admin port. /livez says yes, so that Kubernetes does not start
// the proxy again and again, and /readyz says no, so it gets no calls.
type waitingHealth struct {
	logger *slog.Logger
	// listener is the open port, nil while it is closed.
	listener net.Listener
	server   *http.Server
	// failed is set once the port could not be opened, to say so once.
	failed bool
}

func (h *waitingHealth) open() {
	if h.listener != nil {
		return
	}
	l, err := new(net.ListenConfig).Listen(context.Background(), "tcp", waitingAddress)
	if err != nil {
		if !h.failed {
			h.failed = true
			h.logger.Warn("no health checks while waiting for a config", "error", err.Error())
		}
		return
	}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /livez", func(w http.ResponseWriter, _ *http.Request) { _, _ = io.WriteString(w, "ok\n") })
	mux.HandleFunc("GET /readyz", func(w http.ResponseWriter, _ *http.Request) {
		http.Error(w, "not ready: waiting for a config from the OpAMP server", http.StatusServiceUnavailable)
	})
	server := &http.Server{Handler: mux, ReadTimeout: 5 * time.Second, WriteTimeout: 5 * time.Second, ErrorLog: slog.NewLogLogger(h.logger.Handler(), slog.LevelWarn)}
	// Nobody may hold connections open here: the port opens without the
	// operator choosing it.
	server.SetKeepAlivesEnabled(false)
	h.listener, h.server = l, server
	// uncaught: a server's loop, which catches a panic in a call.
	go func() { _ = server.Serve(l) }()
}

// close closes the port at once: a check cut short is asked again.
func (h *waitingHealth) close() {
	if h.listener == nil {
		return
	}
	_ = h.server.Close()
	// The server does not know its port yet when it was only just opened.
	_ = h.listener.Close()
	h.listener = nil
}

// watchServer keeps the config up to date until a stop signal comes, and
// gives that signal: each config the server sends is used and replied
// to, and a change to the proxy's own files, such as a renewed key, is
// loaded and its result told in the health report.
func watchServer(p *proxy.Proxy, agent *opamp.Agent, configs <-chan sent, signals, reloads <-chan os.Signal) os.Signal {
	check := time.NewTicker(checkEvery)
	defer check.Stop()
	for {
		select {
		case sig := <-signals:
			return sig
		case s := <-configs:
			err := s.err
			if err == nil {
				err = p.Use(s.cfg.Files, s.cfg.Path)
			}
			if err != nil {
				agent.Failed(s.cfg.Hash, err)
				continue
			}
			agent.Applied(s.cfg.Hash, p.ConfigVersion())
			// It read the proxy's own files too, and they loaded.
			agent.Health(nil)
		case <-reloads:
			agent.Health(p.Reload())
		case <-check.C:
			if reloaded, err := p.CheckFiles(); reloaded {
				agent.Health(err)
			}
		}
	}
}
