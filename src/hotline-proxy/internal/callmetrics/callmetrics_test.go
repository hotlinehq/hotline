package callmetrics_test

import (
	"strconv"
	"sync"
	"time"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/trace"
	common "go.opentelemetry.io/proto/slim/otlp/common/v1"
	metrics "go.opentelemetry.io/proto/slim/otlp/metrics/v1"

	"hotline-proxy/internal/callmetrics"
	"hotline-proxy/internal/fits"
)

// The cases follow the requirements (control-plane/proxy-call-metrics in
// the project files) and the OpenTelemetry Go SDK's aggregation tests for
// exponential histograms: delta and cumulative sends, the overflow series
// and calls recorded from many goroutines at once.

var _ = Describe("Counting calls", func() {
	It("counts a call by its integration, host, route, method and status", func() {
		sut := forTable()
		sut.Call(stripeCall(200, 0.25))
		Expect(sut.Send().Requests()).To(ConsistOf(point{labels: stripeLabels("200"), value: 1}))
	})

	It("counts a failed call with its error type, and a successful one without", func() {
		sut := forTable()
		sut.Call(stripeCall(200, 0.25))
		sut.Call(withError(stripeCall(502, 0.25), "connection_timeout"))
		Expect(sut.Send().Requests()).To(ConsistOf(
			point{labels: stripeLabels("200"), value: 1},
			point{labels: withLabel(stripeLabels("502"), "error.type", "connection_timeout"), value: 1},
		))
	})

	It("counts a record without a host or a route with what it has", func() {
		sut := forTable()
		sut.Call(call{attrs: []attribute.KeyValue{
			attribute.String("hotline.integration.state", "not_passed"),
			attribute.String("http.request.method", "GET"),
			attribute.Int("http.response.status_code", 403),
			attribute.String("error.type", "integration_unknown"),
			attribute.Int("hotline.timing.total_us", 900),
		}})
		Expect(sut.Send().Requests()).To(ConsistOf(point{labels: map[string]string{
			"hotline.integration.state": "not_passed", "http.request.method": "GET",
			"http.response.status_code": "403", "error.type": "integration_unknown",
		}, value: 1}))
	})

	It("counts apart the calls that are of no known integration", func() {
		sut := forTable()
		sut.Call(stripeCall(200, 0.25))
		unconfirmed := stripeCall(200, 0.25)
		unconfirmed.attrs = append(unconfirmed.attrs, attribute.String("hotline.integration.state", "not_confirmed"), attribute.String("error.type", "timeout"))
		sut.Call(unconfirmed)
		labels := withLabel(withLabel(stripeLabels("200"), "error.type", "timeout"), "hotline.integration.state", "not_confirmed")
		delete(labels, "hotline.integration.id")
		sent := sut.Send()
		Expect(sent.Requests()).To(ConsistOf(point{labels: stripeLabels("200"), value: 1}, point{labels: labels, value: 1}))
		Expect(sent.Durations()).To(HaveLen(2))
	})

	It("keeps room for a real integration, whatever IDs an app makes up", func() {
		sut := forTableOf(3)
		for n := range 10 {
			made := stripeCall(200, 0.25)
			made.attrs[0] = attribute.String("hotline.integration.id", "made-up-"+strconv.Itoa(n))
			made.attrs = append(made.attrs, attribute.String("hotline.integration.state", "not_confirmed"))
			sut.Call(made)
		}
		sut.Call(stripeCall(200, 0.25))
		Expect(sut.Send().Requests()).To(ContainElement(point{labels: stripeLabels("200"), value: 1}))
	})

	It("keeps no other attribute of the record", func() {
		sut := forTable()
		c := stripeCall(200, 0.25)
		c.attrs = append(c.attrs, attribute.String("url.full", "https://api.stripe.com/v1/customers/cus_1"), attribute.String("hotline.ingress", "connect"))
		sut.Call(c)
		Expect(sut.Send().Requests()).To(ConsistOf(point{labels: stripeLabels("200"), value: 1}))
	})

	It("sends nothing before the first call", func() {
		sut := forTable()
		Expect(sut.Send().metrics).To(BeEmpty())
	})

	It("names the counter, its unit and its sum as OpenTelemetry does", func() {
		sut := forTable()
		sut.Call(stripeCall(200, 0.25))
		m := sut.Send().Metric("http.client.requests")
		Expect(m.GetUnit()).To(Equal("{request}"))
		Expect(m.GetSum().GetIsMonotonic()).To(BeTrue())
		Expect(m.GetSum().GetAggregationTemporality()).To(Equal(metrics.AggregationTemporality_AGGREGATION_TEMPORALITY_CUMULATIVE))
	})
})

