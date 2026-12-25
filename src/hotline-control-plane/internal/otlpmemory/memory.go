// Package otlpmemory is an observability source kept in memory, for tests,
// the demo and trying Hotline on one computer, never for real use. It takes
// the OTLP that proxies send over HTTP, keeps how many calls each proxy made
// in each minute of the last two hours, and answers questions about them.
package otlpmemory

import (
	"cmp"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"errors"
	"io"
	"math"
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
	// minute is how long each count of calls is.
	minute = time.Minute
	// mostProxies, mostKept and mostAllKept bound what it keeps: proxies, and
	// the points it remembers of each and of all.
	mostProxies = 10000
	mostKept    = 50000
	mostAllKept = 500000
	// mostBody is the most a request may hold, packed or not.
	mostBody = 4 << 20
	requests = "http.client.requests"
)

// Source keeps the calls of each proxy. It is an http.Handler for the OTLP
// paths /v1/metrics, /v1/logs and /v1/traces: it keeps only the metrics.
type Source struct {
	now func() time.Time
	// started is when it started: a series that started before counted calls
	// it never heard of.
	started time.Time

	mu sync.Mutex
	// calls is how many calls each proxy made, by its service.instance.id,
	// in each minute, by when the minute starts.
	calls map[string]map[time.Time]float64
	// totals is, by proxy, the last point of each series that counts since a
	// start, to learn how many calls it adds and leave out one sent late, and
	// each point of the calls of a send, to leave out one sent again.
	totals map[string]map[series]total
	// kept is how many points totals holds.
	kept int
}

// series is one series of counts of a proxy, by a hash of its attributes,
// so a key is small whatever they hold, and by its start. For the calls of a
// send, it is one point of the series, also by its time.
type series struct {
	attributes [sha256.Size]byte
	sinceStart bool
	start, at  uint64
}

// total is the count of a series as it was sent at.
type total struct {
	count float64
	at    time.Time
}

// New is an empty Source that tells the time with now.
func New(now func() time.Time) *Source {
	return &Source{now: now, started: now(), calls: map[string]map[time.Time]float64{}, totals: map[string]map[series]total{}}
}

func (m *Source) proxies() map[string]bool {
	known := map[string]bool{}
	for instance := range m.calls {
		known[instance] = true
	}
	for instance := range m.totals {
		known[instance] = true
	}
	return known
}

func (m *Source) ServeHTTP(w http.ResponseWriter, r *http.Request) {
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
func (m *Source) take(data *metricspb.MetricsData) {
	m.mu.Lock()
	defer m.mu.Unlock()
	now := m.now()
	m.forget(now.Add(-keep))
	known := m.proxies()
	for _, resource := range data.GetResourceMetrics() {
		instance := textOf(resource.GetResource().GetAttributes(), "service.instance.id")
		if instance == "" || (!known[instance] && len(known) >= mostProxies) {
			continue
		}
		known[instance] = true
		for _, scope := range resource.GetScopeMetrics() {
			for _, metric := range scope.GetMetrics() {
				sum := metric.GetSum()
				if metric.GetName() != requests || !sum.GetIsMonotonic() {
					continue
				}
				for _, point := range sum.GetDataPoints() {
					m.add(instance, sum.GetAggregationTemporality(), point, now)
				}
			}
		}
	}
}

// add adds the calls of one point. A point that counts the calls of its
// send adds them all. A point that counts since a start adds what came since
// the series' last count, or all when the series started again, or started
// after the Source did and within the keep before now, so none of its
// counts can have been forgotten: the first count of a series that started
// before adds nothing, as it holds calls the Source never heard of or forgot.
// Either adds nothing when it was sent before, as a send that is tried
// again, or is one point too many to remember.
func (m *Source) add(instance string, temporality metricspb.AggregationTemporality, point *metricspb.NumberDataPoint, now time.Time) {
	count := point.GetAsDouble() + float64(point.GetAsInt())
	at := time.Unix(0, int64(point.GetTimeUnixNano())).UTC() //nolint:gosec // a time past 2262 is cut, and nothing that far is taken.
	if math.IsNaN(count) || math.IsInf(count, 0) || count < 0 || at.Before(now.Add(-keep)) || at.After(now.Add(minute)) {
		return
	}
	key := series{attributes: keyOf(point.GetAttributes()), start: point.GetStartTimeUnixNano()}
	switch temporality {
	case metricspb.AggregationTemporality_AGGREGATION_TEMPORALITY_DELTA:
		key.at = point.GetTimeUnixNano()
	case metricspb.AggregationTemporality_AGGREGATION_TEMPORALITY_CUMULATIVE:
		key.sinceStart = true
	default:
		return
	}
	before, seen, later := m.remember(instance, key, total{count: count, at: at})
	if !later {
		return
	}
	calls := count
	if key.sinceStart {
		start := time.Unix(0, int64(key.start)).UTC() //nolint:gosec // as for at.
		switch {
		case seen && before.count <= count:
			calls = count - before.count
		case !seen && start.Before(latest(m.started, now.Add(-keep))):
			return
		}
	}
	minutes := m.calls[instance]
	if minutes == nil {
		minutes = map[time.Time]float64{}
		m.calls[instance] = minutes
	}
	minutes[at.Truncate(minute)] += calls
}

// remember keeps the last point of a series, and gives the one before, if
// any. It keeps nothing and gives false when the point is no later than the
// one before (for the calls of a send, when it is the same point), or is one
// too many.
func (m *Source) remember(instance string, key series, last total) (total, bool, bool) {
	all := m.totals[instance]
	if all == nil {
		all = map[series]total{}
		m.totals[instance] = all
	}
	before, seen := all[key]
	switch {
	case seen && !last.at.After(before.at):
		return before, seen, false
	case !seen && (len(all) >= mostKept || m.kept >= mostAllKept):
		return before, seen, false
	case !seen:
		m.kept++
	}
	all[key] = last
	return before, seen, true
}

func latest(a, b time.Time) time.Time {
	if a.After(b) {
		return a
	}
	return b
}

// forget drops the minutes before before, and the counts sent before it.
func (m *Source) forget(before time.Time) {
	for instance, minutes := range m.calls {
		for minute := range minutes {
			if minute.Before(before) {
				delete(minutes, minute)
			}
		}
		if len(minutes) == 0 {
			delete(m.calls, instance)
		}
	}
	for instance, all := range m.totals {
		for key, last := range all {
			if last.at.Before(before) {
				delete(all, key)
				m.kept--
			}
		}
		if len(all) == 0 {
			delete(m.totals, instance)
		}
	}
}

// Answer gives the requests per second of each proxy in each minute it heard
// of from the question's From until its Until.
func (m *Source) Answer(_ context.Context, question observability.Question) ([]observability.Series, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.forget(m.now().Add(-keep))
	var answer []observability.Series
	for _, instance := range question.ServiceInstanceIDs {
		var points []observability.Point
		for at, calls := range m.calls[instance] {
			if !at.Before(question.From) && at.Before(question.Until) {
				points = append(points, observability.Point{At: at, Value: calls / minute.Seconds()})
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
func keyOf(attributes []*commonpb.KeyValue) [sha256.Size]byte {
	sorted := slices.SortedFunc(slices.Values(attributes), func(a, b *commonpb.KeyValue) int { return cmp.Compare(a.GetKey(), b.GetKey()) })
	// Marshalling a message of only these fields cannot fail.
	key, _ := proto.MarshalOptions{Deterministic: true}.Marshal(&commonpb.KeyValueList{Values: sorted})
	return sha256.Sum256(key)
}
