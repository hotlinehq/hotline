package ingress

// A call's names, its ingress and its integration, ride on its context,
// and every log line written with that context carries them. This is Go's
// usual way: the context carries what belongs to one call, and a log
// handler reads it, so no function passes log fields on by hand (Peter,
// 2026-12-08, Q25, Q31 and Q33: here, with callNames, its only user).

import (
	"context"
	"log/slog"
)

// logFieldsKey holds, in a context, the fields its log lines carry.
type logFieldsKey struct{}

// withLogFields is ctx carrying args, pairs of a name and a value as
// slog takes them, after any fields ctx already carries.
func withLogFields(ctx context.Context, args ...any) context.Context {
	held, _ := ctx.Value(logFieldsKey{}).([]slog.Attr)
	record := slog.Record{}
	record.Add(args...)
	fields := make([]slog.Attr, 0, len(held)+record.NumAttrs())
	fields = append(fields, held...)
	record.Attrs(func(a slog.Attr) bool {
		fields = append(fields, a)
		return true
	})
	return context.WithValue(ctx, logFieldsKey{}, fields)
}

// LogHandler is a log handler that adds the names a call's context
// carries to each line written with it, after the line's own, and hands
// the line to next. Proxy wraps its logger with it, so every line written
// with a call's context names the call.
type LogHandler struct{ next slog.Handler }

// NewLogHandler wraps next.
func NewLogHandler(next slog.Handler) *LogHandler { return &LogHandler{next: next} }

func (h *LogHandler) Enabled(ctx context.Context, level slog.Level) bool {
	return h.next.Enabled(ctx, level)
}

func (h *LogHandler) Handle(ctx context.Context, r slog.Record) error {
	if fields, _ := ctx.Value(logFieldsKey{}).([]slog.Attr); len(fields) > 0 {
		r = r.Clone()
		r.AddAttrs(fields...)
	}
	return h.next.Handle(ctx, r)
}

func (h *LogHandler) WithAttrs(attrs []slog.Attr) slog.Handler {
	return &LogHandler{next: h.next.WithAttrs(attrs)}
}

func (h *LogHandler) WithGroup(name string) slog.Handler {
	return &LogHandler{next: h.next.WithGroup(name)}
}
