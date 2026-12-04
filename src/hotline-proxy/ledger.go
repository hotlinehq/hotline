package proxy

import (
	"context"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/base64"
	"encoding/hex"
	"log/slog"
	"slices"
	"strings"
	"sync"
	"time"

	"go.opentelemetry.io/otel/attribute"
	semconv "go.opentelemetry.io/otel/semconv/v1.43.0"

	"hotline-proxy/internal/config"
	"hotline-proxy/internal/export"
	"hotline-proxy/internal/ledger"
	"hotline-proxy/internal/vault"
)

// keyLife is how long the proxy signs with one key before it makes the next
// (Peter, 2026-11-16).
const keyLife = time.Hour

// book is the proxy's evidence ledger (docs/proxy-ledger.md). Every record
// carries its hash and its place in a batch. Each integration has its own
// chain of batches: a batch closes every few seconds, or when it is full,
// and its batch record holds the root of its records' tree and the root of
// the batch before. The ledger signs each batch record once, apart from
// the calls, and hands the same signed record to every exporter (Peter,
// 2026-12-03).
type book struct {
	clock     Clock
	exporters *export.Exporters
	instance  string
	// runStarted is when this run started, so two runs of the same
	// instance are told apart (Peter, 2026-11-27).
	runStarted string
	version    string
	config     func() *config.Config
	// hashes makes the record and trace hashes, reusing its writers.
	hashes ledger.Hasher

	mu sync.Mutex
	// vault makes the key each batch is signed with, a new one every hour,
	// and certificate is the newest key's, to tell when a key is new.
	vault       *vault.Vault
	certificate string
	// batchCertificate is that certificate with the authorities above it,
	// kept in a record of its own that every batch record points to by its
	// fingerprint (Peter, 2026-12-04, Q1), and batchCertificateSent says
	// every exporter took that record. Until then each batch sends it again,
	// at batchCertificateAt, so each copy is the same line. It is nil while
	// the vault could not make a key, whose batches are let go.
	batchCertificate     *certificateChain
	batchCertificateSent bool
	batchCertificateAt   time.Time
	logger               *slog.Logger
	chains               map[string]*chain
	// closedChains are the chains a reload closed with a last batch. A record of
	// a call that started before that reload goes on the same chain.
	closedChains map[string]*chain
	timer        Timer
	every        time.Duration
	// stopped is set once the last batches went out.
	stopped bool
	// signing are the batch records being signed, so a stop waits for
	// them before the exporters send what they hold.
	signing sync.WaitGroup
}

// chain is one integration's batches.
type chain struct {
	name     string
	sequence int64
	// previous is the root of the last batch sent, empty before the first.
	previous string
	// lastID is the id of the newest batch, so the next sorts after it.
	lastID string
	// config is the config of the newest batch, which an empty last batch
	// names too: not the config in use now, which may no longer have this
	// integration (Peter, 2026-11-17, from the decomplect review).
	config string
	open   *openBatch
	// certificates are the hashes of the vendor certificate records this
	// chain wrote since the hourly key keptUnder, by fingerprint: each is
	// written again after a new hourly key, so it is still found after
	// older files are removed (Peter, 2026-12-02, Q13).
	certificates map[string]string
	keptUnder    string
}

// openBatch is a batch still taking records, all of calls that started
// with the same config.
type openBatch struct {
	id     string
	config string
	// maxRecords is that config's ledger.maxRecords.
	maxRecords int
	leaves     [][sha256.Size]byte
}

// certificateChain is a certificate with the ones above it, its own first,
// and its fingerprint: SHA-256, hexadecimal in capitals, as OpenTelemetry
// writes tls.server.hash.sha256. It is what a vendor showed, or the
// ledger's hourly key's certificate with its authorities.
type certificateChain struct {
	fingerprint string
	chain       [][]byte
	// subject, issuer and notAfter are read from the first certificate, as
	// OpenTelemetry writes them.
	subject, issuer, notAfter string
}

