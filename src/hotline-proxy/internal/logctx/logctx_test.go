package logctx_test

import (
	"bytes"
	"context"
	"log/slog"
	"strings"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	"hotline-proxy/internal/logctx"
)

// The names of a piece of work, such as a call's ingress and integration or
// a probe's endpoint, ride on its context, and every log line written with
// that context carries them, so no function passes them by hand (Peter,
// 2026-12-08, Q25, Q31 and Q34).
var _ = Describe("Log fields on a context", func() {
	sut := logSUT{}

	It("adds the context's fields to a line written with it", func() {
		sut.forLogger()
		sut.LogWith(logctx.With(context.Background(), "ingress", "connect", "integration", "shop"))
		Expect(sut.Lines()).To(ConsistOf(`level=INFO msg=hello ingress=connect integration=shop`))
	})

	It("adds nothing to a line written with a context that has no fields", func() {
		sut.forLogger()
		sut.LogWith(context.Background())
		Expect(sut.Lines()).To(ConsistOf(`level=INFO msg=hello`))
	})

	It("keeps the fields of the context it adds to", func() {
		sut.forLogger()
		outer := logctx.With(context.Background(), "ingress", "transparent")
		sut.LogWith(logctx.With(outer, "integration", "shop"))
		sut.LogWith(outer)
		Expect(sut.Lines()).To(Equal([]string{
			`level=INFO msg=hello ingress=transparent integration=shop`,
			`level=INFO msg=hello ingress=transparent`,
		}))
	})

	It("adds the fields to a logger made with fields of its own", func() {
		sut.forLoggerWithFields("place", "check")
		sut.LogWith(logctx.With(context.Background(), "ingress", "connect"))
		Expect(sut.Lines()).To(ConsistOf(`level=INFO msg=hello place=check ingress=connect`))
	})

	It("adds the fields inside a group the logger opened", func() {
		sut.forLoggerInGroup("call")
		sut.LogWith(logctx.With(context.Background(), "ingress", "connect"))
		Expect(sut.Lines()).To(ConsistOf(`level=INFO msg=hello call.ingress=connect`))
	})

	It("writes no line below the logger's level", func() {
		sut.forLogger()
		sut.DebugWith(logctx.With(context.Background(), "ingress", "connect"))
		Expect(sut.Lines()).To(BeEmpty())
	})
})

// logSUT is a logger whose handler reads the fields on a context, writing
// text lines without a time to a buffer.
type logSUT struct {
	logger *slog.Logger
	out    *bytes.Buffer
}

// forLogger is a logger at the info level.
func (s *logSUT) forLogger() {
	s.out = &bytes.Buffer{}
	text := slog.NewTextHandler(s.out, &slog.HandlerOptions{ReplaceAttr: func(groups []string, a slog.Attr) slog.Attr {
		if len(groups) == 0 && a.Key == slog.TimeKey {
			return slog.Attr{}
		}
		return a
	}})
	s.logger = slog.New(logctx.NewHandler(text))
}

// forLoggerWithFields is a logger made with fields of its own.
func (s *logSUT) forLoggerWithFields(args ...any) {
	s.forLogger()
	s.logger = s.logger.With(args...)
}

// forLoggerInGroup is a logger that puts its fields in a group.
func (s *logSUT) forLoggerInGroup(name string) {
	s.forLogger()
	s.logger = s.logger.WithGroup(name)
}

// LogWith writes "hello" at the info level with ctx.
func (s *logSUT) LogWith(ctx context.Context) { s.logger.InfoContext(ctx, "hello") }

// DebugWith writes "hello" at the debug level with ctx.
func (s *logSUT) DebugWith(ctx context.Context) { s.logger.DebugContext(ctx, "hello") }

// Lines are the lines written.
func (s *logSUT) Lines() []string {
	text := strings.TrimSuffix(s.out.String(), "\n")
	if text == "" {
		return nil
	}
	return strings.Split(text, "\n")
}
