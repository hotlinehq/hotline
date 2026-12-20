package ingress

import (
	"context"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"

	"hotline-proxy/internal/checks"
	"hotline-proxy/internal/config"
	"hotline-proxy/internal/evidence"
	"hotline-proxy/internal/record"
	"hotline-proxy/internal/tap"

	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/trace"
)

// finish ends the call once the response has gone back to the app. A side not
// yet checked, such as a request never sent, is checked now, when the call
// has a spec. The record and trace are made once the checks end, in the
// background, as for every call.
func (c *call) finish() {
	end := c.h.Clock.Now()
	c.mu.Lock()
	session := c.session
	switched := session != nil && !session.opened.IsZero()
	streamed := c.stream != nil && !c.stream.opened.IsZero()
	var unwatch func()
	if streamed {
		unwatch = c.stream.unwatch
	}
	c.mu.Unlock()
	if session != nil && !switched {
		// The vendor answered 101 but the switch failed, so no session
		// runs: its readers stop now, or they would wait forever.
		session.endReading()
	}
	if streamed {
		// The call was recorded when its headers reached the app; what
		// ended now is the stream.
		unwatch()
		c.recordLater(end, func() (evidence.Call, *evidence.CertificateChain) { return c.streamRecord(end), nil })
		return
	}
	if switched {
		// The call was recorded at its 101; what ended now is the session.
		// Its wires read what is left of its messages.
		c.session.endReading()
		c.recordLater(end, func() (evidence.Call, *evidence.CertificateChain) { return c.sessionRecord(end), nil })
		return
	}
	if c.api != nil {
		c.checkRequest(end)
		c.mu.Lock()
		resp := c.resp
		c.mu.Unlock()
		c.checkResponse(end, resp)
	}
	c.recordLater(end, func() (evidence.Call, *evidence.CertificateChain) { return c.record(end) })
}

// record gathers the call's facts once its checks have ended, tells the
// probes of its endpoint how it went, and builds its record and trace. It
// gives the vendor's certificate too, which the notary keeps in a record
// of its own.
func (c *call) record(end time.Time) (evidence.Call, *evidence.CertificateChain) {
	f := c.facts(end)
	endpoint := net.JoinHostPort(c.host, c.port)
	f.Probe = c.h.Probes.NoteCall(endpoint, c.scheme == "https", c.transport == c.h.Internal, record.Failed(&f).ErrorType, f.Peer, c.trace)
	return record.Call(&f, c.h.Hashes), f.Vendor
}

// who is what every record of the call names.
func (c *call) who() record.Who {
	return record.Who{
		Config: c.cfg, Integration: c.integration, ID: c.id, Ingress: c.ingress,
		Client: clientIP(c.in.RemoteAddr), Host: c.host, Process: c.process, Trace: c.trace,
		SpanIDs: newSpanID,
	}
}

// facts are what the call left behind, as plain values, once both its
// checks ended, which it waits for.
func (c *call) facts(end time.Time) record.Facts {
	req, response := waitCheck(c.reqCheck), waitCheck(c.responseCheck)
	c.mu.Lock()
	defer c.mu.Unlock()
	f := record.Facts{
		Who: c.who(), API: c.api, Route: c.specRoute(), Parent: c.parent, VendorSpan: c.vendorSpan,
		Start: c.start, End: end, Target: c.target, Scheme: c.scheme, Port: c.port,
		Method: c.in.Method, Header: c.in.Header, Status: c.status, ErrorType: c.errorType, FailedStep: c.failedStep,
		Peer: c.peer, Vendor: c.vendor, AppFailed: c.appFailed(),
		Timing: record.Timing{
			AppTimed: c.appTimed, AppStart: c.appStart, AppEnd: c.appEnd, VendorIn: c.vendorIn, VendorOut: c.vendorOut,
			Looked: c.looked, GotAt: c.gotAt, Wrote: c.wrote, FirstByte: c.firstByte, Connected: c.connected, Reused: c.reused,
		},
		RequestBody: bodyFacts(c.reqBody), RequestCheck: req, ResponseCheck: response,
	}
	for i, p := range phases() {
		f.Timing.Phases[i] = c.times[p]
	}
	if c.resp != nil {
		f.Response = &record.Response{Header: c.resp.Header, Proto: c.resp.Proto}
		if c.resp.TLS != nil {
			f.Response.TLSVersion = c.resp.TLS.Version
		}
	}
	if c.respBody != nil {
		body := bodyFacts(c.respBody)
		f.ResponseBody = &body
	}
	return f
}

// waitCheck waits for a check to end, and is what it left behind.
func waitCheck(s *checks.Check) record.Check {
	r := s.Result()
	return record.Check{Found: r.Found, Ran: r.Ran, Start: r.Start, Waited: r.Waited, End: r.End, Dropped: r.Dropped}
}

