package export_test

import (
	"context"
	proxyconfig "hotline-proxy-config"
	"net/http"
	"net/http/httptest"
	"net/url"
	"sync/atomic"
	"time"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	"hotline-proxy/internal/export"
)

var _ = Describe("the proxy's own numbers", func() {
	// A reload and a stop may come at the same moment. The loop that sends
	// the numbers then sees both at once, and must not stop on the old
	// section (code review, 2026-12-20).
	It("go where a change that comes with the stop says", func() {
		sut := forOwn()
		defer sut.Close()
		for range 50 {
			Expect(sut.changeThenStop()).To(BeTrue(), "the last numbers did not go to the new section")
		}
	})

	It("keep going out after the collector refuses a send", func() {
		sut := forOwn().refusing()
		defer sut.Close()
		own := sut.sendingEvery(10 * time.Millisecond)
		Eventually(sut.sends.Load).Should(BeNumerically(">=", 3))
		Expect(own.Shutdown(context.Background())).NotTo(Succeed())
	})

	It("move to the newest of changes that come quickly, also away from a collector that refuses", func() {
		old, newest := forOwn().refusing(), forOwn()
		defer old.Close()
		defer newest.Close()
		for range 50 {
			own := old.sendingEvery(time.Minute)
			for range 3 {
				own.Change(newest.section(time.Minute))
			}
			Expect(own.Shutdown(context.Background())).To(Succeed())
		}
		Expect(newest.sends.Load()).To(BeNumerically(">=", 50))
	})
})

// ownSUT is the pipeline of the proxy's own numbers, sending to a collector
// that counts what it gets.
type ownSUT struct {
	collector *httptest.Server
	sends     atomic.Int64
	// refuses answers every send with 400, which is not tried again.
	refuses atomic.Bool
}

func forOwn() *ownSUT {
	sut := &ownSUT{}
	sut.collector = httptest.NewServer(http.HandlerFunc(func(rw http.ResponseWriter, _ *http.Request) {
		sut.sends.Add(1)
		if sut.refuses.Load() {
			rw.WriteHeader(http.StatusBadRequest)
			return
		}
		rw.WriteHeader(http.StatusOK)
	}))
	return sut
}

// changeThenStop starts with no telemetry section, adds one and stops at
// once, and says whether the collector got the last numbers.
func (s *ownSUT) changeThenStop() bool {
	before := s.sends.Load()
	own := export.NewOwn(nil, nil, export.Service{}, export.Timing{Timeout: 5 * time.Second}, export.SystemProcessorTime)
	// A minute, so only the stop sends.
	own.Change(s.section(time.Minute))
	Expect(own.Shutdown(context.Background())).To(Succeed())
	return s.sends.Load() > before
}

// refusing makes the collector refuse every send.
func (s *ownSUT) refusing() *ownSUT {
	s.refuses.Store(true)
	return s
}

// sendingEvery starts the pipeline with a section for this collector.
func (s *ownSUT) sendingEvery(every time.Duration) *export.Own {
	return export.NewOwn(s.section(every), nil, export.Service{}, export.Timing{Timeout: 5 * time.Second}, export.SystemProcessorTime)
}

// section is a telemetry section that sends to this collector.
func (s *ownSUT) section(every time.Duration) *proxyconfig.Telemetry {
	endpoint, err := url.Parse(s.collector.URL)
	Expect(err).NotTo(HaveOccurred())
	return &proxyconfig.Telemetry{Exporter: proxyconfig.Exporter{Endpoint: s.collector.URL, URL: endpoint}, MetricInterval: every}
}

// Close stops the collector.
func (s *ownSUT) Close() { s.collector.Close() }
