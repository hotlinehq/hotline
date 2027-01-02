package notary

// Small tests of the notary that no scenario reaches: a vault that
// cannot make a key, which no config the proxy accepts gives, and an
// exporter with no room even in the places kept for batch records.

import (
	"bytes"
	"context"
	proxyconfig "hotline-proxy-config"
	"log/slog"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	"go.opentelemetry.io/otel/metric/noop"

	"hotline-proxy/internal/clock"
	"hotline-proxy/internal/config"
	"hotline-proxy/internal/evidence"
	"hotline-proxy/internal/export"
	"hotline-proxy/internal/vault"
)

var _ = Describe("A notary whose vault cannot make a key", func() {
	sut := notarySUT{}

	It("lets each batch go with a warning, and sends no batch certificate record", func() {
		sut.forHourlyKeyType("no-such-key-type")
		sut.CloseBatches(2)
		sut.Stop()
		Expect(sut.Logs()).To(ContainSubstring("could not sign a batch record, it is let go"))
		Expect(sut.FileText()).NotTo(ContainSubstring(evidence.BatchCertificateEvent))
	})

	It("still records a secure call that ends after its integration was removed", func() {
		sut.forHourlyKeyType("no-such-key-type")
		sut.RecordSecureCalls(1)
		sut.RemoveIntegration()
		sut.RecordSecureCalls(1)
		sut.Stop()
		Expect(strings.Count(sut.FileText(), "hotline.request")).To(Equal(2))
	})

	It("still records each call to a secure vendor, with the vendor's certificate once", func() {
		sut.forHourlyKeyType("no-such-key-type")
		sut.RecordSecureCalls(2)
		sut.Stop()
		Expect(strings.Count(sut.FileText(), "hotline.request")).To(Equal(2))
		Expect(strings.Count(sut.FileText(), `"hotline.vendor_certificate"`)).To(Equal(1))
	})
})

var _ = Describe("A batch certificate record sent again", func() {
	sut := notarySUT{}

	It("goes only to the exporter that had no room, as the same line, so the file holds it once", func() {
		sut.forAnOTLPExporterThatNeverTakesAnything()
		// 64 batch records fill the places the OTLP queue keeps for them.
		sut.CloseBatches(64)
		sut.AnHourPasses()
		// The new key's record finds no room in the OTLP queue, so each
		// batch sends it again, to the OTLP exporter alone.
		sut.CloseBatches(3)
		sut.Stop()
		Expect(sut.LinesOfTheNewestBatchCertificateRecord()).To(HaveLen(1))
	})
})

var _ = Describe("A batch certificate that cannot be read back", func() {
	sut := notarySUT{}

	It("gives no certificate, with a warning", func() {
		sut.forHourlyKeyType("")
		Expect(sut.ReadBatchCertificateOfAnAuthorityThatCannotBeRead()).To(BeFalse())
		Expect(sut.Logs()).To(ContainSubstring("cannot be read back; no batch certificate record is sent"))
	})
})

var _ = Describe("A relabel on a clock that has not moved", func() {
	sut := notarySUT{}

	It("still starts the new runs after the old ones, so verify tells them apart", func() {
		sut.forHourlyKeyType("")
		before := sut.RunStarted()
		sut.Relabel()
		Expect(sut.RunStarted()).To(Equal(before.Add(time.Microsecond)))
	})
})

// notarySUT is the notary, with a file exporter, maybe an OTLP
// exporter, a clock the test moves, and what the notary logged.
type notarySUT struct {
	notary    *Notary
	keys      *vaultKeys
	exporters *export.Exporters
	clock     *testClock
	dir       string
	logs      *bytes.Buffer
	mu        *sync.Mutex
	chain     *chain
	// stopped says the exporters were stopped.
	stopped bool
}

// forHourlyKeyType is a notary whose hourly keys are of keyType, with a
// file exporter.
func (s *notarySUT) forHourlyKeyType(keyType string) { s.start(keyType, nil) }

// forAnOTLPExporterThatNeverTakesAnything is a notary with a file exporter
// and an OTLP exporter whose collector never answers, so its queue, with
// room for 1 record and 64 batch records, fills.
func (s *notarySUT) forAnOTLPExporterThatNeverTakesAnything() {
	s.start("", []proxyconfig.Exporter{{
		Endpoint: "http://127.0.0.1:1", URL: &url.URL{Scheme: "http", Host: "127.0.0.1:1"}, QueueSize: 1,
		LogInterval: time.Hour, TraceInterval: time.Hour, Logs: true, Traces: true,
	}})
}

func (s *notarySUT) start(keyType string, otlp []proxyconfig.Exporter) {
	s.dir, s.logs, s.mu = GinkgoT().TempDir(), &bytes.Buffer{}, &sync.Mutex{}
	logger := slog.New(slog.NewTextHandler(lockedWriter{s.logs, s.mu}, nil))
	exporters, err := export.New(export.Setup{
		OTLP:   otlp,
		Files:  []proxyconfig.FileExporter{{Path: s.dir, MaxFileSize: 1 << 20, MaxFiles: 2, QueueMemory: 1 << 20}},
		Timing: export.Timing{Timeout: 100 * time.Millisecond},
		Logger: logger, Meter: noop.NewMeterProvider().Meter("test"),
	})
	Expect(err).WithOffset(2).NotTo(HaveOccurred())
	cfg := &config.Config{Ledger: proxyconfig.Ledger{Every: 10 * time.Second, Signing: proxyconfig.Signing{HourlyKeyType: keyType}}}
	s.clock = &testClock{now: time.Date(2026, 12, 4, 12, 0, 0, 0, time.UTC)}
	s.exporters = exporters
	s.keys = &vaultKeys{vault: vault.New(time.Hour, nil, nil, vault.HourlyKeys{Service: "hotline-proxy", Type: keyType}, s.clock.Now()), setup: vault.HourlyKeys{Service: "hotline-proxy", Type: keyType}}
	s.notary = New(s.clock, exporters, s.keys, cfg, "test", func() *config.Config { return cfg }, logger)
	s.chain, s.stopped = &chain{name: "checkout"}, false
	DeferCleanup(s.Stop)
}

