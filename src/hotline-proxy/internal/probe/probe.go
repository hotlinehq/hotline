package probe

import (
	"cmp"
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	proxyconfig "hotline-proxy-config"
	"io"
	"net"
	"net/netip"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"go.opentelemetry.io/otel/attribute"
	semconv "go.opentelemetry.io/otel/semconv/v1.43.0"
	"go.opentelemetry.io/otel/trace"

	"hotline-proxy/internal/clock"
	"hotline-proxy/internal/config"
	"hotline-proxy/internal/evidence"
	"hotline-proxy/internal/logctx"
	"hotline-proxy/internal/panics"
)

// A probe is a check of a vendor endpoint, its host and port, after calls
// to it failed to connect: it finds out which side of the connection the
// problem is on, and sends the answer as one record and one trace
// (docs/decisions/probe.md). Every integration calling the endpoint shares
// its probes, and they back off while the failures go on, so a vendor
// behind a firewall is not hammered (Peter, 2026-11-21).

// Network is what a probe needs of the network: look up a name and open
// one connection. It is not the dialer calls use, with its tries and trace
// phases: a probe asks one plain question at a time (Peter, 2026-12-07).
type Network interface {
	LookupNetIP(ctx context.Context, network, host string) ([]netip.Addr, error)
	DialContext(ctx context.Context, network, address string) (net.Conn, error)
}

// Recorder records what a probe found, as the notary does, and gives the
// record's hash.
type Recorder interface {
	Record(ctx context.Context, cfg *config.Config, chain string, call evidence.Call, vendor *evidence.CertificateChain) string
}

// probeWorkers is how many probes run at once. A probe waits for a free
// worker, so many failing vendors never make many probes at once.
const probeWorkers = 2

// Probes keeps the probe schedule of every endpoint whose calls fail to
// connect, and runs the Probes on a fixed pool of workers, apart from the
// calls.
type Probes struct {
	clock clock.Clock
	// network looks up names and opens connections for the probe alone: a
	// plain resolver and dialer, not the one calls use (Peter, 2026-12-07).
	network Network
	// isInternal says whether an IP is internal, by the same list calls
	// are held to.
	isInternal func(netip.Addr) bool
	// packets sends the packets of the path trace.
	packets PacketSender
	roots   *x509.CertPool
	// config is the config in use now, for each endpoint's settings.
	config   func() *config.Config
	recorder Recorder

	// scheduled counts the schedules, so a call that did not fail skips
	// the lock while no endpoint has one: the lock was 6 percent of the
	// time calls waited on locks in the load test (2026-12-20).
	scheduled atomic.Int64

	mu        sync.Mutex
	schedules map[string]*probeSchedule
	// dueJobs are the probes due, in the order they became due, each
	// endpoint at most once, and jobAdded wakes a worker when one is added or
	// the probes stop.
	dueJobs  []probeJob
	jobAdded *sync.Cond
	stopped  bool
	// cancel ends the probes still running, when a stop runs out of time.
	cancel  context.CancelFunc
	workers sync.WaitGroup
}

// probeSchedule is one vendor endpoint's probe schedule. It exists from the
// first failed call until a call connects, or no call fails for a while.
type probeSchedule struct {
	key    string
	target target
	// running says a probe is waiting for a worker or running.
	running bool
	// failedMeanwhile says a call failed while a probe ran or before the next was
	// due, so the next probe starts once it is due. causeSpan is the last
	// failed call's span, which the probe links to.
	failedMeanwhile bool
	causeSpan       trace.SpanContext
	// nextWait is how long after the next probe starts the one after it may
	// start; zero before the first.
	nextWait    time.Duration
	dueAt       time.Time
	dueTimer    clock.Timer
	lastFailure time.Time
	quietTimer  clock.Timer
	// latestProbe is the latest probe that finished, which call records point
	// to; nil until one has.
	latestProbe *Link
}

// target is what a probe needs to know about the endpoint, from the
// call that failed.
type target struct {
	Host string
	Port string
	// TLS says calls go over https, so the probe checks TLS too.
	TLS bool
	// AllowInternal says the api lets calls reach internal IPs, so the
	// probe may too.
	AllowInternal bool
}

