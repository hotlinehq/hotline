# The evidence ledger

*Agreed with Peter, 2026-11-13 to 2026-11-16, and built 2026-11-16. Every field covered: decided and built 2026-11-25 ([decisions 15 to 20](decisions/ledger.md)). Each exporter signs its own batch record, with a self-signed certificate for the key: decided and built 2026-11-26 (decisions 21 to 25). The ledger signs each batch record once, the same for every exporter, with no dropped records listed: decided 2026-12-03 (decisions 55 to 57). Signing sources, memory and a file authority: decided and built 2026-11-26 (decisions 26 to 31). Scenarios: `src/hotline-proxy/internal/proxy/features/ledger.feature` and `verify.feature`. The requirements, with the history of each choice: `evidence-ledger/requirements.md` in the Hotline project files. Replaces the signed records of 2026-10-30 (HMAC with `fingerprintKey`), which are gone.*

Every record, minimal or full, carries a hash of everything it holds. Every 10 seconds the proxy puts the hashes of each integration's records into a tree, and signs the tree's top, with a key the proxy made itself, in a batch record every exporter sends. Each batch points to the one before, so a missing batch shows. Anyone can check the records with `hotline-proxy verify`, with no secret, no config and no network.

Some terms, in plain words:

- A **hash** is a short fingerprint of some bytes (here SHA-256). Anyone can compute it, and any change to the bytes changes it. A hash alone proves nothing, since whoever changes a record can compute a new one. The proof is that the hash rebuilds a root the proxy signed.
- A **tree** (a Merkle tree) pairs hashes up again and again until one hash is left, the **root**. Changing, adding or removing any record changes the root.
- A **signature** (here ML-DSA-87 by default) is made with a private key and checked with the matching public key. Checking gives no power to sign.
- A **chain**: each batch holds the root of the batch before, so a dropped, added or reordered batch breaks it.

## What a call record holds

| Attribute | What it holds |
|---|---|
| `hotline.record.hash` | `sha256:` and the hex of the record's hash. |
| `log.record.uid` | The record's own id, OpenTelemetry's id for one log record: a UUID version 7, the record's observed time in milliseconds, then 74 random bits from the secure random source. Made once, before the hash, so it is the same in every exporter and every send tried again, and a reader can drop a repeat by it. It sits beside the batch id and index, not in their place (Peter, 2026-12-18). Every record has one, the certificate records, batch records and batch certificate records too. |
| `hotline.batch.id`, `hotline.batch.index` | The batch the record is in, and its place in that batch, from 0. |
| `hotline.trace.hash` | The hash of the call's trace (its spans). |
| `hotline.request.body.hash`, `hotline.response.body.hash` | The hash of each body as it passed, an empty body too. Only records with an HTTP exchange have them: a relayed tunnel or tcp connection, or a failed TLS handshake, has none. |
| `hotline.content.hash` | With `content: full` on a file exporter only: the hash of the content kept beside the record (below). |
| `hotline.vendor_certificate.record_hash` | Beside `tls.server.hash.sha256`: the `hotline.record.hash` of the record that keeps that certificate (below), so a search finds exactly that record and no other run's (Peter, 2026-12-03). |
| `tls.server.hash.sha256` | On a call over a secure connection, minimal records and calls that failed after the handshake too: the SHA-256 fingerprint of the certificate the vendor showed, hexadecimal in capitals, as OpenTelemetry names it. The certificate itself is in a record of its own (below). It does not prove the vendor sent the response; it names which certificate answered, so it can be checked against the public lists of issued certificates (Peter, 2026-12-02). |

### The record's hash

The hash covers every field the proxy sends on the record, not only its attributes (Peter, 2026-11-25). SHA-256 over the word `hotline.record.v1` as a piece, then every attribute but `hotline.record.hash` in name order, then these fields, in this order, as if they were attributes with these names:

| Name | What it holds |
|---|---|
| `log.record.timestamp` | The record's time, in microseconds since 1970 (a whole number). |
| `log.record.observed_time` | When what the record is about ended, the same way: such as a call, a stream, a stream item, a WebSocket message or session, or a probe. |
| `log.record.trace_id`, `log.record.span_id` | The trace id and span id in hex. |
| `log.record.severity_number`, `log.record.severity_text` | The level, as OTLP numbers it (9 for `INFO`, 13 for `WARN`, 17 for `ERROR`) and its name. |
| `log.record.event_name` | The event, such as `hotline.request`. |
| `log.record.body` | The record's text: a probe's sentence, empty for every other record. |
| `log.record.resource` | The resource the record is sent with, as one map: the same for every exporter. |

