package proxy_test

import (
	"cmp"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/binary"
	"encoding/hex"
	"fmt"
	"maps"
	"math"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/cucumber/godog"
)

// ledgerSteps are the steps of ledger.feature: the hashes every record
// carries, and the signed batches they are grouped in. Every check rebuilds
// what it checks from what an exporter got, the way anyone without a key
// would (docs/proxy-ledger.md).
func ledgerSteps(sc *godog.ScenarioContext, sut *ledgerSUT) {
	var changed receivedRecord
	var changedTrace callTrace
	// killed are the batch records sent before the proxy was killed.
	var killed []receivedRecord
	// before is a batch record of the first run, for scenarios that restart.
	var before map[string]any

	sc.Step(`^the proxy's clock is a test clock, so a wait of minutes passes at once$`, func() error {
		if sut.proxy.clock == nil {
			sut.proxy.clock = &fakeClock{}
		}
		return nil
	})
	sc.Step(`^(\d+) seconds pass(?: with no (?:more )?calls)?$`, func(seconds int) error {
		if err := sut.proxy.start(); err != nil {
			return err
		}
		// Each call's record is made in the background: let it join its
		// batch before the window closes.
		sut.otlp.waitCalls(sut.app.sent)
		sut.proxy.clock.pass(time.Duration(seconds) * time.Second)
		return nil
	})
	sc.Step(`^an hour passes on the proxy's clock$`, func() error {
		sut.otlp.waitCalls(sut.app.sent)
		sut.proxy.clock.pass(time.Hour)
		return nil
	})
	sc.Step(`^the app sends GET /orders (\d+) times$`, func(n int) error {
		return sut.ordersTimes(n)
	})
	sc.Step(`^the app sends GET /orders twice$`, func() error {
		return sut.ordersTimes(2)
	})
	sc.Step(`^the app sends GET /orders 1,025 times$`, func() error {
		return sut.ordersTimes(1025)
	})
	sc.Step(`^the app sends GET /orders in each of (\d+) batch windows$`, func(n int) error {
		for range n {
			if err := sut.ordersTimes(1); err != nil {
				return err
			}
			sut.proxy.clock.pass(10 * time.Second)
		}
		return nil
	})
	sc.Step(`^the app sends GET /orders with no integration ID$`, func() error {
		sut.app.appID = ""
		return sut.app.shopCall("GET", "/orders", true, "", "", "")
	})
	sc.Step(`^the app sends POST /orders with no integration ID and a json body$`, func() error {
		sut.app.appID = ""
		return sut.app.shopCall("POST", "/orders", true, "Idempotency-Key: k1", "json", `{"item":"A1","quantity":2}`)
	})
	sc.Step(`^the record has no hotline.signature or hotline.signature_key_id$`, func() error {
		record, err := sut.otlp.lastRecord()
		if err != nil {
			return err
		}
		return hasNo(record, "hotline.signature", "hotline.signature_key_id")
	})
	sc.Step(`^the record has (hotline\.[\w.]+)$`, func(name string) error {
		record, err := sut.otlp.lastRecord()
		if err != nil {
			return err
		}
		return hasAll(record, name)
	})
	sc.Step(`^the record has hotline.record.hash, hotline.batch.id and hotline.batch.index$`, func() error {
		record, err := sut.otlp.lastRecord()
		if err != nil {
			return err
		}
		return hasAll(record, "hotline.record.hash", "hotline.batch.id", "hotline.batch.index")
	})
	sc.Step(`^the record has no hotline.request.body.hash or hotline.response.body.hash$`, func() error {
		record, err := sut.otlp.lastRecord()
		if err != nil {
			return err
		}
		return hasNo(record, "hotline.request.body.hash", "hotline.response.body.hash")
	})
	sc.Step(`^(?:it has|the record has) hotline.request.body.hash and hotline.response.body.hash$`, func() error {
		record, err := sut.otlp.lastRecord()
		if err != nil {
			return err
		}
		return hasAll(record, "hotline.request.body.hash", "hotline.response.body.hash")
	})
	sc.Step(`^the record is minimal$`, func() error {
		record, err := sut.otlp.lastRecord()
		if err != nil {
			return err
		}
		return hasNo(record, "url.template", "hotline.schema.status")
	})
	sc.Step(`^the hash checks out(?: when rebuilt from the record alone)?$`, func() error {
		if changed.attrs != nil {
			return checkRecordHash(changed)
		}
		records := sut.otlp.records()
		if len(records) == 0 {
			return failf("no record arrived")
		}
		return checkRecordHash(records[len(records)-1])
	})
	sc.Step(`^(.+) in the received record$`, func(change string) error {
		records := sut.otlp.records()
		if len(records) == 0 {
			return failf("no record arrived")
		}
		last := records[len(records)-1]
		changed = last
		changed.attrs = maps.Clone(last.attrs)
		recompute := false
		if before, found := strings.CutSuffix(change, " and hotline.record.hash recomputed"); found {
			change, recompute = before, true
		}
		switch change {
		case "http.response.status_code is changed":
			changed.attrs["http.response.status_code"] = changed.attrs["http.response.status_code"].(int64) + 1
		case "url.full is changed":
			changed.attrs["url.full"] = "https://api.shop.test/orders?x=1"
		case "the trace_id is changed":
			changed.traceID = strings.Repeat("ab", 16)
		case "the timestamp is changed":
			changed.timestamp += 1000
		case "the observed time is changed":
			changed.observed += 1000
		case "the level is changed":
			changed.severityNumber, changed.severityText = 13, "WARN"
		case "the event name is changed":
			changed.eventName = "hotline.probe"
		case "a body is added":
			changed.body = "a note"
		case "a resource label is changed":
			changed.resource = maps.Clone(changed.resource)
			changed.resource["service.name"] = "another-proxy"
		case "hotline.request.body.hash is changed", "hotline.trace.hash is changed":
			name := strings.TrimSuffix(change, " is changed")
			changed.attrs[name] = "sha256:" + strings.Repeat("00", 32)
		case "hotline.batch.index is changed":
			changed.attrs["hotline.batch.index"] = changed.attrs["hotline.batch.index"].(int64) + 1
		case "log.record.uid is changed":
			changed.attrs["log.record.uid"] = "0193d0a0-0000-7000-8000-000000000000"
		case "hotline.recorded.shop.order.item is changed":
			changed.attrs["hotline.recorded.shop.order.item"] = "A2"
		case "an attribute is added":
			changed.attrs["shop.added"] = "x"
		case "an attribute is removed":
			delete(changed.attrs, "hotline.ingress")
		default:
			return godog.ErrPending
		}
		if recompute {
			changed.attrs["hotline.record.hash"] = recordHash(changed)
		}
		return nil
	})
	sc.Step(`^every LogRecord field the receiver got, on the call record and the batch record, is one the hash or signature covers, in a scope named hotline-proxy$`, func() error {
		records := sut.otlp.records()
		batches, err := sut.waitBatches(1)
		if err != nil {
			return err
		}
		if len(records) == 0 {
			return failf("no record arrived")
		}
		for _, r := range append(records[len(records)-1:], batches...) {
			for _, field := range r.fields {
				if !slices.Contains(coveredFields(), field) {
					return failf("the %s record has LogRecord field %d, which its hash does not cover", r.eventName, field)
				}
			}
			if r.unknown > 0 {
				return failf("the %s record has %d bytes of fields OTLP does not name", r.eventName, r.unknown)
			}
			if r.scope != "hotline-proxy" {
				return failf("the %s record came in the scope %q", r.eventName, r.scope)
			}
		}
		return checkSigned(batches[0], sut.batchCertificates())
	})
	sc.Step(`^the hash no longer checks out$`, func() error {
		if checkRecordHash(changed) == nil {
			return failf("the changed record still checks out")
		}
		return nil
	})
	sc.Step(`^the batch's root no longer rebuilds from its records$`, func() error {
		batch, err := sut.batchOf(changed)
		if err != nil {
			return err
		}
		records := sut.otlp.records()
		var leaves []string
		for _, r := range records {
			if r.attrs["hotline.batch.id"] == changed.attrs["hotline.batch.id"] {
				if r.spanID == changed.spanID {
					r = changed
				}
				leaves = append(leaves, sprint(r.attrs["hotline.record.hash"]))
			}
		}
		if rootOf(leaves) == batch.attrs["hotline.batch.root"] {
			return failf("the batch's root still rebuilds")
		}
		return nil
	})
	sc.Step(`^hotline.request.body.hash is the body hash of the body the vendor got, with the record's trace id and span id$`, func() error {
		calls := sut.vendors.vendor("api.shop.test").received()
		if len(calls) == 0 {
			return failf("the vendor got no call")
		}
		return sut.bodyHashIs("request", calls[len(calls)-1].body)
	})
	sc.Step(`^hotline.response.body.hash is the body hash of the body the app got, with the record's trace id and span id$`, func() error {
		return sut.bodyHashIs("response", sut.app.respBody)
	})
	sc.Step(`^hotline.response.body.hash is the body hash of those 1000 bytes$`, func() error {
		return sut.bodyHashIs("response", []byte(strings.Repeat("x", 1000)))
	})
	sc.Step(`^hotline.request.body.hash and hotline.response.body.hash are both there$`, func() error {
		record, err := sut.otlp.lastRecord()
		if err != nil {
			return err
		}
		return hasAll(record, "hotline.request.body.hash", "hotline.response.body.hash")
	})
	sc.Step(`^each is the body hash of zero bytes, with the record's trace id and span id$`, func() error {
		if err := sut.bodyHashIs("request", nil); err != nil {
			return err
		}
		return sut.bodyHashIs("response", nil)
	})
	sc.Step(`^the vendor answers (\d+) with no body$`, func(status int) error {
		sut.vendors.vendor("api.shop.test").setAnswer(func(rw http.ResponseWriter, _ *http.Request) {
			rw.WriteHeader(status)
		})
		return nil
	})
	sc.Step(`^the vendor closes the connection after 1000 of 5000 promised bytes$`, func() error {
		sut.vendors.vendor("api.shop.test").setAnswer(func(rw http.ResponseWriter, _ *http.Request) {
			rw.Header().Set("Content-Length", "5000")
			rw.WriteHeader(http.StatusOK)
			_, _ = rw.Write([]byte(strings.Repeat("x", 1000)))
			if f, ok := rw.(http.Flusher); ok {
				f.Flush()
			}
			panic(http.ErrAbortHandler)
		})
		return nil
	})
	sc.Step(`^the two records have different hotline.response.body.hash$`, func() error {
		records := sut.otlp.records()
		if len(records) != 2 {
			return failf("want two records, got %d", len(records))
		}
		if records[0].attrs["hotline.response.body.hash"] == records[1].attrs["hotline.response.body.hash"] {
			return failf("both records have %v", records[0].attrs["hotline.response.body.hash"])
		}
		return nil
	})
	sc.Step(`^the trace hash checks out when rebuilt from the spans alone$`, func() error {
		t, err := sut.otlp.lastTrace()
		if err != nil {
			return err
		}
		return checkTraceHash(t)
	})
	sc.Step(`^(.+) in the received trace$`, func(change string) error {
		t, err := sut.otlp.lastTrace()
		if err != nil {
			return err
		}
		changedTrace = callTrace{record: t.record}
		for _, s := range t.spans {
			s.attrs = maps.Clone(s.attrs)
			changedTrace.spans = append(changedTrace.spans, s)
		}
		switch change {
		case "a span's end is changed":
			changedTrace.spans[len(changedTrace.spans)-1].end += 1000
		default:
			return godog.ErrPending
		}
		return nil
	})
	sc.Step(`^the trace hash no longer checks out$`, func() error {
		if checkTraceHash(changedTrace) == nil {
			return failf("the changed trace still checks out")
		}
		return nil
	})
	sc.Step(`^the record holds no (\S+)$`, func(secret string) error {
		record, err := sut.otlp.lastRecord()
		if err != nil {
			return err
		}
		// Hashes, fingerprints and ids are random-looking hex, which can
		// hold any short text by chance, so they are left out of the search.
		for name, value := range record {
			if !strings.HasSuffix(name, "hash") && name != "tls.server.hash.sha256" && name != "hotline.batch.id" && name != "log.record.uid" && strings.Contains(fmt.Sprint(value), secret) {
				return failf("the record holds %s in %s: %v", secret, name, record)
			}
		}
		return nil
	})
	sc.Step(`^the records have the same hotline.batch.id, a UUID version 7$`, func() error {
		records := sut.otlp.records()
		if len(records) == 0 {
			return failf("no record arrived")
		}
		id := sprint(records[0].attrs["hotline.batch.id"])
		for _, r := range records {
			if r.attrs["hotline.batch.id"] != id {
				return failf("the records are in batches %v and %v", id, r.attrs["hotline.batch.id"])
			}
		}
		if len(id) != 36 || id[14] != '7' || !strings.ContainsAny(id[19:20], "89ab") {
			return failf("%s is not a UUID version 7", id)
		}
		return nil
	})
	sc.Step(`^every record the exporter got, its batch record and batch certificate record too, has log.record.uid, a UUID version 7 of its observed time$`, func() error {
		// The batch record is signed in the background.
		if _, err := sut.waitBatches(1); err != nil {
			return err
		}
		records := sut.otlp.first().everyRecord()
		kinds := map[string]bool{}
		for _, r := range records {
			kinds[r.eventName] = true
			id := sprint(r.attrs["log.record.uid"])
			if len(id) != 36 || id[14] != '7' || !strings.ContainsAny(id[19:20], "89ab") {
				return failf("the %s record's log.record.uid %q is not a UUID version 7", r.eventName, id)
			}
			// The first 12 hex digits are the time in milliseconds.
			var ms uint64
			if _, err := fmt.Sscanf(strings.ReplaceAll(id[:13], "-", ""), "%x", &ms); err != nil {
				return err
			}
			if want := r.observed / uint64(time.Millisecond); ms != want {
				return failf("the %s record's log.record.uid %s is at %d ms, its observed time at %d ms", r.eventName, id, ms, want)
			}
		}
		for _, kind := range []string{"hotline.request", "hotline.vendor_certificate", "hotline.ledger.batch", "hotline.batch_certificate"} {
			if !kinds[kind] {
				return failf("the exporter got no %s record, only %v", kind, kinds)
			}
		}
		return nil
	})
	sc.Step(`^no two of them have the same log.record.uid$`, func() error {
		seen := map[any]string{}
		for _, r := range sut.otlp.first().everyRecord() {
			id := r.attrs["log.record.uid"]
			if other, found := seen[id]; found {
				return failf("a %s record and a %s record both have log.record.uid %v", other, r.eventName, id)
			}
			seen[id] = r.eventName
		}
		return nil
	})
	sc.Step(`^their hotline.batch.index are 1, 2 and 3, in the order they were written, after the vendor's certificate record at 0$`, func() error {
		// In the order the exporter got them, which is the order they were
		// written. A record's time is when its call started, and a call's
		// record is written after its app has the answer, so under load
		// the next call's record can be written first.
		for i, r := range sut.otlp.records() {
			if r.attrs["hotline.batch.index"] != int64(i+1) {
				return failf("record %d has index %v", i, r.attrs["hotline.batch.index"])
			}
		}
		certificates := sut.otlp.first().certificateRecords()
		if len(certificates) != 1 || certificates[0].attrs["hotline.batch.index"] != int64(0) {
			return failf("want 1 certificate record at index 0, got %d", len(certificates))
		}
		return nil
	})
	sc.Step(`^the exporter got a log record with event.name hotline.ledger.batch$`, func() error {
		_, err := sut.waitBatches(1)
		return err
	})
	sc.Step(`^it has hotline.batch.format hotline.batch.v1, hotline.batch.records (\d+) and hotline.batch.root$`, func(n int64) error {
		batches, err := sut.waitBatches(1)
		if err != nil {
			return err
		}
		b := batches[0].attrs
		if err := has(b, "hotline.batch.format", "hotline.batch.v1"); err != nil {
			return err
		}
		if err := has(b, "hotline.batch.records", n); err != nil {
			return err
		}
		return hasAll(b, "hotline.batch.root")
	})
	sc.Step(`^the root rebuilds from the (\d+) records' hashes$`, func(n int) error {
		batches, err := sut.waitBatches(1)
		if err != nil {
			return err
		}
		records, err := sut.otlp.waitLedgerRecords(n)
		if err != nil {
			return err
		}
		return checkRoot(batches[0], records)
	})
	sc.Step(`^hotline.batch.signature checks out with the key of the batch certificate it points to$`, func() error {
		batches, err := sut.waitBatches(1)
		if err != nil {
			return err
		}
		return checkSigned(batches[0], sut.batchCertificates())
	})
	sc.Step(`^ledger batches hold at most (\d+) records$`, func(n int) error {
		sut.batch = fmt.Sprintf("    maxRecords: %d\n", n)
		return nil
	})
	sc.Step(`^the vendor's certificate record and the first 2 records are in one batch, and the 3rd and the 4th in the next$`, func() error {
		records, err := sut.otlp.waitLedgerRecords(5)
		if err != nil {
			return err
		}
		if len(records) != 5 {
			return failf("want 5 records, the certificate's and 4 calls, got %d", len(records))
		}
		// Batch ids sort in the order the batches opened.
		sort.Slice(records, func(i, j int) bool {
			return fmt.Sprint(records[i].attrs["hotline.batch.id"], records[i].attrs["hotline.batch.index"]) < fmt.Sprint(records[j].attrs["hotline.batch.id"], records[j].attrs["hotline.batch.index"])
		})
		first := records[0].attrs["hotline.batch.id"]
		for i, r := range records {
			want := []any{first, int64(i)}
			if i >= 3 {
				want = []any{records[3].attrs["hotline.batch.id"], int64(i - 3)}
			}
			if got := []any{r.attrs["hotline.batch.id"], r.attrs["hotline.batch.index"]}; fmt.Sprint(got) != fmt.Sprint(want) || (i >= 3 && got[0] == first) {
				return failf("record %d is in batch %v at %v", i, got[0], got[1])
			}
		}
		return nil
	})
	sc.Step(`^the exporter got 1 batch record, with hotline.batch.records 2, the call's and its certificate's$`, func() error {
		batches, err := sut.waitBatches(1)
		if err != nil {
			return err
		}
		return has(batches[0].attrs, "hotline.batch.records", int64(2))
	})
	sc.Step(`^no integration sent a batch record for the windows without calls$`, func() error {
		pause(200 * time.Millisecond)
		if batches := sut.otlp.first().ledger(); len(batches) != 1 {
			return failf("the exporter got %d batch records", len(batches))
		}
		return nil
	})
	sc.Step(`^the two batch records have hotline.batch.sequence 0 and 1, and the second's previous is the root of the first$`, func() error {
		batches, err := sut.waitBatches(2)
		if err != nil {
			return err
		}
		return checkChain(batches[:2])
	})
	sc.Step(`^the checkout batch records have hotline.batch.sequence 0, 1 and 2, with one hotline.batch.instance$`, func() error {
		batches, err := sut.waitBatches(3)
		if err != nil {
			return err
		}
		for i, b := range batches {
			if err := has(b.attrs, "hotline.batch.sequence", int64(i)); err != nil {
				return err
			}
			if b.attrs["hotline.batch.instance"] != batches[0].attrs["hotline.batch.instance"] {
				return failf("the batches have more than one instance")
			}
		}
		return nil
	})
	sc.Step(`^batch 0 has no hotline.batch.previous$`, func() error {
		batches, err := sut.waitBatches(1)
		if err != nil {
			return err
		}
		return hasNo(batches[0].attrs, "hotline.batch.previous")
	})
	sc.Step(`^each later batch's hotline.batch.previous is the root of the batch before$`, func() error {
		batches, err := sut.waitBatches(3)
		if err != nil {
			return err
		}
		return checkChain(batches)
	})
	sc.Step(`^the integrations? (\S+)(?: and (\S+))?$`, func(first, second string) error {
		sut.apis.removeIntegrations()
		for _, id := range []string{first, second} {
			if id == "" {
				continue
			}
			line, err := sut.apis.shopAPI("", "")
			if err != nil {
				return err
			}
			sut.apis.addIntegration(integration(id, line))
		}
		sut.app.appID = first
		return nil
	})
	sc.Step(`^the app sends GET /orders as (\S+)(?: and GET /refunds as (\S+))?$`, func(first, second string) error {
		sut.app.appID = first
		if err := sut.app.shopCall("GET", "/orders", true, "", "", ""); err != nil {
			return err
		}
		if second == "" {
			return nil
		}
		sut.app.appID = second
		return sut.app.shopCall("GET", "/refunds", true, "", "", "")
	})
	sc.Step(`^the app sends GET /refunds as (\S+)$`, func(id string) error {
		sut.app.appID = id
		return sut.app.shopCall("GET", "/refunds", true, "", "", "")
	})
	sc.Step(`^there is one batch record with hotline.batch.integration checkout and one with refunds$`, func() error {
		batches, err := sut.waitBatches(2)
		if err != nil {
			return err
		}
		chains := map[any]int{}
		for _, b := range batches {
			chains[b.attrs["hotline.batch.integration"]]++
		}
		if chains["checkout"] != 1 || chains["refunds"] != 1 || len(chains) != 2 {
			return failf("the batch records are of %v", chains)
		}
		return nil
	})
	sc.Step(`^each holds only its own integration's record and the record of its vendor's certificate$`, func() error {
		batches, err := sut.waitBatches(2)
		if err != nil {
			return err
		}
		records, err := sut.otlp.waitRecords(2)
		if err != nil {
			return err
		}
		for _, b := range batches {
			mine := 0
			for _, r := range records {
				if r.attrs["hotline.batch.id"] == b.attrs["hotline.batch.id"] {
					mine++
					if r.attrs["hotline.integration.id"] != b.attrs["hotline.batch.integration"] {
						return failf("the %v batch holds a record of %v", b.attrs["hotline.batch.integration"], r.attrs["hotline.integration.id"])
					}
				}
			}
			if mine != 1 || b.attrs["hotline.batch.records"] != int64(2) {
				return failf("the %v batch holds %d records", b.attrs["hotline.batch.integration"], mine)
			}
		}
		return nil
	})
	sc.Step(`^each chain starts at sequence 0$`, func() error {
		batches, err := sut.waitBatches(2)
		if err != nil {
			return err
		}
		for _, b := range batches {
			if err := has(b.attrs, "hotline.batch.sequence", int64(0)); err != nil {
				return err
			}
		}
		return nil
	})
	sc.Step(`^the minimal record is in a batch with hotline.batch.integration not-passed$`, func() error {
		batches, err := sut.waitBatches(1)
		if err != nil {
			return err
		}
		records, err := sut.otlp.waitRecords(1)
		if err != nil {
			return err
		}
		if records[0].attrs["hotline.batch.id"] != batches[0].attrs["hotline.batch.id"] {
			return failf("the record is not in the batch")
		}
		return has(batches[0].attrs, "hotline.batch.integration", "not-passed")
	})
	sc.Step(`^refunds is added to the config and reloaded$`, func() error {
		line, err := sut.apis.shopAPI("", "")
		if err != nil {
			return err
		}
		sut.apis.addIntegration(integration("refunds", line))
		return sut.proxy.reloadConfig()
	})
	sc.Step(`^refunds is removed from the config and reloaded$`, func() error {
		sut.apis.removeIntegration("refunds")
		return sut.proxy.reloadConfig()
	})
	sc.Step(`^the config is changed and reloaded$`, func() error {
		sut.proxy.markChanged()
		return sut.proxy.reloadConfig()
	})
	sc.Step(`^the (refunds|checkout) chain starts at sequence 0$`, func(chain string) error {
		batches, err := sut.otlp.chain(chain, 1)
		if err != nil {
			return err
		}
		return has(batches[0].attrs, "hotline.batch.sequence", int64(0))
	})
	sc.Step(`^the checkout chain goes on unbroken$`, func() error {
		batches, err := sut.otlp.chain("checkout", 2)
		if err != nil {
			return err
		}
		return checkChain(batches)
	})
	sc.Step(`^the refunds chain ends with a batch with hotline.batch.last true$`, func() error {
		batches, err := sut.otlp.chain("refunds", 1)
		if err != nil {
			return err
		}
		return has(batches[len(batches)-1].attrs, "hotline.batch.last", true)
	})
	sc.Step(`^the refunds chain ends with an empty last batch of the config of the batch before it$`, func() error {
		batches, err := sut.otlp.chain("refunds", 2)
		if err != nil {
			return err
		}
		before, last := batches[len(batches)-2], batches[len(batches)-1]
		if err := has(last.attrs, "hotline.batch.last", true); err != nil {
			return err
		}
		if err := has(last.attrs, "hotline.batch.records", int64(0)); err != nil {
			return err
		}
		return has(last.attrs, "hotline.batch.config", before.attrs["hotline.batch.config"])
	})
	sc.Step(`^the batch ids, sorted as text, are in sequence order$`, func() error {
		batches, err := sut.waitBatches(3)
		if err != nil {
			return err
		}
		ids := make([]string, len(batches))
		for i, b := range batches {
			ids[i] = sprint(b.attrs["hotline.batch.id"])
		}
		if !slices.IsSorted(ids) {
			return failf("the batch ids are not in order: %v", ids)
		}
		return nil
	})
	sc.Step(`^no ledger section in the config$`, func() error { return nil })
	sc.Step(`^hotline-proxy starts$`, func() error { return sut.proxy.start() })
	sc.Step(`^its batch settings are every 10 seconds and at most 65,536 records$`, func() error {
		logs := sut.proxy.logs.String()
		if !strings.Contains(logs, "every=10s") || !strings.Contains(logs, "max_records=65536") {
			return failf("the proxy did not log its batch settings: %s", logs)
		}
		return nil
	})
	sc.Step(`^the batch record has hotline.batch.version, the proxy's version$`, func() error {
		batches, err := sut.waitBatches(1)
		if err != nil {
			return err
		}
		return has(batches[0].attrs, "hotline.batch.version", "1.0.0-test")
	})
	sc.Step(`^hotline.batch.config is the SHA-256 of the config and its specs as loaded, which hotline.config.version is cut from$`, func() error {
		batches, err := sut.waitBatches(1)
		if err != nil {
			return err
		}
		records, err := sut.otlp.waitRecords(1)
		if err != nil {
			return err
		}
		_, short, _ := strings.Cut(sprint(records[0].attrs["hotline.config.version"]), "+")
		digest := sprint(batches[0].attrs["hotline.batch.config"])
		if len(digest) != len("sha256:")+64 || !strings.HasPrefix(digest, "sha256:"+short) {
			return failf("hotline.batch.config is %s, and the records' config version %s", digest, short)
		}
		return nil
	})
	sc.Step(`^the OTLP exporter's Authorization header is read from a file$`, func() error {
		file := sut.proxy.writeFile("keys/otlp-token", "Bearer first-token\n")
		sut.otlp.setFirstExporterLines("      headers:\n        Authorization: { file: " + file + " }\n")
		return nil
	})
	sc.Step(`^the file's token changes and the proxy restarts$`, func() error {
		sut.proxy.settle()
		batches := sut.otlp.first().ledger()
		if len(batches) == 0 {
			return failf("the first run sent no batch record")
		}
		before = batches[0].attrs
		sut.proxy.writeFile("keys/otlp-token", "Bearer second-token\n")
		return sut.proxy.start()
	})
	sc.Step(`^hotline.batch.config is the same as before$`, func() error {
		sut.proxy.settle()
		batches := sut.otlp.first().ledger()
		last := batches[len(batches)-1].attrs
		if last["hotline.batch.instance"] == before["hotline.batch.instance"] {
			return failf("the proxy did not restart")
		}
		return has(last, "hotline.batch.config", before["hotline.batch.config"])
	})
	sc.Step(`^the batch after the reload has a different hotline.batch.config$`, func() error {
		batches, err := sut.waitBatches(2)
		if err != nil {
			return err
		}
		if batches[0].attrs["hotline.batch.config"] == batches[1].attrs["hotline.batch.config"] {
			return failf("both batches have %v", batches[0].attrs["hotline.batch.config"])
		}
		return nil
	})
	sc.Step(`^it still follows the chain of the batches before$`, func() error {
		batches, err := sut.waitBatches(2)
		if err != nil {
			return err
		}
		return checkChain(batches[:2])
	})
	sc.Step(`^the vendor got no header it would not have got without the proxy$`, func() error {
		for _, c := range sut.vendors.vendor("api.shop.test").received() {
			for name := range c.header {
				if strings.Contains(strings.ToLower(name), "hotline") || strings.Contains(strings.ToLower(name), "signature") {
					return failf("the vendor got the header %s", name)
				}
			}
		}
		return nil
	})
	sc.Step(`^the app got no header it would not have got without the proxy$`, func() error {
		if sut.app.resp == nil {
			return failf("the app got no response")
		}
		for name := range sut.app.resp.Header {
			if strings.Contains(strings.ToLower(name), "hotline") || strings.Contains(strings.ToLower(name), "signature") {
				return failf("the app got the header %s", name)
			}
		}
		return nil
	})
	sc.Step(`^hotline-proxy is stopped and started again$`, func() error {
		sut.proxy.settle()
		return sut.proxy.start()
	})
	sc.Step(`^hotline-proxy is stopped$`, func() error {
		sut.proxy.settle()
		return nil
	})
	sc.Step(`^the batch record's certificate names the service (\S+)$`, func(name string) error {
		batches, err := sut.waitBatches(1)
		if err != nil {
			return err
		}
		certificate, err := certificateOf(batches[0], sut.batchCertificates())
		if err != nil {
			return err
		}
		if certificate.Subject.CommonName != name {
			return failf("the certificate names %q", certificate.Subject.CommonName)
		}
		return nil
	})
	sc.Step(`^it is valid from the proxy's start for one hour$`, func() error {
		batches, err := sut.waitBatches(1)
		if err != nil {
			return err
		}
		certificate, err := certificateOf(batches[0], sut.batchCertificates())
		if err != nil {
			return err
		}
		// Certificate times are whole seconds: the start is cut down and
		// the end cut down plus one second, so the hour is covered whole.
		now := sut.proxy.clock.Now()
		life := certificate.NotAfter.Sub(certificate.NotBefore)
		if life < time.Hour || life > time.Hour+2*time.Second || certificate.NotBefore.After(now) || now.Sub(certificate.NotBefore) > time.Minute {
			return failf("the certificate is valid from %v to %v, and it is %v now", certificate.NotBefore, certificate.NotAfter, now)
		}
		return nil
	})
	sc.Step(`^the two runs sign with different batch certificates$`, func() error {
		runs, err := sut.runBatches(2)
		if err != nil {
			return err
		}
		if runs[0][0].attrs["tls.server.hash.sha256"] == runs[1][0].attrs["tls.server.hash.sha256"] {
			return failf("both runs sign with %v", runs[0][0].attrs["tls.server.hash.sha256"])
		}
		return nil
	})
	sc.Step(`^the batch records come from one run$`, func() error {
		_, err := sut.runBatches(1)
		return err
	})
	sc.Step(`^the second run's batch certificate names the service (\S+)$`, func(name string) error {
		runs, err := sut.runBatches(2)
		if err != nil {
			return err
		}
		certificate, err := certificateOf(runs[1][0], sut.batchCertificates())
		if err != nil {
			return err
		}
		if certificate.Subject.CommonName != name {
			return failf("the certificate names %q", certificate.Subject.CommonName)
		}
		return nil
	})
	sc.Step(`^no file the proxy wrote holds a private key$`, func() error {
		return filepath.WalkDir(sut.proxy.dir, func(path string, d os.DirEntry, err error) error {
			if err != nil || d.IsDir() {
				return err
			}
			data, err := os.ReadFile(path) //nolint:gosec // the scenario's own folder
			if err != nil {
				return err
			}
			if strings.Contains(string(data), "PRIVATE KEY") || strings.Contains(string(data), "ed25519-priv") {
				return failf("%s holds a private key", path)
			}
			return nil
		})
	})
	sc.Step(`^the batches after it point to a new batch certificate$`, func() error {
		batches, err := sut.waitBatches(2)
		if err != nil {
			return err
		}
		if batches[0].attrs["tls.server.hash.sha256"] == batches[1].attrs["tls.server.hash.sha256"] {
			return failf("the key did not change")
		}
		return nil
	})
	sc.Step(`^the chain goes on unbroken across the change$`, func() error {
		batches, err := sut.waitBatches(2)
		if err != nil {
			return err
		}
		for _, b := range batches {
			if err := checkSigned(b, sut.batchCertificates()); err != nil {
				return err
			}
		}
		return checkChain(batches)
	})
	sc.Step(`^no service.instance.id label in the config$`, func() error { return nil })
	sc.Step(`^the two runs' hotline.batch.instance are different$`, func() error {
		runs, err := sut.runBatches(2)
		if err != nil {
			return err
		}
		if runs[0][0].attrs["hotline.batch.instance"] == runs[1][0].attrs["hotline.batch.instance"] {
			return failf("both runs have the instance %v", runs[0][0].attrs["hotline.batch.instance"])
		}
		return nil
	})
	sc.Step(`^each is that run's service.instance.id$`, func() error {
		runs, err := sut.runBatches(2)
		if err != nil {
			return err
		}
		for _, run := range runs {
			for _, b := range run {
				if b.attrs["hotline.batch.instance"] != b.resource["service.instance.id"] {
					return failf("the instance %v is not the run's %v", b.attrs["hotline.batch.instance"], b.resource["service.instance.id"])
				}
			}
		}
		return nil
	})
	sc.Step(`^each batch's hotline.batch.run_started is when its run started$`, func() error {
		runs, err := sut.runBatches(2)
		if err != nil {
			return err
		}
		for _, run := range runs {
			for _, b := range run {
				started, err := time.Parse(time.RFC3339Nano, sprint(b.attrs["hotline.batch.run_started"]))
				if err != nil {
					return err
				}
				first, _ := time.Parse(time.RFC3339Nano, sprint(run[0].attrs["hotline.batch.run_started"]))
				closed := time.Unix(0, int64(b.timestamp)) //nolint:gosec // a time in nanoseconds
				if !started.Equal(first) || started.After(closed) || started.Location() != time.UTC {
					return failf("the run started at %v, its first batch says %v, and the batch closed at %v", started, first, closed)
				}
			}
		}
		return nil
	})
	sc.Step(`^the records transform labels service.instance.id \{ env: POD_NAME \} and POD_NAME is (\S+)$`, func(name string) error {
		sut.proxy.setEnv("POD_NAME", name)
		sut.otlp.addLabels("service.instance.id: { env: POD_NAME }")
		return nil
	})
	sc.Step(`^both runs' batches have hotline.batch.instance (\S+)$`, func(name string) error {
		sut.proxy.settle()
		for _, b := range sut.otlp.first().ledger() {
			if err := has(b.attrs, "hotline.batch.instance", name); err != nil {
				return err
			}
		}
		return nil
	})
	sc.Step(`^their hotline.batch.run_started are different$`, func() error {
		runs, err := sut.runBatches(2)
		if err != nil {
			return err
		}
		if runs[0][0].attrs["hotline.batch.run_started"] == nil || runs[0][0].attrs["hotline.batch.run_started"] == runs[1][0].attrs["hotline.batch.run_started"] {
			return failf("the runs started at %v and %v", runs[0][0].attrs["hotline.batch.run_started"], runs[1][0].attrs["hotline.batch.run_started"])
		}
		return nil
	})
	sc.Step(`^each run's sequence starts at 0$`, func() error {
		runs, err := sut.runBatches(2)
		if err != nil {
			return err
		}
		for _, run := range runs {
			if err := has(run[0].attrs, "hotline.batch.sequence", int64(0)); err != nil {
				return err
			}
		}
		return nil
	})
	sc.Step(`^the last batch record has hotline.batch.last true and covers that call$`, func() error {
		sut.proxy.settle()
		batches := sut.otlp.first().ledger()
		records := sut.otlp.first().got()
		if len(batches) == 0 || len(records) == 0 {
			return failf("the exporter got %d batch records and %d records", len(batches), len(records))
		}
		last := batches[len(batches)-1]
		if err := has(last.attrs, "hotline.batch.last", true); err != nil {
			return err
		}
		return has(records[len(records)-1].attrs, "hotline.batch.id", last.attrs["hotline.batch.id"])
	})
	sc.Step(`^no other batch has hotline.batch.last$`, func() error {
		batches := sut.otlp.first().ledger()
		for _, b := range batches[:len(batches)-1] {
			if err := hasNo(b.attrs, "hotline.batch.last"); err != nil {
				return err
			}
		}
		return nil
	})
	sc.Step(`^the last batch record has hotline.batch.records 0 and hotline.batch.last true$`, func() error {
		batches := bySequence(sut.otlp.first().ledger())
		if len(batches) < 2 {
			return failf("the exporter got %d batch records", len(batches))
		}
		last := batches[len(batches)-1].attrs
		if err := has(last, "hotline.batch.records", int64(0)); err != nil {
			return err
		}
		return has(last, "hotline.batch.last", true)
	})
	sc.Step(`^hotline-proxy is killed$`, func() error {
		// What a killed proxy leaves is what it sent while it ran: the
		// batch records so far, and no last one. The proxy itself stops
		// when the scenario ends.
		batches, err := sut.waitBatches(1)
		killed = batches
		return err
	})
	sc.Step(`^no batch record has hotline.batch.last$`, func() error {
		for _, b := range killed {
			if err := hasNo(b.attrs, "hotline.batch.last"); err != nil {
				return err
			}
		}
		return nil
	})
	exporterLedgerSteps(sc, sut)
}

