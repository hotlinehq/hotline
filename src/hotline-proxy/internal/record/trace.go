package record

import (
	"time"

	"go.opentelemetry.io/otel/attribute"
	semconv "go.opentelemetry.io/otel/semconv/v1.43.0"
	"go.opentelemetry.io/otel/trace"

	"hotline-proxy/internal/evidence"
	"hotline-proxy/internal/spec"
	"hotline-proxy/internal/tracectx"
)

// The names of a call's steps, as its spans show them. The call names the
// step it failed in with these same names, and spans marks the span of
// that name as failed, so a renamed step stays marked.
const (
	StepAppTLS    = "app tls handshake"
	StepRouting   = "routing"
	StepDNS       = "dns lookup"
	StepConnect   = "tcp connect"
	StepVendorTLS = "vendor tls handshake"
	StepSend      = "send call"
	StepWait      = "wait for vendor"
	StepReceive   = "receive response"
	StepResponse  = "response to app"
)

// PhaseSteps are the names of the steps of the vendor connection, in the
// order of Timing.Phases.
func PhaseSteps() [3]string { return [3]string{StepDNS, StepConnect, StepVendorTLS} }

// spanRoom is the most spans a call's trace holds: the call, app TLS,
// routing, the vendor call and its connection phases, sending, waiting and
// receiving, the response, and two spans for each side's spec check.
const spanRoom = 4 + len(Timing{}.Phases) + 3 + 1 + 2*2

// opened is when the call's time starts: when it reached the proxy or, on
// the first call of an app's TLS connection, when TLS with the app started
// to be set up (Peter, 2026-10-31).
func (f *Facts) opened() time.Time {
	if f.Timing.AppTimed {
		return f.Timing.AppStart
	}
	return f.Start
}

// spans are the steps of the call, as its trace (Peter, 2026-10-31). A step
// that did not happen has no span. Spans hold nothing the record holds, so
// only two of them have an attribute.
func (f *Facts) spans(opened time.Time, failed Failure) []evidence.Span {
	t, end := f.Timing, f.End
	call := callSpan(f.Trace, f.Parent, opened, end, failed.ErrorType != "" || f.AppFailed)
	// Room for every step at once, the check spans too, so the list is
	// made once and never copied as it grows.
	spans := make([]evidence.Span, 0, spanRoom)
	spans = append(spans, call)
	step := func(parent trace.SpanID, name string, from, to time.Time, attrs ...attribute.KeyValue) {
		spans = append(spans, evidence.Span{
			ID: tracectx.NewSpanID(), Parent: parent, Name: name, Kind: trace.SpanKindInternal,
			Start: from, End: to, Status: evidence.FailedIf(name == failed.Step), Attrs: attrs,
		})
	}
	if t.AppTimed {
		step(call.ID, StepAppTLS, t.AppStart, t.AppEnd)
	}
	step(call.ID, StepRouting, f.Start, t.VendorIn)
	// The response ends when the vendor's response ended, or when the call
	// failed.
	out := orTime(t.VendorOut, end)
	vendor := evidence.Span{
		ID: f.VendorSpan, Parent: call.ID, Name: "vendor call", Kind: trace.SpanKindClient,
		Start: t.VendorIn, End: out, Status: evidence.FailedIf(failed.ErrorType != ""),
	}
	if t.Connected {
		vendor.Attrs = []attribute.KeyValue{attribute.Bool("hotline.connection.reused", t.Reused)}
	}
	spans = append(spans, vendor)
	for i, name := range PhaseSteps() {
		phase := t.Phases[i]
		if phase[0].IsZero() {
			continue
		}
		var attrs []attribute.KeyValue
		if name == StepDNS && t.Looked != "" {
			attrs = append(attrs, semconv.DNSQuestionName(t.Looked))
		}
		step(vendor.ID, name, phase[0], orTime(phase[1], out), attrs...)
	}
	if !t.GotAt.IsZero() {
		step(vendor.ID, StepSend, t.GotAt, orTime(t.Wrote, out))
	}
	if !t.Wrote.IsZero() && (t.FirstByte.IsZero() || !t.FirstByte.Before(t.Wrote)) {
		step(vendor.ID, StepWait, t.Wrote, orTime(t.FirstByte, out))
	}
	if !t.FirstByte.IsZero() {
		step(vendor.ID, StepReceive, t.FirstByte, out)
	}
	step(call.ID, StepResponse, out, end)
	// The app hung up: the vendor did nothing wrong, so only the last step
	// fails (Peter, 2026-10-31).
	spans[len(spans)-1].Status = evidence.FailedIf(f.AppFailed)
	return spans
}

// orTime is t, or instead when t is not set.
func orTime(t, instead time.Time) time.Time {
	if t.IsZero() {
		return instead
	}
	return t
}

// callSpan is the span of the whole call, under the app's span when the app
// sent one. Its id is the record's span id, which links the two.
func callSpan(sc trace.SpanContext, parent trace.SpanID, from, to time.Time, failed bool) evidence.Span {
	return evidence.Span{
		ID: sc.SpanID(), Parent: parent, Name: "hotline call", Kind: trace.SpanKindServer,
		Start: from, End: to, Status: evidence.FailedIf(failed),
	}
}

// checkSpans are the step of one side's check, under parent, error when that side broke
// the spec, ok when it passed, unset when part of it was skipped, and under
// it the wait for a free worker. The wait is an error with error.type
// overloaded when the check gave way in a full line (Peter, 2026-11-02).
func checkSpans(name string, parent trace.SpanID, s Check, found []spec.Finding, skipped string) []evidence.Span {
	check := evidence.Span{
		ID: tracectx.NewSpanID(), Parent: parent, Name: name, Kind: trace.SpanKindInternal,
		Start: s.Start, End: s.End, Status: evidence.FailedIf(len(found) > 0),
	}
	if len(found) == 0 && skipped == "" {
		check.Status = evidence.StatusOK
	}
	wait := evidence.Span{
		ID: tracectx.NewSpanID(), Parent: check.ID, Name: "wait for check worker", Kind: trace.SpanKindInternal,
		Start: s.Start, End: s.Waited, Status: evidence.FailedIf(s.Dropped),
	}
	if s.Dropped {
		wait.Attrs = []attribute.KeyValue{semconv.ErrorTypeKey.String("overloaded")}
	}
	return []evidence.Span{check, wait}
}
