// Package verify is the command hotline-proxy verify: it checks the
// records a file exporter wrote, with nothing but the folder. It needs no
// config, key or network, and it imports nothing of the running proxy, so
// it cannot come to depend on one (Peter, 2026-12-07).
package verify

import (
	"bytes"
	"cmp"
	"compress/gzip"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	proxyconfig "hotline-proxy-config"
	"io"
	"maps"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"

	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/log"

	"hotline-proxy/internal/evidence"
	"hotline-proxy/internal/export"
	"hotline-proxy/internal/ledger"
	"hotline-proxy/internal/signature"
)

// The exit codes of verify, in both formats.
const (
	verifyOK         = 0
	verifyProblem    = 1
	verifyUnreadable = 2
)

// listedPerCode is how many problems of one code the report lists; the rest
// are counted (Peter, 2026-12-02, Q6).
const listedPerCode = 100

// Options say what hotline-proxy verify checks and how it prints.
type Options struct {
	// Folder is a file exporter's folder.
	Folder string
	// Integration, when set, checks that integration's records alone.
	Integration string
	// Body, Span and Side, when set, check a body someone kept against the
	// hash in the record with that span id: request or response.
	Body, Span, Side string
	// JSON prints one JSON object in place of plain lines.
	JSON bool
	// RootAuthorities are files of root authority certificates, in PEM,
	// trusted beside the computer's own (Peter, 2026-11-26).
	RootAuthorities []string
	// Require names facts that must hold for each run, such as authority
	// or clean-stop: one that does not hold is a problem (Peter,
	// 2026-12-02, Q7).
	Require []string
	// Service, when set, is the service the batches must name (Peter,
	// 2026-12-02, Q11).
	Service string
	// PublicRootAuthorities trusts the computer's own public root
	// authorities beside RootAuthorities, which alone are trusted without
	// it (Peter, 2026-12-02, Q10).
	PublicRootAuthorities bool
}

// Run checks the records a file exporter wrote, with nothing but the
// lines (docs/proxy-ledger.md): each record's hash and its trace's, each
// batch's root and signature, and each run's chain. It prints what it
// found and gives the exit code: 0 when everything checks out, 1 for a
// problem, 2 when it could not read its input.
func Run(out io.Writer, o Options) int {
	v := &verifier{o: o, listed: map[string]int{}, notListed: map[string]int{}, batchCertificates: map[string][]string{}}
	// A stop is input verify cannot open, a fact it does not know, or
	// nothing to check: verify reports it with exit code 2.
	stop := v.knowsRequiredFacts()
	if stop == nil {
		stop = v.trust()
	}
	if stop == nil {
		stop = v.read()
	}
	if stop == nil {
		stop = v.nothingToCheck()
	}
	if stop == nil {
		v.check()
		v.requireFacts()
	}
	code := verifyOK
	switch {
	case stop != nil:
		code = verifyUnreadable
		v.add(*stop)
	case v.problemCount() > 0:
		code = verifyProblem
	}
	if o.JSON {
		v.printJSON(out, code)
	} else {
		v.printText(out)
	}
	return code
}

type verifier struct {
	o Options
	// roots are the root authorities trusted: the computer's own and those
	// the person gave.
	roots   *x509.CertPool
	records []*lineRecord
	batches []*lineBatch
	runs    []*verifiedRun
	// problems and notes are what the checks found; matched and cut count
	// the kept bodies checked and those cut short.
	problems []finding
	notes    []finding
	matched  int
	cut      int
	body     *bodyResult
	// listed counts the problems of each code the report lists, and
	// notListed those found past listedPerCode.
	listed, notListed map[string]int
	// unbatched counts the records whose batch has no batch record.
	unbatched int
	// recordsAndBatchesRead counts the record and batch record lines read,
	// of any integration.
	recordsAndBatchesRead int
	// batchCertificates are the chains the batch certificate records keep,
	// by the fingerprint of the certificate each keeps first, which batch
	// records point with (Peter, 2026-12-04, Q1).
	batchCertificates map[string][]string
	// certificateUIDs are the log.record.uid of each batch certificate
	// record read, in the order read. No hash covers them, so each is
	// checked against the ids of the other records (Peter, 2026-12-20).
	certificateUIDs []certificateUID
}

// certificateUID is the log.record.uid of one batch certificate record
// that checks out, with the fingerprint of the certificate it keeps and
// where it was read.
type certificateUID struct {
	place
	uid, fingerprint string
}

// add adds a problem, or counts it when its code already has
// listedPerCode problems listed.
func (v *verifier) add(f finding) {
	if v.listed[f.Code] >= listedPerCode {
		v.notListed[f.Code]++
		return
	}
	v.listed[f.Code]++
	v.problems = append(v.problems, f)
}

// problemCount counts every problem found, listed or not.
func (v *verifier) problemCount() int {
	n := len(v.problems)
	for _, more := range v.notListed {
		n += more
	}
	return n
}

// nothingToCheck stops verify when the folder holds nothing it can check:
// no record and no batch record, or none of the integration asked for. A
// folder of lines that were all refused is not empty: those are problems.
func (v *verifier) nothingToCheck() *finding {
	switch {
	case v.recordsAndBatchesRead == 0 && len(v.problems) == 0:
		return &finding{Code: "folder_empty", Message: "the folder " + safe(v.o.Folder) + " holds no records and no batch records"}
	case v.o.Integration != "" && v.recordsAndBatchesRead > 0 && len(v.records) == 0 && len(v.batches) == 0:
		return &finding{Code: "integration_not_found", Message: "no record or batch record in the folder names the integration " + safe(v.o.Integration)}
	}
	return nil
}

// finding is one problem or note, as the JSON output holds it.
type finding struct {
	Code        string  `json:"code"`
	Integration string  `json:"integration,omitempty"`
	Instance    string  `json:"instance,omitempty"`
	Batch       *int64  `json:"batch,omitempty"`
	BatchID     string  `json:"batch_id,omitempty"`
	Index       *int64  `json:"index,omitempty"`
	SpanID      string  `json:"span_id,omitempty"`
	File        string  `json:"file,omitempty"`
	Line        int     `json:"line,omitempty"`
	Message     string  `json:"message"`
	Indexes     []int64 `json:"indexes,omitempty"`
}

type bodyResult struct {
	SpanID  string `json:"span_id"`
	Side    string `json:"side"`
	Matches bool   `json:"matches"`
}

// place is where a line was read.
type place struct {
	file string
	line int
}

// lineRecord is a call's record as one line holds it.
type lineRecord struct {
	place
	read            export.Line
	traceID, spanID string
	attrs           map[string]any
	batchID         string
	index           int64
	hash            string
	// unbatched says the folder holds no batch record for the record's
	// batch: it is never proof (Peter, 2026-12-02, Q8).
	unbatched bool
	// checksOut says its record hash rebuilt from what it holds.
	checksOut bool
}

func (r *lineRecord) text(name string) string {
	s, _ := r.attrs[name].(string)
	return s
}

// chain is the chain the record is in: its integration's, or the one of all
// calls that are of none, for the same reason.
func (r *lineRecord) chain() string {
	switch r.text("hotline.integration.state") {
	case "":
		return r.text("hotline.integration.id")
	case evidence.StateNotConfirmed:
		return evidence.NotConfirmedChain
	default:
		return evidence.NotPassedChain
	}
}

// lineBatch is a batch record as one line holds it.
type lineBatch struct {
	place
	read  export.Line
	at    time.Time
	attrs map[string]any
	id    string
	// records are the records found that name the batch, by their index.
	records map[int64]*lineRecord
	// signing is how the batch was signed, selfSigned or rootAuthority, and
	// root names the root authority its authorities lead to.
	signing, root string
	// chain is the batch's certificate and every authority up to its
	// root, once its signing checked out.
	chain []*x509.Certificate
	// refused says its certificate or signature failed, so nothing it
	// holds is trusted.
	refused bool
}

func (b *lineBatch) text(name string) string {
	s, _ := b.attrs[name].(string)
	return s
}

func (b *lineBatch) number(name string) (int64, bool) {
	n, ok := b.attrs[name].(json.Number)
	if !ok {
		return 0, false
	}
	i, err := n.Int64()
	return i, err == nil
}

