package probe_test

import (
	"bytes"
	"context"
	"log/slog"
	"net"
	"net/netip"
	"sync"
	"time"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	"go.opentelemetry.io/otel/metric/noop"
	"go.opentelemetry.io/otel/trace"

	"hotline-proxy/internal/clock"
	"hotline-proxy/internal/config"
	"hotline-proxy/internal/evidence"
	"hotline-proxy/internal/logctx"
	"hotline-proxy/internal/panics"
	"hotline-proxy/internal/probe"
)

// A probe puts the endpoint it probes on its context, so a line written
// while it runs, such as a caught panic, says which endpoint it was
// (Peter, 2026-12-08, Q34).
var _ = Describe("A probe's log names", func() {
	sut := probeNamesSUT{}

	It("names the endpoint in the line of a probe that panicked", func() {
		sut.forProbesWhoseLookupPanics()
		sut.CallFailedToConnect("api.shop.example:443")
		Eventually(sut.Logged).Should(ContainSubstring("endpoint=api.shop.example:443"))
		Expect(sut.Logged()).To(ContainSubstring("place=probe"))
	})
})

// probeNamesSUT is the probes of one proxy, with a network whose name
// lookup panics and a catcher that logs to a buffer through the log
// context handler.
type probeNamesSUT struct {
	probes *probe.Probes
	logged *safeBuffer
}

// forProbesWhoseLookupPanics builds the probes. They stop when the test
// ends.
func (s *probeNamesSUT) forProbesWhoseLookupPanics() {
	s.logged = &safeBuffer{}
	caught, err := noop.NewMeterProvider().Meter("test").Int64Counter("caught")
	Expect(err).WithOffset(1).NotTo(HaveOccurred())
	catcher := panics.Catcher{Logger: slog.New(logctx.NewHandler(slog.NewTextHandler(s.logged, nil))), Caught: caught}
	cfg := &config.Config{}
	s.probes = probe.New(realClock{}, panickingNetwork{}, nil, nil, func() *config.Config { return cfg }, noRecorder{}, func(netip.Addr) bool { return false }, catcher)
	DeferCleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), time.Second)
		defer cancel()
		s.probes.Stop(ctx)
	})
}

// CallFailedToConnect tells the probes a call to endpoint could not
// connect, which starts a probe.
func (s *probeNamesSUT) CallFailedToConnect(endpoint string) {
	s.probes.NoteCall(endpoint, true, false, "connection_refused", "", trace.SpanContext{})
}

// Logged is what the catcher logged so far.
func (s *probeNamesSUT) Logged() string { return s.logged.String() }

// realClock is the time as it passes.
type realClock struct{}

func (realClock) Now() time.Time { return time.Now() }

func (realClock) AfterFunc(d time.Duration, f func()) clock.Timer { return time.AfterFunc(d, f) }

// panickingNetwork panics on any lookup or dial.
type panickingNetwork struct{}

func (panickingNetwork) LookupNetIP(context.Context, string, string) ([]netip.Addr, error) {
	panic("lookup broke")
}

func (panickingNetwork) DialContext(context.Context, string, string) (net.Conn, error) {
	panic("dial broke")
}

// noRecorder records nothing.
type noRecorder struct{}

func (noRecorder) Record(context.Context, *config.Config, string, evidence.Call, *evidence.CertificateChain) string {
	return ""
}

// safeBuffer is a buffer that the probe's worker writes and the test reads
// at the same time.
type safeBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *safeBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *safeBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}
