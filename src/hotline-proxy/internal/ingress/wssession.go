package ingress

import (
	"bytes"
	"errors"
	"hotline-proxy/internal/tap"
	"io"
	"sync"
	"time"
)

// A WebSocket session side: one way of a session whose route lists its
// messages. The bytes pass on at once; a copy of them waits for the
// side's reader, which reads them with the frame reader and hands each
// whole message on to be named, checked and recorded (Peter, 2026-11-19,
// WebSocket slice 2).

// errLost says the copy of a session side's bytes stopped, because it could not
// fit in the check line's memory.
var errLost = errors.New("websocket: the copy of the messages did not fit in specChecks.queueMemory")

// seenMessage is a message whose last byte has passed: its place among
// the session's messages, both ways together, and when its first and last
// bytes passed.
type seenMessage struct {
	index      int64
	start, end time.Time
}

// chunk is a copy of bytes that passed, waiting for the reader, and the
// line's memory it holds.
type chunk struct {
	data []byte
	off  int
	held int64
}

// sessionSide is one way of a session: what the app sends, or what the vendor
// sends.
type sessionSide struct {
	r       *messageReader
	fromApp bool
	// unpack is set when the 101 agreed to permessage-deflate.
	unpack *tap.Inflater
	done   chan struct{}

	mu   sync.Mutex
	more *sync.Cond
	scan tap.FrameScanner
	// seen are the messages whose last byte passed, not yet read.
	seen   []seenMessage
	chunks []chunk
	// busy says the reader is reading, not waiting for bytes.
	busy  bool
	ended bool
	// lost says the copy stopped; the messages from then on are recorded
	// as overloaded.
	lost bool

	// pings and pongs are read by the reader alone, and by the session
	// record once done is closed.
	pings, pongs int64
	buf          []byte
}

func newSessionSide(r *messageReader, fromApp bool, unpack *tap.Inflater) *sessionSide {
	w := &sessionSide{r: r, fromApp: fromApp, unpack: unpack, done: make(chan struct{})}
	w.more = sync.NewCond(&w.mu)
	// uncaught: read runs the reading of the frames through the catcher, and its own
	// ending only hands on what was seen.
	go w.read()
	return w
}

// pass is told each piece of bytes as it passes. It only copies them: a
// reader that is waiting takes the copy whatever its size, as a free
// check worker does; one that is behind holds it in the check line's
// memory, and when that is full, the copy stops for good (Peter,
// 2026-11-19, Q17 and Q26). It also finds where each message ends, so the
// messages are numbered in the order they passed.
func (w *sessionSide) pass(p []byte) {
	if len(p) == 0 {
		return
	}
	at := w.r.c.h.Clock.Now()
	w.mu.Lock()
	defer w.mu.Unlock()
	w.scan.Feed(p, at, func(start time.Time) {
		w.seen = append(w.seen, seenMessage{index: w.r.messageCount.Add(1), start: start, end: at})
	})
	defer w.more.Signal()
	if w.lost {
		return
	}
	var held int64
	if w.busy || len(w.chunks) > 0 {
		if !w.r.c.h.Checks.Reserve(int64(len(p))) {
			w.lost = true
			return
		}
		held = int64(len(p))
	}
	w.chunks = append(w.chunks, chunk{data: bytes.Clone(p), held: held})
}

// end says no more bytes come, which the forwarder makes sure of: the
// reader reads what is left and stops.
func (w *sessionSide) end() {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.ended = true
	w.more.Signal()
}

// Read gives the reader the copied bytes, in order, waiting for more.
func (w *sessionSide) Read(p []byte) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	for len(w.chunks) == 0 {
		w.busy = false
		switch {
		case w.lost:
			return 0, errLost
		case w.ended:
			return 0, io.EOF
		}
		w.more.Wait()
	}
	w.busy = true
	c := &w.chunks[0]
	n := copy(p, c.data[c.off:])
	c.off += n
	if c.off == len(c.data) {
		w.r.c.h.Checks.Release(c.held)
		w.chunks[0] = chunk{}
		w.chunks = w.chunks[1:]
	}
	return n, nil
}

// read reads the side's messages until it ends, then records the
// messages it could not read.
func (w *sessionSide) read() {
	defer close(w.done)
	// When reading panics, the messages from there on are recorded
	// unchecked, with this reason.
	reason := "check_failed"
	w.r.c.h.Catcher.Run(w.r.c.logContext(), "websocket", func() {
		err := w.messages()
		reason = ""
		if errors.Is(err, errLost) {
			reason = "overloaded"
		}
	})
	w.mu.Lock()
	// Bytes still coming are not kept: nothing reads them.
	w.lost = true
	w.release()
	for {
		for len(w.seen) > 0 {
			seen := w.seen[0]
			w.seen = w.seen[1:]
			w.mu.Unlock()
			w.r.unread(w, seen, reason)
			w.mu.Lock()
		}
		if w.ended {
			w.mu.Unlock()
			return
		}
		w.more.Wait()
	}
}

// release gives back the memory of the copies still waiting. It is
// called locked.
func (w *sessionSide) release() {
	for _, c := range w.chunks {
		w.r.c.h.Checks.Release(c.held)
	}
	w.chunks = nil
}

// messages reads each message and hands it on, until the bytes end or
// can't be read.
func (w *sessionSide) messages() error {
	if w.buf == nil {
		w.buf = make([]byte, 32<<10)
	}
	// Handed over as io.Reader, so the arch lint's deep scan sees no arrow
	// from tap to ingress (packages.md, rule 1b).
	return tap.ReadMessages(io.Reader(w), w.unpack, w.buf, w.control, func(m tap.Message) {
		// The frame scanner saw this message end before its bytes were copied, so
		// it is first among those seen. It stays there until it is handed
		// on, so a message whose handing on panics is recorded as unread.
		w.mu.Lock()
		seen := w.seen[0]
		w.mu.Unlock()
		w.r.message(w, seen, m)
		w.mu.Lock()
		w.seen = w.seen[1:]
		w.mu.Unlock()
	})
}

// control handles a control frame: pings and pongs are counted, and the
// session's first close message is kept.
func (w *sessionSide) control(op byte, payload []byte) {
	switch op {
	case tap.OpPing:
		w.pings++
	case tap.OpPong:
		w.pongs++
	case tap.OpClose:
		w.r.closed(w.fromApp, payload)
	}
}
