package proxy

import (
	"context"
	"fmt"
	proxyconfig "hotline-proxy-config"
	"log/slog"
	"maps"
	"os"
	"reflect"
	"strings"
	"sync"

	"hotline-proxy/internal/config"
	"hotline-proxy/internal/ingress"
	"hotline-proxy/internal/telemetry"
)

// reloader loads the config again when asked to, and switches the proxy
// over only when all of it is valid.
type reloader struct {
	path      string
	clock     Clock
	lookupEnv func(string) (string, bool)
	logger    *slog.Logger
	own       *telemetry.Own
	// started is the config the proxy started with: settings that need a
	// restart are still as it says.
	started *config.Config

	// mu lets one check or reload run at a time.
	mu sync.Mutex
	// seen are the files of the last load, good or not, as they were then.
	seen map[string]os.FileInfo
}

// CheckFiles reloads the config when one of its files changed since the
// last load: the config, a spec, an overlay, a key file or a certificate.
// A file counts as changed when it is another file than before, or its
// time or size changed; it is not read otherwise.
func (p *Proxy) CheckFiles() {
	r := p.reload
	r.mu.Lock()
	defer r.mu.Unlock()
	for path, before := range r.seen {
		if now, _ := os.Stat(path); !same(before, now) {
			p.load()
			return
		}
	}
}

// Reload loads the config again now, whether or not a file changed.
func (p *Proxy) Reload() {
	p.reload.mu.Lock()
	defer p.reload.mu.Unlock()
	p.load()
}

// load reads and checks everything, and switches over only when all of it
// is valid. Calls in progress finish on the config they started with.
func (p *Proxy) load() {
	r := p.reload
	// The files of the config in use are looked at before the load, so a
	// change made while it runs is seen by the next check; the load notes
	// its own files the same way.
	old := p.handler.Config.Load()
	before := stat(watched(old))
	cfg, err := loadConfig(r.path, r.clock.Now(), r.lookupEnv)
	// From now on the files of this load are watched, and after a failed
	// one also those of the config still in use.
	r.seen = watched(cfg)
	if err != nil {
		for path, info := range before {
			if _, read := r.seen[path]; !read {
				r.seen[path] = info
			}
		}
	}
	if err != nil {
		// One line per problem, so a config with many lists each.
		for _, problem := range strings.Split(err.Error(), "\n") {
			r.logger.Warn("config reload failed, the old config stays in use", "problem", problem)
		}
		r.own.Reloaded(false, false)
		return
	}
	for _, setting := range needRestart(old, cfg) {
		r.logger.Warn(setting + " changed and needs a restart; the rest of the config is in use")
	}
	for _, w := range cfg.Warnings {
		r.logger.Warn("config warning", "reason", w)
	}
	sockets, err := openSockets(context.Background(), p.ports, p.sockets, cfg)
	if err != nil {
		r.logger.Warn("config reload failed, the old config stays in use", "problem", err.Error())
		r.own.Reloaded(false, false)
		return
	}
	releasing, cancel := context.WithTimeout(context.Background(), p.drainTimeout)
	left, err := p.exporters.change(releasing, old, cfg)
	cancel()
	if left != nil {
		// The set left still sends what it holds, also when the old
		// config's exporters had to start again.
		p.drain(func(ctx context.Context) { _ = left.Shutdown(ctx) })
	}
	if err != nil {
		for address, s := range sockets {
			if p.sockets[address] != s {
				_ = s.Close()
			}
		}
		r.logger.Warn("config reload failed, the old config stays in use", "problem", err.Error())
		r.own.Reloaded(false, false)
		return
	}
	p.handler.Config.Store(cfg)
	p.relisten(cfg, sockets)
	p.notary.Reloaded(cfg)
	p.checks.Resize(cfg.CheckQueueMemory)
	r.own.Reloaded(true, len(needRestart(r.started, cfg)) > 0)
	r.logger.Info("config reloaded", "config_version", cfg.Label())
}

