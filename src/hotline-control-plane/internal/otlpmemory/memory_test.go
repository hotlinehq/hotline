package otlpmemory_test

import (
	"bytes"
	"compress/gzip"
	"context"
	"math"
	"net/http"
	"net/http/httptest"
	"slices"
	"strconv"
	"strings"
	"time"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	commonpb "go.opentelemetry.io/proto/otlp/common/v1"
	metricspb "go.opentelemetry.io/proto/otlp/metrics/v1"
	resourcepb "go.opentelemetry.io/proto/otlp/resource/v1"
	"google.golang.org/protobuf/proto"

	"hotline-control-plane/internal/observability"
	"hotline-control-plane/internal/otlpmemory"
)

var _ = Describe("Metrics kept in memory", func() {
	It("answer the requests per second of a proxy that sends the calls of each minute", func() {
		sut := forMemory()
		sut.Sends("run-1", delta, sut.calls(9, 0, 120), sut.calls(9, 1, 30))

		Expect(sut.Asks("run-1")).To(Equal([]observability.Series{{ServiceInstanceID: "run-1", Points: []observability.Point{
			{At: sut.minute(9, 0), Value: 2}, {At: sut.minute(9, 1), Value: 0.5},
		}}}))
	})

	It("answer it for a proxy that sends its calls since it started", func() {
		sut := forMemory()
		sut.Sends("run-1", cumulative, sut.since(9, 0, sut.calls(9, 0, 60)), sut.since(9, 0, sut.calls(9, 1, 180)), sut.since(9, 0, sut.calls(9, 2, 180)))

		Expect(sut.PointsOf("run-1")).To(Equal([]float64{1, 2, 0}), "a series that started in its first minute counts from zero")
	})

	It("count all of the first count of a series that started after the source did", func() {
		sut := forMemory()
		sut.Sends("run-1", cumulative, sut.since(8, 59, sut.calls(9, 0, 90)))

		Expect(sut.PointsOf("run-1")).To(Equal([]float64{1.5}), "started 30 seconds before the minute of its first count")
	})

	It("count all of a series that started after the source did, whichever of its counts comes first", func() {
		sut := forMemory()
		sut.Sends("run-1", cumulative, sut.since(9, 0, sut.calls(9, 1, 90)))
		sut.Sends("run-1", cumulative, sut.since(9, 0, sut.calls(9, 0, 30)))

		Expect(sut.PointsOf("run-1")).To(Equal([]float64{1.5}), "the earlier count, late, adds nothing more")
	})

	It("count nothing for the first count of a series that started more than two hours ago", func() {
		sut := forMemory()
		sut.now = sut.minute(11, 30)
		sut.Sends("run-1", cumulative, sut.since(9, 0, sut.calls(11, 29, 6000)), sut.since(9, 0, sut.calls(11, 30, 6060)))

		Expect(sut.Last("run-1")).To(Equal(observability.Point{At: sut.minute(11, 30), Value: 1}))
		Expect(sut.Count("run-1")).To(Equal(1))
	})

	It("count nothing for the first count of a series that started before the source did", func() {
		sut := forMemory()
		sut.Sends("run-1", cumulative, sut.calls(9, 0, 6000), sut.calls(9, 1, 6060))

		Expect(sut.Asks("run-1")).To(Equal([]observability.Series{{ServiceInstanceID: "run-1", Points: []observability.Point{
			{At: sut.minute(9, 1), Value: 1},
		}}}))
	})

	It("count from zero again when a proxy starts over", func() {
		sut := forMemory()
		sut.Sends("run-1", cumulative, sut.since(9, 0, sut.calls(9, 0, 600)))
		sut.Sends("run-1", cumulative, sut.since(9, 1, sut.calls(9, 1, 60)))
		sut.Sends("run-1", cumulative, sut.since(9, 0, sut.calls(9, 2, 120)))

		Expect(sut.PointsOf("run-1")).To(Equal([]float64{10, 1, 2}), "a series of a new start, and one that counts less")
	})

	It("count a count sent again late only once", func() {
		sut := forMemory()
		sut.Sends("run-1", cumulative, sut.since(9, 0, sut.calls(9, 0, 60)), sut.since(9, 0, sut.calls(9, 1, 180)))
		sut.Sends("run-1", cumulative, sut.since(9, 0, sut.calls(9, 0, 60)), sut.since(9, 0, sut.calls(9, 1, 180)))
		sut.Sends("run-1", cumulative, sut.since(9, 0, sut.calls(9, 2, 240)))

		Expect(sut.PointsOf("run-1")).To(Equal([]float64{1, 2, 1}))
	})

	It("count calls sent again only once", func() {
		sut := forMemory()
		sut.Sends("run-1", delta, sut.calls(9, 0, 60), sut.withRoute("/orders", sut.calls(9, 0, 60)))
		sut.Sends("run-1", delta, sut.calls(9, 0, 60), sut.withRoute("/orders", sut.calls(9, 0, 60)))
		sut.Sends("run-1", delta, sut.calls(9, 1, 120))

		Expect(sut.PointsOf("run-1")).To(Equal([]float64{2, 2}))
	})

	It("leave out counts that are no counts", func() {
		sut := forMemory()
		sut.Sends("run-1", delta, sut.calls(9, 0, 60), sut.calls(9, 0, -60), sut.valued(math.NaN(), sut.calls(9, 0, 0)),
			sut.valued(math.Inf(1), sut.calls(9, 0, 0)), sut.notMonotonic(sut.calls(9, 0, 60)))
		sut.Sends("run-1", unspecified, sut.calls(9, 0, 60))

		Expect(sut.PointsOf("run-1")).To(Equal([]float64{1}))
	})

	It("take only points of the last two hours, and none from the future", func() {
		sut := forMemory()
		sut.now = sut.minute(10, 30)
		sut.Sends("run-1", delta, sut.calls(8, 29, 60), sut.calls(9, 0, 60), sut.calls(10, 31, 60), sut.calls(23, 0, 60))

		Expect(sut.Minutes("run-1")).To(Equal([]time.Time{sut.minute(9, 0)}))
	})

	It("count the calls of a send that comes late", func() {
		sut := forMemory()
		sut.Sends("run-1", delta, sut.calls(9, 1, 120))
		sut.Sends("run-1", delta, sut.calls(9, 0, 60))

		Expect(sut.PointsOf("run-1")).To(Equal([]float64{1, 2}))
	})

	It("remember at most 500000 points of all proxies, and again once they are forgotten", func() {
		sut := forMemory()
		for proxy := range 10 {
			sut.SendsMany(proxy, 1, 50000)
		}
		sut.SendsMany(10, 1, 1)
		Expect(sut.Asks("run-9")).To(HaveLen(1))
		Expect(sut.Asks("run-10")).To(BeEmpty())

		sut.now = sut.minute(11, 31)
		sut.SendsMany(10, 1, 1)
		Expect(sut.asksFrom(11, "run-10")).To(HaveLen(1))
	})

	It("take at most 10000 proxies, and remember 50000 points of each", func() {
		sut := forMemory()
		sut.SendsMany(0, 10001, 1)
		sut.SendsMany(0, 1, 50001)

		Expect(sut.Asks("run-10000")).To(BeEmpty())
		Expect(sut.PointsOf("run-9999")).To(Equal([]float64{1}))
		Expect(sut.PointsOf("run-0")).To(Equal([]float64{50000}), "the calls of 50000 series, as the first came twice")
	})

	It("know a series by its attributes in any order", func() {
		sut := forMemory()
		sut.Sends("run-1", cumulative, sut.since(9, 0, sut.withAttributes(sut.calls(9, 0, 60), "http.route", "/orders", "http.request.method", "GET")))
		sut.Sends("run-1", cumulative, sut.since(9, 0, sut.withAttributes(sut.calls(9, 1, 180), "http.request.method", "GET", "http.route", "/orders")))

		Expect(sut.PointsOf("run-1")).To(Equal([]float64{1, 2}))
	})

	It("sum the calls of every attribute, and of both kinds of number", func() {
		sut := forMemory()
		sut.Sends("run-1", delta, sut.calls(9, 0, 60), sut.withRoute("/orders", sut.calls(9, 0, 60)), sut.double(sut.calls(9, 0, 60)))

		Expect(sut.PointsOf("run-1")).To(Equal([]float64{3}))
	})

	It("answer only the proxies asked about, in the order asked, and only those with points", func() {
		sut := forMemory()
		sut.Sends("run-1", delta, sut.calls(9, 0, 60))
		sut.Sends("run-2", delta, sut.calls(9, 0, 120))
		sut.Sends("run-3", delta, sut.calls(9, 0, 180))

		Expect(sut.Asks("run-2", "run-4", "run-1")).To(HaveExactElements(
			HaveField("ServiceInstanceID", "run-2"), HaveField("ServiceInstanceID", "run-1")))
	})

	It("answer only the minutes asked about", func() {
		sut := forMemory()
		sut.Sends("run-1", delta, sut.calls(8, 59, 60), sut.calls(9, 0, 120), sut.calls(10, 0, 180))

		Expect(sut.PointsOf("run-1")).To(Equal([]float64{2}), "from 9:00 until 10:00")
	})

	It("forget what is older than two hours", func() {
		sut := forMemory()
		sut.now = sut.minute(9, 0)
		sut.Sends("run-1", delta, sut.calls(9, 0, 60))
		sut.Sends("run-1", cumulative, sut.since(9, 0, sut.calls(9, 0, 60)))
		sut.now = sut.minute(11, 1)
		Expect(sut.Asks("run-1")).To(BeEmpty(), "it answers nothing older")

		sut.Sends("run-1", cumulative, sut.since(9, 0, sut.calls(9, 59, 120)))
		Expect(sut.Asks("run-1")).To(BeEmpty(), "the earlier count is forgotten too, so a late count adds nothing, not all since its start")
	})

	It("leave out other metrics, and those of no proxy", func() {
		sut := forMemory()
		sut.Sends("run-1", delta, sut.named("http.client.request.duration", sut.calls(9, 0, 60)))
		sut.Sends("", delta, sut.calls(9, 0, 60))

		Expect(sut.Asks("run-1", "")).To(BeEmpty())
	})

	It("take metrics in gzip", func() {
		sut := forMemory()

		Expect(sut.Post("/v1/metrics", sut.gzip(sut.request("run-1", delta, sut.calls(9, 0, 60))), "gzip")).To(Equal(http.StatusOK))
		Expect(sut.PointsOf("run-1")).To(Equal([]float64{1}))
	})

	It("take records and traces, and keep none", func() {
		sut := forMemory()

		Expect(sut.Post("/v1/logs", []byte{}, "")).To(Equal(http.StatusOK))
		Expect(sut.Post("/v1/traces", []byte{}, "")).To(Equal(http.StatusOK))
	})

	It("refuse what is not OTLP in protobuf, or is too big", func() {
		sut := forMemory()

		Expect(sut.PostAs("/v1/metrics", []byte("{}"), "application/json", "")).To(Equal(http.StatusUnsupportedMediaType))
		Expect(sut.Post("/v1/metrics", []byte("not protobuf"), "")).To(Equal(http.StatusBadRequest))
		Expect(sut.Post("/v1/metrics", []byte("not gzip"), "gzip")).To(Equal(http.StatusBadRequest))
		Expect(sut.Post("/v1/metrics", []byte{}, "br")).To(Equal(http.StatusUnsupportedMediaType))
		Expect(sut.Post("/v1/traces", make([]byte, 5<<20), "")).To(Equal(http.StatusRequestEntityTooLarge))
		Expect(sut.Post("/v1/metrics", sut.gzip(make([]byte, 5<<20)), "gzip")).To(Equal(http.StatusRequestEntityTooLarge))
	})

	It("know no other paths", func() {
		sut := forMemory()

		Expect(sut.Post("/v1/profiles", []byte{}, "")).To(Equal(http.StatusNotFound))
		Expect(sut.Get("/v1/metrics")).To(Equal(http.StatusNotFound))
	})
})

