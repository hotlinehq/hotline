package proxy_test

import (
	"bytes"
	"compress/gzip"
	"io"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/cucumber/godog"
)

// batchCertificateSUT checks that the ledger keeps its hourly key's
// certificate in a record of its own, one for each hourly key, that batch
// records point to by its fingerprint, and that verify finds it there
// (Peter, 2026-12-04, Q1 to Q3).
type batchCertificateSUT struct {
	ledger *ledgerSUT
	otlp   *otlpSUT
	result *verified
}

func batchCertificateSteps(sc *godog.ScenarioContext, ledger *ledgerSUT, otlp *otlpSUT, result *verified) {
	sut := &batchCertificateSUT{ledger: ledger, otlp: otlp, result: result}
	sc.Step(`^the exporter got (\d+) batch certificate records? and (\d+) batch records$`, func(certificates, batches int) error {
		_, err := sut.certificatesAndBatches(certificates, batches)
		return err
	})
	sc.Step(`^both batch records point to the batch certificate record by its tls.server.hash.sha256$`, func() error {
		kept, err := sut.certificatesAndBatches(1, 2)
		if err != nil {
			return err
		}
		return sut.eachPointsToItsHour(kept)
	})
	sc.Step(`^the batch certificate record has no trace and no place in a batch$`, sut.isOutsideEveryBatch)
	sc.Step(`^the batch certificate record names the certificate's subject, issuer and expiry$`, sut.namesItsCertificate)
	sc.Step(`^no batch record holds hotline.batch.certificate or hotline.batch.authorities$`, sut.batchRecordsHoldNoCertificate)
	sc.Step(`^the exporter got (\d+) batch certificate records, and each batch record points to the one of its hour$`, func(n int) error {
		kept, err := sut.certificatesAndBatches(n, n)
		if err != nil {
			return err
		}
		return sut.eachPointsToItsHour(kept)
	})
	sc.Step(`^the file holds the batch certificate record before the first batch record$`, func() error {
		sut.ledger.proxy.settle()
		lines, err := sut.ledger.fileExport.folderLines()
		if err != nil {
			return err
		}
		events := make([]string, len(lines))
		for i, line := range lines {
			events[i] = sprint(line["event"])
		}
		certificate, batch := slices.Index(events, "hotline.batch_certificate"), slices.Index(events, "hotline.ledger.batch")
		if certificate < 0 || batch < 0 || certificate > batch {
			return failf("the batch certificate record is line %d and the first batch record line %d", certificate+1, batch+1)
		}
		return nil
	})
	sc.Step(`^every file of the folder holds the batch certificate record that each of its batch records points to, before them$`, func() error {
		files, err := sut.files()
		if err != nil {
			return err
		}
		if len(files) < 3 {
			return failf("the folder has %d files, want 3 or more", len(files))
		}
		for name, lines := range files {
			kept := map[any]bool{}
			for _, line := range lines {
				attrs, _ := line["attributes"].(map[string]any)
				switch line["event"] {
				case "hotline.batch_certificate":
					kept[attrs["tls.server.hash.sha256"]] = true
				case "hotline.ledger.batch":
					if !kept[attrs["tls.server.hash.sha256"]] {
						return failf("%s holds batch %v, and no batch certificate record before it that it points to", name, attrs["hotline.batch.sequence"])
					}
				}
			}
		}
		return nil
	})
	sc.Step(`^every copy of the batch certificate record has the log.record.uid the OTLP exporter got$`, sut.everyCopyHasTheSentUID)
	sc.Step(`^every batch certificate record is removed$`, func() error {
		return sut.ledger.keepLines(func(line map[string]any) bool { return line["event"] != "hotline.batch_certificate" })
	})
	sc.Step(`^the batch certificate record's (tls.server.subject|tls.server.issuer|tls.server.not_after) is changed$`, func(name string) error {
		return sut.ledger.changeFirstLine("hotline.batch_certificate", func(line map[string]any) {
			attrs := line["attributes"].(map[string]any)
			attrs[name] = sprint(attrs[name]) + "0"
		})
	})
	sc.Step(`^the batch certificate record's (tls.server.certificate_chain is swapped for another|tls.server.certificate_chain is an empty list|tls.server.hash.sha256 is changed)$`, func(change string) error {
		return sut.ledger.changeFirstLine("hotline.batch_certificate", func(line map[string]any) {
			attrs := line["attributes"].(map[string]any)
			switch change {
			case "tls.server.certificate_chain is swapped for another":
				other, _ := testCertificate("hotline-proxy", time.Now(), time.Now().Add(time.Hour), true)
				attrs["tls.server.certificate_chain"] = []any{other}
			case "tls.server.certificate_chain is an empty list":
				attrs["tls.server.certificate_chain"] = []any{}
			default:
				attrs["tls.server.hash.sha256"] = strings.Repeat("AB", 32)
			}
		})
	})
	sc.Step(`^a copy of the batch certificate record is added at the end, with another authority after the certificate$`, func() error {
		lines, err := sut.ledger.fileExport.folderLines()
		if err != nil {
			return err
		}
		for _, line := range lines {
			if line["event"] != "hotline.batch_certificate" {
				continue
			}
			copied := maps.Clone(line)
			attrs := maps.Clone(line["attributes"].(map[string]any))
			other, _ := testCertificate("another authority", time.Now(), time.Now().Add(time.Hour), true)
			attrs["tls.server.certificate_chain"] = append(slices.Clone(attrs["tls.server.certificate_chain"].([]any)), other)
			copied["attributes"] = attrs
			return sut.ledger.writeLines(append(lines, copied))
		}
		return failf("the folder has no batch certificate record")
	})
	sc.Step(`^the problems hold none with code (\S+)$`, func(code string) error {
		report, err := sut.result.json()
		if err != nil {
			return err
		}
		problems, _ := report["problems"].([]any)
		for _, p := range problems {
			if problem, _ := p.(map[string]any); problem["code"] == code {
				return failf("the problems hold one with code %s: %v", code, problem["message"])
			}
		}
		return nil
	})
	sc.Step(`^the (\d+) oldest files of the folder are removed$`, func(n int) error {
		rotated, err := filepath.Glob(filepath.Join(sut.ledger.fileExport.folder(0), "calls-*"))
		if err != nil {
			return err
		}
		if len(rotated) <= n {
			return failf("the folder has %d rotated files, want more than %d", len(rotated), n)
		}
		// Their names hold the time they were rotated, so the oldest sort
		// first.
		slices.Sort(rotated)
		for _, name := range rotated[:n] {
			if err := os.Remove(name); err != nil {
				return err
			}
		}
		return nil
	})
}

