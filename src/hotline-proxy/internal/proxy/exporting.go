package proxy

import (
	"context"
	"reflect"
	"sync"
	"time"

	"go.opentelemetry.io/otel/attribute"

	"hotline-proxy/internal/config"
	"hotline-proxy/internal/evidence"
	"hotline-proxy/internal/export"
	"hotline-proxy/internal/ledger"
)

// exporting hands every record and batch to the exporters of the config
// in use, and moves to the exporters of a new config on a reload (Peter,
// 2026-12-20). Every set it builds sends the same resource, the one of
// the config the proxy started with, so a record's hash covers the same
// fields whichever set sends it: a change to the records labels needs a
// restart.
type exporting struct {
	// mu is held to read while a record or batch is handed over, and to
	// write while the sets change.
	mu    sync.RWMutex
	set   *export.Exporters
	build func(*config.Config) (*export.Exporters, error)

	// certificateMu guards the last batch certificate record the notary
	// sent, which a new set is sent ahead of its first batch record, so
	// each exporter keeps the key that signs the batches it gets.
	certificateMu sync.Mutex
	certificate   *batchCertificate
	resend        bool
}

// batchCertificate is the record that keeps an hourly key's certificate.
type batchCertificate struct {
	at    time.Time
	attrs []attribute.KeyValue
}

// newExporting starts the exporters of cfg.
func newExporting(cfg *config.Config, build func(*config.Config) (*export.Exporters, error)) (*exporting, error) {
	set, err := build(cfg)
	if err != nil {
		return nil, err
	}
	return &exporting{set: set, build: build}, nil
}

// sameExporters says whether two configs send to the same exporters.
func sameExporters(old, cfg *config.Config) bool {
	return reflect.DeepEqual(old.Exporters, cfg.Exporters) && reflect.DeepEqual(old.FileExporters, cfg.FileExporters) && reflect.DeepEqual(old.Console, cfg.Console)
}

// change moves to the exporters of cfg when they differ from those of
// old, and gives the set it left, still sending what it holds, for the
// caller to shut down. The old set first lets go of its files and queue
// folders, which the new one may take; ctx bounds how long its files may
// take to write what waits. When the new set cannot start, the old
// config's exporters start again and the error says why.
func (e *exporting) change(ctx context.Context, old, cfg *config.Config) (*export.Exporters, error) {
	if sameExporters(old, cfg) {
		return nil, nil
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	left := e.set
	_ = left.Release(ctx)
	set, err := e.build(cfg)
	if err != nil {
		// The old exporters took these files and folders a moment ago.
		back, backErr := e.build(old)
		if backErr != nil {
			// Not even those start again: records go nowhere until a
			// config whose exporters start.
			back, _ = e.build(&config.Config{})
		}
		set = back
	}
	e.set = set
	e.certificateMu.Lock()
	e.resend = e.certificate != nil
	e.certificateMu.Unlock()
	return left, err
}

// shutdown sends what the exporters in use still hold.
func (e *exporting) shutdown(ctx context.Context) error {
	e.mu.RLock()
	defer e.mu.RUnlock()
	return e.set.Shutdown(ctx)
}

// ServiceName is the service.name every set sends.
func (e *exporting) ServiceName() string {
	e.mu.RLock()
	defer e.mu.RUnlock()
	return e.set.ServiceName()
}

// ServiceInstanceID is the service.instance.id every set sends.
func (e *exporting) ServiceInstanceID() string {
	e.mu.RLock()
	defer e.mu.RUnlock()
	return e.set.ServiceInstanceID()
}

// LedgerRecord is a record as its hash covers it.
func (e *exporting) LedgerRecord(c evidence.Call) ledger.Record {
	e.mu.RLock()
	defer e.mu.RUnlock()
	return e.set.LedgerRecord(c)
}

// Call sends a record and its steps to the exporters in use.
func (e *exporting) Call(ctx context.Context, c evidence.Call) {
	e.mu.RLock()
	defer e.mu.RUnlock()
	e.set.Call(ctx, c)
}

// BatchRecord is a batch record as its signature covers it.
func (e *exporting) BatchRecord(b evidence.Batch) ledger.Record {
	e.mu.RLock()
	defer e.mu.RUnlock()
	return e.set.BatchRecord(b)
}

// Batch sends a batch record, after the last key certificate when the
// exporters changed since it was sent.
func (e *exporting) Batch(b evidence.Batch, signErr error) {
	e.mu.RLock()
	defer e.mu.RUnlock()
	e.certificateMu.Lock()
	if e.resend {
		// A set with no room tries again ahead of the next batch.
		e.resend = !e.set.BatchCertificate(e.certificate.at, e.certificate.attrs)
	}
	e.certificateMu.Unlock()
	e.set.Batch(b, signErr)
}

// BatchCertificate sends the record that keeps the hourly key's
// certificate, and remembers it for the next set of exporters.
func (e *exporting) BatchCertificate(at time.Time, attrs []attribute.KeyValue) bool {
	e.mu.RLock()
	defer e.mu.RUnlock()
	e.certificateMu.Lock()
	defer e.certificateMu.Unlock()
	e.certificate, e.resend = &batchCertificate{at: at, attrs: attrs}, false
	return e.set.BatchCertificate(at, attrs)
}
