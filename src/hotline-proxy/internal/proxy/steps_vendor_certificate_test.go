package proxy_test

import (
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/hex"
	"fmt"
	"strings"
	"time"

	"github.com/cucumber/godog"
)

// vendorCertificateSUT checks that the evidence names the certificate each
// vendor showed, and keeps it in a certificate record each call points to
// (Peter, 2026-12-02, Q13; 2026-12-03, Q1 and Q2).
type vendorCertificateSUT struct {
	ledger *ledgerSUT
}

func vendorCertificateSteps(sc *godog.ScenarioContext, ledger *ledgerSUT) {
	sut := &vendorCertificateSUT{ledger: ledger}
	sc.Step(`^the record's tls.server.hash.sha256 is the fingerprint of the vendor's certificate$`, func() error {
		record, chain, err := sut.lastCallAndChain()
		if err != nil {
			return err
		}
		if got, want := sprint(record["tls.server.hash.sha256"]), fingerprint(chain[0]); got != want {
			return failf("tls.server.hash.sha256 is %q, want %q", got, want)
		}
		return nil
	})
	sc.Step(`^a certificate record keeps the vendor's certificates, with their fingerprint, subject, issuer and expiry$`, func() error {
		_, chain, err := sut.lastCallAndChain()
		if err != nil {
			return err
		}
		certificates, err := sut.certificateRecords(1)
		if err != nil {
			return err
		}
		return keeps(certificates[0], chain)
	})
	sc.Step(`^the vendor's certificate record says not_known and has no ID, as other calls point to it too$`, func() error {
		certificates, err := sut.certificateRecords(1)
		if err != nil {
			return err
		}
		if err := has(certificates[0].attrs, "hotline.integration.state", "not_known"); err != nil {
			return err
		}
		return hasNo(certificates[0].attrs, "hotline.integration.id")
	})
	sc.Step(`^the record's hotline.vendor_certificate.record_hash is the certificate record's hotline.record.hash$`, func() error {
		record, _, err := sut.lastCallAndChain()
		if err != nil {
			return err
		}
		certificates, err := sut.certificateRecords(1)
		if err != nil {
			return err
		}
		return pointsTo(record, certificates[0])
	})
	sc.Step(`^the certificate record is in the call's trace, in the call's batch, just before the call's record$`, func() error {
		certificates, err := sut.certificateRecords(1)
		if err != nil {
			return err
		}
		calls := ledger.otlp.records()
		if len(calls) != 1 {
			return failf("got %d call records, want 1", len(calls))
		}
		certificate, call := certificates[0], calls[0]
		switch {
		case certificate.traceID != call.traceID || certificate.spanID != call.spanID:
			return failf("the certificate record is in trace %s span %s, the call in trace %s span %s", certificate.traceID, certificate.spanID, call.traceID, call.spanID)
		case sprint(certificate.attrs["hotline.batch.id"]) != sprint(call.attrs["hotline.batch.id"]):
			return failf("the certificate record is in batch %v, the call in batch %v", certificate.attrs["hotline.batch.id"], call.attrs["hotline.batch.id"])
		case sprint(certificate.attrs["hotline.batch.index"]) != "0" || sprint(call.attrs["hotline.batch.index"]) != "1":
			return failf("the certificate record is at index %v and the call at %v, want 0 and 1", certificate.attrs["hotline.batch.index"], call.attrs["hotline.batch.index"])
		}
		return nil
	})
	sc.Step(`^the batch record keeps no vendor certificate$`, func() error {
		batches, err := ledger.waitBatches(1)
		if err != nil {
			return err
		}
		for name := range batches[0].attrs {
			if strings.HasPrefix(name, "hotline.batch.vendor_certificates") {
				return failf("the batch record keeps %s", name)
			}
		}
		return nil
	})
	sc.Step(`^there are 2 certificate records, in the first and the third batch$`, func() error {
		batches, err := ledger.waitBatches(3)
		if err != nil {
			return err
		}
		certificates, err := sut.certificateRecords(2)
		if err != nil {
			return err
		}
		if len(certificates) != 2 {
			return failf("got %d certificate records, want 2", len(certificates))
		}
		for i, batch := range []receivedRecord{batches[0], batches[2]} {
			if got, want := sprint(certificates[i].attrs["hotline.batch.id"]), sprint(batch.attrs["hotline.batch.id"]); got != want {
				return failf("certificate record %d is in batch %s, want %s", i+1, got, want)
			}
		}
		return nil
	})
	sc.Step(`^the first 2 records point to the first certificate record, and the third to the second$`, func() error {
		certificates, err := sut.certificateRecords(2)
		if err != nil {
			return err
		}
		calls := ledger.otlp.records()
		if len(calls) != 3 {
			return failf("got %d call records, want 3", len(calls))
		}
		for i, want := range []int{0, 0, 1} {
			if err := pointsTo(calls[i].attrs, certificates[want]); err != nil {
				return fmt.Errorf("record %d: %w", i+1, err)
			}
		}
		return nil
	})

	sc.Step(`^the vendor shows another certificate from now on$`, func() error {
		host := "api.shop.test"
		ledger.vendors.replaceTLS(host, ledger.vendors.authority.leaf(host, time.Now().Add(time.Hour), false))
		// The proxy's open connections to the vendor still show the old
		// one, so they are closed. The proxy learns of it only when it next
		// reads from them; a call sent before that goes out on the closed
		// connection and gets 502 (seen with scenarios side by side), so
		// wait until the proxy has closed its side too.
		for _, server := range ledger.vendors.vendor(host).servers {
			server.CloseClientConnections()
		}
		if !eventually(waitLimit, ledger.vendors.network.allClosed) {
			return failf("the proxy kept a connection to %s open after the vendor closed it", host)
		}
		return nil
	})
	sc.Step(`^the second call and the record of the vendor's new certificate are together at the start of the next batch$`, func() error {
		certificates, err := sut.certificateRecords(2)
		if err != nil {
			return err
		}
		calls := ledger.otlp.records()
		if len(certificates) != 2 || len(calls) != 2 {
			return failf("got %d certificate records and %d calls, want 2 of each", len(certificates), len(calls))
		}
		second, certificate := calls[1].attrs, certificates[1].attrs
		switch {
		case second["hotline.batch.id"] == calls[0].attrs["hotline.batch.id"]:
			return failf("both calls are in batch %v", second["hotline.batch.id"])
		case certificate["hotline.batch.id"] != second["hotline.batch.id"]:
			return failf("the new certificate is in batch %v, the second call in %v", certificate["hotline.batch.id"], second["hotline.batch.id"])
		case certificate["hotline.batch.index"] != int64(0) || second["hotline.batch.index"] != int64(1):
			return failf("the new certificate is at %v and the call at %v, want 0 and 1", certificate["hotline.batch.index"], second["hotline.batch.index"])
		}
		return pointsTo(second, certificates[1])
	})
	sc.Step(`^the file holds the certificate record that both calls point to$`, func() error {
		records, _, err := ledger.fileLedger()
		if err != nil {
			return err
		}
		var kept []string
		for _, r := range records {
			if r["tls.server.certificate_chain"] != nil {
				kept = append(kept, sprint(r["hotline.record.hash"]))
			}
		}
		calls := ledger.otlp.records()
		if len(kept) != 1 || len(calls) != 2 {
			return failf("the file holds %d certificate records and the exporter got %d calls, want 1 and 2", len(kept), len(calls))
		}
		for i, call := range calls {
			if got := sprint(call.attrs["hotline.vendor_certificate.record_hash"]); got != kept[0] {
				return failf("call %d points to %s, the file holds %s", i+1, got, kept[0])
			}
		}
		return nil
	})
	sc.Step(`^the certificate record's tls.server.certificate_chain is (swapped for another|an empty list|text that is not base64), and its hotline.record.hash recomputed$`, func(changed string) error {
		chain := map[string][]any{
			"swapped for another":     {base64.StdEncoding.EncodeToString(newAuthority().cert.Raw)},
			"an empty list":           {},
			"text that is not base64": {"not base64!"},
		}[changed]
		return ledger.changeFirstLine("hotline.vendor_certificate", func(line map[string]any) {
			line["attributes"].(map[string]any)["tls.server.certificate_chain"] = chain
			line["attributes"].(map[string]any)["hotline.record.hash"] = lineRecordHash(line)
		})
	})
	sc.Step(`^the call record's tls.server.hash.sha256 is changed, and its hotline.record.hash recomputed$`, func() error {
		return ledger.changeFirstLine("hotline.request", func(line map[string]any) {
			line["attributes"].(map[string]any)["tls.server.hash.sha256"] = strings.Repeat("AB", sha256.Size)
			line["attributes"].(map[string]any)["hotline.record.hash"] = lineRecordHash(line)
		})
	})
	// The calls still point to the certificate record by its kept hash.
	sc.Step(`^the certificate record's tls.server.hash.sha256 is changed, and its hotline.record.hash kept$`, func() error {
		return ledger.changeFirstLine("hotline.vendor_certificate", func(line map[string]any) {
			line["attributes"].(map[string]any)["tls.server.hash.sha256"] = strings.Repeat("AB", sha256.Size)
		})
	})
	sc.Step(`^every line of batch 0 is removed$`, func() error {
		lines, err := ledger.fileExport.folderLines()
		if err != nil {
			return err
		}
		first := ""
		for _, line := range lines {
			attrs, _ := line["attributes"].(map[string]any)
			if line["event"] == "hotline.ledger.batch" && sprint(attrs["hotline.batch.sequence"]) == "0" {
				first = sprint(attrs["hotline.batch.id"])
			}
		}
		if first == "" {
			return failf("no batch line has the sequence 0")
		}
		return ledger.keepLines(func(line map[string]any) bool {
			attrs, _ := line["attributes"].(map[string]any)
			return sprint(attrs["hotline.batch.id"]) != first
		})
	})
	sc.Step(`^the first batch record's signature no longer checks out$`, func() error {
		return ledger.changeBatchLine(0, func(line map[string]any) {
			line["attributes"].(map[string]any)["hotline.batch.version"] = "changed"
		})
	})
}

