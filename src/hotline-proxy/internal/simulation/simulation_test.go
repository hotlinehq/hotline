// Package simulation_test runs the real proxy, a fake vendor and a fake
// collector on in-memory networks with a fake clock (testing/synctest), so
// a seed picks the network's faults, the calls and how the vendor
// misbehaves with each, and each run takes milliseconds (simulation
// requirements, Peter, 2026-12-14).
package simulation_test

import (
	"bytes"
	"context"
	"encoding/hex"
	"errors"
	"fmt"
	"log/slog"
	mathrand "math/rand/v2"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"hotline-proxy/internal/fuzzlog"
	"hotline-proxy/internal/ledger"
	"hotline-proxy/internal/proxy"

	"github.com/jpgomesr/netchaos"
)

// TestMain keeps each fuzz worker's output in a file, so a crash says why
// (internal/fuzzlog). It does nothing outside a fuzz worker.
func TestMain(m *testing.M) {
	fuzzlog.Capture()
	os.Exit(m.Run())
}

// recordWait is how long, in the bubble's time, a call's record may take
// to reach the collector after the call ends (rule 3).
const recordWait = 2 * time.Second

// retryEvery is the longest the proxy waits before it tries a collector
// again (otel-export: "then at most every 5 seconds").
const retryEvery = 5 * time.Second

// FuzzSimulation runs one simulated world per seed and checks the five
// rules that must always hold.
func FuzzSimulation(f *testing.F) {
	fixed := newFixtures(f)
	for seed := range uint64(8) {
		f.Add(seed)
	}
	// The vendor stalled a stream past vendorTimeout, and ended its answer
	// cleanly as the proxy cut it; when that end came in before the cut,
	// the stream was recorded whole (found 2026-12-19; it fails about 1 run
	// in 600, only when goroutines race).
	f.Add(uint64(318))
	f.Fuzz(func(t *testing.T, seed uint64) {
		synctest.Test(t, func(t *testing.T) { run(t, fixed, seed) })
	})
}

func run(t *testing.T, fixed *fixtures, seed uint64) {
	sut := forSeed(t, fixed, seed)
	defer sut.close()

	records := sut.sendTheSeedsCalls()
	for _, c := range sut.calls {
		mine := recordsOf(records, c.id)
		if len(mine) == 0 && !sut.mayHaveNoRecord(c) {
			sut.fail("rule 3: call %s has no record", c.id)
		}
		if len(mine) > 1 {
			sut.fail("rule 3: call %s has %d records, want 1", c.id, len(mine))
		}
		if len(mine) == 0 {
			continue
		}
		if findings := mine[0].attrs["hotline.schema.request.errors"]; findings != nil {
			sut.fail("rule 1: valid call %s got request findings %v", c.id, findings)
		}
		if wrong := sut.bytesMismatch(c, mine[0]); wrong != "" {
			sut.fail("rule 2: call %s: %s", c.id, wrong)
		}
	}
	if strays := sut.recordsOfNoCall(records); len(strays) > 0 {
		sut.fail("rule 3: %d records belong to no call", len(strays))
	}
	if err := sut.stopError(); err != nil {
		sut.fail("rule 3: the stop did not end in its time: %v", err)
	}
	if sut.stopped() {
		if line := sut.panicLine(); line != "" {
			sut.fail("rule 5: %s", line)
		}
		return
	}

	got, records := sut.sendANormalCall()
	if got.err != nil || got.status != 201 {
		sut.fail("rule 4: a normal call after the bad ones got status %d, error %v", got.status, got.err)
	}
	if len(records) != 1 {
		sut.fail("rule 3: the normal call has %d records, want 1", len(records))
	}
	if line := sut.panicLine(); line != "" {
		sut.fail("rule 5: %s", line)
	}
}

// recordsOf are the records of the call with this id, which is "" for
// records of no call the simulation made.
func recordsOf(records []record, id string) []record {
	var mine []record
	for _, r := range records {
		if r.requestID() == id {
			mine = append(mine, r)
		}
	}
	return mine
}