// CloseBatches closes n empty batches of one chain, a second apart, and
// waits until each is signed and handed to the exporters.
func (s *notarySUT) CloseBatches(n int) {
	for range n {
		s.clock.pass(time.Second)
		s.notary.close(s.chain, false)
		s.notary.signing.Wait()
	}
}

// RecordSecureCalls records n calls of one integration to a vendor that
// showed the same certificate.
func (s *notarySUT) RecordSecureCalls(n int) {
	vendor := vault.New(time.Hour, nil, nil, vault.HourlyKeys{Service: "a vendor"}, s.clock.Now()).Signer(vault.HourlyKeys{Service: "a vendor"}, s.clock.Now())
	shown, err := batchCertificateOf(vendor)
	Expect(err).WithOffset(1).NotTo(HaveOccurred())
	for range n {
		s.notary.Record(context.Background(), s.notary.config(), "checkout", evidence.Call{At: s.clock.Now(), Observed: s.clock.Now()}, shown)
	}
}

// RemoveIntegration ends the chain of the calls, as a reload does.
func (s *notarySUT) RemoveIntegration() { s.notary.End("checkout") }

// ReadBatchCertificateOfAnAuthorityThatCannotBeRead reads the certificate
// of the notary's key under an authority that is not a certificate, and
// says whether it gave one.
func (s *notarySUT) ReadBatchCertificateOfAnAuthorityThatCannotBeRead() bool {
	signer := authoritiesOf{Signer: s.keys.SignerAt(s.clock.Now()), authorities: []string{"not a certificate"}}
	return s.notary.readBatchCertificate(signer) != nil
}

// RunStarted is when the notary's runs started.
func (s *notarySUT) RunStarted() time.Time {
	s.notary.mu.Lock()
	defer s.notary.mu.Unlock()
	return s.notary.runStarted
}

// Relabel relabels the notary at once, changing nothing else.
func (s *notarySUT) Relabel() { s.notary.Relabel(func() {}) }

// AnHourPasses moves the clock an hour, so the vault makes a new key.
func (s *notarySUT) AnHourPasses() { s.clock.pass(time.Hour) }

// Stop waits for the signing and gives the exporters a second to send.
func (s *notarySUT) Stop() {
	if s.stopped {
		return
	}
	s.stopped = true
	s.notary.signing.Wait()
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	// The OTLP collector never answers, so the stop may run out of time.
	_ = s.exporters.Shutdown(ctx)
}

// Logs is what the notary and the exporters logged.
func (s *notarySUT) Logs() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.logs.String()
}

// FileText is every line the file exporter wrote, in all its files.
func (s *notarySUT) FileText() string {
	names, err := filepath.Glob(filepath.Join(s.dir, "*.jsonl"))
	Expect(err).WithOffset(1).NotTo(HaveOccurred())
	folder, err := os.OpenRoot(s.dir)
	Expect(err).WithOffset(1).NotTo(HaveOccurred())
	defer func() { _ = folder.Close() }()
	var text strings.Builder
	for _, name := range names {
		b, err := folder.ReadFile(filepath.Base(name))
		Expect(err).WithOffset(1).NotTo(HaveOccurred())
		text.Write(b)
	}
	return text.String()
}

// LinesOfTheNewestBatchCertificateRecord are the lines the file holds for
// the newest key's batch certificate record.
func (s *notarySUT) LinesOfTheNewestBatchCertificateRecord() []string {
	fingerprint := s.notary.batchCertificate.Fingerprint
	var found []string
	for _, line := range strings.Split(s.FileText(), "\n") {
		if strings.Contains(line, evidence.BatchCertificateEvent) && strings.Contains(line, fingerprint) {
			found = append(found, line)
		}
	}
	return found
}

// testClock is a clock the test moves. Its timers never fire: the test
// closes batches itself.
type testClock struct {
	mu  sync.Mutex
	now time.Time
}

func (c *testClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.now
}

func (c *testClock) AfterFunc(time.Duration, func()) clock.Timer { return stoppedTimer{} }

func (c *testClock) pass(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.now = c.now.Add(d)
}

type stoppedTimer struct{}

func (stoppedTimer) Stop() bool { return true }

// lockedWriter writes to a buffer under a lock, as the exporters log from
// their own goroutines.
type lockedWriter struct {
	b  *bytes.Buffer
	mu *sync.Mutex
}

func (w lockedWriter) Write(p []byte) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.b.Write(p)
}

// vaultKeys are a vault's keys, made under one setup, as the proxy hands
// them to the notary.
type vaultKeys struct {
	vault *vault.Vault
	setup vault.HourlyKeys
}

func (k *vaultKeys) SignerAt(now time.Time) Signer { return k.vault.Signer(k.setup, now) }

// authoritiesOf is a signer whose authorities are others.
type authoritiesOf struct {
	Signer
	authorities []string
}

func (a authoritiesOf) Authorities() []string { return a.authorities }
