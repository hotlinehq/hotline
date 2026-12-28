// Package observability asks an organization's observability source, the
// backend its proxies send records, traces and metrics to, about what its
// proxies did. A question is a plain value in our own words. Each kind of
// backend is an adapter that turns it into that backend's own query, so no
// backend is built in. Every adapter answers with the same method,
//
//	Answer(ctx context.Context, question Question) ([]Series, error)
//
// which gets only a question that passed Check, and gives a series for each
// of the question's proxies that has a point, in the question's order, or one
// for each line of a proxy when the measure is split. Its caller declares the
// interface.
package observability

import (
	"errors"
	"time"
)

// What Check refuses.
var (
	ErrMeasure = errors.New("a question asks for one of the measures of package observability")
	ErrProxies = errors.New("a question is about 1 to 500 different proxies")
	ErrStep    = errors.New("a question has a point a minute, or each whole number of minutes from 5")
	ErrFrom    = errors.New("a question starts on a whole minute")
	ErrUntil   = errors.New("a question ends a whole number of steps after it starts, and at most 31 days after")
	ErrPoints  = errors.New("a question asks for at most 30000 points, its proxies times its steps, and at most 11000 steps")
)

// Measure is what a question asks for.
type Measure string

// The measures. Each is read from one of the proxy's metrics, as Reads says.
const (
	// RequestsPerSecond is how many calls a proxy made to vendors each second,
	// from its metric http.client.requests, summed over all its attributes.
	RequestsPerSecond Measure = "requestsPerSecond"
	// CallsInProgress is the most calls an app had waiting on the proxy at
	// once in a step, by ingress.
	CallsInProgress Measure = "callsInProgress"
	// SlowestCallSeconds is how long the slowest 5 percent of calls took,
	// by ingress: the time that 95 percent of calls took at most.
	SlowestCallSeconds Measure = "slowestCallSeconds"
	// AppTLSFailures is how many TLS setups from apps failed, by reason.
	AppTLSFailures Measure = "appTLSFailures"
	// RecordsLost is how many records and spans an exporter let go, by
	// exporter and reason.
	RecordsLost Measure = "recordsLost"
	// OldestWaitSeconds is how long the oldest item waiting in an exporter's
	// queue had waited, at most, by exporter.
	OldestWaitSeconds Measure = "oldestWaitSeconds"
	// CertificateExpiry is when each certificate the proxy uses expires, in
	// seconds since 1970, by its use.
	CertificateExpiry Measure = "certificateExpiry"
	// SpecChecksSkipped is how many spec checks the proxy skipped because it
	// was too busy.
	SpecChecksSkipped Measure = "specChecksSkipped"
	// PanicsCaught is how many panics the proxy caught, by place.
	PanicsCaught Measure = "panicsCaught"
	// MemoryUsedBytes is the most memory the Go runtime held in a step.
	MemoryUsedBytes Measure = "memoryUsedBytes"
	// MemoryLimitBytes is the memory limit set with GOMEMLIMIT; a proxy with
	// none sends none.
	MemoryLimitBytes Measure = "memoryLimitBytes"
	// ProcessorsInUse is the processor time the proxy used each second: 1 is
	// one processor kept busy.
	ProcessorsInUse Measure = "processorsInUse"
	// LastSentAt is when a proxy last sent its own metrics, in seconds since
	// 1970: the time of its newest go.goroutine.count, which it sends with
	// every send. A tile compares it with now to see sends that are missing.
	LastSentAt Measure = "lastSentAt"
)

// Way is how a measure is worked out of its metric's points in a step.
type Way string

// The ways.
const (
	// PerSecond is a counter's growth each second.
	PerSecond Way = "perSecond"
	// Count is a counter's growth over the step.
	Count Way = "count"
	// Highest is the highest value of a gauge, and the highest of its lines
	// that fall together, such as an exporter's two queues.
	Highest Way = "highest"
	// HighestSum is the highest value of a gauge, its lines added up, such as
	// the memory of the stack and the rest.
	HighestSum Way = "highestSum"
	// Lowest is the lowest value of a gauge, and of its lines.
	Lowest Way = "lowest"
	// Slowest5Percent is the time that 95 percent of a histogram's values
	// are at most.
	Slowest5Percent Way = "slowest5Percent"
	// NewestTime is the time of a metric's newest point, in seconds since
	// 1970, not its value.
	NewestTime Way = "newestTime"
)

// Reading says what a measure reads: an OpenTelemetry metric with its unit,
// how, and the attributes that split it into lines. A measure without any
// has a line for each proxy.
type Reading struct {
	Metric  string
	Unit    string
	Way     Way
	SplitBy []string
}

