package telemetry

import (
	"context"
	"sync/atomic"
	"time"

	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/metric"
	semconv "go.opentelemetry.io/otel/semconv/v1.43.0"
)

// Own are the numbers the proxy keeps about itself, for the telemetry
// exporter: calls in flight, how long calls take, failed TLS setups with
// apps, config reloads and certificates. No number is split by
// integration, vendor, host, URL or route, so they stay few however many
// integrations a proxy serves (Peter, 2026-10-31). Each has a description
// and a unit Grafana can chart; a 1 or 0 gauge has none, so its Prometheus
// name gets no _ratio ending (Peter, 2026-11-01).
type Own struct {
	meter    metric.Meter
	active   metric.Int64UpDownCounter
	duration metric.Float64Histogram
	appTLS   metric.Int64Counter
	dropped  metric.Int64Counter
	caught   metric.Int64Counter
	// waits, unknown and notConfirmed count calls by what the control plane
	// said of their integration ID.
	waits        metric.Int64UpDownCounter
	unknown      metric.Int64Counter
	notConfirmed metric.Int64Counter
	// reloadFailed is 1 while the last reload failed.
	reloadFailed atomic.Int64
	// labels keeps the few label sets of calls, made once each.
	labels KeptLabels
}

// New makes the instruments. Their names, units and ranges are fixed
// and valid, so there is no error to handle.
func New(meter metric.Meter) *Own {
	o := &Own{meter: meter}
	o.active, _ = meter.Int64UpDownCounter("http.server.active_requests", metric.WithUnit("{request}"),
		metric.WithDescription("Calls from apps that the proxy has started and not yet finished. "+
			"A number that keeps growing means calls are stuck, often on a vendor that does not answer."))
	o.duration, _ = meter.Float64Histogram("http.server.request.duration", metric.WithUnit("s"),
		metric.WithDescription("How long each call took, as the app sees it: from when the call reached the proxy "+
			"until the last byte went back to the app. Vendor time included."),
		metric.WithExplicitBucketBoundaries(0.005, 0.01, 0.025, 0.05, 0.075, 0.1, 0.25, 0.5, 0.75, 1, 2.5, 5, 7.5, 10))
	o.appTLS, _ = meter.Int64Counter("hotline.app_tls.failures", metric.WithUnit("{connection}"),
		metric.WithDescription("App connections that failed to set up TLS with the proxy, before any call was made, "+
			"so no record exists for them. error.type says why, such as an app that does not trust the proxy's certificate."))
	o.dropped, _ = meter.Int64Counter("hotline.spec_check.dropped", metric.WithUnit("{check}"),
		metric.WithDescription("Spec checks skipped because the line of checks waiting for a worker was full: "+
			"the oldest waiting checks give way, and their call's record says hotline.schema.skipped=overloaded. "+
			"A growing number means the proxy needs more processor time or a larger specChecks.queueMemory."))
	o.caught, _ = meter.Int64Counter("hotline.panics.caught", metric.WithUnit("{panic}"),
		metric.WithDescription("Panics the proxy caught in work on what an app or a vendor sent, by hotline.panic.place: "+
			"check, record, websocket, transparent or probe. Only that work failed, and the proxy went on; "+
			"a failed check's record says hotline.schema.skipped=check_failed. Any panic is a bug: the log has its stack."))
	o.waits, _ = meter.Int64UpDownCounter("hotline.integration.waiting", metric.WithUnit("{call}"),
		metric.WithDescription("Calls that are over, but whose record waits until the control plane says whose integration ID they have. "+
			"A number that keeps growing means the control plane is away."))
	o.unknown, _ = meter.Int64Counter("hotline.integration.unknown", metric.WithUnit("{call}"),
		metric.WithDescription("Calls with an integration ID that the control plane does not know for this proxy. "+
			"They count as not-passed, and the proxy logs the ID."))
	o.notConfirmed, _ = meter.Int64Counter("hotline.integration.not_confirmed", metric.WithUnit("{call}"),
		metric.WithDescription("Calls whose integration ID the control plane could not confirm in time: too many calls waited, or the proxy stopped first. "+
			"Their records have the integration not-confirmed, with the ID in hotline.integration.sent_id."))
	return o
}

// Caught counts the panics the catcher caught.
func (o *Own) Caught() metric.Int64Counter { return o.caught }