var _ = Describe("Measuring how long calls take", func() {
	It("puts each call's time in seconds in an exponential histogram by integration, host, route and method", func() {
		sut := forTable()
		sut.Call(stripeCall(200, 0.25))
		sut.Call(withError(stripeCall(502, 0.75), "connection_timeout"))
		got := sut.Send()
		Expect(got.Metric("http.client.request.duration").GetUnit()).To(Equal("s"))
		Expect(got.Metric("http.client.request.duration").GetDescription()).To(HaveSuffix("by integration, host, route, method and ingress."))
		durations := got.Durations()
		Expect(durations).To(HaveLen(1))
		Expect(durations[0].labels).To(Equal(stripeLabels("")))
		Expect(durations[0].count).To(Equal(uint64(2)))
		Expect(durations[0].sum).To(Equal(1.0))
		Expect(durations[0].min).To(Equal(0.25))
		Expect(durations[0].max).To(Equal(0.75))
	})

	It("splits the durations by ingress, which the count leaves out", func() {
		sut := forTable()
		forward, connect := stripeCall(200, 0.25), stripeCall(200, 0.5)
		forward.attrs = append(forward.attrs, attribute.String("hotline.ingress", "forward_proxy"))
		connect.attrs = append(connect.attrs, attribute.String("hotline.ingress", "connect"))
		sut.Call(forward)
		sut.Call(connect)
		got := sut.Send()
		var labels []map[string]string
		for _, d := range got.Durations() {
			labels = append(labels, d.labels)
		}
		Expect(labels).To(ConsistOf(
			withLabel(stripeLabels(""), "hotline.ingress", "forward_proxy"),
			withLabel(stripeLabels(""), "hotline.ingress", "connect"),
		))
		Expect(got.Requests()).To(ConsistOf(point{labels: stripeLabels("200"), value: 2}))
	})

	It("keeps buckets fine enough to tell 250 from 251 milliseconds", func() {
		sut := forTable()
		sut.Call(stripeCall(200, 0.250))
		sut.Call(stripeCall(200, 0.251))
		Expect(sut.Send().Durations()[0].filledBuckets).To(Equal(2))
	})

	It("keeps calls from 1 millisecond to 10 seconds within 160 buckets, each about 9 percent wider than the last", func() {
		sut := forTable()
		sut.Call(stripeCall(200, 0.001))
		sut.Call(stripeCall(200, 10))
		Expect(sut.Send().Durations()[0].scale).To(Equal(int32(3)))
	})

	It("keeps the slowest sampled call of each send as an example, with its trace and span", func() {
		sut := forTable()
		sut.Call(sampled(stripeCall(200, 0.25), 1))
		sut.Call(sampled(stripeCall(200, 0.75), 2))
		sut.Call(stripeCall(200, 0.95))
		d := sut.Send().Durations()[0]
		Expect(d.exemplars).To(ConsistOf(exemplar{trace: traceID(2), span: spanID(2), value: 0.75}))

		sut.Call(sampled(stripeCall(200, 0.10), 3))
		Expect(sut.Send().Durations()[0].exemplars).To(ConsistOf(exemplar{trace: traceID(3), span: spanID(3), value: 0.10}))
	})

	It("counts a call whose time is below zero, and leaves it out of the histogram", func() {
		sut := forTable()
		sut.Call(sampled(stripeCall(200, -0.5), 1))
		got := sut.Send()
		Expect(got.Requests()).To(ConsistOf(point{labels: stripeLabels("200"), value: 1}))
		Expect(got.Durations()[0].count).To(BeZero())
		Expect(got.Durations()[0].exemplars).To(BeEmpty())
	})

	It("keeps no example when no call of the send was sampled", func() {
		sut := forTable()
		sut.Call(sampled(stripeCall(200, 0.25), 1))
		sut.Send()
		sut.Call(stripeCall(200, 0.25))
		Expect(sut.Send().Durations()[0].exemplars).To(BeEmpty())
	})
})

