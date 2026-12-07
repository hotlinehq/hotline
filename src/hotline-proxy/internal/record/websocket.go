package record

import (
	"time"

	"go.opentelemetry.io/otel/attribute"
	semconv "go.opentelemetry.io/otel/semconv/v1.43.0"
	"go.opentelemetry.io/otel/trace"

	"hotline-proxy/internal/evidence"
	"hotline-proxy/internal/notary"
	"hotline-proxy/internal/spec"
	"hotline-proxy/internal/tracectx"
)

// Socket is a WebSocket session once it ended: the bytes each side sent,
// counted and hashed as they passed, and when it opened and ended.
type Socket struct {
	// Span is the session span's id.
	Span trace.SpanID
	// Opened is when the 101 reached the app, and End when the session
	// ended.
	Opened     time.Time
	End        time.Time
	FromApp    Body
	FromVendor Body
	// Read is what the session's messages said; nil when its route lists
	// none, and the session is counted in bytes only.
	Read *Read
}

// Read is what reading a session's messages found: how it ended (Q7), the
// pings and pongs each way (Q24), and from which message on the messages
// could not be read (Q26).
type Read struct {
	// Close is the session's first close message; nil when none came.
	Close *Close
	// VendorFirst says the vendor's side ended before the proxy closed it.
	VendorFirst bool
	AppPings    int64
	AppPongs    int64
	VendorPings int64
	VendorPongs int64
	// UnreadFrom is the index of the first message that could not be read,
	// 0 when every one was.
	UnreadFrom int64
}

// Close is a close message: who sent it, its code and its reason.
type Close struct {
	FromApp bool
	Code    int
	Reason  string
}

// Session is the session's record and span.
func Session(w *Who, s *Socket) notary.Finished {
	// Room for the ledger's four, as for a call's record.
	attrs := make([]attribute.KeyValue, 0, 16)
	attrs = append(attrs,
		attribute.String("hotline.integration.id", orNotPassed(w.ID)),
		attribute.String("hotline.ingress", w.Ingress),
		semconv.ClientAddress(w.Client),
		semconv.ServerAddress(w.Host),
	)
	attrs = append(attrs, w.Process...)
	attrs = append(attrs,
		attribute.Int64("hotline.websocket.from_app.size", s.FromApp.Size),
		attribute.Int64("hotline.websocket.from_vendor.size", s.FromVendor.Size),
		attribute.Int64("hotline.websocket.duration_us", micros(s.Opened, s.End)),
		attribute.String("hotline.websocket.from_app.hash", s.FromApp.Hash),
		attribute.String("hotline.websocket.from_vendor.hash", s.FromVendor.Hash),
	)
	span := evidence.Span{
		ID: s.Span, Parent: w.Trace.SpanID(), Name: "websocket session", Kind: trace.SpanKindInternal,
		Start: s.Opened, End: s.End,
	}
	if s.Read != nil {
		read := s.Read.attrs()
		attrs = append(attrs, read...)
		span.Attrs = read
	}
	return notary.Finished{
		Event: evidence.SessionEvent, Config: w.Config, Chain: w.Integration.Name, Trace: w.Trace.WithSpanID(s.Span), At: s.Opened,
		Attrs: attrs, Spans: []evidence.Span{span},
	}
}

// attrs is what the session record and span say about the messages.
func (r *Read) attrs() []attribute.KeyValue {
	var attrs []attribute.KeyValue
	if s := r.Close; s != nil {
		attrs = append(attrs, attribute.String("hotline.websocket.close.from", side(s.FromApp)))
		if s.Code != 0 {
			attrs = append(attrs, attribute.Int("hotline.websocket.close.code", s.Code))
		}
		if s.Reason != "" {
			attrs = append(attrs, attribute.String("hotline.websocket.close.reason", s.Reason))
		}
	} else {
		attrs = append(attrs,
			attribute.String("hotline.websocket.close.from", "none"),
			attribute.String("hotline.websocket.closed_first", side(!r.VendorFirst)))
	}
	attrs = append(attrs,
		attribute.Int64("hotline.websocket.from_app.pings", r.AppPings),
		attribute.Int64("hotline.websocket.from_app.pongs", r.AppPongs),
		attribute.Int64("hotline.websocket.from_vendor.pings", r.VendorPings),
		attribute.Int64("hotline.websocket.from_vendor.pongs", r.VendorPongs),
	)
	if r.UnreadFrom > 0 {
		attrs = append(attrs, attribute.Int64("hotline.websocket.unread_from_index", r.UnreadFrom))
	}
	return attrs
}

// side names a side of the session.
func side(app bool) string {
	if app {
		return "app"
	}
	return "vendor"
}

// Message is one message of a session, once its check ended.
type Message struct {
	// Session is the session span's id, the message span's parent.
	Session trace.SpanID
	Index   int64
	FromApp bool
	// Named is what the spec says the message is.
	Named spec.Message
	// Read says the message was read whole; Size, Unpacked and Packed are
	// set only then.
	Read     bool
	Size     int64
	Unpacked int64
	Packed   bool
	Start    time.Time
	End      time.Time
	// Found is what its check found, and Ran says the record has a check
	// status. Check is the check itself; nil when none ran.
	Found spec.Checked
	Ran   bool
	Check *Check
}

// SessionMessage is a message's record and its span, with the check's step
// under it.
func SessionMessage(w *Who, m *Message) notary.Finished {
	id := tracectx.NewSpanID()
	direction := "from_vendor"
	if m.FromApp {
		direction = "from_app"
	}
	named := m.Named
	attrs := make([]attribute.KeyValue, 0, 16)
	attrs = append(attrs,
		attribute.String("hotline.integration.id", orNotPassed(w.ID)),
		attribute.String("hotline.ingress", w.Ingress),
		attribute.Int64("hotline.websocket.message.index", m.Index),
		attribute.String("hotline.websocket.message.direction", direction),
		attribute.String("hotline.websocket.message.name", named.Name),
	)
	if m.Read {
		attrs = append(attrs, attribute.Int64("hotline.websocket.message.size", m.Size))
		if m.Packed {
			attrs = append(attrs, attribute.Int64("hotline.websocket.message.unpacked_size", m.Unpacked))
		}
	}
	// The operation, role and correlation id go on the span too, so a trace
	// store can group a request with its replies from the traces alone
	// (Peter, 2026-11-21, Q4, Q6 and Q9).
	var paired []attribute.KeyValue
	if named.Operation != "" {
		paired = append(paired,
			attribute.String("hotline.websocket.operation", named.Operation),
			attribute.String("hotline.websocket.message.role", named.Role))
	}
	if named.ConversationID != "" {
		paired = append(paired, attribute.String("messaging.message.conversation_id", named.ConversationID))
	}
	attrs = append(attrs, paired...)
	attrs = checked(attrs, m.Found, m.Ran, w.Config.MaxRecordedErrors)
	spans := []evidence.Span{{
		ID: id, Parent: m.Session, Name: "websocket message", Kind: trace.SpanKindInternal,
		Start: m.Start, End: m.End, Attrs: paired,
	}}
	if m.Check != nil {
		spans = append(spans, checkSpans("message spec check", id, *m.Check, append(m.Found.Request, m.Found.Response...), m.Found.Skipped)...)
	}
	return notary.Finished{
		Event: evidence.MessageEvent, Config: w.Config, Chain: w.Integration.Name, Trace: w.Trace.WithSpanID(id),
		At: m.Start, Attrs: attrs, Spans: spans,
	}
}