const (
	delta       = metricspb.AggregationTemporality_AGGREGATION_TEMPORALITY_DELTA
	cumulative  = metricspb.AggregationTemporality_AGGREGATION_TEMPORALITY_CUMULATIVE
	unspecified = metricspb.AggregationTemporality_AGGREGATION_TEMPORALITY_UNSPECIFIED
)

// forMemory is a source started at 8:30, at 9:30 now.
func forMemory() *memorySUT {
	s := &memorySUT{now: time.Date(2026, 12, 25, 8, 30, 0, 0, time.UTC)}
	s.memory = otlpmemory.New(func() time.Time { return s.now })
	s.now = s.minute(9, 30)
	s.server = httptest.NewServer(s.memory)
	DeferCleanup(s.server.Close)
	return s
}

// memorySUT is the in-memory source, as proxies send to it over HTTP and the
// control plane asks it questions.
type memorySUT struct {
	memory *otlpmemory.Source
	server *httptest.Server
	now    time.Time
}

// Sends has the proxy of the service instance ID send the points of
// http.client.requests in one request.
func (s *memorySUT) Sends(instance string, temporality metricspb.AggregationTemporality, points ...*metricspb.Metric) {
	Expect(s.Post("/v1/metrics", s.request(instance, temporality, points...), "")).WithOffset(1).To(Equal(http.StatusOK))
}

