package ingress

import (
	proxyconfig "hotline-proxy-config"
	"io"
	"net/http"
	"sync"
	"time"

	"go.opentelemetry.io/otel/trace"

	"hotline-proxy/internal/evidence"
	"hotline-proxy/internal/record"
	"hotline-proxy/internal/tap"
)

// session is a WebSocket after its 101: the bytes each side sends, counted
// and hashed as they pass, and when it opened. The opening call is recorded
// as soon as the 101 reaches the app, and the session in a record of its
// own when it ends, in the call's trace, under the call's span (Peter,
// 2026-11-18, WebSocket milestone 1).
type session struct {
	// span is the session span's id, which the session record and its
	// hashes carry.
	span trace.SpanID
	// fromVendor reads the vendor's side, and fromApp writes the app's
	// side to the vendor.
	fromVendor *tap.Tap
	fromApp    *countedWriter
	// opened is when the 101 reached the app; zero while it has not.
	opened time.Time
	// called closes once the opening call's record is handed on. The
	// session record waits for it, so a reader gets the call first.
	called chan struct{}
	// messageReader reads the messages, when the route lists them; nil
	// otherwise, and the session is counted in bytes only.
	messageReader *messageReader
}

// newSession sets up the session of a call whose vendor answered 101: its
// body is the vendor's side, read and written. When the call's route lists
// the session's messages in x-async-api, they are read too (Peter,
// 2026-11-19, WebSocket slice 2).
func (c *call) newSession(o *owner, resp *http.Response, toVendor io.Writer) *session {
	span := newSpanID()
	s := &session{span: span, called: make(chan struct{})}
	vendor := resp.Body
	if messages := o.route.Messages(); messages != nil {
		app, fromVendor := tap.DeflateAgreed(resp.Header.Values("Sec-WebSocket-Extensions"))
		s.messageReader = newMessageReader(c, span, messages, o.api.Checks.Has(proxyconfig.PartMessages), app, fromVendor)
		vendor = &vendorSideTap{ReadCloser: vendor, r: s.messageReader}
		toVendor = appSideTap{Writer: toVendor, r: s.messageReader}
	}
	s.fromVendor = &tap.Tap{ReadCloser: vendor, MAC: c.h.bodyHash("from_vendor", c.trace.WithSpanID(span)), Copy: &tap.BodyKeeper{}}
	s.fromApp = &countedWriter{Writer: toVendor, mac: c.h.bodyHash("from_app", c.trace.WithSpanID(span))}
	return s
}

// endReading ends the reading of the session's messages, if it reads them.
func (s *session) endReading() {
	if s.messageReader != nil {
		s.messageReader.end()
	}
}

// Switched is called once the 101 has reached the app: the opening call
// ends there and is recorded now, while the session goes on. The proxy
// keeps the session, so a stop can end it.
func (c *call) Switched() {
	at := c.h.Clock.Now()
	// A side not yet checked is checked now, as at the end of any call.
	c.checkRequest(c.owner.Load(), at)
	c.mark(func() { c.session.opened = at })
	c.recordThen(at, func(o *owner) (evidence.Call, *evidence.CertificateChain) { return c.record(o, at) }, func() { close(c.session.called) })
}

// sessionRecord builds the session's record and span, once it has ended
// and its opening call is recorded.
func (c *call) sessionRecord(o *owner, end time.Time) evidence.Call {
	c.mu.Lock()
	s := c.session
	opened := s.opened
	c.mu.Unlock()
	<-s.called
	fromApp, appHash := s.fromApp.counts()
	socket := record.Socket{
		Span: s.span, Opened: opened, End: end,
		FromApp: record.Body{Size: fromApp, Hash: appHash}, FromVendor: bodyFacts(s.fromVendor),
	}
	if s.messageReader != nil {
		read := s.messageReader.read()
		socket.Read = &read
	}
	who := c.who(o)
	return record.Session(&who, &socket)
}

// countedWriter is the app's side of a session on its way to the vendor:
// it counts and hashes every byte written.
type countedWriter struct {
	io.Writer
	mac tap.Hash

	mu   sync.Mutex
	size int64
}

func (w *countedWriter) Write(p []byte) (int, error) {
	n, err := w.Writer.Write(p)
	w.mu.Lock()
	w.size += int64(n)
	_, _ = w.mac.Write(p[:n])
	w.mu.Unlock()
	return n, err
}

// counts is how many bytes were written, and their hash.
func (w *countedWriter) counts() (int64, string) {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.size, w.mac.Sum()
}