var _ = Describe("Totals over time", func() {
	It("sends totals that grow from when each series started, by default", func() {
		sut := forTable()
		sut.Call(stripeCall(200, 0.25))
		started := sut.Now()
		first := sut.SendAfter(time.Minute)
		sut.Call(stripeCall(200, 0.25))
		second := sut.SendAfter(time.Minute)
		Expect(second.Requests()).To(ConsistOf(point{labels: stripeLabels("200"), value: 2}))
		Expect(second.Durations()[0].count).To(Equal(uint64(2)))
		Expect(first.RequestsStart()).To(Equal(started))
		Expect(second.RequestsStart()).To(Equal(started))
		Expect(second.Durations()[0].start).To(Equal(started))
	})

	It("still sends a series without new calls, until it is idle too long", func() {
		sut := forTable()
		sut.Call(stripeCall(200, 0.25))
		sut.SendAfter(time.Minute)
		Expect(sut.SendAfter(time.Minute).Requests()).To(ConsistOf(point{labels: stripeLabels("200"), value: 1}))
	})

	It("forgets a series with no call for the idle time, and starts it again at zero when calls come back", func() {
		sut := forTable()
		sut.Call(stripeCall(200, 0.25))
		Expect(sut.SendAfter(9 * time.Minute).Requests()).To(HaveLen(1))
		Expect(sut.SendAfter(time.Minute).metrics).To(BeEmpty())

		sut.Call(stripeCall(200, 0.25))
		back := sut.Now()
		again := sut.SendAfter(time.Minute)
		Expect(again.Requests()).To(ConsistOf(point{labels: stripeLabels("200"), value: 1}))
		Expect(again.RequestsStart()).To(Equal(back))
	})

	It("sends a call before it forgets its series, when the send comes late", func() {
		for _, sut := range []*tableSUT{forTable(), forDeltaTable()} {
			sut.Call(stripeCall(200, 0.25))
			Expect(sut.SendAfter(11 * time.Minute).Requests()).To(ConsistOf(point{labels: stripeLabels("200"), value: 1}))
			Expect(sut.SendAfter(time.Minute).metrics).To(BeEmpty())
		}
	})

	It("forgets only the series that are idle", func() {
		sut := forTable()
		sut.Call(stripeCall(200, 0.25))
		sut.SendAfter(5 * time.Minute)
		sut.Call(stripeCall(201, 0.25))
		got := sut.SendAfter(5 * time.Minute)
		Expect(got.Requests()).To(ConsistOf(point{labels: stripeLabels("201"), value: 1}))
	})
})

var _ = Describe("Delta sends", func() {
	It("sends only what happened since the last send, from the last send's time", func() {
		sut := forDeltaTable()
		sut.Call(stripeCall(200, 0.25))
		sut.Call(stripeCall(200, 0.25))
		first := sut.SendAfter(time.Minute)
		Expect(first.Requests()).To(ConsistOf(point{labels: stripeLabels("200"), value: 2}))
		Expect(first.Metric("http.client.requests").GetSum().GetAggregationTemporality()).To(Equal(metrics.AggregationTemporality_AGGREGATION_TEMPORALITY_DELTA))
		Expect(first.Metric("http.client.request.duration").GetExponentialHistogram().GetAggregationTemporality()).To(Equal(metrics.AggregationTemporality_AGGREGATION_TEMPORALITY_DELTA))

		lastSend := sut.Now()
		sut.Call(stripeCall(200, 0.5))
		second := sut.SendAfter(time.Minute)
		Expect(second.Requests()).To(ConsistOf(point{labels: stripeLabels("200"), value: 1}))
		Expect(second.RequestsStart()).To(Equal(lastSend))
		Expect(second.Durations()[0].count).To(Equal(uint64(1)))
		Expect(second.Durations()[0].sum).To(Equal(0.5))
		Expect(second.Durations()[0].start).To(Equal(lastSend))
	})

	It("leaves out a series with no call since the last send, and keeps none of its old values", func() {
		sut := forDeltaTable()
		sut.Call(stripeCall(200, 0.25))
		sut.Call(stripeCall(201, 0.25))
		sut.SendAfter(time.Minute)
		sut.Call(stripeCall(200, 0.25))
		got := sut.SendAfter(time.Minute)
		Expect(got.Requests()).To(ConsistOf(point{labels: stripeLabels("200"), value: 1}))
		Expect(got.Durations()[0].count).To(Equal(uint64(1)))
		Expect(sut.SendAfter(time.Minute).metrics).To(BeEmpty())
	})

	It("starts a histogram again at its first scale after each send", func() {
		sut := forDeltaTable()
		sut.Call(stripeCall(200, 0.001))
		sut.Call(stripeCall(200, 100))
		Expect(sut.SendAfter(time.Minute).Durations()[0].scale).To(BeNumerically("<", 20))
		sut.Call(stripeCall(200, 0.25))
		Expect(sut.SendAfter(time.Minute).Durations()[0].scale).To(Equal(int32(20)))
	})
})