// lastCallAndChain is the last call record and the certificates its
// vendor showed.
func (sut *vendorCertificateSUT) lastCallAndChain() (map[string]any, [][]byte, error) {
	record, err := sut.ledger.otlp.lastRecord()
	if err != nil {
		return nil, nil, err
	}
	v := sut.ledger.vendors.vendors[sprint(record["server.address"])]
	if v == nil || len(v.chain) == 0 {
		return nil, nil, failf("no vendor %v shows certificates", record["server.address"])
	}
	return record, v.chain, nil
}

// certificateRecords waits until the first exporter has got at least n
// certificate records, and gives them all once the proxy has sent
// everything.
func (sut *vendorCertificateSUT) certificateRecords(n int) ([]receivedRecord, error) {
	receiver := sut.ledger.otlp.receivers[0]
	if !eventually(waitLimit, func() bool { return len(receiver.certificateRecords()) >= n }) {
		return nil, failf("the exporter got %d certificate records, want %d", len(receiver.certificateRecords()), n)
	}
	sut.ledger.proxy.settle()
	return receiver.certificateRecords(), nil
}

// fingerprint is a certificate's SHA-256 fingerprint as OpenTelemetry
// writes it: hexadecimal in capitals.
func fingerprint(der []byte) string {
	sum := sha256.Sum256(der)
	return strings.ToUpper(hex.EncodeToString(sum[:]))
}

