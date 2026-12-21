package export

import (
	"context"
	"log/slog"
	"sync"
	"sync/atomic"
	"time"

	"go.opentelemetry.io/otel/attribute"
	"google.golang.org/protobuf/proto"

	"hotline-proxy/internal/callmetrics"
	"hotline-proxy/internal/clock"
)

// callMetrics sends one exporter's call metrics, the count and the
// duration of the calls, every interval on the proxy's clock (Peter,
// 2026-12-19). They are not queued: a send that fails is let go and
// counted, and the totals of the next send make up for it.
type callMetrics struct {
	table    *callmetrics.Table
	clock    clock.Clock
	interval time.Duration
	// send posts one written export request.
	send func(ctx context.Context, body []byte) error
	// resource is the exporter's resource, as wire.go writes it.
	resource []byte
	logger   *slog.Logger
	endpoint string
	// counted counts each send in the proxy's own numbers.
	counted func(ctx context.Context, points int, err error)
	// mu makes the sends one at a time, and guards timer and stopped.
	mu      sync.Mutex
	timer   clock.Timer
	stopped bool
	// stopSending ends the timed sends' context, so shutdown never waits
	// for a send past its own time.
	stopSending context.CancelFunc
}

// start waits for the first send.
func (m *callMetrics) start() {
	m.mu.Lock()
	defer m.mu.Unlock()
	var sending context.Context
	sending, m.stopSending = context.WithCancel(context.Background())
	m.timer = m.clock.AfterFunc(m.interval, func() { m.tick(sending) })
}

// tick sends, then waits for the next interval, until shutdown.
func (m *callMetrics) tick(sending context.Context) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.stopped {
		return
	}
	m.sendNow(sending)
	m.timer = m.clock.AfterFunc(m.interval, func() { m.tick(sending) })
}

// shutdown sends what was counted since the last send, within the time
// ctx allows, and sends no more.
func (m *callMetrics) shutdown(ctx context.Context) {
	m.stopSending()
	m.mu.Lock()
	defer m.mu.Unlock()
	m.stopped = true
	m.timer.Stop()
	m.sendNow(ctx)
}

// sendNow sends the table's series, if it has any. The caller holds mu.
func (m *callMetrics) sendNow(ctx context.Context) {
	sent := m.table.Collect(m.clock.Now())
	if len(sent) == 0 {
		return
	}
	items := make([][]byte, len(sent))
	points := 0
	for i, metric := range sent {
		// A message built in memory always marshals.
		items[i], _ = proto.Marshal(metric)
		points += len(metric.GetSum().GetDataPoints()) + len(metric.GetExponentialHistogram().GetDataPoints())
	}
	err := m.send(ctx, appendEntry(nil, m.resource, items...))
	m.counted(ctx, points, err)
	if err != nil {
		m.logger.Warn("could not send the call metrics, they are let go", "exporter", m.endpoint, "error", err.Error())
	}
}

// sendCallMetrics posts call metrics to the exporter's /v1/metrics, with
// its own zipper, as the sends come one at a time.
func sendCallMetrics(t *httpTransport, timeout time.Duration) func(context.Context, []byte) error {
	z := t.newZipper()
	return func(ctx context.Context, body []byte) error {
		return sendWithRetry(ctx, t, callMetricsSignal, z, body, timeout)
	}
}

// countCallMetrics counts the data points of each send in
// hotline.exporter.sent or hotline.exporter.dropped, and keeps whether the
// exporter is up.
func countCallMetrics(stats sendStats, labels attribute.Set, up *atomic.Int64) func(context.Context, int, error) {
	return func(ctx context.Context, points int, err error) {
		measured(ctx, stats.sent, stats.dropped, points, labels, err, up)
	}
}
