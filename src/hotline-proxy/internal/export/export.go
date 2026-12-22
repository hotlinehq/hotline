// Package export sends records and their traces over OTLP, and writes
// them to files and the console.
// Every exporter gets its own queue, so one that is down never holds up
// the others or the calls.
package export

import (
	"bytes"
	"cmp"
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	proxyconfig "hotline-proxy-config"
	"log/slog"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"sync/atomic"
	"time"

	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/metric"
	"go.opentelemetry.io/otel/sdk/resource"
	semconv "go.opentelemetry.io/otel/semconv/v1.43.0"

	"hotline-proxy/internal/callmetrics"
	"hotline-proxy/internal/clock"
	"hotline-proxy/internal/evidence"
	"hotline-proxy/internal/ledger"
	"hotline-proxy/internal/queuefiles"
)

// Timing says how long one send to an exporter may take, retries
// included. How often each exporter is sent to is in its config.
type Timing struct {
	Timeout time.Duration
}

// Service describes the proxy on every signal it sends.
type Service struct {
	Version    string
	InstanceID string
}

// Exporters takes finished calls and sends them to every exporter.
type Exporters struct {
	exporters []exporter
	// files are the folders every call is written to, one line per call.
	files []fileExporter
	// console, when set, prints every call to standard output.
	console *consoleExporter
	// batches are where the ledger's batch records go for each exporter
	// that takes records, the OTLP ones first, then the files.
	batches []batchDestination
	// certificatesTaken is, for each of batches, the last batch
	// certificate record it took, so one sent again for another exporter
	// is not queued twice there (from the code review). certificateMu
	// guards it.
	certificateMu     sync.Mutex
	certificatesTaken [][]byte
	logger            *slog.Logger
	// resource is the resource every exporter sends, the same for all of
	// them, as every record's hash covers it.
	resource []attribute.KeyValue
	// written is that resource as OTLP writes it, for each queued item.
	written []byte
	// lines holds buffers to write a call line in.
	lines sync.Pool
	// scratch holds buffers to write a record or a call's spans in,
	// before they are copied to their own exact size.
	scratch sync.Pool
	// observing reports the queues in the proxy's own numbers, until
	// Release or Shutdown.
	observing metric.Registration
	// released is set once Release has let go of the files, the console
	// and the queue folders, so Shutdown leaves them be.
	released bool
}

// exporter is the pipeline of one otlp exporter.
type exporter struct {
	// queue holds the written records and spans the written spans, both
	// sent with transport.
	queue     *Queue
	spans     *Queue
	transport *httpTransport
	// up is 1 while sends work, 0 from a failed send until one works, and
	// place names the exporter in the proxy's own numbers.
	up    *atomic.Int64
	place attribute.Set
	// lock holds the exporter's queueFolder, when it has one, until
	// Release puts what waits on disk and sets onDisk.
	folder string
	lock   *os.File
	onDisk bool
	// calls, when set, are the exporter's call metrics.
	calls *callMetrics
}

// fileExporter is one file exporter's queue of written lines and its
// writer.
type fileExporter struct {
	queue  *Queue
	writer *fileWriter
	up     *atomic.Int64
	place  attribute.Set
}

// fileInterval is how long a call line waits at most before it is
// written: short, so a line shows up at once, yet long enough to write
// many lines in one go under load (Peter, 2026-11-11).
const fileInterval = 100 * time.Millisecond

// fileQueueSize is how many calls wait for a file exporter at most.
const fileQueueSize = 10_000

// queueLockFile is held in an exporter's queueFolder while a proxy uses
// it.
const queueLockFile = "hotline.lock"

// Setup is what New needs: the exporters from the config, where the
// console writes, the roots TLS trusts, and how the proxy describes and
// times itself.
type Setup struct {
	// OTLP are the otlp exporters, Files the file exporters.
	OTLP  []proxyconfig.Exporter
	Files []proxyconfig.FileExporter
	// Console is nil when the config has no console exporter.
	Console *proxyconfig.ConsoleExporter
	Out     Console
	Roots   *x509.CertPool
	// Dialer opens the connections to the OTLP exporters' collectors: Go's
	// own when not set.
	Dialer  Dialer
	Service Service
	// Labels are the resource labels of the records section's transform
	// steps, on top of the proxy's own (Peter, 2026-11-25).
	Labels map[string]string
	Timing Timing
	Logger *slog.Logger
	Meter  metric.Meter
	// Clock times the call metrics' sends.
	Clock clock.Clock
}

