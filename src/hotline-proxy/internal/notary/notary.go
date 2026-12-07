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
	"crypto/tls"
	"crypto/x509"
	"encoding/base64"
	"log/slog"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"go.opentelemetry.io/otel/attribute"
	semconv "go.opentelemetry.io/otel/semconv/v1.43.0"
	"go.opentelemetry.io/otel/trace"

	"hotline-proxy/internal/clock"
	"hotline-proxy/internal/config"
	"hotline-proxy/internal/evidence"
	"hotline-proxy/internal/ledger"
	"hotline-proxy/internal/signature"
)

// ProbeChain is the ledger chain of the probes' records. They belong to no
// integration: an endpoint is shared by all of them.
const ProbeChain = "hotline.probe"

// Finished is what a call, a probe or a WebSocket message leaves: its
// record and its trace, ready for the notary.
type Finished struct {
	// Event is the record's event name: empty for a call,
	// evidence.SessionEvent for a WebSocket session, or evidence.MessageEvent
	// for one of its messages.
	Event string
	// Config is the config the call started with. The notary puts the record
	// in a batch of that config, even when a reload came before the
	// record was made (Peter, 2026-11-16).
	Config *config.Config
	// Chain is the ledger chain the record goes in: its integration's
	// name in that config, or not-passed.
	Chain string
	Trace trace.SpanContext
	At    time.Time
	Attrs []attribute.KeyValue
	// Body is the record's text: a probe's verdict in a sentence. Calls
	// have none.
	Body  string
	Spans []evidence.Span
	// Content, under content: full, is what file exporters get besides the
	// record.
	Content []attribute.KeyValue
	// Vendor is the certificate the vendor showed, which the record names
	// and the batch record keeps; nil when the call was not secure.
	Vendor *CertificateChain
}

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
	runStarted string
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
	// at batchCertificateAt, so each copy is the same line. It is nil while
	// the key could not be made, whose batches are let go.
	batchCertificate     *CertificateChain
	batchCertificateSent bool
	batchCertificateAt   time.Time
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

// CertificateChain is a certificate with the ones above it, its own first,
// and its fingerprint: SHA-256, hexadecimal in capitals, as OpenTelemetry
// writes tls.server.hash.sha256. It is what a vendor showed, or the
// ledger's hourly key's certificate with its authorities.
type CertificateChain struct {
	Fingerprint string
	chain       [][]byte
	// subject, issuer and notAfter are read from the first certificate, as
	// OpenTelemetry writes them.
	subject, issuer, notAfter string
}

// chainOf is the chain of certificates, the first one's own first.
func chainOf(certificates []*x509.Certificate) *CertificateChain {
	chain := make([][]byte, len(certificates))
	for i, certificate := range certificates {
		chain[i] = certificate.Raw
	}
	leaf := certificates[0]
	return &CertificateChain{
		Fingerprint: ledger.Fingerprint(chain[0]), chain: chain,
		subject: leaf.Subject.String(), issuer: leaf.Issuer.String(), notAfter: leaf.NotAfter.UTC().Format(time.RFC3339),
	}
}

// VendorCertificate is the certificate a secure connection's vendor
// showed, its own first. A client's handshake always has one.
func VendorCertificate(state tls.ConnectionState) *CertificateChain {
	return chainOf(state.PeerCertificates)
}

