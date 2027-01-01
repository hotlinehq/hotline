package ingress

import (
	"bufio"
	"cmp"
	"context"
	"crypto/tls"
	"errors"
	proxyconfig "hotline-proxy-config"
	"hotline-proxy/internal/checks"
	"hotline-proxy/internal/clock"
	"hotline-proxy/internal/egress"
	"hotline-proxy/internal/evidence"
	"hotline-proxy/internal/logctx"
	"hotline-proxy/internal/onetime"
	"hotline-proxy/internal/record"
	"hotline-proxy/internal/tap"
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

	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/trace"

	"hotline-proxy/internal/config"
	"hotline-proxy/internal/panics"
	"hotline-spec/spec"
)

// Services are what every call shares: the config in use, the clock, the
// transports to vendors, the notary, the check line, the probes and the
// proxy's own numbers. Handler finds a call's ingress; Services serve the
// call once it is found.
type Services struct {
	// Config is the config in use. Each call takes it once as it starts, so
	// a reload never changes a call in progress.
	Config    atomic.Pointer[config.Config]
	Clock     clock.Clock
	Logger    *slog.Logger
	Transport *http.Transport
	// Internal is the transport for calls that may reach Internal IPs.
	Internal *http.Transport
	// Relays dials the sites relayed untouched, from the passthrough of a
	// transparent, connect or capture listener.
	Relays Dialer
	// Own are the proxy's Own numbers.
	Own Counters
	// Learned are the integrations the control plane told of, and waiting
	// the calls whose ID it has not answered for yet.
	Learned Integrations
	waiting waitingCalls
	// Catcher runs the work on what apps and vendors sent that has no
	// server of its own to catch a panic in it, so the panic fails only
	// that work.
	Catcher panics.Catcher
	// Buffers are the copy Buffers calls borrow.
	Buffers bufferPool
	// Forward passes every call on to its vendor and the response back.
	Forward Forwarder
	// Bodies hold the copies of Bodies kept for the checks.
	Bodies tap.BodyPool
	// Hashes makes the ledger's Hashes, reusing its writers.
	Hashes record.Hashes
	// Issuer has certificates issued by the secret stores.
	Issuer Issuer
	// Chains keeps the certificate Chains vendors showed, so each is built
	// once and not on every call.
	Chains evidence.KeptChains
	// Checks run the spec Checks of every call.
	Checks CheckLine
	// Notary puts every record in the ledger and hands it to the exporters.
	Notary Recorder
	// Probes check the vendor endpoints whose calls fail to connect.
	Probes Prober
	// Calls counts Calls in flight, including upgraded ones, which the
	// server stops tracking once they take over the connection.
	Calls sync.WaitGroup
	// CutOpenConnections comes when the time to stop is nearly out: every call and relayed
	// tunnel still open then is cut, and each is recorded in the time left.
	// Until then a stop lets them run, so the bytes already on their way
	// still pass and are read (Peter, 2026-11-23, the HAProxy way).
	CutOpenConnections *onetime.Event
}

// Counters are the proxy's own numbers that ingress adds to: a call
// started and ended, a failed TLS setup with an app, and a finished call.
// Ingress knows them only as these methods (package review Q23).
type Counters interface {
	Started(ingress string) func()
	// Waits counts a call that waits to hear whose it is, until the
	// returned func is called. Unknown and NotConfirmed count a call whose
	// ID the control plane does not know, and one it could not tell of.
	Waits() func()
	Unknown()
	NotConfirmed()
	TLSFailed(errorType string, labels ...attribute.KeyValue)
}

// Recorder puts a record in the ledger and hands it to the exporters,
// and gives back its hash. cfg is the config the call started with, chain
// the ledger chain it goes in, and vendor the certificate the vendor
// showed, nil when the call was not secure. The notary is the real one.
type Recorder interface {
	Record(ctx context.Context, cfg *config.Config, chain string, call evidence.Call, vendor *evidence.CertificateChain) string
}

// Dialer is what ingress needs of egress's guarded dialer to reach a site
// it relays untouched: a connection to the address, refused when the
// address is one nobody may reach through the proxy.
type Dialer interface {
	Dial(ctx context.Context, network, address string) (net.Conn, error)
}

