package record

import (
	"time"

	"go.opentelemetry.io/otel/attribute"
	semconv "go.opentelemetry.io/otel/semconv/v1.43.0"
	"go.opentelemetry.io/otel/trace"

	"hotline-proxy/internal/evidence"
	"hotline-proxy/internal/ledger"
	"hotline-proxy/internal/notary"
	"hotline-proxy/internal/spec"
	"hotline-proxy/internal/tracectx"
)

// Item is one stream item of a streamed response, once its check ended.
type Item struct {
	// Stream is the stream span's id, the item span's parent.
	Stream trace.SpanID
	Index  int64
	Size   int64
	Start  time.Time
	End    time.Time
	// Found is what its check found, and Ran says the record has a check
	// status. Check is the check itself; nil when none ran.
	Found spec.Checked
	Ran   bool
	Check *Check
}

// StreamItem is a stream item's record and its span, with the check's
// step under it.
func StreamItem(w *Who, e *Item) notary.Finished {
	id := tracectx.NewSpanID()
	attrs := make([]attribute.KeyValue, 0, 12)
	attrs = append(attrs,
		attribute.String("hotline.integration.id", orNotPassed(w.ID)),
		attribute.String("hotline.ingress", w.Ingress),
		attribute.Int64("hotline.stream.item.index", e.Index),
		attribute.Int64("hotline.stream.item.size", e.Size),
	)
	attrs = checked(attrs, e.Found, e.Ran, w.Config.MaxRecordedErrors)
	spans := []evidence.Span{{
		ID: id, Parent: e.Stream, Name: "stream item", Kind: trace.SpanKindInternal, Start: e.Start, End: e.End,
	}}
	if e.Check != nil {
		spans = append(spans, checkSpans("item spec check", id, *e.Check, e.Found.Response, e.Found.Skipped)...)
	}
	return notary.Finished{
		Event: evidence.StreamItemEvent, Config: w.Config, Chain: w.Integration.Name, Trace: w.Trace.WithSpanID(id),
		At: e.Start, Attrs: attrs, Spans: spans,
	}
}

// Streamed is a streamed response once it ended and every stream item was
// recorded.
type Streamed struct {
	// Span is the stream span's id.
	Span trace.SpanID
	// Opened is when the headers reached the app, and End when the stream
	// ended.
	Opened  time.Time
	End     time.Time
	Items   int64
	Invalid int64
	// Bytes is what the vendor sent after the headers.
	Bytes Body
	// Cut says the stream did not end whole: the vendor, the app or a stop
	// cut it.
	Cut bool
}

// Stream is the stream's record and span: its stream items, how many broke
// the spec, its bytes, their hash, and whether it ended whole or was cut,
// by the vendor, the app or a stop.
func Stream(w *Who, s *Streamed, h Hashes) notary.Finished {
	how := "complete"
	if s.Cut {
		how = "cut"
	}
	attrs := make([]attribute.KeyValue, 0, 16)
	attrs = append(attrs,
		attribute.String("hotline.integration.id", orNotPassed(w.ID)),
		attribute.String("hotline.ingress", w.Ingress),
		semconv.ClientAddress(w.Client),
		semconv.ServerAddress(w.Host),
	)
	attrs = append(attrs, w.Process...)
	attrs = append(attrs,
		attribute.Int64("hotline.stream.items", s.Items),
		attribute.Int64("hotline.stream.items_invalid", s.Invalid),
		attribute.Int64("hotline.stream.size", s.Bytes.Size),
		attribute.Int64("hotline.stream.duration_us", micros(s.Opened, s.End)),
		attribute.String("hotline.stream.hash", s.Bytes.Hash),
		attribute.String("hotline.stream.end", how),
	)
	span := evidence.Span{
		ID: s.Span, Parent: w.Trace.SpanID(), Name: "stream", Kind: trace.SpanKindInternal,
		Start: s.Opened, End: s.End, Status: evidence.FailedIf(s.Cut),
	}
	var content []attribute.KeyValue
	if w.Integration.Content.Full {
		var hash attribute.KeyValue
		content, hash = streamContent(s.Bytes, h)
		attrs = append(attrs, hash)
	}
	return notary.Finished{
		Event: evidence.StreamEvent, Config: w.Config, Chain: w.Integration.Name, Trace: w.Trace.WithSpanID(s.Span), At: s.Opened,
		Attrs: attrs, Spans: []evidence.Span{span}, Content: content,
	}
}

// streamContent is what content: full adds to the stream record for the
// file exporters: the first maxBodySize bytes of the stream, as bytes, and
// a flag when the stream was longer. As for a call, the record's
// hotline.content.hash covers the content but the body, which
// hotline.stream.hash covers already.
func streamContent(bytes Body, h Hashes) (content []attribute.KeyValue, hash attribute.KeyValue) {
	if bytes.Cut {
		content = append(content, attribute.Bool("hotline.content.stream.body.truncated", true))
	}
	hash = attribute.String("hotline.content.hash", ledger.Text(h.Content(content)))
	if len(bytes.Saved) > 0 {
		content = append(content, attribute.ByteSlice("hotline.content.stream.body", bytes.Saved))
	}
	return content, hash
}
