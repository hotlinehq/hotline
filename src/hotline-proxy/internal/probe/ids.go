package probe

import (
	"crypto/rand"

	"go.opentelemetry.io/otel/trace"
)

// A probe is part of no app's trace, so it makes its own ids, random as
// W3C Trace Context asks. These were in package tracectx until Peter kept
// the trace context for ingress alone (package review Q20): two random
// reads are not worth an import.

// newTraceID makes a random trace id, for a probe's own trace.
func newTraceID() trace.TraceID {
	var id trace.TraceID
	_, _ = rand.Read(id[:]) // never fails
	return id
}

// newSpanID makes a random span id, for a probe's own step.
func newSpanID() trace.SpanID {
	var id trace.SpanID
	_, _ = rand.Read(id[:]) // never fails
	return id
}
