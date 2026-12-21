package export

import (
	"go.opentelemetry.io/otel/trace"

	"hotline-proxy/internal/evidence"
)

// trace queues the spans of one call, in the trace sc names, for every
// OTLP exporter. It never blocks: a queue without room for all of the call's
// spans refuses them all, so a trace is never split. The spans are one
// item, one entry with the resource once (appendEntry), so each keeps its
// labels in the queue at the cost of one copy of them per call, not per
// span; the queue still counts spans (spansIn). The item is written once,
// and every exporter shares it.
func (s *Exporters) trace(sc trace.SpanContext, spans []evidence.Span) {
	// A call with no spans queues nothing, as an empty entry would still
	// count as one.
	if len(spans) == 0 {
		return
	}
	scratch := s.scratch.Get().(*[]byte)
	b := (*scratch)[:0]
	// A call's span ends fit on the stack, so they cost no allocation.
	var endsOnStack [16]int
	ends := endsOnStack[:0]
	for _, span := range spans {
		b = appendSpan(b, sc, span)
		ends = append(ends, len(b))
	}
	written := make([][]byte, len(spans))
	start := 0
	for i, end := range ends {
		written[i] = b[start:end]
		start = end
	}
	item := appendEntry(nil, s.written, written...)
	*scratch = b
	s.scratch.Put(scratch)
	for _, d := range s.exporters {
		if d.spans != nil {
			d.spans.Add(item)
		}
	}
}
