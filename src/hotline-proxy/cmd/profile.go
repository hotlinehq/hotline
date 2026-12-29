package main

import (
	"context"
	"expvar"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"net/http/pprof"
	"runtime"
	"time"
)

// serveProfilePages serves Go's profile pages at address, for the program's
// whole life: /debug/pprof/ shows where processor time and memory go, and
// /debug/vars the exact total of bytes handed out. Only the command line
// turns them on, never a config, and the person who starts the proxy picks
// who can reach them: they have no password (Peter, 2026-12-29, proxy health
// Q101). An empty address serves nothing.
func serveProfilePages(address string, logger *slog.Logger) error {
	if address == "" {
		return nil
	}
	l, err := (&net.ListenConfig{}).Listen(context.Background(), "tcp", address)
	if err != nil {
		return fmt.Errorf("the profile pages cannot be served at %s: %w", address, err)
	}
	// One wait on a lock in 100 is sampled, so the mutex page shows which
	// locks calls wait on.
	runtime.SetMutexProfileFraction(100)
	mux := http.NewServeMux()
	mux.HandleFunc("GET /debug/pprof/", pprof.Index)
	mux.HandleFunc("GET /debug/pprof/profile", pprof.Profile)
	mux.HandleFunc("GET /debug/pprof/symbol", pprof.Symbol)
	mux.HandleFunc("GET /debug/pprof/trace", pprof.Trace)
	mux.Handle("GET /debug/vars", expvar.Handler())
	server := &http.Server{Handler: mux, ReadHeaderTimeout: 5 * time.Second}
	logger.Warn("Go's profile pages are served at "+l.Addr().String()+", with no password: keep that address private", "address", l.Addr().String())
	// uncaught: the server's own loop, which catches a panic in a call. It
	// ends with the program.
	go func() { _ = server.Serve(l) }()
	return nil
}
