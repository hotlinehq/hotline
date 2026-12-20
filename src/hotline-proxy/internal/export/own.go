package export

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	proxyconfig "hotline-proxy-config"
	"hotline-proxy/internal/onetime"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"go.opentelemetry.io/contrib/instrumentation/runtime"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/exporters/otlp/otlpmetric/otlpmetrichttp"
	"go.opentelemetry.io/otel/metric"
	sdkmetric "go.opentelemetry.io/otel/sdk/metric"
	"go.opentelemetry.io/otel/sdk/metric/metricdata"
	"go.opentelemetry.io/otel/sdk/resource"
)

// Own keeps the numbers the proxy measures about itself, and sends them to
// the telemetry section's collector, and nowhere else. A reload may change
// where they go, how often, the resource they carry and which are left out
// (Peter, 2026-12-20, Q18): one meter provider measures for the proxy's
// whole life, and only what sends its numbers is swapped. Without a
// telemetry section the numbers are measured but not sent, so a section
// added later gets the totals since the start.
type Own struct {
	provider *sdkmetric.MeterProvider
	reader   *sdkmetric.ManualReader
	meter    metric.Meter
	roots    *x509.CertPool
	service  Service
	timing   Timing

	mu sync.Mutex
	// next is the telemetry section a reload asked for, until the loop
	// takes it.
	next *proxyconfig.Telemetry
	// changed tells the loop that next is waiting; it holds one at most.
	changed chan struct{}
	// stop ends the loop, and done is closed once it has ended, with last
	// set to the sender it used last.
	stop *onetime.Event
	done chan struct{}
	last *sender
}

// sender is where the proxy's own numbers go, as one telemetry section
// says.
type sender struct {
	exporter sdkmetric.Exporter
	resource *resource.Resource
	every    time.Duration
	disable  []string
}

// NewOwn starts measuring the proxy's own numbers, with the Go runtime's
// among them, and sends them as t says, if t is set.
func NewOwn(t *proxyconfig.Telemetry, roots *x509.CertPool, service Service, timing Timing) *Own {
	reader := sdkmetric.NewManualReader()
	options := []sdkmetric.Option{sdkmetric.WithReader(reader)}
	// Five of the runtime's numbers are enough (Peter, 2026-11-01), with
	// go.memory.allocated added for the load test (Peter, 2026-11-02).
	for _, name := range []string{"go.memory.allocations", "go.processor.limit", "go.config.gogc"} {
		options = append(options, sdkmetric.WithView(sdkmetric.NewView(
			sdkmetric.Instrument{Name: name},
			sdkmetric.Stream{Aggregation: sdkmetric.AggregationDrop{}})))
	}
	provider := sdkmetric.NewMeterProvider(options...)
	// The runtime's instruments are fixed and valid, so there is no error
	// to handle.
	_ = runtime.Start(runtime.WithMeterProvider(provider))
	o := &Own{
		provider: provider, reader: reader, meter: provider.Meter("hotline-proxy"),
		roots: roots, service: service, timing: timing,
		changed: make(chan struct{}, 1), stop: onetime.NewEvent(), done: make(chan struct{}),
	}
	// uncaught: the loop only reads the proxy's own numbers and sends them.
	go o.run(o.senderFor(t))
	return o
}

// Meter makes the instruments of the proxy's own numbers.
func (o *Own) Meter() metric.Meter {
	return o.meter
}

// Change sends the numbers as t says from now on; with t nil they are no
// longer sent. It does not wait: a send already going finishes first.
func (o *Own) Change(t *proxyconfig.Telemetry) {
	o.mu.Lock()
	o.next = t
	o.mu.Unlock()
	select {
	case o.changed <- struct{}{}:
	default:
	}
}

// Shutdown sends the last numbers, within the time ctx allows.
func (o *Own) Shutdown(ctx context.Context) error {
	// A send of the loop ends at the stop, so the loop ends at once.
	o.stop.Fire()
	<-o.done
	var err error
	if o.last != nil {
		err = errors.Join(o.send(ctx, o.last), o.last.exporter.Shutdown(ctx))
	}
	return errors.Join(err, o.provider.Shutdown(ctx))
}

// run sends the numbers every interval of s, until the proxy stops. A
// change takes the place of s between two sends, and the interval starts
// again.
func (o *Own) run(s *sender) {
	defer close(o.done)
	var ticker *time.Ticker
	var tick <-chan time.Time
	for {
		if s != nil && ticker == nil {
			ticker = time.NewTicker(s.every)
			tick = ticker.C
		}
		select {
		case <-tick:
			if err := o.sendUntilStop(s); err != nil {
				otel.Handle(err)
			}
		case <-o.changed:
			ticker, tick = stopTicker(ticker), nil
			s = o.swap(s)
		case <-o.stop.Fired():
			stopTicker(ticker)
			// A change that came with the stop still counts, so the last
			// numbers go where the config in use says.
			select {
			case <-o.changed:
				s = o.swap(s)
			default:
			}
			o.last = s
			return
		}
	}
}

