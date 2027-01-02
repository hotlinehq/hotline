// Package notary vouches for the proxy's records (Peter, 2026-12-07): it
// gives each record its place in its integration's chain of batches,
// closes each batch into a tree of record hashes linked to the batch
// before, and signs it with an hourly key, so anyone can later
// check that no record was changed, added or removed
// (docs/proxy-ledger.md). The rules it follows, the hashes, the tree and
// the batch format, are in internal/ledger, which verify shares; the
// notary is the running part, which verify never needs.
package notary

import (
	"context"
	"crypto/sha256"
	"crypto/x509"
	"log/slog"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"go.opentelemetry.io/otel/attribute"
	semconv "go.opentelemetry.io/otel/semconv/v1.43.0"

	"hotline-proxy/internal/clock"
	"hotline-proxy/internal/config"
	"hotline-proxy/internal/evidence"
	"hotline-proxy/internal/ledger"
	"hotline-proxy/internal/signature"
)

// Exporter is where the notary hands each record and batch record, to send
// to every exporter (Peter, 2026-12-07). The notary defines it and
// export.Exporters implements it, so the notary knows nothing of how
// records are sent. The hashes cover what LedgerRecord and BatchRecord
// give: every field as it is sent, with the resource it is sent with.
type Exporter interface {
	// ServiceName names the service the hourly key's certificate is for.
	ServiceName() string
	// ServiceInstanceID tells this proxy's batches from another's.
	ServiceInstanceID() string
	// LedgerRecord is a record as its hash covers it.
	LedgerRecord(c evidence.Call) ledger.Record
	// Call sends a record and its steps. It never blocks.
	Call(ctx context.Context, c evidence.Call)
	// BatchRecord is a batch record as its signature covers it.
	BatchRecord(b evidence.Batch) ledger.Record
	// Batch sends a signed batch record, or warns with signErr that it
	// could not be signed. It never blocks.
	Batch(b evidence.Batch, signErr error)
	// BatchCertificate sends the record that keeps the hourly key's
	// certificate, and says whether every exporter took it.
	BatchCertificate(at time.Time, attrs []attribute.KeyValue) bool
}

// Keys gives the key each batch is signed with (Peter, 2026-12-07). The
// notary defines what it needs, and the proxy hands it the vault's hourly
// keys, so the notary knows the vault only through these two interfaces.
// It is asked under the notary's lock, once per batch.
type Keys interface {
	// SignerAt is the key to sign with at now: the one in use, or a new
	// one when the one in use is too old or the settings changed.
	SignerAt(now time.Time) Signer
}

// Signer signs a batch with one key, and gives the certificates to keep
// beside the signature.
type Signer interface {
	// Algorithm is the name of the signature algorithm, such as ml-dsa-87.
	Algorithm() string
	// Certificate is the key's certificate as base64 of its DER bytes;
	// empty for a key that cannot sign.
	Certificate() string
	// Authorities are the certificates above the key's, the one that
	// signed it first, each as Certificate is.
	Authorities() []string
	// Sign signs every digest in one go. With an error, the signatures are
	// not to be used.
	Sign(digests [][]byte) ([][]byte, error)
}