// chainOf is the chain of certificates, the first one's own first.
func chainOf(certificates []*x509.Certificate) *certificateChain {
	chain := make([][]byte, len(certificates))
	for i, certificate := range certificates {
		chain[i] = certificate.Raw
	}
	leaf := certificates[0]
	return &certificateChain{
		fingerprint: fingerprintOf(chain[0]), chain: chain,
		subject: leaf.Subject.String(), issuer: leaf.Issuer.String(), notAfter: leaf.NotAfter.UTC().Format(time.RFC3339),
	}
}

// vendorCertificateOf is the certificate a secure connection's vendor
// showed, its own first. A client's handshake always has one.
func vendorCertificateOf(state tls.ConnectionState) *certificateChain {
	return chainOf(state.PeerCertificates)
}

// batchCertificateOf is the certificate of signer's key, then the
// authorities above it. An authority from the config that the vault's
// reader refuses, such as one with a key type it does not check, is an
// error (from the code review).
func batchCertificateOf(signer vault.Signer) (*certificateChain, error) {
	certificates := make([]*x509.Certificate, 0, 1+len(signer.Authorities))
	for _, text := range append([]string{signer.Certificate}, signer.Authorities...) {
		certificate, err := vault.ParseCertificate(text)
		if err != nil {
			return nil, err
		}
		certificates = append(certificates, certificate)
	}
	return chainOf(certificates), nil
}

// attrs are what a certificate record holds, besides a vendor
// certificate's place in the ledger: the certificates, base64, and what
// names the first one, by OpenTelemetry's names (Peter, 2026-12-03, Q1,
// and 2026-12-04 for the batch certificate).
func (v *certificateChain) attrs() []attribute.KeyValue {
	chain := make([]string, len(v.chain))
	for i, der := range v.chain {
		chain[i] = base64.StdEncoding.EncodeToString(der)
	}
	return []attribute.KeyValue{
		semconv.TLSServerHashSha256(v.fingerprint),
		semconv.TLSServerSubject(v.subject),
		semconv.TLSServerIssuer(v.issuer),
		semconv.TLSServerNotAfter(v.notAfter),
		semconv.TLSServerCertificateChain(chain...),
	}
}

// fingerprintOf is a certificate's fingerprint: the SHA-256 of its bytes,
// hexadecimal in capitals.
func fingerprintOf(der []byte) string {
	sum := sha256.Sum256(der)
	return strings.ToUpper(hex.EncodeToString(sum[:]))
}

func newBook(clock Clock, exporters *export.Exporters, cfg *config.Config, version string, current func() *config.Config, logger *slog.Logger) *book {
	b := &book{
		clock: clock, exporters: exporters, instance: exporters.ServiceInstanceID(), runStarted: wholeMicros(clock.Now()).UTC().Format(time.RFC3339Nano), version: version, config: current, logger: logger,
		vault: vault.New(exporters.ServiceName(), keyLife, hourlyKeys(cfg.Ledger.Signing), clock.Now()), chains: map[string]*chain{}, closedChains: map[string]*chain{}, every: cfg.Ledger.Every,
	}
	b.timer = clock.AfterFunc(b.every, b.tick)
	return b
}

