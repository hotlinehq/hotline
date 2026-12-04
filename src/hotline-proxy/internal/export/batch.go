package export

import (
	"bytes"
	"cmp"
	"context"
	"time"

	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/log"
	"go.opentelemetry.io/otel/trace"

	"hotline-proxy/internal/ledger"
)

// batchRecordReserve is how many places every exporter's queue keeps for the
// ledger's batch records only, so a queue full of calls never refuses
// one (Peter, 2026-11-27).
const batchRecordReserve = 64

// Batch is a batch record, signed by the ledger once and the same for
// every exporter (Peter, 2026-12-03). At and Observed are cut to whole
// microseconds, as the signature covers them. Event is BatchEvent, or
// BatchCertificateEvent for the record that keeps the certificate batch
// records point to.
type Batch struct {
	ID       string
	Event    string
	At       time.Time
	Observed time.Time
	Attrs    []attribute.KeyValue
}

// event is the record's event name, BatchEvent unless set.
func (b Batch) event() string { return cmp.Or(b.Event, BatchEvent) }

// BatchRecord is a batch record as its signature covers it: every field
// the exporters send, with the resource they send it with. Its event is
// BatchEvent and its level INFO.
func (s *Exporters) BatchRecord(b Batch) ledger.Record {
	return ledger.Record{
		Attrs: b.Attrs, At: b.At, Observed: b.Observed,
		SeverityNumber: int(log.SeverityInfo), SeverityText: log.SeverityInfo.String(), Event: BatchEvent, Resource: s.resource,
	}
}

// Batch queues the ledger's signed batch record for every exporter that
// keeps the ledger, behind the records before it, in places kept for
// batch records, so a queue full of calls does not refuse it (Peter,
// 2026-11-27). signErr is why the ledger could not sign it: then no
// exporter gets it, a warning says so, and the chain shows the batch is
// missing. Batch never blocks.
func (s *Exporters) Batch(b Batch, signErr error) {
	if signErr != nil {
		s.logger.Warn("could not sign a batch record, it is let go", "batch", b.ID, "error", signErr.Error())
		return
	}
	s.queueBatchRecord(b)
}

// BatchCertificate queues the record that keeps the certificate of the
// ledger's hourly key, as Batch queues a batch record, ahead of the batch
// records that point to it. It is sent once for each hourly key, and a
// file exporter writes it again at the start of each new file, so every
// file holds the certificate of its batches (Peter, 2026-12-04, Q2 and
// Q3). It never blocks. It says whether every exporter took it: one that
// had no room needs it sent again, or no batch it signs can be checked
// (from the code review).
func (s *Exporters) BatchCertificate(at time.Time, attrs []attribute.KeyValue) bool {
	s.certificateMu.Lock()
	defer s.certificateMu.Unlock()
	b := Batch{Event: BatchCertificateEvent, At: at, Observed: at, Attrs: attrs}
	taken := true
	if s.certificatesTaken == nil {
		s.certificatesTaken = make([][]byte, len(s.batches))
	}
	for i, d := range s.batches {
		line := d.render(b)
		if bytes.Equal(s.certificatesTaken[i], line) {
			// Sent again for another exporter: this one has it.
			continue
		}
		if d.certificate != nil {
			d.certificate(line)
		}
		if !d.queue(line) {
			d.lost()
			taken = false
			continue
		}
		s.certificatesTaken[i] = line
	}
	return taken
}

// queueBatchRecord queues a batch record for every exporter that keeps
// the ledger.
func (s *Exporters) queueBatchRecord(b Batch) {
	for _, d := range s.batches {
		if !d.queue(d.render(b)) {
			d.lost()
		}
	}
}

// batchDestination is where one exporter's batch records go: they are written
// as the exporter writes records, queued, and sent and kept on disk like
// any record (Peter, 2026-11-27). A batch record the queue has no room
// for even in its reserved places is let go and counted.
type batchDestination struct {
	// queue queues a written batch record behind the records before it,
	// and says whether it found room.
	queue  func([]byte) bool
	render func(Batch) []byte
	// lost counts a batch record let go.
	lost func()
	// certificate, when set, is told each batch certificate record as it
	// is written, before it is queued.
	certificate func([]byte)
}

// lostBatch counts a batch record let go for an exporter in
// hotline.exporter.dropped.
func lostBatch(stats sendStats, labels attribute.Set) func() {
	return func() { stats.dropped.Add(context.Background(), 1, dropReason(labels, "queue_full")) }
}

// otlpBatchRecord writes a batch record as an OTLP log record.
func otlpBatchRecord(b Batch) []byte {
	return appendRecord(nil, b.event(), b.At, b.Observed, log.SeverityInfo, trace.SpanContext{}, "", b.Attrs)
}