// keeps checks that a certificate record keeps chain, as the vendor sent
// it, and names its first certificate's fingerprint, subject, issuer and
// expiry.
func keeps(certificate receivedRecord, chain [][]byte) error {
	leaf, err := x509.ParseCertificate(chain[0])
	if err != nil {
		return err
	}
	var wantChain []string
	for _, der := range chain {
		wantChain = append(wantChain, base64.StdEncoding.EncodeToString(der))
	}
	want := map[string]string{
		"tls.server.hash.sha256":       fingerprint(chain[0]),
		"tls.server.subject":           leaf.Subject.String(),
		"tls.server.issuer":            leaf.Issuer.String(),
		"tls.server.not_after":         leaf.NotAfter.UTC().Format(time.RFC3339),
		"tls.server.certificate_chain": fmt.Sprint(wantChain),
	}
	for name, value := range want {
		if got := sprint(certificate.attrs[name]); got != value {
			return failf("the certificate record's %s is %q, want %q", name, got, value)
		}
	}
	return nil
}

// pointsTo checks that a call record points to a certificate record by its
// hash.
func pointsTo(call map[string]any, certificate receivedRecord) error {
	got, want := sprint(call["hotline.vendor_certificate.record_hash"]), sprint(certificate.attrs["hotline.record.hash"])
	if got != want || want == "" {
		return failf("the record points to %q, want the certificate record's hash %q", got, want)
	}
	return nil
}