// probeJob is a probe waiting for a worker.
type probeJob struct {
	e         *probeSchedule
	causeSpan trace.SpanContext
}

// Link is what a call record carries of the latest probe of its
// endpoint (Peter, 2026-11-22).
type Link struct {
	recordHash string
	traceID    trace.TraceID
	side       string
	verdict    string
	ended      time.Time
}

// outcome is what a call's record tells the probes.
type outcome int

const (
	// failedToConnect is a call that could not reach its vendor: DNS, the
	// TCP connect or TLS failed.
	failedToConnect outcome = iota
	// connected is a call that reached its vendor, whatever it answered.
	connected
	// neverTried is a call that never tried, such as one to an internal
	// IP the proxy refused.
	neverTried
)

func New(c clock.Clock, network Network, packets PacketSender, roots *x509.CertPool, current func() *config.Config, recorder Recorder, isInternal func(netip.Addr) bool, catcher panics.Catcher) *Probes {
	ctx, cancel := context.WithCancel(context.Background())
	p := &Probes{
		clock: c, network: network, isInternal: isInternal, packets: packets, roots: roots, config: current, recorder: recorder,
		schedules: map[string]*probeSchedule{}, cancel: cancel,
	}
	p.jobAdded = sync.NewCond(&p.mu)
	p.workers.Add(probeWorkers)
	for range probeWorkers {
		// uncaught: the worker's loop reads nothing a vendor sent; each
		// probe it runs goes through the catcher, so a probe that panics ends alone.
		go func() {
			defer p.workers.Done()
			for job, found := p.nextJob(); found; job, found = p.nextJob() {
				// A probe that panicked, or that the stop cut, found
				// nothing; either way it ends here, so its endpoint may
				// run probes again.
				// Its lines, a caught panic among them, name the endpoint.
				var ended probeEnd
				probeCtx := logctx.With(ctx, "endpoint", job.e.key)
				catcher.Run(probeCtx, "probe", func() { ended = p.runProbe(probeCtx, job) })
				p.probeEnded(job.e, ended)
			}
		}()
	}
	return p
}

// nextJob waits for a due probe. Once the probes stop, the ones still due are
// handed out, then none.
func (p *Probes) nextJob() (probeJob, bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	for len(p.dueJobs) == 0 && !p.stopped {
		p.jobAdded.Wait()
	}
	if len(p.dueJobs) == 0 {
		return probeJob{}, false
	}
	job := p.dueJobs[0]
	p.dueJobs = p.dueJobs[1:]
	return job, true
}

// NoteCall is told how a call to endpoint, its vendor's host and port,
// went, and is what the call's record carries of the latest probe of that
// endpoint (Peter, 2026-11-22). tls says the call went over https, and
// allowInternal that its api lets it reach internal IPs, so a probe may
// too. errorType is the call's error, empty when it did not fail, and peer
// the IP it connected to, empty when it connected to none. cause is the
// call's span, which a probe it makes due links to. It takes plain values,
// so the proxy's calls know the probes only through the one method they
// need (Peter, 2026-12-07, Q14).
func (p *Probes) NoteCall(endpoint string, tls, allowInternal bool, errorType, peer string, cause trace.SpanContext) []attribute.KeyValue {
	host, port, _ := net.SplitHostPort(endpoint)
	how := neverTried
	switch {
	case connectFailure(errorType):
		how = failedToConnect
	case peer != "":
		how = connected
	}
	link := p.note(target{Host: host, Port: port, TLS: tls, AllowInternal: allowInternal}, how, cause)
	return linkAttrs(nil, link, errorType != "")
}

