// Package evidence holds the records the proxy sends so anyone can check
// its calls later (Peter, 2026-12-07): a call's record and its steps, a
// batch record, and their event names. They are plain values. The proxy
// builds them, the notary hashes, places and signs them, export sends
// them, and verify reads them back.
package evidence

import (
	"cmp"
	"time"

	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/log"
	semconv "go.opentelemetry.io/otel/semconv/v1.43.0"
	"go.opentelemetry.io/otel/trace"

	"hotline-proxy/internal/ledger"
)

// The event names of the records the proxy sends. hotline-proxy verify
// reads them back from the file exporter's lines, so the writer and the
// reader share them.
const (
	// CallEvent is the event of a call's line.
	CallEvent = "hotline.request"
	// SessionEvent is the event of a WebSocket session's line, which is
	// written like a call's (Peter, 2026-11-18).
	SessionEvent = "hotline.websocket.session"
	// MessageEvent is the event of one message of a WebSocket session
	// (Peter, 2026-11-19, WebSocket slice 2, Q1).
	MessageEvent = "hotline.websocket.message"
	// StreamEvent is the event of a streamed response's line, written when the
	// stream ends, and StreamItemEvent that of one stream item of it, such as one
	// Server-Sent Event (Peter, 2026-11-21, M2, Q1 and Q3).
	StreamEvent     = "hotline.stream"
	StreamItemEvent = "hotline.stream.item"
	// ProbeEvent is the event of a probe's line: a check of a vendor
	// endpoint after calls to it failed to connect (Peter, 2026-11-22).
	ProbeEvent = "hotline.probe"
	// VendorCertificateEvent is the event of a vendor certificate's line:
	// the certificate a vendor showed, which call records point to by its
	// hash (Peter, 2026-12-03, Q1).
	VendorCertificateEvent = "hotline.vendor_certificate"
	// BatchEvent is the event of a ledger batch's line.
	BatchEvent = "hotline.ledger.batch"
	// BatchCertificateEvent is the event of the line that keeps the
	// certificate of the ledger's hourly key, with the authorities above
	// it: one for each hourly key, which batch records point to by its
	// fingerprint (Peter, 2026-12-04, Q1 and Q2).
	BatchCertificateEvent = "hotline.batch_certificate"
)

// Call is one finished call, or a WebSocket session: its record and its
// spans.
type Call struct {
	// Event is the record's event name: empty for a call, which is
	// hotline.request, or SessionEvent for a WebSocket session.
	Event string
	Trace trace.SpanContext
	// At is the record's time, and Observed when what the record is about
	// ended, as the code that saw it end read the clock (packages decision
	// 8): both cut to whole microseconds, as the record's hash covers them.
	At, Observed time.Time
	// Severity is the record's level, worked out once by Level, before
	// the hash, so the level hashed is the level sent.
	Severity log.Severity
	// Attrs is the record every exporter gets.
	Attrs []attribute.KeyValue
	// Body is the record's text, when it has one: a probe's verdict in a
	// sentence. Calls have none.
	Body  string
	Spans []Span
	// Content, under content: full, is what file exporters get besides
	// the record: every header and the bodies, under hotline.content.*
	// names.
	Content []attribute.KeyValue
}

// Batch is a batch record, signed by the notary once and the same for
// every exporter (Peter, 2026-12-03). At and Observed are cut to whole
// microseconds, as the signature covers them. Event is BatchEvent, or
// BatchCertificateEvent for the record that keeps the certificate batch
// records point to.
type Batch struct {
	ID       string
	Event    string
	At       time.Time
	Observed time.Time
	Attrs    []attribute.KeyValue
}

// EventName is the record's event name, BatchEvent unless set.
func (b Batch) EventName() string { return cmp.Or(b.Event, BatchEvent) }

