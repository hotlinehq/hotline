package proxy

import (
	"bufio"
	"cmp"
	"context"
	"crypto/tls"
	"encoding/base64"
	"errors"
	"hotline-proxy/internal/checks"
	"hotline-proxy/internal/dial"
	"hotline-proxy/internal/listen"
	"hotline-proxy/internal/onetime"
	"hotline-proxy/internal/probe"
	"hotline-proxy/internal/telemetry"
	"hotline-proxy/internal/traffic"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptrace"
	"net/url"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"go.opentelemetry.io/otel/trace"

	"hotline-proxy/internal/config"
	"hotline-proxy/internal/export"
	"hotline-proxy/internal/forward"
	"hotline-proxy/internal/ledger"
	"hotline-proxy/internal/notary"
	"hotline-proxy/internal/panics"
	"hotline-proxy/internal/spec"
	"hotline-proxy/internal/tracectx"
)

// handler serves the proxy port. It knows four ingresses: the forward
// proxy, where the app puts the full vendor address in the request line;
// the vendor URL in path, where the app puts it after the proxy's own
// address; the Host header, where the app names only the vendor's host;
// and CONNECT, where the app opens a tunnel to the vendor's host and the
// proxy poses as the vendor inside it.
type handler struct {
	// cfg is the config in use. Each call takes it once as it starts, so
	// a reload never changes a call in progress.
	cfg    atomic.Pointer[config.Config]
	clock  Clock
	logger *slog.Logger
	// hostCertificates is how many certificates of each kind a listener
	// that signs keeps.
	hostCertificates uint64
	exporters        *export.Exporters
	transport        *http.Transport
	// internal is the transport for calls that may reach internal IPs.
	internal *http.Transport
	// relays dials the sites relayed untouched, from the passthrough of a
	// transparent, connect or capture listener.
	relays *dial.Dialer
	// tunnels takes each tunnel once it is set up.
	tunnels *listen.Tunnels
	// own are the proxy's own numbers.
	own *telemetry.Own
	// catcher runs the work on what apps and vendors sent that has no
	// server of its own to catch a panic in it, so the panic fails only
	// that work.
	catcher panics.Catcher
	// buffers are the copy buffers calls borrow.
	buffers bufferPool
	// forward passes every call on to its vendor and the response back.
	forward forward.Forwarder
	// bodies hold the copies of bodies kept for the checks.
	bodies traffic.BodyPool
	// hashes makes the ledger's hashes, reusing its writers.
	hashes ledger.Hasher
	// checks run the spec checks of every call.
	checks *checks.Line
	// notary puts every record in the ledger and hands it to the exporters.
	notary *notary.Notary
	// probes check the vendor endpoints whose calls fail to connect.
	probes *probe.Probes
	// calls counts calls in flight, including upgraded ones, which the
	// server stops tracking once they take over the connection.
	calls sync.WaitGroup
	// cutOpenConnections comes when the time to stop is nearly out: every call and relayed
	// tunnel still open then is cut, and each is recorded in the time left.
	// Until then a stop lets them run, so the bytes already on their way
	// still pass and are read (Peter, 2026-11-23, the HAProxy way).
	cutOpenConnections *onetime.Event
}

// connects says whether CONNECT is an ingress on the listener, in cfg.
func connects(li *listening, cfg *config.Config) bool {
	return li != nil && li.settings(cfg).Connect != nil
}