// note tells the probes how a call to an endpoint went, from its record,
// and gives back the latest probe of that endpoint for the record to carry,
// or nil when there is none. A failed connection starts a probe, at once or
// once the next is due; a call that connected ends the endpoint's
// schedule.
func (p *Probes) note(t target, how outcome, cause trace.SpanContext) *Link {
	if how != failedToConnect && p.scheduled.Load() == 0 {
		return nil
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	key := net.JoinHostPort(t.Host, t.Port)
	e := p.schedules[key]
	var latest *Link
	if e != nil {
		latest = e.latestProbe
	}
	if how != failedToConnect {
		// A call that connected ends the schedule; one that never tried
		// leaves it as it is.
		if how == connected && e != nil {
			p.endSchedule(e)
		}
		return latest
	}
	settings := p.config().ProbeFor(t.Host)
	if !settings.Enabled {
		if e != nil {
			p.endSchedule(e)
		}
		return nil
	}
	if e == nil {
		e = &probeSchedule{key: key, dueTimer: noTimer{}}
		e.quietTimer = p.clock.AfterFunc(settings.QuietAfter, func() { p.quietCheck(e) })
		p.schedules[key] = e
		p.scheduled.Add(1)
	}
	// The newest call's settings: a reload may have changed them.
	e.target = t
	e.lastFailure, e.causeSpan = p.clock.Now(), cause
	if e.running || e.lastFailure.Before(e.dueAt) {
		e.failedMeanwhile = true
		return latest
	}
	p.queueProbe(e)
	return latest
}

// queueProbe hands a probe of e to the workers. It is called with p.mu held.
func (p *Probes) queueProbe(e *probeSchedule) {
	e.running, e.failedMeanwhile = true, false
	p.dueJobs = append(p.dueJobs, probeJob{e: e, causeSpan: e.causeSpan})
	p.jobAdded.Signal()
}

// endSchedule stops e's schedule: the next failure probes at once again. It is
// called with p.mu held.
func (p *Probes) endSchedule(e *probeSchedule) {
	e.dueTimer.Stop()
	e.quietTimer.Stop()
	delete(p.schedules, e.key)
	p.scheduled.Add(-1)
}

// noTimer is the wait of an endpoint with no probe due yet.
type noTimer struct{}

func (noTimer) Stop() bool { return false }

// stillScheduled says e is still the schedule of its endpoint, not one a
// connected call or a quiet spell ended. It is called with p.mu held.
func (p *Probes) stillScheduled(e *probeSchedule) bool {
	return !p.stopped && p.schedules[e.key] == e
}

// dueNow runs when e's next probe is due: it starts when a call failed
// since the last one. A schedule that ended has nothing due.
func (p *Probes) dueNow(e *probeSchedule) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.stillScheduled(e) && e.failedMeanwhile && !e.running {
		p.queueProbe(e)
	}
}

// quietCheck ends e's schedule once no call to it has failed for
// quietAfter, or waits again until then.
func (p *Probes) quietCheck(e *probeSchedule) {
	p.mu.Lock()
	defer p.mu.Unlock()
	left := e.lastFailure.Add(p.config().ProbeFor(e.target.Host).QuietAfter).Sub(p.clock.Now())
	switch {
	case !p.stillScheduled(e):
		// A schedule that ended has nothing to wait for.
	case left > 0:
		e.quietTimer = p.clock.AfterFunc(left, func() { p.quietCheck(e) })
	default:
		p.endSchedule(e)
	}
}

// probeEnd is what one probe found, for its schedule: nothing when the
// stop cut it or it panicked.
type probeEnd struct {
	link  *Link
	start time.Time
}

// runProbe probes one endpoint and records what it found.
func (p *Probes) runProbe(ctx context.Context, job probeJob) probeEnd {
	e := job.e
	p.mu.Lock()
	t := e.target
	p.mu.Unlock()
	cfg := p.config()
	settings := cfg.ProbeFor(t.Host)
	start := p.clock.Now()
	found := p.probe(ctx, t, settings)
	if ctx.Err() != nil {
		// The proxy stopped before the probe ended, so what it found
		// says nothing about the vendor.
		return probeEnd{}
	}
	end := p.clock.Now()
	f := found.recordAndTrace(t, start, end, job.causeSpan)
	f.Observed = end
	hash := p.recorder.Record(trace.ContextWithSpanContext(context.WithoutCancel(ctx), f.Trace), cfg, evidence.ProbeChain, f, nil)
	return probeEnd{start: start, link: &Link{recordHash: hash, traceID: f.Trace.TraceID(), side: found.side, verdict: found.verdict, ended: f.Spans[0].End}}
}

