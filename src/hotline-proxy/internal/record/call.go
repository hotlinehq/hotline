package record

import (
	"bytes"
	"crypto/tls"
	"mime"
	"net"
	"net/url"
	"slices"
	"strconv"
	"strings"

	"go.opentelemetry.io/otel/attribute"
	semconv "go.opentelemetry.io/otel/semconv/v1.43.0"

	"hotline-proxy/internal/evidence"
	"hotline-proxy/internal/ledger"
	"hotline-spec/spec"
)

// recordRoom is the room made for a full record's attributes: the call's own,
// what the spec check found, the record's id, the ledger's hashes and place,
// the hash of the record that keeps its vendor's certificate, and both key
// exchanges.
const recordRoom = 49

// Failure is what went wrong with a call, if anything: the RFC 9209 error
// name, and the step it went wrong in.
type Failure struct {
	ErrorType string
	Step      string
}

// Failed is how the call failed: as the call noted, or, for a response the
// vendor broke off after it began, in the step that received it.
func Failed(f *Facts) Failure {
	if f.ResponseBody != nil && f.ResponseBody.Broken {
		return Failure{ErrorType: "http_response_incomplete", Step: StepReceive}
	}
	return Failure{ErrorType: f.ErrorType, Step: f.FailedStep}
}

// Call is the call's record and trace, once its checks have ended.
func Call(f *Facts, h Hashes) evidence.Call {
	// A full record holds about 30 attributes; the room is made once, so the
	// list is not copied again as it grows.
	attrs := make([]attribute.KeyValue, 0, recordRoom)
	attrs = withIntegration(attrs, f.ID, f.State)
	attrs = append(attrs,
		attribute.String("hotline.ingress", f.Ingress),
		semconv.ClientAddress(f.Client),
		semconv.ServerAddress(f.Host),
		semconv.HTTPRequestMethodKey.String(f.Method),
		semconv.HTTPResponseStatusCode(f.Status),
	)
	attrs = append(attrs, f.Process...)
	failed := Failed(f)
	if failed.ErrorType != "" {
		attrs = append(attrs, semconv.ErrorTypeKey.String(failed.ErrorType))
	}
	if f.Peer != "" {
		// The IP the proxy connected to, after DNS and any try at a
		// second address. Every record has it, minimal ones too.
		attrs = append(attrs, semconv.NetworkPeerAddress(f.Peer))
	}
	if f.Vendor != nil {
		// Every record names the certificate the vendor showed, minimal
		// ones and failed calls too (Peter, 2026-12-02, Q13).
		attrs = append(attrs, semconv.TLSServerHashSha256(f.Vendor.Fingerprint))
	}
	// Every record names both key exchanges, so a fallback to P-384 can
	// be counted per integration and vendor (Peter, 2026-12-31, Q6).
	if f.VendorCurve != 0 {
		attrs = append(attrs, semconv.TLSCurve(curveName(f.VendorCurve)))
	}
	if f.AppCurve != 0 {
		attrs = append(attrs, attribute.String("hotline.app_tls.curve", curveName(f.AppCurve)))
	}
	opened := f.opened()
	attrs = append(attrs, attribute.Int64("hotline.timing.total_us", micros(opened, f.End)))
	spans := f.spans(opened, failed)
	if f.API != nil {
		req, response := f.RequestCheck, f.ResponseCheck
		attrs = f.full(attrs, req.Found.With(response.Found), req.Ran || response.Ran)
		// Each side was checked alongside the call, so its step may end
		// after the call span (Peter, 2026-10-31).
		if req.Ran {
			spans = append(spans, checkSpans(f.SpanIDs, "request spec check", f.Trace.SpanID(), req, req.Found.Request, req.Found.Skipped)...)
		}
		if response.Ran {
			spans = append(spans, checkSpans(f.SpanIDs, "response spec check", f.Trace.SpanID(), response, response.Found.Response, response.Found.Skipped)...)
		}
	} else {
		// A minimal record carries the sizes too, counted as the bodies
		// passed and never kept (Peter, 2026-11-08). The response's size is there
		// only when a response came.
		attrs = append(attrs, semconv.HTTPRequestBodySize(int(f.RequestBody.Size)))
		if f.ResponseBody != nil {
			attrs = append(attrs, semconv.HTTPResponseBodySize(int(f.ResponseBody.Size)))
		}
		// The address as sent, when the integration asks for it; with no
		// spec there is nothing to say what to redact (Peter, 2026-11-08).
		if f.Integration.URLFull {
			sent := f.sentURL()
			attrs = append(attrs, semconv.URLFull(sent.String()))
		}
	}
	attrs = append(attrs, f.Probe...)
	// Every body that passed has its hash, minimal record or full, an
	// empty one too, so each is in the ledger (Peter, 2026-11-16).
	attrs = append(attrs, attribute.String("hotline.request.body.hash", f.RequestBody.Hash))
	response := emptyBodyHash(h, "response", f.Trace.TraceID(), f.Trace.SpanID())
	if f.ResponseBody != nil {
		response = f.ResponseBody.Hash
	}
	attrs = append(attrs, attribute.String("hotline.response.body.hash", response))
	var content []attribute.KeyValue
	if f.Integration.Content.Full {
		request := f.keptRequest()
		content = f.content(request, h)
		attrs = append(attrs, attribute.String("hotline.content.hash", ledger.Text(h.Content(content))))
		content = f.withBodies(content, request)
	}
	return evidence.Call{Trace: f.Trace, At: f.Start, Attrs: attrs, Spans: spans, Content: content}
}

