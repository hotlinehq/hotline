package proxy

import (
	"context"
	"errors"
	"fmt"
	"log"
	"log/slog"
	"net"
	"net/http"
	"sync/atomic"
	"time"

	proxyconfig "hotline-proxy-config"
	"hotline-proxy/internal/ingress"
)

// Health answers the health checks on the admin port, for the program's
// whole life: before the first config, across every reload and through the
// stop. Only the command line sets the admin port, never a config, and it
// is plain HTTP (Peter, 2026-12-30). /livez says the program is alive while
// it answers at all. /readyz says it takes calls: not before a proxy runs,
// nor while its config has no listeners, nor once it starts to stop.
// Nothing else is served there, and nothing there is recorded.
type Health struct {
	server *http.Server
	served chan struct{}
	// proxy is the proxy the checks answer for, nil until one runs.
	proxy atomic.Pointer[Proxy]
}

// ServeHealth opens the admin port at address, written tcp://host:port or
// unix://path as a listener's address is, and answers the health checks
// there. An empty address serves nothing, and gives a nil Health.
func ServeHealth(ctx context.Context, address string, lookupEnv func(string) (string, bool), logger *slog.Logger) (*Health, error) {
	if address == "" {
		return nil, nil //nolint:nilnil // no address, no health checks: not an error
	}
	network, at, err := proxyconfig.ListenAddress(adminFlag, address, lookupEnv)
	if err != nil {
		return nil, err
	}
	l, err := ingress.OpenListener(ctx, &net.ListenConfig{}, &proxyconfig.Listener{Name: "admin", Network: network, Address: at})
	if err != nil {
		return nil, fmt.Errorf("the admin port cannot be opened at %s: %w", address, err)
	}
	h := &Health{served: make(chan struct{})}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /livez", func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte("ok\n"))
	})
	mux.HandleFunc("GET /readyz", func(w http.ResponseWriter, _ *http.Request) {
		if err := h.proxy.Load().notReady(); err != nil {
			http.Error(w, "not ready: "+err.Error(), http.StatusServiceUnavailable)
			return
		}
		_, _ = w.Write([]byte("ok\n"))
	})
	h.server = &http.Server{
		Handler:           mux,
		ReadHeaderTimeout: 5 * time.Second,
		ErrorLog:          log.New(ingress.ServerLog{Logger: logger}, "", 0),
	}
	logger.Info("admin port started", "address", l.Addr().String())
	// uncaught: the server's loop, which catches a panic in a call.
	go func() {
		defer close(h.served)
		_ = h.server.Serve(l)
	}()
	return h, nil
}

// CheckAdminAddress says what is wrong with an admin address, nil when
// nothing is. An empty one, which serves nothing, is right.
func CheckAdminAddress(address string, lookupEnv func(string) (string, bool)) error {
	if address == "" {
		return nil
	}
	_, _, err := proxyconfig.ListenAddress(adminFlag, address, lookupEnv)
	return err
}

// adminFlag is the flag that sets the admin port, as errors name it.
const adminFlag = "--admin-address"

// Watch makes the checks answer for p from now on.
func (h *Health) Watch(p *Proxy) {
	if h != nil {
		h.proxy.Store(p)
	}
}

// Close closes the admin port at once: a check cut short is asked again.
func (h *Health) Close() {
	if h != nil {
		_ = h.server.Close()
		<-h.served
	}
}

// notReady says why p should get no calls, nil when it should.
func (p *Proxy) notReady() error {
	switch {
	case p == nil:
		return errNoConfig
	case p.stopping.Load():
		return errStopping
	case p.config.Load().Idle():
		return errIdle
	}
	return nil
}

var (
	errNoConfig = errors.New("no config is in use yet")
	errStopping = errors.New("stopping")
	errIdle     = errors.New("the config has no listeners")
)