// probeEnded ends the probe of e's endpoint, in one step, so no new probe
// of it can start before this one is marked done. When it found something,
// it sets when the next probe may start: first after backoff.first, then
// after twice as long each time, up to backoff.longest (Peter, 2026-11-21).
func (p *Probes) probeEnded(e *probeSchedule, ended probeEnd) {
	p.mu.Lock()
	defer p.mu.Unlock()
	e.running = false
	if ended.link == nil || !p.stillScheduled(e) {
		return
	}
	e.latestProbe = ended.link
	// The waits of the config in use now: a reload applies from the next
	// wait. One that turned the probe off ends the schedule at the next
	// failure.
	settings := p.config().ProbeFor(e.target.Host)
	wait := cmp.Or(e.nextWait, settings.First)
	wait = min(wait, settings.Longest)
	e.nextWait = min(2*wait, settings.Longest)
	e.dueAt = ended.start.Add(wait)
	e.dueTimer = p.clock.AfterFunc(max(e.dueAt.Sub(p.clock.Now()), 0), func() { p.dueNow(e) })
}

// Stop ends every schedule and lets the probes already due finish, within
// the time ctx allows; those still running then are dropped.
func (p *Probes) Stop(ctx context.Context) {
	p.mu.Lock()
	for _, e := range p.schedules {
		p.endSchedule(e)
	}
	p.stopped = true
	p.jobAdded.Broadcast()
	p.mu.Unlock()
	done := make(chan struct{})
	// uncaught: it only waits for the workers.
	go func() {
		p.workers.Wait()
		close(done)
	}()
	select {
	case <-done:
	case <-ctx.Done():
		p.cancel()
		<-done
	}
	// The workers are gone; this frees the context they shared.
	p.cancel()
}

// The answers to a question.
const (
	answerYes        = "yes"
	answerNo         = "no"
	answerNotChecked = "not_checked"
)

// The sides of the connection a problem can be on (Peter, 2026-11-21).
const (
	sideOurs    = "our_side"
	sideBetween = "between"
	sideVendor  = "vendor_side"
	sideNone    = "none"
)

// question is one question a probe answers, as it answered it.
type question struct {
	id string
	// text is the question in plain words.
	text   string
	answer string
	// pointsTo is the side a "no" points to.
	pointsTo string
	evidence []string
	// start and end time the check that answered it; zero when it was not
	// asked.
	start time.Time
	end   time.Time
	// hops are the packets of the path trace that answered it, one span
	// each under the question's span.
	hops []hop
}

// probeFound is what one probe found: its questions, the side of the
// first "no", and the verdict.
type probeFound struct {
	questions [5]question
	side      string
	verdict   string
	// sentence is the verdict in plain words.
	sentence string
	// where names what the path trace found for the sentence: the last
	// router that answered, or the one that said no.
	where string
}

// probe asks the endpoint its questions, one after the other, each step
// waiting at most timeout by the proxy's clock: is the vendor's name right,
// does its port accept us, and does TLS work. It sends no HTTP request.
func (p *Probes) probe(ctx context.Context, t target, settings proxyconfig.Probe) probeFound {
	endpoint, timeout := net.JoinHostPort(t.Host, t.Port), settings.Timeout
	f := probeFound{questions: [5]question{
		{id: "name_resolves", text: "Is the vendor's name right?", pointsTo: sideOurs, answer: answerNotChecked},
		{id: "path_reaches_vendor", text: "Does the network path reach the vendor?", pointsTo: sideBetween, answer: answerNotChecked},
		{id: "host_up", text: "Is the vendor's machine up?", pointsTo: sideVendor, answer: answerNotChecked},
		{id: "port_accepts_us", text: "Does the vendor's port accept us?", pointsTo: sideVendor, answer: answerNotChecked},
		{id: "tls_works", text: "Does the encryption (TLS) work?", pointsTo: sideVendor, answer: answerNotChecked},
	}}
	name, path, host, port, encryption := &f.questions[0], &f.questions[1], &f.questions[2], &f.questions[3], &f.questions[4]
	port.evidence = []string{"not checked: the vendor's name did not resolve"}
	encryption.evidence, path.evidence, host.evidence = port.evidence, port.evidence, port.evidence

	ips, verdict := p.resolve(ctx, t, timeout, name)
	if verdict != "" {
		return f.withVerdict(verdict, endpoint)
	}
	encryption.evidence = []string{"not checked: the vendor's port did not accept us"}
	path.evidence = []string{"not checked: only a port that gives no answer, or cannot be reached, has its path traced"}
	host.evidence = path.evidence
	conn, verdict := p.connect(ctx, net.JoinHostPort(ips[0].String(), t.Port), timeout, port)
	if verdict == "no_answer" || verdict == "unreachable" {
		verdict = p.tracePath(ctx, ips[0], t.Port, settings, &f, verdict)
	}
	if verdict != "" {
		return f.withVerdict(verdict, endpoint)
	}
	defer func() { _ = conn.Close() }()
	if !t.TLS {
		encryption.evidence = []string{"not checked: calls to " + endpoint + " use plain HTTP"}
		return f.withVerdict("reachable_now", endpoint)
	}
	return f.withVerdict(p.handshake(ctx, conn, t.Host, timeout, encryption), endpoint)
}