// record hands a finished call to the exporters with its trace's hash, its
// place in its integration's open batch and its own hash. A full batch
// closes at once.
//
// The chain and the batch come from the config the call started with, not
// the one in use now, so every record in a batch is of the config the
// batch names. A record of another config closes the open batch first
// (Peter, 2026-11-16).
//
// It gives back the record's hash, so a later record can point to it, as
// every call record points to the latest probe of its vendor.
func (b *book) record(ctx context.Context, f finished) string {
	cfg, name := f.cfg, f.chain
	// Every time is cut to whole microseconds, so the hashes cover each
	// time as it is sent. The observed time is read once, here, so the
	// time sent is the time hashed (Peter, 2026-11-25).
	at, observed := wholeMicros(f.at), wholeMicros(b.clock.Now())
	for i := range f.spans {
		f.spans[i].Start, f.spans[i].End = wholeMicros(f.spans[i].Start), wholeMicros(f.spans[i].End)
	}
	// The trace's hash needs nothing from the batch, so it is worked out
	// before the lock that every call's record waits for.
	traceHash := ledger.Text(b.hashes.Trace(f.sc.TraceID().String(), export.LedgerSpans(f.sc, f.spans)))
	b.mu.Lock()
	defer b.mu.Unlock()
	ch := b.chains[name]
	if ch == nil {
		// A chain a reload ended goes on, for a call that started before.
		ch = b.closedChains[name]
		delete(b.closedChains, name)
		if ch == nil {
			ch = &chain{name: name}
		}
		b.chains[name] = ch
	}
	newCertificate := false
	if f.vendor != nil {
		ch.forgetCertificatesUnless(b.keyInUse())
		_, written := ch.certificates[f.vendor.fingerprint]
		newCertificate = !written
	}
	switch {
	case ch.open == nil:
	case ch.open.config != cfg.Digest:
		b.close(ch, false)
	case newCertificate && len(ch.open.leaves) > 0 && len(ch.open.leaves)+2 > ch.open.maxRecords:
		// A call and the record of its certificate go in the same batch,
		// so a batch with room for only one of them closes first. With
		// maxRecords 1, a batch holds the two.
		b.close(ch, false)
	}
	if ch.open == nil {
		ch.lastID, ch.config = ledger.NewBatchID(b.clock.Now(), ch.lastID), cfg.Digest
		ch.open = &openBatch{
			id: ch.lastID, config: cfg.Digest, maxRecords: cfg.Ledger.MaxRecords,
		}
	}
	if f.vendor != nil {
		if newCertificate {
			ch.certificates[f.vendor.fingerprint] = b.certificateRecord(ctx, ch.open, f, observed)
		}
		// The call points to the record that keeps its vendor's
		// certificate (Peter, 2026-12-03, Q1). f.attrs was made with room
		// for it.
		f.attrs = append(f.attrs, attribute.String("hotline.vendor_certificate.record_hash", ch.certificates[f.vendor.fingerprint]))
	}
	hash := b.add(ctx, ch.open, f, traceHash, at, observed)
	if open := ch.open; len(open.leaves) >= open.maxRecords {
		b.close(ch, false)
	}
	return hash
}

// add puts a record in the open batch: it gives the record its trace's
// hash, its place in the batch and its own hash, hands it to the
// exporters, and gives back its hash.
func (b *book) add(ctx context.Context, open *openBatch, f finished, traceHash string, at, observed time.Time) string {
	// f.attrs was made with room for these, so they need no new array.
	attrs := append(f.attrs, //nolint:gocritic // the caller's f.attrs keeps its length, so it never sees these
		attribute.String("hotline.trace.hash", traceHash),
		attribute.String("hotline.batch.id", open.id),
		attribute.Int("hotline.batch.index", len(open.leaves)),
	)
	call := export.Call{
		Event: f.event, Trace: f.sc, At: at, Observed: observed, Severity: export.Level(attrs), Attrs: attrs, Body: f.body, Spans: f.spans, Content: f.content,
	}
	sum := b.hashes.Record(b.exporters.LedgerRecord(call))
	hash := ledger.Text(sum)
	attrs = append(attrs, attribute.String("hotline.record.hash", hash))
	call.Attrs = attrs
	// The leaf joins its batch before the record goes out, so a record
	// an exporter already took is always in its batch, even when a later
	// exporter panics (security decision 1).
	open.leaves = append(open.leaves, sum)
	b.exporters.Call(ctx, call)
	return hash
}