// Notary is the proxy's evidence ledger (docs/proxy-ledger.md). Every record
// carries its hash and its place in a batch. Each integration has its own
// chain of batches: a batch closes every few seconds, or when it is full,
// and its batch record holds the root of its records' tree and the root of
// the batch before. The ledger signs each batch record once, apart from
// the calls, and hands the same signed record to every exporter (Peter,
// 2026-12-03).
type Notary struct {
	clock     clock.Clock
	exporters Exporter
	instance  string
	// runStarted is when this run started, so two runs of the same
	// instance are told apart (Peter, 2026-11-27).
	runStarted time.Time
	version    string
	config     func() *config.Config
	// hashes makes the record and trace hashes, reusing its writers.
	hashes ledger.Hasher

	mu sync.Mutex
	// keys gives the key each batch is signed with, and certificate is
	// the newest key's, to tell when a key is new.
	keys        Keys
	certificate string
	// batchCertificate is that certificate with the authorities above it,
	// kept in a record of its own that every batch record points to by its
	// fingerprint (Peter, 2026-12-04, Q1), and batchCertificateSent says
	// every exporter took that record. Until then each batch sends it again,
	// at batchCertificateAt and with batchCertificateUID as its
	// log.record.uid, so each copy is the same line. It is nil while the key
	// could not be made, whose batches are let go.
	batchCertificate     *evidence.CertificateChain
	batchCertificateSent bool
	batchCertificateAt   time.Time
	batchCertificateUID  string
	logger               *slog.Logger
	chains               map[string]*chain
	// closedChains are the chains a reload closed with a last batch. A record of
	// a call that started before that reload goes on the same chain.
	closedChains map[string]*chain
	timer        clock.Timer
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

// batchCertificateOf is the certificate of signer's key, then the
// authorities above it. An authority from the config that the signature
// rules refuse, such as one with a key type it does not check, is an
// error (from the code review).
func batchCertificateOf(signer Signer) (*evidence.CertificateChain, error) {
	certificates := make([]*x509.Certificate, 0, 1+len(signer.Authorities()))
	for _, text := range append([]string{signer.Certificate()}, signer.Authorities()...) {
		certificate, err := signature.ParseCertificate(text)
		if err != nil {
			return nil, err
		}
		certificates = append(certificates, certificate)
	}
	return evidence.ChainOf(certificates), nil
}

// New is a notary that signs with keys and hands its records to exporters.
func New(c clock.Clock, exporters Exporter, keys Keys, cfg *config.Config, version string, current func() *config.Config, logger *slog.Logger) *Notary {
	n := &Notary{
		clock: c, exporters: exporters, instance: exporters.ServiceInstanceID(), runStarted: wholeMicros(c.Now()), version: version, config: current, logger: logger,
		keys: keys, chains: map[string]*chain{}, closedChains: map[string]*chain{}, every: cfg.Ledger.Every,
	}
	n.timer = c.AfterFunc(n.every, n.tick)
	return n
}

// Record hands a call's record to the exporters with its trace's hash, its
// place in its integration's open batch and its own hash. A full batch
// closes at once.
//
// The chain and the batch come from the config the call started with, not
// the one in use now, so every record in a batch is of the config the
// batch names. A record of another config closes the open batch first
// (Peter, 2026-11-16).
//
// It gives back the Record's hash, so a later Record can point to it, as
// every call Record points to the latest probe of its vendor.
//
// cfg is the config the call started with, and name the chain the record
// goes in: its integration's name in that config, not-passed, or
// evidence.ProbeChain. vendor is the certificate the vendor showed, which
// the record names and the batch keeps; nil when the call was not secure.
// call.Observed is when what the record is about ended, as its caller
// read it: the notary reads no clock of its own for it, only when a batch
// closes, an event of its own (packages decision 8). The notary sets the record's Severity.
func (n *Notary) Record(ctx context.Context, cfg *config.Config, name string, call evidence.Call, vendor *evidence.CertificateChain) string {
	validText(&call)
	// Every time is cut to whole microseconds, so the hashes cover each
	// time as it is sent, and the time sent is the time hashed (Peter,
	// 2026-11-25).
	call.At = wholeMicros(call.At)
	observed := wholeMicros(call.Observed)
	for i := range call.Spans {
		call.Spans[i].Start, call.Spans[i].End = wholeMicros(call.Spans[i].Start), wholeMicros(call.Spans[i].End)
	}
	// The trace's hash needs nothing from the batch, so it is worked out
	// before the lock that every call's record waits for.
	traceHash := ledger.Text(n.hashes.Trace(call.Trace.TraceID().String(), evidence.LedgerSpans(call.Trace, call.Spans)))
	n.mu.Lock()
	defer n.mu.Unlock()
	ch := n.chains[name]
	if ch == nil {
		// A chain a reload ended goes on, for a call that started before.
		ch = n.closedChains[name]
		delete(n.closedChains, name)
		if ch == nil {
			ch = &chain{name: name, certificates: map[string]string{}}
		}
		n.chains[name] = ch
	}
	newCertificate := false
	if vendor != nil {
		ch.forgetCertificatesUnless(n.keyInUse(observed))
		_, written := ch.certificates[vendor.Fingerprint]
		newCertificate = !written
	}
	switch {
	case ch.open == nil:
	case ch.open.config != cfg.Digest:
		n.close(ch, false)
	case newCertificate && len(ch.open.leaves) > 0 && len(ch.open.leaves)+2 > ch.open.maxRecords:
		// A call and the record of its certificate go in the same batch,
		// so a batch with room for only one of them closes first. With
		// maxRecords 1, a batch holds the two.
		n.close(ch, false)
	}
	if ch.open == nil {
		ch.lastID, ch.config = ledger.NewBatchID(observed, ch.lastID), cfg.Digest
		ch.open = &openBatch{
			id: ch.lastID, config: cfg.Digest, maxRecords: cfg.Ledger.MaxRecords,
		}
	}
	if vendor != nil {
		if newCertificate {
			ch.certificates[vendor.Fingerprint] = n.certificateRecord(ctx, ch.open, call, vendor, observed)
		}
		// The call points to the record that keeps its vendor's
		// certificate (Peter, 2026-12-03, Q1). call.Attrs was made with
		// room for it.
		call.Attrs = append(call.Attrs, attribute.String("hotline.vendor_certificate.record_hash", ch.certificates[vendor.Fingerprint]))
	}
	hash := n.add(ctx, ch.open, call, traceHash, observed)
	if open := ch.open; len(open.leaves) >= open.maxRecords {
		n.close(ch, false)
	}
	return hash
}

// add puts a record in the open batch: it gives the record its id, its
// trace's hash, its place in the batch and its own hash, hands it to the
// exporters, and gives back its hash.
func (n *Notary) add(ctx context.Context, open *openBatch, call evidence.Call, traceHash string, observed time.Time) string {
	// call.Attrs was made with room for these, so they need no new array.
	attrs := append(call.Attrs, //nolint:gocritic // the caller's call.Attrs keeps its length, so it never sees these
		semconv.LogRecordUID(ledger.NewRecordUID(observed)),
		attribute.String("hotline.trace.hash", traceHash),
		attribute.String("hotline.batch.id", open.id),
		attribute.Int("hotline.batch.index", len(open.leaves)),
	)
	call.Attrs, call.Observed, call.Severity = attrs, observed, evidence.Level(attrs)
	sum := n.hashes.Record(n.exporters.LedgerRecord(call))
	hash := ledger.Text(sum)
	attrs = append(attrs, attribute.String("hotline.record.hash", hash))
	call.Attrs = attrs
	// The leaf joins its batch before the record goes out, so a record
	// an exporter already took is always in its batch, even when a later
	// exporter panics (security decision 1).
	open.leaves = append(open.leaves, sum)
	n.exporters.Call(ctx, call)
	return hash
}

// keyInUse is the certificate of the hourly key in use for a record
// observed at at: the newest key, made again once at is an hour past it,
// never an older one. It is asked for at each call, not when the batch closes, so the
// first call after a new key writes its vendor's certificate again
// (Peter, 2026-12-02, Q13).
func (n *Notary) keyInUse(at time.Time) string {
	return n.keys.SignerAt(at).Certificate()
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
func (n *Notary) certificateRecord(ctx context.Context, open *openBatch, call evidence.Call, vendor *evidence.CertificateChain, observed time.Time) string {
	attrs := vendor.Attrs()
	// It is filtered by integration like the call it came with. When that is
	// of none, others with other IDs point to it too, so it has no ID.
	attrs = append(attrs, evidence.IntegrationOrState(call.Attrs)...)
	// add appends the record's id and the ledger's four values.
	attrs = slices.Grow(attrs, 5)
	certificate := evidence.Call{Event: evidence.VendorCertificateEvent, Trace: call.Trace, At: call.At, Attrs: attrs}
	// It has no steps of its own, so its trace's hash is of none.
	return n.add(ctx, open, certificate, ledger.Text(n.hashes.Trace(call.Trace.TraceID().String(), nil)), observed)
}

// tick closes every open batch, at the end of each window.
func (n *Notary) tick() {
	n.mu.Lock()
	defer n.mu.Unlock()
	// A tick that fired as the proxy stopped does nothing.
	if !n.stopped {
		// Without calls nothing else asks for the key. A new one may need a
		// secret store, so it is there before the next batch does.
		_ = n.keyInUse(n.clock.Now())
		for _, ch := range n.chains {
			if ch.open != nil {
				n.close(ch, false)
			}
		}
		n.every = n.config().Ledger.Every
		n.timer = n.clock.AfterFunc(n.every, n.tick)
	}
}

// Reloaded ends the chains of integrations the new config no longer has,
// each with a last batch. An ended chain is kept, so a record of a call
// that started before the reload still goes on it, after the last batch.
// learned says whether the control plane told of an integration, whose chain
// goes on, though no config names it.
func (n *Notary) Reloaded(cfg *config.Config, learned func(name string) bool) {
	n.mu.Lock()
	defer n.mu.Unlock()
	// Once stopped, the notary has no chains left to end.
	for name, ch := range n.chains {
		// The probes' chain and that of the calls that are not confirmed
		// belong to no integration, and go on.
		if name != evidence.ProbeChain && name != evidence.NotConfirmedChain && cfg.Integration(name).Name != name && !learned(name) {
			n.end(ch)
		}
	}
}

// End ends the chain of an integration that the proxy forgot, as Reloaded
// does.
func (n *Notary) End(name string) {
	n.mu.Lock()
	defer n.mu.Unlock()
	if ch := n.chains[name]; ch != nil {
		n.end(ch)
	}
}

// end closes a chain with a last batch and keeps the little that a late
// record needs to go on with it. mu is held.
func (n *Notary) end(ch *chain) {
	n.close(ch, true)
	ch.certificates, ch.keptUnder = map[string]string{}, ""
	delete(n.chains, ch.name)
	n.closedChains[ch.name] = ch
}

// Relabel ends every run with a last batch, as Stop does, lets relabel
// move the exporters to other records labels, and starts new runs, under
// the instance the labels give now (Peter, 2026-12-20). Each record's hash
// and each batch's signature cover the labels it is sent with, so no
// record waits to be sent meanwhile: a record hashed under the old labels
// could be sent under the new ones.
func (n *Notary) Relabel(relabel func()) {
	n.mu.Lock()
	defer n.mu.Unlock()
	for _, ch := range n.chains {
		n.close(ch, true)
	}
	n.chains, n.closedChains = map[string]*chain{}, map[string]*chain{}
	n.signing.Wait()
	relabel()
	n.instance = n.exporters.ServiceInstanceID()
	// The new runs start after the old ones did, even on a clock that has
	// not moved, so verify never takes two runs for one.
	before := n.runStarted
	if n.runStarted = wholeMicros(n.clock.Now()); !n.runStarted.After(before) {
		n.runStarted = before.Add(time.Microsecond)
	}
}

// Stop closes every chain with a last batch, sent even with no records in
// it, so a clean Stop shows (Peter, 2026-11-16).
func (n *Notary) Stop() {
	n.mu.Lock()
	defer n.mu.Unlock()
	n.stopped = true
	n.timer.Stop()
	for _, ch := range n.chains {
		n.close(ch, true)
	}
	// A record that comes late, after a stop that ran out of time, starts
	// a chain that no batch closes.
	n.chains, n.closedChains = map[string]*chain{}, map[string]*chain{}
	// The last batch records go to the exporters before they send what
	// they hold. Signing in memory takes well under a millisecond.
	n.signing.Wait()
}

// close makes the chain's batch record and signs it, apart from the calls,
// so no call waits on signing (Peter, 2026-11-26); once signed, it goes to
// every exporter. Only a last batch is sent with no records in it.
func (n *Notary) close(ch *chain, last bool) {
	open := ch.open
	ch.open = nil
	if open == nil {
		// Only a last batch closes with nothing open: it is sent empty.
		ch.lastID = ledger.NewBatchID(n.clock.Now(), ch.lastID)
		open = &openBatch{id: ch.lastID, config: ch.config}
	}
	root := ledger.Text(ledger.Root(open.leaves))
	now := wholeMicros(n.clock.Now())
	signing := n.config().Ledger.Signing
	signer := n.keys.SignerAt(now)
	if signer.Certificate() != n.certificate {
		n.certificate = signer.Certificate()
		n.batchCertificate = nil
		if signer.Certificate() != "" {
			n.batchCertificate, n.batchCertificateSent = n.readBatchCertificate(signer), false
			n.batchCertificateAt, n.batchCertificateUID = now, ledger.NewRecordUID(now)
		}
		if a := signing.Authority; a != nil && a.Certificate != nil && now.After(a.Certificate.Leaf.NotAfter) {
			// It still signs, as Envoy and HAProxy keep an expired
			// certificate; verify refuses these batches (Peter, 2026-11-26).
			n.logger.Warn("the ledger's signing authority has expired and still signs the new hourly key; verify refuses these batches",
				"cert", a.Name, "expired", a.Certificate.Leaf.NotAfter.UTC().Format(time.RFC3339))
		}
	}
	if n.batchCertificate != nil && !n.batchCertificateSent {
		// One record keeps the key's certificate for every chain, sent
		// ahead of the first batch record it signs (Peter, 2026-12-04, Q2),
		// and again ahead of the next one while an exporter had no room
		// for it (from the code review). Each copy is the same line, so a
		// file keeps the key before's record too (from the PR review).
		attrs := append(n.batchCertificate.Attrs(), semconv.LogRecordUID(n.batchCertificateUID))
		n.batchCertificateSent = n.exporters.BatchCertificate(n.batchCertificateAt, attrs)
	}
	attrs := []attribute.KeyValue{
		semconv.LogRecordUID(ledger.NewRecordUID(now)),
		attribute.String("hotline.batch.format", ledger.BatchFormat),
		attribute.String("hotline.batch.id", open.id),
		attribute.String("hotline.batch.integration", ch.name),
		attribute.String("hotline.batch.instance", n.instance),
		attribute.String("hotline.batch.run_started", n.runStarted.UTC().Format(time.RFC3339Nano)),
		attribute.Int64("hotline.batch.sequence", ch.sequence),
		attribute.Int("hotline.batch.records", len(open.leaves)),
		attribute.String("hotline.batch.root", root),
		attribute.String("hotline.batch.version", n.version),
		attribute.String("hotline.batch.config", open.config),
	}
	if n.batchCertificate != nil {
		attrs = append(attrs, semconv.TLSServerHashSha256(n.batchCertificate.Fingerprint))
	}
	if ch.previous != "" {
		attrs = append(attrs, attribute.String("hotline.batch.previous", ch.previous))
	}
	if last {
		attrs = append(attrs, attribute.Bool("hotline.batch.last", true))
	}
	batch := evidence.Batch{ID: open.id, At: now, Observed: now, Attrs: attrs}
	digest := ledger.SignedDigest(ledger.BatchFormat, n.exporters.BatchRecord(batch))
	n.signing.Go(func() {
		signatures, err := signer.Sign([][]byte{digest[:]})
		if err == nil {
			batch.Attrs = ledger.WithSignature(batch.Attrs, signer.Algorithm(), signatures[0])
		}
		n.exporters.Batch(batch, err)
	})
	ch.previous = root
	ch.sequence++
}

// readBatchCertificate is the certificate of signer's key with the
// authorities above it, or nil with a warning when one cannot be read
// back: its batches are signed and point to no certificate, so verify
// refuses them as batch_certificate_not_found.
func (n *Notary) readBatchCertificate(signer Signer) *evidence.CertificateChain {
	certificate, err := batchCertificateOf(signer)
	if err != nil {
		n.logger.Warn("the hourly key's certificate or an authority above it cannot be read back; no batch certificate record is sent", "error", err.Error())
	}
	return certificate
}

// validText makes every text of the record and its trace valid UTF-8,
// before the notary hashes it, so every exporter and the hash see the same
// text. A header or address that an app or a vendor sent may hold any
// bytes, and OTLP text must be UTF-8: a collector refuses the whole send
// otherwise, losing every record in it (found by fuzzing, 2026-11-18). Each
// byte that is not UTF-8 becomes the replacement character.
func validText(call *evidence.Call) {
	validAttrs(call.Attrs)
	validAttrs(call.Content)
	for i := range call.Spans {
		call.Spans[i].Name = strings.ToValidUTF8(call.Spans[i].Name, "\uFFFD")
		validAttrs(call.Spans[i].Attrs)
	}
}

// validAttrs makes the text values in attrs valid UTF-8, in place. Values
// that already are, nearly all of them, are left as they are.
func validAttrs(attrs []attribute.KeyValue) {
	for i, kv := range attrs {
		switch kv.Value.Type() {
		case attribute.STRING:
			if s := kv.Value.AsString(); !utf8.ValidString(s) {
				attrs[i] = attribute.String(string(kv.Key), strings.ToValidUTF8(s, "\uFFFD"))
			}
		case attribute.STRINGSLICE:
			list := kv.Value.AsStringSlice()
			if !slices.ContainsFunc(list, func(s string) bool { return !utf8.ValidString(s) }) {
				continue
			}
			for j, s := range list {
				list[j] = strings.ToValidUTF8(s, "\uFFFD")
			}
			attrs[i] = attribute.StringSlice(string(kv.Key), list)
		}
	}
}

// wholeMicros is t cut to a whole microsecond, as the proxy sends every time.
func wholeMicros(t time.Time) time.Time { return t.Truncate(time.Microsecond) }
