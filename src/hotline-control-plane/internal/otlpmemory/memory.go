// Package otlpmemory is an observability source kept in memory, for tests,
// the demo and trying Hotline on one computer, never for real use. It takes
// the OTLP that proxies send over HTTP, keeps each minute of the last two
// hours of the metrics the measures of package observability read, and
// answers questions about them.
package otlpmemory

import (
	"cmp"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"maps"
	"math"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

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
	// the values it holds of each and of all. A minute of a line, each series
	// of a gauge in it and the last point of a series are one value each, and
	// so are each 8 buckets of a histogram, which take about as much room.
	// A proxy's three ingresses of 160 buckets over two hours then hold
	// about 7,300.
	mostProxies = 10000
	mostKept    = 50000
	mostAllKept = 500000
	// mostBody is the most a request may hold, packed or not.
	mostBody = 4 << 20
	// bucketsAValue is how many buckets of a histogram are one value.
	bucketsAValue = 8
	// mostLabel is the most bytes of a label's value it keeps: with the
	// counts above, the text it holds stays within a few hundred megabytes
	// whatever a sender sends.
	mostLabel = 256
	// mostID is the most characters of a proxy id it takes, the most a
	// question can name (serviceInstanceIds in adminapi/openapi.yaml), so an id no one
	// can ask about takes no place of a proxy.
	mostID = 100
)

// Source keeps the metrics of each proxy. It is an http.Handler for the OTLP
// paths /v1/metrics, /v1/logs and /v1/traces: it keeps only the metrics.
type Source struct {
	now func() time.Time
	// started is when it started: a series that started before counted what
	// it never heard of.
	started time.Time
	// readings are what the measures read, by the metric they read.
	readings map[string]observability.Reading

	mu sync.Mutex
	// minutes are, for each proxy by its service.instance.id, what each line
	// of a measure holds in each minute, by when the minute starts.
	minutes map[string]map[line]map[time.Time]*cell
	// totals is, by proxy, the last point of each series that counts since a
	// start, to learn what it adds and leave out one sent late, and each point
	// of the counts of a send, to leave out one sent again.
	totals map[string]map[series]total
	// held is how many values it holds of each proxy, and allHeld of all.
	held    map[string]int
	allHeld int
	// forgot is when it last forgot what is older than keep, as a send
	// forgets at most once a minute.
	forgot time.Time
}

// line is one line of a measure: its metric, and the values of the
// attributes the measure splits it by, in the reading's order, each quoted
// as Go quotes a string and ended by a zero byte, which a quoted value
// never holds, so any value comes back as it was.
type line struct {
	metric, labels string
}

// cell is what one line holds in one minute: a counter's growth, each
// series' highest and lowest of a gauge, by series, or the values a
// histogram counted.
type cell struct {
	growth          float64
	highest, lowest map[[sha256.Size]byte]float64
	counted         *buckets
	// last is the newest point of each series of a gauge in the minute, and
	// newest the time of the newest of them all.
	last   map[[sha256.Size]byte]sample
	newest time.Time
}

// sample is a value of a gauge at its time.
type sample struct {
	at    time.Time
	value float64
}

// series is one series of a proxy, by a hash of its metric's name and its
// attributes, so a key is small whatever they hold, and by its start. For
// the counts of a send, it is one point of the series, also by its time.
type series struct {
	attributes [sha256.Size]byte
	sinceStart bool
	start, at  uint64
}

// total is the count, or the histogram, of a series as it was sent at.
type total struct {
	count   float64
	counted *buckets
	at      time.Time
}

// New is an empty Source that tells the time with now.
func New(now func() time.Time) *Source {
	readings := map[string]observability.Reading{}
	for _, measure := range observability.Measures() {
		readings[measure.Reads().Metric] = measure.Reads()
	}
	return &Source{now: now, started: now(), readings: readings, minutes: map[string]map[line]map[time.Time]*cell{}, totals: map[string]map[series]total{}, held: map[string]int{}}
}