// batchCertificateOf is the certificate of signer's key, then the
// authorities above it. An authority from the config that the signature
// rules refuse, such as one with a key type it does not check, is an
// error (from the code review).
func batchCertificateOf(signer Signer) (*CertificateChain, error) {
	certificates := make([]*x509.Certificate, 0, 1+len(signer.Authorities()))
	for _, text := range append([]string{signer.Certificate()}, signer.Authorities()...) {
		certificate, err := signature.ParseCertificate(text)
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
func (v *CertificateChain) attrs() []attribute.KeyValue {
	chain := make([]string, len(v.chain))
	for i, der := range v.chain {
		chain[i] = base64.StdEncoding.EncodeToString(der)
	}
	return []attribute.KeyValue{
		semconv.TLSServerHashSha256(v.Fingerprint),
		semconv.TLSServerSubject(v.subject),
		semconv.TLSServerIssuer(v.issuer),
		semconv.TLSServerNotAfter(v.notAfter),
		semconv.TLSServerCertificateChain(chain...),
	}
}

// New is a notary that signs with keys and hands its records to exporters.
func New(c clock.Clock, exporters Exporter, keys Keys, cfg *config.Config, version string, current func() *config.Config, logger *slog.Logger) *Notary {
	n := &Notary{
		clock: c, exporters: exporters, instance: exporters.ServiceInstanceID(), runStarted: wholeMicros(c.Now()).UTC().Format(time.RFC3339Nano), version: version, config: current, logger: logger,
		keys: keys, chains: map[string]*chain{}, closedChains: map[string]*chain{}, every: cfg.Ledger.Every,
	}
	n.timer = c.AfterFunc(n.every, n.tick)
	return n
}

// Record hands a finished call to the exporters with its trace's hash, its
// place in its integration's open batch and its own hash. A full batch
// closes at once.
//
// The chain and the batch come from the config the call started with, not
// the one in use now, so every Record in a batch is of the config the
// batch names. A Record of another config closes the open batch first
// (Peter, 2026-11-16).
//
// It gives back the Record's hash, so a later Record can point to it, as
// every call Record points to the latest probe of its vendor.
func (n *Notary) Record(ctx context.Context, f Finished) string {
	f.validText()
	cfg, name := f.Config, f.Chain
	// Every time is cut to whole microseconds, so the hashes cover each
	// time as it is sent. The observed time is read once, here, so the
	// time sent is the time hashed (Peter, 2026-11-25).
	at, observed := wholeMicros(f.At), wholeMicros(n.clock.Now())
	for i := range f.Spans {
		f.Spans[i].Start, f.Spans[i].End = wholeMicros(f.Spans[i].Start), wholeMicros(f.Spans[i].End)
	}
	// The trace's hash needs nothing from the batch, so it is worked out
	// before the lock that every call's record waits for.
	traceHash := ledger.Text(n.hashes.Trace(f.Trace.TraceID().String(), evidence.LedgerSpans(f.Trace, f.Spans)))
	n.mu.Lock()
	defer n.mu.Unlock()
	ch := n.chains[name]
	if ch == nil {
		// A chain a reload ended goes on, for a call that started before.
		ch = n.closedChains[name]
		delete(n.closedChains, name)
		if ch == nil {
			ch = &chain{name: name}
		}
		n.chains[name] = ch
	}
	newCertificate := false
	if f.Vendor != nil {
		ch.forgetCertificatesUnless(n.keyInUse())
		_, written := ch.certificates[f.Vendor.Fingerprint]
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
		ch.lastID, ch.config = ledger.NewBatchID(n.clock.Now(), ch.lastID), cfg.Digest
		ch.open = &openBatch{
			id: ch.lastID, config: cfg.Digest, maxRecords: cfg.Ledger.MaxRecords,
		}
	}
	if f.Vendor != nil {
		if newCertificate {
			ch.certificates[f.Vendor.Fingerprint] = n.certificateRecord(ctx, ch.open, f, observed)
		}
		// The call points to the record that keeps its vendor's
		// certificate (Peter, 2026-12-03, Q1). f.attrs was made with room
		// for it.
		f.Attrs = append(f.Attrs, attribute.String("hotline.vendor_certificate.record_hash", ch.certificates[f.Vendor.Fingerprint]))
	}
	hash := n.add(ctx, ch.open, f, traceHash, at, observed)
	if open := ch.open; len(open.leaves) >= open.maxRecords {
		n.close(ch, false)
	}
	return hash
}

// add puts a record in the open batch: it gives the record its trace's
// hash, its place in the batch and its own hash, hands it to the
// exporters, and gives back its hash.
func (n *Notary) add(ctx context.Context, open *openBatch, f Finished, traceHash string, at, observed time.Time) string {
	// f.attrs was made with room for these, so they need no new array.
	attrs := append(f.Attrs, //nolint:gocritic // the caller's f.attrs keeps its length, so it never sees these
		attribute.String("hotline.trace.hash", traceHash),
		attribute.String("hotline.batch.id", open.id),
		attribute.Int("hotline.batch.index", len(open.leaves)),
	)
	call := evidence.Call{
		Event: f.Event, Trace: f.Trace, At: at, Observed: observed, Severity: evidence.Level(attrs), Attrs: attrs, Body: f.Body, Spans: f.Spans, Content: f.Content,
	}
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

// keyInUse is the certificate of the hourly key in use now. It is asked
// for at each call, not when the batch closes, so the first call after a
// new key writes its vendor's certificate again (Peter, 2026-12-02, Q13).
func (n *Notary) keyInUse() string {
	return n.keys.SignerAt(n.clock.Now()).Certificate()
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
func (n *Notary) certificateRecord(ctx context.Context, open *openBatch, f Finished, observed time.Time) string {
	attrs := f.Vendor.attrs()
	// It is filtered by integration like the call it came with.
	for _, kv := range f.Attrs {
		if kv.Key == "hotline.integration.id" {
			attrs = append(attrs, kv)
		}
	}
	// add appends the ledger's four values.
	attrs = slices.Grow(attrs, 4)
	certificate := Finished{Event: evidence.VendorCertificateEvent, Trace: f.Trace, Attrs: attrs}
	// It has no steps of its own, so its trace's hash is of none.
	return n.add(ctx, open, certificate, ledger.Text(n.hashes.Trace(f.Trace.TraceID().String(), nil)), wholeMicros(f.At), observed)
}

// tick closes every open batch, at the end of each window.
func (n *Notary) tick() {
	n.mu.Lock()
	defer n.mu.Unlock()
	// A tick that fired as the proxy stopped does nothing.
	if !n.stopped {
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
func (n *Notary) Reloaded(cfg *config.Config) {
	n.mu.Lock()
	defer n.mu.Unlock()
	// Once stopped, the notary has no chains left to end.
	for name, ch := range n.chains {
		// The probes' chain belongs to no integration, and goes on.
		if name != ProbeChain && cfg.Integration(name).Name != name {
			n.close(ch, true)
			delete(n.chains, name)
			n.closedChains[name] = ch
		}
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
			n.batchCertificate, n.batchCertificateSent, n.batchCertificateAt = n.readBatchCertificate(signer), false, now
		}
		if signing.Authority != nil && now.After(signing.Authority.Certificate.Leaf.NotAfter) {
			// It still signs, as Envoy and HAProxy keep an expired
			// certificate; verify refuses these batches (Peter, 2026-11-26).
			n.logger.Warn("the ledger's signing authority has expired and still signs the new hourly key; verify refuses these batches",
				"cert", signing.CertName, "expired", signing.Authority.Certificate.Leaf.NotAfter.UTC().Format(time.RFC3339))
		}
	}
	if n.batchCertificate != nil && !n.batchCertificateSent {
		// One record keeps the key's certificate for every chain, sent
		// ahead of the first batch record it signs (Peter, 2026-12-04, Q2),
		// and again ahead of the next one while an exporter had no room
		// for it (from the code review). Each copy is the same line, so a
		// file keeps the key before's record too (from the PR review).
		n.batchCertificateSent = n.exporters.BatchCertificate(n.batchCertificateAt, n.batchCertificate.attrs())
	}
	attrs := []attribute.KeyValue{
		attribute.String("hotline.batch.format", ledger.BatchFormat),
		attribute.String("hotline.batch.id", open.id),
		attribute.String("hotline.batch.integration", ch.name),
		attribute.String("hotline.batch.instance", n.instance),
		attribute.String("hotline.batch.run_started", n.runStarted),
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
func (n *Notary) readBatchCertificate(signer Signer) *CertificateChain {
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
func (f *Finished) validText() {
	validAttrs(f.Attrs)
	validAttrs(f.Content)
	for i := range f.Spans {
		f.Spans[i].Name = strings.ToValidUTF8(f.Spans[i].Name, "\uFFFD")
		validAttrs(f.Spans[i].Attrs)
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
