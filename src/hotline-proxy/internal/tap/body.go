// Package tap reads a call's bytes as they pass, and never changes them,
// as a tap on a line listens without touching it. It counts and hashes
// bodies, keeps the copies the checks and the file exporters need, reads
// form parts, cuts streams into their items, and reads WebSocket frames
// (Peter, 2026-12-07, from the package map review). It was named traffic
// until Peter renamed it, as that name said too little about what it does
// (Q17).
package tap

import (
	"errors"
	"io"
	"slices"
	"sync"

	"hotline-spec/spec"
)

// KeptBody is how much of each body the proxy keeps for the checks.
const KeptBody = 2 << 20

// ItemStream reads a body's stream items as the bytes pass: Pass gets
// each piece, and EndedWhole says the body was read to its end.
type ItemStream interface {
	Pass(p []byte)
	EndedWhole()
}

// Hash is the keyed hash every byte of a body goes through, for the
// record. Tap needs only to feed it and read it once the body ends, so it
// knows the ledger's body hash only as these two methods (Peter,
// 2026-12-07: the user defines the interface). Write never fails, and Sum
// gives the hash as text, the same text when asked again.
type Hash interface {
	Write(p []byte) (int, error)
	Sum() string
}

// Tap passes a body straight on, and hands each piece that passes to the
// parts that need it, each with one job (Peter, 2026-11-16, from the
// decomplect review): it counts the bytes, mac hashes every byte for the
// ledger, saver keeps a copy for the file exporters, and copy keeps a
// copy for the checks. done, if set, runs once when the body ends: read to
// the end, broken off, or closed early. The request body is read by the
// transport, which may still be reading when the record is made, so Tap
// holds one lock for all its parts.
type Tap struct {
	io.ReadCloser
	Done     func()
	finished sync.Once
	// Wait, if set, runs before each read and limits how long it may take.
	Wait func() func() bool

	MAC   Hash
	Saver BodySaver
	// Copy keeps the body for the checks: whole, or a multipart request
	// body part by part. Never nil.
	Copy BodyCopy
	// Stream, when set, reads the body's Stream items as they pass.
	Stream ItemStream

	mu   sync.Mutex
	size int64
	err  error
	// ended says a read reached the end of the body.
	ended bool
}

func (t *Tap) Read(p []byte) (int, error) {
	if t.Wait != nil {
		defer t.Wait()()
	}
	n, err := t.ReadCloser.Read(p)
	t.mu.Lock()
	t.size += int64(n)
	_, _ = t.MAC.Write(p[:n])
	t.Saver.add(p[:n])
	t.Copy.add(p[:n])
	if t.Stream != nil {
		t.Stream.Pass(p[:n])
		if errors.Is(err, io.EOF) {
			t.Stream.EndedWhole()
		}
	}
	if err != nil && !errors.Is(err, io.EOF) {
		t.err = err
	}
	t.ended = t.ended || errors.Is(err, io.EOF)
	t.mu.Unlock()
	if err != nil {
		t.Finish()
	}
	return n, err
}

func (t *Tap) Close() error {
	t.Finish()
	return t.ReadCloser.Close()
}

// Finish runs done once. The body can end on two goroutines at once: a
// WebSocket's copy reads it to its end while the call ending closes it.
func (t *Tap) Finish() {
	t.finished.Do(func() {
		if t.Done != nil {
			t.Done()
		}
	})
}

// Counts says how many bytes passed so far, and why the body broke off,
// if it did.
func (t *Tap) Counts() (int64, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.size, t.err
}

// Whole says the whole body passed: a read reached its end, or as many
// bytes passed as length, the body's announced length, when it is known
// (0 or more). A body nobody read to its end is whole only when it was
// announced as empty.
func (t *Tap) Whole(length int64) bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.ended || (length >= 0 && t.size >= length)
}

// Hashed is the hash of the bytes that passed so far: of zero bytes when
// none did.
func (t *Tap) Hashed() string {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.MAC.Sum()
}

// SavedBody is the part of the body saved for the file exporters, and whether
// the body was longer than that.
func (t *Tap) SavedBody() ([]byte, bool) {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.Saver.data, t.size > int64(len(t.Saver.data))
}

// Copied is the copy of the body kept for the checks so far. The check
// reads it after the lock is let go, so the copy stays as it is until
// drop.
func (t *Tap) Copied() spec.Body {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.Copy.hand()
}

// Held is the memory the copy for the checks takes, or none before the
// first byte.
func (t *Tap) Held() int64 {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.Copy.held()
}

// Saved is the memory of the body kept for the record.
func (t *Tap) Saved() int64 {
	t.mu.Lock()
	defer t.mu.Unlock()
	return int64(cap(t.Saver.data))
}

// Drop gives the copy's buffer back, once the check of the copy has ended.
func (t *Tap) Drop() {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.Copy.drop()
}