func (h *handler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	h.calls.Add(1)
	defer h.calls.Done()
	start := h.clock.Now()
	// The config this request runs under, from its start to its record.
	cfg := h.cfg.Load()
	a := listen.ConnOf(r)
	var ingress string
	var target *url.URL
	var status int
	id := integrationID(r.Header, cfg)
	switch {
	case a != nil && a.Tunnel != nil:
		// The CONNECT carried the ID for every call in its tunnel.
		ingress, id = cmp.Or(a.Tunnel.Ingress, "connect"), a.Tunnel.ID
		target, status = findInTunnel(a.Tunnel, r, a)
	case r.Method == http.MethodConnect && connects(listeningOf(r), cfg):
		h.connect(w, r, start, cfg, listeningOf(r))
		return
	default:
		ingress, target, status = findIngress(r)
	}
	if ingress != "" {
		defer h.own.Started(ingress)()
	}
	if status != 0 {
		refuse(w, status)
		h.refused(r, start, cfg, ingress, id, target, status)
		return
	}
	host := strings.ToLower(target.Hostname())
	// The call's integration, looked up once, with the not-passed entry's
	// settings where it says nothing.
	integration := cfg.Integration(id)
	api := integration.API(host)
	settings := cfg.NotPassed
	if api != nil {
		settings = api.Settings
	}
	scheme := vendorScheme(r, target, api, settings)
	port := target.Port()
	if port == "" {
		port = map[string]string{"http": "80", "https": "443"}[scheme]
	}
	transport := h.transport
	if settings.AllowInternalIPs {
		transport = h.internal
	}
	c := &call{
		h:             h,
		cfg:           cfg,
		integration:   integration,
		start:         start,
		ingress:       ingress,
		process:       tunnelProcess(a),
		target:        target,
		id:            id,
		api:           api,
		scheme:        scheme,
		host:          host,
		port:          port,
		in:            r,
		timeout:       settings.VendorTimeout,
		transport:     transport,
		plan:          planFor(api),
		reqCheck:      checks.NewCheck(),
		responseCheck: checks.NewCheck(),
	}
	if api != nil && !c.plan.routeInBody {
		// A search of a few microseconds, even for a spec as large as AWS
		// SSM's, against a vendor call of milliseconds (Peter, 2026-11-08).
		c.route = api.Spec.Find(spec.Exchange{
			Method: r.Method, EscapedPath: target.EscapedPath(), RawQuery: target.RawQuery, Header: r.Header,
		})
	}
	traced, parent, tracing := traceOf(integration, r.Header, start)
	c.trace, c.parent, c.vendorSpan, c.tracing = traced, parent, tracectx.NewSpanID(), tracing
	c.reqBody = &traffic.Tap{
		ReadCloser: r.Body,
		MAC:        h.bodyHash("request", traced),
		Saver:      traffic.BodySaver{Limit: saved(integration), Expect: r.ContentLength},
		Copy:       c.requestCopy(r),
	}
	c.appStart, c.appEnd, c.appTimed = a.HandshakeTime()
	r.Body = c.reqBody
	// The call's context, made once: it ignores the app leaving, ends on
	// cancel or when a stop cuts what is still open, and carries the
	// vendor timeout and the timing hooks, so the request is copied only
	// once, by the forwarder (Peter, 2026-11-09).
	ctx, cancel := context.WithCancel(context.WithoutCancel(r.Context()))
	defer cancel()
	defer h.cutOpenConnections.AfterFire(cancel)()
	c.cancel = cancel
	ctx = dial.WithDeadline(ctx, h.clock.Now().Add(c.timeout))
	ctx = httptrace.WithClientTrace(ctx, c.clientTrace())
	defer c.finish()
	app := &toApp{ResponseWriter: w, appLeft: r.Context().Done(), switched: c.Switched, flushed: c.flushed}
	c.app = app
	if err := h.forward.Forward(ctx, app, r, c); err != nil {
		c.fail(app, err)
	}
	_ = http.NewResponseController(app).Flush()
}

// about names the call in a log line: its ingress and the integration
// the app named, never anything of its bodies.
func (c *call) about() []any {
	return []any{"ingress", c.ingress, "integration", c.integration.Name}
}

