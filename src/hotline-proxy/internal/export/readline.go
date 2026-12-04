package export

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"strconv"
	"time"
)

// The names a file line is written with. hotline-proxy verify reads lines
// back with ReadLine, so the writer and the reader share them.
const (
	// CallEvent is the event of a call's line.
	CallEvent = "hotline.request"
	// SessionEvent is the event of a WebSocket session's line, which is
	// written like a call's (Peter, 2026-11-18).
	SessionEvent = "hotline.websocket.session"
	// MessageEvent is the event of one message of a WebSocket session
	// (Peter, 2026-11-19, WebSocket slice 2, Q1).
	MessageEvent = "hotline.websocket.message"
	// StreamEvent is the event of a streamed response's line, written when the
	// stream ends, and StreamItemEvent that of one stream item of it, such as one
	// Server-Sent Event (Peter, 2026-11-21, M2, Q1 and Q3).
	StreamEvent     = "hotline.stream"
	StreamItemEvent = "hotline.stream.item"
	// ProbeEvent is the event of a probe's line: a check of a vendor
	// endpoint after calls to it failed to connect (Peter, 2026-11-22).
	ProbeEvent = "hotline.probe"
	// VendorCertificateEvent is the event of a vendor certificate's line:
	// the certificate a vendor showed, which call records point to by its
	// hash (Peter, 2026-12-03, Q1).
	VendorCertificateEvent = "hotline.vendor_certificate"
	// BatchEvent is the event of a ledger batch's line.
	BatchEvent = "hotline.ledger.batch"
	// BatchCertificateEvent is the event of the line that keeps the
	// certificate of the ledger's hourly key, with the authorities above
	// it: one for each hourly key, which batch records point to by its
	// fingerprint (Peter, 2026-12-04, Q1 and Q2).
	BatchCertificateEvent = "hotline.batch_certificate"
	// TraceSpans is the attribute of a call's line that holds its spans.
	TraceSpans = "hotline.trace.spans"
)

var (
	// ErrNotALine says a line is not one the file exporter writes.
	ErrNotALine = errors.New("not a line the file exporter writes")
	// ErrNoTime says a line has no time that can be read.
	ErrNoTime = errors.New("the line has no time")
	// ErrFieldRepeated says a line holds one name twice in one object, at
	// any depth. A reader could show either value, so the line is refused
	// rather than read one way (Peter, 2026-12-02).
	ErrFieldRepeated = errors.New("the line holds a field twice")
	// ErrFieldUnknown says a line holds a top-level field the file exporter
	// never writes, the same name in another letter case included.
	ErrFieldUnknown = errors.New("the line holds a field the file exporter never writes")
	// ErrTrailingText says a line holds more after its JSON object.
	ErrTrailingText = errors.New("the line holds more after its JSON object")
)

// lineField says whether name is a top-level field the file exporter
// writes, in its exact letter case.
func lineField(name string) bool {
	switch name {
	case "time", "observed_time", "severity", "event", "trace_id", "span_id", "body", "resource", "attributes":
		return true
	}
	return false
}

// Line is one line of a file exporter's file, read back: a call, or a
// ledger batch record. Its attribute values are as JSON gives them,
// numbers kept as written. A field the line does not hold is empty.
type Line struct {
	Time       time.Time
	Observed   time.Time
	Severity   string
	Event      string
	TraceID    string
	SpanID     string
	Body       string
	Resource   map[string]any
	Attributes map[string]any
	// Spans are a call's spans, from its hotline.trace.spans; none for a
	// batch.
	Spans []LineSpan
}

// LineSpan is one step of a call, as its line holds it.
type LineSpan struct {
	ID, Parent, Name, Kind, Status string
	Start, End                     time.Time
	Flags                          uint32
	Links                          []LineLink
	Attributes                     map[string]any
}

// LineLink is a span of another trace that a span follows from.
type LineLink struct {
	TraceID, SpanID string
	Flags           uint32
}

// rawLine is a line as appendLine and appendBatchLine write it.
type rawLine struct {
	Time       string         `json:"time"`
	Observed   string         `json:"observed_time"`
	Severity   string         `json:"severity"`
	Event      string         `json:"event"`
	TraceID    string         `json:"trace_id"`
	SpanID     string         `json:"span_id"`
	Body       string         `json:"body"`
	Resource   map[string]any `json:"resource"`
	Attributes map[string]any `json:"attributes"`
}