// verifiedRun is one run of one integration's chain: its batches in
// sequence order.
type verifiedRun struct {
	Integration   string  `json:"integration"`
	Instance      string  `json:"instance"`
	RunStarted    string  `json:"run_started"`
	FirstSequence int64   `json:"first_sequence"`
	LastSequence  int64   `json:"last_sequence"`
	Batches       int     `json:"batches"`
	Records       int     `json:"records"`
	CleanStop     bool    `json:"clean_stop"`
	StoppedAt     *string `json:"stopped_at"`
	// BatchSigning is how the run's batches were signed: self_signed,
	// root_authority, or both when a reload changed it, and
	// RootAuthorities names the roots they lead to (Peter, 2026-11-26).
	BatchSigning    string   `json:"batch_signing"`
	RootAuthorities []string `json:"root_authorities"`
	// Facts says whether each of the run's facts holds: authority,
	// clean-stop and post-quantum (Peter, 2026-12-02, Q7 and Q9, and 2026-12-04; no-drops is gone,
	// Peter, 2026-12-03).
	Facts   map[string]bool `json:"facts"`
	Notes   []string        `json:"notes"`
	batches []*lineBatch
}

// The facts verify names. Each holds or not, and the note that says it
// does not hold is the problem when the fact is required. No name ever
// changes its meaning; a later part adds a fact with a new name (Peter,
// 2026-12-02, Q7 and Q9).
const (
	// factAuthority holds when every batch of a run is signed under an
	// authority that leads to a trusted root.
	factAuthority = "authority"
	// factCleanStop holds when a run ends with its last batch.
	factCleanStop = "clean-stop"
	// factPostQuantum holds when every key of every batch of a run, from
	// the hourly key up to the root, is ML-DSA (Peter, 2026-12-04).
	factPostQuantum = "post-quantum"
	// factAllBatched holds when the folder holds no record without a
	// batch record. It is the folder's, not a run's.
	factAllBatched = "all-batched"
)

// knownFacts are the facts verify names, in the order it lists them.
func knownFacts() []string {
	return []string{factAuthority, factCleanStop, factPostQuantum, factAllBatched}
}

// factNote is the code of the note that says a fact does not hold.
func factNote(fact string) string {
	switch fact {
	case factAuthority:
		return "key_self_certified"
	case factCleanStop:
		return "no_last_batch"
	case factPostQuantum:
		return "key_not_post_quantum"
	}
	return "records_unbatched"
}

// How a batch was signed, as the report says it.
const (
	selfSigned    = "self_signed"
	rootAuthority = "root_authority"
	bothSignings  = "both"
)

// signingOf is how batches were signed, said once for all of them, and the
// root authorities they lead to, sorted. It is empty when no batch's
// signing checked out.
func signingOf(batches []*lineBatch) (string, []string) {
	kinds, roots := map[string]bool{}, []string{}
	for _, b := range batches {
		if b.signing == "" {
			continue
		}
		kinds[b.signing] = true
		if b.root != "" && !slices.Contains(roots, b.root) {
			roots = append(roots, b.root)
		}
	}
	slices.Sort(roots)
	switch {
	case kinds[selfSigned] && kinds[rootAuthority]:
		return bothSignings, roots
	case kinds[rootAuthority]:
		return rootAuthority, roots
	case kinds[selfSigned]:
		return selfSigned, roots
	}
	return "", roots
}

// runKeys is what the keys of a run's batches are worth: whether every
// key, from each hourly key up to its root, is post-quantum, and the first
// certificate whose key is weak, or nil.
type runKeys struct {
	postQuantum bool
	firstWeak   *x509.Certificate
}

// keysOfRun reads runKeys from the batches whose signing checked out. A
// batch whose signing did not check out is skipped, as signingOf skips
// it: its own problem says what is wrong. With no such batch at all,
// nothing is post-quantum.
func keysOfRun(batches []*lineBatch) runKeys {
	keys := runKeys{postQuantum: true}
	checked := false
	for _, b := range batches {
		if b.chain == nil {
			continue
		}
		checked = true
		keys.postQuantum = keys.postQuantum && signature.ChainPostQuantum(b.chain)
		for _, c := range b.chain {
			if keys.firstWeak == nil && proxyconfig.StrengthOf(c.PublicKey).Weak {
				keys.firstWeak = c
			}
		}
	}
	keys.postQuantum = keys.postQuantum && checked
	return keys
}

// trust reads the root authorities the person gave. Only those are
// trusted, unless the person also asks for the computer's own public ones:
// a root the computer trusts is no root the person chose (Peter,
// 2026-12-02, Q10).
func (v *verifier) trust() *finding {
	roots := x509.NewCertPool()
	if system, err := x509.SystemCertPool(); err == nil && v.o.PublicRootAuthorities {
		roots = system
	}
	for _, path := range v.o.RootAuthorities {
		data, err := os.ReadFile(filepath.Clean(path))
		if err != nil || !roots.AppendCertsFromPEM(data) {
			return &finding{Code: "file_unreadable", Message: "the root authority " + safe(path) + " cannot be read as PEM certificates"}
		}
	}
	v.roots = roots
	return nil
}

// read reads every file of the folder, the rotated ones first, oldest
// first, then the current one.
func (v *verifier) read() *finding {
	entries, err := os.ReadDir(v.o.Folder)
	if err != nil {
		return &finding{Code: "folder_unreadable", Message: "the folder " + safe(v.o.Folder) + " does not exist or cannot be read"}
	}
	var rotated []string
	current := false
	for _, e := range entries {
		name := e.Name()
		switch {
		case name == "calls.jsonl":
			current = true
		case strings.HasPrefix(name, "calls-") && (strings.HasSuffix(name, ".jsonl") || strings.HasSuffix(name, ".jsonl.gz")):
			rotated = append(rotated, name)
		}
	}
	slices.Sort(rotated)
	if current {
		rotated = append(rotated, "calls.jsonl")
	}
	for _, name := range rotated {
		if stop := v.readFile(name); stop != nil {
			return stop
		}
	}
	return nil
}

func (v *verifier) readFile(name string) *finding {
	path := filepath.Join(v.o.Folder, name)
	data, err := os.ReadFile(path) //nolint:gosec // the folder the person named
	if err != nil {
		return &finding{Code: "file_unreadable", Message: safe(path) + " cannot be read"}
	}
	if strings.HasSuffix(name, ".gz") {
		zr, err := gzip.NewReader(bytes.NewReader(data))
		if err != nil {
			return &finding{Code: "file_damaged", Message: safe(path) + " is not gzip"}
		}
		if data, err = io.ReadAll(zr); err != nil {
			return &finding{Code: "file_damaged", Message: safe(path) + " is cut off or damaged"}
		}
	}
	for n, line := range bytes.Split(data, []byte("\n")) {
		// Blank lines are skipped.
		if len(bytes.TrimSpace(line)) > 0 {
			if stop := v.readLine(place{file: path, line: n + 1}, line); stop != nil {
				return stop
			}
		}
	}
	return nil
}

// readLine reads one line. A line the file exporter could not have written
// is a problem of its own, and verify carries on (Peter, 2026-12-02, Q2).
func (v *verifier) readLine(at place, data []byte) *finding {
	line, err := export.ReadLine(data)
	if err != nil {
		v.add(finding{Code: lineCode(err), File: at.file, Line: at.line, Message: err.Error()})
		return nil
	}
	switch line.Event {
	case evidence.BatchEvent:
		v.recordsAndBatchesRead++
		b := &lineBatch{place: at, read: line, at: line.Time, attrs: line.Attributes, records: map[int64]*lineRecord{}}
		if format := b.text("hotline.batch.format"); format != ledger.BatchFormat {
			return &finding{Code: "batch_format_unknown", File: at.file, Line: at.line, Message: fmt.Sprintf("%s line %d: %s is not a known format", safe(at.file), at.line, safe(format))}
		}
		b.id = b.text("hotline.batch.id")
		if v.o.Integration == "" || b.text("hotline.batch.integration") == v.o.Integration {
			v.checkUID(at, line)
			v.batches = append(v.batches, b)
		}
	case evidence.BatchCertificateEvent:
		v.checkUID(at, line)
		v.readBatchCertificate(at, line)
	case evidence.CallEvent, evidence.SessionEvent, evidence.MessageEvent, evidence.StreamEvent, evidence.StreamItemEvent, evidence.ProbeEvent, evidence.VendorCertificateEvent:
		v.recordsAndBatchesRead++
		r := &lineRecord{place: at, read: line, traceID: line.TraceID, spanID: line.SpanID, attrs: line.Attributes}
		r.batchID = r.text("hotline.batch.id")
		r.hash = r.text("hotline.record.hash")
		if n, ok := r.attrs["hotline.batch.index"].(json.Number); ok {
			r.index, _ = n.Int64()
		}
		if v.o.Integration == "" || r.chain() == v.o.Integration {
			v.checkUID(at, line)
			v.records = append(v.records, r)
		}
	default:
		v.add(finding{Code: "line_event_unknown", File: at.file, Line: at.line,
			Message: "the line's event " + safe(line.Event) + " is not one the file exporter writes"})
	}
	return nil
}

