// Package panics runs the proxy's work on what an app or a vendor sent, so
// that a panic in it fails only that work, never the whole proxy. Before
// it, one body that made the spec check read past the end of a list
// stopped the proxy, and every app's traffic with it (F201, Peter,
// 2026-12-04, Q1). A caught panic is logged and counted, nothing more: it
// doesn't change readiness, so bad bodies sent again and again can't keep
// the proxy out of service (Q8).
//
// The work's owner sets the work's failed outcome before it starts, and the
// work replaces it once it ends, so the owner needs no code that only a
// panic would run, which no test could reach.
package panics

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"runtime/debug"

	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/metric"
)

// Catcher catches a panic in the work it runs.
type Catcher struct {
	Logger *slog.Logger
	// Caught counts each caught panic, by hotline.panic.place.
	Caught metric.Int64Counter
}

// Run runs work. When work panics, the panic is logged once with its
// value, its stack and about (pairs of names and values, such as the
// ingress and the integration, never a body), and counted by place. Run
// then returns as if work had.
func (c Catcher) Run(place string, about []any, work func()) {
	c.RunConn(place, about, nil, work)
}

// RunConn is Run for work that owns conn, which it closes when work
// panics, so the other side isn't left waiting.
func (c Catcher) RunConn(place string, about []any, conn io.Closer, work func()) {
	defer func() {
		caught := recover()
		if caught == nil {
			return
		}
		args := append([]any{"place", place, "panic", fmt.Sprint(caught), "stack", string(debug.Stack())}, about...)
		c.Logger.Error("caught a panic: only this work failed, and the proxy goes on", args...)
		c.Caught.Add(context.Background(), 1, metric.WithAttributes(attribute.String("hotline.panic.place", place)))
		if conn != nil {
			_ = conn.Close()
		}
	}()
	work()
}