var _ = Describe("The limit on series", func() {
	It("puts the calls of new series past the limit in one overflow series, counting every call", func() {
		sut := forTableOf(3)
		for _, status := range []int{200, 201, 202, 203} {
			sut.Call(stripeCall(status, 0.25))
		}
		sut.Call(stripeCall(200, 0.25))
		got := sut.Send()
		Expect(got.Requests()).To(ConsistOf(
			point{labels: stripeLabels("200"), value: 2},
			point{labels: stripeLabels("201"), value: 1},
			point{labels: map[string]string{"otel.metric.overflow": "true"}, value: 2},
		))
		Expect(got.Durations()).To(HaveLen(1))
	})

	It("counts each metric's series apart, so the histogram's few series stay whole", func() {
		sut := forTableOf(2)
		sut.Call(stripeCall(200, 0.25))
		sut.Call(stripeCall(201, 0.25))
		got := sut.Send()
		Expect(got.Requests()).To(ConsistOf(
			point{labels: stripeLabels("200"), value: 1},
			point{labels: map[string]string{"otel.metric.overflow": "true"}, value: 1},
		))
		Expect(got.Durations()).To(HaveLen(1))
		Expect(got.Durations()[0].labels).To(Equal(stripeLabels("")))
		Expect(got.Durations()[0].count).To(Equal(uint64(2)))
	})

	It("makes room again once idle series are forgotten", func() {
		sut := forTableOf(2)
		sut.Call(stripeCall(200, 0.25))
		sut.SendAfter(time.Minute)
		sut.SendAfter(10 * time.Minute)
		sut.Call(stripeCall(201, 0.25))
		Expect(sut.Send().Requests()).To(ConsistOf(point{labels: stripeLabels("201"), value: 1}))
	})

	It("keeps the overflow series out of the count, so a forgotten series makes room even once it exists", func() {
		sut := forTableOf(3)
		sut.Call(stripeCall(200, 0.25))
		sut.Call(stripeCall(201, 0.25))
		sut.Call(stripeCall(202, 0.25))
		sut.SendAfter(5 * time.Minute)
		sut.Call(stripeCall(201, 0.25))
		sut.Call(stripeCall(202, 0.25))
		sut.SendAfter(6 * time.Minute)
		sut.Call(stripeCall(203, 0.25))
		Expect(sut.Send().Requests()).To(ConsistOf(
			point{labels: stripeLabels("201"), value: 2},
			point{labels: map[string]string{"otel.metric.overflow": "true"}, value: 2},
			point{labels: stripeLabels("203"), value: 1},
		))
	})
})

var _ = Describe("Calls from many goroutines at once", func() {
	It("counts every call", func() {
		sut := forTable()
		sut.CallsAtOnce(8, 1000, stripeCall(200, 0.25))
		got := sut.Send()
		Expect(got.Requests()).To(ConsistOf(point{labels: stripeLabels("200"), value: 8000}))
		Expect(got.Durations()[0].count).To(Equal(uint64(8000)))
	})
})

// tableSUT is one exporter's table and a clock the test moves.
type tableSUT struct {
	table *callmetrics.Table
	now   time.Time
}

func forTable() *tableSUT      { return forTableWith(callmetrics.Settings{}) }
func forDeltaTable() *tableSUT { return forTableWith(callmetrics.Settings{Delta: true}) }
func forTableOf(maxSeries int) *tableSUT {
	return forTableWith(callmetrics.Settings{MaxSeries: maxSeries})
}

// forTableWith fills in the proxy's defaults: 10 idle minutes and 2,000
// series.
func forTableWith(s callmetrics.Settings) *tableSUT {
	if s.DropIdleAfter == 0 {
		s.DropIdleAfter = 10 * time.Minute
	}
	if s.MaxSeries == 0 {
		s.MaxSeries = 2000
	}
	now := time.Date(2026, 12, 19, 12, 0, 0, 0, time.UTC)
	return &tableSUT{table: callmetrics.New(s, now), now: now}
}

func (s *tableSUT) Now() time.Time { return s.now }

func (s *tableSUT) Call(c call) { s.table.Record(c.attrs, c.trace, s.now) }

func (s *tableSUT) CallsAtOnce(goroutines, each int, c call) {
	var wg sync.WaitGroup
	for range goroutines {
		wg.Go(func() {
			for range each {
				s.Call(c)
			}
		})
	}
	wg.Wait()
}

func (s *tableSUT) Send() sent { return sent{metrics: s.table.Collect(s.now)} }

