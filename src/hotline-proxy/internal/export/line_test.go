package export_test

import (
	"encoding/json"
	"strings"
	"time"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/log"
	"go.opentelemetry.io/otel/trace"

	"hotline-proxy/internal/evidence"
	"hotline-proxy/internal/export"
	"hotline-proxy/internal/ledger"
)

// A call's line is read back by hotline-proxy verify, which rebuilds the
// record's hash from it, so the reader and the rule for what the hash
// covers must match what the writer puts in the line.
var _ = Describe("Reading back a call's line", func() {
	sut := lineSUT{}

	It("gives back the time, event, trace, attributes and spans the writer wrote", func() {
		sut.forCallWrittenToAFile()
		line, err := export.ReadLine(sut.WrittenLine())
		Expect(err).NotTo(HaveOccurred())
		Expect(line.Time).To(BeTemporally("==", sut.CallTime()))
		Expect(line.Observed).To(BeTemporally("==", sut.CallTime().Add(time.Second)))
		// A record carries no trace flags; its spans do (Peter, 2026-11-29).
		Expect(string(sut.WrittenLine())).NotTo(ContainSubstring(`"flags":"`))
		Expect(line.Severity).To(Equal("INFO"))
		Expect(line.Body).To(Equal("a note"))
		Expect(line.Resource).To(HaveKeyWithValue("service.name", "hotline-proxy"))
		Expect(line.Event).To(Equal("hotline.request"))
		Expect(line.TraceID).To(Equal("01020300000000000000000000000000"))
		Expect(line.SpanID).To(Equal("0405060000000000"))
		Expect(line.Attributes).To(HaveKeyWithValue("hotline.integration.id", "checkout"))
		Expect(line.Spans).To(HaveLen(1))
		span := line.Spans[0]
		Expect([]string{span.ID, span.Parent, span.Name, span.Kind, span.Status}).To(Equal([]string{
			"0700000000000000", "0405060000000000", "vendor call", "client", "error",
		}))
		Expect(span.Start).To(BeTemporally("==", sut.CallTime()))
		Expect(span.End).To(BeTemporally("==", sut.CallTime().Add(time.Millisecond)))
		// The flags say, as OTLP's do, that the span's parent is in this
		// program, not another one.
		Expect(span.Flags).To(Equal(uint32(0x101)))
		Expect(span.Links).To(Equal([]export.LineLink{{TraceID: "09000000000000000000000000000000", SpanID: "0800000000000000", Flags: 0x101}}))
	})

	It("adds nothing the record's hash covers beyond the record's own attributes", func() {
		sut.forCallWrittenToAFile()
		line, err := export.ReadLine(sut.WrittenLine())
		Expect(err).NotTo(HaveOccurred())
		for name := range line.Attributes {
			if !sut.OwnAttribute(name) {
				Expect(ledger.RecordCovers(name)).To(BeFalse(), "the line adds %s, which the record's hash would cover", name)
			}
		}
	})

	It("refuses a line that is not JSON", func() {
		_, err := export.ReadLine([]byte("not json"))
		Expect(err).To(MatchError(export.ErrNotALine))
	})

	DescribeTable("refuses a line the file exporter could not have written, with the cause",
		func(change func(line string) string, cause error) {
			sut.forCallWrittenToAFile()
			_, err := export.ReadLine([]byte(change(string(sut.WrittenLine()))))
			Expect(err).To(MatchError(cause))
		},
		Entry("a line cut off", func(l string) string { return l[:len(l)/2] }, export.ErrNotALine),
		Entry("a line that is a list", func(string) string { return "[]" }, export.ErrNotALine),
		Entry("a line cut off after a field", func(string) string { return `{"time":"x"` }, export.ErrNotALine),
		Entry("an object closed by a bracket", func(string) string { return `{"time":"x"]` }, export.ErrNotALine),
		Entry("a field with no value", func(string) string { return `{"time":}` }, export.ErrNotALine),
		Entry("a line whose attributes are not an object", func(string) string {
			return `{"time":"2026-11-16T12:00:00Z","attributes":"x"}`
		}, export.ErrNotALine),
		Entry("a top-level field twice", func(l string) string { return `{"severity":"DEBUG",` + l[1:] }, export.ErrFieldRepeated),
		Entry("an attribute twice", func(l string) string {
			return strings.Replace(l, `"attributes":{`, `"attributes":{"hotline.integration.id":"x",`, 1)
		}, export.ErrFieldRepeated),
		Entry("a field of a span twice", func(l string) string {
			return strings.Replace(l, `"name":"vendor call"`, `"name":"vendor call","name":"other"`, 1)
		}, export.ErrFieldRepeated),
		Entry("a field in another letter case", func(l string) string { return `{"Attributes":{},` + l[1:] }, export.ErrFieldUnknown),
		Entry("a field the exporter never writes", func(l string) string { return `{"verdict":"ok",` + l[1:] }, export.ErrFieldUnknown),
		Entry("a second object on the line", func(l string) string { return l + ` {}` }, export.ErrTrailingText),
		Entry("text after the object", func(l string) string { return l + `x` }, export.ErrTrailingText),
		// Read leniently, each of these reads as nothing, the same as no
		// spans or no parent, so the trace's hash could still match (found
		// by FuzzVerifyChange, 2026-12-08).
		Entry("spans that are a number, not a list", withSpans(func([]any) any { return json.Number("0") }), export.ErrSpansUnreadable),
		Entry("a span that is not an object", withSpans(func([]any) any { return []any{"x"} }), export.ErrSpansUnreadable),
		Entry("a span's parent that is a number", withSpan(func(s map[string]any) { s["parent_span_id"] = json.Number("0") }), export.ErrSpansUnreadable),
		Entry("a span's parent that is empty text, which reads as no parent", withSpan(func(s map[string]any) { s["parent_span_id"] = "" }), export.ErrSpansUnreadable),
		Entry("a span's name that is a number", withSpan(func(s map[string]any) { s["name"] = json.Number("0") }), export.ErrSpansUnreadable),
		Entry("a span's flags that are text", withSpan(func(s map[string]any) { s["flags"] = "257" }), export.ErrSpansUnreadable),
		Entry("a span's attributes that are a list", withSpan(func(s map[string]any) { s["attributes"] = []any{} }), export.ErrSpansUnreadable),
		Entry("a span with no status", withSpan(func(s map[string]any) { delete(s, "status") }), export.ErrSpansUnreadable),
		Entry("a span with a field the exporter never writes", withSpan(func(s map[string]any) { s["verdict"] = "ok" }), export.ErrSpansUnreadable),
		// Same count of fields, but one renamed: the count alone would pass it.
		Entry("a span with a field renamed to one the exporter never writes", withSpan(func(s map[string]any) {
			s["verdict"] = s["name"]
			delete(s, "name")
		}), export.ErrSpansUnreadable),
		Entry("a link with a field renamed to one the exporter never writes", withSpan(func(s map[string]any) {
			link := s["links"].([]any)[0].(map[string]any)
			link["verdict"] = link["span_id"]
			delete(link, "span_id")
		}), export.ErrSpansUnreadable),
		Entry("a span's links that are an object", withSpan(func(s map[string]any) { s["links"] = map[string]any{} }), export.ErrSpansUnreadable),
		Entry("a span's links that are an empty list", withSpan(func(s map[string]any) { s["links"] = []any{} }), export.ErrSpansUnreadable),
		Entry("a link whose flags are text", withSpan(func(s map[string]any) {
			s["links"].([]any)[0].(map[string]any)["flags"] = "257"
		}), export.ErrSpansUnreadable),
		Entry("a link with no span id", withSpan(func(s map[string]any) {
			delete(s["links"].([]any)[0].(map[string]any), "span_id")
		}), export.ErrSpansUnreadable),
	)

	It("reads a span with no parent, which the exporter writes as null", func() {
		sut.forCallWrittenToAFile()
		line, err := export.ReadLine([]byte(withSpan(func(s map[string]any) { s["parent_span_id"] = nil })(string(sut.WrittenLine()))))
		Expect(err).NotTo(HaveOccurred())
		Expect(line.Spans[0].Parent).To(BeEmpty())
	})

	It("reads a line with spaces after its object", func() {
		sut.forCallWrittenToAFile()
		_, err := export.ReadLine(append(sut.WrittenLine(), ' ', '\r'))
		Expect(err).NotTo(HaveOccurred())
	})

	It("refuses a line with no time", func() {
		_, err := export.ReadLine([]byte(`{"event":"hotline.request","attributes":{}}`))
		Expect(err).To(MatchError(export.ErrNoTime))
	})
})