// ReadLine reads one line back as the file exporter wrote it.
//
// It reads strictly: a line whose structure the file exporter could not
// have written is refused, so that no reader can show from it something
// other than what was hashed (Peter, 2026-12-02). Attribute order stays
// free, as the hashes sort attributes by name.
func ReadLine(data []byte) (Line, error) {
	if err := checkShape(data); err != nil {
		return Line{}, err
	}
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.UseNumber()
	var raw rawLine
	if err := decoder.Decode(&raw); err != nil || raw.Attributes == nil {
		return Line{}, ErrNotALine
	}
	when, err := time.Parse(time.RFC3339Nano, raw.Time)
	if err != nil {
		return Line{}, ErrNoTime
	}
	line := Line{
		Time: when, Severity: raw.Severity, Event: raw.Event, TraceID: raw.TraceID, SpanID: raw.SpanID,
		Body: raw.Body, Resource: raw.Resource, Attributes: raw.Attributes,
	}
	// A field that cannot be read is read as nothing, which the record's
	// hash does not match.
	line.Observed, _ = time.Parse(time.RFC3339Nano, raw.Observed)
	spans, _ := raw.Attributes[TraceSpans].([]any)
	for _, item := range spans {
		s, _ := item.(map[string]any)
		line.Spans = append(line.Spans, readSpan(s))
	}
	return line, nil
}

// readSpan reads one span of a line's hotline.trace.spans. A field that
// cannot be read is read as nothing, which the trace's hash does not match.
func readSpan(s map[string]any) LineSpan {
	text := func(m map[string]any, name string) string {
		t, _ := m[name].(string)
		return t
	}
	at := func(name string) time.Time {
		t, _ := time.Parse(time.RFC3339Nano, text(s, name))
		return t
	}
	flags := func(m map[string]any) uint32 {
		n, _ := m["flags"].(json.Number)
		f, _ := strconv.ParseUint(n.String(), 10, 32)
		return uint32(f)
	}
	attrs, _ := s["attributes"].(map[string]any)
	span := LineSpan{
		ID: text(s, "span_id"), Parent: text(s, "parent_span_id"), Name: text(s, "name"), Kind: text(s, "kind"),
		Start: at("start_time"), End: at("end_time"), Status: text(s, "status"), Flags: flags(s), Attributes: attrs,
	}
	links, _ := s["links"].([]any)
	for _, item := range links {
		link, _ := item.(map[string]any)
		span.Links = append(span.Links, LineLink{TraceID: text(link, "trace_id"), SpanID: text(link, "span_id"), Flags: flags(link)})
	}
	return span
}

// checkShape checks that data is one JSON object and nothing after it, with
// no name twice in any object and only the exporter's own top-level fields.
func checkShape(data []byte) error {
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.UseNumber()
	if first, err := decoder.Token(); err != nil || first != json.Delim('{') {
		return ErrNotALine
	}
	if err := checkObject(decoder, lineField); err != nil {
		return err
	}
	if _, err := decoder.Token(); !errors.Is(err, io.EOF) {
		return ErrTrailingText
	}
	return nil
}

// checkObject reads the rest of an object whose opening brace was read. Each
// name must appear once, and be one known says yes to when known is given.
func checkObject(decoder *json.Decoder, known func(string) bool) error {
	names := map[string]bool{}
	for decoder.More() {
		token, err := decoder.Token()
		if err != nil {
			return ErrNotALine
		}
		name, _ := token.(string)
		switch {
		case names[name]:
			return ErrFieldRepeated
		case known != nil && !known(name):
			return ErrFieldUnknown
		}
		names[name] = true
		if err := checkValue(decoder); err != nil {
			return err
		}
	}
	return closing(decoder)
}

// checkValue reads one value, and every object inside it.
func checkValue(decoder *json.Decoder) error {
	token, err := decoder.Token()
	if err != nil {
		return ErrNotALine
	}
	switch token {
	case json.Delim('{'):
		return checkObject(decoder, nil)
	case json.Delim('['):
		for decoder.More() {
			if err := checkValue(decoder); err != nil {
				return err
			}
		}
		return closing(decoder)
	}
	return nil
}

// closing reads the brace or bracket that ends an object or a list.
func closing(decoder *json.Decoder) error {
	if _, err := decoder.Token(); err != nil {
		return ErrNotALine
	}
	return nil
}
