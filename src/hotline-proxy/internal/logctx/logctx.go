// Package logctx puts the names of a piece of work on its context, and adds
// them to every log line written with that context. A call's ingress and
// integration ride there, and a probe's endpoint. This is Go's usual way:
// the context carries what belongs to one piece of work, and a log handler
// reads it, so no function passes log fields on by hand (Peter, 2026-12-08,
// Q25, Q31 and Q34: its own package once a second one, probe, adds names).
package logctx

import (
	"context"
	"log/slog"
)

// fieldsKey holds, in a context, the fields its log lines carry.
type fieldsKey struct{}

// With is ctx carrying args, pairs of a name and a value as slog takes
// them, after any fields ctx already carries.
func With(ctx context.Context, args ...any) context.Context {
	held, _ := ctx.Value(fieldsKey{}).([]slog.Attr)
	record := slog.Record{}
	record.Add(args...)
	fields := make([]slog.Attr, 0, len(held)+record.NumAttrs())
	fields = append(fields, held...)
	record.Attrs(func(a slog.Attr) bool {
		fields = append(fields, a)
		return true
	})
	return context.WithValue(ctx, fieldsKey{}, fields)
}

// Handler is a log handler that adds the names a context carries to each
// line written with it, after the line's own, and hands the line to next.
// Proxy wraps its logger with it, so every line written with a call's or a
// probe's context names it.
type Handler struct{ next slog.Handler }

// NewHandler wraps next.
func NewHandler(next slog.Handler) *Handler { return &Handler{next: next} }

func (h *Handler) Enabled(ctx context.Context, level slog.Level) bool {
	return h.next.Enabled(ctx, level)
}

func (h *Handler) Handle(ctx context.Context, r slog.Record) error {
	if fields, _ := ctx.Value(fieldsKey{}).([]slog.Attr); len(fields) > 0 {
		r = r.Clone()
		r.AddAttrs(fields...)
	}
	return h.next.Handle(ctx, r)
}

func (h *Handler) WithAttrs(attrs []slog.Attr) slog.Handler {
	return &Handler{next: h.next.WithAttrs(attrs)}
}

func (h *Handler) WithGroup(name string) slog.Handler {
	return &Handler{next: h.next.WithGroup(name)}
}