// resolve answers name_resolves: it looks up the host as a call does, and
// keeps only the addresses a call may use. It gives the verdict when the
// answer is no.
func (p *Probes) resolve(ctx context.Context, t target, timeout time.Duration, q *question) ([]netip.Addr, string) {
	if ip, err := netip.ParseAddr(t.Host); err == nil {
		q.answer, q.evidence = answerYes, []string{t.Host + " is an IP address, so there is no name to look up"}
		return []netip.Addr{ip}, ""
	}
	ctx, _, done := p.stepContext(ctx, timeout)
	q.start = p.clock.Now()
	ips, err := p.network.LookupNetIP(ctx, "ip", t.Host)
	q.end = p.clock.Now()
	done()
	var dnsErr *net.DNSError
	switch {
	case errors.As(err, &dnsErr) && dnsErr.IsNotFound:
		q.answer, q.evidence = answerNo, []string{"the name " + t.Host + " does not exist: " + err.Error()}
		return nil, "dns_name_not_found"
	case err != nil:
		q.answer, q.evidence = answerNo, []string{"the lookup of " + t.Host + " failed: " + err.Error()}
		return nil, "dns_failed"
	}
	if !t.AllowInternal {
		ips = slices.DeleteFunc(ips, p.isInternal)
	}
	if len(ips) == 0 {
		q.answer, q.evidence = answerNo, []string{t.Host + " resolves only to internal IPs, which its calls may not reach"}
		return nil, "dns_failed"
	}
	shown := make([]string, len(ips))
	for i, ip := range ips {
		shown[i] = ip.String()
	}
	q.answer, q.evidence = answerYes, []string{t.Host + " is " + strings.Join(shown, ", ")}
	return ips, ""
}

// connect answers port_accepts_us with one TCP connect to the vendor's
// first address. A refusal points to the vendor; silence, or a network
// that has no way there, points between, as only the path probes of a
// later slice can tell where it stops.
func (p *Probes) connect(ctx context.Context, address string, timeout time.Duration, q *question) (net.Conn, string) {
	ctx, timedOut, done := p.stepContext(ctx, timeout)
	defer done()
	q.start = p.clock.Now()
	conn, err := p.network.DialContext(ctx, "tcp", address)
	q.end = p.clock.Now()
	took := q.end.Sub(q.start)
	switch {
	case err == nil:
		q.answer, q.evidence = answerYes, []string{address + " accepted the connection in " + millis(took)}
		return conn, ""
	case timedOut():
		q.answer, q.pointsTo = answerNo, sideBetween
		q.evidence = []string{fmt.Sprintf("%s sent no answer within %s: something drops our packets", address, timeout)}
		return nil, "no_answer"
	case errors.Is(err, syscall.ECONNREFUSED):
		q.answer = answerNo
		q.evidence = []string{address + " answered with a reset in " + millis(took) + ": it refused the connection"}
		return nil, "refused_by_vendor"
	}
	q.answer, q.pointsTo = answerNo, sideBetween
	q.evidence = []string{address + " could not be reached: " + err.Error()}
	return nil, "unreachable"
}

