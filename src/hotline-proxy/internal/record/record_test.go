package record_test

import (
	"net/http"
	"net/url"
	"time"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/trace"

	"hotline-proxy/internal/config"
	"hotline-proxy/internal/evidence"
	"hotline-proxy/internal/ledger"
	"hotline-proxy/internal/record"
)

// A record is built from plain facts alone: no live call, lock or clock.
var _ = Describe("A call's record from its facts", func() {
	It("gives a call with no spec a minimal record with its sizes and body hashes", func() {
		sut := forCall()

		got := sut.Record()

		Expect(sut.Attr(got, "hotline.integration.id")).To(BeNil())
		Expect(sut.Attr(got, "hotline.integration.state")).To(Equal("not_passed"))
		Expect(sut.Attr(got, "http.request.body.size")).To(Equal(int64(12)))
		Expect(sut.Attr(got, "http.response.body.size")).To(Equal(int64(30)))
		Expect(sut.Attr(got, "hotline.request.body.hash")).To(Equal("request-hash"))
		Expect(sut.Attr(got, "hotline.timing.total_us")).To(Equal(int64(250_000)))
		Expect(sut.Attr(got, "error.type")).To(BeNil())
	})

	It("fails a call whose response the vendor broke off, in the step that received it", func() {
		sut := forCall().withBrokenResponse()

		got := sut.Record()

		Expect(sut.Attr(got, "error.type")).To(Equal("http_response_incomplete"))
		Expect(sut.FailedSpans(got)).To(ConsistOf("hotline call", "vendor call", "receive response"))
	})

	It("keeps the probe's attributes the call was given", func() {
		sut := forCall().withProbe(attribute.String("hotline.probe.trace_id", "abc"))

		got := sut.Record()

		Expect(sut.Attr(got, "hotline.probe.trace_id")).To(Equal("abc"))
	})

	It("gives the same facts the same trace, as the span ids come with the facts", func() {
		first, second := forCall(), forCall()

		Expect(first.Record().Spans).To(Equal(second.Record().Spans))
	})
})

var _ = Describe("A WebSocket session's record from its facts", func() {
	It("says who closed the session, with the code and reason", func() {
		sut := forCall()

		got := sut.SessionClosedByApp(1000, "bye")

		Expect(got.Event).To(Equal(evidence.SessionEvent))
		Expect(sut.Attr(got, "hotline.websocket.close.from")).To(Equal("app"))
		Expect(sut.Attr(got, "hotline.websocket.close.code")).To(Equal(int64(1000)))
		Expect(sut.Attr(got, "hotline.websocket.close.reason")).To(Equal("bye"))
	})
})

// recordSUT is a finished call's facts, as package call hands them over.
type recordSUT struct {
	facts record.Facts
}

func forCall() *recordSUT {
	start := time.Date(2026, 12, 7, 10, 0, 0, 0, time.UTC)
	traced := trace.NewSpanContext(trace.SpanContextConfig{TraceID: trace.TraceID{1}, SpanID: trace.SpanID{2}})
	return &recordSUT{facts: record.Facts{
		Who: record.Who{
			Config: &config.Config{}, Integration: &config.Integration{Name: "shop"},
			State: "not_passed", Ingress: "connect", Client: "10.0.0.1", Host: "api.example.com", Trace: traced,
			SpanIDs: countedSpanIDs(),
		},
		Start: start, End: start.Add(250 * time.Millisecond),
		Target: &url.URL{Path: "/orders"}, Scheme: "https", Port: "443",
		Method: http.MethodPost, Header: http.Header{}, Status: http.StatusOK,
		Response: &record.Response{Header: http.Header{}, Proto: "HTTP/1.1"},
		Timing: record.Timing{
			VendorIn: start.Add(time.Millisecond), VendorOut: start.Add(200 * time.Millisecond),
			Wrote: start.Add(2 * time.Millisecond), FirstByte: start.Add(100 * time.Millisecond),
		},
		RequestBody:  record.Body{Size: 12, Hash: "request-hash"},
		ResponseBody: &record.Body{Size: 30, Hash: "response-hash"},
	}}
}

func (s *recordSUT) withBrokenResponse() *recordSUT {
	s.facts.ResponseBody.Broken = true
	return s
}

func (s *recordSUT) withProbe(attrs ...attribute.KeyValue) *recordSUT {
	s.facts.Probe = attrs
	return s
}

func (s *recordSUT) Record() evidence.Call {
	return record.Call(&s.facts, testHashes{&ledger.Hasher{}})
}

func (s *recordSUT) SessionClosedByApp(code int, reason string) evidence.Call {
	return record.Session(&s.facts.Who, &record.Socket{
		Opened: s.facts.Start, End: s.facts.End,
		Read: &record.Read{Close: &record.Close{FromApp: true, Code: code, Reason: reason}},
	})
}

// Attr is the value of the record's attribute with this name; nil when it
// has none.
func (s *recordSUT) Attr(f evidence.Call, name string) any {
	for _, a := range f.Attrs {
		if string(a.Key) == name {
			return a.Value.AsInterface()
		}
	}
	return nil
}

// FailedSpans are the names of the trace's spans marked failed.
func (s *recordSUT) FailedSpans(f evidence.Call) []string {
	var names []string
	for _, span := range f.Spans {
		if span.Status == evidence.StatusError {
			names = append(names, span.Name)
		}
	}
	return names
}

// countedSpanIDs gives span ids 1, 2, 3 and on, so a trace is the same
// each time it is built from the same facts.
func countedSpanIDs() record.SpanIDs {
	var n byte
	return func() trace.SpanID {
		n++
		return trace.SpanID{7: n}
	}
}

// testHashes is the ledger's hasher, its body hash given as record.Hash.
type testHashes struct{ *ledger.Hasher }

func (h testHashes) Body(side string, traceID [16]byte, spanID [8]byte) record.Hash {
	return h.Hasher.Body(side, traceID, spanID)
}
