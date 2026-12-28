package main

import (
	"bytes"
	"context"
	"hash/fnv"
	"math"
	"net/http"
	"time"

	commonpb "go.opentelemetry.io/proto/otlp/common/v1"
	metricspb "go.opentelemetry.io/proto/otlp/metrics/v1"
	resourcepb "go.opentelemetry.io/proto/otlp/resource/v1"
	"google.golang.org/protobuf/proto"
)

// sendTraffic has each sample proxy send the calls it made to the
// observability source in memory at address, as a proxy sends
// http.client.requests: first a send for each minute of the last hour, then
// one each minute. Each counts from its first send.
func (d *demo) sendTraffic(ctx context.Context, address string) {
	first := time.Now().Add(-time.Hour).Truncate(time.Minute)
	counts := map[string]*count{}
	for at := first; at.Before(time.Now()); at = at.Add(time.Minute) {
		d.send(ctx, address, at, counts)
	}
	for at := range time.Tick(time.Minute) {
		d.send(ctx, address, at, counts)
	}
}

// count is what a sample proxy counted since it started.
type count struct {
	started time.Time
	calls   int64
	// processor is the seconds of processor time in user code and in the
	// system, and lost, failed, skipped and panics what its own counters
	// counted.
	processor       [2]float64
	lost, failed    int64
	skipped, panics int64
}

func (d *demo) send(ctx context.Context, address string, at time.Time, counts map[string]*count) {
	d.mu.Lock()
	var data metricspb.MetricsData
	for _, s := range d.added {
		instance := s.report.ServiceInstanceID
		// Its first send counts none, as a proxy's first send counts the calls
		// since its start.
		if c := counts[instance]; c == nil {
			counts[instance] = &count{started: at}
		} else {
			c.calls += int64(60 * perSecond(instance, at))
		}
		c := counts[instance]
		c.grow(instance, at)
		metrics := []*metricspb.Metric{counter("http.client.requests", c.started, at, float64(c.calls))}
		data.ResourceMetrics = append(data.ResourceMetrics, &metricspb.ResourceMetrics{
			Resource:     &resourcepb.Resource{Attributes: []*commonpb.KeyValue{text("service.name", "hotline-proxy"), text("service.instance.id", instance)}},
			ScopeMetrics: []*metricspb.ScopeMetrics{{Metrics: append(metrics, own(instance, at, c)...)}},
		})
	}
	d.mu.Unlock()
	body, err := proto.Marshal(&data)
	if err != nil {
		return
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, "http://"+address+"/v1/metrics", bytes.NewReader(body))
	if err != nil {
		return
	}
	request.Header.Set("Content-Type", "application/x-protobuf")
	if response, err := http.DefaultClient.Do(request); err == nil {
		_ = response.Body.Close()
	}
}

// perSecond is the calls a second a proxy makes at a time: each its own
// amount, rising and falling over the hour.
func perSecond(instance string, at time.Time) float64 {
	hash := fnv.New32a()
	_, _ = hash.Write([]byte(instance))
	base := float64(5 + hash.Sum32()%40)
	phase := float64(hash.Sum32() % 60)
	return base * (1 + 0.5*math.Sin((float64(at.Minute())+phase)/60*2*math.Pi))
}

// grow adds what a sample proxy's own counters counted in the minute
// before at.
func (c *count) grow(instance string, at time.Time) {
	load := perSecond(instance, at)
	c.processor[0] += 60 * (0.05 + load/150)
	c.processor[1] += 60 * (0.01 + load/600)
	n := at.Unix() / 60
	seed := int64(seedOf(instance))
	if (n+seed)%23 == 0 {
		c.lost += 40 + seed%60
	}
	if (n+seed)%7 == 0 {
		c.failed += 1 + seed%3
	}
	if load > 50 {
		c.skipped += int64(load - 50)
	}
	if seed%5 == 0 && (n+seed)%41 == 0 {
		c.panics++
	}
}

// own is what a sample proxy tells of itself, as a proxy sends it to its
// telemetry section: some numbers for each chart of its details.
func own(instance string, at time.Time, c *count) []*metricspb.Metric {
	load := perSecond(instance, at)
	seed := seedOf(instance)
	exporter := "http://127.0.0.1:4318"
	metrics := []*metricspb.Metric{
		upDown("http.server.active_requests", at, load/4, "hotline.ingress", "connect"),
		upDown("http.server.active_requests", at, load/9, "hotline.ingress", "forward_proxy"),
		durations(at, load, "connect", 0),
		durations(at, load/2, "forward_proxy", 6),
		withLabel(counter("process.cpu.time", c.started, at, c.processor[0]), "cpu.mode", "user"),
		withLabel(counter("process.cpu.time", c.started, at, c.processor[1]), "cpu.mode", "system"),
		upDown("go.memory.used", at, float64(40<<20)+load*float64(1<<20), "go.memory.type", "other"),
		upDown("go.memory.used", at, float64(2<<20), "go.memory.type", "stack"),
		upDown("go.goroutine.count", at, 40+load/10),
		gauge("hotline.certificate.not_after", at, float64(at.Add(time.Duration(5+seed%400)*24*time.Hour).Unix()), "hotline.certificate.use", "proxy.connect"),
		gauge("hotline.exporter.queue.oldest.age", at, load/40, "hotline.exporter", exporter),
		withLabel(withLabel(counter("hotline.exporter.dropped", c.started, at, float64(c.lost)), "hotline.exporter", exporter), "hotline.drop.reason", "queue_full"),
		withLabel(counter("hotline.app_tls.failures", c.started, at, float64(c.failed)), "error.type", "certificate_unknown"),
		counter("hotline.spec_check.dropped", c.started, at, float64(c.skipped)),
		withLabel(counter("hotline.panics.caught", c.started, at, float64(c.panics)), "hotline.panic.place", "check"),
	}
	if seed%2 == 0 {
		metrics = append(metrics, upDown("go.memory.limit", at, float64(512<<20)))
	}
	return metrics
}

