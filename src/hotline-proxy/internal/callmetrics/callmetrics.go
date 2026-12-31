// Package callmetrics counts the proxy's calls to vendors as two
// OpenTelemetry metrics, for one exporter (Peter, 2026-12-19):
//
//   - http.client.requests, a counter of calls by integration, host,
//     route, method, status and error;
//   - http.client.request.duration, an exponential histogram of how long
//     calls took, in seconds, by integration, host, route, method and
//     ingress.
//
// A record that has no host or route is counted without it. A series, one
// set of attributes of one metric, that gets no call for a while is
// forgotten; past a set number of series, new ones go into one overflow
// series. Requirements: control-plane/proxy-call-metrics/requirements.md
// in the project files.
package callmetrics

import (
	"slices"
	"sync"
	"time"

	"go.opentelemetry.io/otel/attribute"
	semconv "go.opentelemetry.io/otel/semconv/v1.43.0"
	"go.opentelemetry.io/otel/trace"
	common "go.opentelemetry.io/proto/slim/otlp/common/v1"
	metrics "go.opentelemetry.io/proto/slim/otlp/metrics/v1"

	"hotline-proxy/internal/exponential"
	"hotline-proxy/internal/fits"
)

// The two metrics' names. The convention has the histogram; it has no
// call counter, so that name is the proxy's own (Peter, 2026-12-19, Q7).
const (
	RequestsName = "http.client.requests"
	DurationName = "http.client.request.duration"
)

// overflowKey marks the one series that takes the calls of new series
// past the limit, as OpenTelemetry names it.
const overflowKey = "otel.metric.overflow"

// maxBuckets is how many buckets a histogram keeps, OpenTelemetry's
// default: calls from 1 millisecond to 10 seconds fit in them at scale
// 3, where each bucket is about 9 percent wider than the one before.
const maxBuckets = 160

// Settings say how one exporter's metrics are kept.
type Settings struct {
	// Delta sends what happened since the last send; else every send
	// holds the totals since each series started.
	Delta bool
	// DropIdleAfter is how long a series may go without a call before
	// it is forgotten.
	DropIdleAfter time.Duration
	// MaxSeries is how many series each metric may hold, the overflow
	// series included.
	MaxSeries int
}

// Table holds one exporter's series of both metrics. It is safe for use
// by many goroutines.
type Table struct {
	settings  Settings
	mu        sync.Mutex
	requests  map[attribute.Distinct]*series
	durations map[attribute.Distinct]*series
	// lastSent is when the last send was made, the start of a delta
	// send's time.
	lastSent time.Time
}

// series is one set of attributes of one metric: a count, or a
// histogram and its slowest sampled call since the last send.
type series struct {
	attrs    attribute.Set
	start    time.Time
	lastCall time.Time
	// sinceSend counts the calls since the last send, which a delta
	// send needs to leave out a series without any.
	sinceSend uint64
	count     int64
	histogram *exponential.Histogram
	slowest   *metrics.Exemplar
}

// New makes an empty table; its first delta send starts at now.
func New(settings Settings, now time.Time) *Table {
	return &Table{
		settings: settings, lastSent: now,
		requests: map[attribute.Distinct]*series{}, durations: map[attribute.Distinct]*series{},
	}
}