// rewrite sets what the outgoing request needs: the vendor address, the
// Host, no offer to switch to HTTP/2, and the trace context when the vendor
// gets it.
func (c *call) rewrite(out *http.Request) {
	u := *c.target
	u.Scheme = c.scheme
	u.Host = net.JoinHostPort(c.host, c.port)
	u.Fragment = ""
	out.URL = &u
	out.Host = c.target.Host
	if strings.EqualFold(out.Header.Get("Upgrade"), "h2c") {
		// A switch to HTTP/2 on the app's own link, which the proxy does
		// not offer: the call stays HTTP/1.1.
		out.Header.Del("Upgrade")
		out.Header.Del("Connection")
	}
	if c.tracing.Forward {
		// The vendor's own spans sit under the proxy's vendor call.
		c.tracing.Format.Write(out.Header, c.trace.WithSpanID(c.vendorSpan))
	}
}

// bufferPool lends each call the 32 KB buffer it copies bodies through, so
// a call does not make a new buffer of its own (Peter, 2026-11-02, found by
// the load test spike). It is the forwarder's Buffers for every call, and
// keeps pointers to slices, so giving a buffer back costs a few bytes, not
// a new buffer.
type bufferPool struct{ pool sync.Pool }

func (p *bufferPool) Get() []byte {
	if b, ok := p.pool.Get().(*[]byte); ok {
		return *b
	}
	return make([]byte, 32<<10)
}

func (p *bufferPool) Put(b []byte) { p.pool.Put(&b) }

// toApp writes the response to the app and notes whether the app had already
// gone when a part of the response was ready for it, or a write to it failed.
// Checking before each write, not at the end, keeps an app that leaves
// after reading the whole response from counting as gone.
type toApp struct {
	http.ResponseWriter
	appLeft <-chan struct{}
	gone    bool
	err     error
	// hijacked says the forwarder took over the app's connection, for a
	// WebSocket: the server's writer must not be used after that.
	hijacked bool
	// switched is told when the app has the 101 and the WebSocket starts.
	switched func()
	// flushed is told once, when the response's headers are first sent on
	// to the app.
	flushed     func()
	wroteHeader bool
	sentHeader  bool
	// headersFirst sends the headers on as soon as they are written, for a
	// stream: its stream items wait for the call's record, which goes out
	// once the headers reach the app, so the headers must not wait for a
	// first write that may never succeed. The forwarder sends them first
	// only for Server-Sent Events and a body of unknown length; a JSON
	// Lines body of known length would wait.
	headersFirst bool
}

// Switched passes on that the app has the 101 (see forward.Switcher).
func (a *toApp) Switched() { a.switched() }

func (a *toApp) WriteHeader(status int) {
	a.check()
	a.ResponseWriter.WriteHeader(status)
	a.wroteHeader = a.wroteHeader || status >= 200
	if a.headersFirst && a.wroteHeader {
		_ = a.FlushError()
	}
}

func (a *toApp) Write(b []byte) (int, error) {
	a.check()
	n, err := a.ResponseWriter.Write(b)
	a.err = cmp.Or(a.err, err)
	return n, err
}

// FlushError sends what is written so far, and notes it when that fails.
// After a hijack there is nothing left to send: the server's writer is gone,
// and Go's server would crash on the flush, catch it and log a warning.
func (a *toApp) FlushError() error {
	if a.hijacked {
		return nil
	}
	err := http.NewResponseController(a.ResponseWriter).Flush()
	a.err = cmp.Or(a.err, err)
	if a.wroteHeader && !a.sentHeader {
		a.sentHeader = true
		a.flushed()
	}
	return err
}

// failed says the app did not get the whole response (Peter, 2026-10-31).
func (a *toApp) failed() bool { return a.gone || a.err != nil }

func (a *toApp) check() {
	select {
	case <-a.appLeft:
		a.gone = true
	default:
	}
}

// Hijack hands the app's connection to the forwarder for a WebSocket, and
// notes that it did.
func (a *toApp) Hijack() (net.Conn, *bufio.ReadWriter, error) {
	conn, rw, err := http.NewResponseController(a.ResponseWriter).Hijack()
	a.hijacked = err == nil
	return conn, rw, err
}