// ordersTimes sends GET /orders n times, one after another.
func (sut *ledgerSUT) ordersTimes(n int) error {
	before := sut.callsMade()
	for range n {
		if err := sut.app.shopCall("GET", "/orders", true, "", "", ""); err != nil {
			return err
		}
	}
	sut.otlp.waitCalls(before + n)
	return nil
}

// callsMade counts the call records the first receiver got or refused.
func (sut *ledgerSUT) callsMade() int {
	if !sut.otlp.hasExporters() {
		return 0
	}
	return sut.otlp.first().callsMade()
}

// waitCalls waits a little until the first receiver has seen n call
// records. A record is made after the response, in the background, so time
// passed on the proxy's clock right after a call could otherwise close its
// batch window before the record joined it.
func (sut *otlpSUT) waitCalls(n int) {
	if len(sut.receivers) == 0 {
		return
	}
	eventually(waitLimit, func() bool { return sut.receivers[0].callsMade() >= n })
}

// reloadConfig writes the config again and has the proxy load it.
func (sut *proxySUT) reloadConfig() error {
	if err := sut.start(); err != nil {
		return err
	}
	sut.replaceFile("hotline-proxy.yaml", sut.configText())
	_ = sut.running.Reload()
	return nil
}

// waitBatches waits, while the proxy runs, until the first exporter has
// got at least n batch records, and gives them in sequence order per chain.
func (sut *ledgerSUT) waitBatches(n int) ([]receivedRecord, error) {
	var batches []receivedRecord
	if !eventually(waitLimit, func() bool { batches = sut.otlp.first().ledger(); return len(batches) >= n }) {
		return nil, failf("the exporter got %d batch records, want %d", len(batches), n)
	}
	return batches, nil
}