// handshake answers tls_works with one TLS handshake, checked as a call's
// is, with the call's host name.
func (p *Probes) handshake(ctx context.Context, conn net.Conn, host string, timeout time.Duration, q *question) string {
	ctx, timedOut, done := p.stepContext(ctx, timeout)
	defer done()
	client := tls.Client(conn, &tls.Config{ServerName: host, RootCAs: p.roots, MinVersion: proxyconfig.MinTLSVersion, CurvePreferences: proxyconfig.CurvesWithP384()})
	q.start = p.clock.Now()
	err := client.HandshakeContext(ctx)
	q.end = p.clock.Now()
	switch {
	case err == nil:
		state := client.ConnectionState()
		q.answer = answerYes
		q.evidence = []string{fmt.Sprintf("%s with %s, its certificate valid until %s", tls.VersionName(state.Version), host,
			state.PeerCertificates[0].NotAfter.UTC().Format(time.RFC3339))}
		return "reachable_now"
	case timedOut():
		q.answer, q.evidence = answerNo, []string{fmt.Sprintf("TLS with %s got no answer within %s", host, timeout)}
		return "tls_failed"
	case errors.As(err, new(*tls.CertificateVerificationError)):
		q.answer, q.evidence = answerNo, []string{"the certificate of " + host + " failed the check: " + err.Error()}
		return "tls_certificate_failed"
	case errors.Is(err, io.EOF) || errors.Is(err, syscall.ECONNRESET):
		q.answer, q.evidence = answerNo, []string{"the vendor closed the connection as TLS started: " + err.Error()}
		return "tls_cut_by_vendor"
	}
	q.answer, q.evidence = answerNo, []string{"TLS with " + host + " failed: " + err.Error()}
	return "tls_failed"
}

// stepContext is the context of one step of a probe, which ends after timeout by
// the proxy's clock. timedOut says whether it did; done ends the wait.
func (p *Probes) stepContext(ctx context.Context, timeout time.Duration) (context.Context, func() bool, func()) {
	ctx, cancel := context.WithCancel(ctx)
	var mu sync.Mutex
	over := false
	timer := p.clock.AfterFunc(timeout, func() {
		mu.Lock()
		over = true
		mu.Unlock()
		cancel()
	})
	timedOut := func() bool {
		mu.Lock()
		defer mu.Unlock()
		return over
	}
	return ctx, timedOut, func() {
		timer.Stop()
		cancel()
	}
}

// millis is a short time in milliseconds, as people read it.
func millis(d time.Duration) string {
	return strconv.FormatFloat(float64(d.Microseconds())/1000, 'f', 1, 64) + " ms"
}

// withVerdict sets the side from the first "no", and the verdict and its
// sentence.
func (f probeFound) withVerdict(verdict, endpoint string) probeFound {
	f.side, f.verdict = sideNone, verdict
	for _, q := range f.questions {
		if q.answer == answerNo {
			f.side = q.pointsTo
			break
		}
	}
	f.sentence = verdictSentence(verdict, endpoint, f.where)
	return f
}

// verdictSentence is a verdict in one plain sentence. where names what the
// path trace found, when it ran.
func verdictSentence(verdict, endpoint, where string) string {
	host, _, _ := net.SplitHostPort(endpoint)
	switch verdict {
	case "dns_name_not_found":
		return "The name " + host + " does not exist in DNS: check the vendor's host name on our side."
	case "dns_failed":
		return "The DNS lookup of " + host + " failed: check our DNS resolver."
	case "refused_by_vendor":
		return endpoint + " refused the connection: the vendor's server or firewall turned us away."
	case "no_answer":
		return endpoint + " did not answer: a firewall between us, or the vendor's, may drop our packets."
	case "unreachable":
		if where != "" {
			return where + " reports that " + endpoint + " cannot be reached: a router on the way has no route there."
		}
		return endpoint + " could not be reached: the network has no way there."
	case "silent_drop_at_vendor":
		return endpoint + " gives no answer, yet the vendor's machine answers other packets: a firewall at the vendor most likely drops our IP."
	case "silent_drop":
		return endpoint + " gives no answer, and the path goes quiet " + where + ": most likely a firewall at the vendor's edge, or a router before it, drops our packets."
	case "path_stops_on_our_side":
		return "Our packets to " + endpoint + " stop after " + where + ", one of our own addresses: check our firewall and routing."
	case "rejected_by_firewall":
		return "A firewall at " + where + " answered " + endpoint + " with \"administratively prohibited\": it turns us away."
	case "tls_cut_by_vendor":
		return endpoint + " took the connection but closed it as TLS started: the vendor's side ended it."
	case "tls_certificate_failed":
		return endpoint + " showed a certificate that failed the check: the vendor's certificate is wrong for us."
	case "tls_failed":
		return endpoint + " took the connection but TLS failed: the vendor's side does not speak TLS as we do."
	}
	return endpoint + " can be reached now: the failure has passed."
}