// emptyBodyHash is the hash of a body of zero bytes, for a side no body
// passed on.
func emptyBodyHash(h Hashes, side string, traceID [16]byte, spanID [8]byte) string {
	return h.Body(side, traceID, spanID).Sum()
}

// responseHeader is the vendor response's headers; nil when none came.
func (f *Facts) responseHeader() map[string][]string {
	if f.Response == nil {
		return nil
	}
	return f.Response.Header
}

// spec is the call's spec; nil for a call with none.
func (f *Facts) spec() *spec.Spec {
	if f.API == nil {
		return nil
	}
	return f.API.Spec
}

// content is what content: full adds to the record for the file
// exporters: url.full as sent and every header of the call and its response,
// under hotline.content.* names, beside the record, which stays as its
// hash covers it (Peter, 2026-11-16). Each value that is secret, by the
// spec or always (Authorization, Proxy-Authorization, Cookie,
// Set-Cookie), is REDACTED, so no key is copied out of a file kept for
// debugging (Peter, 2026-11-18). A body cut at maxBodySize is flagged, and
// a request body whose file names were hidden is flagged and has the hash
// of its copy (Peter, 2026-11-26).
func (f *Facts) content(request savedCopy, h Hashes) []attribute.KeyValue {
	hidden := spec.Hide(f.spec(), f.Route, spec.Call{
		EscapedPath:     f.Target.EscapedPath(),
		RawQuery:        f.Target.RawQuery,
		Header:          f.Header,
		ResponseHeaders: f.responseHeader(),
	})
	full := make([]attribute.KeyValue, 0, len(hidden.Header)+len(hidden.ResponseHeaders)+7)
	full = append(full, attribute.String("hotline.content.url.full", f.hiddenAddress(hidden)))
	for name, values := range hidden.Header {
		full = append(full, attribute.StringSlice("hotline.content.request.header."+strings.ToLower(name), values))
	}
	for name, values := range hidden.ResponseHeaders {
		full = append(full, attribute.StringSlice("hotline.content.response.header."+strings.ToLower(name), values))
	}
	if request.cut {
		full = append(full, attribute.Bool("hotline.content.request.body.truncated", true))
	}
	if request.redacted {
		full = append(full, attribute.Bool("hotline.content.request.body.redacted", true))
	}
	if request.changed {
		full = append(full, attribute.String("hotline.content.request.body.hash", f.copyHash(request.data, h)))
	}
	if f.ResponseBody != nil && f.ResponseBody.Cut {
		full = append(full, attribute.Bool("hotline.content.response.body.truncated", true))
	}
	return full
}

// withBodies adds the kept part of each body, as bytes, which the file
// writes as base64. Each has its own hash in the record already.
func (f *Facts) withBodies(full []attribute.KeyValue, request savedCopy) []attribute.KeyValue {
	if len(request.data) > 0 {
		full = append(full, attribute.ByteSlice("hotline.content.request.body", request.data))
	}
	if f.ResponseBody != nil && len(f.ResponseBody.Saved) > 0 {
		full = append(full, attribute.ByteSlice("hotline.content.response.body", f.ResponseBody.Saved))
	}
	return full
}

// savedCopy is the copy of a body content: full keeps. cut says it holds
// less than the body that passed, and redacted that file names in it were
// hidden. changed says it is not the bytes that passed, as an upload's copy
// written again by Go's multipart writer is not, so it has a hash of its
// own; a copy only cut at maxBodySize is still the bytes that passed.
type savedCopy struct {
	data                   []byte
	cut, redacted, changed bool
}

