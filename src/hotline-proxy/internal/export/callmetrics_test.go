package export_test

import (
	"context"
	proxyconfig "hotline-proxy-config"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"sync/atomic"
	"time"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/metric/noop"

	"hotline-proxy/internal/evidence"
	"hotline-proxy/internal/export"
)

var _ = Describe("Stopping while call metrics are being sent", func() {
	It("does not wait for a send to a collector that does not answer past the stop's time", func() {
		sut := forCallMetricsToAStalledCollector()
		sut.CallAndStartASend()
		Expect(sut.StopTakes(100 * time.Millisecond)).To(BeNumerically("<", 2*time.Second))
	})

	It("sends nothing more when a minute's wait ends after the stop", func() {
		sut := forCallMetricsToAStalledCollector()
		sut.StopTakes(100 * time.Millisecond)
		Expect(sut.SendsWhenTheFirstWaitEnds()).To(BeZero())
	})
})

// callMetricsSUT is one exporter of call metrics only, whose collector
// holds every send until the send gives up.
type callMetricsSUT struct {
	exporters *export.Exporters
	clock     *waitsClock
	sends     atomic.Int64
}

func forCallMetricsToAStalledCollector() *callMetricsSUT {
	s := &callMetricsSUT{clock: &waitsClock{}}
	release := make(chan struct{})
	collector := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		s.sends.Add(1)
		select {
		case <-r.Context().Done():
		case <-release:
		}
	}))
	// Cleanups run last first: the held sends go, then the collector stops.
	DeferCleanup(collector.Close)
	DeferCleanup(func() { close(release) })
	u, err := url.Parse(collector.URL)
	Expect(err).WithOffset(1).NotTo(HaveOccurred())
	s.exporters, err = export.New(export.Setup{
		OTLP: []proxyconfig.Exporter{{
			Endpoint: collector.URL, URL: u, QueueSize: 1,
			CallMetrics: &proxyconfig.CallMetrics{Interval: time.Minute, DropIdleAfter: 10 * time.Minute, MaxSeries: 10},
		}},
		// A send may take 10 seconds, as in the proxy.
		Timing: export.Timing{Timeout: 10 * time.Second}, Clock: s.clock,
		Logger: slog.New(slog.DiscardHandler), Meter: noop.NewMeterProvider().Meter("test"),
	})
	Expect(err).WithOffset(1).NotTo(HaveOccurred())
	return s
}

// CallAndStartASend counts one call, then starts the minute's send and
// waits until the collector holds it.
func (s *callMetricsSUT) CallAndStartASend() {
	s.exporters.Call(context.Background(), evidence.Call{
		Observed: time.Now(), Attrs: []attribute.KeyValue{attribute.String("server.address", "api.stripe.com")},
	})
	s.clock.endFirstWait()
	Eventually(s.sends.Load).WithOffset(1).Should(BeNumerically(">", 0))
}

// StopTakes is how long a stop given within takes.
func (s *callMetricsSUT) StopTakes(within time.Duration) time.Duration {
	ctx, cancel := context.WithTimeout(context.Background(), within)
	defer cancel()
	start := time.Now()
	_ = s.exporters.Shutdown(ctx)
	return time.Since(start)
}

// SendsWhenTheFirstWaitEnds is how many sends reach the collector when the
// first minute's wait ends now.
func (s *callMetricsSUT) SendsWhenTheFirstWaitEnds() int64 {
	before := s.sends.Load()
	s.clock.endFirstWaitHere()
	return s.sends.Load() - before
}