// lineSUT is one finished call, with a span and a link, written by a file
// exporter.
type lineSUT struct {
	at       time.Time
	call     evidence.Call
	exporter exportersSUT
}

// forCallWrittenToAFile is a call with a note, three attributes, a body
// kept in full and one vendor call's span, written by a file exporter.
func (s *lineSUT) forCallWrittenToAFile() {
	s.at = time.Date(2026, 11, 16, 12, 0, 0, 123456000, time.UTC)
	sc := trace.NewSpanContext(trace.SpanContextConfig{
		TraceID: trace.TraceID{1, 2, 3}, SpanID: trace.SpanID{4, 5, 6}, TraceFlags: trace.FlagsSampled,
	})
	link := trace.NewSpanContext(trace.SpanContextConfig{TraceID: trace.TraceID{9}, SpanID: trace.SpanID{8}, TraceFlags: trace.FlagsSampled})
	s.call = evidence.Call{
		Trace: sc, At: s.at, Observed: s.at.Add(time.Second), Severity: log.SeverityInfo, Body: "a note",
		Attrs: []attribute.KeyValue{
			attribute.String("hotline.integration.id", "checkout"),
			attribute.String("hotline.content.hash", "sha256:00"),
			attribute.String("hotline.record.hash", "sha256:11"),
		},
		Content: []attribute.KeyValue{attribute.String("hotline.content.request.body", "e30=")},
		Spans: []evidence.Span{{
			ID: trace.SpanID{7}, Parent: sc.SpanID(), Name: "vendor call", Kind: trace.SpanKindClient,
			Start: s.at, End: s.at.Add(time.Millisecond), Status: evidence.StatusError, Links: []trace.SpanContext{link},
		}},
	}
	s.exporter.forFileExporter()
	s.exporter.Call(s.call)
	s.exporter.Stop()
}