// readBatchCertificate keeps the chain a batch certificate record holds,
// found by the fingerprint of the certificate it keeps first, never by the
// fingerprint it claims: a record whose claim is another is a problem of
// its own, and the batches that point to it find it all the same. The
// proxy sends one for each hourly key and the file exporter writes it
// again in each new file, so copies are expected (Peter, 2026-12-04, Q2
// and Q3). It belongs to no integration.
func (v *verifier) readBatchCertificate(at place, line export.Line) {
	problems := v.problemCount()
	values, _ := line.Attributes["tls.server.certificate_chain"].([]any)
	chain := make([]string, len(values))
	for i, value := range values {
		chain[i], _ = value.(string)
	}
	fingerprint, read := keptFingerprint(line.Attributes["tls.server.certificate_chain"])
	switch claimed, _ := line.Attributes["tls.server.hash.sha256"].(string); {
	case !read:
		v.add(finding{Code: "batch_certificate_mismatch", File: at.file, Line: at.line,
			Message: "the batch certificate record keeps no certificate that can be read in tls.server.certificate_chain"})
	case claimed != fingerprint:
		v.add(finding{Code: "batch_certificate_mismatch", File: at.file, Line: at.line,
			Message: "the batch certificate record keeps a certificate whose fingerprint is not its tls.server.hash.sha256"})
	default:
		if name, differs := copiedNameDiffers(line.Attributes, chain[0]); differs {
			v.add(finding{Code: "batch_certificate_mismatch", File: at.file, Line: at.line,
				Message: "the batch certificate record's " + name + " is not what the certificate it keeps says"})
		}
	}
	kept, found := v.batchCertificates[fingerprint]
	switch {
	case !read:
	case found && !slices.Equal(kept, chain):
		// Every copy of one certificate's record is the same, so the first
		// is kept and a changed copy is blamed, whichever file it is in
		// (from the code review).
		v.add(finding{Code: "batch_certificate_mismatch", File: at.file, Line: at.line,
			Message: "the batch certificate record keeps other authorities than an earlier copy of the same certificate"})
	case !found:
		v.batchCertificates[fingerprint] = chain
	}
	// A record that failed its own checks is the changed one, so its id
	// is not judged against the others (from the code review).
	if v.problemCount() == problems {
		uid, _ := line.Attributes["log.record.uid"].(string)
		v.certificateUIDs = append(v.certificateUIDs, certificateUID{place: at, uid: uid, fingerprint: fingerprint})
	}
}

// copiedNameDiffers gives the first of a batch certificate record's
// subject, issuer and expiry that is not what the certificate it keeps
// says. No signature covers the record, so these copies are checked
// against the certificate itself (Peter, 2026-12-07). A certificate that
// cannot be read is left to the batches that point to it, which refuse
// it.
func copiedNameDiffers(attrs map[string]any, kept string) (string, bool) {
	certificate, err := signature.ParseCertificate(kept)
	if err != nil {
		return "", false
	}
	for _, copied := range []struct{ name, want string }{
		{"tls.server.subject", certificate.Subject.String()},
		{"tls.server.issuer", certificate.Issuer.String()},
		{"tls.server.not_after", certificate.NotAfter.UTC().Format(time.RFC3339)},
	} {
		// A missing or non-text copy is a change too, even of a name the
		// certificate leaves empty (from the code review).
		if got, isText := attrs[copied.name].(string); !isText || got != copied.want {
			return copied.name, true
		}
	}
	return "", false
}

// lineCode is the problem code of a line the strict reader refused.
func lineCode(err error) string {
	switch {
	case errors.Is(err, export.ErrNoTime):
		return "line_time_unreadable"
	case errors.Is(err, export.ErrFieldRepeated):
		return "line_field_repeated"
	case errors.Is(err, export.ErrFieldUnknown):
		return "line_field_unknown"
	case errors.Is(err, export.ErrTrailingText):
		return "line_trailing_text"
	case errors.Is(err, export.ErrSpansUnreadable):
		return "line_spans_unreadable"
	}
	return "line_not_json"
}

// check runs every check, in the order a reader takes them in: records,
// batches, then chains.
func (v *verifier) check() {
	v.batches = v.withoutRepeatedBatchRecords()
	// Records belong to the first batch record of their batch. A later one
	// with the same id but other content is checked against the same
	// records, so it is the one found wrong, not the first.
	byID := map[string]*lineBatch{}
	for _, b := range v.batches {
		if first := byID[b.id]; first != nil {
			b.records = first.records
			continue
		}
		byID[b.id] = b
	}
	unbatched := map[string][]*lineRecord{}
	repeated := map[*lineBatch][]int64{}
	kept := v.records[:0:0]
	for _, r := range v.records {
		// Every copy is checked in full: a repeat is a copy that checks
		// out and has the same hash at the same place (Peter, 2026-12-02,
		// Q3).
		b := byID[r.batchID]
		r.checksOut = v.checkRecord(r, b)
		if b != nil {
			if taken := b.records[r.index]; r.checksOut && taken != nil && taken.checksOut && taken.hash == r.hash {
				repeated[b] = append(repeated[b], r.index)
				continue
			}
		}
		kept = append(kept, r)
		if b == nil {
			r.unbatched = true
			v.unbatched++
			unbatched[r.batchID] = append(unbatched[r.batchID], r)
			continue
		}
		// Of two records at one index, the one whose own hash checks out
		// is the batch's, and the other is extra, whichever line comes
		// first: a changed index must not make the record it copies look
		// extra.
		extra := r
		if taken := b.records[r.index]; taken != nil {
			if !taken.checksOut && r.checksOut {
				extra, b.records[r.index] = taken, r
			}
			v.problem(finding{Code: "record_extra", SpanID: extra.spanID, File: extra.file, Line: extra.line,
				Message: "batch " + b.sequenceText() + " holds a record it does not count"}, b)
			continue
		}
		b.records[r.index] = r
	}
	v.records = kept
	for _, b := range v.batches {
		v.checkBatch(b)
		if indexes := repeated[b]; len(indexes) > 0 {
			v.notes = append(v.notes, v.about(finding{Code: "records_repeated", Indexes: indexes,
				Message: fmt.Sprintf("batch %s holds %d records sent twice, at index %s, as a send that was tried again leaves them", b.sequenceText(), len(indexes), joinInts(indexes))}, b))
		}
	}
	v.checkCertificateUIDs()
	v.checkChains()
	for _, id := range slices.Sorted(maps.Keys(unbatched)) {
		records := unbatched[id]
		v.notes = append(v.notes, finding{Code: "records_unbatched", BatchID: id, File: records[0].file, Line: records[0].line,
			Message: fmt.Sprintf("the records naming batch %s have no batch record (%d records)", safe(id), len(records))})
	}
	if v.o.Body != "" {
		v.checkBody()
	}
}

// checkUID checks that a line's log.record.uid is one the proxy makes: a
// UUID version 7 in lower case (ledger.NewRecordUID).
func (v *verifier) checkUID(at place, line export.Line) {
	if uid, _ := line.Attributes["log.record.uid"].(string); !isRecordUID(uid) {
		v.add(finding{Code: "record_uid_invalid", File: at.file, Line: at.line,
			Message: "the line's log.record.uid " + safe(uid) + " is not a UUID version 7 in lower case"})
	}
}