// waitRecords waits, while the proxy runs, until the first exporter has
// got at least n call records.
func (sut *otlpSUT) waitRecords(n int) ([]receivedRecord, error) {
	var records []receivedRecord
	if !eventually(waitLimit, func() bool { records = sut.receivers[0].got(); return len(records) >= n }) {
		return nil, failf("the exporter got %d records, want %d", len(records), n)
	}
	return records, nil
}

// waitLedgerRecords waits, while the proxy runs, until the first exporter
// has got at least n records in the ledger, calls' and vendor
// certificates', and gives them all.
func (sut *otlpSUT) waitLedgerRecords(n int) ([]receivedRecord, error) {
	var records []receivedRecord
	if !eventually(waitLimit, func() bool {
		records = append(sut.receivers[0].got(), sut.receivers[0].certificateRecords()...)
		return len(records) >= n
	}) {
		return nil, failf("the exporter got %d records, want %d", len(records), n)
	}
	return records, nil
}

// chain is one integration's batch records, at least n of them.
func (sut *otlpSUT) chain(name string, n int) ([]receivedRecord, error) {
	var mine []receivedRecord
	found := eventually(waitLimit, func() bool {
		mine = nil
		for _, b := range sut.receivers[0].ledger() {
			if b.attrs["hotline.batch.integration"] == name {
				mine = append(mine, b)
			}
		}
		return len(mine) >= n
	})
	if !found {
		return nil, failf("the %s chain has %d batch records, want %d", name, len(mine), n)
	}
	return bySequence(mine), nil
}