// Asks asks for the requests per second of the proxies from 9:00 until 10:00.
func (s *memorySUT) Asks(instances ...string) []observability.Series {
	return s.asksFrom(9, instances...)
}

func (s *memorySUT) asksFrom(hour int, instances ...string) []observability.Series {
	answer, err := s.memory.Answer(context.Background(), observability.Question{
		Measure: observability.RequestsPerSecond, ServiceInstanceIDs: instances,
		From: s.minute(hour, 0), Until: s.minute(hour+1, 0), Step: time.Minute,
	})
	Expect(err).WithOffset(2).NotTo(HaveOccurred())
	return answer
}

// Last is the last point of one proxy from 11:00 until 12:00.
func (s *memorySUT) Last(instance string) observability.Point {
	answer := s.asksFrom(11, instance)
	Expect(answer).WithOffset(1).To(HaveLen(1))
	return answer[0].Points[len(answer[0].Points)-1]
}

// Count is how many points one proxy has from 11:00 until 12:00.
func (s *memorySUT) Count(instance string) int {
	answer := s.asksFrom(11, instance)
	Expect(answer).WithOffset(1).To(HaveLen(1))
	return len(answer[0].Points)
}

// Minutes is when the points of one proxy start, from 9:00 until 10:00.
func (s *memorySUT) Minutes(instance string) []time.Time {
	var minutes []time.Time
	for _, series := range s.Asks(instance) {
		for _, point := range series.Points {
			minutes = append(minutes, point.At)
		}
	}
	return minutes
}