// keptAndBatches are the batch certificate records and the batch records
// the first exporter got.
type keptAndBatches struct {
	certificates, batches []receivedRecord
}

// certificatesAndBatches waits until the first exporter has got at least
// batches batch records, and checks that it got exactly certificates batch
// certificate records by then.
func (sut *batchCertificateSUT) certificatesAndBatches(certificates, batches int) (keptAndBatches, error) {
	got, err := sut.ledger.waitBatches(batches)
	if err != nil {
		return keptAndBatches{}, err
	}
	kept := keptAndBatches{certificates: sut.ledger.batchCertificates(), batches: got}
	if len(kept.certificates) != certificates {
		return kept, failf("the exporter got %d batch certificate records, want %d", len(kept.certificates), certificates)
	}
	return kept, nil
}

// eachPointsToItsHour checks that each batch record points to a batch
// certificate record, by its tls.server.hash.sha256, whose certificate's
// hour holds the batch's time and whose key signed it.
func (sut *batchCertificateSUT) eachPointsToItsHour(kept keptAndBatches) error {
	for _, b := range kept.batches {
		certificate, err := certificateOf(b, kept.certificates)
		if err != nil {
			return err
		}
		at := time.Unix(0, int64(b.timestamp)) //nolint:gosec // a time in nanoseconds fits
		if at.Before(certificate.NotBefore) || at.After(certificate.NotAfter) {
			return failf("batch %v at %v points to a certificate valid from %v to %v", b.attrs["hotline.batch.sequence"], at, certificate.NotBefore, certificate.NotAfter)
		}
		if err := checkSigned(b, kept.certificates); err != nil {
			return err
		}
	}
	return nil
}