// keyInUse is the certificate of the hourly key in use now. It is asked
// for at each call, not when the batch closes, so the first call after a
// new key writes its vendor's certificate again (Peter, 2026-12-02, Q13).
func (b *book) keyInUse() string {
	return b.vault.Signer(hourlyKeys(b.config().Ledger.Signing), b.clock.Now()).Certificate
}

// forgetCertificatesUnless forgets the certificate records the chain wrote
// under another hourly key than key, so each is written again under it.
func (ch *chain) forgetCertificatesUnless(key string) {
	if ch.keptUnder != key {
		ch.certificates, ch.keptUnder = map[string]string{}, key
	}
}

// certificateRecord writes the record that keeps the certificate the
// call's vendor showed, in the call's trace and batch, just before the
// call's own record (Peter, 2026-12-03, Q2), and gives back its hash.
// Exporters queue it in the places kept for batch records, so a queue full
// of calls does not drop it.
func (b *book) certificateRecord(ctx context.Context, open *openBatch, f finished, observed time.Time) string {
	attrs := f.vendor.attrs()
	// It is filtered by integration like the call it came with.
	for _, kv := range f.attrs {
		if kv.Key == "hotline.integration.id" {
			attrs = append(attrs, kv)
		}
	}
	// add appends the ledger's four values.
	attrs = slices.Grow(attrs, 4)
	certificate := finished{event: export.VendorCertificateEvent, sc: f.sc, attrs: attrs}
	// It has no steps of its own, so its trace's hash is of none.
	return b.add(ctx, open, certificate, ledger.Text(b.hashes.Trace(f.sc.TraceID().String(), nil)), wholeMicros(f.at), observed)
}

// tick closes every open batch, at the end of each window.
func (b *book) tick() {
	b.mu.Lock()
	defer b.mu.Unlock()
	// A tick that fired as the proxy stopped does nothing.
	if !b.stopped {
		for _, ch := range b.chains {
			if ch.open != nil {
				b.close(ch, false)
			}
		}
		b.every = b.config().Ledger.Every
		b.timer = b.clock.AfterFunc(b.every, b.tick)
	}
}

// reloaded ends the chains of integrations the new config no longer has,
// each with a last batch. An ended chain is kept, so a record of a call
// that started before the reload still goes on it, after the last batch.
func (b *book) reloaded(cfg *config.Config) {
	b.mu.Lock()
	defer b.mu.Unlock()
	// Once stopped, the book has no chains left to end.
	for name, ch := range b.chains {
		// The probes' chain belongs to no integration, and goes on.
		if name != probeChain && cfg.Integration(name).Name != name {
			b.close(ch, true)
			delete(b.chains, name)
			b.closedChains[name] = ch
		}
	}
}

// stop closes every chain with a last batch, sent even with no records in
// it, so a clean stop shows (Peter, 2026-11-16).
func (b *book) stop() {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.stopped = true
	b.timer.Stop()
	for _, ch := range b.chains {
		b.close(ch, true)
	}
	// A record that comes late, after a stop that ran out of time, starts
	// a chain that no batch closes.
	b.chains, b.closedChains = map[string]*chain{}, map[string]*chain{}
	// The last batch records go to the exporters before they send what
	// they hold. Signing in memory takes well under a millisecond.
	b.signing.Wait()
}