func (s *tableSUT) SendAfter(d time.Duration) sent {
	s.now = s.now.Add(d)
	return s.Send()
}

// call is one record's attributes and trace.
type call struct {
	attrs []attribute.KeyValue
	trace trace.SpanContext
}

// stripeCall is a call of integration shop to Stripe's customers, which
// took seconds.
func stripeCall(status int, seconds float64) call {
	return call{attrs: []attribute.KeyValue{
		attribute.String("hotline.integration.id", "shop"),
		attribute.String("server.address", "api.stripe.com"),
		attribute.String("url.template", "/v1/customers/{id}"),
		attribute.String("http.request.method", "GET"),
		attribute.Int("http.response.status_code", status),
		attribute.Int64("hotline.timing.total_us", int64(seconds*1e6)),
	}}
}

func withError(c call, errorType string) call {
	c.attrs = append(c.attrs, attribute.String("error.type", errorType))
	return c
}

// sampled gives the call a sampled trace, numbered n.
func sampled(c call, n byte) call {
	c.trace = trace.NewSpanContext(trace.SpanContextConfig{TraceID: traceID(n), SpanID: spanID(n), TraceFlags: trace.FlagsSampled})
	return c
}

func traceID(n byte) trace.TraceID { return trace.TraceID{15: n} }
func spanID(n byte) trace.SpanID   { return trace.SpanID{7: n} }

// stripeLabels are stripeCall's labels; an empty status leaves it out, as
// the histogram does.
func stripeLabels(status string) map[string]string {
	labels := map[string]string{
		"hotline.integration.id": "shop", "server.address": "api.stripe.com",
		"url.template": "/v1/customers/{id}", "http.request.method": "GET",
	}
	if status != "" {
		labels["http.response.status_code"] = status
	}
	return labels
}

func withLabel(labels map[string]string, key, value string) map[string]string {
	labels[key] = value
	return labels
}

// sent is what one send gave.
type sent struct{ metrics []*metrics.Metric }

func (s sent) Metric(name string) *metrics.Metric {
	for _, m := range s.metrics {
		if m.GetName() == name {
			return m
		}
	}
	Fail("no metric " + name)
	return nil
}

// point is one counter data point, in plain words.
type point struct {
	labels map[string]string
	value  int64
}

func (s sent) Requests() []point {
	var out []point
	for _, p := range s.Metric("http.client.requests").GetSum().GetDataPoints() {
		out = append(out, point{labels: labelsOf(p.GetAttributes()), value: p.GetAsInt()})
	}
	return out
}

// RequestsStart is when the send's first counter series starts.
func (s sent) RequestsStart() time.Time {
	return timeOf(s.Metric("http.client.requests").GetSum().GetDataPoints()[0].GetStartTimeUnixNano())
}

// duration is one histogram data point, in plain words.
type duration struct {
	labels        map[string]string
	count         uint64
	sum, min, max float64
	scale         int32
	filledBuckets int
	exemplars     []exemplar
	start         time.Time
}

type exemplar struct {
	trace trace.TraceID
	span  trace.SpanID
	value float64
}

func (s sent) Durations() []duration {
	var out []duration
	for _, p := range s.Metric("http.client.request.duration").GetExponentialHistogram().GetDataPoints() {
		d := duration{
			labels: labelsOf(p.GetAttributes()), count: p.GetCount(), sum: p.GetSum(), min: p.GetMin(), max: p.GetMax(),
			scale: p.GetScale(), start: timeOf(p.GetStartTimeUnixNano()),
		}
		for _, c := range p.GetPositive().GetBucketCounts() {
			if c > 0 {
				d.filledBuckets++
			}
		}
		for _, e := range p.GetExemplars() {
			d.exemplars = append(d.exemplars, exemplar{trace: trace.TraceID(e.GetTraceId()), span: trace.SpanID(e.GetSpanId()), value: e.GetAsDouble()})
		}
		out = append(out, d)
	}
	return out
}

func labelsOf(kvs []*common.KeyValue) map[string]string {
	out := map[string]string{}
	for _, kv := range kvs {
		v := kv.GetValue()
		switch {
		case v.GetStringValue() != "":
			out[kv.GetKey()] = v.GetStringValue()
		case v.GetBoolValue():
			out[kv.GetKey()] = "true"
		default:
			out[kv.GetKey()] = strconv.FormatInt(v.GetIntValue(), 10)
		}
	}
	return out
}

func timeOf(nanos uint64) time.Time {
	n, _ := fits.Int64(nanos)
	return time.Unix(0, n).UTC()
}