// SendsMany sends a count since the minute before now, at that minute, for
// each of proxies run-first and on, with the series of each told apart by a
// route.
func (s *memorySUT) SendsMany(first, proxies, series int) {
	var data metricspb.MetricsData
	before := s.now.Add(-time.Minute)
	for proxy := first; proxy < first+proxies; proxy++ {
		metric := s.since(before.Hour(), before.Minute(), s.calls(before.Hour(), before.Minute(), 60))
		points := metric.GetSum().GetDataPoints()
		metric.GetSum().DataPoints = nil
		for route := range series {
			point := proto.CloneOf(points[0])
			point.Attributes = []*commonpb.KeyValue{text("http.route", "/"+strconv.Itoa(route))}
			metric.GetSum().DataPoints = append(metric.GetSum().DataPoints, point)
		}
		metric.GetSum().AggregationTemporality = cumulative
		data.ResourceMetrics = append(data.ResourceMetrics, &metricspb.ResourceMetrics{
			Resource:     &resourcepb.Resource{Attributes: []*commonpb.KeyValue{text("service.instance.id", "run-"+strconv.Itoa(proxy))}},
			ScopeMetrics: []*metricspb.ScopeMetrics{{Metrics: []*metricspb.Metric{metric}}},
		})
	}
	body, err := proto.Marshal(&data)
	Expect(err).WithOffset(1).NotTo(HaveOccurred())
	Expect(s.Post("/v1/metrics", body, "")).WithOffset(1).To(Equal(http.StatusOK))
}

// PointsOf is the values of the points of one proxy, from 9:00 until 10:00.
func (s *memorySUT) PointsOf(instance string) []float64 {
	var values []float64
	for _, series := range s.Asks(instance) {
		for _, point := range series.Points {
			values = append(values, point.Value)
		}
	}
	return values
}

func (s *memorySUT) Get(path string) int {
	return s.call(http.MethodGet, path, nil, "", "")
}

func (s *memorySUT) Post(path string, body []byte, encoding string) int {
	return s.call(http.MethodPost, path, body, "application/x-protobuf", encoding)
}

func (s *memorySUT) PostAs(path string, body []byte, contentType, encoding string) int {
	return s.call(http.MethodPost, path, body, contentType, encoding)
}

func (s *memorySUT) call(method, path string, body []byte, contentType, encoding string) int {
	request, err := http.NewRequestWithContext(context.Background(), method, s.server.URL+path, bytes.NewReader(body))
	Expect(err).WithOffset(2).NotTo(HaveOccurred())
	if contentType != "" {
		request.Header.Set("Content-Type", contentType)
	}
	if encoding != "" {
		request.Header.Set("Content-Encoding", encoding)
	}
	response, err := s.server.Client().Do(request)
	Expect(err).WithOffset(2).NotTo(HaveOccurred())
	Expect(response.Body.Close()).To(Succeed())
	return response.StatusCode
}