// Record counts one call from its record's attributes, its trace and the
// time it ended. Its duration is the record's hotline.timing.total_us.
func (t *Table) Record(attrs []attribute.KeyValue, sc trace.SpanContext, now time.Time) {
	var requestAttrs [8]attribute.KeyValue
	var durationAttrs [6]attribute.KeyValue
	requestLabels, durationLabels := requestAttrs[:0], durationAttrs[:0]
	var micros int64
	// An app may send any ID, and made-up ones must not take the series of real
	// integrations: a call with a state is counted by that alone.
	noIntegration := slices.ContainsFunc(attrs, func(kv attribute.KeyValue) bool { return kv.Key == "hotline.integration.state" })
	for _, kv := range attrs {
		switch kv.Key {
		case "hotline.integration.id":
			if !noIntegration {
				requestLabels = append(requestLabels, kv)
				durationLabels = append(durationLabels, kv)
			}
		case "hotline.integration.state", semconv.ServerAddressKey, semconv.URLTemplateKey, semconv.HTTPRequestMethodKey:
			requestLabels = append(requestLabels, kv)
			durationLabels = append(durationLabels, kv)
		case semconv.HTTPResponseStatusCodeKey, semconv.ErrorTypeKey:
			requestLabels = append(requestLabels, kv)
		case semconv.TLSCurveKey, "hotline.app_tls.curve":
			// The count says who falls back to P-384, per integration and
			// vendor (Peter, 2026-12-31, Q6).
			requestLabels = append(requestLabels, kv)
		case "hotline.ingress":
			// The ingress splits one proxy's durations, so a chart of its
			// slowest calls has a line per ingress (Peter, 2026-12-27).
			durationLabels = append(durationLabels, kv)
		case "hotline.timing.total_us":
			micros = kv.Value.AsInt64()
		}
	}
	seconds := float64(micros) / 1e6
	t.mu.Lock()
	defer t.mu.Unlock()
	t.find(t.requests, requestLabels, now, false).count++
	d := t.find(t.durations, durationLabels, now, true)
	if !d.histogram.Record(seconds) {
		return
	}
	if sc.IsSampled() && (d.slowest == nil || seconds > d.slowest.GetAsDouble()) {
		traceID, spanID := sc.TraceID(), sc.SpanID()
		d.slowest = &metrics.Exemplar{
			TimeUnixNano: nanos(now), Value: &metrics.Exemplar_AsDouble{AsDouble: seconds},
			TraceId: traceID[:], SpanId: spanID[:],
		}
	}
}

// find is the series of labels, made when new, or the overflow series
// once the metric holds as many as it may: MaxSeries with the overflow
// series, which keeps one place for itself. It notes the call's time.
func (t *Table) find(table map[attribute.Distinct]*series, labels []attribute.KeyValue, now time.Time, histogram bool) *series {
	attrs := attribute.NewSet(labels...)
	s := table[attrs.Equivalent()]
	overflow := attribute.NewSet(attribute.Bool(overflowKey, true))
	others := len(table)
	if _, full := table[overflow.Equivalent()]; full {
		others--
	}
	if s == nil && others >= t.settings.MaxSeries-1 {
		attrs = overflow
		s = table[attrs.Equivalent()]
	}
	if s == nil {
		s = &series{attrs: attrs, start: now}
		if histogram {
			s.histogram = exponential.New(maxBuckets, exponential.MaxScale)
		}
		table[attrs.Equivalent()] = s
	}
	s.lastCall = now
	s.sinceSend++
	return s
}

// Collect gives both metrics as they stand at now, for one send. It first
// forgets every series idle for DropIdleAfter whose calls were sent. With Delta it gives only
// the series that had calls since the last send, and starts them again
// at zero.
func (t *Table) Collect(now time.Time) []*metrics.Metric {
	t.mu.Lock()
	defer t.mu.Unlock()
	temporality := metrics.AggregationTemporality_AGGREGATION_TEMPORALITY_CUMULATIVE
	if t.settings.Delta {
		temporality = metrics.AggregationTemporality_AGGREGATION_TEMPORALITY_DELTA
	}
	requests := &metrics.Sum{AggregationTemporality: temporality, IsMonotonic: true}
	durations := &metrics.ExponentialHistogram{AggregationTemporality: temporality}
	for _, s := range t.ready(t.requests, now) {
		requests.DataPoints = append(requests.DataPoints, &metrics.NumberDataPoint{
			Attributes: keyValues(s.attrs), StartTimeUnixNano: nanos(t.startOf(s)), TimeUnixNano: nanos(now),
			Value: &metrics.NumberDataPoint_AsInt{AsInt: s.count},
		})
		if t.settings.Delta {
			s.count = 0
		}
	}
	for _, s := range t.ready(t.durations, now) {
		durations.DataPoints = append(durations.DataPoints, t.durationPoint(s, now))
		s.slowest = nil
		if t.settings.Delta {
			s.histogram.Reset()
		}
	}
	t.lastSent = now
	var out []*metrics.Metric
	if len(requests.DataPoints) > 0 {
		out = append(out, &metrics.Metric{
			Name: RequestsName, Unit: "{request}",
			Description: "Calls the proxy made to vendors, by integration, host, route, method, status and error.",
			Data:        &metrics.Metric_Sum{Sum: requests},
		})
	}
	if len(durations.DataPoints) > 0 {
		out = append(out, &metrics.Metric{
			Name: DurationName, Unit: "s",
			Description: "How long each call took, as the app sees it: from when the call reached the proxy " +
				"until the last byte went back to the app, by integration, host, route, method and ingress.",
			Data: &metrics.Metric_ExponentialHistogram{ExponentialHistogram: durations},
		})
	}
	return out
}