That is the closed list of what the proxy sends on a record: the OTLP LogRecord fields 1, 2, 3, 5, 6, 8, 9, 10, 11 and 12, and the resource. The scope name is always `hotline-proxy`. A test fails when the proxy sends a field that is not on the list. Every time is cut to whole microseconds before it is hashed and sent, so the hash covers the time as sent. The observed time is read once, where what the record is about ended, and passed on, so the time sent is the time hashed.

Each part goes in as raw bytes, with no quoting and no escaping:

- A **piece** is its length as 8 bytes (big-endian), then its bytes.
- An **entry** is its name as a piece, then its value.
- A **value** is one letter for its type, then: `s` text as a piece; `i` whole number as 8 bytes; `f` decimal number as its 8 IEEE 754 bytes; `b` true or false as one byte; `l` list: the count as 8 bytes, then each item as a value; `m` map: the count as 8 bytes, then each entry in name order.

The lengths say where each piece ends, so no two different records give the same bytes.

### The trace's hash

SHA-256 over the word `hotline.trace.v1`, the trace id, then each span in start order (ties by span id). A span gives its id, parent id (empty for none), name, kind, start and end in microseconds, status (`unset`, `ok` or `error`), its flags as OTLP sends them (the trace's flags, and whether its parent is in another program), its count of links, then each link's trace id, span id and flags, then its count of attributes, then its attributes in name order. A link is a span of another trace that this one follows from, such as the failed call that made a probe due.

### The body hashes

SHA-256 over the word `hotline.body.v1`, the word `request` or `response`, the trace id's 16 bytes, the span id's 8 bytes, then the body as it streamed. A WebSocket session's bytes are hashed the same way, with the side `from_app` or `from_vendor` and the session span's id (Peter, 2026-11-18). Both ids are known when the call starts, so the body is hashed as it passes, with no copy and no size limit. The ids are a public salt: they hide that two calls had the same body. They do not hide a short body from someone guessing it.

### Content kept beside the record

A file exporter with `content: full` writes the real values beside the record, under `hotline.content.*`: `url.full`, every request and response header, the bodies (base64) and whether each was cut short. Secrets are written as `REDACTED` ([proxy-file-export.md](proxy-file-export.md)), and the hash covers them as written, so `verify` rebuilds it from the file (Peter, 2026-11-18). The record keeps its normal, redacted attributes exactly as hashed. `hotline.content.hash` is SHA-256 over the word `hotline.content.v1` and the content attributes in name order, the bodies left out (the body hashes already cover them).

## The record of a vendor's certificate

The certificate a vendor showed is kept in a record of its own, `event.name = hotline.vendor_certificate`, which call records point to by its hash, as they point to probes (Peter, 2026-12-03, Q1). It is written by the first call of a chain that shows the certificate, just before that call's record, in the same batch and the same trace, with the call's span id (Q2). It is written again for the first call after each new hourly key, so it is still found after older files are removed; later calls point to the newest one. A batch that has room for only one more record closes first, so the call and the record of its certificate stay together; with `maxRecords: 1` a batch holds the two. Each exporter queues it in the places kept for batch records, so a queue full of calls does not drop it. The console shows no line for it. It is a record like any other: it has a place in its batch, a hash, and a `hotline.trace.hash` over no spans.

| Attribute | What it holds |
|---|---|
| `tls.server.hash.sha256` | The certificate's fingerprint, as on the call records. |
| `tls.server.subject`, `tls.server.issuer`, `tls.server.not_after` | Read from the vendor's own certificate, as OpenTelemetry writes them. |
| `tls.server.certificate_chain` | The certificate with the ones above it, as the vendor sent them, each as base64 of its DER bytes (the standard binary form of a certificate). |
| `hotline.integration.id` | The integration of the call that showed it. When that is not known, `hotline.integration.state` is there in its place. Later calls of the chain `not-passed` point to the same record, also when their own state is another. |

## The record of the batch certificate

The certificate of the hourly key that signs the batch records, with the authorities above it, is kept in a record of its own, `event.name = hotline.batch_certificate`, named as a vendor certificate record is (Peter, 2026-12-04, Q1). Since the default hourly key became ML-DSA-87, that certificate is about 9.9 KB, too big to copy into every batch record. The proxy has one hourly key for all its chains, so it sends one such record for every chain, once for each new key, just before the first batch record signed with it (Q2). Each batch record points to it by its fingerprint, in `tls.server.hash.sha256`, which the batch signature covers. The key is made fresh by this proxy, so its fingerprint can only find this record. The record is outside every batch: it has no trace, no place in a batch and no record hash. It has a `log.record.uid`, made once for each key, so every copy is the same line. A certificate checks itself against its fingerprint, and the authority above it vouches for it. Each exporter queues it in the places kept for batch records, so a queue full of calls does not drop it. When an exporter has no room even there, the record is sent again to that exporter alone, the same line with its first time, before each next batch record until it takes it. When the hourly key's certificate or an authority above it cannot be read back, no record is sent, the proxy warns, and verify refuses those batches as `batch_certificate_not_found`. When the vault could not make a key, there is no certificate record and its batches are let go with a warning, as before. The file exporter writes the two newest ones again at the start of each new file, so every file holds the certificate of every batch in it, and removing the oldest files never leaves a batch without it (Q3). The console shows no line for it.

| Attribute | What it holds |
|---|---|
| `tls.server.hash.sha256` | The fingerprint of the batch certificate: SHA-256 of its DER bytes, hexadecimal in capitals. |
| `tls.server.subject`, `tls.server.issuer`, `tls.server.not_after` | Read from the batch certificate, as OpenTelemetry writes them. No signature covers them, so verify reads them again from the certificate and reports a record whose copy differs as `batch_certificate_mismatch` (Peter, 2026-12-07). |
| `tls.server.certificate_chain` | The batch certificate, then each authority above it, the one that signed it first, each as base64 of its DER bytes. |

The level is `INFO`. A search for one `tls.server.hash.sha256` finds the certificate and every batch it signed; the event name tells a batch certificate record from a vendor's.

## What a batch record holds

A batch leaves as one OTLP log record, `event.name = hotline.ledger.batch`, after the batch's call records. The ledger builds the batch record, asks the vault (the proxy's in-memory place for the signing key) for a signer, and signs the record once, apart from the calls, so no call waits on signing. Every exporter gets the same signed record, and adds nothing to it (Peter, 2026-12-03). So every copy holds the same batch record for a batch. A batch record does not name its exporter (Peter, 2026-11-29), and lists no records an exporter dropped: a record an exporter dropped is missing from that copy, and verify reports its batch as `record_missing`. Every OTLP exporter has a disk queue, so a busy collector costs no record (Peter, 2026-12-03).

