package traffic

import (
	"bytes"
	"compress/flate"
	"encoding/binary"
	"errors"
	"io"
	"math"
	"strconv"
	"strings"
	"time"
)

// A WebSocket's frames, read as they pass (RFC 6455). Each way of a
// session whose route lists its messages is a session side. The bytes pass on at
// once; a copy of them waits for the side's reader, which reads the frames,
// unpacks them when they are compressed, and hands each whole message on
// to be named, checked and recorded (Peter, 2026-11-19, WebSocket slice 2).

var (
	// errBrokenFrames says the bytes are not WebSocket frames the proxy can
	// read.
	errBrokenFrames = errors.New("websocket: the frames can't be read")
)

// The opcodes of RFC 6455, section 5.2.
const (
	opContinue = 0x0
	opText     = 0x1
	opBinary   = 0x2
	OpClose    = 0x8
	OpPing     = 0x9
	OpPong     = 0xa
)

// ReadMessages reads each message from in, unpacking it when it is
// compressed and unpack is set, and hands it to each, until in ends or
// can't be read. control gets each control frame. buf is the buffer the
// copying uses.
func ReadMessages(in io.Reader, unpack *Inflater, buf []byte, control func(op byte, payload []byte), each func(Message)) error {
	fr := &frameReader{in: in, control: control}
	for {
		f, err := fr.message()
		if err != nil {
			return err
		}
		if f.rsv1 && unpack == nil {
			return errBrokenFrames
		}
		body := &messageBody{fr: fr, fin: f.fin}
		kept := &keptMessage{limit: KeptBody}
		if f.rsv1 {
			err = unpack.unpack(body, kept, buf)
		} else {
			_, err = io.CopyBuffer(kept, body, buf)
		}
		if err != nil {
			return err
		}
		each(Message{Data: kept.data, Size: body.size, Unpacked: kept.size, Packed: f.rsv1})
	}
}

// Message is one whole Message, as read: the part kept for the check, its
// size as sent, and its size once unpacked.
type Message struct {
	Data     []byte
	Size     int64
	Unpacked int64
	Packed   bool
}

// keptMessage keeps the first limit bytes of a message, and counts them
// all.
type keptMessage struct {
	data  []byte
	size  int64
	limit int
}

func (k *keptMessage) Write(p []byte) (int, error) {
	k.size += int64(len(p))
	if room := k.limit - len(k.data); room > 0 {
		k.data = append(k.data, p[:min(room, len(p))]...)
	}
	return len(p), nil
}

// frame is one frame's header.
type frame struct {
	fin    bool
	rsv1   bool
	op     byte
	length int64
	masked bool
	mask   [4]byte
}

// frameReader reads frames from a session side's copy, and hands each control
// frame to control.
type frameReader struct {
	in      io.Reader
	control func(op byte, payload []byte)
	head    [14]byte
	// left is what is still to read of the frame's payload, and at how far
	// into it the reader is, for the mask.
	f    frame
	left int64
	at   int64
}

// header reads the next frame's header.
func (fr *frameReader) header() (frame, error) {
	var f frame
	if _, err := io.ReadFull(fr.in, fr.head[:2]); err != nil {
		return f, err
	}
	size := headerSize(fr.head[1])
	if _, err := io.ReadFull(fr.in, fr.head[2:size]); err != nil {
		return f, err
	}
	f.fin, f.rsv1, f.op = fr.head[0]&0x80 != 0, fr.head[0]&0x40 != 0, fr.head[0]&0x0f
	length := payloadLength(fr.head[:size])
	if length > math.MaxInt64 {
		// RFC 6455 keeps the top bit 0.
		return f, errBrokenFrames
	}
	f.length = int64(length)
	if f.masked = fr.head[1]&0x80 != 0; f.masked {
		copy(f.mask[:], fr.head[size-4:size])
	}
	return f, nil
}

// start begins reading a frame's payload.
func (fr *frameReader) start(f frame) {
	fr.f, fr.left, fr.at = f, f.length, 0
}