// requestMismatch says how a record's request side breaks rule 2, or
// nothing when it keeps it. It counts the bytes sent to the vendor: all
// of the app's body when the vendor read it all, and otherwise at least
// what the vendor read and at most what the app sent.
func requestMismatch(r record, c call, vendor taken) string {
	vendorRead, vendorReadAll := vendor.bytes, vendor.whole
	sent, _ := r.attrs["http.request.body.size"].(int64)
	switch {
	case vendorReadAll:
		if int(sent) != len(c.body) {
			return fmt.Sprintf("http.request.body.size is %d, the vendor read the whole body of %d bytes", sent, len(c.body))
		}
		if want := bodyHash("request", r, c.body); r.attrs["hotline.request.body.hash"] != want {
			return fmt.Sprintf("hotline.request.body.hash is %v, want %s", r.attrs["hotline.request.body.hash"], want)
		}
	case int(sent) < vendorRead || int(sent) > len(c.body):
		return fmt.Sprintf("http.request.body.size is %d, the vendor read %d and the app sent %d", sent, vendorRead, len(c.body))
	}
	return ""
}

// responseMismatch says how a record's response side breaks rule 2, or
// nothing when it keeps it: it counts the bytes the app got, when it got
// a whole answer that was not streamed. A stream's bytes are its stream
// record's (streamMismatch).
func responseMismatch(r record, got answer) string {
	if got.err != nil {
		return ""
	}
	received, _ := r.attrs["http.response.body.size"].(int64)
	if int(received) != len(got.body) {
		return fmt.Sprintf("http.response.body.size is %d, the app got %d bytes", received, len(got.body))
	}
	if want := bodyHash("response", r, got.body); r.attrs["hotline.response.body.hash"] != want {
		return fmt.Sprintf("hotline.response.body.hash is %v, want %s", r.attrs["hotline.response.body.hash"], want)
	}
	return ""
}

// streamMismatch says how a stream record and its item records break rule
// 2, or nothing when they keep it. A stream the app got whole ends
// complete, and its size, hash and items are those of the bytes the app
// got: each whole line is one item, with a record of its own. A line cut
// off at the end is no item. A stream the app did not get whole ends cut,
// and counts at least what the app got: over HTTP/1.1, which the app here
// speaks, the proxy reads on until a write to the app fails (Peter,
// 2026-12-14), and a piece it read may be counted and lost on the way.
func streamMismatch(stream record, items []record, got answer) string {
	size, _ := stream.attrs["hotline.stream.size"].(int64)
	counted, _ := stream.attrs["hotline.stream.items"].(int64)
	lines := bytes.Count(got.body, []byte("\n"))
	if got.err != nil {
		switch {
		case stream.attrs["hotline.stream.end"] != "cut":
			return fmt.Sprintf("hotline.stream.end is %v, the app did not get the whole stream", stream.attrs["hotline.stream.end"])
		case int(size) < len(got.body):
			return fmt.Sprintf("hotline.stream.size is %d, the app got more: %d bytes", size, len(got.body))
		case int(counted) < lines || len(items) < lines:
			return fmt.Sprintf("hotline.stream.items is %d with %d item records, the app got more: %d whole lines", counted, len(items), lines)
		}
		return ""
	}
	switch {
	case stream.attrs["hotline.stream.end"] != "complete":
		return fmt.Sprintf("hotline.stream.end is %v, the app got the whole stream", stream.attrs["hotline.stream.end"])
	case int(size) != len(got.body):
		return fmt.Sprintf("hotline.stream.size is %d, the app got %d bytes", size, len(got.body))
	case stream.attrs["hotline.stream.hash"] != bodyHash("stream", stream, got.body):
		return fmt.Sprintf("hotline.stream.hash is %v, want %s", stream.attrs["hotline.stream.hash"], bodyHash("stream", stream, got.body))
	case int(counted) != lines:
		return fmt.Sprintf("hotline.stream.items is %d, the app got %d whole lines", counted, lines)
	}
	return itemsMismatch(items, got.body)
}