// files are the lines of every file of the file exporter's folder, by
// file name, read whole once the proxy has stopped.
func (sut *batchCertificateSUT) files() (map[string][]map[string]any, error) {
	sut.ledger.proxy.settle()
	names, err := filepath.Glob(filepath.Join(sut.ledger.fileExport.folder(0), "calls*.jsonl*"))
	if err != nil {
		return nil, err
	}
	files := map[string][]map[string]any{}
	for _, name := range names {
		data, err := os.ReadFile(name) //nolint:gosec // a test folder
		if err != nil {
			return nil, err
		}
		if strings.HasSuffix(name, ".gz") {
			z, err := gzip.NewReader(bytes.NewReader(data))
			if err != nil {
				return nil, err
			}
			if data, err = io.ReadAll(z); err != nil {
				return nil, err
			}
		}
		lines, err := parseLines(data)
		if err != nil {
			return nil, err
		}
		files[filepath.Base(name)] = lines
	}
	return files, nil
}

// isOutsideEveryBatch says the one batch certificate record has no trace
// and no place in a batch.
func (sut *batchCertificateSUT) isOutsideEveryBatch() error {
	kept, err := sut.certificatesAndBatches(1, 1)
	if err != nil {
		return err
	}
	certificate := kept.certificates[0]
	if strings.Trim(certificate.traceID, "0") != "" || strings.Trim(certificate.spanID, "0") != "" {
		return failf("the batch certificate record is in the trace %s, span %s", certificate.traceID, certificate.spanID)
	}
	for _, name := range []string{"hotline.batch.id", "hotline.batch.index", "hotline.record.hash", "hotline.trace.hash"} {
		if value, found := certificate.attrs[name]; found {
			return failf("the batch certificate record has %s %v", name, value)
		}
	}
	return nil
}

// namesItsCertificate says the batch certificate record names its
// certificate's subject, issuer and expiry as the certificate does.
func (sut *batchCertificateSUT) namesItsCertificate() error {
	kept, err := sut.certificatesAndBatches(1, 1)
	if err != nil {
		return err
	}
	chain, err := chainOf(kept.batches[0], kept.certificates)
	if err != nil {
		return err
	}
	want := map[string]string{
		"tls.server.subject":   chain[0].Subject.String(),
		"tls.server.issuer":    chain[0].Issuer.String(),
		"tls.server.not_after": chain[0].NotAfter.UTC().Format(time.RFC3339),
	}
	for name, value := range want {
		if got := sprint(kept.certificates[0].attrs[name]); got != value {
			return failf("the batch certificate record's %s is %q, want %q", name, got, value)
		}
	}
	return nil
}

// batchRecordsHoldNoCertificate says no batch record holds the
// certificate or the authorities itself.
func (sut *batchCertificateSUT) batchRecordsHoldNoCertificate() error {
	kept, err := sut.certificatesAndBatches(1, 1)
	if err != nil {
		return err
	}
	for _, b := range kept.batches {
		for _, name := range []string{"hotline.batch.certificate", "hotline.batch.authorities"} {
			if _, found := b.attrs[name]; found {
				return failf("a batch record holds %s", name)
			}
		}
	}
	return nil
}

// everyCopyHasTheSentUID says every copy of the batch certificate record in
// the folder has the log.record.uid of the one the OTLP exporter got, so a
// file started again keeps the record's id.
func (sut *batchCertificateSUT) everyCopyHasTheSentUID() error {
	sent := sut.otlp.first().batchCertificateRecords()
	if len(sent) != 1 {
		return failf("the OTLP exporter got %d batch certificate records, want 1", len(sent))
	}
	want := sent[0].attrs["log.record.uid"]
	files, err := sut.files()
	if err != nil {
		return err
	}
	copies := 0
	for name, lines := range files {
		for _, line := range lines {
			if line["event"] != "hotline.batch_certificate" {
				continue
			}
			copies++
			if got := line["attributes"].(map[string]any)["log.record.uid"]; want == nil || got != want {
				return failf("%s holds the batch certificate record with log.record.uid %v, the OTLP exporter's has %v", name, got, want)
			}
		}
	}
	if copies < 2 {
		return failf("the folder holds %d copies of the batch certificate record, want 2 or more", copies)
	}
	return nil
}