// CheckDropped counts a spec check skipped as overloaded.
func (o *Own) CheckDropped() { o.dropped.Add(context.Background(), 1) }

// Observe sends what the proxy is now: whether the last reload failed, and
// when its certificates expire.
func (o *Own) Observe(certificates func() map[string]time.Time, checkQueue func() (memory int64, waiting int)) {
	failed, _ := o.meter.Int64ObservableGauge("hotline.config.reload_failed",
		metric.WithDescription("1 while the last reload of the config files failed and the proxy still runs "+
			"the config before it, else 0."))
	notAfter, _ := o.meter.Int64ObservableGauge("hotline.certificate.not_after", metric.WithUnit("s"),
		metric.WithDescription("When a certificate of the proxy's own expires, in seconds since 1970, by where it is used: "+
			"apps.tls is the tls certificate of the listener apps, apps.connect the certificate authority of its CONNECT tunnels, "+
			"admin.tls the admin port's. Once it expires, apps stop trusting the proxy."))
	memory, _ := o.meter.Int64ObservableUpDownCounter("hotline.spec_check.queue.memory.usage", metric.WithUnit("By"),
		metric.WithDescription("Memory the bodies of spec checks waiting for a worker hold now. "+
			"It stays at most specChecks.queueMemory: beyond it, the oldest waiting checks are skipped."))
	waiting, _ := o.meter.Int64ObservableUpDownCounter("hotline.spec_check.queue.size", metric.WithUnit("{check}"),
		metric.WithDescription("Spec checks waiting for a worker now. A number that stays high means the checks "+
			"cannot keep up with the calls."))
	_, _ = o.meter.RegisterCallback(func(_ context.Context, ob metric.Observer) error {
		ob.ObserveInt64(failed, o.reloadFailed.Load())
		for use, at := range certificates() {
			ob.ObserveInt64(notAfter, at.Unix(), metric.WithAttributes(attribute.String("hotline.certificate.use", use)))
		}
		held, size := checkQueue()
		ob.ObserveInt64(memory, held)
		ob.ObserveInt64(waiting, int64(size))
		return nil
	}, failed, notAfter, memory, waiting)
}

// Started counts a call in flight, until the returned func is called.
func (o *Own) Started(ingress string) func() {
	labels := metric.WithAttributeSet(o.labels.Set(attribute.String("hotline.ingress", ingress)))
	o.active.Add(context.Background(), 1, labels)
	return func() { o.active.Add(context.Background(), -1, labels) }
}

// Waits counts a call that waits to hear whose it is, until the returned func
// is called.
func (o *Own) Waits() func() {
	o.waits.Add(context.Background(), 1)
	return func() { o.waits.Add(context.Background(), -1) }
}

// Unknown counts a call with an integration ID that the control plane does not
// know.
func (o *Own) Unknown() { o.unknown.Add(context.Background(), 1) }

// NotConfirmed counts a call whose integration ID the control plane could not
// confirm in time.
func (o *Own) NotConfirmed() { o.notConfirmed.Add(context.Background(), 1) }

// MeasureCall measures a finished call's total time from its record, by ingress,
// status code and error type.
func (o *Own) MeasureCall(ctx context.Context, attrs []attribute.KeyValue) {
	// Room for the three on the stack, so the list costs no memory to make.
	labels := make([]attribute.KeyValue, 0, 3)
	var total int64
	for _, kv := range attrs {
		switch kv.Key {
		case semconv.HTTPResponseStatusCodeKey, semconv.ErrorTypeKey, "hotline.ingress":
			labels = append(labels, kv)
		case "hotline.timing.total_us":
			total = kv.Value.AsInt64()
		}
	}
	o.duration.Record(ctx, float64(total)/1e6, metric.WithAttributeSet(o.labels.Set(labels...)))
}

// TLSFailed counts an app connection whose TLS setup failed, inside a
// tunnel or, with no ingress, on the TLS port.
func (o *Own) TLSFailed(errorType string, labels ...attribute.KeyValue) {
	o.appTLS.Add(context.Background(), 1,
		metric.WithAttributes(append(labels, semconv.ErrorTypeKey.String(errorType))...))
}

// Reloaded keeps whether the last reload failed.
func (o *Own) Reloaded(ok bool) {
	failed := int64(1)
	if ok {
		failed = 0
	}
	o.reloadFailed.Store(failed)
}