// itemsMismatch says how the item records fail to be one record for each
// whole line of body, by its index from 1 and with its size, or nothing
// when they are.
func itemsMismatch(items []record, body []byte) string {
	lines := bytes.SplitAfter(body, []byte("\n"))
	lines = lines[:len(lines)-1] // the part after the last line end is no item
	if len(items) != len(lines) {
		return fmt.Sprintf("%d stream item records, the app got %d whole lines", len(items), len(lines))
	}
	seen := map[int64]bool{}
	for _, item := range items {
		index, _ := item.attrs["hotline.stream.item.index"].(int64)
		size, _ := item.attrs["hotline.stream.item.size"].(int64)
		switch {
		case index < 1 || int(index) > len(lines) || seen[index]:
			return fmt.Sprintf("a stream item record has index %d, want each of 1 to %d once", index, len(lines))
		case int(size) != len(lines[index-1]):
			return fmt.Sprintf("stream item %d has size %d, its line has %d bytes", index, size, len(lines[index-1]))
		}
		seen[index] = true
	}
	return ""
}

// bodyHash is the hash a record gives a body, made with the record's own
// trace and span id.
func bodyHash(side string, r record, body []byte) string {
	var traceID [16]byte
	var spanID [8]byte
	_, _ = hex.Decode(traceID[:], []byte(r.traceID))
	_, _ = hex.Decode(spanID[:], []byte(r.spanID))
	h := ledger.NewBodyHash(side, traceID, spanID)
	_, _ = h.Write(body)
	return h.Sum()
}

// simulationSUT is one run of the simulation: the real proxy, one fake
// vendor, a fake collector and an app on in-memory networks, inside one
// synctest bubble. The seed picks the faults of the network behind the
// proxy, two to four calls the app makes at once, and how the vendor
// misbehaves with each. It keeps every call and its answer, so a broken
// rule can write out what happened.
//
// The app reaches the proxy on a network of its own, with no faults. A
// fault there delays bytes with a timer, and the bubble's clock moves only
// when every goroutine waits on a channel or a timer: Go's HTTP server
// makes a goroutine wait on a lock until the app's next bytes come, so a
// delayed byte from the app would stop the clock for good.
type simulationSUT struct {
	t      *testing.T
	seed   uint64
	faults faults
	// calls are the seed's calls, and behaviours how the vendor treats
	// each, by id.
	calls      []call
	behaviours map[string]behaviour
	appSide    *netchaos.Network
	// vendorSide joins the proxy to the vendor and the collector, with
	// the seed's faults.
	vendorSide *netchaos.Network
	vendor     *vendor
	collector  *collector
	proxy      *proxy.Proxy
	logs       *lockedBuffer
	// stopAfter stops the proxy that long after the calls start, with the
	// program's own time limit; 0 is never. stopDone is closed when the
	// stop has ended, with stopErr what it said.
	stopAfter time.Duration
	stopDone  chan struct{}
	stopErr   error

	mu sync.Mutex
	// answers are what the app got, by call id.
	answers map[string]answer
}