// keptRequest is the copy of the request body content: full keeps: the
// bytes as they passed, but in a multipart/form-data body each file name
// the record hides is hidden too (Peter, 2026-11-26, Q1 to Q3).
func (f *Facts) keptRequest() savedCopy {
	data, cut := f.RequestBody.Saved, f.RequestBody.Cut
	contentType := f.Header.Get("Content-Type")
	if mediaType, _, err := mime.ParseMediaType(contentType); err != nil || mediaType != "multipart/form-data" {
		return savedCopy{data: data, cut: cut}
	}
	shown := f.spec().FileNameShown(f.Route, contentType, f.RequestCheck.Found.ShownFileNames)
	hidden, redacted, shortened := hideFileNames(data, contentType, shown)
	return savedCopy{data: hidden, cut: cut || shortened, redacted: redacted, changed: !bytes.Equal(hidden, data)}
}

// copyHash is the hash of a copy of the request body that is no longer the
// bytes that passed, salted as the body's own hash is, so verify can check
// the copy.
func (f *Facts) copyHash(data []byte, h Hashes) string {
	mac := h.Body("request"+ledger.CopySide, f.Trace.TraceID(), f.Trace.SpanID())
	_, _ = mac.Write(data)
	return mac.Sum()
}

// hiddenAddress is the address as sent, with the path and query that
// spec.Hide left, so its secrets are REDACTED.
func (f *Facts) hiddenAddress(hidden spec.Call) string {
	out := f.sentURL()
	out.Path, _ = url.PathUnescape(hidden.EscapedPath)
	out.RawPath, out.RawQuery = hidden.EscapedPath, hidden.RawQuery
	return out.String()
}

// sentURL is the address the call went to, as the app sent it: the scheme
// the proxy used, no user and password, the path and query as written.
func (f *Facts) sentURL() url.URL {
	out := *f.Target
	out.Scheme, out.User, out.Fragment = f.Scheme, nil, ""
	out.Host = f.Host
	if f.Target.Port() != "" {
		out.Host = net.JoinHostPort(f.Host, f.Port)
	}
	return out
}

// full adds the rest of the record to attrs, for calls with a known
// integration and api, and the status of the check against the spec, which
// is part of it.
func (f *Facts) full(attrs []attribute.KeyValue, found spec.Checked, ran bool) []attribute.KeyValue {
	origin := f.Scheme + "://" + f.Host
	if f.Target.Port() != "" {
		origin += ":" + f.Port
	}
	redacted := f.API.Spec.Redact(f.Route, spec.Call{
		Origin:          origin,
		EscapedPath:     f.Target.EscapedPath(),
		RawQuery:        f.Target.RawQuery,
		Header:          f.Header,
		ResponseHeaders: f.responseHeader(),
	})
	port, _ := strconv.Atoi(f.Port)
	// Room for the headers and found fields at once, in the record's own list.
	attrs = slices.Grow(attrs, 16+len(redacted.Header)+len(redacted.ResponseHeaders)+len(found.Copied))
	attrs = append(attrs,
		semconv.URLScheme(f.Scheme),
		semconv.ServerPort(port),
		semconv.HTTPRequestBodySize(int(f.RequestBody.Size)),
		attribute.Bool("hotline.client.cancelled", f.AppFailed),
		attribute.String("hotline.config.version", f.Config.Label()),
	)
	if redacted.Template != "" {
		attrs = append(attrs, semconv.URLFull(redacted.URLFull), semconv.URLTemplate(redacted.Template))
	}
	if f.Response != nil {
		attrs = append(attrs,
			semconv.NetworkProtocolVersion(strings.TrimSuffix(strings.TrimPrefix(f.Response.Proto, "HTTP/"), ".0")),
			semconv.HTTPResponseBodySize(int(f.ResponseBody.Size)))
		if f.Response.TLSVersion != 0 {
			// The expiry is kept once, in the vendor certificate record the
			// call points to (Peter, 2026-12-07).
			attrs = append(attrs,
				semconv.TLSProtocolVersion(strings.TrimPrefix(tls.VersionName(f.Response.TLSVersion), "TLS ")))
		}
	}
	for name, values := range redacted.Header {
		attrs = append(attrs, attribute.StringSlice("http.request.header."+name, values))
	}
	for name, values := range redacted.ResponseHeaders {
		attrs = append(attrs, attribute.StringSlice("http.response.header."+name, values))
	}
	// The file parts come from the reading of the body, so they are listed
	// even when its check gave way in a full line.
	if files := f.API.Spec.RecordFiles(f.Route, f.Header.Get("Content-Type"), f.RequestBody.Files, found.ShownFileNames); files != nil {
		attrs = append(attrs, filesAttr(files))
	}
	return checked(attrs, found, ran, f.Config.MaxRecordedErrors)
}

// curveName is a key exchange's IANA name, as tls.curve takes it. Go names
// the ones the proxy allows the same way, except plain P-384, which it
// calls CurveP384.
func curveName(c tls.CurveID) string {
	if c == tls.CurveP384 {
		return "secp384r1"
	}
	return c.String()
}