// findIngress works out which ingress a request used and the vendor address
// it names. A status other than 0 means the proxy refuses the request; the
// address is then whatever part of it the proxy could read, or nil.
func findIngress(r *http.Request) (string, *url.URL, int) {
	switch {
	case r.Method == http.MethodConnect:
		// Not an ingress without listen.connect: the app would encrypt
		// with the vendor itself.
		return "", &url.URL{Host: r.Host}, http.StatusNotImplemented
	case r.URL.IsAbs():
		if r.URL.Scheme != "http" && r.URL.Scheme != "https" || r.URL.Hostname() == "" {
			return "forward_proxy", r.URL, http.StatusBadRequest
		}
		return "forward_proxy", r.URL, 0
	case inPath(r.RequestURI):
		// Only the clean form is used; a squashed slash or an encoded
		// address is refused rather than guessed at.
		lower := strings.ToLower(r.RequestURI)
		if !strings.HasPrefix(lower, "/http://") && !strings.HasPrefix(lower, "/https://") {
			return "url_in_path", nil, http.StatusBadRequest
		}
		target, err := url.Parse(r.RequestURI[1:])
		if err != nil || target.Hostname() == "" {
			return "url_in_path", nil, http.StatusBadRequest
		}
		return "url_in_path", target, 0
	}
	// The Host header ingress: the request names no scheme, so the caller
	// picks one.
	target := &url.URL{Host: r.Host, Path: r.URL.Path, RawPath: r.URL.RawPath, RawQuery: r.URL.RawQuery}
	if target.Hostname() == "" {
		return "host_header", nil, http.StatusBadRequest
	}
	return "host_header", target, 0
}

// vendorScheme is http or https for the vendor call. TLS origination and
// HTTP/2 from the app always mean https. A Host header call names no
// scheme: it goes out over https, unless its api turned TLS origination off.
func vendorScheme(r *http.Request, target *url.URL, api *config.API, settings config.Settings) string {
	switch {
	case settings.TLSOrigination, r.ProtoMajor == 2:
		return "https"
	case target.Scheme != "":
		return target.Scheme
	case api != nil:
		return "http"
	}
	return "https"
}

// inPath says whether a raw request target starts with a vendor address,
// clean or damaged: /http: or /https:, the colon plain or encoded.
func inPath(requestURI string) bool {
	lower := strings.ToLower(requestURI)
	for _, prefix := range []string{"/http:", "/https:", "/http%3a", "/https%3a"} {
		if strings.HasPrefix(lower, prefix) {
			return true
		}
	}
	return false
}

// refuse answers a call the proxy does not forward.
func refuse(w http.ResponseWriter, status int) {
	w.Header().Set("Proxy-Status", "hotline; error=http_request_error")
	w.WriteHeader(status)
}

// traceOf is a call's trace context: the app's trace id and flags, or a new
// trace id, sampled, when the app sent none the proxy can read, and a new
// span id for the proxy's call span. It comes with the app's span id, the
// call span's parent, not valid when there is none, and with the
// integration's trace settings.
func traceOf(integration *config.Integration, header http.Header, start time.Time) (trace.SpanContext, trace.SpanID, config.Trace) {
	settings := integration.Trace
	app, ok := settings.Format.Read(header)
	traceID, flags, parent := app.TraceID(), app.TraceFlags(), app.SpanID()
	if !ok {
		traceID, flags, parent = settings.Format.NewTraceID(start), trace.FlagsSampled, trace.SpanID{}
	}
	return trace.NewSpanContext(trace.SpanContextConfig{
		TraceID:    traceID,
		SpanID:     tracectx.NewSpanID(),
		TraceFlags: flags,
	}), parent, settings
}

// recordContext carries a record's trace context to the exporters, which
// put it in the record's trace_id, span_id and flags.
func recordContext(sc trace.SpanContext) context.Context {
	return trace.ContextWithSpanContext(context.Background(), sc)
}