// isRecordUID says whether s is a UUID version 7 as the proxy writes it:
// lower-case hex in groups of 8, 4, 4, 4 and 12, version 7 and the
// standard variant.
func isRecordUID(s string) bool {
	if len(s) != 36 || s[14] != '7' || !strings.ContainsRune("89ab", rune(s[19])) {
		return false
	}
	for i, r := range s {
		switch i {
		case 8, 13, 18, 23:
			if r != '-' {
				return false
			}
		default:
			if !strings.ContainsRune("0123456789abcdef", r) {
				return false
			}
		}
	}
	return true
}

// checkCertificateUIDs blames a batch certificate record whose
// log.record.uid another record holds: a reader that drops repeats by it
// would drop one of the two. Only the copies of one batch certificate
// record share an id. A record or batch record whose own hash or
// signature fails is the changed one and is blamed for that, so it takes
// no id away; nor does a batch certificate record that failed its own
// checks. Two batch certificate records of different certificates that
// share an id are both blamed, as nothing tells which one was changed
// (Peter, 2026-12-20, Q1 of the fuzz failures thread).
func (v *verifier) checkCertificateUIDs() {
	taken := map[string]bool{}
	for _, r := range v.records {
		if r.checksOut {
			taken[r.text("log.record.uid")] = true
		}
	}
	for _, b := range v.batches {
		if !b.refused {
			taken[b.text("log.record.uid")] = true
		}
	}
	fingerprints := map[string]map[string]bool{}
	for _, c := range v.certificateUIDs {
		if fingerprints[c.uid] == nil {
			fingerprints[c.uid] = map[string]bool{}
		}
		fingerprints[c.uid][c.fingerprint] = true
	}
	for _, c := range v.certificateUIDs {
		switch {
		case taken[c.uid]:
			v.add(finding{Code: "batch_certificate_uid_taken", File: c.file, Line: c.line,
				Message: "the batch certificate record's log.record.uid is another record's"})
		case len(fingerprints[c.uid]) > 1:
			v.add(finding{Code: "batch_certificate_uid_taken", File: c.file, Line: c.line,
				Message: "the batch certificate record's log.record.uid is that of a batch certificate record of another certificate"})
		}
	}
}

// checkRecord checks a record's own hashes, and says whether its record
// hash checks out.
func (v *verifier) checkRecord(r *lineRecord, b *lineBatch) bool {
	var attrs, content []attribute.KeyValue
	for name, value := range r.attrs {
		switch {
		case ledger.RecordCovers(name):
			attrs = append(attrs, attribute.KeyValue{Key: attribute.Key(name), Value: valueOf(value)})
		case strings.HasPrefix(name, "hotline.content.") && !strings.HasSuffix(name, ".body"):
			content = append(content, attribute.KeyValue{Key: attribute.Key(name), Value: valueOf(value)})
		}
	}
	at := finding{SpanID: r.spanID, File: r.file, Line: r.line}
	if b != nil {
		// A problem in a record names the batch it belongs to.
		at = v.about(at, b)
		index := r.index
		at.Index = &index
	}
	if ledger.Text(ledger.RecordHash(recordOf(r.read, attrs))) != r.hash {
		at.Code, at.Message = "record_hash_mismatch", "the record with span id "+safe(r.spanID)+" does not match its hotline.record.hash"
		v.add(at)
		return false
	}
	// What a line holds, a hash covers (Peter, 2026-12-02, Q4).
	_, spans := r.attrs[export.TraceSpans]
	switch want := r.text("hotline.trace.hash"); {
	case spans && want == "":
		at.Code, at.Message = "trace_unhashed", "the record with span id "+safe(r.spanID)+" holds steps but no hotline.trace.hash"
		v.add(at)
	case want != "" && !traceMatches(r.traceID, r.read.Spans, want):
		at.Code, at.Message = "trace_hash_mismatch", "the trace of the record with span id "+safe(r.spanID)+" does not match its hotline.trace.hash"
		v.add(at)
	}
	if keepsContent(r.attrs) && r.text("hotline.content.hash") == "" {
		at.Code, at.Message = "content_unhashed", "the record with span id "+safe(r.spanID)+" holds content but no hotline.content.hash"
		v.add(at)
		return true
	}
	if want := r.text("hotline.content.hash"); want != "" && ledger.Text(ledger.ContentHash(content)) != want {
		at.Code, at.Message = "content_hash_mismatch", "the content kept with the record with span id "+safe(r.spanID)+" does not match its hotline.content.hash"
		v.add(at)
	}
	for _, body := range savedBodies() {
		v.checkKeptBody(r, body, at)
	}
	return true
}

// keepsContent says whether a line holds content: full values, which only
// hotline.content.hash covers.
func keepsContent(attrs map[string]any) bool {
	for name := range attrs {
		if strings.HasPrefix(name, "hotline.content.") && name != "hotline.content.hash" {
			return true
		}
	}
	return false
}

// savedBody is a body content: full can save in a line, by its side, and
// the attribute that holds its hash in the record.
type savedBody struct{ side, hashAttribute string }

// savedBodies are the bodies a line can save: a call's request and
// response, and a stream record's stream.
func savedBodies() []savedBody {
	return []savedBody{
		{"request", "hotline.request.body.hash"},
		{"response", "hotline.response.body.hash"},
		{"stream", "hotline.stream.hash"},
	}
}

// checkKeptBody checks a body content: full kept in the line against the
// record's hash of that body, unless it was cut short. A copy that is not
// the bytes that passed, as file names were hidden in it, has a hash of its
// own, which it is checked against instead, cut short or not (Peter,
// 2026-11-26).
func (v *verifier) checkKeptBody(r *lineRecord, body savedBody, at finding) {
	side := body.side
	saved, found := r.attrs["hotline.content."+side+".body"].(string)
	if !found {
		return
	}
	hashSide, hashAttribute := side, body.hashAttribute
	if _, own := r.attrs["hotline.content."+side+".body.hash"]; own {
		hashSide, hashAttribute = side+ledger.CopySide, "hotline.content."+side+".body.hash"
	} else if cut, _ := r.attrs["hotline.content."+side+".body.truncated"].(bool); cut {
		v.cut++
		note := at
		note.Code, note.Message = "body_not_checked", "the "+side+" body kept with the record with span id "+safe(r.spanID)+" was cut short and could not be checked"
		v.notes = append(v.notes, note)
		return
	}
	decoded, err := base64.StdEncoding.DecodeString(saved)
	if err == nil && bodyHashOf(hashSide, r.traceID, r.spanID, decoded) == r.text(hashAttribute) {
		v.matched++
		return
	}
	at.Code, at.Message = "body_hash_mismatch", "the "+side+" body kept with the record with span id "+safe(r.spanID)+" does not match its hash"
	v.add(at)
}

func bodyHashOf(side, traceID, spanID string, body []byte) string {
	var t [16]byte
	var s [8]byte
	_, _ = hex.Decode(t[:], []byte(traceID))
	_, _ = hex.Decode(s[:], []byte(spanID))
	h := ledger.NewBodyHash(side, t, s)
	_, _ = h.Write(body)
	return h.Sum()
}

func (b *lineBatch) sequenceText() string {
	if n, ok := b.number("hotline.batch.sequence"); ok {
		return strconv.FormatInt(n, 10)
	}
	return safe(b.id)
}

// problem adds a problem found in a batch, naming the batch.
func (v *verifier) problem(f finding, b *lineBatch) {
	v.add(v.about(f, b))
}

func (v *verifier) about(f finding, b *lineBatch) finding {
	f.Integration, f.Instance, f.BatchID = b.text("hotline.batch.integration"), b.text("hotline.batch.instance"), b.id
	if n, ok := b.number("hotline.batch.sequence"); ok {
		f.Batch = &n
	}
	if f.File == "" {
		f.File, f.Line = b.file, b.line
	}
	return f
}