// Level is a record's level, from its attributes: INFO unless something
// went wrong: WARN when the call or the response
// broke the spec, the vendor refused the call (a 4xx) or a probe found a
// problem, ERROR when the
// vendor failed (a 5xx) or the call failed in the proxy.
func Level(attrs []attribute.KeyValue) log.Severity {
	severity := log.SeverityInfo
	for _, kv := range attrs {
		switch kv.Key {
		case semconv.ErrorTypeKey:
			return log.SeverityError
		case semconv.HTTPResponseStatusCodeKey:
			switch status := kv.Value.AsInt64(); {
			case status >= 500:
				return log.SeverityError
			case status >= 400:
				severity = log.SeverityWarn
			}
		case "hotline.schema.request.errors", "hotline.schema.response.errors":
			severity = log.SeverityWarn
		case "hotline.probe.verdict":
			// A probe that found a problem is a warning; one that found
			// the vendor reachable again is not (Peter, 2026-11-22).
			if kv.Value.AsString() != "reachable_now" {
				severity = log.SeverityWarn
			}
		}
	}
	return severity
}

// Span is one step of a call, with its own start and end.
type Span struct {
	ID trace.SpanID
	// Parent is the span this one sits under; none for a span at the top
	// of the proxy's part of the trace.
	Parent trace.SpanID
	Name   string
	Kind   trace.SpanKind
	Start  time.Time
	End    time.Time
	Status Status
	Attrs  []attribute.KeyValue
	// Links are spans of other traces this one follows from, such as the
	// failed call that made a probe due.
	Links []trace.SpanContext
}

// Status is how a step ended, with OpenTelemetry's three span statuses.
type Status int

const (
	// StatusUnset is a step that says nothing either way, most of them.
	StatusUnset Status = iota
	// StatusOK is a step that proved something went right, such as a
	// check that passed (Peter, 2026-10-31).
	StatusOK
	// StatusError is a step that failed.
	StatusError
)

// String is the status as a file line and a trace's hash write it.
func (s Status) String() string {
	switch s {
	case StatusOK:
		return "ok"
	case StatusError:
		return "error"
	}
	return "unset"
}

// FailedIf is StatusError when failed, and StatusUnset otherwise.
func FailedIf(failed bool) Status {
	if failed {
		return StatusError
	}
	return StatusUnset
}

// The span flags of OTLP besides the W3C trace flags: that the span says
// whether its parent is remote, and that it is.
const (
	flagHasIsRemote = 0x100
	flagIsRemote    = 0x200
)

// Flags are the span's flags as OTLP sends them, in the trace sc: the
// trace's flags, and whether its parent is in another program. Only the
// call span's parent, the app's span, ran in another program, so only it
// is remote (Peter, 2026-11-08).
func (s Span) Flags(sc trace.SpanContext) uint32 {
	flags := uint32(sc.TraceFlags()) | flagHasIsRemote
	if s.Parent.IsValid() && s.ID == sc.SpanID() {
		flags |= flagIsRemote
	}
	return flags
}

// LinkFlags are a link's flags as OTLP sends them: the linked trace's
// flags, and that it says nothing on whether it is remote.
func LinkFlags(link trace.SpanContext) uint32 {
	return uint32(link.TraceFlags()) | flagHasIsRemote
}

// LedgerSpans are a call's spans, in the trace sc, as the trace's hash
// covers them: every field the proxy sends, with the kind and status as
// the file exporter writes them.
func LedgerSpans(sc trace.SpanContext, spans []Span) []ledger.Span {
	out := make([]ledger.Span, len(spans))
	for i, s := range spans {
		var links []ledger.Link
		for _, link := range s.Links {
			links = append(links, ledger.Link{TraceID: link.TraceID().String(), SpanID: link.SpanID().String(), Flags: LinkFlags(link)})
		}
		// An invalid parent is the zero id: no span.
		out[i] = ledger.Span{
			ID: ledger.SpanID(s.ID), Parent: ledger.SpanID(s.Parent), Name: s.Name, Kind: s.Kind.String(),
			Start: s.Start, End: s.End, Status: s.Status.String(), Flags: s.Flags(sc), Links: links, Attrs: s.Attrs,
		}
	}
	return out
}