// bySequence puts batch records of one chain in hotline.batch.sequence
// order. Each batch is signed on its own, so two batches closed together,
// such as the last after a window, can arrive in either order.
func bySequence(batches []receivedRecord) []receivedRecord {
	slices.SortStableFunc(batches, func(a, b receivedRecord) int {
		first, _ := a.attrs["hotline.batch.sequence"].(int64)
		second, _ := b.attrs["hotline.batch.sequence"].(int64)
		return cmp.Compare(first, second)
	})
	return batches
}

// runBatches are the batch records of each run, once the proxy stopped.
func (sut *ledgerSUT) runBatches(n int) ([][]receivedRecord, error) {
	sut.proxy.settle()
	byRun := map[string][]receivedRecord{}
	var order []string
	for _, b := range sut.otlp.first().ledger() {
		// A named instance is the same in every run; the start time tells
		// them apart.
		run := sprint(b.attrs["hotline.batch.instance"]) + " " + sprint(b.attrs["hotline.batch.run_started"])
		if _, seen := byRun[run]; !seen {
			order = append(order, run)
		}
		byRun[run] = append(byRun[run], b)
	}
	if len(order) != n {
		return nil, failf("the batch records come from %d runs, want %d", len(order), n)
	}
	runs := make([][]receivedRecord, n)
	for i, run := range order {
		runs[i] = byRun[run]
	}
	return runs, nil
}