// integrationID reads the user name from "Proxy-Authorization: Basic".
// Anything else, including a broken or repeated header, counts as no ID,
// and so does an ID cfg does not name: the app chooses it, so made-up IDs
// would each be a new series in the proxy's numbers (Peter, 2026-11-17).
func integrationID(h http.Header, cfg *config.Config) string {
	if id := sentID(h); cfg.Integration(id).Known {
		return id
	}
	return ""
}

// sentID is the user name the app sent in "Proxy-Authorization: Basic".
func sentID(h http.Header) string {
	values := h.Values("Proxy-Authorization")
	if len(values) != 1 {
		return ""
	}
	scheme, credentials, _ := strings.Cut(values[0], " ")
	if !strings.EqualFold(scheme, "basic") {
		return ""
	}
	decoded, err := base64.StdEncoding.DecodeString(credentials)
	if err != nil {
		return ""
	}
	id, _, found := strings.Cut(string(decoded), ":")
	if !found {
		return ""
	}
	return id
}

// call is one call through the proxy, from the app's request to the record.
type call struct {
	h *handler
	// cfg is the config the call started with, and integration the call's
	// integration in it.
	cfg         *config.Config
	integration *config.Integration
	start       time.Time
	ingress     string
	// process is the program that made the call, when the ingress knows.
	process listen.Process
	// trace is the call's trace context, which its record carries; its
	// span id is the call span's. parent is the app's span, the call
	// span's parent, and vendorSpan the id of the vendor call's span.
	trace      trace.SpanContext
	parent     trace.SpanID
	vendorSpan trace.SpanID
	// tracing says whether and how the call's trace context goes on to
	// the vendor.
	tracing config.Trace
	// target is the vendor address the app named.
	target  *url.URL
	id      string
	api     *config.API
	scheme  string
	host    string
	port    string
	in      *http.Request
	timeout time.Duration
	// appStart and appEnd are when setting up TLS with the app started
	// and ended, when this is the first call on its connection and
	// appTimed is set.
	appStart time.Time
	appEnd   time.Time
	appTimed bool
	// transport makes the vendor call.
	transport *http.Transport
	cancel    context.CancelFunc
	app       *toApp

	reqBody  *traffic.Tap
	respBody *traffic.Tap
	timedOut atomic.Bool
	// session is the WebSocket that follows a 101, if the vendor
	// switched to one.
	session *session
	// stream is the streamed response whose stream items the spec describes, if the
	// vendor sent one.
	stream *responseStream
	// plan is what the call checks and keeps for that.
	plan checkPlan
	// reqCheck and responseCheck check each side against the spec as soon as
	// it is whole.
	reqCheck      *checks.Check
	responseCheck *checks.Check
	// route is the call's route in the spec, found as the call starts,
	// before any check exists, and never changed. A spec that names its
	// action in the body has none here: the request's check finds it and
	// hands it back with its results (see specRoute).
	route spec.Route

	mu        sync.Mutex
	phase     phase
	times     map[phase][2]time.Time
	firstByte time.Time
	vendorIn  time.Time
	vendorOut time.Time
	// gotAt is when the call had its connection, and wrote when the
	// call was fully sent on it.
	gotAt     time.Time
	wrote     time.Time
	connected bool
	reused    bool
	peer      string
	// vendor is the certificate the vendor showed, known once the
	// connection is set up, so a call that fails before its response still
	// names it (Peter, 2026-12-02, Q13).
	vendor    *notary.CertificateChain
	looked    string
	resp      *http.Response
	status    int
	errorType string
	// failedStep is the step the call failed in, if one did.
	failedStep string
}

type phase string

const (
	phaseDNS      phase = "dns"
	phaseConnect  phase = "connect"
	phaseTLS      phase = "tls"
	phaseResponse phase = "response"
)