// New starts one queue and sender per exporter. Nothing is sent to a
// exporter before the first record, so an exporter that is down does
// not stop the proxy from starting. TLS to an exporter trusts roots and
// the exporter's own CAs.
//
// Only the config says how to send: every option is set here, so the
// library never falls back to the OTEL_EXPORTER_OTLP_* environment
// variables.
//
// Each file exporter takes its folder's lock, so New fails with
// ErrFolderTaken when another proxy writes to the same folder. A failed
// New still gives a set, one that sends nowhere.
func New(setup Setup) (*Exporters, error) {
	asked := setup
	exporters, files, console, out, clockOf := setup.OTLP, setup.Files, setup.Console, setup.Out, setup.Clock
	roots, service, timing, logger, meter := setup.Roots, setup.Service, setup.Timing, setup.Logger, setup.Meter
	s := &Exporters{logger: logger}
	s.scratch.New = func() any {
		b := make([]byte, 0, 4096)
		return &b
	}
	s.lines.New = func() any { return &bytes.Buffer{} }
	stats := newSendStats(meter)
	s.resource = describe(service, setup.Labels).Attributes()
	s.written = resourceOf(s.resource)
	written := s.written
	for _, e := range files {
		writer, err := openFileWriter(e)
		if err != nil {
			s.closeFiles()
			return sendingNowhere(asked), err
		}
		up := &atomic.Int64{}
		up.Store(1)
		label := attribute.String("hotline.exporter", e.Path)
		setup := QueueSetup{
			ItemName: "records", ExporterName: e.Path, Size: fileQueueSize, Memory: e.QueueMemory, Interval: fileInterval,
			Logger: logger, ExporterUp: up,
			Counts: QueueCounts{Sent: stats.sent, Dropped: stats.dropped, Labels: attribute.NewSet(label, attribute.String("hotline.signal", "record"))},
			Send:   func(_ context.Context, lines [][]byte) error { return writer.write(lines) },
			Close:  func(context.Context) error { return writer.close() },
		}
		s.files = append(s.files, fileExporter{
			queue:  newMemoryQueue(setup),
			writer: writer,
			up:     up,
			place:  attribute.NewSet(label),
		})
	}
	for _, e := range exporters {
		t := newHTTPTransport(e, tlsFor(e, roots), setup.Dialer, service.Version)
		up := &atomic.Int64{}
		up.Store(1)
		setup := QueueSetup{ExporterName: e.Endpoint, Size: e.QueueSize, Logger: logger, ExporterUp: up}
		setup.Counts.Sent, setup.Counts.Dropped = stats.sent, stats.dropped
		logSetup := setup
		logSetup.ItemName = "records"
		logSetup.Counts.Labels = signalLabels(e, "record")
		logSetup.Interval = e.LogInterval
		spanSetup := setup
		spanSetup.ItemName = "spans"
		spanSetup.Counts.Labels = signalLabels(e, "span")
		spanSetup.Interval = e.TraceInterval
		spanSetup.Count = spansIn
		d := exporter{transport: t, up: up, place: attribute.NewSet(exporterLabel(e))}
		var err error
		logSetup.Disk, spanSetup.Disk, err = d.openDisk(e)
		if err == nil && e.Logs {
			d.queue, err = newItemQueue(records, t, timing.Timeout, logSetup)
		}
		if err == nil && e.Traces {
			d.spans, err = newItemQueue(spans, t, timing.Timeout, spanSetup)
		}
		if err != nil {
			s.exporters = append(s.exporters, d)
			s.closeAll()
			return sendingNowhere(asked), fmt.Errorf("exporter %s: the disk queue in %s: %w", e.Endpoint, e.QueueFolder, err)
		}
		if m := e.CallMetrics; m != nil {
			d.calls = &callMetrics{
				table: callmetrics.New(callmetrics.Settings{Delta: m.Delta, DropIdleAfter: m.DropIdleAfter, MaxSeries: m.MaxSeries}, clockOf.Now()),
				clock: clockOf, interval: m.Interval, resource: written, logger: logger, endpoint: e.Endpoint,
				send:    sendCallMetrics(t, timing.Timeout),
				counted: countCallMetrics(stats, signalLabels(e, "metric"), up),
			}
			d.calls.start()
		}
		s.exporters = append(s.exporters, d)
		if d.queue != nil {
			s.batches = append(s.batches, batchDestination{
				queue:  d.queue.addBatchRecord,
				render: func(b evidence.Batch) []byte { return appendEntry(nil, written, otlpBatchRecord(b)) },
				lost:   lostBatch(stats, attribute.NewSet(exporterLabel(e), attribute.String("hotline.signal", "batch"))),
			})
		}
	}
	for i := range s.files {
		f := &s.files[i]
		s.batches = append(s.batches, batchDestination{
			queue: f.queue.addBatchRecord,
			render: func(b evidence.Batch) []byte {
				buf := &bytes.Buffer{}
				appendBatchLine(buf, s.resource, b)
				return buf.Bytes()
			},
			lost:        lostBatch(stats, attribute.NewSet(attribute.String("hotline.exporter", f.writer.e.Path), attribute.String("hotline.signal", "batch"))),
			certificate: f.writer.queuedCertificate,
		})
	}
	if console != nil {
		up := &atomic.Int64{}
		up.Store(1)
		label := attribute.String("hotline.exporter", "console")
		s.console = newConsole(console, out, QueueSetup{
			ItemName: "calls", ExporterName: "console", Size: consoleQueueSize, Interval: fileInterval, Eager: true,
			Logger: logger, ExporterUp: up,
			Counts: QueueCounts{Sent: stats.sent, Dropped: stats.dropped, Labels: attribute.NewSet(label, attribute.String("hotline.signal", "record"))},
		})
	}
	s.observing = observeExporters(meter, s.exporters, s.local())
	return s, nil
}

