package record

import (
	"time"

	"go.opentelemetry.io/otel/attribute"
	semconv "go.opentelemetry.io/otel/semconv/v1.43.0"
	"go.opentelemetry.io/otel/trace"

	"hotline-proxy/internal/config"
	"hotline-proxy/internal/evidence"
	"hotline-proxy/internal/notary"
)

// Short is a record of something that never became a forwarded call: a
// request the proxy refused, a tunnel whose TLS failed, or a connection
// an intercepting ingress relayed untouched or dropped. Each place fills
// it in and Minimal turns it into the record and its trace, so these
// records keep one shape (Peter, 2026-11-16, from the decomplect review).
type Short struct {
	ID string
	// Ingress, host, method and errorType are left out of the record when
	// empty, and status when 0.
	Ingress   string
	Client    string
	Host      string
	Method    string
	Status    int
	ErrorType string
	// Process are the attributes of the program that made the
	// connection, when the ingress knows it.
	Process []attribute.KeyValue
	// Extra are the attributes only this kind of record has, such as
	// hotline.intercept.mode.
	Extra []attribute.KeyValue
	Start time.Time
	// Config is the config in use when the connection or request arrived. A
	// relay can last long past a reload, and its record still belongs to
	// the config it ran under (ledger decision 11).
	Config *config.Config
	// Exchange says the app sent an HTTP request. Only then does the
	// record carry each side's body hash, of zero bytes, since no body was
	// read (ledger decision 8, Peter, 2026-11-16).
	Exchange bool
	// AppTLS, when set, is when the failed TLS setup with the app started
	// and ended, a step under the call span.
	AppTLS *[2]time.Time
	// SpanIDs makes the id of each step span, as Who's does.
	SpanIDs SpanIDs
}

// Minimal is s's record, minimal, with a trace of the call span, traced,
// under parent, and any step under it, ended at end. The call span failed
// when something went wrong.
func Minimal(s *Short, traced trace.SpanContext, parent trace.SpanID, end time.Time, h Hashes) notary.Finished {
	attrs := []attribute.KeyValue{attribute.String("hotline.integration.id", orNotPassed(s.ID))}
	if s.Ingress != "" {
		attrs = append(attrs, attribute.String("hotline.ingress", s.Ingress))
	}
	attrs = append(attrs, semconv.ClientAddress(s.Client))
	attrs = append(attrs, s.Process...)
	if s.Host != "" {
		attrs = append(attrs, semconv.ServerAddress(s.Host))
	}
	if s.Method != "" {
		attrs = append(attrs, semconv.HTTPRequestMethodKey.String(s.Method))
	}
	if s.Status != 0 {
		attrs = append(attrs, semconv.HTTPResponseStatusCode(s.Status))
	}
	attrs = append(attrs, s.Extra...)
	if s.ErrorType != "" {
		attrs = append(attrs, semconv.ErrorTypeKey.String(s.ErrorType))
	}
	attrs = append(attrs, attribute.Int64("hotline.timing.total_us", micros(s.Start, end)))
	if s.Exchange {
		attrs = append(attrs,
			attribute.String("hotline.request.body.hash", emptyBodyHash(h, "request", traced.TraceID(), traced.SpanID())),
			attribute.String("hotline.response.body.hash", emptyBodyHash(h, "response", traced.TraceID(), traced.SpanID())))
	}
	spans := []evidence.Span{callSpan(traced, parent, s.Start, end, s.ErrorType != "")}
	if s.AppTLS != nil {
		spans = append(spans, evidence.Span{ID: s.SpanIDs(), Parent: traced.SpanID(), Name: StepAppTLS,
			Kind: trace.SpanKindInternal, Start: s.AppTLS[0], End: s.AppTLS[1], Status: evidence.StatusError})
	}
	return notary.Finished{Config: s.Config, Chain: s.Config.Integration(s.ID).Name, Trace: traced, At: s.Start, Attrs: attrs, Spans: spans}
}
