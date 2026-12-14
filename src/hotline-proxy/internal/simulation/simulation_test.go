// Package simulation_test runs the real proxy, a fake vendor and a fake
// collector on one in-memory network with a fake clock (testing/synctest),
// so a seed picks the network's faults and the vendor's misbehaviour, and
// each run takes milliseconds (simulation requirements, Peter, 2026-12-14).
package simulation_test

import (
	"context"
	"encoding/hex"
	"fmt"
	"log/slog"
	mathrand "math/rand/v2"
	"os"
	"path/filepath"
	"strings"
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

// FuzzSimulation runs one simulated world per seed and checks the five
// rules that must always hold.
func FuzzSimulation(f *testing.F) {
	fixed := newFixtures(f)
	for seed := range uint64(8) {
		f.Add(seed)
	}
	f.Fuzz(func(t *testing.T, seed uint64) {
		synctest.Test(t, func(t *testing.T) { run(t, fixed, seed) })
	})
}

func run(t *testing.T, fixed *fixtures, seed uint64) {
	sut := forSeed(t, fixed, seed)
	defer sut.close()

	records := sut.sendTheSeedsCall()
	if len(records) != 1 {
		sut.fail("rule 3: the call has %d records, want 1", len(records))
	}
	if findings := records[0].attrs["hotline.schema.request.errors"]; findings != nil {
		sut.fail("rule 1: a valid call got request findings %v", findings)
	}
	if wrong := sut.bytesMismatch(records[0]); wrong != "" {
		sut.fail("rule 2: %s", wrong)
	}

	got, records := sut.sendANormalCall()
	if got.err != nil || got.status != 201 {
		sut.fail("rule 4: a normal call after the bad one got status %d, error %v", got.status, got.err)
	}
	if len(records) != 1 {
		sut.fail("rule 3: the normal call has %d records, want 1", len(records))
	}
	if line := sut.panicLine(); line != "" {
		sut.fail("rule 5: %s", line)
	}
}

// bytesMismatch says how a record breaks rule 2, or nothing when it keeps it. The request side counts the bytes sent to the
// vendor: all of the app's body when the vendor read it all, and otherwise
// at least what the vendor read and at most what the app sent. The
// response side counts the bytes the app got, when it got a whole answer.
func bytesMismatch(r record, c call, got answer, vendorRead int, vendorReadAll bool) string {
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
// proxy, the vendor's misbehaviour and the app's call. It keeps the last
// call and its answer, so a broken rule can write out what happened.
//
// The app reaches the proxy on a network of its own, with no faults. A
// fault there delays bytes with a timer, and the bubble's clock moves only
// when every goroutine waits on a channel or a timer: Go's HTTP server
// makes a goroutine wait on a lock until the app's next bytes come, so a
// delayed byte from the app would stop the clock for good.
type simulationSUT struct {
	t       *testing.T
	seed    uint64
	faults  faults
	theCall call
	appSide *netchaos.Network
	// vendorSide joins the proxy to the vendor and the collector, with
	// the seed's faults.
	vendorSide *netchaos.Network
	vendor     *vendor
	collector  *collector
	proxy      *proxy.Proxy
	logs       *lockedBuffer
	// lastCall and lastAnswer are the call made last and what the app got.
	lastCall   call
	lastAnswer answer
}

// forSeed builds the world for seed and starts the proxy. It must run
// inside the synctest bubble, so every timer and goroutine is the bubble's.
func forSeed(t *testing.T, fixed *fixtures, seed uint64) *simulationSUT {
	r := mathrand.New(mathrand.NewPCG(seed, seed>>32))
	sut := &simulationSUT{t: t, seed: seed, faults: pickFaults(r), logs: &lockedBuffer{}}
	sut.appSide = netchaos.NewNetwork(netchaos.WithSeed(r.Int64()))
	sut.vendorSide = netchaos.NewNetwork(sut.faults.options(r.Int64())...)
	sut.vendor = startVendor(t, sut.vendorSide, fixed.vendorCert, pickBehaviour(r))
	sut.collector = startCollector(t, sut.vendorSide)
	sut.theCall = pickCall(r)
	dir := t.TempDir()
	write(t, filepath.Join(dir, "shop.openapi.yaml"), fixed.shopSpec)
	write(t, filepath.Join(dir, "hotline-proxy.yaml"), []byte(proxyConfig))
	fromProxy := &peer{name: proxyName, network: sut.vendorSide}
	p, err := proxy.Start(context.Background(), proxy.Options{
		ConfigPath:    filepath.Join(dir, "hotline-proxy.yaml"),
		Resolver:      resolver{vendorHost: sut.vendor.ip},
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

// sendTheSeedsCall makes the seed's call to the misbehaving vendor, with
// the seed's reset of the proxy's vendor connections, and gives the
// records it got in the time rule 3 allows.
func (s *simulationSUT) sendTheSeedsCall() []record {
	if s.faults.resetAfter > 0 {
		reset := time.AfterFunc(s.faults.resetAfter, func() { s.vendorSide.Reset(proxyName, vendorHost) })
		defer reset.Stop()
	}
	return s.send(s.theCall)
}

// sendANormalCall makes a plain call to a vendor that now behaves, and
// gives what the app got and the call's records (rule 4).
func (s *simulationSUT) sendANormalCall() (answer, []record) {
	s.vendor.behave(behaviour{misbehaviour: none})
	records := s.send(call{method: "GET", path: "/orders?limit=1", header: s.theCall.header})
	return s.lastAnswer, records
}

// send makes c and gives the records that came for it: those that reached
// the collector until recordWait after the call ends, which is when both
// the app and the vendor are done with it. The proxy finishes a vendor
// call after the app hangs up.
func (s *simulationSUT) send(c call) []record {
	before := len(s.collector.records())
	s.lastCall, s.lastAnswer = c, send(s.appSide, c)
	ended := time.Now()
	if vendorEnded := s.vendor.finished(); vendorEnded.After(ended) {
		ended = vendorEnded
	}
	time.Sleep(time.Until(ended.Add(recordWait)))
	synctest.Wait()
	return s.collector.records()[before:]
}

// bytesMismatch says how the seed's call's record breaks rule 2, or
// nothing when it keeps it.
func (s *simulationSUT) bytesMismatch(r record) string {
	return bytesMismatch(r, s.lastCall, s.lastAnswer, s.vendor.took(), s.vendor.tookWholeBody())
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
	c, got := s.lastCall, s.lastAnswer
	fmt.Fprintf(&b, "seed %d\nfaults: %v\nvendor: %v\n", s.seed, s.faults, s.vendor.behaviour)
	fmt.Fprintf(&b, "call: %s %s, %d body bytes\n", c.method, c.path, len(c.body))
	fmt.Fprintf(&b, "app got: status %d, %d bytes, error %v\n", got.status, len(got.body), got.err)
	fmt.Fprintf(&b, "vendor read %d bytes, whole body %v\n", s.vendor.took(), s.vendor.tookWholeBody())
	for i, r := range s.collector.records() {
		fmt.Fprintf(&b, "record %d: %v\n", i, r.attrs)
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
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := s.proxy.Shutdown(ctx); err != nil {
		s.t.Errorf("the proxy did not stop cleanly: %v", err)
	}
	s.vendor.close()
	s.collector.close()
}