// batchOf is the batch record a record names.
func (sut *ledgerSUT) batchOf(r receivedRecord) (receivedRecord, error) {
	sut.proxy.settle()
	for _, b := range sut.otlp.first().ledger() {
		if b.attrs["hotline.batch.id"] == r.attrs["hotline.batch.id"] {
			return b, nil
		}
	}
	return receivedRecord{}, failf("no batch record has the id %v", r.attrs["hotline.batch.id"])
}

// bodyHashIs checks that the last record's body hash of one side is the
// body hash of body.
func (sut *ledgerSUT) bodyHashIs(side string, body []byte) error {
	records := sut.otlp.records()
	if len(records) == 0 {
		return failf("no record arrived")
	}
	r := records[len(records)-1]
	return has(r.attrs, "hotline."+side+".body.hash", bodyHash(side, r.traceID, r.spanID, body))
}

// ledgerField says whether a record attribute is the ledger's own: its
// id, its hashes, its place in a batch, which every record has, and the vendor
// certificate's fingerprint, which every record of a secure call has.
func ledgerField(name string) bool {
	switch name {
	case "hotline.record.hash", "hotline.trace.hash", "hotline.batch.id", "hotline.batch.index",
		"hotline.request.body.hash", "hotline.response.body.hash", "tls.server.hash.sha256",
		"hotline.vendor_certificate.record_hash", "log.record.uid":
		return true
	}
	return false
}

