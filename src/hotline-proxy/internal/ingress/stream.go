package ingress

import (
	proxyconfig "hotline-proxy-config"
	"io"
	"mime"
	"net/http"
	"sync"
	"sync/atomic"
	"time"

	"go.opentelemetry.io/otel/trace"

	"hotline-proxy/internal/checks"
	"hotline-proxy/internal/evidence"
	"hotline-proxy/internal/record"
	"hotline-proxy/internal/tap"
	"hotline-spec/spec"
)

// responseStream is a streamed response whose spec gives an itemSchema: its stream items,
// read as they pass. As for a WebSocket, the call is recorded as soon as
// the response's headers reach the app, each stream item in a record of its own as
// it ends, and the stream in a record of its own when it ends, in the
// call's trace, under the call's span (Peter, 2026-11-21, M2, Q1 to Q3).
type responseStream struct {
	c *call
	// span is the stream span's id, which the stream record, its hash and
	// every stream item's span carry.
	span       trace.SpanID
	itemSchema *spec.ItemSchema
	// checked says the api's checks hold the response body, so each stream item
	// is checked.
	checked bool
	// bytes is what the vendor sends after the headers, counted and hashed
	// with the stream's span as it passes on to the app.
	bytes *tap.Tap
	// read cuts the bytes into stream items, by the response's media type;
	// only the tap that passes them uses it.
	read      tap.StreamItemReader
	itemCount int64
	// opened is when the headers reached the app; zero while they have not.
	// appLeft says the app was gone by then: the call record says so,
	// while the stream goes on writing to the app.
	opened  time.Time
	appLeft bool
	// unwatch stops watching for the app to leave, once the stream ends.
	unwatch func()
	// endedWhole says the vendor ended the stream whole before the proxy
	// cut it off; the call's mu guards it, as cutVendor reads it.
	endedWhole bool
	// recording counts the stream item records not yet made, and invalid the
	// stream items whose check found a problem, for the stream record.
	recording sync.WaitGroup
	invalid   atomic.Int64
	// called closes once the call's record is handed on: every stream item record
	// waits for it, and the stream record for them, so a reader gets the
	// call first and the stream last. The forwarder sends a stream's
	// headers before it reads a byte of the body, so no stream item comes before
	// the stream opened.
	called chan struct{}
}

// newStream sets up the stream of a response that has stream items in the spec, and
// the tap its bytes pass through.
func (c *call) newStream(o *owner, itemSchema *spec.ItemSchema, header http.Header, body io.ReadCloser) *responseStream {
	s := &responseStream{
		c: c, span: newSpanID(), itemSchema: itemSchema, checked: o.api.Checks.Has(proxyconfig.PartResponseBody),
		called: make(chan struct{}),
	}
	s.bytes = &tap.Tap{
		ReadCloser: body, MAC: c.h.bodyHash("stream", c.trace.WithSpanID(s.span)), Stream: s,
		Saver: tap.BodySaver{Limit: saved(o.integration), Expect: -1}, Copy: &tap.BodyKeeper{},
	}
	mediaType, _, _ := mime.ParseMediaType(header.Get("Content-Type"))
	s.read = tap.NewStreamItemReader(mediaType, s.checkStreamItem)
	return s
}

// Pass reads the bytes of the response as they pass on to the app.
func (s *responseStream) Pass(p []byte) {
	if len(p) > 0 {
		s.read.Pass(p, s.c.h.Clock.Now())
	}
}

// EndedWhole says the vendor ended the stream whole, so a stream item left open
// is read as its format says. When the proxy had already cut the vendor
// off, the cut won and the stream is cut: a stream item left open is no
// item then (from the pull request's review).
func (s *responseStream) EndedWhole() {
	var whole bool
	s.c.mark(func() { whole = !s.c.vendorCut; s.endedWhole = whole })
	if whole {
		s.read.End()
	}
}

