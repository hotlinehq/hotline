// Package otlpmemory is an observability source kept in memory, for tests,
// the demo and trying Hotline on one computer, never for real use. It takes
// the OTLP that proxies send over HTTP, keeps how many calls each proxy made
// in each minute of the last two hours, and answers questions about them.
package otlpmemory

import (
	"cmp"
	"compress/gzip"
	"context"
	"errors"
	"io"
	"net/http"
	"slices"
	"sync"
	"time"

	commonpb "go.opentelemetry.io/proto/otlp/common/v1"
	metricspb "go.opentelemetry.io/proto/otlp/metrics/v1"
	"google.golang.org/protobuf/proto"

	"hotline-control-plane/internal/observability"
)

const (
	// keep is how long it keeps what it heard.
	keep = 2 * time.Hour
	// mostBody is the most a request may hold, packed or not.
	mostBody = 4 << 20
	requests = "http.client.requests"
)

// Memory keeps the calls of each proxy. It is an http.Handler for the OTLP
// paths /v1/metrics, /v1/logs and /v1/traces: it keeps only the metrics.
type Memory struct {
	now func() time.Time

	mu sync.Mutex
	// calls is how many calls each proxy made, by its service.instance.id,
	// in each minute, by when the minute starts.
	calls map[string]map[time.Time]float64
	// totals is the last count of each series that counts from its start,
	// to learn how many calls came since.
	totals map[series]total
}

// series is one series of counts that grow from its start.
type series struct {
	instance   string
	attributes string
	start      uint64
}

type total struct {
	count float64
	at    time.Time
}

// New is an empty Memory that tells the time with now.
func New(now func() time.Time) *Memory {
	return &Memory{now: now, calls: map[string]map[time.Time]float64{}, totals: map[series]total{}}
}

func (m *Memory) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost || (r.URL.Path != "/v1/metrics" && r.URL.Path != "/v1/logs" && r.URL.Path != "/v1/traces") {
		http.NotFound(w, r)
		return
	}
	body, status := read(w, r)
	if status == http.StatusOK && r.URL.Path == "/v1/metrics" {
		var data metricspb.MetricsData
		if proto.Unmarshal(body, &data) != nil {
			status = http.StatusBadRequest
		} else {
			m.take(&data)
		}
	}
	if status != http.StatusOK {
		http.Error(w, http.StatusText(status), status)
		return
	}
	// An empty body is an export response with nothing refused.
	w.Header().Set("Content-Type", "application/x-protobuf")
}

// read gives the body of an OTLP request in protobuf, unpacked, or the
// status that refuses it.
func read(w http.ResponseWriter, r *http.Request) ([]byte, int) {
	if r.Header.Get("Content-Type") != "application/x-protobuf" {
		return nil, http.StatusUnsupportedMediaType
	}
	var body io.Reader = http.MaxBytesReader(w, r.Body, mostBody)
	switch r.Header.Get("Content-Encoding") {
	case "":
	case "gzip":
		unpacked, err := gzip.NewReader(body)
		if err != nil {
			return nil, statusOf(err)
		}
		body = unpacked
	default:
		return nil, http.StatusUnsupportedMediaType
	}
	content, err := io.ReadAll(io.LimitReader(body, mostBody+1))
	switch {
	case err != nil:
		return nil, statusOf(err)
	case len(content) > mostBody:
		return nil, http.StatusRequestEntityTooLarge
	}
	return content, http.StatusOK
}

func statusOf(err error) int {
	if _, ok := errors.AsType[*http.MaxBytesError](err); ok {
		return http.StatusRequestEntityTooLarge
	}
	return http.StatusBadRequest
}

// take adds the calls of http.client.requests to the minute each point was
// sent in, and forgets what is older than keep.
func (m *Memory) take(data *metricspb.MetricsData) {
	m.mu.Lock()
	defer m.mu.Unlock()
	now := m.now()
	m.forget(now.Add(-keep))
	for _, resource := range data.GetResourceMetrics() {
		instance := textOf(resource.GetResource().GetAttributes(), "service.instance.id")
		if instance == "" {
			continue
		}
		for _, scope := range resource.GetScopeMetrics() {
			for _, metric := range scope.GetMetrics() {
				if metric.GetName() != requests {
					continue
				}
				sum := metric.GetSum()
				for _, point := range sum.GetDataPoints() {
					m.add(instance, sum.GetAggregationTemporality(), point, now)
				}
			}
		}
	}
}

func (m *Memory) add(instance string, temporality metricspb.AggregationTemporality, point *metricspb.NumberDataPoint, now time.Time) {
	count := point.GetAsDouble() + float64(point.GetAsInt())
	at := time.Unix(0, int64(point.GetTimeUnixNano())).UTC() //nolint:gosec // a time past 2262 is cut, and nothing that far is asked for.
	calls := count
	if temporality == metricspb.AggregationTemporality_AGGREGATION_TEMPORALITY_CUMULATIVE {
		key := series{instance: instance, attributes: keyOf(point.GetAttributes()), start: point.GetStartTimeUnixNano()}
		// A series seen before counts what came since; a series that counts
		// less started again.
		if before, seen := m.totals[key]; seen && before.count <= count {
			calls = count - before.count
		}
		m.totals[key] = total{count: count, at: now}
	}
	minutes := m.calls[instance]
	if minutes == nil {
		minutes = map[time.Time]float64{}
		m.calls[instance] = minutes
	}
	minutes[at.Truncate(time.Minute)] += calls
}

// forget drops the minutes before since, and the counts not heard of since.
func (m *Memory) forget(since time.Time) {
	for instance, minutes := range m.calls {
		for minute := range minutes {
			if minute.Before(since) {
				delete(minutes, minute)
			}
		}
		if len(minutes) == 0 {
			delete(m.calls, instance)
		}
	}
	for key, last := range m.totals {
		if last.at.Before(since) {
			delete(m.totals, key)
		}
	}
}

// Answer gives the requests per second of each proxy in each minute it heard
// of from the question's After until its Until.
func (m *Memory) Answer(_ context.Context, question observability.Question) ([]observability.Series, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var answer []observability.Series
	for _, instance := range question.ServiceInstanceIDs {
		var points []observability.Point
		for minute, calls := range m.calls[instance] {
			if !minute.Before(question.After) && minute.Before(question.Until) {
				points = append(points, observability.Point{At: minute, Value: calls / question.Step.Seconds()})
			}
		}
		if len(points) > 0 {
			slices.SortFunc(points, func(a, b observability.Point) int { return a.At.Compare(b.At) })
			answer = append(answer, observability.Series{ServiceInstanceID: instance, Points: points})
		}
	}
	return answer, nil
}

func textOf(attributes []*commonpb.KeyValue, key string) string {
	for _, attribute := range attributes {
		if attribute.GetKey() == key {
			return attribute.GetValue().GetStringValue()
		}
	}
	return ""
}

// keyOf is the same for the same attributes in any order.
func keyOf(attributes []*commonpb.KeyValue) string {
	sorted := slices.SortedFunc(slices.Values(attributes), func(a, b *commonpb.KeyValue) int { return cmp.Compare(a.GetKey(), b.GetKey()) })
	// Marshalling a message of only these fields cannot fail.
	key, _ := proto.MarshalOptions{Deterministic: true}.Marshal(&commonpb.KeyValueList{Values: sorted})
	return string(key)
}
