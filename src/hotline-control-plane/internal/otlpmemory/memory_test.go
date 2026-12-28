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

	It("take at most 10000 proxies, and hold 50000 values of each", func() {
		sut := forMemory()
		sut.SendsMany(0, 10001, 1)
		sut.SendsMany(0, 1, 50001)

		Expect(sut.Asks("run-10000")).To(BeEmpty())
		Expect(sut.PointsOf("run-9999")).To(Equal([]float64{1}))
		Expect(sut.PointsOf("run-0")).To(Equal([]float64{49999}),
			"the calls of 49999 series: each last point is a value, and so is their minute, and the first came twice")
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

	It("answer a gauge's highest in each minute, a line for each value of the attribute that splits it", func() {
		sut := forMemory()
		sut.Sends("run-1", cumulative,
			sut.upDown("http.server.active_requests", 9, 0, 3, "hotline.ingress", "connect"),
			sut.upDown("http.server.active_requests", 9, 0, 5, "hotline.ingress", "forward_proxy"))
		sut.Sends("run-1", cumulative, sut.upDown("http.server.active_requests", 9, 0, 3, "hotline.ingress", "connect"))
		sut.Sends("run-1", cumulative, sut.upDown("http.server.active_requests", 9, 2, 2, "hotline.ingress", "connect"))

		Expect(sut.AsksFor(observability.CallsInProgress, time.Minute, "run-1")).To(Equal([]observability.Series{
			{ServiceInstanceID: "run-1", Labels: map[string]string{"hotline.ingress": "connect"}, Points: []observability.Point{{At: sut.minute(9, 0), Value: 3}, {At: sut.minute(9, 2), Value: 2}}},
			{ServiceInstanceID: "run-1", Labels: map[string]string{"hotline.ingress": "forward_proxy"}, Points: []observability.Point{{At: sut.minute(9, 0), Value: 5}}},
		}), "the point sent again at 9:00 changes nothing")
	})

	It("hold at most 50000 values of a proxy over all its minutes, each minute of a line and each series in it being one", func() {
		sut := forMemory()
		var lines []*metricspb.Metric
		for n := range 30000 {
			lines = append(lines, sut.upDown("http.server.active_requests", 9, 0, 1, "hotline.ingress", strconv.Itoa(n)))
		}
		sut.Sends("run-1", cumulative, lines...)
		for n, line := range lines {
			lines[n] = sut.upDown("http.server.active_requests", 9, 1, 1, "hotline.ingress", line.GetSum().GetDataPoints()[0].GetAttributes()[0].GetValue().GetStringValue())
		}
		sut.Sends("run-1", cumulative, lines...)

		answer := sut.AsksFor(observability.CallsInProgress, time.Minute, "run-1")
		Expect(answer).To(HaveLen(25000), "each line's first minute holds the minute and its series")
		Expect(answer[0].Points).To(HaveLen(1), "no room is left for 9:01")
	})

	It("leave out a new series or histogram when its minute fits but the rest does not", func() {
		sut := forMemory()
		var lines []*metricspb.Metric
		for n := range 24998 {
			lines = append(lines, sut.upDown("http.server.active_requests", 9, 0, 1, "hotline.ingress", strconv.Itoa(n)))
		}
		lines = append(lines,
			sut.upDown("http.server.active_requests", 9, 0, 1, "hotline.ingress", "both", "server.port", "1"),
			sut.upDown("http.server.active_requests", 9, 0, 1, "hotline.ingress", "both", "server.port", "2"))
		sut.Sends("run-1", cumulative, lines...)
		sut.Sends("run-1", cumulative, sut.upDown("http.server.active_requests", 9, 1, 7, "hotline.ingress", "late"))
		Expect(sut.AsksFor(observability.CallsInProgress, time.Minute, "run-1")).To(HaveLen(24999), "the late line's minute is the last value, and its series does not fit")

		sut.Sends("run-2", cumulative, lines...)
		sut.Sends("run-2", cumulative, sut.since(9, 1, sut.durations(9, 1)))
		Expect(sut.AsksFor(observability.SlowestCallSeconds, time.Minute, "run-2")).To(BeEmpty(), "its last point is the last value, and its minute does not fit")
	})

	It("take new minutes of a proxy that held all it could once its old ones are forgotten", func() {
		sut := forMemory()
		sut.now = sut.minute(7, 59)
		var lines []*metricspb.Metric
		for n := range 30000 {
			lines = append(lines, sut.upDown("http.server.active_requests", 7, 58, 1, "hotline.ingress", strconv.Itoa(n)))
		}
		sut.Sends("run-1", cumulative, lines...)
		sut.now = sut.minute(9, 59)
		sut.Sends("run-1", cumulative, sut.upDown("http.server.active_requests", 9, 59, 7, "hotline.ingress", "late"))

		Expect(sut.AsksFor(observability.CallsInProgress, time.Minute, "run-1")).To(Equal([]observability.Series{
			{ServiceInstanceID: "run-1", Labels: map[string]string{"hotline.ingress": "late"}, Points: []observability.Point{{At: sut.minute(9, 59), Value: 7}}},
		}))
	})

	It("keep the point of a histogram's send without its buckets, so a proxy sending deltas keeps two hours", func() {
		sut := forMemory()
		for at := range 120 {
			sut.now = sut.minute(8, 0).Add(time.Duration(at+1) * time.Minute)
			var series []*metricspb.Metric
			for n := range 10 {
				series = append(series, sut.sendsDurations(8, at, strconv.Itoa(n)))
			}
			sut.Sends("run-1", delta, series...)
		}
		Expect(sut.AsksFor(observability.SlowestCallSeconds, time.Minute, "run-1")).NotTo(BeEmpty())
	})

	It("answer a line split by values that hold any character as they were sent", func() {
		sut := forMemory()
		sut.Sends("run-1", delta,
			sut.counter("hotline.exporter.dropped", 9, 0, 1, "hotline.exporter", "a\x00", "hotline.drop.reason", "b"),
			sut.counter("hotline.exporter.dropped", 9, 0, 2, "hotline.exporter", "a", "hotline.drop.reason", "\x00b"))

		Expect(sut.AsksFor(observability.RecordsLost, time.Minute, "run-1")).To(ConsistOf(
			observability.Series{ServiceInstanceID: "run-1", Labels: map[string]string{"hotline.exporter": "a\x00", "hotline.drop.reason": "b"}, Points: []observability.Point{{At: sut.minute(9, 0), Value: 1}}},
			observability.Series{ServiceInstanceID: "run-1", Labels: map[string]string{"hotline.exporter": "a", "hotline.drop.reason": "\x00b"}, Points: []observability.Point{{At: sut.minute(9, 0), Value: 2}}},
		))
	})

	It("add up a gauge's series where the measure asks for it, and take the lowest where it asks for that", func() {
		sut := forMemory()
		sut.Sends("run-1", cumulative,
			sut.gauge("go.memory.used", 9, 0, 100, "go.memory.type", "stack"),
			sut.gauge("go.memory.used", 9, 0, 900, "go.memory.type", "other"),
			sut.gauge("hotline.certificate.not_after", 9, 0, 2000, "hotline.certificate.use", "proxy.tls"),
			sut.gauge("hotline.certificate.not_after", 9, 1, 1000, "hotline.certificate.use", "proxy.tls"))

		Expect(sut.ValuesOf(observability.MemoryUsedBytes, time.Minute, "run-1")).To(Equal([]float64{1000}))
		Expect(sut.ValuesOf(observability.CertificateExpiry, 5*time.Minute, "run-1")).To(Equal([]float64{1000}))
	})

	It("take the highest total of a gauge's series over a wider step, each minute added up first", func() {
		sut := forMemory()
		sut.Sends("run-1", cumulative,
			sut.gauge("go.memory.used", 9, 0, 100, "go.memory.type", "stack"),
			sut.gauge("go.memory.used", 9, 0, 900, "go.memory.type", "other"))
		sut.Sends("run-1", cumulative,
			sut.gauge("go.memory.used", 9, 1, 900, "go.memory.type", "stack"),
			sut.gauge("go.memory.used", 9, 1, 100, "go.memory.type", "other"))

		Expect(sut.ValuesOf(observability.MemoryUsedBytes, 5*time.Minute, "run-1")).To(Equal([]float64{1000}), "not 1800, which the proxy never held")
	})

	It("add up the last value of each of a gauge's series in a minute of several sends", func() {
		sut := forMemory()
		sut.Sends("run-1", cumulative,
			sut.gauge("go.memory.used", 9, 0, 900, "go.memory.type", "stack"),
			sut.gauge("go.memory.used", 9, 0, 100, "go.memory.type", "other"))
		sut.Sends("run-1", cumulative,
			sut.later(sut.gauge("go.memory.used", 9, 0, 100, "go.memory.type", "stack")),
			sut.later(sut.gauge("go.memory.used", 9, 0, 900, "go.memory.type", "other")))

		Expect(sut.ValuesOf(observability.MemoryUsedBytes, time.Minute, "run-1")).To(Equal([]float64{1000}), "not 1800, which the proxy never held")
	})

	It("answer when a proxy last sent, the time of its newest point in each step", func() {
		sut := forMemory()
		sut.Sends("run-1", cumulative, sut.upDown("go.goroutine.count", 9, 0, 40))
		sut.Sends("run-1", cumulative, sut.upDown("go.goroutine.count", 9, 1, 41))

		Expect(sut.AsksFor(observability.LastSentAt, time.Minute, "run-1")).To(Equal([]observability.Series{
			{ServiceInstanceID: "run-1", Points: []observability.Point{
				{At: sut.minute(9, 0), Value: float64(sut.minute(9, 0).Add(30 * time.Second).Unix())},
				{At: sut.minute(9, 1), Value: float64(sut.minute(9, 1).Add(30 * time.Second).Unix())},
			}},
		}), "in seconds since 1970")
		Expect(sut.ValuesOf(observability.LastSentAt, 5*time.Minute, "run-1")).To(Equal([]float64{float64(sut.minute(9, 1).Add(30 * time.Second).Unix())}))
	})

	It("keep at most 256 bytes of a label's value, and leave out a proxy whose id is longer than a question can name", func() {
		sut := forMemory()
		long := strings.Repeat("a", 255) + "é" + strings.Repeat("a", 44)
		sut.Sends("run-1", delta,
			sut.counter("hotline.panics.caught", 9, 0, 1, "hotline.panic.place", long),
			sut.counter("hotline.panics.caught", 9, 0, 2, "hotline.panic.place", long+"b"))
		longest := strings.Repeat("b", 100)
		sut.Sends(longest, delta, sut.counter("hotline.panics.caught", 9, 0, 1, "hotline.panic.place", "check"))
		sut.Sends(longest+"b", delta, sut.counter("hotline.panics.caught", 9, 0, 1, "hotline.panic.place", "check"))

		Expect(sut.AsksFor(observability.PanicsCaught, time.Minute, "run-1", longest, longest+"b")).To(Equal([]observability.Series{
			{ServiceInstanceID: "run-1", Labels: map[string]string{"hotline.panic.place": long[:255]}, Points: []observability.Point{{At: sut.minute(9, 0), Value: 3}}},
			{ServiceInstanceID: longest, Labels: map[string]string{"hotline.panic.place": "check"}, Points: []observability.Point{{At: sut.minute(9, 0), Value: 1}}},
		}), "values cut to the same 256 bytes, before a character that does not fit, fall in one line")
	})

	It("count a counter's growth over each step, and its growth a second", func() {
		sut := forMemory()
		sut.Sends("run-1", delta,
			sut.counter("hotline.panics.caught", 9, 0, 1, "hotline.panic.place", "check"),
			sut.counter("hotline.panics.caught", 9, 3, 2, "hotline.panic.place", "check"),
			sut.counter("hotline.panics.caught", 9, 7, 4, "hotline.panic.place", "check"),
			sut.counter("process.cpu.time", 9, 0, 30, "cpu.mode", "user"),
			sut.counter("process.cpu.time", 9, 0, 15, "cpu.mode", "system"))

		Expect(sut.ValuesOf(observability.PanicsCaught, 5*time.Minute, "run-1")).To(Equal([]float64{3, 4}), "9:00 to 9:05, then 9:05 to 9:10")
		Expect(sut.ValuesOf(observability.ProcessorsInUse, time.Minute, "run-1")).To(Equal([]float64{0.75}), "45 seconds of a processor in a minute")
	})

	It("work out how long the slowest 5 percent of calls took from the histograms of the minutes", func() {
		sut := forMemory()
		sut.Sends("run-1", cumulative, sut.since(9, 0, sut.durations(9, 0, 0, 0, 0)))
		sut.Sends("run-1", cumulative, sut.since(9, 0, sut.durations(9, 1, 0, 18, 2)))
		sut.Sends("run-1", cumulative, sut.since(9, 0, sut.durations(9, 1, 0, 18, 2)))

		Expect(sut.ValuesOf(observability.SlowestCallSeconds, time.Minute, "run-1")).To(
			HaveExactElements(BeNumerically("~", math.Sqrt2, 0.001)),
			"of the 20 calls 18 took 0.5 to 1 second and 2 took 1 to 2; the 19th is half way into the last bucket, which grows twofold, so at 1 times the square root of 2; the send tried again counts once")
	})

	It("take the highest of the minutes of a wider step", func() {
		sut := forMemory()
		sut.Sends("run-1", cumulative,
			sut.gauge("hotline.exporter.queue.oldest.age", 9, 0, 2, "hotline.exporter", "otlp", "hotline.signal", "record"),
			sut.gauge("hotline.exporter.queue.oldest.age", 9, 0, 7, "hotline.exporter", "otlp", "hotline.signal", "span"),
			sut.gauge("hotline.exporter.queue.oldest.age", 9, 1, 9, "hotline.exporter", "otlp", "hotline.signal", "record"),
			sut.gauge("hotline.exporter.queue.oldest.age", 9, 2, 1, "hotline.exporter", "otlp", "hotline.signal", "record"))

		Expect(sut.ValuesOf(observability.OldestWaitSeconds, 5*time.Minute, "run-1")).To(Equal([]float64{9}))
	})

	It("leave out gauge values that are no numbers, and metrics no measure reads", func() {
		sut := forMemory()
		sut.Sends("run-1", cumulative,
			sut.gauge("go.memory.used", 9, 0, math.NaN()),
			sut.gauge("go.memory.used", 9, 1, math.Inf(1)),
			sut.counter("http.client.open_connections", 9, 0, 3))

		Expect(sut.ValuesOf(observability.MemoryUsedBytes, time.Minute, "run-1")).To(BeEmpty())
	})

	It("leave out histograms it cannot read, from the future, of no kind of count, or of a series that started before it", func() {
		sut := forMemory()
		negative := sut.durations(9, 0, 1)
		negative.GetExponentialHistogram().GetDataPoints()[0].Negative = &metricspb.ExponentialHistogramDataPoint_Buckets{BucketCounts: []uint64{1}}
		fine := sut.durations(9, 0, 1)
		fine.GetExponentialHistogram().GetDataPoints()[0].Scale = 21
		late := sut.durations(9, 40, 1)
		unknown := sut.durations(9, 1, 1)
		unknown.GetExponentialHistogram().AggregationTemporality = metricspb.AggregationTemporality_AGGREGATION_TEMPORALITY_UNSPECIFIED
		started := sut.since(7, 0, sut.durations(9, 2, 1))
		sut.Sends("run-1", cumulative, negative, fine, late, unknown, started)

		Expect(sut.AsksFor(observability.SlowestCallSeconds, time.Minute, "run-1")).To(BeEmpty())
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

// AsksFor asks for a measure of the proxies from 9:00 until 10:00.
func (s *memorySUT) AsksFor(measure observability.Measure, step time.Duration, instances ...string) []observability.Series {
	answer, err := s.memory.Answer(context.Background(), observability.Question{
		Measure: measure, ServiceInstanceIDs: instances, From: s.minute(9, 0), Until: s.minute(10, 0), Step: step,
	})
	Expect(err).WithOffset(1).NotTo(HaveOccurred())
	return answer
}

// ValuesOf is the values of the points of a measure from 9:00 until 10:00.
func (s *memorySUT) ValuesOf(measure observability.Measure, step time.Duration, instances ...string) []float64 {
	var values []float64
	for _, series := range s.AsksFor(measure, step, instances...) {
		for _, point := range series.Points {
			values = append(values, point.Value)
		}
	}
	return values
}

// gauge is a point of a gauge, sent at 30 seconds past the minute, with the
// attributes as name and value pairs.
func (s *memorySUT) gauge(name string, hour, minute int, value float64, pairs ...string) *metricspb.Metric {
	return &metricspb.Metric{Name: name, Data: &metricspb.Metric_Gauge{Gauge: &metricspb.Gauge{
		DataPoints: []*metricspb.NumberDataPoint{s.point(hour, minute, value, pairs...)},
	}}}
}

// upDown is a point of a sum that goes up and down, as Prometheus keeps a
// gauge.
func (s *memorySUT) upDown(name string, hour, minute int, value float64, pairs ...string) *metricspb.Metric {
	return &metricspb.Metric{Name: name, Data: &metricspb.Metric_Sum{Sum: &metricspb.Sum{
		DataPoints: []*metricspb.NumberDataPoint{s.point(hour, minute, value, pairs...)},
	}}}
}

// counter is a point of a counter, as calls is one of http.client.requests.
func (s *memorySUT) counter(name string, hour, minute int, value float64, pairs ...string) *metricspb.Metric {
	return &metricspb.Metric{Name: name, Data: &metricspb.Metric_Sum{Sum: &metricspb.Sum{
		IsMonotonic: true, DataPoints: []*metricspb.NumberDataPoint{s.point(hour, minute, value, pairs...)},
	}}}
}

// later is a gauge's point sent 15 seconds after the others of its minute.
func (s *memorySUT) later(metric *metricspb.Metric) *metricspb.Metric {
	for _, point := range metric.GetGauge().GetDataPoints() {
		point.TimeUnixNano += uint64(15 * time.Second)
	}
	return metric
}

func (s *memorySUT) point(hour, minute int, value float64, pairs ...string) *metricspb.NumberDataPoint {
	point := &metricspb.NumberDataPoint{
		StartTimeUnixNano: uint64(s.minute(8, 0).UnixNano()),
		TimeUnixNano:      uint64(s.minute(hour, minute).Add(30 * time.Second).UnixNano()),
		Value:             &metricspb.NumberDataPoint_AsDouble{AsDouble: value},
	}
	for pair := range slices.Chunk(pairs, 2) {
		point.Attributes = append(point.Attributes, text(pair[0], pair[len(pair)-1]))
	}
	return point
}

// durations is a point of http.client.request.duration at scale 0, whose
// buckets hold values up to 0.5, 1 and 2 seconds: those with offset -2.
func (s *memorySUT) durations(hour, minute int, counts ...uint64) *metricspb.Metric {
	return &metricspb.Metric{Name: "http.client.request.duration", Data: &metricspb.Metric_ExponentialHistogram{ExponentialHistogram: &metricspb.ExponentialHistogram{
		AggregationTemporality: cumulative,
		DataPoints: []*metricspb.ExponentialHistogramDataPoint{{
			StartTimeUnixNano: uint64(s.minute(8, 0).UnixNano()),
			TimeUnixNano:      uint64(s.minute(hour, minute).Add(30 * time.Second).UnixNano()),
			Positive:          &metricspb.ExponentialHistogramDataPoint_Buckets{Offset: -2, BucketCounts: counts},
		}},
	}}}
}

// sendsDurations is a point of http.client.request.duration that counts
// only its send, at 30 seconds past the minute, one call in each of 160
// buckets, as a proxy sends with delta set.
func (s *memorySUT) sendsDurations(hour, minute int, ingress string) *metricspb.Metric {
	counts := make([]uint64, 160)
	for n := range counts {
		counts[n] = 1
	}
	metric := s.durations(hour, minute, counts...)
	metric.GetExponentialHistogram().AggregationTemporality = delta
	point := metric.GetExponentialHistogram().GetDataPoints()[0]
	point.Scale = 3
	point.StartTimeUnixNano = uint64(s.minute(hour, minute).UnixNano())
	point.Attributes = []*commonpb.KeyValue{text("hotline.ingress", ingress)}
	return metric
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
	start := uint64(s.minute(hour, minute).UnixNano())
	if histogram := metric.GetExponentialHistogram(); histogram != nil {
		histogram.GetDataPoints()[0].StartTimeUnixNano = start
		return metric
	}
	metric.GetSum().GetDataPoints()[0].StartTimeUnixNano = start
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
