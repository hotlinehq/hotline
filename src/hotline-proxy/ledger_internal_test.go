package proxy

// Small tests of the ledger's book that no scenario reaches: a vault that
// cannot make a key, which no config the proxy accepts gives, and an
// exporter with no room even in the places kept for batch records.

import (
	"bytes"
	"context"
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

	"hotline-proxy/internal/config"
	"hotline-proxy/internal/export"
)

var _ = Describe("A book whose vault cannot make a key", func() {
	sut := bookSUT{}

	It("lets each batch go with a warning, and sends no batch certificate record", func() {
		sut.forHourlyKeyType("no-such-key-type")
		sut.CloseBatches(2)
		sut.Stop()
		Expect(sut.Logs()).To(ContainSubstring("could not sign a batch record, it is let go"))
		Expect(sut.FileText()).NotTo(ContainSubstring(export.BatchCertificateEvent))
	})
})

var _ = Describe("A batch certificate record sent again", func() {
	sut := bookSUT{}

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
	sut := bookSUT{}

	It("gives no certificate, with a warning", func() {
		sut.forHourlyKeyType("")
		Expect(sut.ReadBatchCertificateOfAnAuthorityThatCannotBeRead()).To(BeFalse())
		Expect(sut.Logs()).To(ContainSubstring("cannot be read back; no batch certificate record is sent"))
	})
})

// bookSUT is the ledger's book, with a file exporter, maybe an OTLP
// exporter, a clock the test moves, and what the book logged.
type bookSUT struct {
	book  *book
	clock *testClock
	dir   string
	logs  *bytes.Buffer
	mu    *sync.Mutex
	chain *chain
	// stopped says the exporters were stopped.
	stopped bool
}

// forHourlyKeyType is a book whose hourly keys are of keyType, with a
// file exporter.
func (s *bookSUT) forHourlyKeyType(keyType string) { s.start(keyType, nil) }

// forAnOTLPExporterThatNeverTakesAnything is a book with a file exporter
// and an OTLP exporter whose collector never answers, so its queue, with
// room for 1 record and 64 batch records, fills.
func (s *bookSUT) forAnOTLPExporterThatNeverTakesAnything() {
	s.start("", []config.Exporter{{
		Endpoint: "http://127.0.0.1:1", URL: &url.URL{Scheme: "http", Host: "127.0.0.1:1"}, QueueSize: 1,
		LogInterval: time.Hour, TraceInterval: time.Hour,
	}})
}

func (s *bookSUT) start(keyType string, otlp []config.Exporter) {
	s.dir, s.logs, s.mu = GinkgoT().TempDir(), &bytes.Buffer{}, &sync.Mutex{}
	logger := slog.New(slog.NewTextHandler(lockedWriter{s.logs, s.mu}, nil))
	exporters, err := export.New(export.Setup{
		OTLP:   otlp,
		Files:  []config.FileExporter{{Path: s.dir, MaxFileSize: 1 << 20, MaxFiles: 2, QueueMemory: 1 << 20}},
		Timing: export.Timing{Timeout: 100 * time.Millisecond},
		Logger: logger, Meter: noop.NewMeterProvider().Meter("test"),
	})
	Expect(err).WithOffset(2).NotTo(HaveOccurred())
	cfg := &config.Config{Ledger: config.Ledger{Every: 10 * time.Second, Signing: config.Signing{HourlyKeyType: keyType}}}
	s.clock = &testClock{now: time.Date(2026, 12, 4, 12, 0, 0, 0, time.UTC)}
	s.book = newBook(s.clock, exporters, cfg, "test", func() *config.Config { return cfg }, logger)
	s.chain, s.stopped = &chain{name: "checkout"}, false
	DeferCleanup(s.Stop)
}

// CloseBatches closes n empty batches of one chain, a second apart, and
// waits until each is signed and handed to the exporters.
func (s *bookSUT) CloseBatches(n int) {
	for range n {
		s.clock.pass(time.Second)
		s.book.close(s.chain, false)
		s.book.signing.Wait()
	}
}

// ReadBatchCertificateOfAnAuthorityThatCannotBeRead reads the certificate
// of the book's key under an authority that is not a certificate, and
// says whether it gave one.
func (s *bookSUT) ReadBatchCertificateOfAnAuthorityThatCannotBeRead() bool {
	signer := s.book.vault.Signer(hourlyKeys(config.Signing{}), s.clock.Now())
	signer.Authorities = []string{"not a certificate"}
	return s.book.readBatchCertificate(signer) != nil
}

// AnHourPasses moves the clock an hour, so the vault makes a new key.
func (s *bookSUT) AnHourPasses() { s.clock.pass(time.Hour) }

// Stop waits for the signing and gives the exporters a second to send.
func (s *bookSUT) Stop() {
	if s.stopped {
		return
	}
	s.stopped = true
	s.book.signing.Wait()
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	// The OTLP collector never answers, so the stop may run out of time.
	_ = s.book.exporters.Shutdown(ctx)
}

// Logs is what the book and the exporters logged.
func (s *bookSUT) Logs() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.logs.String()
}

// FileText is every line the file exporter wrote, in all its files.
func (s *bookSUT) FileText() string {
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
func (s *bookSUT) LinesOfTheNewestBatchCertificateRecord() []string {
	fingerprint := s.book.batchCertificate.fingerprint
	var found []string
	for _, line := range strings.Split(s.FileText(), "\n") {
		if strings.Contains(line, export.BatchCertificateEvent) && strings.Contains(line, fingerprint) {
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

func (c *testClock) AfterFunc(time.Duration, func()) Timer { return stoppedTimer{} }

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
