package export

import (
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
	var written []byte
	for _, span := range spans {
		// Each span is an entry of its own, with the resource, so it
		// keeps its labels in the queue (appendEntry).
		start := len(b)
		b = appendSpan(b, sc, span)
		written = appendEntry(written, s.written, b[start:])
		ends = append(ends, len(written))
	}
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
