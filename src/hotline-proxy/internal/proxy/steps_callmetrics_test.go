package proxy_test

import (
	"fmt"
	"math"
	"slices"
	"strings"
	"time"

	"github.com/cucumber/godog"
	metrics "go.opentelemetry.io/proto/slim/otlp/metrics/v1"
)

func callMetricsSteps(sc *godog.ScenarioContext, sut *callMetricsSUT) {
	sc.Step(`^the exporter gets every signal$`, func() error {
		sut.otlp.everySignal = true
		return nil
	})
	sc.Step(`^the fake clock$`, func() error {
		sut.proxy.clock = &fakeClock{}
		return nil
	})
	sc.Step(`^the exporter sets (temporality|dropIdleSeriesAfter|maxSeriesPerMetric) to (\S+)$`, func(name, value string) error {
		sut.forExporterSetting(0, name+": "+value)
		return nil
	})
	sc.Step(`^the (first|second) exporter sets signals to (\[\w+\])(, with no disk queue)?$`, func(which, signals, _ string) error {
		sut.forExporterSetting(map[string]int{"first": 0, "second": 1}[which], "signals: "+signals)
		return nil
	})
	sc.Step(`^calls end with the methods (\w+), (\w+) and (\w+)$`, func(a, b, c string) error {
		for _, method := range []string{a, b, c} {
			if err := sut.Counted(func() error { return sut.app.call(method, sut.app.target) }); err != nil {
				return err
			}
		}
		return nil
	})
	sc.Step(`^a call ends and is counted$`, sut.CallCounted)
	sc.Step(`^a minute passes$`, func() error {
		sut.Pass(1)
		return nil
	})
	sc.Step(`^(\d+) minutes pass, one at a time$`, func(n int) error {
		sut.Pass(n)
		return nil
	})

	sc.Step(`^the receiver gets (http\.client\.requests) 1 with the record's (.+)$`, func(name, names string) error {
		return sut.HasOnePointLikeTheRecord(name, words(names), 1)
	})
	sc.Step(`^the receiver gets (http\.client\.request\.duration) with the record's (.+)$`, func(name, names string) error {
		return sut.HasOnePointLikeTheRecord(name, words(names), 1)
	})
	sc.Step(`^the count has the unit \{request\} and no error\.type$`, func() error {
		p := sut.Last(requestsName)
		if _, has := p.attrs["error.type"]; has || p.unit != "{request}" || p.kind != "sum" {
			return failf("the count is a %s with unit %q and attributes %v", p.kind, p.unit, p.attrs)
		}
		return nil
	})
	sc.Step(`^the duration is an exponential histogram in s of 1 call, whose sum is the record's hotline\.timing\.total_us in seconds$`, func() error {
		p := sut.Last(durationName)
		total, _ := sut.Record()["hotline.timing.total_us"].(int64)
		if p.kind != "exponential histogram" || p.unit != "s" || p.count != 1 || math.Abs(p.value-float64(total)/1e6) > 1e-9 {
			return failf("the duration is a %s in %q of %d calls with sum %v, the record took %dus", p.kind, p.unit, p.count, p.value, total)
		}
		return nil
	})
	sc.Step(`^the duration holds the call's trace id and span id as an exemplar$`, func() error {
		p, record := sut.Last(durationName), sut.otlp.records()[0]
		if !slices.Equal(p.exemplarTraces, []string{record.traceID}) || !slices.Equal(p.exemplarSpans, []string{record.spanID}) {
			return failf("the exemplars are %v %v, the call's trace %s span %s", p.exemplarTraces, p.exemplarSpans, record.traceID, record.spanID)
		}
		return nil
	})
	sc.Step(`^the receiver got http\.client\.requests 1, then 2, both counted from the same start$`, func() error {
		got := sut.Sent(requestsName)
		if len(got) != 2 || got[0].value != 1 || got[1].value != 2 || got[0].start != got[1].start ||
			got[1].temporality != metrics.AggregationTemporality_AGGREGATION_TEMPORALITY_CUMULATIVE {
			return failf("the sends were %v", got)
		}
		return nil
	})
	sc.Step(`^the receiver got http\.client\.requests 1, then 1, the second counted from the first send$`, func() error {
		got := sut.Sent(requestsName)
		if len(got) != 2 || got[0].value != 1 || got[1].value != 1 || got[1].start <= got[0].start ||
			got[1].temporality != metrics.AggregationTemporality_AGGREGATION_TEMPORALITY_DELTA {
			return failf("the sends were %v", got)
		}
		return nil
	})
	sc.Step(`^the receiver got http\.client\.requests (\d+) times$`, func(n int) error {
		if got := sut.Sent(requestsName); len(got) != n {
			return failf("the receiver got http.client.requests %d times: %v", len(got), got)
		}
		return nil
	})
	sc.Step(`^the last http\.client\.requests is 1, counted from a later start$`, func() error {
		got := sut.Sent(requestsName)
		first, last := got[0], got[len(got)-1]
		if last.value != 1 || last.start <= first.start {
			return failf("the sends were %v", got)
		}
		return nil
	})
	sc.Step(`^http\.client\.requests has 1 for GET and 2 with otel\.metric\.overflow true$`, func() error {
		var series []string
		for _, p := range sut.LastSend(requestsName) {
			series = append(series, fmt.Sprintf("%v=%v", cmpOr(p.attrs["http.request.method"], "overflow:"+fmt.Sprint(p.attrs["otel.metric.overflow"])), p.value))
		}
		slices.Sort(series)
		if want := []string{"GET=1", "overflow:true=2"}; !slices.Equal(series, want) {
			return failf("the series are %v, want %v", series, want)
		}
		return nil
	})
	sc.Step(`^the first receiver gets the record, no spans and no metrics$`, func() error {
		sut.proxy.settle()
		r := sut.otlp.first()
		if len(r.got()) != 1 || len(r.spans()) != 0 || len(r.metricPoints()) != 0 {
			return failf("the first receiver got %d records, %d spans and %d data points", len(r.got()), len(r.spans()), len(r.metricPoints()))
		}
		return nil
	})
	sc.Step(`^the second receiver gets the call metrics, no record and no spans$`, func() error {
		sut.proxy.settle()
		r := sut.otlp.second()
		names := map[string]bool{}
		for _, p := range r.metricPoints() {
			names[p.name] = true
		}
		if len(r.got()) != 0 || len(r.spans()) != 0 || !names[requestsName] || !names[durationName] {
			return failf("the second receiver got %d records, %d spans and the metrics %v", len(r.got()), len(r.spans()), names)
		}
		return nil
	})
	sc.Step(`^the call metrics come with the record's resource, service\.namespace hotline among it$`, func() error {
		p, record := sut.Last(requestsName), sut.otlp.records()[0]
		if fmt.Sprint(p.resource) != fmt.Sprint(record.resource) {
			return failf("the metrics' resource is %v, the record's %v", p.resource, record.resource)
		}
		return has(p.resource, "service.namespace", "hotline")
	})
}

