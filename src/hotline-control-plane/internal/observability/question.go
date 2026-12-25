// Package observability asks an organization's observability source, the
// backend its proxies send records, traces and metrics to, about what its
// proxies did. A question is a plain value in our own words. Each kind of
// backend is an adapter that turns it into that backend's own query, so no
// backend is built in. Every adapter answers with the same method,
//
//	Answer(ctx context.Context, question Question) ([]Series, error)
//
// which gets only a question that passed Check, and gives a series for each
// of the question's proxies that has a point, in the question's order. Its
// caller declares the interface.
package observability

import (
	"errors"
	"time"
)

// What Check refuses.
var (
	ErrMeasure = errors.New("a question asks for requestsPerSecond")
	ErrProxies = errors.New("a question is about 1 to 500 different proxies")
	ErrStep    = errors.New("a question has a point a minute")
	ErrTime    = errors.New("a question is about whole minutes, more than none and at most a day")
)

// Measure is what a question counts.
type Measure string

// RequestsPerSecond is how many calls a proxy made to vendors each second,
// from its metric http.client.requests, summed over all its attributes.
const RequestsPerSecond Measure = "requestsPerSecond"

const (
	// mostProxies is the most a page of the proxies list holds (limit in
	// adminapi/openapi.yaml), so a chart asks about a whole page at once.
	mostProxies = 500
	mostTime    = 24 * time.Hour
)

// Question asks for a measure of each of some proxies, a point a step,
// from From until Until, From included and Until not.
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
	case q.Measure != RequestsPerSecond:
		return ErrMeasure
	case len(q.ServiceInstanceIDs) == 0 || len(q.ServiceInstanceIDs) > mostProxies || repeats(q.ServiceInstanceIDs):
		return ErrProxies
	case q.Step != time.Minute:
		return ErrStep
	case !q.From.Before(q.Until) || q.Until.Sub(q.From) > mostTime ||
		!q.From.Equal(q.From.Truncate(q.Step)) || !q.Until.Equal(q.Until.Truncate(q.Step)):
		return ErrTime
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

// Series is the answer for one proxy.
type Series struct {
	ServiceInstanceID string
	// Points are in the order of their time. A step the source heard nothing
	// of has no point.
	Points []Point
}

// Point is the measure over the step that starts At.
type Point struct {
	At    time.Time
	Value float64
}