// sendingNowhere is a set with no exporters, which a failed New gives so
// its caller always has a set to hand calls to.
func sendingNowhere(setup Setup) *Exporters {
	// With no exporter, New has nothing that can fail.
	s, _ := New(Setup{Service: setup.Service, Labels: setup.Labels, Logger: setup.Logger, Meter: setup.Meter, Clock: setup.Clock})
	return s
}

// local are the exporters on this machine: the files and the console.
func (s *Exporters) local() []fileExporter {
	if s.console == nil {
		return s.files
	}
	return append(slices.Clip(s.files), s.console.fileExporter)
}

// closeFiles lets go of the folders taken so far, when New fails.
func (s *Exporters) closeFiles() {
	for _, f := range s.files {
		_ = f.queue.Shutdown(context.Background())
	}
}

// closeAll stops every queue started so far and lets go of their folders,
// when New fails.
func (s *Exporters) closeAll() {
	ctx, cancel := context.WithCancel(context.Background())
	// Nothing has been sent yet; what waits stays on disk.
	cancel()
	for _, d := range s.exporters {
		for _, q := range []*Queue{d.queue, d.spans} {
			if q != nil {
				_ = q.Shutdown(ctx)
			}
		}
		if d.calls != nil {
			d.calls.shutdown(ctx)
		}
		if d.lock != nil {
			_ = d.lock.Close()
		}
		d.transport.close()
	}
	s.closeFiles()
}

// openDisk takes an exporter's queueFolder, with its lock, and gives
// where its records and its spans go when memory is full: no folder when
// the config names none.
func (d *exporter) openDisk(e proxyconfig.Exporter) (QueueDisk, QueueDisk, error) {
	if e.QueueFolder == "" {
		return QueueDisk{}, QueueDisk{}, nil
	}
	lock, err := os.OpenFile(filepath.Join(e.QueueFolder, queueLockFile), os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return QueueDisk{}, QueueDisk{}, err
	}
	if err := lockExclusive(lock); err != nil {
		_ = lock.Close()
		return QueueDisk{}, QueueDisk{}, ErrFolderTaken
	}
	d.folder, d.lock = e.QueueFolder, lock
	budget := queuefiles.NewBudget(e.QueueDisk)
	return QueueDisk{Folder: filepath.Join(e.QueueFolder, "records"), Budget: budget},
		QueueDisk{Folder: filepath.Join(e.QueueFolder, "spans"), Budget: budget}, nil
}

// ServiceName is the service.name every exporter sends records with: the
// proxy's own, or the one the config's labels give it. A batch key's
// certificate names it.
func (s *Exporters) ServiceName() string {
	// The resource always holds service.name.
	return s.label(semconv.ServiceNameKey)
}