// RoundTrip makes the vendor call. It waits for the vendor's answer up to
// vendorTimeout; the app giving up does not stop it.
func (c *call) RoundTrip(req *http.Request) (*http.Response, error) {
	c.rewrite(req)
	c.mark(func() {
		c.vendorIn = c.h.clock.Now()
		c.times = map[phase][2]time.Time{}
	})
	timer := c.h.clock.AfterFunc(c.timeout, func() {
		c.timedOut.Store(true)
		c.cancel()
	})
	resp, err := c.transport.RoundTrip(req)
	timer.Stop()
	if err != nil {
		return nil, err
	}
	toVendor, upgrade := resp.Body.(io.Writer)
	upgrade = upgrade && resp.StatusCode == http.StatusSwitchingProtocols
	body := resp.Body
	itemSchema := c.itemSchema(resp)
	switch {
	case upgrade:
		// What follows a 101 is the session's, not the call's: the call's
		// response has no body, and ends here (Peter, 2026-11-18).
		c.session = c.newSession(resp, toVendor)
		body = http.NoBody
	case itemSchema != nil:
		// What follows the headers is the stream's, not the call's: the
		// call's response has no body, and the stream reads its bytes as
		// stream items (Peter, 2026-11-21, M2).
		c.stream = c.newStream(itemSchema, resp.Header, resp.Body)
		c.app.headersFirst = true
		body = http.NoBody
	}
	c.respBody = &traffic.Tap{
		ReadCloser: body,
		MAC:        c.h.bodyHash("response", c.trace),
		Saver:      traffic.BodySaver{Limit: saved(c.integration), Expect: resp.ContentLength},
		Copy:       &traffic.BodyKeeper{Limit: c.plan.keepResponse, Pool: &c.h.bodies, Expect: resp.ContentLength},
		Done: func() {
			out := c.h.clock.Now()
			c.mark(func() { c.vendorOut = out })
			c.checkResponse(out, resp)
		},
	}
	c.mark(func() { c.resp = resp; c.status = resp.StatusCode })
	switch {
	case upgrade:
		c.respBody.Finish()
		// The session carries bytes both ways, so the proxy must be able
		// to write to the vendor too. It may stay quiet for as long as
		// both sides like.
		resp.Body = upgraded{Tap: c.session.fromVendor, Writer: c.session.fromApp}
	case c.stream != nil:
		// The call's own, empty, body is never read: the call ends, and
		// its response is checked, once the headers reach the app.
		c.stream.bytes.Wait = c.waitForVendor
		resp.Body = c.stream.bytes
	default:
		c.respBody.Wait = c.waitForVendor
		resp.Body = c.respBody
	}
	return resp, nil
}

// clientTrace is the call's timing hooks, which the transport calls as the
// vendor call goes through its steps.
func (c *call) clientTrace() *httptrace.ClientTrace {
	return &httptrace.ClientTrace{
		GetConn:              func(string) { c.mark(func() { c.phase = phaseResponse }) },
		DNSStart:             func(i httptrace.DNSStartInfo) { c.lookup(i.Host) },
		DNSDone:              func(httptrace.DNSDoneInfo) { c.end(phaseDNS) },
		ConnectStart:         func(string, string) { c.begin(phaseConnect) },
		ConnectDone:          func(string, string, error) { c.end(phaseConnect) },
		TLSHandshakeStart:    func() { c.begin(phaseTLS) },
		TLSHandshakeDone:     func(tls.ConnectionState, error) { c.end(phaseTLS) },
		GotConn:              c.gotConn,
		WroteRequest:         c.wroteRequest,
		GotFirstResponseByte: func() { c.mark(func() { c.firstByte = c.h.clock.Now() }) },
	}
}

// itemSchema is the item schema of a response whose spec gives one for it;
// nil for any other. A spec that names its action in the body finds its
// route only in the request's check, so its responses are not read as stream items.
func (c *call) itemSchema(resp *http.Response) *spec.ItemSchema {
	if c.api == nil || c.plan.routeInBody {
		return nil
	}
	return c.api.Spec.ItemSchema(c.route, resp.StatusCode, resp.Header)
}

