package proxy_test

import (
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"fmt"
	"slices"
	"strings"

	"github.com/cucumber/godog"
)

// vendorCertificatePrefix starts the name of each batch record attribute
// that keeps a vendor's certificates, the fingerprint after it.
const vendorCertificatePrefix = "hotline.batch.vendor_certificates."

// vendorCertificateSUT checks that the evidence names the certificate each
// vendor showed (Peter, 2026-12-02, Q13 and Q14).
type vendorCertificateSUT struct {
	ledger *ledgerSUT
}

func vendorCertificateSteps(sc *godog.ScenarioContext, ledger *ledgerSUT) {
	sut := &vendorCertificateSUT{ledger: ledger}
	sc.Step(`^the record's tls.server.hash.sha256 is the fingerprint of the vendor's certificate$`, func() error {
		record, err := ledger.otlp.lastRecord()
		if err != nil {
			return err
		}
		chain, err := sut.vendorChain(record)
		if err != nil {
			return err
		}
		if got, want := sprint(record["tls.server.hash.sha256"]), fingerprint(chain[0]); got != want {
			return failf("tls.server.hash.sha256 is %q, want %q", got, want)
		}
		return nil
	})
	sc.Step(`^the batch record keeps the vendor's certificates under their fingerprint$`, func() error {
		batches, err := ledger.waitBatches(1)
		if err != nil {
			return err
		}
		record, err := ledger.otlp.lastRecord()
		if err != nil {
			return err
		}
		chain, err := sut.vendorChain(record)
		if err != nil {
			return err
		}
		return keepsOnly(batches[0], chain)
	})
	sc.Step(`^the batch records keep the vendor's certificates in the first and the third, not the second$`, func() error {
		batches, err := ledger.waitBatches(3)
		if err != nil {
			return err
		}
		record, err := ledger.otlp.lastRecord()
		if err != nil {
			return err
		}
		chain, err := sut.vendorChain(record)
		if err != nil {
			return err
		}
		if err := keepsOnly(batches[0], chain); err != nil {
			return fmt.Errorf("the first: %w", err)
		}
		if kept := keptFingerprints(batches[1]); len(kept) > 0 {
			return failf("the second keeps %v, want none", kept)
		}
		if err := keepsOnly(batches[2], chain); err != nil {
			return fmt.Errorf("the third: %w", err)
		}
		return nil
	})
	sc.Step(`^the first batch record's vendor certificate is (swapped for another|an empty list|text that is not base64), and the batch record signed again$`, func(changed string) error {
		kept := map[string][]any{
			"swapped for another":     {base64.StdEncoding.EncodeToString(newAuthority().cert.Raw)},
			"an empty list":           {},
			"text that is not base64": {"not base64!"},
		}[changed]
		return ledger.changeBatchLine(0, func(line map[string]any) {
			attrs := line["attributes"].(map[string]any)
			for _, name := range keptFingerprints(receivedRecord{attrs: attrs}) {
				attrs[vendorCertificatePrefix+name] = kept
			}
			signAgain(line)
		})
	})
	sc.Step(`^the first batch record's vendor certificates are taken out, and the batch record signed again$`, func() error {
		return ledger.changeBatchLine(0, func(line map[string]any) {
			attrs := line["attributes"].(map[string]any)
			for _, name := range keptFingerprints(receivedRecord{attrs: attrs}) {
				delete(attrs, vendorCertificatePrefix+name)
			}
			signAgain(line)
		})
	})
	sc.Step(`^the first batch record's vendor certificates are kept, but its signature no longer checks out$`, func() error {
		return ledger.changeBatchLine(0, func(line map[string]any) {
			line["attributes"].(map[string]any)["hotline.batch.version"] = "changed"
		})
	})
}

// vendorChain is the certificates the vendor a record names showed.
func (sut *vendorCertificateSUT) vendorChain(record map[string]any) ([][]byte, error) {
	v := sut.ledger.vendors.vendors[sprint(record["server.address"])]
	if v == nil || len(v.chain) == 0 {
		return nil, failf("no vendor %v shows certificates", record["server.address"])
	}
	return v.chain, nil
}

// fingerprint is a certificate's SHA-256 fingerprint as OpenTelemetry
// writes it: hexadecimal in capitals.
func fingerprint(der []byte) string {
	sum := sha256.Sum256(der)
	return strings.ToUpper(hex.EncodeToString(sum[:]))
}

// keptFingerprints are the fingerprints a batch record keeps certificates
// under, sorted.
func keptFingerprints(batch receivedRecord) []string {
	var kept []string
	for name := range batch.attrs {
		if fp, ok := strings.CutPrefix(name, vendorCertificatePrefix); ok {
			kept = append(kept, fp)
		}
	}
	slices.Sort(kept)
	return kept
}

// keepsOnly checks that a batch record keeps chain, and only chain, under
// the fingerprint of its first certificate.
func keepsOnly(batch receivedRecord, chain [][]byte) error {
	want := fingerprint(chain[0])
	if kept := keptFingerprints(batch); !slices.Equal(kept, []string{want}) {
		return failf("the batch record keeps certificates under %v, want only %s", kept, want)
	}
	var wantChain []string
	for _, der := range chain {
		wantChain = append(wantChain, base64.StdEncoding.EncodeToString(der))
	}
	if got := fmt.Sprint(batch.attrs[vendorCertificatePrefix+want]); got != fmt.Sprint(wantChain) {
		return failf("the batch record keeps %s, want %s", got, fmt.Sprint(wantChain))
	}
	return nil
}
