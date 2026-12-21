package proxy

import (
	"context"
	"errors"
	"log/slog"
	"maps"
	"path/filepath"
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
// 2026-12-20). Each set sends the resource of its config's records
// labels. A record's hash covers it, so a change to the labels moves to
// the new set while the notary holds every record back (Notary.Relabel).
type exporting struct {
	// mu is held to read while a record or batch is handed over, and to
	// write while the sets change.
	mu     sync.RWMutex
	set    *export.Exporters
	build  func(*config.Config) (*export.Exporters, error)
	logger *slog.Logger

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

// newExporting starts the exporters of cfg. build gives a set that sends
// nowhere with its error.
func newExporting(cfg *config.Config, build func(*config.Config) (*export.Exporters, error), logger *slog.Logger) (*exporting, error) {
	set, err := build(cfg)
	return &exporting{set: set, build: build, logger: logger}, err
}

// sameExporters says whether two configs send to the same exporters, with
// the same labels.
func sameExporters(old, cfg *config.Config) bool {
	return sameLabels(old, cfg) && reflect.DeepEqual(old.Exporters, cfg.Exporters) && reflect.DeepEqual(old.FileExporters, cfg.FileExporters) && reflect.DeepEqual(old.Console, cfg.Console)
}

// sameLabels says whether two configs send records with the same labels.
// No records section and one with no labels are the same.
func sameLabels(old, cfg *config.Config) bool {
	return maps.Equal(old.Records.Labels, cfg.Records.Labels)
}

// change moves to the exporters of cfg, which differ from those of old
// (sameExporters), and gives the set it left, still sending what it
// holds, for the caller to shut down. The old set first lets go of its
// files and queue folders, which the new one may take; ctx bounds how
// long its files may take to write what waits. When the new set cannot
// start, the old config's exporters start again and the error says why.
func (e *exporting) change(ctx context.Context, old, cfg *config.Config) (*export.Exporters, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	left := e.set
	folders := map[string]bool{}
	for _, x := range cfg.Exporters {
		folders[filepath.Clean(x.QueueFolder)] = x.QueueFolder != ""
	}
	if err := left.Release(ctx, func(folder string) bool { return folders[filepath.Clean(folder)] }); err != nil {
		// What waited for a queue that could not go to disk is lost, such
		// as on a full disk; the new set starts all the same.
		e.logger.Warn("the exporters a reload replaced could not hand over all they held", "error", err.Error())
	}
	set, err := e.build(cfg)
	if err != nil {
		// The old exporters took these files and folders a moment ago. If
		// even they cannot start, the set sends nowhere until a config
		// whose exporters start.
		var backErr error
		set, backErr = e.build(old)
		err = errors.Join(err, backErr)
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

// ServiceName is the service.name the set in use sends.
func (e *exporting) ServiceName() string {
	e.mu.RLock()
	defer e.mu.RUnlock()
	return e.set.ServiceName()
}

// ServiceInstanceID is the service.instance.id the set in use sends.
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