func (v *verifier) checkBatch(b *lineBatch) {
	name := "batch " + b.sequenceText()
	if !v.checkCertificate(b, name) {
		// A batch record whose signature fails cannot be trusted for its
		// count or its root, so its records are not judged against them:
		// the batch record is the one changed.
		b.refused = true
		return
	}
	// Verify's work follows what the folder holds, never a count a line
	// claims (Peter, 2026-12-02, Q6).
	count, whole := b.number("hotline.batch.records")
	if !whole || count < 0 {
		v.problem(finding{Code: "batch_count_invalid", Message: name + "'s hotline.batch.records is not a whole number of zero or more"}, b)
		return
	}
	leaves := map[int64][sha256.Size]byte{}
	for index, r := range b.records {
		if index < 0 || index >= count {
			v.problem(finding{Code: "record_extra", SpanID: r.spanID, File: r.file, Line: r.line, Message: name + " holds a record it does not count"}, b)
			continue
		}
		leaves[index] = parseHash(r.hash)
	}
	if found := int64(len(leaves)); found < count {
		first, gaps := missingRanges(leaves, count)
		v.problem(finding{Code: "record_missing", Index: &first,
			Message: fmt.Sprintf("%s has %s of %s records and %s missing", name, thousands(found), thousands(count), gaps)}, b)
		return
	}
	// Every index below count is here, so count is no more than the
	// records found.
	ordered := make([][sha256.Size]byte, count)
	for index, leaf := range leaves {
		ordered[index] = leaf
	}
	if ledger.Text(ledger.Root(ordered)) != b.text("hotline.batch.root") {
		v.problem(finding{Code: "batch_root_mismatch", Message: name + " of that run does not rebuild its root from its records"}, b)
	}
}

// missingRanges are the indexes below count that leaves lacks: the first,
// and a text of them in ranges, such as "index 1 is" or "indexes 1 to 4
// and 7 are". It walks the indexes found, never every index up to count.
func missingRanges(leaves map[int64][sha256.Size]byte, count int64) (int64, string) {
	var gaps []string
	first, next := int64(-1), int64(0)
	single := true
	for _, index := range append(slices.Sorted(maps.Keys(leaves)), count) {
		if index > next {
			if first < 0 {
				first = next
			}
			gap := thousands(next)
			if index-1 > next {
				single = false
				gap += " to " + thousands(index-1)
			}
			gaps = append(gaps, gap)
		}
		next = index + 1
	}
	if single && len(gaps) == 1 {
		return first, "index " + gaps[0] + " is"
	}
	text := strings.Join(gaps[:len(gaps)-1], ", ")
	if text != "" {
		text += " and "
	}
	return first, "indexes " + text + gaps[len(gaps)-1] + " are"
}

// checkVendorCertificates checks the run's vendor certificate records,
// and the one each call points to (Peter, 2026-12-03, Q1). A certificate
// record must keep the certificate its fingerprint names, and a call must
// point to a certificate record of its own fingerprint. A call whose
// certificate record is not in the folder gets a note, not a problem, as
// older files may have been removed (Peter, 2026-12-02, Q13). A
// certificate record in a batch whose signature fails is not trusted, so
// it is not found. Whether the vendor's certificate is trusted or valid is
// not judged: the proxy did when it connected. A certificate record that
// fails its own check is the one problem: the calls that point to it are
// not checked against it, as they were not changed (Peter, 2026-12-04, Q2).
func (v *verifier) checkVendorCertificates(run *verifiedRun) {
	type call struct {
		r *lineRecord
		b *lineBatch
	}
	certificates := map[string]*lineRecord{}
	broken := map[*lineRecord]bool{}
	var calls []call
	for _, b := range run.batches {
		for _, index := range slices.Sorted(maps.Keys(b.records)) {
			r := b.records[index]
			switch {
			case r.read.Event == evidence.VendorCertificateEvent:
				if got, read := keptFingerprint(r.attrs["tls.server.certificate_chain"]); !read || got != r.text("tls.server.hash.sha256") {
					v.problem(finding{Code: "vendor_certificate_mismatch", SpanID: r.spanID, File: r.file, Line: r.line,
						Message: "the certificate record with span id " + safe(r.spanID) + " keeps a certificate whose fingerprint is not its tls.server.hash.sha256"}, b)
					broken[r] = true
				}
				if !b.refused {
					certificates[r.hash] = r
				}
			case r.text("tls.server.hash.sha256") != "":
				calls = append(calls, call{r: r, b: b})
			}
		}
	}
	noted := map[string]bool{}
	for _, c := range calls {
		pointer, fingerprint := c.r.text("hotline.vendor_certificate.record_hash"), c.r.text("tls.server.hash.sha256")
		certificate := certificates[pointer]
		switch {
		case certificate == nil && !noted[pointer]:
			noted[pointer] = true
			run.Notes = append(run.Notes, "vendor_certificate_not_found")
			v.notes = append(v.notes, finding{Code: "vendor_certificate_not_found", Integration: run.Integration, Instance: run.Instance, SpanID: c.r.spanID, File: c.r.file, Line: c.r.line,
				Message: "the certificate record " + safe(pointer) + " that the record with span id " + safe(c.r.spanID) + " points to is not in the run, as when older files were removed"})
		case certificate != nil && !broken[certificate] && certificate.text("tls.server.hash.sha256") != fingerprint:
			v.problem(finding{Code: "vendor_certificate_mismatch", SpanID: c.r.spanID, File: c.r.file, Line: c.r.line,
				Message: "the record with span id " + safe(c.r.spanID) + " names the vendor certificate " + safe(fingerprint) + " but points to a certificate record of another"}, c.b)
		}
	}
}

// keptFingerprint is the fingerprint of the first certificate in a list,
// and whether the list held one to read.
func keptFingerprint(kept any) (string, bool) {
	list, _ := kept.([]any)
	if len(list) == 0 {
		return "", false
	}
	text, _ := list[0].(string)
	der, err := base64.StdEncoding.DecodeString(text)
	return ledger.Fingerprint(der), err == nil
}

// checkCertificate checks the batch record's certificate: that it can be
// read, that the batch record's signature checks out with its key, that it
// is not an authority itself, that it names the service the batch record
// does, and that the batch was closed within the key's hour (Peter,
// 2026-11-26). A certificate signed by its own key is self-signed; any
// other must lead, through the batch's authorities, to a trusted root
// authority (Peter, 2026-11-26). It says whether the signature checks
// out: when it does not, the batch record's count and root are not to be
// trusted.
func (v *verifier) checkCertificate(b *lineBatch, name string) bool {
	chain, found := v.batchCertificates[b.text("tls.server.hash.sha256")]
	if !found {
		// With no certificate, nothing the batch record holds can be
		// checked (Peter, 2026-12-04).
		v.problem(finding{Code: "batch_certificate_not_found",
			Message: fmt.Sprintf("%s points to the certificate %s, which no batch certificate record in the folder keeps", name, safe(b.text("tls.server.hash.sha256")))}, b)
		return false
	}
	signed, err := checkSignature(ledger.BatchFormat, recordOf(b.read, attributes(b.attrs)), chain)
	certificate := signed.Certificate
	service, _ := b.read.Resource["service.name"].(string)
	switch {
	case errors.Is(err, signature.ErrNotACertificate):
		v.problem(finding{Code: "batch_certificate_invalid", Message: "the certificate of " + name + " cannot be read"}, b)
	case len(signed.Authorities) == 0 && !signature.SelfSigned(certificate):
		v.problem(finding{Code: "batch_certificate_invalid", Message: "the certificate of " + name + " is not signed by its own key, and the batch record names no authority that signed it"}, b)
	case err != nil:
		v.problem(finding{Code: "batch_signature_invalid", Message: "the signature of " + name + " does not check out with its key"}, b)
	case certificate.IsCA:
		v.problem(finding{Code: "batch_certificate_invalid", Message: "the certificate of " + name + " is a certificate authority, which a batch's own certificate never is"}, b)
	case !slices.ContainsFunc(certificate.Policies, signature.BatchSigningPolicy().Equal):
		v.problem(finding{Code: "batch_certificate_policy", Message: "the certificate of " + name + " does not hold the policy that marks Hotline's hourly batch keys, so it was made for something else"}, b)
	case service == "" || certificate.Subject.CommonName == "":
		// The proxy always names its service, so a batch that names none is
		// not the proxy's (Peter, 2026-12-02, Q11).
		v.problem(finding{Code: "batch_service_missing", Message: name + " names no service, in its certificate or its service.name"}, b)
	case v.o.Service != "" && service != v.o.Service:
		v.problem(finding{Code: "batch_service_unexpected",
			Message: fmt.Sprintf("%s names the service %s, and verify was told to expect %s", name, safe(service), safe(v.o.Service))}, b)
	case certificate.Subject.CommonName != service:
		v.problem(finding{Code: "batch_certificate_invalid",
			Message: fmt.Sprintf("the certificate of %s names the service %s, and the batch record %s", name, safe(certificate.Subject.CommonName), safe(service))}, b)
	case b.at.Before(certificate.NotBefore) || b.at.After(certificate.NotAfter):
		v.problem(finding{Code: "batch_outside_certificate",
			Message: fmt.Sprintf("%s was closed outside its certificate's hour, at %s, and the certificate is valid from %s to %s", name,
				b.at.UTC().Format(time.RFC3339), certificate.NotBefore.UTC().Format(time.RFC3339), certificate.NotAfter.UTC().Format(time.RFC3339))}, b)
	case len(signed.Authorities) == 0:
		b.signing = selfSigned
		b.chain = []*x509.Certificate{certificate}
	default:
		v.checkAuthorities(b, name, signed)
	}
	return err == nil
}