// close makes the chain's batch record and signs it, apart from the calls,
// so no call waits on signing (Peter, 2026-11-26); once signed, it goes to
// every exporter. Only a last batch is sent with no records in it.
func (b *book) close(ch *chain, last bool) {
	open := ch.open
	ch.open = nil
	if open == nil {
		// Only a last batch closes with nothing open: it is sent empty.
		ch.lastID = ledger.NewBatchID(b.clock.Now(), ch.lastID)
		open = &openBatch{id: ch.lastID, config: ch.config}
	}
	root := ledger.Text(ledger.Root(open.leaves))
	now := wholeMicros(b.clock.Now())
	signing := b.config().Ledger.Signing
	signer := b.vault.Signer(hourlyKeys(signing), now)
	if signer.Certificate != b.certificate {
		b.certificate = signer.Certificate
		b.batchCertificate = nil
		if signer.Certificate != "" {
			b.batchCertificate, b.batchCertificateSent, b.batchCertificateAt = b.readBatchCertificate(signer), false, now
		}
		if signing.Authority != nil && now.After(signing.Authority.Certificate.Leaf.NotAfter) {
			// It still signs, as Envoy and HAProxy keep an expired
			// certificate; verify refuses these batches (Peter, 2026-11-26).
			b.logger.Warn("the ledger's signing authority has expired and still signs the new hourly key; verify refuses these batches",
				"cert", signing.CertName, "expired", signing.Authority.Certificate.Leaf.NotAfter.UTC().Format(time.RFC3339))
		}
	}
	if b.batchCertificate != nil && !b.batchCertificateSent {
		// One record keeps the key's certificate for every chain, sent
		// ahead of the first batch record it signs (Peter, 2026-12-04, Q2),
		// and again ahead of the next one while an exporter had no room
		// for it (from the code review). Each copy is the same line, so a
		// file keeps the key before's record too (from the PR review).
		b.batchCertificateSent = b.exporters.BatchCertificate(b.batchCertificateAt, b.batchCertificate.attrs())
	}
	attrs := []attribute.KeyValue{
		attribute.String("hotline.batch.format", ledger.BatchFormat),
		attribute.String("hotline.batch.id", open.id),
		attribute.String("hotline.batch.integration", ch.name),
		attribute.String("hotline.batch.instance", b.instance),
		attribute.String("hotline.batch.run_started", b.runStarted),
		attribute.Int64("hotline.batch.sequence", ch.sequence),
		attribute.Int("hotline.batch.records", len(open.leaves)),
		attribute.String("hotline.batch.root", root),
		attribute.String("hotline.batch.version", b.version),
		attribute.String("hotline.batch.config", open.config),
	}
	if b.batchCertificate != nil {
		attrs = append(attrs, semconv.TLSServerHashSha256(b.batchCertificate.fingerprint))
	}
	if ch.previous != "" {
		attrs = append(attrs, attribute.String("hotline.batch.previous", ch.previous))
	}
	if last {
		attrs = append(attrs, attribute.Bool("hotline.batch.last", true))
	}
	batch := export.Batch{ID: open.id, At: now, Observed: now, Attrs: attrs}
	digest := ledger.SignedDigest(ledger.BatchFormat, b.exporters.BatchRecord(batch))
	b.signing.Go(func() {
		signed, err := ledger.Signed(batch.Attrs, digest, signer)
		batch.Attrs = signed
		b.exporters.Batch(batch, err)
	})
	ch.previous = root
	ch.sequence++
}

// readBatchCertificate is the certificate of signer's key with the
// authorities above it, or nil with a warning when one cannot be read
// back: its batches are signed and point to no certificate, so verify
// refuses them as batch_certificate_not_found.
func (b *book) readBatchCertificate(signer vault.Signer) *certificateChain {
	certificate, err := batchCertificateOf(signer)
	if err != nil {
		b.logger.Warn("the hourly key's certificate or an authority above it cannot be read back; no batch certificate record is sent", "error", err.Error())
	}
	return certificate
}

// hourlyKeys is how the vault makes keys under the config's signing
// settings.
func hourlyKeys(s config.Signing) vault.HourlyKeys {
	keys := vault.HourlyKeys{Type: s.HourlyKeyType}
	if s.Authority != nil {
		keys.Authority = s.Authority.Certificate
	}
	return keys
}

// wholeMicros is t cut to a whole microsecond, as the proxy sends every time.
func wholeMicros(t time.Time) time.Time { return t.Truncate(time.Microsecond) }