// swap sends the numbers up to now to the old place, as at a stop, and
// gives the sender of the section a reload asked for.
func (o *Own) swap(s *sender) *sender {
	if s != nil {
		if err := errors.Join(o.sendUntilStop(s), s.exporter.Shutdown(context.Background())); err != nil {
			otel.Handle(err)
		}
	}
	o.mu.Lock()
	next := o.next
	o.mu.Unlock()
	return o.senderFor(next)
}

// stopTicker stops a ticker, if there is one.
func stopTicker(t *time.Ticker) *time.Ticker {
	if t != nil {
		t.Stop()
	}
	return nil
}

// senderFor makes the sender of a telemetry section; with none there is
// none.
func (o *Own) senderFor(t *proxyconfig.Telemetry) *sender {
	if t == nil {
		return nil
	}
	return &sender{
		exporter: httpMetrics(t.Exporter, tlsFor(t.Exporter, o.roots), o.timing),
		// The resource of OTEL_RESOURCE_ATTRIBUTES, as the SDK's own gave
		// before; the config's labels win.
		resource: mergedResource(o.service, t.Exporter.Resource),
		every:    t.MetricInterval,
		disable:  t.Disable,
	}
}

// mergedResource is the resource of the environment with the proxy's own
// on top. The two have no schema, so merging cannot fail.
func mergedResource(service Service, labels map[string]string) *resource.Resource {
	merged, _ := resource.Merge(resource.Environment(), describe(service, labels))
	return merged
}

// sendUntilStop sends, and gives up when the proxy stops: the last send
// of Shutdown carries the same totals.
func (o *Own) sendUntilStop(s *sender) error {
	ctx, cancel := context.WithCancel(context.Background())
	defer o.stop.AfterFire(cancel)()
	defer cancel()
	return o.send(ctx, s)
}

// send reads every number and sends those s does not leave out, as running
// totals since the start.
func (o *Own) send(ctx context.Context, s *sender) error {
	var numbers metricdata.ResourceMetrics
	// Reading fails only when ctx ends, and then so does the send.
	_ = o.reader.Collect(ctx, &numbers)
	numbers.Resource = s.resource
	for i := range numbers.ScopeMetrics {
		numbers.ScopeMetrics[i].Metrics = slices.DeleteFunc(numbers.ScopeMetrics[i].Metrics, func(m metricdata.Metrics) bool {
			return slices.ContainsFunc(s.disable, func(name string) bool { return proxyconfig.Matches(name, m.Name) })
		})
	}
	return s.exporter.Export(ctx, &numbers)
}

// exporterTLS trusts roots and the exporter's own certificate authorities, and shows
// its client certificate, if any.
func exporterTLS(e proxyconfig.Exporter, roots *x509.CertPool) *tls.Config {
	pool := roots.Clone()
	pool.AppendCertsFromPEM(e.CAs)
	c := &tls.Config{RootCAs: pool, MinVersion: tls.VersionTLS12}
	if e.Certificate != nil {
		c.Certificates = []tls.Certificate{*e.Certificate}
	}
	return c
}

// sendStats are the instruments that count what each exporter's queues
// and senders did.
type sendStats struct {
	sent    metric.Int64Counter
	dropped metric.Int64Counter
}

// newSendStats makes the counters. Their names and units are fixed and
// valid, so there is no error to handle.
func newSendStats(meter metric.Meter) sendStats {
	var s sendStats
	s.sent, _ = meter.Int64Counter("hotline.exporter.sent", metric.WithUnit("{item}"),
		metric.WithDescription("Records, spans or counts delivered to this exporter."))
	s.dropped, _ = meter.Int64Counter("hotline.exporter.dropped", metric.WithUnit("{item}"),
		metric.WithDescription("Records, spans or counts lost on the way to this exporter: queue_full when the queue "+
			"overflowed, send_failed when the receiver refused the send or could not be reached."))
	return s
}

