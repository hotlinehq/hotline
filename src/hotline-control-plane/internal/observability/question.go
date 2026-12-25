// Package observability asks an organization's observability source, the
// backend its proxies send records, traces and metrics to, about what its
// proxies did. A question is a plain value in our own words. Each kind of
// backend is an adapter that turns it into that backend's own query, so no
// backend is built in.
package observability

import (
	"context"
	"errors"
	"time"
)

// What Check refuses.
var (
	ErrMeasure = errors.New("a question asks for requestsPerSecond")
	ErrProxies = errors.New("a question is about 1 to 500 proxies")
	ErrStep    = errors.New("a question has a point a minute")
	ErrTime    = errors.New("a question is about whole minutes, more than none and at most a day")
)

// Measure is what a question counts.
type Measure string

// RequestsPerSecond is how many calls a proxy made to vendors each second,
// from its metric http.client.requests, summed over all its attributes.
const RequestsPerSecond Measure = "requestsPerSecond"

const (
	mostProxies = 500
	mostTime    = 24 * time.Hour
)

// Question asks for a measure of each of some proxies, a point a step,
// from After until Until.
type Question struct {
	Measure Measure
	// ServiceInstanceIDs names the proxies by the service.instance.id their
	// metrics carry.
	ServiceInstanceIDs []string
	After, Until       time.Time
	Step               time.Duration
}

// Check says what is wrong with a question, if anything.
func (q Question) Check() error {
	switch {
	case q.Measure != RequestsPerSecond:
		return ErrMeasure
	case len(q.ServiceInstanceIDs) == 0 || len(q.ServiceInstanceIDs) > mostProxies:
		return ErrProxies
	case q.Step != time.Minute:
		return ErrStep
	case !q.After.Before(q.Until) || q.Until.Sub(q.After) > mostTime ||
		!q.After.Equal(q.After.Truncate(q.Step)) || !q.Until.Equal(q.Until.Truncate(q.Step)):
		return ErrTime
	}
	return nil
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

// Source is an adapter to one observability source.
type Source interface {
	// Answer gets only a question that passed Check. It gives a series for
	// each of the question's proxies that has a point, in the question's
	// order.
	Answer(ctx context.Context, question Question) ([]Series, error)
}