// ServiceInstanceID is the resource's service.instance.id: the label the
// config gives it, or the proxy's own id for this run.
func (s *Exporters) ServiceInstanceID() string {
	// The resource always holds service.instance.id.
	return s.label(semconv.ServiceInstanceIDKey)
}

// label is the value of the resource label key, which the resource holds.
// It only reads: attribute.NewSet would sort the labels in place, while a
// batch record that carries them may be being written.
func (s *Exporters) label(key attribute.Key) string {
	i := slices.IndexFunc(s.resource, func(kv attribute.KeyValue) bool { return kv.Key == key })
	return s.resource[i].Value.AsString()
}

// describe is the resource the proxy's signals go with: its own labels,
// with the config's labels on top. The config has refused service.version.
func describe(service Service, labels map[string]string) *resource.Resource {
	attrs := []attribute.KeyValue{
		// Every signal is Hotline's, so a query finds it by its
		// namespace: Grafana Cloud keeps no instrumentation scope (Peter,
		// 2026-12-19). The config refuses another.
		semconv.ServiceNamespace("hotline"),
		semconv.ServiceName("hotline-proxy"),
		semconv.ServiceVersion(service.Version),
		semconv.ServiceInstanceID(service.InstanceID),
	}
	for _, name := range slices.Sorted(maps.Keys(labels)) {
		attrs = append(attrs, attribute.String(name, labels[name]))
	}
	// A later label with the same name wins.
	return resource.NewSchemaless(attrs...)
}

// A busy exporter is tried again, first after about a second, then at
// most every few seconds, until the send's time is up.
const (
	retryFirst = time.Second
	retryMost  = 5 * time.Second
)

// tlsFor is the TLS setup for an exporter, nil for a plain one.
func tlsFor(e proxyconfig.Exporter, roots *x509.CertPool) *tls.Config {
	if e.URL.Scheme != "https" {
		return nil
	}
	return exporterTLS(e, roots)
}

// Call queues one call for every exporter: its record and its spans for
// each OTLP exporter, one line for each file, and its
// lines on the console. It never blocks: a full queue refuses what is new.
func (s *Exporters) Call(_ context.Context, c evidence.Call) {
	// The count comes first, so whoever gets the record finds its call
	// counted.
	s.countCall(c)
	// A record or spans no exporter gets are not written at all.
	if s.gets(func(d exporter) bool { return d.queue != nil }) {
		s.record(c)
	}
	if s.gets(func(d exporter) bool { return d.spans != nil }) {
		s.trace(c.Trace, c.Spans)
	}
	// The file exporters' line, with every header when content is full.
	var line []byte
	if len(s.files) > 0 {
		line = s.line(c, true)
		for _, f := range s.files {
			s.add(f.queue, c, line)
		}
	}
	switch {
	case s.console == nil:
	case c.Event == evidence.VendorCertificateEvent:
		// A vendor's certificate is evidence for the calls, not a call:
		// the console shows the calls, in text and in JSON.
	case s.console.out.JSON:
		// The record every exporter gets, never content: full. It is the
		// file exporters' line when that has no more.
		if line == nil || c.Content != nil {
			line = s.line(c, false)
		}
		s.console.queue.Add(terminalSafe(line))
	default:
		if lines := s.console.lines(c); lines != nil {
			s.console.queue.Add(lines)
		}
	}
}

// add queues a record's line: a vendor's certificate in the places kept
// for the ledger's batch records, as the calls after it point to it, and
// any other record as a call. A queue with no room drops it; the
// exporter's own numbers count it.
func (*Exporters) add(q *Queue, c evidence.Call, line []byte) {
	if c.Event == evidence.VendorCertificateEvent {
		q.addBatchRecord(line)
		return
	}
	q.Add(line)
}

// line is the call as one line of JSON.
func (s *Exporters) line(c evidence.Call, withContent bool) []byte {
	buf := s.lines.Get().(*bytes.Buffer)
	buf.Reset()
	appendLine(buf, s.resource, c, withContent)
	line := slices.Clone(buf.Bytes())
	s.lines.Put(buf)
	return line
}

// event is the record's event name.
func callEvent(c evidence.Call) string { return cmp.Or(c.Event, evidence.CallEvent) }

