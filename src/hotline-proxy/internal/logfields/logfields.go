// Package logfields carries a call's names, such as its ingress and its
// integration, on the call's context, and adds them to every log line
// written with that context. This is Go's usual way: the context carries
// what belongs to one call, and a log handler reads it, so no function
// passes log fields on by hand (Peter, 2026-12-08, Q25 and Q31).
package logfields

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

// Handler is a log handler that adds the fields of the context each line
// is written with, after the line's own, and hands the line to next.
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