| Attribute | What it holds |
|---|---|
| `log.record.uid` | The batch record's own id, made as a call record's is, when the batch closes, so the signature covers it. |
| `hotline.batch.format` | `hotline.batch.v1`. |
| `hotline.batch.id` | A UUID version 7, new for each batch. |
| `hotline.batch.integration` | The integration the chain is for, or `not-passed`, or `not-confirmed`. |
| `hotline.batch.instance` | The run's `service.instance.id`: the one the `records.transform` labels set, or a random id per run. |
| `hotline.batch.run_started` | When this run of the proxy started, in UTC, to the microsecond, so two runs of the same instance are told apart. On every batch. |
| `hotline.batch.sequence` | 0 for the first batch of the chain in this run, then 1, 2 and so on. |
| `hotline.batch.previous` | The root of the batch before. Not on sequence 0. |
| `hotline.batch.records`, `hotline.batch.root` | How many records, and the root of their tree. |
| `hotline.batch.version`, `hotline.batch.config` | The proxy's version, and the hash of the config as loaded (`sha256:` and the hex). Secrets read from files or the environment are not part of it. |
| `hotline.batch.last` | `true` on the last batch of a clean stop. |
| `tls.server.hash.sha256` | The fingerprint of the certificate of the key that signed the batch record, which points to the `hotline.batch_certificate` record that keeps it (above). |
| `hotline.batch.signature` | The algorithm, a colon, and the base64 of the signature: `ed25519:`, `ml-dsa-44:`, `ml-dsa-65:` or `ml-dsa-87:` from the proxy; `verify` also reads `ecdsa-sha256:`, `rsa-pss-sha256:` and `rsa-pkcs1-sha256:`. |

The level is `INFO`.