// readings are the measures in the order Measures gives them.
func readings() []measureReading {
	return []measureReading{
		{RequestsPerSecond, Reading{Metric: "http.client.requests", Way: PerSecond}},
		{CallsInProgress, Reading{Metric: "http.server.active_requests", Way: Highest, SplitBy: []string{"hotline.ingress"}}},
		{SlowestCallSeconds, Reading{Metric: "http.client.request.duration", Unit: "s", Way: Slowest5Percent, SplitBy: []string{"hotline.ingress"}}},
		{AppTLSFailures, Reading{Metric: "hotline.app_tls.failures", Way: Count, SplitBy: []string{"error.type"}}},
		{RecordsLost, Reading{Metric: "hotline.exporter.dropped", Way: Count, SplitBy: []string{"hotline.exporter", "hotline.drop.reason"}}},
		{OldestWaitSeconds, Reading{Metric: "hotline.exporter.queue.oldest.age", Unit: "s", Way: Highest, SplitBy: []string{"hotline.exporter"}}},
		{CertificateExpiry, Reading{Metric: "hotline.certificate.not_after", Unit: "s", Way: Lowest, SplitBy: []string{"hotline.certificate.use"}}},
		{SpecChecksSkipped, Reading{Metric: "hotline.spec_check.dropped", Way: Count}},
		{PanicsCaught, Reading{Metric: "hotline.panics.caught", Way: Count, SplitBy: []string{"hotline.panic.place"}}},
		{MemoryUsedBytes, Reading{Metric: "go.memory.used", Unit: "By", Way: HighestSum}},
		{MemoryLimitBytes, Reading{Metric: "go.memory.limit", Unit: "By", Way: Highest}},
		{ProcessorsInUse, Reading{Metric: "process.cpu.time", Unit: "s", Way: PerSecond}},
		{LastSentAt, Reading{Metric: "go.goroutine.count", Way: NewestTime}},
	}
}

// measureReading is a measure with what it reads.
type measureReading struct {
	measure Measure
	reading Reading
}

// Measures are every measure a question can ask for.
func Measures() []Measure {
	table := readings()
	all := make([]Measure, len(table))
	for n, each := range table {
		all[n] = each.measure
	}
	return all
}

// Reads says what a measure reads; nothing for one that is not known.
func (m Measure) Reads() Reading {
	for _, each := range readings() {
		if each.measure == m {
			return each.reading
		}
	}
	return Reading{}
}

const (
	// mostProxies is the most a page of the proxies list holds (limit in
	// adminapi/openapi.yaml), so a chart asks about a whole page at once.
	mostProxies = 500
	// mostTime is a month, the longest time the details picker takes
	// (Peter, 2026-12-28, proxy health Q93).
	mostTime = 31 * 24 * time.Hour
	// mostPoints is an hour of a page of the proxies list, as a chart asks
	// for: the answer stays near a megabyte.
	mostPoints = mostProxies * 60
	// mostSteps is the most points Prometheus and Mimir answer for one
	// series: a week of a point a minute is more.
	mostSteps = 11000
	// shortestWide is the shortest step longer than a minute: a proxy sends
	// once a minute, so a step this long holds several sends to read a
	// growth from, as one of a minute does with the sends before it.
	shortestWide = 5 * time.Minute
)

// Question asks for a measure of each of some proxies, a point a step,
// from From until Until, From included and Until not. A step as long as
// the whole time asks for one point, such as a count over it.
type Question struct {
	Measure Measure
	// ServiceInstanceIDs names the proxies by the service.instance.id their
	// metrics carry.
	ServiceInstanceIDs []string
	From, Until        time.Time
	Step               time.Duration
}

// Check says what is wrong with a question, if anything.
func (q Question) Check() error {
	switch {
	case q.Measure.Reads().Metric == "":
		return ErrMeasure
	case len(q.ServiceInstanceIDs) == 0 || len(q.ServiceInstanceIDs) > mostProxies || repeats(q.ServiceInstanceIDs):
		return ErrProxies
	case q.Step != time.Minute && (q.Step < shortestWide || q.Step%time.Minute != 0):
		return ErrStep
	case !q.From.Equal(q.From.Truncate(time.Minute)):
		return ErrFrom
	case !q.From.Before(q.Until) || q.Until.Sub(q.From) > mostTime || q.Until.Sub(q.From)%q.Step != 0:
		return ErrUntil
	case int(q.Until.Sub(q.From)/q.Step) > mostSteps || len(q.ServiceInstanceIDs)*int(q.Until.Sub(q.From)/q.Step) > mostPoints:
		return ErrPoints
	}
	return nil
}

func repeats(ids []string) bool {
	seen := make(map[string]bool, len(ids))
	for _, id := range ids {
		if seen[id] {
			return true
		}
		seen[id] = true
	}
	return false
}

// Series is the answer for one proxy, or for one line of it when the
// measure is split.
type Series struct {
	ServiceInstanceID string
	// Labels are the values of the attributes the measure is split by, by
	// their OpenTelemetry names, such as hotline.ingress connect. A measure
	// that is not split has none.
	Labels map[string]string
	// Points are in the order of their time. A step the source heard nothing
	// of has no point.
	Points []Point
}

// Point is the measure over the step that starts At.
type Point struct {
	At    time.Time
	Value float64
}