// bodyFacts is what a body left behind once it passed.
func bodyFacts(t *tap.Tap) record.Body {
	size, err := t.Counts()
	saved, cut := t.SavedBody()
	return record.Body{Size: size, Broken: err != nil, Hash: t.Hashed(), Saved: saved, Cut: cut, Files: t.FormFiles()}
}

// Prober is what a call needs of the probes of its vendor's endpoint: it
// tells them how the call went and gets back what its record carries of
// the latest probe (Peter, 2026-12-07, Q14). The probe package is one.
type Prober interface {
	NoteCall(endpoint string, tls, allowInternal bool, errorType, peer string, cause trace.SpanContext) []attribute.KeyValue
}

// recordRefused records a request the proxy read but did not forward, with a
// minimal record and a trace of the call span alone. The vendor host is in
// it only when the request named one.
func (h *Services) recordRefused(r *http.Request, start time.Time, cfg *config.Config, ingress, id string, target *url.URL, status int) {
	s := record.Short{
		ID: id, Ingress: ingress, Client: clientIP(r.RemoteAddr), Method: r.Method, Status: status,
		ErrorType: "http_request_error", Start: start, Config: cfg, Exchange: true,
	}
	if target != nil {
		s.Host = strings.ToLower(target.Hostname())
	}
	h.recordShort(r.Context(), s, r.Header)
}

// recordShort records s, minimal, with a trace of the call span and any
// step under it. The call span failed when something went wrong. header is
// the request's headers, read for the app's trace context; nil when there
// was no request.
func (h *Services) recordShort(ctx context.Context, s record.Short, header http.Header) {
	end := h.Clock.Now()
	s.SpanIDs = newSpanID
	traced, parent, _ := traceOf(s.Config.Integration(s.ID), header, s.Start)
	h.recordThen(ctx, s.Config, s.Config.Integration(s.ID).Name, end, recorded(record.Minimal(&s, traced, parent, end, h.Hashes)), nil)
}

// recordLater records what build makes, observed at ended, in the call's
// chain of the config it started with.
func (c *call) recordLater(ended time.Time, build func() (evidence.Call, *evidence.CertificateChain)) {
	c.recordThen(ended, build, nil)
}

// recordThen is recordLater, and then runs then, as Services.recordThen.
func (c *call) recordThen(ended time.Time, build func() (evidence.Call, *evidence.CertificateChain), then func()) {
	c.h.recordThen(c.logContext(), c.cfg, c.integration.Name, ended, build, then)
}

// recordThen is the one way every call is recorded: in the background,
// apart from the call, so the app's connection is free as soon as its response
// is sent (Peter, 2026-11-12). ended is when what the record is about
// ended, which the caller read from the clock as
// it happened: the record's observed time (packages decision 8). build
// makes the record and trace, and gives
// the vendor's certificate when there is one; they are then handed to the
// notary, in chain of cfg, and measured for the proxy's own numbers.
// Shutdown waits for it, as for a call in flight. It is only called while
// the call itself is still counted in flight. then, when set, runs once
// the record is handed on, so the records that must come after it can
// wait for it. ctx is the call's: the crash catcher logs with its names,
// and the record starts from it, without its cancel, with the record's
// trace on it, so the call's duration measure keeps that trace as the
// exemplar of its bucket.
func (h *Services) recordThen(ctx context.Context, cfg *config.Config, chain string, ended time.Time, build func() (evidence.Call, *evidence.CertificateChain), then func()) {
	h.Calls.Add(1)
	// uncaught: the record is built and handed on inside the catcher;
	// then runs even when that panics, so the records that wait for this
	// one still go out.
	go func() {
		defer h.Calls.Done()
		h.Catcher.Run(ctx, "record", func() {
			call, vendor := build()
			call.Observed = ended
			recordCtx := trace.ContextWithSpanContext(context.WithoutCancel(ctx), call.Trace)
			h.Notary.Record(recordCtx, cfg, chain, call, vendor)
			if call.Event == "" {
				// Only a call has a total time to measure.
				h.Own.MeasureCall(recordCtx, call.Attrs)
			}
		})
		if then != nil {
			then()
		}
	}()
}

// recorded is a record already made, with no vendor certificate, for
// recordThen.
func recorded(call evidence.Call) func() (evidence.Call, *evidence.CertificateChain) {
	return func() (evidence.Call, *evidence.CertificateChain) { return call, nil }
}

// clientIP is the IP of an address with a port.
func clientIP(address string) string {
	host, _, _ := net.SplitHostPort(address)
	return host
}