// hashBytes are the bytes a ledger hash covers, built the way a checker in
// any language would: each piece is its length as 8 bytes, then its bytes;
// each entry is its name as a piece, then its value.
type hashBytes struct{ buf []byte }

func (b *hashBytes) piece(p []byte) {
	b.buf = binary.BigEndian.AppendUint64(b.buf, uint64(len(p)))
	b.buf = append(b.buf, p...)
}

func (b *hashBytes) entry(name string, v any) {
	b.piece([]byte(name))
	b.value(v)
}

// value is a type letter, then: text as a piece; a whole or decimal number
// as 8 bytes; true or false as one byte; a list or map as its count in 8
// bytes, then each item, a map's in name order.
func (b *hashBytes) value(v any) {
	switch x := v.(type) {
	case string:
		b.buf = append(b.buf, 's')
		b.piece([]byte(x))
	case int64:
		b.buf = append(b.buf, 'i')
		b.buf = binary.BigEndian.AppendUint64(b.buf, uint64(x)) //nolint:gosec // the bits as they are
	case float64:
		b.buf = append(b.buf, 'f')
		b.buf = binary.BigEndian.AppendUint64(b.buf, math.Float64bits(x))
	case bool:
		b.buf = append(b.buf, 'b', map[bool]byte{false: 0, true: 1}[x])
	case []any:
		b.buf = append(b.buf, 'l')
		b.buf = binary.BigEndian.AppendUint64(b.buf, uint64(len(x)))
		for _, item := range x {
			b.value(item)
		}
	case map[string]any:
		b.buf = append(b.buf, 'm')
		b.buf = binary.BigEndian.AppendUint64(b.buf, uint64(len(x)))
		for _, name := range slices.Sorted(maps.Keys(x)) {
			b.entry(name, x[name])
		}
	default:
		panic(fmt.Sprintf("a value of type %T cannot be hashed", v))
	}
}