// checkAuthorities checks that each certificate of a batch is signed by
// the authority after it, then that the last one leads to a trusted root
// authority, each valid when the batch was closed. Each link is checked
// first, as Go's own check says the same for a broken link and an unknown
// root. Go's link check also refuses an authority whose certificate says
// it is not one; an old version 1 certificate, which cannot say, passes
// it as Go lets it pass.
func (v *verifier) checkAuthorities(b *lineBatch, name string, signed signedBy) {
	chain := append([]*x509.Certificate{signed.Certificate}, signed.Authorities...)
	intermediates := x509.NewCertPool()
	for i, authority := range signed.Authorities {
		if chain[i].CheckSignatureFrom(authority) != nil {
			v.problem(finding{Code: "batch_authority_unlinked",
				Message: fmt.Sprintf("the authorities of %s do not link up: certificate %d is not signed by the authority after it, %s, or that one is not an authority", name, i+1, safe(authority.Subject.CommonName))}, b)
			return
		}
		intermediates.AddCert(authority)
	}
	for _, authority := range signed.Authorities {
		if b.at.Before(authority.NotBefore) || b.at.After(authority.NotAfter) {
			v.problem(finding{Code: "batch_outside_authority",
				Message: fmt.Sprintf("%s was closed at %s, outside the time its authority %s is valid, from %s to %s", name, b.at.UTC().Format(time.RFC3339),
					safe(authority.Subject.CommonName), authority.NotBefore.UTC().Format(time.RFC3339), authority.NotAfter.UTC().Format(time.RFC3339))}, b)
			return
		}
	}
	chains, err := signed.Certificate.Verify(x509.VerifyOptions{
		Roots: v.roots, Intermediates: intermediates, CurrentTime: b.at, KeyUsages: []x509.ExtKeyUsage{x509.ExtKeyUsageAny},
	})
	if err != nil {
		top := chain[len(chain)-1]
		v.problem(finding{Code: "batch_authority_untrusted",
			Message: fmt.Sprintf("the authorities of %s lead to %s, which is not a trusted root authority: give its root with --root-authority", name, safe(top.Issuer.CommonName))}, b)
		return
	}
	b.signing = rootAuthority
	verified := chains[0]
	b.root = verified[len(verified)-1].Subject.CommonName
	b.chain = verified
}

// withoutRepeatedBatchRecords are the batch records, less each one sent
// twice, the same in every field as one before it. A send that was tried again can leave a copy (Peter,
// 2026-11-27); it is a note, not a problem. Every exporter sends the same
// signed batch record, so another exporter's copy is a repeat too. An
// ML-DSA key signs the same thing differently each time, so a signature
// may differ, as long as it checks out. A copy that differs in anything else stays, so
// the chain check finds it.
func (v *verifier) withoutRepeatedBatchRecords() []*lineBatch {
	first := map[string]*lineBatch{}
	kept := v.batches[:0:0]
	for _, b := range v.batches {
		if seen := first[b.id]; seen != nil && seen.at.Equal(b.at) && sameButSignature(seen.attrs, b.attrs) && v.signatureChecks(b) {
			v.notes = append(v.notes, v.about(finding{File: b.file, Line: b.line, Code: "batch_record_repeated",
				Message: fmt.Sprintf("batch %s has its batch record sent twice, as a send that was tried again leaves it", b.sequenceText())}, b))
			continue
		}
		if first[b.id] == nil {
			first[b.id] = b
		}
		kept = append(kept, b)
	}
	return kept
}

// sameButSignature says whether two batch records' attributes are the
// same, leaving out hotline.batch.signature.
func sameButSignature(a, b map[string]any) bool {
	a, b = maps.Clone(a), maps.Clone(b)
	delete(a, "hotline.batch.signature")
	delete(b, "hotline.batch.signature")
	return reflect.DeepEqual(a, b)
}

// signatureChecks says whether a batch record's signature checks out with
// the key of the certificate it points to.
func (v *verifier) signatureChecks(b *lineBatch) bool {
	_, err := checkSignature(ledger.BatchFormat, recordOf(b.read, attributes(b.attrs)), v.batchCertificates[b.text("tls.server.hash.sha256")])
	return err == nil
}

func parseHash(text string) [sha256.Size]byte {
	sum, _ := ledger.Parse(text)
	return sum
}

// checkChains groups the batches into runs, one per integration, instance
// and run id, and checks each run's chain: every sequence from 0, each
// batch naming the root of the one before, and a last batch at the end.
func (v *verifier) checkChains() {
	type key struct{ integration, instance, started string }
	runs := map[key]*verifiedRun{}
	var order []key
	for _, b := range v.batches {
		k := key{b.text("hotline.batch.integration"), b.text("hotline.batch.instance"), b.text("hotline.batch.run_started")}
		run := runs[k]
		if run == nil {
			run = &verifiedRun{Integration: k.integration, Instance: k.instance, RunStarted: k.started, Notes: []string{}}
			runs[k] = run
			order = append(order, k)
		}
		run.batches = append(run.batches, b)
	}
	for _, k := range order {
		run := runs[k]
		slices.SortStableFunc(run.batches, func(a, b *lineBatch) int {
			x, _ := a.number("hotline.batch.sequence")
			y, _ := b.number("hotline.batch.sequence")
			return cmp.Compare(x, y)
		})
		run.Batches = len(run.batches)
		expect := int64(0)
		var before *lineBatch
		for _, b := range run.batches {
			seq, _ := b.number("hotline.batch.sequence")
			run.Records += len(b.records)
			if expect < seq {
				// One problem names the whole gap: a sequence number that
				// was changed to a huge one must not make a problem for each
				// batch in between.
				missing, message := expect, fmt.Sprintf("the run's chain is broken: batch %d is missing", expect)
				if seq-expect > 1 {
					message = fmt.Sprintf("the run's chain is broken: batches %d to %d are missing", expect, seq-1)
				}
				v.add(v.about(finding{Code: "batch_missing", Batch: &missing, Message: message}, b))
				before = nil
			}
			switch {
			case seq < expect:
				v.problem(finding{Code: "chain_broken", Message: fmt.Sprintf("the chain is broken: batch %d is there twice", seq)}, b)
			case before != nil && b.text("hotline.batch.previous") != before.text("hotline.batch.root"):
				v.problem(finding{Code: "chain_broken", Message: fmt.Sprintf("the chain is broken between batch %d and batch %d", seq-1, seq)}, b)
			case seq == 0 && b.text("hotline.batch.previous") != "":
				v.problem(finding{Code: "chain_broken", Message: "the chain is broken: batch 0 names a batch before it"}, b)
			}
			before = b
			expect = seq + 1
		}
		run.FirstSequence, _ = run.batches[0].number("hotline.batch.sequence")
		last := run.batches[len(run.batches)-1]
		run.LastSequence, _ = last.number("hotline.batch.sequence")
		if clean, _ := last.attrs["hotline.batch.last"].(bool); clean {
			run.CleanStop = true
			stopped := last.at.UTC().Format(time.RFC3339)
			run.StoppedAt = &stopped
		} else {
			run.Notes = append(run.Notes, "no_last_batch")
			v.notes = append(v.notes, v.about(finding{Code: "no_last_batch", Message: "the run has no last batch: it crashed, or its end is missing"}, last))
		}
		v.checkVendorCertificates(run)
		run.BatchSigning, run.RootAuthorities = signingOf(run.batches)
		keys := keysOfRun(run.batches)
		run.Facts = map[string]bool{
			factAuthority:   run.BatchSigning == rootAuthority,
			factCleanStop:   run.CleanStop,
			factPostQuantum: keys.postQuantum,
		}
		if !keys.postQuantum {
			run.Notes = append(run.Notes, "key_not_post_quantum")
			v.notes = append(v.notes, v.about(finding{Code: "key_not_post_quantum",
				Message: "the run's batches are signed under a key that is not ML-DSA, so a quantum computer could forge them"}, last))
		}
		if weak := keys.firstWeak; weak != nil {
			run.Notes = append(run.Notes, "batch_key_weak")
			v.notes = append(v.notes, v.about(finding{Code: "batch_key_weak",
				Message: fmt.Sprintf("the run's batches are signed under the %s key of %s, which could be forged later: 256-bit elliptic curves are in doubt since 2026-12-02, and RSA below 3072 bits is short",
					proxyconfig.StrengthOf(weak.PublicKey).Name, safe(weak.Subject.CommonName))}, last))
		}
		// A self-signed key is vouched for by nothing outside the folder.
		if run.BatchSigning == selfSigned || run.BatchSigning == bothSignings {
			run.Notes = append(run.Notes, "key_self_certified")
			v.notes = append(v.notes, v.about(finding{Code: "key_self_certified",
				Message: "the run's batches are signed with keys whose certificates the proxy signed itself: nothing outside the folder vouches for them"}, last))
		}
		v.runs = append(v.runs, run)
	}
}

