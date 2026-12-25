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

// count is the calls of a sample proxy since it started.
type count struct {
	started time.Time
	calls   int64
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
		data.ResourceMetrics = append(data.ResourceMetrics, &metricspb.ResourceMetrics{
			Resource: &resourcepb.Resource{Attributes: []*commonpb.KeyValue{text("service.name", "hotline-proxy"), text("service.instance.id", instance)}},
			ScopeMetrics: []*metricspb.ScopeMetrics{{Metrics: []*metricspb.Metric{{
				Name: "http.client.requests", Unit: "{request}",
				Data: &metricspb.Metric_Sum{Sum: &metricspb.Sum{
					AggregationTemporality: metricspb.AggregationTemporality_AGGREGATION_TEMPORALITY_CUMULATIVE, IsMonotonic: true,
					DataPoints: []*metricspb.NumberDataPoint{{
						StartTimeUnixNano: uint64(c.started.UnixNano()), TimeUnixNano: uint64(at.UnixNano()),
						Value: &metricspb.NumberDataPoint_AsInt{AsInt: c.calls},
					}},
				}},
			}}}},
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

func text(key, value string) *commonpb.KeyValue {
	return &commonpb.KeyValue{Key: key, Value: &commonpb.AnyValue{Value: &commonpb.AnyValue_StringValue{StringValue: value}}}
}