// forSeed builds the world for seed and starts the proxy. It must run
// inside the synctest bubble, so every timer and goroutine is the bubble's.
func forSeed(t *testing.T, fixed *fixtures, seed uint64) *simulationSUT {
	r := mathrand.New(mathrand.NewPCG(seed, seed>>32))
	sut := &simulationSUT{t: t, seed: seed, faults: pickFaults(r), logs: &lockedBuffer{},
		behaviours: map[string]behaviour{}, answers: map[string]answer{}}
	sut.appSide = netchaos.NewNetwork(netchaos.WithSeed(r.Int64()))
	sut.vendorSide = netchaos.NewNetwork(sut.faults.options(r.Int64())...)
	sut.vendor = startVendor(t, sut.vendorSide, fixed.vendorCert, r.IntN(2) == 0)
	for i := range 2 + r.IntN(3) {
		c := pickCall(r, fmt.Sprintf("call-%d", i+1))
		b := pickBehaviour(r)
		if c.chunked {
			c.pause = time.Duration(r.IntN(50)) * time.Millisecond
		}
		sut.calls = append(sut.calls, c)
		sut.behaviours[c.id] = b
		sut.vendor.behave(c.id, b)
	}
	// A run that stops has a collector that works: records a stop cannot
	// send stay in the disk queue for the next start, which this run
	// never makes.
	down := pickOutage(r)
	if r.IntN(3) == 0 {
		sut.stopAfter, down = time.Duration(r.IntN(300))*time.Millisecond, outage{}
	}
	sut.collector = startCollector(t, sut.vendorSide, down, r.Uint64())
	dir := t.TempDir()
	write(t, filepath.Join(dir, "shop.openapi.yaml"), fixed.shopSpec)
	write(t, filepath.Join(dir, "request-id.overlay.yaml"), []byte(requestIDOverlay))
	write(t, filepath.Join(dir, "order-feed.openapi.yaml"), fixed.feedSpec)
	write(t, filepath.Join(dir, "feed-request-id.overlay.yaml"), []byte(feedRequestIDOverlay))
	write(t, filepath.Join(dir, "hotline-proxy.yaml"), []byte(proxyConfig))
	fromProxy := &peer{name: proxyName, network: sut.vendorSide}
	p, err := proxy.Start(context.Background(), proxy.Options{
		ConfigPath:    filepath.Join(dir, "hotline-proxy.yaml"),
		Resolver:      resolver{vendorHost: sut.vendor.ips[vendorHost], feedHost: sut.vendor.ips[feedHost]},
		Dialer:        fromProxy,
		Ports:         ports{sut.appSide},
		ExportDialer:  fromProxy,
		Packets:       silence{},
		RootCAs:       fixed.authority,
		Clock:         proxy.SystemClock{},
		Logger:        slog.New(slog.NewTextHandler(sut.logs, &slog.HandlerOptions{Level: slog.LevelDebug})),
		ExportTimeout: 5 * time.Second,
		Version:       "1.0.0-simulation",
		InstanceID:    "simulation",
		LookupEnv:     func(string) (string, bool) { return "", false },
		CheckWorkers:  2,
	})
	if err != nil {
		sut.vendor.close()
		sut.collector.close()
		t.Fatalf("the proxy did not start: %v\nlog:\n%s", err, sut.logs.String())
	}
	sut.proxy = p
	return sut
}

// pauseFor is the pause between the pieces of c's upload: the seed's,
// unless the upload may be cut off, as when the vendor stops reading
// early or the run has a reset or a stop. Go's HTTP code closes a cut-off
// body by waiting on a lock while another goroutine waits for the app's
// next bytes, and the bubble's clock does not move while a goroutine
// waits on a lock, so the pause would never end.
func (s *simulationSUT) pauseFor(c call) time.Duration {
	if s.faults.resetAfter > 0 || s.stopped() || !s.behaviours[c.id].misbehaviour.readsTheWholeBodyFirst() {
		return 0
	}
	return c.pause
}

// sendTheSeedsCalls makes the seed's calls all at once, with the seed's
// reset of the proxy's vendor connections, and gives the records that
// came in the time rule 3 allows.
func (s *simulationSUT) sendTheSeedsCalls() []record {
	if s.faults.resetAfter > 0 {
		reset := time.AfterFunc(s.faults.resetAfter, func() {
			s.vendorSide.Reset(proxyName, vendorHost)
			s.vendorSide.Reset(proxyName, feedHost)
		})
		defer reset.Stop()
	}
	if s.stopAfter > 0 {
		s.stopDone = make(chan struct{})
		time.AfterFunc(s.stopAfter, func() {
			defer close(s.stopDone)
			ctx, cancel := context.WithTimeout(context.Background(), stopLimit)
			defer cancel()
			began := time.Now()
			s.stopErr = s.proxy.Shutdown(ctx)
			if took := time.Since(began); s.stopErr == nil && took > stopLimit {
				s.stopErr = fmt.Errorf("%w: it took %v", errStopTooLong, took)
			}
		})
	}
	return s.send(s.calls...)
}