// BodySaver keeps the first limit bytes of a body for the file exporters,
// under content: full; a limit of 0 keeps nothing. Unlike the copy for the
// checks, it stays until the record is made.
type BodySaver struct {
	Limit int64
	// Expect is the body's Content-Length, or -1 when it was not sent.
	Expect int64
	data   []byte
}

func (s *BodySaver) add(b []byte) {
	room := min(int64(len(b)), s.Limit-int64(len(s.data)))
	if room <= 0 {
		return
	}
	if s.data == nil && s.Expect > 0 {
		// The whole body's room at once, when its length is known.
		s.data = make([]byte, 0, min(s.Expect, s.Limit))
	}
	s.data = append(s.data, b[:room]...)
}

// BodyCopy is how a body is kept for the checks as it passes: bodyKeeper
// keeps it whole, partReader keeps a multipart request body's text parts.
type BodyCopy interface {
	add(b []byte)
	// hand gives the copy to the check; it never changes after.
	hand() spec.Body
	// held is the memory the copy takes.
	held() int64
	// drop lets the copy go, once the check of it has ended.
	drop()
}

// FormFiles are the file parts of a multipart request body read part by
// part, as far as it passed; nil for any other body.
func (t *Tap) FormFiles() []spec.FormPart {
	t.mu.Lock()
	defer t.mu.Unlock()
	if r, ok := t.Copy.(*partReader); ok {
		return slices.Clone(r.files)
	}
	return nil
}

// BodyKeeper keeps a copy of up to limit bytes of a body for the checks,
// in a buffer borrowed from pool; a limit of 0 keeps nothing.
type BodyKeeper struct {
	Limit int
	Pool  *BodyPool
	// Expect is the body's Content-Length, or -1 when it was not sent.
	Expect int64
	kept   []byte
	// buf is the borrowed buffer kept sits in, nil until the first byte.
	buf *bodyBuffer
	// over says the body was longer than limit.
	over bool
	// handed is set once the copy has gone to the check: from then on the
	// copy never changes, and its buffer is never swapped.
	handed bool
}

func (k *BodyKeeper) add(b []byte) {
	if k.Limit <= 0 || k.handed {
		return
	}
	room := min(len(b), k.Limit-len(k.kept))
	k.keep(b[:room])
	k.over = k.over || room < len(b)
}

// keep adds b to the copy. The first bytes borrow a buffer the size of the
// whole body, when its Content-Length says so; a copy that outgrows its
// buffer moves to a larger one and gives the old one back.
func (k *BodyKeeper) keep(b []byte) {
	if len(b) == 0 {
		return
	}
	need := len(k.kept) + len(b)
	if k.buf == nil || need > cap(k.buf.data) {
		want := int64(need)
		if k.buf == nil && k.Expect > want {
			want = k.Expect
		}
		buf := k.Pool.get(int(min(want, int64(k.Limit))))
		buf.data = append(buf.data, k.kept...)
		if k.buf != nil {
			k.Pool.put(k.buf)
		}
		k.buf = buf
	}
	k.buf.data = append(k.buf.data, b...)
	k.kept = k.buf.data
}

// cut keeps only the first n bytes of the copy; what is kept next goes on
// from there.
func (k *BodyKeeper) cut(n int) {
	k.kept = k.kept[:n]
	if k.buf != nil {
		k.buf.data = k.kept
	}
}

func (k *BodyKeeper) hand() spec.Body {
	k.handed = true
	return spec.Body{Data: k.kept, TooLarge: k.over}
}

func (k *BodyKeeper) held() int64 {
	if k.buf == nil {
		return 0
	}
	return int64(cap(k.buf.data))
}

func (k *BodyKeeper) drop() {
	if k.buf != nil {
		k.Pool.put(k.buf)
	}
	k.kept, k.buf, k.Limit = nil, nil, 0
}

// BodyPool lends the buffers bodies are kept in, in eight sizes from 16 KB
// to 2 MiB, each twice the one before, so a buffer given back fits the
// next body of about its size (Peter, 2026-11-02, found by the load test).
type BodyPool struct{ sizes [8]sync.Pool }

// bodyBuffer is a borrowed buffer and the pool of its size.
type bodyBuffer struct {
	data []byte
	size int
}

// get lends an empty buffer of at least n bytes, up to the largest size.
func (p *BodyPool) get(n int) *bodyBuffer {
	i := 0
	for 16<<10<<i < n && i < len(p.sizes)-1 {
		i++
	}
	if b, ok := p.sizes[i].Get().(*bodyBuffer); ok {
		b.data = b.data[:0]
		return b
	}
	return &bodyBuffer{data: make([]byte, 0, 16<<10<<i), size: i}
}

// put gives a buffer back to the pool of its size.
func (p *BodyPool) put(b *bodyBuffer) { p.sizes[b.size].Put(b) }
