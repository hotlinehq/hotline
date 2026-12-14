// Package simulation_test runs the real proxy, a fake vendor and a fake
// collector on one in-memory network with a fake clock (testing/synctest),
// so a seed picks the network's faults and the vendor's misbehaviour, and
// each run takes milliseconds (simulation requirements, Peter, 2026-12-14).
package simulation_test

import (
	"encoding/hex"
	"fmt"
	mathrand "math/rand/v2"
	"os"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"hotline-proxy/internal/fuzzlog"
	"hotline-proxy/internal/ledger"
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
	r := mathrand.New(mathrand.NewPCG(seed, seed>>32))
	w := newWorld(t, fixed, seed, r)
	defer w.close()
	c := pickCall(r)

	stopReset := w.resetLater()
	got := send(w.appSide, c)
	stopReset()
	w.waitForRecords(time.Now())
	records := w.collector.records()
	// Rule 3: every call gets exactly one record.
	if len(records) != 1 {
		t.Fatalf("rule 3: the call has %d records, want 1\n%s", len(records), w.report(c, got))
	}
	first := records[0]
	// Rule 1: a call valid by the spec never gets a request finding.
	if findings, found := first.attrs["hotline.schema.request.errors"]; found {
		t.Fatalf("rule 1: a valid call got request findings %v\n%s", findings, w.report(c, got))
	}
	// Rule 2: the record's sizes and hashes match the bytes that passed.
	if wrong := bytesMismatch(first, c, got, w.vendor.took(), w.vendor.tookWholeBody()); wrong != "" {
		t.Fatalf("rule 2: %s\n%s", wrong, w.report(c, got))
	}

	// Rule 4: the proxy keeps working.
	w.vendor.behave(behaviour{misbehaviour: none})
	normal := call{method: "GET", path: "/orders?limit=1", header: c.header}
	after := send(w.appSide, normal)
	if after.err != nil || after.status != 201 {
		t.Fatalf("rule 4: a normal call after the bad one got status %d, error %v\n%s", after.status, after.err, w.report(normal, after))
	}
	w.waitForRecords(time.Now())
	if n := len(w.collector.records()); n != 2 {
		t.Fatalf("rule 3: the normal call has %d records, want 1\n%s", n-1, w.report(normal, after))
	}

	// Rule 5: nothing panics. synctest.Test itself fails the run if a
	// goroutine is left behind once the world is closed.
	for _, line := range strings.Split(w.logs.String(), "\n") {
		if strings.Contains(line, `msg="caught a panic`) || strings.Contains(line, "http: panic serving") {
			t.Fatalf("rule 5: %s\n%s", line, w.report(c, got))
		}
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