// sum is the SHA-256 of the bytes, as the ledger writes it.
func (b *hashBytes) sum() string {
	s := sha256.Sum256(b.buf)
	return "sha256:" + hex.EncodeToString(s[:])
}

// recordHash rebuilds a record's hash as docs/proxy-ledger.md describes
// it: the word hotline.record.v1, every attribute but the hash in name
// order, then every other field of the record.
func recordHash(r receivedRecord) string {
	var b hashBytes
	b.piece([]byte("hotline.record.v1"))
	for _, name := range slices.Sorted(maps.Keys(r.attrs)) {
		if name != "hotline.record.hash" {
			b.entry(name, r.attrs[name])
		}
	}
	b.recordFields(r)
	return b.sum()
}

// recordFields are the fields of a record besides its attributes, in the
// order a record's hash and a batch's signature cover them: every field the
// proxy sends, by its OTLP name, times in microseconds.
func (b *hashBytes) recordFields(r receivedRecord) {
	resource := r.resource
	if resource == nil {
		resource = map[string]any{}
	}
	b.entry("log.record.timestamp", int64(r.timestamp/1000))    //nolint:gosec // microseconds since 1970 fit
	b.entry("log.record.observed_time", int64(r.observed/1000)) //nolint:gosec // as above
	b.entry("log.record.trace_id", r.traceID)
	b.entry("log.record.span_id", r.spanID)
	b.entry("log.record.severity_number", int64(r.severityNumber))
	b.entry("log.record.severity_text", r.severityText)
	b.entry("log.record.event_name", r.eventName)
	b.entry("log.record.body", r.body)
	b.entry("log.record.resource", resource)
}

// coveredFields are the LogRecord fields a record's hash covers, by their
// number in OTLP: time, level number and text, body, attributes, flags,
// trace id, span id, observed time and event name (Peter, 2026-11-25).
func coveredFields() []int { return []int{1, 2, 3, 5, 6, 8, 9, 10, 11, 12} }

// severityNumber is the number of a level the proxy writes, by its text.
func severityNumber(text string) int32 {
	return map[string]int32{"INFO": 9, "WARN": 13, "ERROR": 17}[text]
}

func checkRecordHash(r receivedRecord) error {
	if got, want := r.attrs["hotline.record.hash"], recordHash(r); got != want {
		return failf("the record's hash %v does not check out, it rebuilds as %s", got, want)
	}
	return nil
}

// checkTraceHash rebuilds a trace's hash from its spans and checks it
// against the record's hotline.trace.hash.
func checkTraceHash(t callTrace) error {
	spans := slices.Clone(t.spans)
	sort.Slice(spans, func(i, j int) bool {
		if spans[i].start/1000 != spans[j].start/1000 {
			return spans[i].start < spans[j].start
		}
		return spans[i].spanID < spans[j].spanID
	})
	var b hashBytes
	b.piece([]byte("hotline.trace.v1"))
	b.entry("trace.trace_id", t.record.traceID)
	for _, s := range spans {
		b.entry("span.span_id", s.spanID)
		b.entry("span.parent_span_id", s.parent)
		b.entry("span.name", s.name)
		b.entry("span.kind", s.kind)
		b.entry("span.start_time", s.start/1000)
		b.entry("span.end_time", s.end/1000)
		b.entry("span.status", s.status)
		b.entry("span.flags", int64(s.flags))
		b.entry("span.link_count", int64(len(s.links)))
		for i, link := range s.links {
			traceID, spanID, _ := strings.Cut(link, "/")
			b.entry("link.trace_id", traceID)
			b.entry("link.span_id", spanID)
			b.entry("link.flags", int64(s.linkFlags[i]))
		}
		b.entry("span.attribute_count", int64(len(s.attrs)))
		for _, name := range slices.Sorted(maps.Keys(s.attrs)) {
			b.entry(name, s.attrs[name])
		}
	}
	if got, want := t.record.attrs["hotline.trace.hash"], b.sum(); got != want {
		return failf("the trace's hash %v does not check out, it rebuilds as %s", got, want)
	}
	return nil
}