// The two call metrics.
const (
	requestsName = "http.client.requests"
	durationName = "http.client.request.duration"
)

// callMetricsSUT is the proxy's call metrics, as the first OTLP receiver
// gets them.
type callMetricsSUT struct {
	proxy *proxySUT
	app   *appSUT
	otlp  *otlpSUT
}

func newCallMetricsSUT(proxy *proxySUT, app *appSUT, otlp *otlpSUT) *callMetricsSUT {
	return &callMetricsSUT{proxy: proxy, app: app, otlp: otlp}
}

func (sut *callMetricsSUT) AddSteps(sc *godog.ScenarioContext) { callMetricsSteps(sc, sut) }

// forExporterSetting adds one setting line to the exporter of a receiver.
func (sut *callMetricsSUT) forExporterSetting(exporter int, line string) {
	for len(sut.otlp.exporterExtra) <= exporter {
		sut.otlp.exporterExtra = append(sut.otlp.exporterExtra, "")
	}
	sut.otlp.exporterExtra[exporter] += "      " + line + "\n"
}

// CallCounted makes the app's usual call and waits until it is counted.
func (sut *callMetricsSUT) CallCounted() error {
	return sut.Counted(func() error { return sut.app.defaultCall() })
}

// Counted makes a call and waits until it is counted: its record, which is
// counted as it is queued, has arrived. So calls are counted in the order
// they are made.
func (sut *callMetricsSUT) Counted(call func() error) error {
	before := len(sut.otlp.first().got())
	if err := call(); err != nil {
		return err
	}
	return sut.otlp.waitForRecords(before + 1)
}

// Pass lets minutes go by on the fake clock, one at a time, so each
// minute's send happens. A send is done when pass returns.
func (sut *callMetricsSUT) Pass(minutes int) {
	for range minutes {
		sut.proxy.clock.pass(time.Minute)
	}
}

// Record is the attributes of the scenario's only record.
func (sut *callMetricsSUT) Record() map[string]any {
	return sut.otlp.records()[0].attrs
}

// HasOnePointLikeTheRecord checks that the metric has one series, of value
// calls for a counter, whose attributes are exactly the record's names.
func (sut *callMetricsSUT) HasOnePointLikeTheRecord(name string, names []string, calls float64) error {
	points := sut.LastSend(name)
	record := sut.Record()
	if len(points) != 1 {
		return failf("%s has %d series: %v", name, len(points), points)
	}
	want := map[string]any{}
	for _, n := range names {
		v, ok := record[n]
		if !ok {
			return failf("the record has no %s: %v", n, record)
		}
		want[n] = v
	}
	p := points[0]
	if fmt.Sprint(p.attrs) != fmt.Sprint(want) {
		return failf("%s has the attributes %v, want %v", name, p.attrs, want)
	}
	if p.kind == "sum" && p.value != calls {
		return failf("%s is %v, want %v", name, p.value, calls)
	}
	return nil
}

// Sent are the metric's data points of every send, oldest first, once the
// sends so far are done. With the fake clock the proxy keeps running.
func (sut *callMetricsSUT) Sent(name string) []receivedPoint {
	if sut.proxy.clock == nil {
		sut.proxy.settle()
	}
	var got []receivedPoint
	for _, p := range sut.otlp.first().metricPoints() {
		if p.name == name {
			got = append(got, p)
		}
	}
	return got
}

// LastSend are the metric's data points once the proxy stops, which sends
// what it counted.
func (sut *callMetricsSUT) LastSend(name string) []receivedPoint {
	sut.proxy.settle()
	return sut.Sent(name)
}

// Last is the metric's last data point.
func (sut *callMetricsSUT) Last(name string) receivedPoint {
	got := sut.LastSend(name)
	if len(got) == 0 {
		return receivedPoint{}
	}
	return got[len(got)-1]
}

// words are the names in "a, b, c and d".
func words(list string) []string {
	return strings.Split(strings.ReplaceAll(list, " and ", ", "), ", ")
}

// cmpOr is a when it is set, else b.
func cmpOr(a any, b string) any {
	if a == nil {
		return b
	}
	return a
}
