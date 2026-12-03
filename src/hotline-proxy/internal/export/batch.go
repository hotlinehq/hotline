package export

import (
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
// microseconds, as the signature covers them.
type Batch struct {
	ID       string
	At       time.Time
	Observed time.Time
	Attrs    []attribute.KeyValue
}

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
}

// lostBatch counts a batch record let go for an exporter in
// hotline.exporter.dropped.
func lostBatch(stats sendStats, labels attribute.Set) func() {
	return func() { stats.dropped.Add(context.Background(), 1, dropReason(labels, "queue_full")) }
}

// otlpBatchRecord writes a batch record as an OTLP log record.
func otlpBatchRecord(b Batch) []byte {
	return appendRecord(nil, BatchEvent, b.At, b.Observed, log.SeverityInfo, trace.SpanContext{}, "", b.Attrs)
}