// bodyHash is a body's hash: SHA-256 of the word hotline.body.v1 and the
// side as pieces, the trace id's 16 bytes, the span id's 8, then the body.
func bodyHash(side, traceID, spanID string, body []byte) string {
	var b hashBytes
	b.piece([]byte("hotline.body.v1"))
	b.piece([]byte(side))
	t, _ := hex.DecodeString(traceID)
	s, _ := hex.DecodeString(spanID)
	b.buf = append(append(append(b.buf, t...), s...), body...)
	return b.sum()
}

// rootOf is the root of a tree of record hashes, as in RFC 6962.
func rootOf(hashes []string) string {
	leaves := make([][]byte, len(hashes))
	for i, h := range hashes {
		leaves[i], _ = hex.DecodeString(strings.TrimPrefix(h, "sha256:"))
	}
	root := treeRoot(leaves)
	return "sha256:" + hex.EncodeToString(root)
}

func treeRoot(leaves [][]byte) []byte {
	switch len(leaves) {
	case 0:
		s := sha256.Sum256(nil)
		return s[:]
	case 1:
		s := sha256.Sum256(append([]byte{0}, leaves[0]...))
		return s[:]
	}
	k := 1
	for k*2 < len(leaves) {
		k *= 2
	}
	s := sha256.Sum256(append(append([]byte{1}, treeRoot(leaves[:k])...), treeRoot(leaves[k:])...))
	return s[:]
}

// checkRoot rebuilds a batch's root from the records that name it.
func checkRoot(batch receivedRecord, records []receivedRecord) error {
	count, _ := batch.attrs["hotline.batch.records"].(int64)
	leaves := make([]string, count)
	for _, r := range records {
		if r.attrs["hotline.batch.id"] == batch.attrs["hotline.batch.id"] {
			leaves[r.attrs["hotline.batch.index"].(int64)] = sprint(r.attrs["hotline.record.hash"])
		}
	}
	if got := rootOf(leaves); got != batch.attrs["hotline.batch.root"] {
		return failf("the root rebuilds as %s, the batch has %v", got, batch.attrs["hotline.batch.root"])
	}
	return nil
}

// checkSigned checks a batch record's signature with the key of the
// certificate it points to, among the batch certificate records kept:
// SHA-256 of the word hotline.batch.v1, every attribute but the signature
// in name order, and every other field of the record as a record's hash
// covers it.
func checkSigned(r receivedRecord, kept []receivedRecord) error {
	digest := signedDigest(r)
	certificate, err := certificateOf(r, kept)
	if err != nil {
		return err
	}
	return checkSignature(certificate, sprint(r.attrs["hotline.batch.signature"]), digest[:])
}

// certificateOf is the certificate a batch record points to, the first of
// the chain its batch certificate record keeps.
func certificateOf(r receivedRecord, kept []receivedRecord) (*x509.Certificate, error) {
	chain, err := chainOf(r, kept)
	if err != nil {
		return nil, err
	}
	return chain[0], nil
}

// chainOf is the chain the batch certificate record a batch record points
// to keeps, among kept: the batch certificate, then its authorities.
func chainOf(r receivedRecord, kept []receivedRecord) ([]*x509.Certificate, error) {
	pointer := sprint(r.attrs["tls.server.hash.sha256"])
	for _, k := range kept {
		if sprint(k.attrs["tls.server.hash.sha256"]) != pointer {
			continue
		}
		list, _ := k.attrs["tls.server.certificate_chain"].([]any)
		var chain []*x509.Certificate
		for _, item := range list {
			der, err := base64.StdEncoding.DecodeString(sprint(item))
			if err != nil {
				return nil, err
			}
			c, err := x509.ParseCertificate(der)
			if err != nil {
				return nil, err
			}
			chain = append(chain, c)
		}
		if len(chain) == 0 {
			return nil, failf("the batch certificate record %s keeps no certificate", pointer)
		}
		return chain, nil
	}
	return nil, failf("no batch certificate record of the %d kept has the fingerprint %s", len(kept), pointer)
}

// batchCertificates are the batch certificate records the first exporter
// got.
func (sut *ledgerSUT) batchCertificates() []receivedRecord {
	return sut.otlp.first().batchCertificateRecords()
}

// signedDigest is what a batch record's signature covers: every attribute
// but its own signature.
func signedDigest(r receivedRecord) [sha256.Size]byte {
	var b hashBytes
	b.piece([]byte("hotline.batch.v1"))
	for _, name := range slices.Sorted(maps.Keys(r.attrs)) {
		if name != "hotline.batch.signature" {
			b.entry(name, r.attrs[name])
		}
	}
	b.recordFields(r)
	return sha256.Sum256(b.buf)
}

// checkChain checks that batches are one chain: sequence 0 on, each naming
// the root of the one before.
func checkChain(batches []receivedRecord) error {
	for i, b := range batches {
		if err := has(b.attrs, "hotline.batch.sequence", int64(i)); err != nil {
			return err
		}
		if i == 0 {
			continue
		}
		if err := has(b.attrs, "hotline.batch.previous", batches[i-1].attrs["hotline.batch.root"]); err != nil {
			return err
		}
	}
	return nil
}

// ledgerSUT is the ledger: the batch records that chain each integration's
// calls, how they are signed, and how a reader checks them.
type ledgerSUT struct {
	proxy      *proxySUT
	vendors    *vendorsSUT
	certs      *certsSUT
	app        *appSUT
	apis       *apisSUT
	otlp       *otlpSUT
	fileExport *fileExportSUT
	telemetry  *telemetrySUT
	// signing and batch are the config's ledger.signing and ledger.batch
	// settings, each line indented under them, when they have any.
	signing string
	batch   string
	// newCertificates are batch certificate lines a step made, which the
	// next writeLines adds to the folder.
	newCertificates []map[string]any
}

func newLedgerSUT(root *proxySUT, vendors *vendorsSUT, certs *certsSUT, app *appSUT, apis *apisSUT, otlp *otlpSUT, fileExport *fileExportSUT, telemetry *telemetrySUT) *ledgerSUT {
	sut := &ledgerSUT{proxy: root, vendors: vendors, certs: certs, app: app, apis: apis, otlp: otlp, fileExport: fileExport, telemetry: telemetry}
	root.addConfig(configLedger, sut.section)
	return sut
}

// section is the ledger section, when it has any settings.
func (sut *ledgerSUT) section() string {
	if sut.signing == "" && sut.batch == "" {
		return ""
	}
	text := "ledger:\n"
	if sut.signing != "" {
		text += "  signing:\n" + sut.signing
	}
	if sut.batch != "" {
		text += "  batch:\n" + sut.batch
	}
	return text
}

// closeBatchesHourly closes batches only once an hour, unless the batches
// already have a setting.
func (sut *ledgerSUT) closeBatchesHourly() {
	if sut.batch == "" {
		sut.batch = "    every: 1h\n"
	}
}

// AddSteps adds the steps of the ledger.
func (sut *ledgerSUT) AddSteps(sc *godog.ScenarioContext) {
	ledgerSteps(sc, sut)
	ledgerReloadSteps(sc, sut)
}
