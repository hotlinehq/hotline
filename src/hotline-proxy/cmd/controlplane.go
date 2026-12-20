package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log/slog"
	"os"
	"strings"
	"time"

	"hotline-proxy/internal/opamp"
	proxy "hotline-proxy/internal/proxy"
)

var (
	errTag        = errors.New("must be name=value")
	errNoConfig   = errors.New("no config from the OpAMP server")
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
	// startWithin is how long the proxy waits at start for a config from
	// the server before it gives up: 30 seconds unless set (Peter,
	// 2026-12-20, Q10).
	startWithin time.Duration
}

// controlPlaneFlags adds the OpAMP flags to a command's flags.
func controlPlaneFlags(flags *flag.FlagSet) *controlPlane {
	c := &controlPlane{tags: tags{}}
	flags.StringVar(&c.server, "opamp-server", "", "get the config from this OpAMP server, in place of --config: ws:// or http:// plain, wss:// or https:// with TLS")
	flags.StringVar(&c.tokenEnv, "opamp-token-env", "", "the environment variable that holds the bearer token for the OpAMP server")
	flags.StringVar(&c.tokenFile, "opamp-token-file", "", "the file that holds the bearer token for the OpAMP server, read again for each connection")
	flags.StringVar(&c.trustFile, "opamp-trust-file", "", "a PEM file of extra trusted certificate authorities for the OpAMP server, on top of the system's own")
	flags.Var(c.tags, "opamp-tag", "a name=value tag the OpAMP server picks the config by; may be given more than once")
	flags.DurationVar(&c.startWithin, "opamp-start-timeout", 30*time.Second, "how long the proxy waits at start for a config from the OpAMP server, then exits")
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
	defer func() { _ = agent.Stop(context.Background()) }()
	logger.Info("waiting for a config from the OpAMP server", "server", c.server, "within", c.startWithin.String())
	p, ok := startFromServer(logger, agent, o, c.startWithin)
	if !ok {
		return exitFail
	}
	return stopWhenAsked(logger, p, stop, signals, func() os.Signal { return watchServer(p, agent, signals, reloads) })
}

// startFromServer starts the proxy on the first config the server sends
// that starts, and replies to each one; it gives up after within.
func startFromServer(logger *slog.Logger, agent *opamp.Agent, o proxy.Options, within time.Duration) (*proxy.Proxy, bool) {
	ctx, cancel := context.WithTimeoutCause(context.Background(), within, errNoConfig)
	defer cancel()
	for {
		cfg, err := agent.Next(ctx)
		if errors.Is(err, errNoConfig) {
			logger.Error("hotline proxy did not start", "problem", fmt.Sprintf("%v within %s", err, within))
			return nil, false
		}
		if err != nil {
			logProblems(logger, "the OpAMP server's config is refused", err)
			agent.Failed(cfg.Hash, err)
			continue
		}
		o.Files, o.ConfigPath = cfg.Files, cfg.Path
		p, err := proxy.Start(context.Background(), o)
		if err != nil {
			logProblems(logger, "the OpAMP server's config is refused", err)
			agent.Failed(cfg.Hash, err)
			continue
		}
		agent.Applied(cfg.Hash, p.ConfigVersion())
		return p, true
	}
}

// watchServer keeps the config up to date until a stop signal comes, and
// gives that signal: each config the server sends is used and replied
// to, and a change to the proxy's own files, such as a renewed key, is
// loaded and its result told in the health report.
func watchServer(p *proxy.Proxy, agent *opamp.Agent, signals, reloads <-chan os.Signal) os.Signal {
	type sent struct {
		cfg opamp.Config
		err error
	}
	configs := make(chan sent)
	ctx, cancel := context.WithCancel(context.Background())
	// uncaught: it only hands over what the server sends, until cancelled.
	go func() {
		defer close(configs)
		for {
			cfg, err := agent.Next(ctx)
			if ctx.Err() != nil {
				return
			}
			configs <- sent{cfg, err}
		}
	}()
	defer func() {
		// A config sent while stopping is let go, so the goroutine ends.
		cancel()
		for range configs {
		}
	}()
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
			// It read the proxy's own files too; a setting that waits for
			// a restart is not in use yet, and the server hears so.
			agent.Health(p.NeedsRestart())
		case <-reloads:
			agent.Health(errors.Join(p.Reload(), p.NeedsRestart()))
		case <-check.C:
			if reloaded, err := p.CheckFiles(); reloaded {
				agent.Health(errors.Join(err, p.NeedsRestart()))
			}
		}
	}
}