// flushed is told when the response's headers first reached the app. For a
// stream, the call ends there.
func (c *call) flushed() {
	if c.stream != nil {
		c.streamOpened()
	}
}

// waitForVendor limits one wait for the next part of the response to
// vendorTimeout, so a vendor that goes quiet can't hold the call forever.
// It returns the function that ends the wait.
func (c *call) waitForVendor() func() bool {
	return c.h.clock.AfterFunc(c.timeout, c.cancel).Stop
}

func (c *call) mark(f func()) {
	c.mu.Lock()
	defer c.mu.Unlock()
	f()
}

// begin starts a phase. A phase tried again, such as connecting to the next
// address of a host, keeps its first start, so no time is counted twice.
// Once the call has its connection, events from a connection still being
// opened in the background belong to no call and are ignored.
func (c *call) begin(p phase) {
	c.mark(func() {
		if c.connected {
			return
		}
		c.phase = p
		if c.times[p][0].IsZero() {
			c.times[p] = [2]time.Time{c.h.clock.Now()}
		}
	})
}

func (c *call) lookup(host string) {
	c.begin(phaseDNS)
	c.mark(func() {
		if !c.connected {
			c.looked = host
		}
	})
}

func (c *call) end(p phase) {
	c.mark(func() {
		if c.connected {
			return
		}
		t := c.times[p]
		t[1] = c.h.clock.Now()
		c.times[p] = t
	})
}

func (c *call) gotConn(info httptrace.GotConnInfo) {
	c.mark(func() {
		c.phase = phaseResponse
		c.connected = true
		c.gotAt = c.h.clock.Now()
		c.reused = info.Reused
		if info.Reused {
			// A lookup or connect already started was for a connection
			// this call doesn't use.
			c.times = map[phase][2]time.Time{}
			c.looked = ""
		}
		c.peer, _, _ = net.SplitHostPort(info.Conn.RemoteAddr().String())
		if secure, ok := info.Conn.(*tls.Conn); ok {
			c.vendor = notary.VendorCertificate(secure.ConnectionState())
		}
	})
}

// wroteRequest notes when the call was fully sent. A call that broke off
// while it was sent was never fully sent.
func (c *call) wroteRequest(info httptrace.WroteRequestInfo) {
	if info.Err == nil {
		wrote := c.h.clock.Now()
		c.mark(func() { c.wrote = wrote })
		c.checkRequest(wrote)
	}
}

// fail answers the app when the proxy could not get a response from the
// vendor, with the RFC 9209 error name in Proxy-Status.
func (c *call) fail(w http.ResponseWriter, err error) {
	c.mu.Lock()
	status, name := classify(c.phase, c.timedOut.Load(), err)
	c.status, c.errorType = status, name
	c.vendorOut = c.h.clock.Now()
	// A call refused before the vendor call started, such as one asking
	// to switch to a protocol with a broken name, starts it as it fails.
	c.vendorIn = orTime(c.vendorIn, c.vendorOut)
	if !errors.Is(err, dial.ErrProhibited) {
		c.failedStep = c.step()
	}
	c.mu.Unlock()
	w.Header().Set("Proxy-Status", "hotline; error="+name)
	w.WriteHeader(status)
}

// step is the name of the step the call is in.
func (c *call) step() string {
	for _, p := range phaseSteps() {
		if c.phase == p.phase {
			return p.name
		}
	}
	if c.wrote.IsZero() {
		return stepSend
	}
	// No response came, or the proxy would not be here.
	return stepWait
}