// errStopTooLong is a stop that said nothing wrong but outlasted its
// time limit.
var errStopTooLong = errors.New("the stop outlasted its time limit")

// stopLimit is the program's own time limit for a stop
// (--shutdown-timeout).
const stopLimit = 25 * time.Second

// stopped says whether the seed stopped the proxy.
func (s *simulationSUT) stopped() bool { return s.stopAfter > 0 }

// stopError is what the seed's stop said: an error when it ran out of
// time.
func (s *simulationSUT) stopError() error {
	if !s.stopped() {
		return nil
	}
	<-s.stopDone
	return s.stopErr
}

// mayHaveNoRecord says whether call c may go without a record: only when
// the proxy stopped before it took the call, so neither the app got an
// answer nor the vendor saw the call.
func (s *simulationSUT) mayHaveNoRecord(c call) bool {
	return s.stopped() && s.answer(c.id).status == 0 && !s.vendor.saw(c.id)
}

// recordsOfNoCall are the records whose request id is none of the calls'.
func (s *simulationSUT) recordsOfNoCall(records []record) []record {
	var strays []record
	for _, r := range records {
		if !slices.ContainsFunc(s.calls, func(c call) bool { return c.id == r.requestID() }) {
			strays = append(strays, r)
		}
	}
	return strays
}

// sendANormalCall makes a plain call the vendor treats well, and gives
// what the app got and the call's records (rule 4).
func (s *simulationSUT) sendANormalCall() (answer, []record) {
	normal := call{id: "normal", host: vendorHost, method: "GET", path: "/orders?limit=1",
		header: http.Header{"Authorization": {"Bearer simulation"}}}
	records := s.send(normal)
	return s.answer(normal.id), records
}

// send makes the calls at once and gives the records that came for them:
// those that reached the collector until recordWait after the calls end,
// which is when both the app and the vendor are done with them. The proxy
// finishes a vendor call after the app hangs up.
func (s *simulationSUT) send(calls ...call) []record {
	before := len(s.collector.records())
	var wg sync.WaitGroup
	for _, c := range calls {
		wg.Go(func() {
			got := send(s.appSide, c, s.pauseFor(c))
			s.mu.Lock()
			defer s.mu.Unlock()
			s.answers[c.id] = got
		})
	}
	wg.Wait()
	ended := time.Now()
	if vendorEnded := s.vendor.finished(); vendorEnded.After(ended) {
		ended = vendorEnded
	}
	// After an outage the proxy tries again at most every 5 seconds
	// (otel-export).
	if upAgain := s.collector.upAgain().Add(retryEvery); s.collector.outage != (outage{}) && upAgain.After(ended) {
		ended = upAgain
	}
	if s.stopped() {
		// Every record is in once the stop has ended.
		<-s.stopDone
		synctest.Wait()
		return distinct(s.collector.records()[before:])
	}
	time.Sleep(time.Until(ended.Add(recordWait)))
	synctest.Wait()
	return distinct(s.collector.records()[before:])
}

// distinct leaves out a record sent again the same in every field: the
// proxy sends at least once, so a send whose answer was lost comes again
// (disk-queue decision, Q9). A repeat that differs in anything stays.
func distinct(records []record) []record {
	var kept []record
	for _, r := range records {
		if !slices.ContainsFunc(kept, func(k record) bool { return reflect.DeepEqual(k, r) }) {
			kept = append(kept, r)
		}
	}
	return kept
}

func (s *simulationSUT) answer(id string) answer {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.answers[id]
}