// observeExporters sends, for every exporter, how many items wait in
// its queues and whether its last send worked, until the registration it
// gives is undone.
func observeExporters(meter metric.Meter, exporters []exporter, files []fileExporter) metric.Registration {
	size, _ := meter.Int64ObservableUpDownCounter("hotline.exporter.queue.size", metric.WithUnit("{item}"),
		metric.WithDescription("Records or spans waiting to be sent to this exporter. "+
			"A queue that keeps growing will soon drop items."))
	up, _ := meter.Int64ObservableGauge("hotline.exporter.up",
		metric.WithDescription("1 while sends to this exporter work, 0 from the first failed send until one works again."))
	age, _ := meter.Float64ObservableGauge("hotline.exporter.queue.oldest.age", metric.WithUnit("s"),
		metric.WithDescription("How long the oldest item waiting for this exporter, in memory or on disk, has waited; 0 when none waits."))
	disk, _ := meter.Int64ObservableUpDownCounter("hotline.exporter.queue.disk.usage", metric.WithUnit("By"),
		metric.WithDescription("Bytes the disk queue's files of this exporter take, for exporters with a queueFolder."))
	observe := func(o metric.Observer, q *Queue) {
		labels := metric.WithAttributeSet(q.labels)
		waiting, _ := q.fill()
		o.ObserveInt64(size, int64(waiting), labels)
		waited := 0.0
		if oldest := q.oldest(); !oldest.IsZero() {
			waited = time.Since(oldest).Seconds()
		}
		o.ObserveFloat64(age, waited, labels)
		if q.disk != nil {
			bytes := q.disk.fileBytes()
			o.ObserveInt64(disk, bytes, labels)
		}
	}
	// The instruments are this meter's own, so the callback is taken.
	observing, _ := meter.RegisterCallback(func(_ context.Context, o metric.Observer) error {
		for _, d := range exporters {
			for _, q := range []*Queue{d.queue, d.spans} {
				if q != nil {
					observe(o, q)
				}
			}
			o.ObserveInt64(up, d.up.Load(), metric.WithAttributeSet(d.place))
		}
		for _, f := range files {
			observe(o, f.queue)
			o.ObserveInt64(up, f.up.Load(), metric.WithAttributeSet(f.place))
		}
		return nil
	}, size, up, age, disk)
	return observing
}

// exporterLabel names an exporter by its endpoint, as the config writes
// it.
func exporterLabel(e proxyconfig.Exporter) attribute.KeyValue {
	return attribute.String("hotline.exporter", e.Endpoint)
}

// signalLabels names an exporter and what it sends: record or span.
func signalLabels(e proxyconfig.Exporter, what string) attribute.Set {
	return attribute.NewSet(exporterLabel(e), attribute.String("hotline.signal", what))
}

// dropReason adds why items were dropped to an exporter's labels.
func dropReason(set attribute.Set, reason string) metric.MeasurementOption {
	return metric.WithAttributes(append(set.ToSlice(), attribute.String("hotline.drop.reason", reason))...)
}

// measured counts n sent or lost, and keeps the state of the exporter.
func measured(ctx context.Context, sent, dropped metric.Int64Counter, n int, set attribute.Set, err error, up *atomic.Int64) {
	if err != nil {
		up.Store(0)
		dropped.Add(ctx, int64(n), dropReason(set, "send_failed"))
		return
	}
	up.Store(1)
	sent.Add(ctx, int64(n), metric.WithAttributeSet(set))
}

// httpMetrics sends metrics over HTTP as protobuf, to /v1/metrics after the
// endpoint's own path.
func httpMetrics(e proxyconfig.Exporter, tlsConfig *tls.Config, timing Timing) sdkmetric.Exporter {
	base := strings.TrimSuffix(e.URL.Path, "/")
	compression := otlpmetrichttp.NoCompression
	if e.Gzip {
		compression = otlpmetrichttp.GzipCompression
	}
	options := []otlpmetrichttp.Option{
		otlpmetrichttp.WithEndpoint(e.URL.Host),
		otlpmetrichttp.WithURLPath(base + "/v1/metrics"),
		otlpmetrichttp.WithHeaders(e.Headers),
		otlpmetrichttp.WithCompression(compression),
		otlpmetrichttp.WithTimeout(timing.Timeout),
		otlpmetrichttp.WithRetry(otlpmetrichttp.RetryConfig{Enabled: true, InitialInterval: retryFirst, MaxInterval: retryMost, MaxElapsedTime: timing.Timeout}),
		otlpmetrichttp.WithTLSClientConfig(tlsConfig),
	}
	if tlsConfig == nil {
		options = append(options, otlpmetrichttp.WithInsecure())
	}
	if e.H2C {
		// The library's own client cannot speak h2c.
		// The own numbers always go over the real network.
		options = append(options, otlpmetrichttp.WithHTTPClient(httpClient(e, tlsConfig, nil)))
	}
	metrics, _ := otlpmetrichttp.New(context.Background(), options...)
	return metrics
}