// relisten moves the proxy to the listeners and admin port of cfg, which
// sockets are open for. A listener that keeps its name and shape stays as
// it is and takes the new settings, such as a renewed certificate. One
// that is new, or changed shape, starts on its socket, which it takes
// over from the listener there before, if any, without closing it. A
// listener that is replaced or dropped stops taking connections and
// finishes its calls in the background, as at a stop, and a socket that
// no listener uses any more is closed once it has (Peter, 2026-12-20).
func (p *Proxy) relisten(cfg *config.Config, sockets map[string]*ingress.Socket) {
	old := map[string]*ingress.Listening{}
	for _, li := range p.listeners {
		old[li.Name] = li
	}
	var next, replaced []*ingress.Listening
	for _, c := range cfg.Listeners {
		if li, kept := old[c.Name]; kept && li.Keeps(c) {
			li.Reload(c)
			next = append(next, li)
			delete(old, c.Name)
			continue
		}
		li := p.handler.NewListening(c, sockets[c.URL()].Take(), p.newServer)
		li.Serve(p.handler, p.where)
		p.logger.Info("listener started", "listener", c.Name, "address", li.Addr())
		next = append(next, li)
	}
	for _, li := range old {
		replaced = append(replaced, li)
	}
	var unused []*ingress.Socket
	for address, s := range p.sockets {
		if _, used := sockets[address]; !used {
			unused = append(unused, s)
		}
	}
	p.listeners, p.sockets = next, sockets
	stopAdmin := p.readmin(cfg)
	if len(replaced) == 0 && len(unused) == 0 && stopAdmin == nil {
		return
	}
	p.drain(func(ctx context.Context) {
		for _, li := range replaced {
			if err := li.Shutdown(ctx); err != nil {
				p.logger.Warn("a replaced listener did not finish its calls in time", "listener", li.Name, "error", err.Error())
			}
		}
		if stopAdmin != nil {
			stopAdmin(ctx)
		}
		for _, s := range unused {
			_ = s.Close()
		}
	})
}

// drain runs stop in the background, with drainTimeout to finish; a stop
// of the proxy waits for it.
func (p *Proxy) drain(stop func(context.Context)) {
	p.draining.Add(1)
	// uncaught: it only waits for what a reload replaced to finish.
	go func() {
		defer p.draining.Done()
		ctx, cancel := context.WithTimeout(context.Background(), p.drainTimeout)
		defer cancel()
		stop(ctx)
	}()
}

// readmin moves the admin port to cfg's. With the same address and setup,
// it stays and takes a renewed certificate; otherwise a new admin server
// starts, on the socket of the old one if the address is the same, and
// the old one is returned, to be stopped once it has answered.
func (p *Proxy) readmin(cfg *config.Config) (stopOld func(context.Context)) {
	if adminSetup(cfg) == p.adminShape {
		if p.adminTLS != nil {
			p.adminTLS.Set(cfg.Admin.TLS)
		}
		return nil
	}
	oldServer, oldServed := p.admin, p.adminServed
	p.startAdmin(cfg)
	if cfg.Admin != nil {
		p.logger.Info("admin port started", "address", cfg.Admin.Address)
	}
	if oldServer == nil {
		return nil
	}
	return func(ctx context.Context) {
		_ = oldServer.Shutdown(ctx)
		<-oldServed
	}
}

// adminSetup is what the admin server is built from: its address, whether
// it takes TLS and how, and whether it serves the profile pages.
func adminSetup(cfg *config.Config) string {
	return fmt.Sprintf("%s pprof=%t", adminShape(cfg.Admin), cfg.Pprof)
}

// needRestart names the settings that changed but take effect only on a
// restart: the labels every record is sent with, and the proxy's own
// numbers.
func needRestart(old, cfg *config.Config) []string {
	var changed []string
	if !reflect.DeepEqual(old.Records, cfg.Records) {
		changed = append(changed, "records")
	}
	if !reflect.DeepEqual(old.Telemetry, cfg.Telemetry) {
		changed = append(changed, "telemetry")
	}
	return changed
}

// watched are the files a config's load read, on disk: the config, specs
// and overlays, and the key, certificate and secret files.
func watched(cfg *config.Config) map[string]os.FileInfo {
	files := maps.Clone(cfg.ConfigFiles)
	maps.Copy(files, cfg.LocalFiles)
	return files
}

// stat looks up each file; a file that is missing is kept as nil, so its
// arrival counts as a change.
func stat(files map[string]os.FileInfo) map[string]os.FileInfo {
	seen := make(map[string]os.FileInfo, len(files))
	for path := range files {
		seen[path], _ = os.Stat(path)
	}
	return seen
}

// same tells whether a file is still the same file, as it was: Kubernetes
// swaps a mounted file for a new one, and an editor writes in place.
func same(a, b os.FileInfo) bool {
	return a == nil && b == nil ||
		a != nil && b != nil && os.SameFile(a, b) && a.ModTime().Equal(b.ModTime()) && a.Size() == b.Size()
}

// adminShape is what a reload cannot change on the admin port.
func adminShape(a *proxyconfig.Admin) string {
	if a == nil {
		return ""
	}
	return fmt.Sprintf("%s tls=%t sign=%t", a.URL(), a.TLS != nil, a.TLS != nil && a.TLS.Sign)
}
