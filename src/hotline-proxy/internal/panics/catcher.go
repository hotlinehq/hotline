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
// value and its stack, written with ctx so the line carries the names on
// it (a call's ingress and integration, a probe's endpoint, never a body),
// and counted by place. Run then returns as if work had.
func (c Catcher) Run(ctx context.Context, place string, work func()) {
	c.RunConn(ctx, place, nil, work)
}

// RunConn is Run for work that owns conn, which it closes when work
// panics, so the other side isn't left waiting.
func (c Catcher) RunConn(ctx context.Context, place string, conn io.Closer, work func()) {
	defer func() {
		caught := recover()
		if caught == nil {
			return
		}
		c.Logger.ErrorContext(ctx, "caught a panic: only this work failed, and the proxy goes on",
			"place", place, "panic", fmt.Sprint(caught), "stack", string(debug.Stack()))
		c.Caught.Add(ctx, 1, metric.WithAttributes(attribute.String("hotline.panic.place", place)))
		if conn != nil {
			_ = conn.Close()
		}
	}()
	work()
}