// LedgerRecord is the call's record as its hash covers it: every field the
// exporters send, as they send it. c.Attrs must not hold the hash yet.
//
// The hash and the two writers, appendRecord and appendLine, read the same
// Call, and the same helpers for what they work out: event and the level
// in c.Severity. A record carries no trace flags: they are on the call's
// spans (Peter, 2026-11-29).
func (s *Exporters) LedgerRecord(c evidence.Call) ledger.Record {
	severity := c.Severity
	return ledger.Record{
		Attrs: c.Attrs, At: c.At, Observed: c.Observed,
		TraceID: c.Trace.TraceID().String(), SpanID: c.Trace.SpanID().String(),
		SeverityNumber: int(severity), SeverityText: severity.String(), Event: callEvent(c), Body: c.Body,
		Resource: s.resource,
	}
}

// record queues one log record for every OTLP exporter. It never
// blocks: a full queue refuses the new record.
// The record is written once, for every exporter.
func (s *Exporters) record(c evidence.Call) {
	scratch := s.scratch.Get().(*[]byte)
	b := appendRecord((*scratch)[:0], callEvent(c), c.At, c.Observed, c.Severity, c.Trace, c.Body, c.Attrs)
	written := appendEntry(nil, s.written, b)
	*scratch = b
	s.scratch.Put(scratch)
	for _, d := range s.exporters {
		if d.queue != nil {
			s.add(d.queue, c, written)
		}
	}
}

// gets says whether any OTLP exporter gets a signal.
func (s *Exporters) gets(signal func(exporter) bool) bool {
	return slices.ContainsFunc(s.exporters, signal)
}

// countCall counts a call in the call metrics of every exporter that gets
// them, at its record's observed time, when the call ended. Only calls are counted: a
// vendor's certificate, a session or a probe is not one.
func (s *Exporters) countCall(c evidence.Call) {
	if callEvent(c) != evidence.CallEvent {
		return
	}
	for _, d := range s.exporters {
		if d.calls != nil {
			d.calls.table.Record(c.Attrs, c.Trace, c.Observed)
		}
	}
}

// Release lets go of everything a set of exporters built from the next
// config may take, so that set can start while this one still sends what
// it holds (Peter, 2026-12-20). The files and the console write what
// waits for them within the time ctx allows, and each exporter with a
// queueFolder puts what waits in its memory on its disk, sending nothing,
// and lets go of the folder: the next set sends it from there. That is
// only for a folder kept says the next set takes; an exporter whose
// folder no exporter of the next set names keeps its folder and sends
// what it holds at Shutdown, so nothing is left on a disk nobody reads.
// No call may be handed to this set once Release starts; Shutdown then
// sends what the other exporters still hold.
func (s *Exporters) Release(ctx context.Context, kept func(folder string) bool) error {
	errs := []error{s.observing.Unregister()}
	// Nothing is sent from a queue folder now: what waits goes to disk.
	toDisk, cancel := context.WithCancel(ctx)
	cancel()
	for i := range s.exporters {
		d := &s.exporters[i]
		if d.lock == nil || !kept(d.folder) {
			continue
		}
		for _, q := range []*Queue{d.queue, d.spans} {
			if q != nil {
				errs = append(errs, q.Shutdown(toDisk))
			}
		}
		errs = append(errs, d.lock.Close())
		d.lock, d.onDisk = nil, true
	}
	for _, f := range s.local() {
		errs = append(errs, f.queue.Shutdown(ctx))
	}
	s.released = true
	return errors.Join(errs...)
}

// Shutdown sends what is still queued, within the time ctx allows.
func (s *Exporters) Shutdown(ctx context.Context) error {
	// The queues stay observed, so the proxy's own numbers sent last
	// still show them; a set a reload left was unobserved by Release.
	var errs []error
	for _, d := range s.exporters {
		for _, q := range []*Queue{d.queue, d.spans} {
			if q != nil && !d.onDisk {
				errs = append(errs, q.Shutdown(ctx))
			}
		}
		if d.calls != nil {
			d.calls.shutdown(ctx)
		}
		d.transport.close()
		if d.lock != nil {
			errs = append(errs, d.lock.Close())
		}
	}
	if !s.released {
		for _, f := range s.local() {
			errs = append(errs, f.queue.Shutdown(ctx))
		}
	}
	return errors.Join(errs...)
}