// ready forgets the series of table idle for DropIdleAfter, once their
// calls have been sent, and gives those to send now: every one left, or
// with Delta those with calls since the last send. A late send never
// forgets a call it has not sent.
func (t *Table) ready(table map[attribute.Distinct]*series, now time.Time) []*series {
	var out []*series
	for key, s := range table {
		if s.sinceSend == 0 && now.Sub(s.lastCall) >= t.settings.DropIdleAfter {
			delete(table, key)
			continue
		}
		if t.settings.Delta && s.sinceSend == 0 {
			continue
		}
		s.sinceSend = 0
		out = append(out, s)
	}
	return out
}

// startOf is when a series' send starts: when it was made, or for Delta
// the last send, if that was later.
func (t *Table) startOf(s *series) time.Time {
	if t.settings.Delta && t.lastSent.After(s.start) {
		return t.lastSent
	}
	return s.start
}

// durationPoint is one histogram series as a data point.
func (t *Table) durationPoint(s *series, now time.Time) *metrics.ExponentialHistogramDataPoint {
	h := s.histogram
	sum := h.Sum()
	p := &metrics.ExponentialHistogramDataPoint{
		Attributes: keyValues(s.attrs), StartTimeUnixNano: nanos(t.startOf(s)), TimeUnixNano: nanos(now),
		Count: h.Count(), Sum: &sum, Scale: h.Scale(), ZeroCount: h.ZeroCount(),
		Positive: &metrics.ExponentialHistogramDataPoint_Buckets{Offset: h.Offset(), BucketCounts: h.Counts()},
	}
	if h.Count() > 0 {
		lowest, highest := h.Min(), h.Max()
		p.Min, p.Max = &lowest, &highest
	}
	if s.slowest != nil {
		p.Exemplars = []*metrics.Exemplar{s.slowest}
	}
	return p
}

// keyValues are a series' attributes as OTLP writes them. The proxy's
// records hold only texts and whole numbers among these, and the overflow
// mark is true or false.
func keyValues(set attribute.Set) []*common.KeyValue {
	out := make([]*common.KeyValue, 0, set.Len())
	for _, kv := range set.ToSlice() {
		v := &common.AnyValue{}
		switch kv.Value.Type() {
		case attribute.INT64:
			v.Value = &common.AnyValue_IntValue{IntValue: kv.Value.AsInt64()}
		case attribute.BOOL:
			v.Value = &common.AnyValue_BoolValue{BoolValue: kv.Value.AsBool()}
		default:
			v.Value = &common.AnyValue_StringValue{StringValue: kv.Value.String()}
		}
		out = append(out, &common.KeyValue{Key: string(kv.Key), Value: v})
	}
	return out
}

// nanos is t in nanoseconds since 1970, 0 for a time before it.
func nanos(t time.Time) uint64 {
	n, _ := fits.Uint64(int(t.UnixNano()))
	return n
}