// Read reads the frame's payload, unmasked. Its callers read only while
// some is left.
func (fr *frameReader) Read(p []byte) (int, error) {
	n, err := fr.in.Read(p[:min(int64(len(p)), fr.left)])
	if fr.f.masked {
		for i := range n {
			p[i] ^= fr.f.mask[(fr.at+int64(i))%4]
		}
	}
	fr.left -= int64(n)
	fr.at += int64(n)
	return n, err
}

// message reads up to the first frame of the next message, handling the
// control frames before it.
func (fr *frameReader) message() (frame, error) {
	for {
		f, err := fr.header()
		if err != nil {
			return f, err
		}
		switch {
		case f.op >= OpClose:
			if err := fr.controlFrame(f); err != nil {
				return f, err
			}
		case f.op == opText || f.op == opBinary:
			fr.start(f)
			return f, nil
		default:
			return f, errBrokenFrames
		}
	}
}

// controlFrame reads a control frame's payload, at most 125 bytes, and
// hands it on.
func (fr *frameReader) controlFrame(f frame) error {
	if f.length > 125 || !f.fin {
		return errBrokenFrames
	}
	fr.start(f)
	var payload [125]byte
	if _, err := io.ReadFull(fr, payload[:f.length]); err != nil {
		return err
	}
	fr.control(f.op, payload[:f.length])
	return nil
}

// messageBody reads one message's payload across its frames, handling the
// control frames between them.
type messageBody struct {
	fr   *frameReader
	fin  bool
	size int64
}

func (b *messageBody) Read(p []byte) (int, error) {
	for b.fr.left == 0 {
		if b.fin {
			return 0, io.EOF
		}
		if err := b.next(); err != nil {
			return 0, unexpected(err)
		}
	}
	n, err := b.fr.Read(p)
	b.size += int64(n)
	return n, unexpected(err)
}

// next reads the message's next frame, handling a control frame before
// it.
func (b *messageBody) next() error {
	f, err := b.fr.header()
	switch {
	case err != nil:
		return err
	case f.op >= OpClose:
		return b.fr.controlFrame(f)
	case f.op != opContinue:
		return errBrokenFrames
	}
	b.fr.start(f)
	b.fin = f.fin
	return nil
}

// unexpected is an error inside a message: the session side ending there is not
// the message's end.
func unexpected(err error) error {
	if errors.Is(err, io.EOF) {
		return io.ErrUnexpectedEOF
	}
	return err
}

// FrameScanner finds where each message ends as the bytes pass, from the frame
// headers alone. It neither unmasks nor keeps anything.
type FrameScanner struct {
	head    [14]byte
	have    int
	need    int
	left    uint64
	payload bool
	// inMessage says a data message has begun and not ended; started is
	// when its first byte passed.
	inMessage bool
	started   time.Time
}

// Feed reads p, which passed at at, and calls ended for each message
// whose last byte is in it.
func (s *FrameScanner) Feed(p []byte, at time.Time, ended func(start time.Time)) {
	for len(p) > 0 {
		if s.payload {
			n := min(s.left, uint64(len(p)))
			p, s.left = p[n:], s.left-n
			if s.left == 0 {
				s.frameEnd(ended)
			}
			continue
		}
		if s.have == 0 {
			s.need = 2
			if op := p[0] & 0x0f; op < OpClose && !s.inMessage {
				s.inMessage, s.started = true, at
			}
		}
		n := copy(s.head[s.have:s.need], p)
		p, s.have = p[n:], s.have+n
		if s.have < s.need {
			continue
		}
		if s.need == 2 {
			s.need = headerSize(s.head[1])
			if s.have < s.need {
				continue
			}
		}
		s.left = payloadLength(s.head[:s.need])
		s.payload = true
		if s.left == 0 {
			s.frameEnd(ended)
		}
	}
}

// headerSize is how long a frame's header is, from its second byte: the
// length's own bytes and the mask's.
func headerSize(second byte) int {
	size := 2
	switch second & 0x7f {
	case 126:
		size += 2
	case 127:
		size += 8
	}
	if second&0x80 != 0 {
		size += 4
	}
	return size
}

// payloadLength is a frame's payload length, from its whole header.
func payloadLength(head []byte) uint64 {
	switch length := head[1] & 0x7f; length {
	case 126:
		return uint64(binary.BigEndian.Uint16(head[2:4]))
	case 127:
		return binary.BigEndian.Uint64(head[2:10])
	default:
		return uint64(length)
	}
}

