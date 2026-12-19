package export

import (
	"slices"

	"go.opentelemetry.io/otel/trace"

	"hotline-proxy/internal/evidence"
)

// trace queues the spans of one call, in the trace sc names, for every
// OTLP exporter. It never blocks: a queue without room for all of the call's
// spans refuses them all, so a trace is never split. The spans are written
// once, into one block that every exporter shares.
func (s *Exporters) trace(sc trace.SpanContext, spans []evidence.Span) {
	scratch := s.scratch.Get().(*[]byte)
	b := (*scratch)[:0]
	items := make([][]byte, len(spans))
	// A call's span ends fit on the stack, so they cost no allocation.
	var endsOnStack [16]int
	ends := endsOnStack[:0]
	for _, span := range spans {
		b = appendSpan(b, sc, span)
		ends = append(ends, len(b))
	}
	written := slices.Clone(b)
	*scratch = b
	s.scratch.Put(scratch)
	start := 0
	for i, end := range ends {
		items[i] = written[start:end:end]
		start = end
	}
	for _, d := range s.exporters {
		if d.spans != nil {
			d.spans.Add(items...)
		}
	}
}