// CheckLine runs the spec checks beside the calls, on its workers and
// within its memory (package checks). Ingress hands it what to check and
// keeps a handle, a *checks.Check, to wait on for the result: it knows
// nothing of how the checks are queued (Peter, 2026-12-07, package review
// Q24). checks.Line is the real one.
type CheckLine interface {
	// NewCheck is a check of one side of a call, handed over later, once
	// that side's body has passed.
	NewCheck() *checks.Check
	// Run checks a copy the check owns, such as a stream item or a
	// WebSocket message, at once.
	Run(ctx context.Context, start time.Time, bytes int64, run func() (spec.Checked, spec.Route)) *checks.Check
	// Reserve and Release count the bytes of a WebSocket message still
	// arriving against the line's memory.
	Reserve(n int64) bool
	Release(n int64)
}

// arrival is what the ingress found out about a call as it came in: when,
// under which config, through which ingress, for which integration and
// vendor address, from which program, and when TLS with the app was set
// up.
type arrival struct {
	Start   time.Time
	Config  *config.Config
	Ingress string
	ID      string
	Target  *url.URL
	// Process are the attributes of the program that made the call, when
	// the ingress knows it.
	Process []attribute.KeyValue
	// AppTLS is when setting up TLS with the app started and ended, for
	// the first call on an app's TLS connection; nil for any other.
	AppTLS *[2]time.Time
	// AppCurve is the key exchange of the app's TLS, on every call of the
	// connection; 0 without TLS.
	AppCurve tls.CurveID
}

// serveCall runs a call the ingress let in: it passes it on to the vendor,
// sends the answer back, and records it.
func (h *Services) serveCall(w http.ResponseWriter, r *http.Request, in arrival) {
	start, cfg, ingress, id, target := in.Start, in.Config, in.Ingress, in.ID, in.Target
	host := strings.ToLower(target.Hostname())
	// Whose the call is, looked up once, with the not-passed entry's
	// settings where the integration says nothing. A call never waits to
	// hear it: what depends on it comes after the call.
	o := h.ownerOf(cfg, id, host)
	api, integration := o.api, o.integration
	settings := o.cfg.NotPassed
	if api != nil {
		settings = api.Settings
	}
	scheme := vendorScheme(r, target, api, settings)
	port := target.Port()
	if port == "" {
		port = map[string]string{"http": "80", "https": "443"}[scheme]
	}
	transport := h.Transport
	if settings.AllowInternalIPs {
		transport = h.Internal
	}
	c := &call{
		h:             h,
		cfg:           cfg,
		start:         start,
		ingress:       ingress,
		process:       in.Process,
		target:        target,
		id:            id,
		scheme:        scheme,
		host:          host,
		port:          port,
		in:            r,
		timeout:       settings.VendorTimeout,
		transport:     transport,
		reqCheck:      h.Checks.NewCheck(),
		responseCheck: h.Checks.NewCheck(),
	}
	c.findRoute(o)
	c.owner.Store(o)
	traced, parent, tracing := traceOf(integration, r.Header, start)
	c.trace, c.parent, c.vendorSpan, c.tracing = traced, parent, newSpanID(), tracing
	c.reqBody = &tap.Tap{
		ReadCloser: r.Body,
		MAC:        h.bodyHash("request", traced),
		Saver:      tap.BodySaver{Limit: saved(integration), Expect: r.ContentLength},
		Copy:       c.requestCopy(o),
	}
	if in.AppTLS != nil {
		c.appStart, c.appEnd, c.appTimed = in.AppTLS[0], in.AppTLS[1], true
	}
	c.appCurve = in.AppCurve
	r.Body = c.reqBody
	// The call's context, made once: it ignores the app leaving, ends on
	// cancel or when a stop cuts what is still open, and carries the
	// vendor timeout and the timing hooks, so the request is copied only
	// once, by the forwarder (Peter, 2026-11-09).
	ctx, cancel := context.WithCancel(context.WithoutCancel(r.Context()))
	defer cancel()
	c.cancel = cancel
	defer h.CutOpenConnections.AfterFire(c.cutVendor)()
	ctx = egress.WithDeadline(ctx, h.Clock.Now().Add(c.timeout))
	ctx = httptrace.WithClientTrace(ctx, c.clientTrace())
	defer c.finish()
	app := &toApp{ResponseWriter: w, appLeft: r.Context().Done(), switched: c.Switched, flushed: c.flushed}
	c.app = app
	if err := h.Forward.Forward(ctx, app, r, c); err != nil {
		c.fail(app, err)
	}
	_ = http.NewResponseController(app).Flush()
}