// checkBody checks a body someone kept against the record with its span
// id.
func (v *verifier) checkBody() {
	data, err := os.ReadFile(v.o.Body)
	if err != nil {
		v.add(finding{Code: "body_unreadable", Message: "the body " + safe(v.o.Body) + " cannot be read"})
		return
	}
	for _, r := range v.records {
		if r.read.Event == evidence.VendorCertificateEvent {
			// A certificate record shares its call's span id, and holds no
			// body: the body is the call's (Peter, 2026-12-03, Q2).
			continue
		}
		if r.spanID == v.o.Span && r.unbatched {
			v.add(finding{Code: "body_record_unbatched", SpanID: r.spanID, File: r.file, Line: r.line,
				Message: "the record with span id " + safe(r.spanID) + " has no batch record, so a body is not checked against it"})
			return
		}
		if r.spanID == v.o.Span {
			matches := bodyHashOf(v.o.Side, r.traceID, r.spanID, data) == r.text("hotline."+v.o.Side+".body.hash")
			v.body = &bodyResult{SpanID: r.spanID, Side: v.o.Side, Matches: matches}
			if !matches {
				v.add(finding{Code: "body_mismatch", SpanID: r.spanID, File: r.file, Line: r.line,
					Message: "the " + v.o.Side + " body does not match the record's hotline." + v.o.Side + ".body.hash"})
			}
			return
		}
	}
	v.add(finding{Code: "body_record_missing", SpanID: safe(v.o.Span), Message: "no record has the span id " + safe(v.o.Span)})
}

func (v *verifier) printText(out io.Writer) {
	w := &lines{out: out}
	for _, run := range v.runs {
		ending := "the run ended with a clean stop"
		if !run.CleanStop {
			ending = "the run has no last batch: it crashed, or its end is missing"
		}
		instance := "instance " + safe(run.Instance) + ", started at " + safe(run.RunStarted)
		w.printf("%s's %d records and their traces in %d batches check out (%s, sequence %d to %d); %s",
			safe(run.Integration), run.Records, run.Batches, instance, run.FirstSequence, run.LastSequence, ending)
		if len(run.RootAuthorities) > 0 {
			roots := make([]string, len(run.RootAuthorities))
			for i, r := range run.RootAuthorities {
				roots[i] = safe(r)
			}
			w.printf("%s's batches lead to the root authority %s", safe(run.Integration), strings.Join(roots, ", "))
		}
	}
	if v.matched > 0 {
		w.printf("%d kept bodies match their hash", v.matched)
	}
	if v.cut > 0 {
		w.printf("%d kept bodies were cut short and could not be checked", v.cut)
	}
	if v.body != nil && v.body.Matches {
		w.printf("the %s body matches the record's hotline.%s.body.hash", v.body.Side, v.body.Side)
	}
	for _, n := range v.notes {
		w.printf("note: %s", n.Message)
	}
	for _, p := range v.problems {
		where := ""
		if p.File != "" {
			where = fmt.Sprintf("%s line %d: ", safe(p.File), p.Line)
		}
		w.printf("problem: %s%s", where, p.Message)
	}
	for _, more := range v.problemsNotListed() {
		w.printf("problem: %d more problems with code %s were found and are not listed", more.Count, more.Code)
	}
	verdict := "everything checks out"
	switch n := v.problemCount(); {
	case n == 1:
		verdict = "1 problem found"
	case n > 1:
		verdict = fmt.Sprintf("%d problems found", n)
	case len(v.factsNotHolding()) == 1:
		verdict = "no problems found, but " + v.factsNotHolding()[0] + " does not hold"
	case len(v.factsNotHolding()) > 1:
		missing := v.factsNotHolding()
		verdict = "no problems found, but " + strings.Join(missing[:len(missing)-1], ", ") + " and " + missing[len(missing)-1] + " do not hold"
	}
	w.printf("%d records, %d batches, %d runs: %s", v.batchedRecords(), len(v.batches), len(v.runs), verdict)
	if v.unbatched > 0 {
		w.printf("%d records have no batch record, and are not proof", v.unbatched)
	}
}

// batchedRecords counts the records whose batch has a batch record.
func (v *verifier) batchedRecords() int { return len(v.records) - v.unbatched }

// factsNotHolding are the facts that do not hold for a run or for the
// folder, in the order verify lists them.
func (v *verifier) factsNotHolding() []string {
	var missing []string
	for _, fact := range knownFacts() {
		holds := fact != factAllBatched || v.unbatched == 0
		for _, run := range v.runs {
			if fact != factAllBatched && !run.Facts[fact] {
				holds = false
			}
		}
		if !holds {
			missing = append(missing, fact)
		}
	}
	return missing
}

// knowsRequiredFacts refuses a fact name verify does not know, so a typing
// mistake never requires nothing (Peter, 2026-12-02, Q9).
func (v *verifier) knowsRequiredFacts() *finding {
	for _, name := range v.o.Require {
		if !slices.Contains(knownFacts(), name) {
			return &finding{Code: "fact_unknown", Message: safe(name) + " is not a fact verify knows: " + strings.Join(knownFacts(), ", ")}
		}
	}
	return nil
}

// requireFacts turns the note of each required fact that does not hold
// into a problem with the note's code.
func (v *verifier) requireFacts() {
	notes := v.notes[:0:0]
	for _, n := range v.notes {
		required := slices.ContainsFunc(v.o.Require, func(fact string) bool { return factNote(fact) == n.Code })
		if required {
			v.add(n)
			continue
		}
		notes = append(notes, n)
	}
	v.notes = notes
}

// notListed is how many problems of one code were found past the ones
// listed.
type notListed struct {
	Code  string `json:"code"`
	Count int    `json:"count"`
}

// problemsNotListed are the problems found past listedPerCode, by code.
func (v *verifier) problemsNotListed() []notListed {
	out := []notListed{}
	for _, code := range slices.Sorted(maps.Keys(v.notListed)) {
		out = append(out, notListed{Code: code, Count: v.notListed[code]})
	}
	return out
}

// lines prints plain lines, each one safe for a terminal.
type lines struct{ out io.Writer }

func (l *lines) printf(format string, args ...any) {
	_, _ = fmt.Fprintln(l.out, fmt.Sprintf(format, args...))
}

