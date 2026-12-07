package ingress

import (
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"

	"hotline-proxy/internal/checks"
	"hotline-proxy/internal/config"
	"hotline-proxy/internal/notary"
	"hotline-proxy/internal/probe"
	"hotline-proxy/internal/record"
	"hotline-proxy/internal/traffic"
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
	c.mu.Unlock()
	if session != nil && !switched {
		// The vendor answered 101 but the switch failed, so no session
		// runs: its readers stop now, or they would wait forever.
		session.endReading()
	}
	if streamed {
		// The call was recorded when its headers reached the app; what
		// ended now is the stream.
		c.h.recordLater(func() notary.Finished { return c.streamRecord(end) })
		return
	}
	if switched {
		// The call was recorded at its 101; what ended now is the session.
		// Its wires read what is left of its messages.
		c.session.endReading()
		c.h.recordLater(func() notary.Finished { return c.sessionRecord(end) })
		return
	}
	if c.api != nil {
		c.checkRequest(end)
		c.mu.Lock()
		resp := c.resp
		c.mu.Unlock()
		c.checkResponse(end, resp)
	}
	c.h.recordLater(func() notary.Finished { return c.record(end) })
}

// record gathers the call's facts once its checks have ended, tells the
// probes of its endpoint how it went, and builds its record and trace.
func (c *call) record(end time.Time) notary.Finished {
	f := c.facts(end)
	failed := record.Failed(&f)
	link := c.h.Probes.NoteCall(c.probeTarget(), outcome(failed, f.Peer), c.trace)
	f.Probe = probe.Attrs(nil, link, failed.ErrorType != "")
	return record.Call(&f, &c.h.Hashes)
}

// who is what every record of the call names.
func (c *call) who() record.Who {
	return record.Who{
		Config: c.cfg, Integration: c.integration, ID: c.id, Ingress: c.ingress,
		Client: clientIP(c.in.RemoteAddr), Host: c.host, Process: c.process, Trace: c.trace,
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
	ran := s.Wait()
	return record.Check{Found: s.Found(), Ran: ran, Start: s.Start(), Waited: s.Waited(), End: s.End(), Dropped: s.Dropped()}
}

// bodyFacts is what a body left behind once it passed.
func bodyFacts(t *traffic.Tap) record.Body {
	size, err := t.Counts()
	saved, cut := t.SavedBody()
	return record.Body{Size: size, Broken: err != nil, Hash: t.Hashed(), Saved: saved, Cut: cut, Files: t.FormFiles()}
}

// probeTarget is the call's vendor endpoint, as a probe of it needs it.
func (c *call) probeTarget() probe.Target {
	return probe.Target{Host: c.host, Port: c.port, TLS: c.scheme == "https", AllowInternal: c.transport == c.h.Internal}
}

// outcome is what the call tells the probes of its endpoint: it failed to
// connect, it connected to peer, or it never tried.
func outcome(failed record.Failure, peer string) probe.Outcome {
	switch {
	case probe.ConnectFailure(failed.ErrorType):
		return probe.FailedToConnect
	case peer != "":
		return probe.Connected
	}
	return probe.NeverTried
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
	h.recordShort(s, r.Header)
}

// recordShort records s, minimal, with a trace of the call span and any
// step under it. The call span failed when something went wrong. header is
// the request's headers, read for the app's trace context; nil when there
// was no request.
func (h *Services) recordShort(s record.Short, header http.Header) {
	end := h.Clock.Now()
	traced, parent, _ := traceOf(s.Config.Integration(s.ID), header, s.Start)
	h.recordLater(recorded(record.Minimal(&s, traced, parent, end, &h.Hashes)))
}

// recordLater is the one way every call is recorded: in the background,
// apart from the call, so the app's connection is free as soon as its response
// is sent (Peter, 2026-11-12). build makes the record and trace, which are
// then handed to the exporters and measured for the proxy's own numbers.
// Shutdown waits for it, as for a call in flight. It is only called while
// the call itself is still counted in flight.
func (h *Services) recordLater(build func() notary.Finished) {
	h.recordThen(build, nil)
}

// recordThen is recordLater, and then, when set, runs once the record is
// handed on, so the records that must come after it can wait for it.
func (h *Services) recordThen(build func() notary.Finished, then func()) {
	h.Calls.Add(1)
	// uncaught: the record is built and handed on inside the catcher;
	// then runs even when that panics, so the records that wait for this
	// one still go out.
	go func() {
		defer h.Calls.Done()
		h.Catcher.Run("record", nil, func() {
			f := build()
			h.Notary.Record(recordContext(f.Trace), f)
			if f.Event == "" {
				// Only a call has a total time to measure.
				h.Own.MeasureCall(f.Attrs)
			}
		})
		if then != nil {
			then()
		}
	}()
}

// recorded is a record already made, for recordLater.
func recorded(f notary.Finished) func() notary.Finished { return func() notary.Finished { return f } }

// clientIP is the IP of an address with a port.
func clientIP(address string) string {
	host, _, _ := net.SplitHostPort(address)
	return host
}
