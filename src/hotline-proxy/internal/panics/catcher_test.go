package panics_test

import (
	"bytes"
	"context"
	"log/slog"
	"strings"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	"go.opentelemetry.io/otel/attribute"
	sdkmetric "go.opentelemetry.io/otel/sdk/metric"
	"go.opentelemetry.io/otel/sdk/metric/metricdata"

	"hotline-proxy/internal/panics"
)

// The work that reads what an app or a vendor sent runs inside the catcher,
// so a panic in it fails only that work, never the whole proxy (F201,
// Peter, 2026-12-04, Q1 and Q8).
var _ = Describe("A panic catcher", func() {
	sut := catcherSUT{}

	It("runs work that does not panic, and catches nothing", func() {
		sut.forCatcher()
		sut.RunCheck("check")
		Expect(sut.Outcome()).To(Equal("checked"))
		Expect(sut.Caught()).To(BeEmpty())
		Expect(sut.Logged()).To(BeEmpty())
	})

	It("leaves the outcome set before the work when the work panics", func() {
		sut.forCatcher()
		sut.RunPanickingCheck("check")
		Expect(sut.Outcome()).To(Equal("check_failed"))
	})

	It("lets other work go on after a panic", func() {
		sut.forCatcher()
		sut.RunPanickingCheck("check")
		sut.RunCheck("check")
		Expect(sut.Outcome()).To(Equal("checked"))
	})

	It("counts each caught panic by where it happened", func() {
		sut.forCatcher()
		sut.RunPanickingCheck("check")
		sut.RunPanickingCheck("check")
		sut.RunPanickingCheck("websocket")
		Expect(sut.Caught()).To(Equal(map[string]int64{"check": 2, "websocket": 1}))
	})

	It("logs a caught panic once, with its value, its stack and the call's names from its context", func() {
		sut.forCatcher()
		sut.RunPanickingCheckFor("check", "ingress", "forward_proxy", "integration", "checkout")
		Expect(sut.Logged()).To(HaveLen(1))
		line := sut.Logged()[0]
		Expect(line).To(ContainSubstring("level=ERROR"))
		Expect(line).To(ContainSubstring("place=check"))
		Expect(line).To(ContainSubstring(`panic="index out of range"`))
		Expect(line).To(ContainSubstring("catcher_test.go"))
		Expect(line).To(ContainSubstring("ingress=forward_proxy"))
		Expect(line).To(ContainSubstring("integration=checkout"))
	})

	It("closes the connection of work that panics", func() {
		sut.forCatcher()
		sut.RunPanickingConnection("transparent")
		Expect(sut.ConnectionClosed()).To(BeTrue())
		Expect(sut.Caught()).To(Equal(map[string]int64{"transparent": 1}))
	})

	It("leaves the connection of work that ends well to the work", func() {
		sut.forCatcher()
		sut.RunConnection("transparent")
		Expect(sut.ConnectionClosed()).To(BeFalse())
	})
})

// catcherSUT is one catcher, with a log and a counter that keep what they get,
// and work that sets an outcome or uses a connection.
type catcherSUT struct {
	catcher panics.Catcher
	logged  *bytes.Buffer
	reader  *sdkmetric.ManualReader
	outcome string
	conn    *fakeConn
}

// forCatcher is a catcher that logs to a buffer and counts into a meter the
// sut reads.
func (s *catcherSUT) forCatcher() {
	s.logged, s.reader, s.outcome, s.conn = &bytes.Buffer{}, sdkmetric.NewManualReader(), "", &fakeConn{}
	meter := sdkmetric.NewMeterProvider(sdkmetric.WithReader(s.reader)).Meter("test")
	caught, err := meter.Int64Counter("hotline.panics.caught")
	Expect(err).WithOffset(1).NotTo(HaveOccurred())
	s.catcher = panics.Catcher{Logger: slog.New(namesHandler{slog.NewTextHandler(s.logged, nil)}), Caught: caught}
}

// RunCheck runs a check that ends well, after setting its failed outcome.
func (s *catcherSUT) RunCheck(place string) {
	s.outcome = "check_failed"
	s.catcher.Run(context.Background(), place, func() { s.outcome = "checked" })
}

// RunPanickingCheck runs a check that reads past the end of a list.
func (s *catcherSUT) RunPanickingCheck(place string) { s.RunPanickingCheckFor(place) }

// RunPanickingCheckFor runs a check that panics, for a call whose context
// carries the names given.
func (s *catcherSUT) RunPanickingCheckFor(place string, names ...any) {
	s.outcome = "check_failed"
	s.catcher.Run(context.WithValue(context.Background(), namesKey{}, names), place, func() {
		panic("index out of range")
	})
}

// RunConnection runs work on a connection that ends well.
func (s *catcherSUT) RunConnection(place string) {
	s.catcher.RunConn(context.Background(), place, s.conn, func() {})
}

// RunPanickingConnection runs work on a connection that panics.
func (s *catcherSUT) RunPanickingConnection(place string) {
	s.catcher.RunConn(context.Background(), place, s.conn, func() { panic("index out of range") })
}

// Outcome is the outcome the last work left.
func (s *catcherSUT) Outcome() string { return s.outcome }

// ConnectionClosed says whether the catcher closed the connection.
func (s *catcherSUT) ConnectionClosed() bool { return s.conn.closed }

// Caught is the count of caught panics by place.
func (s *catcherSUT) Caught() map[string]int64 {
	var got metricdata.ResourceMetrics
	Expect(s.reader.Collect(context.Background(), &got)).WithOffset(1).To(Succeed())
	counts := map[string]int64{}
	for _, scope := range got.ScopeMetrics {
		for _, m := range scope.Metrics {
			sum, ok := m.Data.(metricdata.Sum[int64])
			if m.Name != "hotline.panics.caught" || !ok {
				continue
			}
			for _, p := range sum.DataPoints {
				place, _ := p.Attributes.Value(attribute.Key("hotline.panic.place"))
				counts[place.AsString()] += p.Value
			}
		}
	}
	return counts
}

// Logged are the lines logged.
func (s *catcherSUT) Logged() []string {
	text := strings.TrimSuffix(s.logged.String(), "\n")
	if text == "" {
		return nil
	}
	return strings.Split(text, "\n")
}

// fakeConn is a connection that only notes that it was closed.
type fakeConn struct{ closed bool }

func (c *fakeConn) Close() error {
	c.closed = true
	return nil
}

// namesKey holds, in a test context, the names a line written with it
// gets; namesHandler adds them, as the proxy's own log handler does.
type namesKey struct{}

type namesHandler struct{ slog.Handler }

func (h namesHandler) Handle(ctx context.Context, r slog.Record) error {
	if names, ok := ctx.Value(namesKey{}).([]any); ok {
		r.Add(names...)
	}
	return h.Handler.Handle(ctx, r)
}