// bytesMismatch says how the record of call c breaks rule 2, or nothing
// when it keeps it.
func (s *simulationSUT) bytesMismatch(c call, r record) string {
	got := s.answer(c.id)
	streams := ofTrace(distinct(s.collector.streams()), r.traceID)
	if wrong := requestMismatch(r, c, s.vendor.took(c.id)); wrong != "" {
		return wrong
	}
	switch {
	case len(streams) == 0 && c.host == feedHost && got.status == http.StatusOK:
		return "the app got a stream, but there is no stream record"
	case len(streams) == 0:
		return responseMismatch(r, got)
	case len(streams) > 1:
		return fmt.Sprintf("%d stream records, want 1", len(streams))
	default:
		return streamMismatch(streams[0], ofTrace(distinct(s.collector.items()), r.traceID), got)
	}
}

// ofTrace are the records with this trace id.
func ofTrace(records []record, traceID string) []record {
	var mine []record
	for _, r := range records {
		if r.traceID == traceID {
			mine = append(mine, r)
		}
	}
	return mine
}

// panicLine is a line of the proxy's log that says something panicked, or
// nothing (rule 5). synctest.Test itself fails the run if a goroutine is
// left behind once the world is closed.
func (s *simulationSUT) panicLine() string {
	for _, line := range strings.Split(s.logs.String(), "\n") {
		if strings.Contains(line, `msg="caught a panic`) || strings.Contains(line, "http: panic serving") {
			return line
		}
	}
	return ""
}

// fail stops the run with a broken rule and writes out what is needed to
// understand it without a replay: on several processors a seed may not
// take the same path again.
func (s *simulationSUT) fail(format string, args ...any) {
	s.t.Helper()
	s.t.Fatalf(format+"\n%s", append(args, s.report())...)
}

func (s *simulationSUT) report() string {
	var b strings.Builder
	protocol := "HTTP/1.1"
	if s.vendor.http2 {
		protocol = "HTTP/2"
	}
	fmt.Fprintf(&b, "seed %d\nfaults: %v\ncollector outage: %v\nstop after: %v\nvendor speaks %s\n", s.seed, s.faults, s.collector.outage, s.stopAfter, protocol)
	for _, c := range s.calls {
		got, took := s.answer(c.id), s.vendor.took(c.id)
		upload := "with its length"
		if c.chunked {
			upload = fmt.Sprintf("chunked, %v between pieces", s.pauseFor(c))
		}
		fmt.Fprintf(&b, "%s: %s %s%s, %d body bytes %s; vendor: %v, read %d bytes, whole body %v; app got status %d, %d bytes, error %v\n",
			c.id, c.method, c.host, c.path, len(c.body), upload, s.behaviours[c.id], took.bytes, took.whole, got.status, len(got.body), got.err)
	}
	for i, r := range s.collector.records() {
		fmt.Fprintf(&b, "record %d: %v\n", i, r.attrs)
	}
	for i, r := range s.collector.streams() {
		fmt.Fprintf(&b, "stream record %d, trace %s: %v\n", i, r.traceID, r.attrs)
	}
	trace := s.vendorSide.Trace()
	fmt.Fprintf(&b, "network trace, %d events:\n", len(trace))
	for i, e := range trace {
		if i == 500 {
			fmt.Fprintf(&b, "... %d more\n", len(trace)-i)
			break
		}
		fmt.Fprintf(&b, "  %+v\n", e)
	}
	b.WriteString("proxy log:\n" + s.logs.String())
	return b.String()
}

// close stops the proxy, then the fakes, so no goroutine is left.
func (s *simulationSUT) close() {
	if s.stopped() {
		<-s.stopDone
	} else {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		if err := s.proxy.Shutdown(ctx); err != nil {
			s.t.Errorf("the proxy did not stop cleanly: %v", err)
		}
	}
	s.vendor.close()
	s.collector.close()
	// Go's HTTP server waits half a second after it closes a connection
	// that still had bytes coming, so a reset does not cut its last answer.
	// That wait outlives Shutdown, so fake time runs on until it ends.
	time.Sleep(time.Second)
}