// frameEnd is the end of a frame: the message ends with a final data or
// continuation frame.
func (s *FrameScanner) frameEnd(ended func(start time.Time)) {
	s.payload, s.have = false, 0
	if s.head[0]&0x0f < OpClose && s.head[0]&0x80 != 0 {
		s.inMessage = false
		ended(s.started)
	}
}

// Inflater unpacks one way's compressed messages (RFC 7692). When the way
// packs against earlier messages, it keeps the last window bytes unpacked
// for as long as the session is open, 32 KB unless the 101 agreed a
// smaller window (Peter, 2026-11-19, Q6).
type Inflater struct {
	takeover bool
	window   int
	dict     []byte
	reader   io.ReadCloser
}

// deflateTail ends a message's packed bytes as RFC 7692 says the sender
// left them out, then adds an empty last block, so the unpacking stops at
// the message's end.
func deflateTail() []byte {
	return []byte{0x00, 0x00, 0xff, 0xff, 0x01, 0x00, 0x00, 0xff, 0xff}
}

// unpack unpacks one message into out. Every message is unpacked, whatever
// out keeps of it, so the next one can be (Q6).
func (d *Inflater) unpack(body io.Reader, out io.Writer, buf []byte) error {
	src := io.MultiReader(body, bytes.NewReader(deflateTail()))
	var dict []byte
	if d.takeover {
		dict = d.dict[max(0, len(d.dict)-d.window):]
	}
	if d.reader == nil {
		d.reader = flate.NewReaderDict(src, dict)
	} else {
		// Reset of the standard library's reader never fails.
		_ = d.reader.(flate.Resetter).Reset(src, dict)
	}
	if d.takeover {
		out = io.MultiWriter(out, d)
	}
	if _, err := io.CopyBuffer(out, d.reader, buf); err != nil {
		return errors.Join(errBrokenFrames, err)
	}
	// A message that ended its own packed stream may leave bytes after it.
	_, err := io.CopyBuffer(io.Discard, body, buf)
	return err
}

// Write keeps the last window bytes unpacked, in one list of twice the
// window made once per session: new bytes go after the kept ones, and
// only when the list is full are the last window bytes moved to its
// start. A new list for every message handed out most of a compressed
// session's memory (load test, 2026-11-20).
func (d *Inflater) Write(p []byte) (int, error) {
	n := len(p)
	if n >= d.window {
		p = p[n-d.window:]
	}
	if d.dict == nil {
		d.dict = make([]byte, 0, 2*d.window)
	}
	if len(d.dict)+len(p) > cap(d.dict) {
		keep := d.dict[max(0, len(d.dict)-(d.window-len(p))):]
		d.dict = d.dict[:copy(d.dict[:cap(d.dict)], keep)]
	}
	d.dict = append(d.dict, p...)
	return n, nil
}

// DeflateAgreed reads the permessage-deflate the 101 agreed to, if any, as
// the inflaters of each way: the app's, then the vendor's.
func DeflateAgreed(extensions []string) (app, vendor *Inflater) {
	for _, offer := range strings.Split(strings.Join(extensions, ","), ",") {
		params := strings.Split(offer, ";")
		if !strings.EqualFold(strings.TrimSpace(params[0]), "permessage-deflate") {
			continue
		}
		app = &Inflater{takeover: true, window: 1 << 15}
		vendor = &Inflater{takeover: true, window: 1 << 15}
		for _, param := range params[1:] {
			name, value, _ := strings.Cut(strings.TrimSpace(param), "=")
			bits, err := strconv.Atoi(strings.Trim(value, `"`))
			sized := err == nil && bits >= 8 && bits <= 15
			switch strings.ToLower(name) {
			case "client_no_context_takeover":
				app.takeover = false
			case "server_no_context_takeover":
				vendor.takeover = false
			case "client_max_window_bits":
				if sized {
					app.window = 1 << bits
				}
			case "server_max_window_bits":
				if sized {
					vendor.window = 1 << bits
				}
			}
		}
		return app, vendor
	}
	return nil, nil
}
