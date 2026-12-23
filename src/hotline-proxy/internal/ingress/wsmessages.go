package ingress

import (
	"encoding/binary"
	"io"
	"sync"
	"sync/atomic"

	"go.opentelemetry.io/otel/trace"

	"hotline-proxy/internal/checks"
	"hotline-proxy/internal/evidence"
	"hotline-proxy/internal/record"
	"hotline-proxy/internal/tap"
	"hotline-spec/spec"
)

// messageReader is how a session whose route lists its messages reads them: one
// session side each way, and what the session record says about them. Each message
// gets a record and a span of its own (Peter, 2026-11-19, WebSocket slice
// 2, Q1 and Q21).
type messageReader struct {
	c *call
	// session is the session span's id, the parent of each message span.
	session  trace.SpanID
	messages *spec.Messages
	// checked says the api's checks hold messages (Q27).
	checked      bool
	messageCount atomic.Int64
	app, vendor  *sessionSide

	// closing says the proxy closed the vendor's side, and vendorFirst that
	// the vendor's side ended before that.
	closing     atomic.Bool
	vendorFirst atomic.Bool

	mu sync.Mutex
	// shut is the session's first close message, nil while none came.
	shut *record.Close
	// unreadFrom is the index of the first message that could not be read,
	// 0 when every one was.
	unreadFrom int64
}

func newMessageReader(c *call, session trace.SpanID, messages *spec.Messages, checked bool, app, vendor *tap.Inflater) *messageReader {
	r := &messageReader{c: c, session: session, messages: messages, checked: checked}
	r.app = newSessionSide(r, true, app)
	r.vendor = newSessionSide(r, false, vendor)
	return r
}

// end says the session ended: both sides read what is left, and stop.
func (r *messageReader) end() {
	r.app.end()
	r.vendor.end()
}

// message names a whole message, starts its check, and records it once
// the check ends. Its name and correlation id are found here, in a step never dropped
// (Q14).
func (r *messageReader) message(w *sessionSide, seen seenMessage, m tap.Message) {
	named := r.messages.Name(w.fromApp, m.Data)
	body := spec.Body{Data: m.Data, TooLarge: m.Unpacked > int64(len(m.Data))}
	var check *checks.Check
	if r.checked && named.Name != spec.Unknown && !body.TooLarge {
		check = r.c.h.Checks.Run(r.c.logContext(), seen.end, int64(len(m.Data)), func() (spec.Checked, spec.Route) {
			return r.messages.Check(named, w.fromApp, m.Data), spec.Route{}
		})
	}
	r.c.recordLater(seen.end, func(o *owner) (evidence.Call, *evidence.CertificateChain) {
		return r.record(o, w, seen, &m, named, check, ""), nil
	})
}

// unread records a message the session side could not read, as overloaded when
// its copy did not fit in memory (Q26).
func (r *messageReader) unread(w *sessionSide, seen seenMessage, reason string) {
	r.mu.Lock()
	if r.unreadFrom == 0 || seen.index < r.unreadFrom {
		r.unreadFrom = seen.index
	}
	r.mu.Unlock()
	r.c.recordLater(seen.end, func(o *owner) (evidence.Call, *evidence.CertificateChain) {
		return r.record(o, w, seen, nil, spec.Message{Name: spec.Unknown}, nil, reason), nil
	})
}

// record builds a message's record and its span, with the check's step
// under it. m is nil for a message that was not read.
func (r *messageReader) record(o *owner, w *sessionSide, seen seenMessage, m *tap.Message, named spec.Message, check *checks.Check, skipped string) evidence.Call {
	message := record.Message{
		Session: r.session, Index: seen.index, FromApp: w.fromApp, Named: named,
		Start: seen.start, End: seen.end, Ran: true,
	}
	if m != nil {
		message.Read, message.Size, message.Unpacked, message.Packed = true, m.Size, m.Unpacked, m.Packed
	}
	switch {
	case check != nil:
		facts := waitCheck(check)
		message.Found, message.Check = facts.Found, &facts
	case !r.checked:
		// A part left out of checks leaves no result and no reason (Q27).
		message.Ran = false
	case skipped != "":
		message.Found.Skipped = skipped
	case named.Skipped != "":
		message.Found.Skipped = named.Skipped
	case named.Name != spec.Unknown:
		message.Found.Skipped = "body_too_large"
	default:
		message.Ran = false
	}
	who := r.c.who(o)
	return record.SessionMessage(&who, &message)
}

// closed keeps the session's first close message: its code and reason,
// when it has them.
func (r *messageReader) closed(fromApp bool, payload []byte) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.shut != nil {
		return
	}
	r.shut = &record.Close{FromApp: fromApp}
	if len(payload) >= 2 {
		r.shut.Code = int(binary.BigEndian.Uint16(payload))
		r.shut.Reason = string(payload[2:])
	}
}

// read is what reading the messages found, once both sides are read,
// which it waits for.
func (r *messageReader) read() record.Read {
	<-r.app.done
	<-r.vendor.done
	r.mu.Lock()
	defer r.mu.Unlock()
	read := record.Read{
		VendorFirst: r.vendorFirst.Load(), UnreadFrom: r.unreadFrom,
		AppPings: r.app.pings, AppPongs: r.app.pongs, VendorPings: r.vendor.pings, VendorPongs: r.vendor.pongs,
	}
	read.Close = r.shut
	return read
}

// vendorSideTap passes the vendor's bytes to its session side as they are read, and
// notes when the vendor's side ended before the proxy closed it.
type vendorSideTap struct {
	io.ReadCloser
	r *messageReader
}

func (v *vendorSideTap) Read(p []byte) (int, error) {
	n, err := v.ReadCloser.Read(p)
	v.r.vendor.pass(p[:n])
	if err != nil && !v.r.closing.Load() {
		v.r.vendorFirst.Store(true)
	}
	return n, err
}

func (v *vendorSideTap) Close() error {
	v.r.closing.Store(true)
	return v.ReadCloser.Close()
}

// appSideTap passes the app's bytes to its session side just before they
// are written to the vendor. Passing them first numbers the app's message
// before the vendor can answer it: passed after the write, a quick answer
// could be numbered first. Bytes a failed write leaves unsent are passed
// too; the session ends with that error.
type appSideTap struct {
	io.Writer
	r *messageReader
}

func (a appSideTap) Write(p []byte) (int, error) {
	a.r.app.pass(p)
	return a.Writer.Write(p)
}
