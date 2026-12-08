package export

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"strconv"
	"time"
)

// TraceSpans is the attribute of a call's line that holds its spans.
const TraceSpans = "hotline.trace.spans"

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
	// ErrSpansUnreadable says a line's hotline.trace.spans is not a list of
	// spans as the file exporter writes them: a value of another kind, a
	// span or link that is not an object, or a field of theirs that is
	// missing, unknown or of another kind. Read leniently, such a value
	// read as nothing, the same as no spans or no parent, so the trace's
	// hash could still match (found by fuzzing, 2026-12-08).
	ErrSpansUnreadable = errors.New("the line's hotline.trace.spans is not a list of spans the file exporter writes")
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
	if value, held := raw.Attributes[TraceSpans]; held {
		spans, ok := value.([]any)
		if !ok {
			return Line{}, ErrSpansUnreadable
		}
		for _, item := range spans {
			s, ok := item.(map[string]any)
			if !ok || !spanShaped(s) {
				return Line{}, ErrSpansUnreadable
			}
			line.Spans = append(line.Spans, readSpan(s))
		}
	}
	return line, nil
}

// spanField is the kind of value the file exporter writes in a span's
// field name, or nil for a field it never writes. A span with no parent has
// a null parent_span_id, never empty text, which would read the same. links
// is written only for a span with links, and spanShaped checks it.
func spanField(name string) func(any) bool {
	switch name {
	case "span_id", "name", "kind", "start_time", "end_time", "status":
		return isText
	case "parent_span_id":
		return isParent
	case "flags":
		return isFlags
	case "attributes":
		return isObject
	}
	return nil
}

// spanFieldCount is how many fields spanField knows.
const spanFieldCount = 9

// linkField is the kind of value the file exporter writes in a link's
// field name, or nil for a field it never writes.
func linkField(name string) func(any) bool {
	switch name {
	case "trace_id", "span_id":
		return isText
	case "flags":
		return isFlags
	}
	return nil
}

// linkFieldCount is how many fields linkField knows.
const linkFieldCount = 3

// spanShaped says whether s holds exactly the fields the file exporter
// writes for a span, each of its own kind.
func spanShaped(s map[string]any) bool {
	want := spanFieldCount
	if links, held := s["links"]; held {
		list, ok := links.([]any)
		if !ok || len(list) == 0 {
			return false
		}
		for _, item := range list {
			link, ok := item.(map[string]any)
			if !ok || !shaped(link, linkField, linkFieldCount, "") {
				return false
			}
		}
		want++
	}
	return shaped(s, spanField, want, "links")
}

// shaped says whether object holds want fields, each one that kind knows
// and of its kind, the field skip aside, which its caller checks.
func shaped(object map[string]any, kind func(string) func(any) bool, want int, skip string) bool {
	if len(object) != want {
		return false
	}
	for name, value := range object {
		if name == skip {
			continue
		}
		if is := kind(name); is == nil || !is(value) {
			return false
		}
	}
	return true
}

func isText(v any) bool { _, ok := v.(string); return ok }

// isParent says whether v is a parent as the exporter writes it: null for
// none, or an id's text.
func isParent(v any) bool { t, ok := v.(string); return v == nil || ok && t != "" }

func isObject(v any) bool { _, ok := v.(map[string]any); return ok }

// isFlags says whether v is a whole number that fits in a span's 32 bits
// of flags, as the exporter writes them.
func isFlags(v any) bool {
	n, ok := v.(json.Number)
	if !ok {
		return false
	}
	_, err := strconv.ParseUint(n.String(), 10, 32)
	return err == nil
}

// readSpan reads one span of a line's hotline.trace.spans, whose fields
// spanShaped found of the right kinds. A time that cannot be read is read
// as nothing, which the trace's hash does not match.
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