func (v *verifier) printJSON(out io.Writer, code int) {
	runs := v.runs
	if runs == nil {
		runs = []*verifiedRun{}
	}
	problems, notes := v.problems, v.notes
	if problems == nil {
		problems = []finding{}
	}
	if notes == nil {
		notes = []finding{}
	}
	report := struct {
		Format  string `json:"format"`
		OK      bool   `json:"ok"`
		Summary struct {
			Records         int      `json:"records"`
			Unbatched       int      `json:"records_unbatched"`
			Batches         int      `json:"batches"`
			Runs            int      `json:"runs"`
			Problems        int      `json:"problems"`
			KeptBodies      int      `json:"kept_bodies_matched"`
			BodiesCutOff    int      `json:"kept_bodies_cut_short"`
			BatchSigning    string   `json:"batch_signing"`
			RootAuthorities []string `json:"root_authorities"`
			// Facts holds the folder's own fact: all-batched.
			Facts map[string]bool `json:"facts"`
		} `json:"summary"`
		Runs              []*verifiedRun `json:"runs"`
		Problems          []finding      `json:"problems"`
		ProblemsNotListed []notListed    `json:"problems_not_listed"`
		Notes             []finding      `json:"notes"`
		Body              *bodyResult    `json:"body,omitempty"`
	}{Format: "hotline.verify.v1", OK: code == verifyOK, Runs: runs, Problems: problems, ProblemsNotListed: v.problemsNotListed(), Notes: notes, Body: v.body}
	report.Summary.Records, report.Summary.Batches, report.Summary.Runs = v.batchedRecords(), len(v.batches), len(v.runs)
	report.Summary.Unbatched = v.unbatched
	report.Summary.Facts = map[string]bool{factAllBatched: v.unbatched == 0}
	report.Summary.Problems = v.problemCount()
	report.Summary.KeptBodies, report.Summary.BodiesCutOff = v.matched, v.cut
	report.Summary.BatchSigning, report.Summary.RootAuthorities = signingOf(v.batches)
	data, _ := json.Marshal(report) //nolint:errchkjson // plain strings, numbers and lists always encode
	_, _ = out.Write(export.TerminalSafe(append(data, '\n')))
}

// valueOf is a value read from a line as the attribute the proxy hashed: a
// number with a point or an exponent is a decimal, any other a whole
// number.
func valueOf(v any) attribute.Value {
	switch x := v.(type) {
	case string:
		return attribute.StringValue(x)
	case bool:
		return attribute.BoolValue(x)
	case json.Number:
		if strings.ContainsAny(x.String(), ".eE") {
			f, _ := x.Float64()
			return attribute.Float64Value(f)
		}
		i, _ := x.Int64()
		return attribute.Int64Value(i)
	case []any:
		items := make([]attribute.Value, len(x))
		for i, item := range x {
			items[i] = valueOf(item)
		}
		return attribute.SliceValue(items...)
	}
	// What is left is an object. The file exporter never writes null, so a
	// null someone put in reads as an empty object, and fails its hash.
	x, _ := v.(map[string]any)
	entries := make([]attribute.KeyValue, 0, len(x))
	for name, item := range x {
		entries = append(entries, attribute.KeyValue{Key: attribute.Key(name), Value: valueOf(item)})
	}
	return attribute.MapValue(entries...)
}

// recordOf is a line as its hash or signature covers it, with the
// attributes the hash covers: every field the line holds.
func recordOf(line export.Line, attrs []attribute.KeyValue) ledger.Record {
	return ledger.Record{
		Attrs: attrs, At: line.Time, Observed: line.Observed, TraceID: line.TraceID, SpanID: line.SpanID,
		SeverityNumber: severityNumber(line.Severity), SeverityText: line.Severity, Event: line.Event, Body: line.Body,
		Resource: attributes(line.Resource),
	}
}

// severityNumber is the number OTLP gives a level the proxy writes by its
// name, 0 for a name it never writes.
func severityNumber(text string) int {
	for s := log.SeverityTrace1; s <= log.SeverityFatal4; s++ {
		if s.String() == text {
			return int(s)
		}
	}
	return 0
}

// attributes are values read from a line as the attributes the proxy
// hashed.
func attributes(values map[string]any) []attribute.KeyValue {
	attrs := make([]attribute.KeyValue, 0, len(values))
	for name, value := range values {
		attrs = append(attrs, attribute.KeyValue{Key: attribute.Key(name), Value: valueOf(value)})
	}
	return attrs
}

// traceMatches says whether a line's spans have the trace hash want. A span
// id the proxy never writes does not match.
func traceMatches(traceID string, raw []export.LineSpan, want string) bool {
	spans, err := lineSpans(raw)
	return err == nil && ledger.Text(ledger.TraceHash(traceID, spans)) == want
}

// lineSpans are the spans a line holds, as the trace's hash covers them.
func lineSpans(raw []export.LineSpan) ([]ledger.Span, error) {
	spans := make([]ledger.Span, 0, len(raw))
	for _, s := range raw {
		id, err := ledger.ParseSpanID(s.ID)
		if err != nil {
			return nil, err
		}
		parent, err := ledger.ParseSpanID(s.Parent)
		if err != nil {
			return nil, err
		}
		var links []ledger.Link
		for _, link := range s.Links {
			links = append(links, ledger.Link{TraceID: link.TraceID, SpanID: link.SpanID, Flags: link.Flags})
		}
		spans = append(spans, ledger.Span{
			ID: id, Parent: parent, Name: s.Name, Kind: s.Kind,
			Start: s.Start, End: s.End, Status: s.Status, Flags: s.Flags, Links: links, Attrs: attributes(s.Attributes),
		})
	}
	return spans, nil
}

// safe is text from the input, with every character that could change a
// terminal written as an escape.
func safe(s string) string {
	if !strings.ContainsFunc(s, isUnsafe) {
		return s
	}
	var b strings.Builder
	for _, r := range s {
		if isUnsafe(r) {
			fmt.Fprintf(&b, `\u%04x`, r)
			continue
		}
		b.WriteRune(r)
	}
	return b.String()
}

func isUnsafe(r rune) bool { return unicode.IsControl(r) || unicode.Is(unicode.Cf, r) }

func joinInts(n []int64) string {
	parts := make([]string, len(n))
	for i, x := range n {
		parts[i] = strconv.FormatInt(x, 10)
	}
	return strings.Join(parts, ", ")
}

// thousands writes a count with commas, as 1,025.
func thousands(n int64) string {
	text := strconv.FormatInt(n, 10)
	for i := len(text) - 3; i > 0; i -= 3 {
		text = text[:i] + "," + text[i:]
	}
	return text
}

// errSignatureInvalid is a batch record whose signature does not check
// out with its certificate's key.
var errSignatureInvalid = errors.New("verify: the signature does not check out with the certificate's key")

// signedBy is what signed a batch record: its certificate, and the
// authorities above it, the one that signed it first.
type signedBy struct {
	Certificate *x509.Certificate
	Authorities []*x509.Certificate
}

// checkSignature checks a batch record of format against chain, the
// certificates its batch certificate record keeps, each as base64 of its
// DER bytes: the batch certificate first, then the authorities above it.
// It reads them as signature.ParseCertificate reads them, and checks the
// signature with the first one's key. It gives what signed it, and an
// error that says which check failed: signature.ErrNotACertificate or
// errSignatureInvalid. Whether the authorities link up and are trusted is
// its caller's business.
func checkSignature(format string, r ledger.Record, chain []string) (signedBy, error) {
	if len(chain) == 0 {
		return signedBy{}, signature.ErrNotACertificate
	}
	var out signedBy
	var err error
	if out.Certificate, err = signature.ParseCertificate(chain[0]); err != nil {
		return signedBy{}, err
	}
	for _, text := range chain[1:] {
		authority, err := signature.ParseCertificate(text)
		if err != nil {
			return signedBy{}, err
		}
		out.Authorities = append(out.Authorities, authority)
	}
	algorithm, sig, found := ledger.SignatureOf(r)
	digest := ledger.SignedDigest(format, r)
	if !found || !signature.Verify(out.Certificate, algorithm, digest[:], sig) {
		return out, errSignatureInvalid
	}
	return out, nil
}