The certificate is an X.509 certificate for the hourly key (ML-DSA-87 unless `ledger.signing.hourlyKeyType` says another type; `ed25519` starts with a warning), made by the vault, marked "not an authority", and holding a mark only Hotline gives: the batch signing policy (a certificate policy, the field an authority fills by its own rules), `2.25.268575753008719489395938004073652210132`, a number made once from a random UUID, which needs no registration. A company authority that signs the hourly keys must add it. `verify` refuses a batch certificate without it as `batch_certificate_policy`, so a certificate an authority issued for something else, such as a website, cannot sign batches (Peter, 2026-12-02). Without `ledger.signing.cert` it is signed by that key itself (Peter, 2026-11-26); with it, by the authority from `certs` (a key whose job is to vouch for other keys), or by a [secret store](proxy-secret-stores.md) such as OpenBao when that entry is `issued`. Its name (common name) is the service, `service.name` from the resource, not the pod; the batch record names its pod as the instance. It is valid from when the key was made for one hour, the start cut down to a whole second and the end cut down plus one second. A self-signed certificate vouches for nothing outside the folder; it gives the key a name and an hour. One under an authority leads to a root authority the person checking can choose to trust.

The tree is the one from Certificate Transparency (RFC 6962): a leaf is SHA-256 of `0x00` and the record's hash, an inner node SHA-256 of `0x01`, left and right, and the split is the largest power of two below the count.

The signature is over the SHA-256 of the word `hotline.batch.v1`, every attribute but the signature in name order, then the record's other fields as a record's hash covers them: its time, observed time, level, event name and resource (with an empty trace and body). Ed25519 and ML-DSA sign that 32-byte digest as it is; ECDSA and RSA sign it as an already hashed SHA-256 value. The ledger fixes the batch record when it closes the batch and signs it right after, in the background; a stop waits for it before the exporters send what they hold. No key is kept: a retry sends the same bytes. A batch record that cannot be signed is let go with a warning, and the chain shows it missing.

## When batches close

- One chain per integration in the config, one, `not-passed`, for everything else, and one, `not-confirmed`, once there is a call whose ID the control plane could not confirm in time: its records say `not_confirmed` in `hotline.integration.state`. No ID that nobody knows gets a chain. `verify --integration not-passed` and `verify --integration not-confirmed` check these two. A dispute is about one integration, so it hands over its own chain only.
- A batch closes every 10 seconds, or at 65,536 records. A window with no calls sends no batch.
- The vault makes a new key in memory at start, again every hour, and at once when a reload changes the key type or the authority, so no batch is signed under an authority after it was replaced; the ledger asks it once for each batch it closes, and signs the batch record with that key. Exporters never see the vault or a key. The key is never written anywhere.
- Each run starts each chain at sequence 0. On a clean stop the proxy sends a last batch for every chain, an empty one too, with `hotline.batch.last`. A chain with no last batch means a crash or a cut-off end.
- A config reload changes `hotline.batch.config` from the next batch on. An integration added starts its chain at 0; one removed closes its chain with a last batch, and so does one that the control plane told of once it is deleted there, or had no call for an hour. A last batch sent empty names the config of the chain's batch before it, not the config in use at the time.
- Every record in a batch is of the config the batch names: the config its call started with, even when a reload came before the record was made. The first record of another config closes the open batch and starts a new one. A record of a call that started before its integration was removed goes on that integration's chain, after its last batch.
- A batch record is never refused for a full queue. At most 64 wait per exporter; when more pile up the oldest goes. The chain shows it as missing, and the proxy's own `hotline.exporter.dropped`, with `hotline.signal batch`, says which exporter lost it (Peter, 2026-11-25).

```yaml
ledger:                       # optional; the values shown are the defaults
  batch:
    every: 10s
    maxRecords: 65536
  signing:                     # optional; left out, ML-DSA-87 keys that sign their own certificates
    hourlyKeyType: ml-dsa-87   # or ml-dsa-44, ml-dsa-65, ed25519 (with a warning)
    cert: batch-authority      # optional; a name in certs, whose authority signs the hourly keys
```