func (m *Source) proxies() map[string]bool {
	known := map[string]bool{}
	for instance := range m.minutes {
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

// take keeps the points of the metrics the measures read, each in the
// minute it was sent in, and forgets what is older than keep.
func (m *Source) take(data *metricspb.MetricsData) {
	m.mu.Lock()
	defer m.mu.Unlock()
	now := m.now()
	if now.Sub(m.forgot) >= minute {
		m.forget(now)
	}
	known := m.proxies()
	for _, resource := range data.GetResourceMetrics() {
		instance := textOf(resource.GetResource().GetAttributes(), "service.instance.id")
		if instance == "" || utf8.RuneCountInString(instance) > mostID || (!known[instance] && len(known) >= mostProxies) {
			continue
		}
		known[instance] = true
		for _, scope := range resource.GetScopeMetrics() {
			for _, metric := range scope.GetMetrics() {
				m.takeMetric(instance, metric, now)
			}
		}
	}
}

// takeMetric keeps the points of one metric, if a measure reads it and it is
// of the kind the measure reads: a counter for a growth, a gauge or a sum
// that goes up and down for a gauge's values, an exponential histogram for
// the slowest calls.
func (m *Source) takeMetric(instance string, metric *metricspb.Metric, now time.Time) {
	reading, read := m.readings[metric.GetName()]
	if !read {
		return
	}
	switch reading.Way {
	case observability.PerSecond, observability.Count:
		if sum := metric.GetSum(); sum.GetIsMonotonic() {
			for _, point := range sum.GetDataPoints() {
				m.add(instance, reading, sum.GetAggregationTemporality(), point, now)
			}
		}
	case observability.Slowest5Percent:
		histogram := metric.GetExponentialHistogram()
		for _, point := range histogram.GetDataPoints() {
			m.addCounted(instance, reading, histogram.GetAggregationTemporality(), point, now)
		}
	default:
		points := metric.GetGauge().GetDataPoints()
		if sum := metric.GetSum(); sum != nil && !sum.GetIsMonotonic() {
			points = sum.GetDataPoints()
		}
		for _, point := range points {
			m.addValue(instance, reading, point, now)
		}
	}
}

// add adds the growth of one point of a counter. A point that counts the
// growth of its send adds it all. A point that counts since a start adds
// what came since the series' last count, or all when the series started
// again, or started after the Source did and within the keep before now, so
// none of its counts can have been forgotten: the first count of a series
// that started before adds nothing, as it holds what the Source never heard
// of or forgot. Either adds nothing when it was sent before, as a send that
// is tried again, or is one point too many to remember.
func (m *Source) add(instance string, reading observability.Reading, temporality metricspb.AggregationTemporality, point *metricspb.NumberDataPoint, now time.Time) {
	count := point.GetAsDouble() + float64(point.GetAsInt())
	at, fits := timeOf(point.GetTimeUnixNano(), now)
	if math.IsNaN(count) || math.IsInf(count, 0) || count < 0 || !fits {
		return
	}
	key, known := seriesOf(reading.Metric, point.GetAttributes(), point.GetStartTimeUnixNano(), point.GetTimeUnixNano(), temporality)
	if !known {
		return
	}
	before, seen, later := m.remember(instance, key, total{count: count, at: at})
	if !later {
		return
	}
	growth := count
	if key.sinceStart {
		switch {
		case seen && before.count <= count:
			growth = count - before.count
		case !seen && m.startedBefore(key.start, now):
			return
		}
	}
	if into, has := m.cellOf(instance, reading, point.GetAttributes(), at); has {
		into.growth += growth
	}
}

// addCounted adds the values one point of a histogram counted, as add adds a
// counter's growth.
func (m *Source) addCounted(instance string, reading observability.Reading, temporality metricspb.AggregationTemporality, point *metricspb.ExponentialHistogramDataPoint, now time.Time) {
	counted, valid := bucketsOf(point)
	at, fits := timeOf(point.GetTimeUnixNano(), now)
	if !valid || !fits {
		return
	}
	key, known := seriesOf(reading.Metric, point.GetAttributes(), point.GetStartTimeUnixNano(), point.GetTimeUnixNano(), temporality)
	if !known {
		return
	}
	// Only a series that counts since a start reads its last point's
	// buckets; a point of a send is kept only to leave it out when sent
	// again.
	last := total{at: at}
	if key.sinceStart {
		last.counted = counted
	}
	before, seen, later := m.remember(instance, key, last)
	if !later {
		return
	}
	if key.sinceStart {
		switch {
		case seen:
			counted = counted.since(before.counted)
		case m.startedBefore(key.start, now):
			return
		}
	}
	into, has := m.cellOf(instance, reading, point.GetAttributes(), at)
	if !has {
		return
	}
	sum := into.counted.with(counted)
	if more := sizeOf(sum) - sizeOf(into.counted); m.holds(instance, more) {
		into.counted = sum
	}
}

// addValue keeps one point of a gauge as the highest and lowest of its
// series in its minute, unless its series is one too many. A point sent
// again changes neither.
func (m *Source) addValue(instance string, reading observability.Reading, point *metricspb.NumberDataPoint, now time.Time) {
	value := point.GetAsDouble() + float64(point.GetAsInt())
	at, fits := timeOf(point.GetTimeUnixNano(), now)
	if math.IsNaN(value) || math.IsInf(value, 0) || !fits {
		return
	}
	into, has := m.cellOf(instance, reading, point.GetAttributes(), at)
	if !has {
		return
	}
	if at.After(into.newest) {
		into.newest = at
	}
	if into.highest == nil {
		into.highest, into.lowest, into.last = map[[sha256.Size]byte]float64{}, map[[sha256.Size]byte]float64{}, map[[sha256.Size]byte]sample{}
	}
	whole := keyOf(reading.Metric, point.GetAttributes())
	if _, known := into.highest[whole]; !known && !m.holds(instance, 1) {
		return
	}
	if highest, ok := into.highest[whole]; !ok || value > highest {
		into.highest[whole] = value
	}
	if lowest, ok := into.lowest[whole]; !ok || value < lowest {
		into.lowest[whole] = value
	}
	if last, ok := into.last[whole]; !ok || !at.Before(last.at) {
		into.last[whole] = sample{at: at, value: value}
	}
}

// timeOf is when a point was sent, and whether it is within the keep before
// now and at most a minute ahead.
func timeOf(nanoseconds uint64, now time.Time) (time.Time, bool) {
	at := time.Unix(0, int64(nanoseconds)).UTC() //nolint:gosec // a time past 2262 is cut, and nothing that far is taken.
	return at, !at.Before(now.Add(-keep)) && !at.After(now.Add(minute))
}

// seriesOf is the key of a point: the series and its start when it counts
// since a start, the point itself when it counts its send. Neither kind
// of temporality is unknown.
func seriesOf(metric string, attributes []*commonpb.KeyValue, start, at uint64, temporality metricspb.AggregationTemporality) (series, bool) {
	key := series{attributes: keyOf(metric, attributes), start: start}
	switch temporality {
	case metricspb.AggregationTemporality_AGGREGATION_TEMPORALITY_DELTA:
		key.at = at
	case metricspb.AggregationTemporality_AGGREGATION_TEMPORALITY_CUMULATIVE:
		key.sinceStart = true
	default:
		return key, false
	}
	return key, true
}

// startedBefore says whether a series started before the Source did, or more
// than the keep before now, so its first count holds what it never heard of.
func (m *Source) startedBefore(start uint64, now time.Time) bool {
	return time.Unix(0, int64(start)).UTC().Before(latest(m.started, now.Add(-keep))) //nolint:gosec // as for timeOf.
}

// cellOf is the cell of the line a point belongs to in the minute of at,
// and false when it is new and one too many.
func (m *Source) cellOf(instance string, reading observability.Reading, attributes []*commonpb.KeyValue, at time.Time) (*cell, bool) {
	values := make([]string, 0, len(reading.SplitBy))
	for _, name := range reading.SplitBy {
		values = append(values, strconv.Quote(cut(textOf(attributes, name))))
	}
	key := line{metric: reading.Metric, labels: strings.Join(values, "\x00")}
	if into := m.minutes[instance][key][at.Truncate(minute)]; into != nil {
		return into, true
	}
	// A cell that does not fit leaves no line behind.
	if !m.holds(instance, 1) {
		return nil, false
	}
	lines := m.minutes[instance]
	if lines == nil {
		lines = map[line]map[time.Time]*cell{}
		m.minutes[instance] = lines
	}
	cells := lines[key]
	if cells == nil {
		cells = map[time.Time]*cell{}
		lines[key] = cells
	}
	into := &cell{}
	cells[at.Truncate(minute)] = into
	return into, true
}

// holds takes more values for a proxy, or gives some back when more is
// below 0, and false when they are too many.
func (m *Source) holds(instance string, more int) bool {
	if more > 0 && (m.held[instance]+more > mostKept || m.allHeld+more > mostAllKept) {
		return false
	}
	m.held[instance] += more
	m.allHeld += more
	if m.held[instance] == 0 {
		delete(m.held, instance)
	}
	return true
}

// sizeOf is how many values a histogram holds: one for each 8 buckets.
func sizeOf(counted *buckets) int {
	if counted == nil {
		return 0
	}
	return (len(counted.counts) + bucketsAValue - 1) / bucketsAValue
}

// sizeOfCell is how many values a cell holds: itself, a gauge's series and a
// histogram's buckets.
func sizeOfCell(each *cell) int {
	return 1 + len(each.highest) + sizeOf(each.counted)
}

// remember keeps the last point of a series, and gives the one before, if
// any. It keeps nothing and gives false when the point is no later than the
// one before (for a point of a send, when it is the same point), or is one
// too many.
func (m *Source) remember(instance string, key series, last total) (total, bool, bool) {
	all := m.totals[instance]
	if all == nil {
		all = map[series]total{}
		m.totals[instance] = all
	}
	before, seen := all[key]
	more := 1 + sizeOf(last.counted)
	if seen {
		more = sizeOf(last.counted) - sizeOf(before.counted)
	}
	if (seen && !last.at.After(before.at)) || !m.holds(instance, more) {
		return before, seen, false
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

// forget drops the minutes more than the keep before now, and the points
// sent before them.
func (m *Source) forget(now time.Time) {
	m.forgot = now
	before := now.Add(-keep)
	for instance, lines := range m.minutes {
		for key, cells := range lines {
			for minute, each := range cells {
				if minute.Before(before) {
					m.holds(instance, -sizeOfCell(each))
					delete(cells, minute)
				}
			}
			if len(cells) == 0 {
				delete(lines, key)
			}
		}
		if len(lines) == 0 {
			delete(m.minutes, instance)
		}
	}
	for instance, all := range m.totals {
		for key, last := range all {
			if last.at.Before(before) {
				m.holds(instance, -1-sizeOf(last.counted))
				delete(all, key)
			}
		}
		if len(all) == 0 {
			delete(m.totals, instance)
		}
	}
}

// Answer gives the measure of each line of each proxy in each step it heard
// of from the question's From until its Until.
func (m *Source) Answer(_ context.Context, question observability.Question) ([]observability.Series, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.forget(m.now())
	reading := question.Measure.Reads()
	var answer []observability.Series
	for _, instance := range question.ServiceInstanceIDs {
		var lines []observability.Series
		for key, cells := range m.minutes[instance] {
			if key.metric != reading.Metric {
				continue
			}
			if points := pointsOf(reading.Way, cells, question); len(points) > 0 {
				lines = append(lines, observability.Series{ServiceInstanceID: instance, Labels: labelsOf(reading, key), Points: points})
			}
		}
		slices.SortFunc(lines, func(a, b observability.Series) int { return cmp.Compare(fmt.Sprint(a.Labels), fmt.Sprint(b.Labels)) })
		answer = append(answer, lines...)
	}
	return answer, nil
}

// labelsOf are the values a line is split by, by their attributes' names.
func labelsOf(reading observability.Reading, key line) map[string]string {
	if len(reading.SplitBy) == 0 {
		return nil
	}
	labels := map[string]string{}
	values := strings.Split(key.labels, "\x00")
	for n, name := range reading.SplitBy {
		// cellOf quoted each value, so it unquotes.
		labels[name], _ = strconv.Unquote(values[n])
	}
	return labels
}

// pointsOf works out a line's point of each step that has a minute.
func pointsOf(way observability.Way, cells map[time.Time]*cell, question observability.Question) []observability.Point {
	steps := map[time.Time][]*cell{}
	for at, each := range cells {
		if !at.Before(question.From) && at.Before(question.Until) {
			step := question.From.Add(at.Sub(question.From) / question.Step * question.Step)
			steps[step] = append(steps[step], each)
		}
	}
	var points []observability.Point
	for step, each := range steps {
		if value, has := measured(way, each, question.Step); has {
			points = append(points, observability.Point{At: step, Value: value})
		}
	}
	slices.SortFunc(points, func(a, b observability.Point) int { return a.At.Compare(b.At) })
	return points
}

// measured is the measure of the minutes of one step.
func measured(way observability.Way, cells []*cell, step time.Duration) (float64, bool) {
	switch way {
	case observability.PerSecond, observability.Count:
		var growth float64
		for _, each := range cells {
			growth += each.growth
		}
		if way == observability.PerSecond {
			return growth / step.Seconds(), true
		}
		return growth, true
	case observability.Slowest5Percent:
		var counted *buckets
		for _, each := range cells {
			counted = counted.with(each.counted)
		}
		return counted.quantile(0.95)
	case observability.NewestTime:
		var newest time.Time
		for _, each := range cells {
			newest = latest(newest, each.newest)
		}
		return float64(newest.UnixMilli()) / 1000, true
	default:
		return gauged(way, cells)
	}
}

// gauged is a gauge's highest or lowest in the minutes of one step: of its
// series together, the highest or lowest one, or their highest added up.
func gauged(way observability.Way, cells []*cell) (float64, bool) {
	var result float64
	has := false
	for _, each := range cells {
		// A minute whose one series did not fit holds no value.
		if len(each.highest) == 0 {
			continue
		}
		var value float64
		switch way {
		case observability.HighestSum:
			// The last of each series, as their highest may come at
			// different times in the minute.
			for _, last := range each.last {
				value += last.value
			}
		case observability.Lowest:
			value = slices.Min(slices.Collect(maps.Values(each.lowest)))
		default:
			value = slices.Max(slices.Collect(maps.Values(each.highest)))
		}
		switch {
		case !has:
			result = value
		case way == observability.Lowest:
			result = min(result, value)
		default:
			result = max(result, value)
		}
		has = true
	}
	return result, has
}

// cut keeps at most mostLabel bytes of a label's value, so the text a
// sender sends stays small in memory whatever it sends.
func cut(value string) string {
	if len(value) <= mostLabel {
		return value
	}
	// It cuts before a character, not inside one.
	n := mostLabel
	for n > 0 && !utf8.RuneStart(value[n]) {
		n--
	}
	return value[:n]
}

func textOf(attributes []*commonpb.KeyValue, key string) string {
	for _, attribute := range attributes {
		if attribute.GetKey() == key {
			return attribute.GetValue().GetStringValue()
		}
	}
	return ""
}

// keyOf is the same for the same metric and attributes, in any order.
func keyOf(metric string, attributes []*commonpb.KeyValue) [sha256.Size]byte {
	sorted := slices.SortedFunc(slices.Values(attributes), func(a, b *commonpb.KeyValue) int { return cmp.Compare(a.GetKey(), b.GetKey()) })
	// Marshalling a message of only these fields cannot fail.
	key, _ := proto.MarshalOptions{Deterministic: true}.Marshal(&commonpb.KeyValueList{Values: sorted})
	return sha256.Sum256(append([]byte(metric+"\x00"), key...))
}