// WrittenLine is the one line the file exporter wrote, without its line
// break.
func (s *lineSUT) WrittenLine() []byte {
	text := s.exporter.FileText()
	Expect(text).WithOffset(1).To(HaveSuffix("\n"))
	return []byte(text[:len(text)-1])
}

// CallTime is when the call happened.
func (s *lineSUT) CallTime() time.Time { return s.at }

// OwnAttribute says the call itself carries the attribute name.
func (s *lineSUT) OwnAttribute(name string) bool {
	for _, kv := range s.call.Attrs {
		if string(kv.Key) == name {
			return true
		}
	}
	return false
}

// withSpans changes a written line's hotline.trace.spans to what change
// gives, keeping the rest of the line.
func withSpans(change func(spans []any) any) func(line string) string {
	return func(line string) string {
		decoder := json.NewDecoder(strings.NewReader(line))
		decoder.UseNumber()
		var parsed map[string]any
		Expect(decoder.Decode(&parsed)).To(Succeed())
		attrs, _ := parsed["attributes"].(map[string]any)
		spans, _ := attrs[export.TraceSpans].([]any)
		attrs[export.TraceSpans] = change(spans)
		data, err := json.Marshal(parsed)
		Expect(err).NotTo(HaveOccurred())
		return string(data)
	}
}

// withSpan changes the first span of a written line.
func withSpan(change func(span map[string]any)) func(line string) string {
	return withSpans(func(spans []any) any {
		first, _ := spans[0].(map[string]any)
		change(first)
		return spans
	})
}