// streamOpened is called once the response's headers have reached the app: the call
// ends there and is recorded now, while the stream goes on. The proxy keeps
// the stream, so a stop can end it. Over HTTP/2, once the app has gone, the
// stream ends at once, even while the vendor is silent: a stream has
// nothing left to finish for an app that is gone, and an abandoned stream
// would hold a vendor connection. Over HTTP/1.1 it ends at the first write
// that fails, since an app that only stopped sending looks gone too
// (Peter, 2026-12-14).
func (c *call) streamOpened() {
	at := c.h.Clock.Now()
	c.mu.Lock()
	resp := c.resp
	c.vendorOut = at
	c.stream.opened, c.stream.appLeft = at, c.app.failed()
	c.stream.unwatch = func() {}
	// Over HTTP/1.1 the app's context also ends for an app that only
	// stopped sending and still reads, as Go's server takes the end of its
	// input for a closed connection; over HTTP/2 only an app that left ends
	// it.
	if c.in.ProtoMajor == 2 {
		c.stream.unwatch = c.app.whenGone(c.cutVendor)
	}
	c.mu.Unlock()
	o := c.owner.Load()
	c.checkRequest(o, at)
	c.checkResponse(o, at, resp)
	c.recordThen(at, func(o *owner) (evidence.Call, *evidence.CertificateChain) { return c.record(o, at) }, func() { close(c.stream.called) })
}

// appFailed says the app did not get the whole response. A stream's call
// ends with the headers, so for it this is how things stood then. It
// reads the call, which is locked.
func (c *call) appFailed() bool {
	if c.stream != nil && !c.stream.opened.IsZero() {
		return c.stream.appLeft
	}
	return c.app.failed()
}

// checkStreamItem starts the check of one stream item, and records it once the check ends.
func (s *responseStream) checkStreamItem(e tap.StreamItem) {
	s.itemCount++
	index := s.itemCount
	var check *checks.Check
	if s.checked && e.AsJSON != nil {
		check = s.c.h.Checks.Run(s.c.logContext(), e.End, int64(len(e.AsJSON)), func() (spec.Checked, spec.Route) {
			return s.itemSchema.Check(e.AsJSON), spec.Route{}
		})
	}
	s.recording.Add(1)
	// The stream item is done once its record is handed on, so the stream
	// record, which waits for every stream item, always comes after them.
	s.c.recordThen(e.End, func(o *owner) (evidence.Call, *evidence.CertificateChain) {
		<-s.called
		return s.record(o, index, e, check), nil
	}, s.recording.Done)
}

// record builds a stream item's record and its span, with the check's step under
// it.
func (s *responseStream) record(o *owner, index int64, e tap.StreamItem, check *checks.Check) evidence.Call {
	item := record.Item{Stream: s.span, Index: index, Size: e.Size, Start: e.Start, End: e.End, Ran: s.checked}
	switch {
	case check != nil:
		facts := waitCheck(check)
		item.Found, item.Check = facts.Found, &facts
	case s.checked:
		item.Found.Skipped = "body_too_large"
	}
	if len(item.Found.Response) > 0 {
		s.invalid.Add(1)
	}
	who := s.c.who(o)
	return record.StreamItem(&who, &item)
}

// streamRecord builds the stream's record and span once it has ended and
// every stream item is recorded.
func (c *call) streamRecord(o *owner, end time.Time) evidence.Call {
	s := c.stream
	s.recording.Wait()
	c.mu.Lock()
	opened, cut := s.opened, c.vendorCut
	c.mu.Unlock()
	bytes := bodyFacts(s.bytes)
	who := c.who(o)
	return record.Stream(&who, &record.Streamed{
		Span: s.span, Opened: opened, End: end, Items: s.itemCount, Invalid: s.invalid.Load(),
		Bytes: bytes, Cut: bytes.Broken || c.app.failed() || cut,
	}, c.h.Hashes)
}