func classify(p phase, timedOut bool, err error) (int, string) {
	switch {
	case errors.Is(err, dial.ErrProhibited):
		return http.StatusForbidden, "destination_ip_prohibited"
	case p == phaseDNS && timedOut:
		return http.StatusGatewayTimeout, "dns_timeout"
	case p == phaseDNS:
		return http.StatusBadGateway, "dns_error"
	case (p == phaseConnect || p == phaseTLS) && timedOut:
		return http.StatusGatewayTimeout, "connection_timeout"
	case p == phaseConnect && errors.Is(err, syscall.ECONNREFUSED):
		return http.StatusBadGateway, "connection_refused"
	case p == phaseConnect:
		return http.StatusBadGateway, "destination_unavailable"
	case p == phaseTLS && dial.IsCertificateError(err):
		return http.StatusBadGateway, "tls_certificate_error"
	case p == phaseTLS:
		return http.StatusBadGateway, "tls_protocol_error"
	case timedOut:
		return http.StatusGatewayTimeout, "http_response_timeout"
	}
	return http.StatusBadGateway, "http_response_incomplete"
}

// upgraded is the vendor's side of an upgraded connection: read through
// the tap, written straight to the vendor.
type upgraded struct {
	*traffic.Tap
	io.Writer
}

// requestCopy is how the request body is kept for its check: part by part
// for a multipart body whose spec says so (Peter, 2026-11-24, M4), whole
// otherwise.
func (c *call) requestCopy(r *http.Request) traffic.BodyCopy {
	contentType := r.Header.Get("Content-Type")
	if c.plan.keepRequest > 0 && !c.plan.routeInBody {
		if isFile, ok := c.api.Spec.ReadAsFormParts(c.route, contentType); ok {
			return traffic.NewPartReader(contentType, isFile, c.plan.keepRequest, &c.h.bodies)
		}
	}
	return &traffic.BodyKeeper{Limit: c.plan.keepRequest, Pool: &c.h.bodies, Expect: r.ContentLength}
}

// checkPlan is what a call checks against its spec and what it keeps for
// that, worked out once from its api, so the rule lives in one place
// (Peter, 2026-11-16, from the decomplect review). A call with no api
// checks and keeps nothing.
type checkPlan struct {
	// routeInBody says the spec names the call's action in the body: the
	// request's check finds the route, and the response's check waits for it.
	routeInBody bool
	// request and response say whether each side is checked. The request is
	// also read when the route is in its body.
	request  bool
	response bool
	// keepRequest and keepResponse are how much of each body is kept for the
	// checks: none for a body that is not checked, unless the route is in
	// the request's.
	keepRequest  int
	keepResponse int
}

func planFor(api *config.API) checkPlan {
	if api == nil {
		return checkPlan{}
	}
	p := checkPlan{
		routeInBody: api.Spec.NamesActionInBody(),
		response:    api.Checks.Any(config.ResponseParts),
	}
	p.request = p.routeInBody || api.Checks.Any(config.RequestParts)
	if p.routeInBody || api.Checks.Has(config.PartBody) {
		p.keepRequest = traffic.KeptBody
	}
	if api.Checks.Has(config.PartResponseBody) {
		p.keepResponse = traffic.KeptBody
	}
	return p
}

// saved is how much of each body to keep for the file exporters: up to
// maxBodySize under content: full, none otherwise.
func saved(integration *config.Integration) int64 {
	if integration.Content.Full {
		return integration.Content.MaxBody
	}
	return 0
}

// bodyHash hashes a body as it passes, salted with the call's trace id
// and span id, for every call and response, minimal or full, so each body is
// in the ledger (Peter, 2026-11-16).
func (h *handler) bodyHash(side string, sc trace.SpanContext) *ledger.BodyHash {
	return h.hashes.Body(side, sc.TraceID(), sc.SpanID())
}

// emptyBodyHash is the hash of a body of zero bytes, for a side no body
// passed on.
func (h *handler) emptyBodyHash(side string, sc trace.SpanContext) string {
	return h.bodyHash(side, sc).Sum()
}

// tunnelProcess is the program the tunnel an app connection came through
// says made it; unknown for a connection that came by no tunnel.
func tunnelProcess(a *listen.Conn) listen.Process {
	if a == nil || a.Tunnel == nil {
		return listen.Process{}
	}
	return a.Tunnel.Process
}