// logContext carries the call's names, for the work that starts from its
// bodies passing, such as its checks and its record, which gets no
// context of its own. The call's fields are where its names live; no
// context is kept in a struct (program decision 9, Peter, 2026-12-08,
// Q32).
func (c *call) logContext() context.Context {
	return callNames(context.Background(), c.ingress, c.id, c.cfg)
}

// callNames is ctx carrying a call's names for its log lines: its
// ingress, when known, and its integration ID as its record has it, the
// not-passed entry's name when the call has none. Never anything of its
// bodies. Each ingress adds them once, where it first knows them.
func callNames(ctx context.Context, ingress, id string, cfg *config.Config) context.Context {
	var names []any
	if ingress != "" {
		names = append(names, "ingress", ingress)
	}
	return logctx.With(ctx, append(names, "integration", cmp.Or(id, cfg.Integration(id).Name))...)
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
		writeTrace(c.tracing.Format, out.Header, c.trace.WithSpanID(c.vendorSpan))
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

// Switched passes on that the app has the 101 (see Switcher).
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

// whenGone runs f once the app has gone, unless stop comes first. It
// runs f at once when the app has gone already.
func (a *toApp) whenGone(f func()) (stop func()) {
	done := make(chan struct{})
	// uncaught: it only waits for the app to leave or for stop, then calls f.
	go func() {
		select {
		case <-a.appLeft:
			f()
		case <-done:
		}
	}()
	return sync.OnceFunc(func() { close(done) })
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

// vendorScheme is http or https for the vendor call. TLS origination and
// HTTP/2 from the app always mean https. A Host header call names no
// scheme: it goes out over https, unless its api turned TLS origination off.
func vendorScheme(r *http.Request, target *url.URL, api *config.API, settings proxyconfig.Settings) string {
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

// traceOf is a call's trace context: the app's trace id and flags, or a new
// trace id, sampled, when the app sent none the proxy can read, and a new
// span id for the proxy's call span. It comes with the app's span id, the
// call span's parent, not valid when there is none, and with the
// integration's trace settings.
func traceOf(integration *config.Integration, header http.Header, start time.Time) (trace.SpanContext, trace.SpanID, proxyconfig.Trace) {
	settings := integration.Trace
	app, ok := readTrace(settings.Format, header)
	traceID, flags, parent := app.TraceID(), app.TraceFlags(), app.SpanID()
	if !ok {
		traceID, flags, parent = newTraceID(settings.Format, start), trace.FlagsSampled, trace.SpanID{}
	}
	return trace.NewSpanContext(trace.SpanContextConfig{
		TraceID:    traceID,
		SpanID:     newSpanID(),
		TraceFlags: flags,
	}), parent, settings
}

// call is one call through the proxy, from the app's request to the record.
type call struct {
	h *Services
	// cfg is the config in use as the call started, and id the ID it came
	// with. owner is whose it is, as far as the proxy knows: use known and
	// settled. bodiesLetGo says its bodies took too much memory while it
	// waited to hear that.
	cfg         *config.Config
	id          string
	owner       atomic.Pointer[owner]
	settling    sync.Once
	bodiesLetGo bool
	start       time.Time
	ingress     string
	// process are the attributes of the program that made the call, when
	// the ingress knows it.
	process []attribute.KeyValue
	// trace is the call's trace context, which its record carries; its
	// span id is the call span's. parent is the app's span, the call
	// span's parent, and vendorSpan the id of the vendor call's span.
	trace      trace.SpanContext
	parent     trace.SpanID
	vendorSpan trace.SpanID
	// tracing says whether and how the call's trace context goes on to
	// the vendor.
	tracing proxyconfig.Trace
	// target is the vendor address the app named.
	target  *url.URL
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
	// appCurve is the key exchange of the app's TLS; 0 without TLS.
	appCurve tls.CurveID
	// transport makes the vendor call.
	transport *http.Transport
	cancel    context.CancelFunc
	app       *toApp

	reqBody  *tap.Tap
	respBody *tap.Tap
	timedOut atomic.Bool
	// session is the WebSocket that follows a 101, if the vendor
	// switched to one.
	session *session
	// stream is the streamed response whose stream items the spec describes, if the
	// vendor sent one.
	stream *responseStream
	// reqCheck and responseCheck check each side against the spec as soon as
	// it is whole.
	reqCheck      *checks.Check
	responseCheck *checks.Check

	mu sync.Mutex
	// vendorCut says the proxy cut the call to the vendor itself before
	// the vendor ended its stream whole: the vendor was silent too long, a
	// stop cut it, or an HTTP/2 app left. Such a stream is never whole,
	// even when the vendor's end of the answer still comes in after the
	// cut (Peter, 2026-12-20, Q3 of the fuzz failures thread).
	vendorCut bool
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
	vendor *evidence.CertificateChain
	// vendorCurve is the key exchange of TLS with the vendor, known with
	// vendor.
	vendorCurve tls.CurveID
	looked      string
	resp        *http.Response
	status      int
	errorType   string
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

// phases are the phases of the vendor connection, in the order of
// record.Timing.Phases and record.PhaseSteps.
func phases() [3]phase { return [3]phase{phaseDNS, phaseConnect, phaseTLS} }

// RoundTrip makes the vendor call. It waits for the vendor's answer up to
// vendorTimeout; the app giving up does not stop it.
func (c *call) RoundTrip(req *http.Request) (*http.Response, error) {
	c.rewrite(req)
	c.mark(func() {
		c.vendorIn = c.h.Clock.Now()
		c.times = map[phase][2]time.Time{}
	})
	timer := c.h.Clock.AfterFunc(c.timeout, func() {
		c.timedOut.Store(true)
		c.cutVendor()
	})
	resp, err := c.transport.RoundTrip(req)
	timer.Stop()
	if err != nil {
		return nil, err
	}
	toVendor, upgrade := resp.Body.(io.Writer)
	upgrade = upgrade && resp.StatusCode == http.StatusSwitchingProtocols
	body := resp.Body
	o := c.known()
	itemSchema := o.itemSchema(resp)
	switch {
	case upgrade:
		// What follows a 101 is the session's, not the call's: the call's
		// response has no body, and ends here (Peter, 2026-11-18).
		c.session = c.newSession(o, resp, toVendor)
		body = http.NoBody
	case itemSchema != nil:
		// What follows the headers is the stream's, not the call's: the
		// call's response has no body, and the stream reads its bytes as
		// stream items (Peter, 2026-11-21, M2).
		// The lock, as a cut from a timer reads the stream (cutVendor).
		stream := c.newStream(o, itemSchema, resp.Header, resp.Body)
		c.mark(func() { c.stream = stream })
		c.app.headersFirst = true
		body = http.NoBody
	}
	c.respBody = &tap.Tap{
		ReadCloser: body,
		MAC:        c.h.bodyHash("response", c.trace),
		Saver:      tap.BodySaver{Limit: saved(o.integration), Expect: resp.ContentLength},
		Copy:       &tap.BodyKeeper{Limit: o.plan.keepResponse, Pool: &c.h.Bodies, Expect: resp.ContentLength},
		Done: func() {
			out := c.h.Clock.Now()
			c.mark(func() { c.vendorOut = out })
			c.checkResponse(o, out, resp)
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
		GotFirstResponseByte: func() { c.mark(func() { c.firstByte = c.h.Clock.Now() }) },
	}
}

// itemSchema is the item schema of a response whose spec gives one for it;
// nil for any other. A spec that names its action in the body finds its
// route only in the request's check, so its responses are not read as stream items.
func (o *owner) itemSchema(resp *http.Response) *spec.ItemSchema {
	if o.api == nil || o.plan.routeInBody {
		return nil
	}
	return o.api.Spec.ItemSchema(o.route, resp.StatusCode, resp.Header)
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
	return c.h.Clock.AfterFunc(c.timeout, c.cutVendor).Stop
}

// cutVendor cuts the call to the vendor, and notes that the proxy did,
// unless the vendor had already ended its stream whole: a cut that comes
// after the end, as when an HTTP/2 app's context ends once the handler
// returns, cuts nothing (from the code review).
func (c *call) cutVendor() {
	c.mark(func() { c.vendorCut = c.vendorCut || c.stream == nil || !c.stream.endedWhole })
	c.cancel()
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
			c.times[p] = [2]time.Time{c.h.Clock.Now()}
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
		t[1] = c.h.Clock.Now()
		c.times[p] = t
	})
}

func (c *call) gotConn(info httptrace.GotConnInfo) {
	// The vendor's chain is found before the call's lock is taken: the
	// first call on a certificate builds it. A client's handshake always
	// has a certificate.
	var vendor *evidence.CertificateChain
	var curve tls.CurveID
	if secure, ok := info.Conn.(*tls.Conn); ok {
		state := secure.ConnectionState()
		vendor, curve = c.h.Chains.Of(state.PeerCertificates), state.CurveID
	}
	c.mark(func() {
		c.phase = phaseResponse
		c.connected = true
		c.gotAt = c.h.Clock.Now()
		c.reused = info.Reused
		if info.Reused {
			// A lookup or connect already started was for a connection
			// this call doesn't use.
			c.times = map[phase][2]time.Time{}
			c.looked = ""
		}
		c.peer, _, _ = net.SplitHostPort(info.Conn.RemoteAddr().String())
		c.vendor, c.vendorCurve = vendor, curve
	})
}

// wroteRequest notes when the call was fully sent. A call that broke off
// while it was sent was never fully sent.
func (c *call) wroteRequest(info httptrace.WroteRequestInfo) {
	if info.Err == nil {
		wrote := c.h.Clock.Now()
		c.mark(func() { c.wrote = wrote })
		c.checkRequest(c.owner.Load(), wrote)
	}
}

// fail answers the app when the proxy could not get a response from the
// vendor, with the RFC 9209 error name in Proxy-Status.
func (c *call) fail(w http.ResponseWriter, err error) {
	c.mu.Lock()
	status, name := classify(c.phase, c.timedOut.Load(), err)
	c.status, c.errorType = status, name
	c.vendorOut = c.h.Clock.Now()
	// A call refused before the vendor call started, such as one asking
	// to switch to a protocol with a broken name, starts it as it fails.
	c.vendorIn = cmp.Or(c.vendorIn, c.vendorOut)
	if !errors.Is(err, egress.ErrProhibited) {
		c.failedStep = c.step()
	}
	c.mu.Unlock()
	w.Header().Set("Proxy-Status", "hotline; error="+name)
	w.WriteHeader(status)
}

// step is the name of the step the call is in.
func (c *call) step() string {
	for i, p := range phases() {
		if c.phase == p {
			return record.PhaseSteps()[i]
		}
	}
	if c.wrote.IsZero() {
		return record.StepSend
	}
	// No response came, or the proxy would not be here.
	return record.StepWait
}

func classify(p phase, timedOut bool, err error) (int, string) {
	switch {
	case errors.Is(err, egress.ErrProhibited):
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
	case p == phaseTLS && egress.IsCertificateError(err):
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
	*tap.Tap
	io.Writer
}

// requestCopy is how the request body is kept for its check: part by part
// for a multipart body whose spec says so (Peter, 2026-11-24, M4), whole
// otherwise.
func (c *call) requestCopy(o *owner) tap.BodyCopy {
	if parts := c.partReader(o); parts != nil {
		return parts
	}
	return &tap.BodyKeeper{Limit: o.plan.keepRequest, Pool: &c.h.Bodies, Expect: c.in.ContentLength}
}

// partReader reads the request body part by part, when it is a multipart
// body whose spec says so; nil otherwise.
func (c *call) partReader(o *owner) tap.BodyCopy {
	contentType := c.in.Header.Get("Content-Type")
	if o.api == nil || o.plan.keepRequest == 0 || o.plan.routeInBody {
		return nil
	}
	isFile, ok := o.api.Spec.ReadAsFormParts(o.route, contentType)
	if !ok {
		return nil
	}
	return tap.NewPartReader(contentType, isFile, o.plan.keepRequest, &c.h.Bodies)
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
		response:    api.Checks.Any(proxyconfig.ResponseParts),
	}
	p.request = p.routeInBody || api.Checks.Any(proxyconfig.RequestParts)
	if p.routeInBody || api.Checks.Has(proxyconfig.PartBody) {
		p.keepRequest = tap.KeptBody
	}
	if api.Checks.Has(proxyconfig.PartResponseBody) {
		p.keepResponse = tap.KeptBody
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
func (h *Services) bodyHash(side string, sc trace.SpanContext) tap.Hash {
	return h.Hashes.Body(side, sc.TraceID(), sc.SpanID())
}