func (*memorySUT) minute(hour, minute int) time.Time {
	return time.Date(2026, 12, 25, hour, minute, 0, 0, time.UTC)
}

// calls is a point of http.client.requests sent at 30 seconds past the
// minute, by a proxy started at 8:00.
func (s *memorySUT) calls(hour, minute int, count int64) *metricspb.Metric {
	return &metricspb.Metric{Name: "http.client.requests", Data: &metricspb.Metric_Sum{Sum: &metricspb.Sum{
		IsMonotonic: true,
		DataPoints: []*metricspb.NumberDataPoint{{
			StartTimeUnixNano: uint64(s.minute(8, 0).UnixNano()),
			TimeUnixNano:      uint64(s.minute(hour, minute).Add(30 * time.Second).UnixNano()),
			Value:             &metricspb.NumberDataPoint_AsInt{AsInt: count},
		}},
	}}}
}

func (s *memorySUT) since(hour, minute int, metric *metricspb.Metric) *metricspb.Metric {
	metric.GetSum().GetDataPoints()[0].StartTimeUnixNano = uint64(s.minute(hour, minute).UnixNano())
	return metric
}

func (s *memorySUT) withRoute(route string, metric *metricspb.Metric) *metricspb.Metric {
	return s.withAttributes(metric, "http.route", route)
}

// withAttributes gives the point the attributes, as name and value pairs.
func (*memorySUT) withAttributes(metric *metricspb.Metric, pairs ...string) *metricspb.Metric {
	point := metric.GetSum().GetDataPoints()[0]
	for pair := range slices.Chunk(pairs, 2) {
		point.Attributes = append(point.Attributes, text(pair[0], pair[len(pair)-1]))
	}
	return metric
}

func (*memorySUT) double(metric *metricspb.Metric) *metricspb.Metric {
	point := metric.GetSum().GetDataPoints()[0]
	point.Attributes = []*commonpb.KeyValue{text("http.route", "/double")}
	point.Value = &metricspb.NumberDataPoint_AsDouble{AsDouble: float64(point.GetAsInt())}
	return metric
}

func (*memorySUT) valued(value float64, metric *metricspb.Metric) *metricspb.Metric {
	metric.GetSum().GetDataPoints()[0].Value = &metricspb.NumberDataPoint_AsDouble{AsDouble: value}
	return metric
}

func (*memorySUT) notMonotonic(metric *metricspb.Metric) *metricspb.Metric {
	metric.GetSum().IsMonotonic = false
	return metric
}

func (*memorySUT) named(name string, metric *metricspb.Metric) *metricspb.Metric {
	metric.Name = name
	return metric
}

// request is what a proxy sends: its resource, then the points. Each metric
// gets the temporality.
func (*memorySUT) request(instance string, temporality metricspb.AggregationTemporality, points ...*metricspb.Metric) []byte {
	resource := &resourcepb.Resource{Attributes: []*commonpb.KeyValue{text("service.name", "hotline-proxy")}}
	if instance != "" {
		resource.Attributes = append(resource.Attributes, text("service.instance.id", instance))
	}
	for _, point := range points {
		if sum := point.GetSum(); sum != nil {
			sum.AggregationTemporality = temporality
		}
	}
	body, err := proto.Marshal(&metricspb.MetricsData{ResourceMetrics: []*metricspb.ResourceMetrics{{
		Resource: resource, ScopeMetrics: []*metricspb.ScopeMetrics{{Metrics: points}},
	}}})
	Expect(err).WithOffset(2).NotTo(HaveOccurred())
	return body
}

func (*memorySUT) gzip(body []byte) []byte {
	var packed bytes.Buffer
	writer := gzip.NewWriter(&packed)
	_, err := writer.Write(body)
	Expect(err).WithOffset(1).NotTo(HaveOccurred())
	Expect(writer.Close()).WithOffset(1).To(Succeed())
	return packed.Bytes()
}

func text(key, value string) *commonpb.KeyValue {
	return &commonpb.KeyValue{Key: key, Value: &commonpb.AnyValue{Value: &commonpb.AnyValue_StringValue{StringValue: strings.Clone(value)}}}
}