// recordAndTrace is the probe's record and trace: a root span "probe", linked
// to the failed call that made the probe due, and under it one span for
// each question asked.
func (f probeFound) recordAndTrace(t target, start, end time.Time, cause trace.SpanContext) evidence.Call {
	port, _ := strconv.Atoi(t.Port)
	sc := trace.NewSpanContext(trace.SpanContextConfig{
		TraceID: newTraceID(), SpanID: newSpanID(), TraceFlags: trace.FlagsSampled,
	})
	about := []attribute.KeyValue{
		semconv.ServerAddress(t.Host),
		semconv.ServerPort(port),
		attribute.String("hotline.probe.side", f.side),
		attribute.String("hotline.probe.verdict", f.verdict),
	}
	// Room for the record id and the ledger's four attributes too.
	attrs := make([]attribute.KeyValue, 0, len(about)+2*len(f.questions)+5)
	attrs = append(attrs, about...)
	root := evidence.Span{
		ID: sc.SpanID(), Name: "probe", Kind: trace.SpanKindInternal, Start: start, End: end,
		Status: evidence.StatusError, Attrs: about,
	}
	if f.side == sideNone {
		root.Status = evidence.StatusOK
	}
	if cause.IsValid() {
		root.Links = []trace.SpanContext{cause}
	}
	spans := []evidence.Span{root}
	for _, q := range f.questions {
		prefix := "hotline.probe." + q.id
		attrs = append(attrs, attribute.String(prefix+".answer", q.answer), attribute.StringSlice(prefix+".evidence", q.evidence))
		if q.start.IsZero() {
			continue
		}
		pointsTo := sideNone
		if q.answer == answerNo {
			pointsTo = q.pointsTo
		}
		id := newSpanID()
		spans = append(spans, evidence.Span{
			ID: id, Parent: root.ID, Name: q.id, Kind: trace.SpanKindInternal,
			Start: q.start, End: q.end, Status: questionStatus(q.answer),
			Attrs: []attribute.KeyValue{
				attribute.String("hotline.probe.question", q.text),
				attribute.String("hotline.probe.answer", q.answer),
				attribute.String("hotline.probe.points_to", pointsTo),
				attribute.StringSlice("hotline.probe.evidence", q.evidence),
			},
		})
		for _, h := range q.hops {
			spans = append(spans, h.span(id))
		}
	}
	return evidence.Call{
		Event: evidence.ProbeEvent, Trace: sc, At: start,
		Attrs: attrs, Body: f.sentence, Spans: spans,
	}
}

// questionStatus is a question's span status: ok for yes, error for no.
func questionStatus(answer string) evidence.Status {
	if answer == answerYes {
		return evidence.StatusOK
	}
	return evidence.StatusError
}

// linkAttrs are what a call record carries of the latest probe of its
// endpoint: its record's hash and its trace id, and for a failed call also
// what it found and when (Peter, 2026-11-22).
func linkAttrs(attrs []attribute.KeyValue, link *Link, failed bool) []attribute.KeyValue {
	if link == nil {
		return attrs
	}
	attrs = append(attrs,
		attribute.String("hotline.probe.record_hash", link.recordHash),
		attribute.String("hotline.probe.trace_id", link.traceID.String()))
	if failed {
		attrs = append(attrs,
			attribute.String("hotline.probe.side", link.side),
			attribute.String("hotline.probe.verdict", link.verdict),
			attribute.String("hotline.probe.time", link.ended.UTC().Format(time.RFC3339Nano)))
	}
	return attrs
}

// connectFailure says the error type is of a call that could not connect
// to its vendor, which makes a probe due. A call the proxy refused by
// its own rule, or whose connection worked, makes none.
func connectFailure(errorType string) bool {
	switch errorType {
	case "dns_error", "dns_timeout", "connection_refused", "connection_timeout",
		"destination_unavailable", "tls_certificate_error", "tls_protocol_error":
		return true
	}
	return false
}