An `issued` entry has a secret store make each hourly key's certificate, so the authority's key stays there; its `fallback` vouches while the store is down. Without a fallback the key before signs on until its certificate ends, about 3 hours, and then batch records are let go with a warning. How to set it up: [proxy-secret-stores.md](proxy-secret-stores.md#certificates-for-the-keys-that-sign-records).

Otherwise `ledger.signing.cert` names a certificate and key pair in `certs`, checked as every cert is (the pair matches and has not expired, the key file is kept out of the config hash), and also that it is a certificate authority and that each certificate in its file is signed by the next one. Its file holds the authority first, then the ones above it; its key may be Ed25519, ECDSA, RSA or ML-DSA. The proxy, `validate` and each reload warn when any certificate in the file has an Ed25519, P-256 or RSA key below 3072 bits, as a forged authority could vouch for a forged hourly key (Peter, 2026-12-04). A refusal at start stops the proxy; at a reload the old config stays in use. An authority that expires while the proxy runs still signs: the proxy logs a warning on each hourly key made under it, and its expiry shows in `hotline.certificate.not_after` with use `ledger.signing`; `verify` refuses those batches.

## hotline-proxy verify

```
hotline-proxy verify <folder> [--integration id] [--body file --span id --side request|response] [--root-authority file]... [--public-root-authorities] [--service name] [--require fact,...] [--format json]
```

It reads a file exporter's folder (`calls.jsonl` and the rotated files, compressed or not) and checks each record's hash, each trace's hash from the spans kept in the line, the content hash and kept bodies, each batch's signature and root, and each run's chain. With `--body` it checks a body someone kept against the hash in the record with that span id. A batch certificate signed by its own key passes as self-signed. Any other must link up, through the batch's authorities, to a root authority it trusts: one in a PEM file given with `--root-authority`, which may repeat. Only those are trusted: a root the computer trusts is no root the person chose, so the computer's own public roots are added only with `--public-root-authorities` (Peter, 2026-12-02). A batch must name its service, in its certificate and its `service.name`, or it is `batch_service_missing`; with `--service`, a batch that names another is `batch_service_unexpected`. Each run and the summary say `batch_signing` (`self_signed`, `root_authority`, or `both` when a reload brought an authority in the middle of a run) and `root_authorities`, the names of the roots its batches lead to.

It reads strictly (Peter, 2026-12-02): a line must be one the file exporter could have written, with its field names in their exact letter case, no name twice in any object, no top-level field the exporter never writes, and nothing after the JSON object. Attribute order stays free, as the hashes sort attributes by name. A line it refuses is a problem with its own code, with the file and line, and verify carries on with the rest of the folder. A refused record line also leaves its batch with `record_missing`. Every copy of a record goes through every check: a copy that checks out and has the same hash at the same place is a repeat, a note. A line holding `hotline.content.*` values must hold `hotline.content.hash`, and one holding `hotline.trace.spans` must hold `hotline.trace.hash`. Its work follows what the folder holds, never a count a line claims, and after 100 problems of one code it counts the rest in `problems_not_listed` and does not list them.

It names four facts and says whether each holds (Peter, 2026-12-02): `authority` (every batch of the run is signed under an authority that leads to a trusted root), `clean-stop` (the run ends with its last batch) and `post-quantum` (every key of every batch, from the hourly key up to the root, is ML-DSA; Peter, 2026-12-04), in each run's `facts`, and `all-batched` (the folder holds no record without a batch record), in the summary's `facts`. `--require` with names separated by commas turns each named fact that does not hold into a problem, with the code of the note that says so (`key_self_certified`, `no_last_batch`, `key_not_post_quantum`, `records_unbatched`). A run with an Ed25519, P-256 or RSA key below 3072 bits anywhere in that chain also gets the note `batch_key_weak`, naming the key and its certificate. A name it does not know is `fact_unknown`, exit 2, so a typing mistake never requires nothing. There is no `all`: a later fact, such as the witness, gets a name of its own. Without `--require` a fact that does not hold leaves the exit code at 0, but the closing line names it in place of "everything checks out". Records with no batch record are never proof: the summary's `records` leaves them out and `records_unbatched` counts them, and `--body` against one is `body_record_unbatched`.

It exits with 0 when everything checks out, 1 when it found a problem, and 2 when it could not open its input or found nothing to check, in both formats. With `--format json` it prints one object, `format: hotline.verify.v1`, with `ok`, `summary`, `runs`, `problems`, `problems_not_listed` (each `code` with its `count`) and `notes`, each with a fixed `code` and a plain `message`.

- Exit 2, input it cannot open or nothing to check: `folder_unreadable`, `file_unreadable` (a file of the folder, or a `--root-authority` file), `file_damaged` (a compressed file that is not gzip, or is cut off), `batch_format_unknown` (a batch record with another `hotline.batch.format`), `folder_empty` (no records and no batch records), `integration_not_found` (`--integration` names one no line has), `fact_unknown` (`--require` names a fact verify does not know).
- Problems, exit 1, a line it refused: `line_not_json` (not one JSON object, such as a line cut off), `line_field_repeated`, `line_field_unknown` (another letter case included), `line_trailing_text`, `line_time_unreadable`, `line_event_unknown`, `line_spans_unreadable` (`hotline.trace.spans` not a list of spans as the exporter writes them).
- Problems, exit 1: `batch_certificate_invalid` (a certificate that cannot be read, is not signed by its own key with no authority named, claims to be an authority, or names another service than the batch record), `batch_certificate_policy` (a certificate without the batch signing policy), `batch_service_missing`, `batch_service_unexpected`, `batch_authority_unlinked` (a certificate not signed by the authority after it, or an authority that is not one), `batch_authority_untrusted` (authorities that lead to no root it trusts), `batch_outside_authority` (a batch closed outside the time an authority is valid), `batch_outside_certificate` (a batch closed outside its certificate's hour), `record_hash_mismatch`, `trace_hash_mismatch`, `trace_unhashed`, `content_hash_mismatch`, `content_unhashed`, `body_hash_mismatch`, `record_extra`, `record_missing` (the missing indexes as ranges, the first in `index`), `batch_count_invalid` (a `hotline.batch.records` below zero or not a whole number), `batch_signature_invalid`, `batch_root_mismatch`, `batch_missing` (one problem for each gap in a run's chain, naming the first batch missing in `batch` and the last in its message), `chain_broken`, `body_mismatch`, `body_record_missing`, `body_record_unbatched`, `body_unreadable`, `batch_certificate_not_found` (a batch record whose fingerprint leads to no batch certificate record in the folder: nothing it holds can be checked), `batch_certificate_mismatch` (a batch certificate record whose first certificate is not the one its `tls.server.hash.sha256` names, or a list with none to read; batches find a certificate by the certificate itself, so only that line is blamed), `record_uid_invalid` (a line whose `log.record.uid` is missing or not a UUID version 7 in lower case), `batch_certificate_uid_taken` (a batch certificate record whose `log.record.uid` another record holds, or a batch certificate record of another certificate: no hash covers it, and a reader that drops repeats by it would drop one of the two; only that line is blamed, Peter, 2026-12-20), `vendor_certificate_mismatch` (a certificate record whose first certificate is not the one its fingerprint names, or a list with none to read; or a call that points to a certificate record of another fingerprint), and the note of each required fact that does not hold.
- Notes, which leave the exit code at 0: `key_self_certified` (on a run with self-signed batches: nothing outside the folder vouches for the key), `records_unbatched`, `no_last_batch`, `body_not_checked`, `vendor_certificate_not_found` (a certificate record a call points to that is not in the run, or is in a batch whose signature fails, as when older files were removed; whether a vendor's certificate is trusted or valid verify does not judge, as the proxy did when it connected), `records_repeated` and `batch_record_repeated` (a record or a batch record sent twice, as a send to a collector that was tried again can leave: it is counted once; Peter, 2026-11-27). A record's copy is a repeat only when it passes every check and has the same hash at the same place; one that differs fails as `record_hash_mismatch`, or as `record_extra` when its hash was rewritten too (Peter, 2026-12-02). A batch record's copy that differs stays, and fails as `chain_broken`. A batch record may differ in its signature alone, as long as that signature checks out, as an ML-DSA key signs the same content differently each time. Another exporter's copy of a batch record is the same record, so it is a repeat too. When two batch records of one batch differ in anything else, the records belong to the first, and the later one is the one reported.

## Limits

- Without the control plane, the batches do not stop a deliberate forger: whoever holds the records can make a new key and sign new batches. The minute entry, the witness and the time stamp, which come with the control plane, anchor the key.
- A record an exporter drops or loses, when a queue is full or a send or a write fails for good, is missing from that exporter's copy, so that copy of its batch cannot rebuild its root. The disk queue every OTLP exporter has makes this rare, and the proxy's own `hotline.exporter.dropped` says which exporter lost what.
- Without an authority, the key's certificate is signed by the key itself, so nothing outside the folder vouches for it, and a folder that names one exporter throughout is only as strong as the key. With a file authority, whoever can read the authority's key file can sign keys for any hour, past ones too; an [`issued`](proxy-secret-stores.md) certificate from a store such as OpenBao keeps the authority's key away from the proxy.
- The build hash waits for secure hardware: a proxy can only report its own.
