// Package record turns what a call left behind into its record and trace:
// the attributes the ledger hashes and the exporters send, and the spans
// under the call. It holds no live call: each function takes plain facts,
// gathered once the call, stream, session or message has ended, and gives
// back an evidence.Call (Peter, 2026-12-07, Q9). Package ingress gathers
// the facts and decides when a record is made; this package decides what a
// record says.
package record

import (
	"crypto/sha256"
	"crypto/tls"
	"net/http"
	"net/url"
	"time"

	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/trace"

	"hotline-proxy/internal/config"
	"hotline-proxy/internal/evidence"
	"hotline-spec/spec"
)

// Hashes are the ledger's hashes a record needs: of its content, and of a
// body, salted with the trace and span it belongs to.
type Hashes interface {
	Content(attrs []attribute.KeyValue) [sha256.Size]byte
	Body(side string, traceID [16]byte, spanID [8]byte) Hash
}

// Hash is a body's hash as it is written: the bytes go in, and Sum is its
// text, as the record names it.
type Hash interface {
	Write(p []byte) (int, error)
	Sum() string
}

// Who is what every record of a call names: the config and integration it
// ran under, the app's id for it, the ingress it came in by, the app and
// vendor it joined, the program that made it, and its trace context, whose
// span id is the call span's.
type Who struct {
	Config      *config.Config
	Integration *config.Integration
	ID          string
	// State is what is wrong with the ID, such as evidence.StateNotKnown; empty
	// for a known integration.
	State   string
	Ingress string
	// Client is the IP address the app's connection came from, never a
	// header the app could set (Peter, 2026-10-31).
	Client string
	Host   string
	// Process are the attributes of the program that made the call, when
	// the ingress knows it.
	Process []attribute.KeyValue
	Trace   trace.SpanContext
	// SpanIDs makes the id of each step span the record's trace holds.
	// Ingress gives it, so record holds no randomness of its own and a
	// test can give fixed ids (Peter, 2026-12-07, package review Q20).
	SpanIDs SpanIDs
}

// SpanIDs makes a new span id each time it is called.
type SpanIDs func() trace.SpanID

// Facts are what a forwarded call left behind once it ended, or once its
// response's headers or 101 reached the app for a stream or a session.
type Facts struct {
	Who
	// API is the call's api in the config; nil for a call with no spec,
	// which gets a minimal record. Route is its route in the spec.
	API   *config.API
	Route spec.Route
	// Parent is the app's span, the call span's parent, and VendorSpan
	// the id of the vendor call's span.
	Parent     trace.SpanID
	VendorSpan trace.SpanID
	// Start is when the call reached the proxy, and End when it ended.
	Start time.Time
	End   time.Time
	// Target is the vendor address the app named; Scheme and Port are the
	// ones the proxy used.
	Target *url.URL
	Scheme string
	Port   string
	Method string
	Header http.Header
	// Response is the vendor's response; nil when none came.
	Response *Response
	Status   int
	// ErrorType is the RFC 9209 error name the call failed with, and
	// FailedStep the step it failed in; both empty when it did not.
	ErrorType  string
	FailedStep string
	// Peer is the IP the proxy connected to, after DNS and any try at a
	// second address; empty when it connected to none.
	Peer string
	// Vendor is the certificate the vendor showed, once the connection was
	// set up.
	Vendor *evidence.CertificateChain
	// VendorCurve is the key exchange of TLS with the vendor, and AppCurve
	// that of the app's TLS with the proxy; 0 without TLS.
	VendorCurve tls.CurveID
	AppCurve    tls.CurveID
	// AppFailed says the app did not get the whole response.
	AppFailed bool
	Timing    Timing
	// RequestBody is the request's body as it passed, and ResponseBody the
	// response's; nil when no response came.
	RequestBody  Body
	ResponseBody *Body
	// RequestCheck and ResponseCheck are each side's check against the
	// spec, once it ended.
	RequestCheck  Check
	ResponseCheck Check
	// Probe are the attributes of the latest probe of the call's
	// endpoint, which the call's package asked the probes for.
	Probe []attribute.KeyValue
}

// Response is what the record keeps of the vendor's response.
type Response struct {
	Header http.Header
	Proto  string
	// TLSVersion is the TLS version of the vendor connection; 0 for a
	// plain one.
	TLSVersion uint16
}

// Timing is when each step of the call started and ended.
type Timing struct {
	// AppTimed says the call is the first on an app's TLS connection, and
	// AppStart and AppEnd when setting up TLS with the app started and
	// ended.
	AppTimed bool
	AppStart time.Time
	AppEnd   time.Time
	// VendorIn is when the vendor call started, and VendorOut when the
	// vendor's response ended, or the call failed.
	VendorIn  time.Time
	VendorOut time.Time
	// Phases are when the DNS lookup, the TCP connect and the vendor TLS
	// setup started and ended, in that order; zero for one that did not
	// happen, and an end of zero for one that did not end.
	Phases [3][2]time.Time
	// Looked is the name the DNS lookup asked for.
	Looked string
	// GotAt is when the call had its connection, Wrote when the call was
	// fully sent on it, and FirstByte when the response's first byte came.
	GotAt     time.Time
	Wrote     time.Time
	FirstByte time.Time
	// Connected says the call got a connection, and Reused that it was
	// one kept from an earlier call.
	Connected bool
	Reused    bool
}

// Body is a body that passed, counted and hashed as it did.
type Body struct {
	Size int64
	// Broken says the body ended with an error, as a response the vendor
	// broke off does.
	Broken bool
	Hash   string
	// Saved is the copy of the body content: full keeps, and Cut says it
	// holds less than the body that passed.
	Saved []byte
	Cut   bool
	// Files are the file parts of a multipart/form-data body.
	Files []spec.FormPart
}

// Check is one check against the spec, once it ended.
type Check struct {
	Found spec.Checked
	// Ran says the check was handed to a worker line at all.
	Ran bool
	// Start is when it was handed to the line, Waited when a worker took
	// it or it was dropped, and End when it ended.
	Start  time.Time
	Waited time.Time
	End    time.Time
	// Dropped says the check gave way in a full line and never ran.
	Dropped bool
}