func seedOf(instance string) uint32 {
	hash := fnv.New32a()
	_, _ = hash.Write([]byte(instance))
	return hash.Sum32()
}

func counter(name string, started, at time.Time, value float64) *metricspb.Metric {
	return &metricspb.Metric{Name: name, Data: &metricspb.Metric_Sum{Sum: &metricspb.Sum{
		AggregationTemporality: metricspb.AggregationTemporality_AGGREGATION_TEMPORALITY_CUMULATIVE, IsMonotonic: true,
		DataPoints: []*metricspb.NumberDataPoint{{
			StartTimeUnixNano: uint64(started.UnixNano()), TimeUnixNano: uint64(at.UnixNano()),
			Value: &metricspb.NumberDataPoint_AsDouble{AsDouble: value},
		}},
	}}}
}

func upDown(name string, at time.Time, value float64, pairs ...string) *metricspb.Metric {
	metric := &metricspb.Metric{Name: name, Data: &metricspb.Metric_Sum{Sum: &metricspb.Sum{
		AggregationTemporality: metricspb.AggregationTemporality_AGGREGATION_TEMPORALITY_CUMULATIVE,
		DataPoints:             []*metricspb.NumberDataPoint{{TimeUnixNano: uint64(at.UnixNano()), Value: &metricspb.NumberDataPoint_AsDouble{AsDouble: value}}},
	}}}
	return labelled(metric, pairs...)
}

func gauge(name string, at time.Time, value float64, pairs ...string) *metricspb.Metric {
	metric := &metricspb.Metric{Name: name, Data: &metricspb.Metric_Gauge{Gauge: &metricspb.Gauge{
		DataPoints: []*metricspb.NumberDataPoint{{TimeUnixNano: uint64(at.UnixNano()), Value: &metricspb.NumberDataPoint_AsDouble{AsDouble: value}}},
	}}}
	return labelled(metric, pairs...)
}

func labelled(metric *metricspb.Metric, pairs ...string) *metricspb.Metric {
	for n := 0; n+1 < len(pairs); n += 2 {
		metric = withLabel(metric, pairs[n], pairs[n+1])
	}
	return metric
}

func withLabel(metric *metricspb.Metric, key, value string) *metricspb.Metric {
	points := metric.GetSum().GetDataPoints()
	if gauge := metric.GetGauge(); gauge != nil {
		points = gauge.GetDataPoints()
	}
	for _, point := range points {
		point.Attributes = append(point.Attributes, text(key, value))
	}
	return metric
}

// durations is how long the calls of one ingress took in the minute before
// at, as an exponential histogram of that minute: most near a tenth of a
// second, slower when the proxy is busier, and a tail of slow ones.
func durations(at time.Time, load float64, ingress string, slower int32) *metricspb.Metric {
	// At scale 3 bucket i holds the values from 2 to the power i/8 on, so
	// bucket -27 starts near 0.1 seconds.
	const scale, offset = 3, -40
	counts := make([]uint64, 40)
	middle := 13 + int(load/10) + int(slower)
	for n := range counts {
		spread := float64(n-middle) / 3
		counts[n] = uint64(load * 6 * math.Exp(-spread*spread/2))
		if n > middle && n < middle+12 {
			counts[n] += uint64(load / 20)
		}
	}
	return &metricspb.Metric{Name: "http.client.request.duration", Unit: "s", Data: &metricspb.Metric_ExponentialHistogram{ExponentialHistogram: &metricspb.ExponentialHistogram{
		AggregationTemporality: metricspb.AggregationTemporality_AGGREGATION_TEMPORALITY_DELTA,
		DataPoints: []*metricspb.ExponentialHistogramDataPoint{{
			StartTimeUnixNano: uint64(at.Add(-time.Minute).UnixNano()), TimeUnixNano: uint64(at.UnixNano()),
			Scale: scale, Positive: &metricspb.ExponentialHistogramDataPoint_Buckets{Offset: offset, BucketCounts: counts},
			Attributes: []*commonpb.KeyValue{text("hotline.ingress", ingress)},
		}},
	}}}
}

func text(key, value string) *commonpb.KeyValue {
	return &commonpb.KeyValue{Key: key, Value: &commonpb.AnyValue{Value: &commonpb.AnyValue_StringValue{StringValue: value}}}
}
