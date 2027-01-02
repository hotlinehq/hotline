# Evidence ledger decisions (Peter, 2026-11-13 to 2026-11-16)

Full wording in [docs/proxy-ledger.md](../proxy-ledger.md). Requirements, with the history of each choice: `evidence-ledger/requirements.md` in the project files. Scenarios: `features/ledger.feature` and `features/verify.feature`.

1. Every record, minimal or full, carries a SHA-256 hash, `hotline.record.hash`, not an HMAC. `fingerprintKey`, the HMAC attributes and the old signature format are gone, with no special handling of an old config (still the edge version).
2. Only batches are signed, with Ed25519 and a key the proxy makes in memory at start and every hour. A batch is an RFC 6962 tree of record hashes.
3. One chain per integration in the config, plus `not-passed`. Each run starts each chain at sequence 0; a clean stop sends a last batch for each, an empty one too.
4. A batch closes every 10 seconds or at 65,536 records (`ledger.batch.every`, `maxRecords`). A window with no calls sends no batch.
5. A batch leaves as one OTLP log record, `hotline.ledger.batch`, through every exporter. Each exporter adds the hashes of the records it dropped (up to 1,024, then only a count). At most 64 batch records wait per exporter; past that the oldest goes and the next one says how many were lost. *Changed by 19 and 20 (2026-11-25): the dropped hashes are in a signed drop record of their own, and nothing says how many were lost. Changed by 22 (2026-11-26): in the exporter's own batch record.*
6. The batch carries the proxy's version and the config's hash (secrets left out), signed.
7. `ledger.instance` can name the instance (for example `{ env: POD_NAME }`); the batch then also carries the random run id. *Changed by 32 (2026-11-27): the instance is the `service.instance.id` label, and the run's start time takes the place of the run id.*
8. Body hashes are salted with the call's trace id and span id, no secret. Every record with an HTTP exchange has both, an empty body hashed as zero bytes.
9. `content: full` keeps the real values beside the record under `hotline.content.*`, covered by `hotline.content.hash` (bodies left out: the body hashes cover them).
10. `hotline-proxy verify <folder>` checks a file exporter's folder with no config, key or network. Exit 0, 1 or 2; `--format json` gives `hotline.verify.v1`. *Changed in part by 37 to 41: what each exit code covers, and `input_unreadable` split into codes of their own. Still needs nothing but the folder after 47.*
11. Every record in a batch is of the config the batch names: the config its call started with. A record of another config closes the open batch first. A call still in flight when its integration is removed goes on that integration's chain, after the last batch (Peter, 2026-11-16, from the decomplect review). The same holds for short records: a relay, a refused request or a failed tunnel belongs to the config in use when it arrived, however long a relay lasts (Peter, 2026-11-16).
12. Each exporter keeps the records of a batch it dropped and adds them to that batch's record itself, so the ledger never matches exporters by their place in a list (Peter, 2026-11-16, over keying by endpoint, which two exporters may share). *Still each exporter's own since 19 (2026-11-25), in its drop record rather than the batch record. Changed by 22 (2026-11-26): in the exporter's own batch record.*
13. An empty last batch, sent when a reload removes an integration or at a clean stop, names the config of the chain's batch before it, not the config in use then (Peter, 2026-11-17, from the decomplect review).
14. Later, with the control plane: the minute entry, the witness, the qualified time stamp, and secure hardware for the build hash.

## Every field covered (Peter, 2026-11-25, built 2026-11-25)

From the ADR check: the record hash left out some fields the proxy sends, such as the level, so a failed call's ERROR could become INFO unseen. Requirements, reviewed with decomplect: `decision-tripwires/record-hash-v2-requirements.md` in the project files. Breaking changes are allowed, since only edge builds exist.

15. The record hash covers every field the proxy writes, a closed list by OTLP field number: the attributes, time, trace id, span id, trace flags, level, event name, body, observed time and the full resource as sent (Q5). `verify` reads only the new format. *Changed by 34 (2026-11-29): no trace flags.*
16. The observed time is read once from the proxy's clock before the hash, and that value is both hashed and sent. It still says when the record was written, such as a WebSocket session's end (Q6). *Since packages decision 8 (2026-12-20) it is when what the record is about ended, read by the code that saw it end and passed to the notary, which reads no clock for it. A check that runs after the end no longer moves it later.*
17. The resource labels are no longer per exporter. A top-level `records.transform` list holds steps run on every record before the hash; the only kind for now is `labels`. A `resource` under an exporter refuses the config (Q7, Q8).
18. The trace hash covers span links and span flags, and every time is cut to whole microseconds before it is hashed and sent.
19. The batch record is the same for every exporter and signed once by the ledger. An exporter that dropped records of a batch sends a separate drop record, `hotline.ledger.dropped`, signed when the batch is handed over, with the key passed beside it (Q9, and the decomplect review). *Replaced by 22 (2026-11-26): each exporter signs its own batch record, and there is no drop record.*
20. `hotline.batch.lost_batches` is removed: the signed chain shows a missing batch, and the proxy's own telemetry says which exporter lost it (Q10).

## Each exporter signs its own batch record (Peter, 2026-11-26)

`verify` could not tell that a drop record came from the folder's own exporter: an exporter that dropped nothing sent none, so a record deleted from one copy and covered by another exporter's real drop record passed as a drop. Requirements: `evidence-ledger/verify-own-exporter-requirements.md` in the project files.

21. Every exporter sends its own signed record for every batch, also when it dropped nothing, so `verify` can tell whose copy a folder is (Q1, over a flag naming the exporter).
22. One record per batch per exporter: the ledger builds the batch and signs nothing; each exporter adds `hotline.exporter` and `hotline.batch.dropped_records` (empty when none) or `hotline.batch.dropped_count`, and signs the whole batch record, `hotline.batch.v3`, at `WARN` when it dropped records. The drop record and `hotline.ledger.dropped` are gone (Q2). `verify` takes the exporter most batch records name as the copy's, refuses others as `batch_record_foreign`, and says whose copy it is (`summary.exporter`). *Changed by 33 (2026-11-29): no `hotline.exporter`, and verify names no copy.*
23. The vault, the proxy's in-memory place for the key, makes a new key at start and every hour. The ledger asks it once per batch and hands the key to every exporter beside the batch; exporters never ask it, so a batch is never split across two keys (Q3). It lives in its own package, `internal/vault`, which knows nothing of the ledger; how a signature is written into a batch record stays in the ledger (Peter, 2026-11-26).

24. Each hourly key comes with an X.509 certificate the vault makes and the key signs itself, valid for the key's hour, carried as `hotline.batch.certificate` in place of `hotline.batch.key` (Q4: in the same pull request, since `hotline.batch.v3` was not released). A certificate from a trusted source is the next step. *Done by 28 (2026-11-26): a file authority can sign it. Changed by 62 (2026-12-04): the certificate is kept in a record of its own, which each batch record points to.*
25. The certificate names the service (`service.name`), not the pod (Q5). `verify` refuses one that cannot be read, is not signed by its own key or names another service (`batch_certificate_invalid`), and a batch closed outside its hour (`batch_outside_certificate`); every run gets the note `key_self_certified`. *Changed by 28 and 31 (2026-11-26): a certificate signed by an authority passes when it leads to a trusted root, one claiming to be an authority is refused, and only runs with self-signed batches get the note.*

- Revisit if the trusted source to come issues a certificate per pod rather than per service (Q5).
- Revisit if a remote vault such as OpenBao is put behind the vault (the ledger already asks for a signer rather than a key, since 27), and the `certs` keys move under the vault too, as OpenBao would host them (Peter, 2026-11-26: a next step). A certificate for each hourly key from a trusted source is its own later topic.

## Signing sources: memory and a file authority (Peter, 2026-11-26)

The batch certificate was self-signed, so nothing outside the folder vouched for the key. Spike and requirements: `batch-signing/spike.md` and `batch-signing/requirements.md` in the project files.

26. The source of the signing key is a module chosen in the config (Q1). Built in this order: memory, then a file authority, then an outside service that issues key and certificate (OpenBao PKI), then one that only signs (OpenBao transit) (Q3). Memory and the file authority are built; the OpenBao sources are not.
27. The vault gives the ledger a signer once per batch, not a key: it signs all of a batch's digests in one go, can fail, and gives the certificate and the authorities to put beside the signatures. Each exporter fixes its batch record under the lock and signs afterwards, on its own, so no call waits on signing and a remote signer later needs one call per batch. A batch record that cannot be signed is let go with a warning, and the chain shows it missing.
28. With `ledger.signing.cert`, the certificate authority the config names in `certs` signs each hourly key's certificate; the proxy still makes the keys in memory (Q4). Any authorities above it are accepted, with no path length limit. The hourly certificate is marked "not an authority". A new authority at a reload makes a new hourly key at once; a refused one keeps the old.
29. An authority that expires while the proxy runs still signs; the proxy warns on each hourly key made under it and reports its expiry in `hotline.certificate.not_after` with use `ledger.signing`, and `verify` refuses those batches (`batch_outside_authority`) (Q7).
30. The proxy's own keys are Ed25519 by default; `ledger.signing.hourlyKeyType` can choose ML-DSA-44, ML-DSA-65 or ML-DSA-87 (Q8). `verify` checks Ed25519, ECDSA, RSA and ML-DSA, named in front of each signature (`ed25519:`, `ecdsa-sha256:`, `rsa-pss-sha256:`, `rsa-pkcs1-sha256:`, `ml-dsa-44:` and so on) (Q6).
31. `verify` trusts the computer's public root authorities and the ones given with `--root-authority` (Q5). It reports no levels: each run and the summary say `batch_signing`, `self_signed`, `root_authority` or `both`, with the `root_authorities` its batches lead to (Q10, which replaced Q2 and dropped the policy numbers of Q9). The target is a dispute with a vendor; the qualified time-stamp it needs is a control plane topic. *Changed in part by 43: verify now names facts, and `--require` makes them a must; still no levels. Changed in part by 46: the computer's public root authorities are trusted only with `--public-root-authorities`.*

- Revisit if users can only get plain certificates (for example from cert-manager), not an authority certificate (Q4).
- Revisit if ML-DSA certificates turn out not to verify with the standard library (Q6).
- Revisit if a customer needs post-quantum evidence (Q8).
- Revisit if expired batches go unnoticed until verify runs (Q7).

## The instance is service.instance.id (Peter, 2026-11-27)

32. `ledger.instance` is gone: it named the same thing as the `service.instance.id` label in `records.transform`, and the two could disagree. A batch's `hotline.batch.instance` is the resource's `service.instance.id`, the label or a random id per run. Every batch also carries when its run started, `hotline.batch.run_started`, in place of the random run id `hotline.batch.run`, so two runs of the same instance are told apart; `verify` groups a run by integration, instance and start, and reports `run_started` (Peter, 2026-11-27). Nothing special is done for an old config that still has it.

## The batch record names no exporter (Peter, 2026-11-29)

33. `hotline.exporter` is gone from the batch record. It was the exporter's endpoint or path, which two exporters may share, so it was a weak id anyway. `verify` no longer refuses a batch record as another exporter's. The accepted cost: a record deleted from one copy, with another exporter's batch record swapped in that truly lists it as dropped, is reported as dropped by the exporter, not as tampering. Its hash still shows it existed.
- Revisit if a copy must prove which exporter wrote it, or records are deleted and passed off as drops.

## Records carry no trace flags (Peter, 2026-11-29)

34. No record carries `flags`, in OTLP or the file line, and the record hash no longer covers `log.record.flags`. The word stays `hotline.record.v2`, as no release holds the old one. Spans keep their flags, and the trace hash covers them as before.
- Revisit if a vendor needs the sampled bit on the log record itself.
35. The batch signature no longer covers `hotline.exporter` or the empty flags, and its word stays `hotline.batch.v3` too, for the same reason: no release holds the old one, only edge builds. A folder written by an edge build from 2026-11-26 to 2026-11-29 therefore fails `verify` with `batch_signature_invalid` on every batch, rather than being refused as written by an older edge build (Peter, 2026-12-01, over raising it to `hotline.batch.v4`).
- Revisit if someone needs to verify folders from those edge builds: raise the word to `hotline.batch.v4` and refuse v3 as an older edge build.

36. Every format word goes back to version 1: `hotline.record.v1`, `hotline.trace.v1`, `hotline.batch.v1` (and `hotline.verify.v1` for the report), with no later version. Only edge builds exist, so raising a word protects no one, and breaking changes are allowed (Peter, 2026-12-02). Decisions 34 and 35 said the words stay `v2` and `v3`: they now stay `v1`. Verify no longer refuses `hotline.batch.v1` or `v2` as an older edge build: any other word is simply an unknown format. Folders written by earlier edge builds fail verify.
- Revisit if a release holds a format that a later change must tell apart: raise the word then.

## Verify reads strictly (2026-12-02)

From `evidence-ledger/verify-strict-reading-requirements.md` in the project files, Q1 to Q6; why: `evidence-ledger/threat-analysis.md`, findings 8 and 11 to 16.

37. Verify reads strictly, not by exact bytes: field names in their exact letter case, no name twice at any depth, no unknown top-level field, nothing after the JSON object. It does not write the line again to compare bytes, as a later harmless change in how the exporter writes would fail old genuine folders. Attribute order stays free (Q1).
- Revisit if a respelled value (a number, a time, an escaped character) is found that shows a reader something different from what was hashed. Then exact bytes, with a format word per way of writing, wins.
38. A refused line is a problem with its own code, exit 1, with file and line, and verify carries on: `line_not_json`, `line_field_repeated`, `line_field_unknown`, `line_trailing_text`, `line_time_unreadable`, `line_event_unknown` (an unknown event was skipped in silence before). Input it cannot open is exit 2 with `folder_unreadable`, `file_unreadable`, `file_damaged` or `batch_format_unknown`, in place of the one `input_unreadable`. One code per cause, never one shared (Q2). `batch_format_old` was agreed too, and dropped with decision 36: no older format is left to name.
   - `line_spans_unreadable` (2026-12-08): a line whose `hotline.trace.spans` is not a list of spans as the file exporter writes them, a span or link that is not an object, or a field of theirs missing, unknown or of another kind. Read leniently, spans changed to the number 0, or a parent `null` changed to 0 or to empty text, read as no spans or no parent, so the trace's hash still matched and `verify` passed (found by `FuzzVerifyChange`).
39. Every copy of a record is checked in full. A copy that passes and has the same hash at the same place is a repeat, the note `records_repeated`; a changed copy fails as `record_hash_mismatch`, or as `record_extra` when its hash was rewritten too (Q3). *Changes the repeat rule of 2026-11-27, which compared ids and attributes and skipped the copy's check.*
40. What a line holds, a hash covers: `hotline.content.*` values without `hotline.content.hash` are `content_unhashed`, and `hotline.trace.spans` without `hotline.trace.hash` is `trace_unhashed`. The proxy and the format do not change (Q4).
41. Nothing to check is exit 2: `folder_empty` (no records and no batch records) and `integration_not_found` (Q5). A folder whose every line was refused is not empty: its lines are the problems, exit 1.
- Revisit if scripts need exit 2 to mean only "broken files, try again later". Then an empty folder moves to exit 1.
42. Verify's work follows what the folder holds, never a number a line claims, and there are no fixed limits: a count below zero or not whole is `batch_count_invalid`; missing records are given as ranges; a gap in a chain is one `batch_missing` with the first and last batch; after 100 problems of one code the rest are counted in `problems_not_listed` (Q6).

## Verify names what it established (2026-12-02)

From `evidence-ledger/verify-facts-requirements.md` in the project files, Q7 to Q9; why: `evidence-ledger/threat-analysis.md`, findings 1, 5, 6, 9 and 10.

43. Named facts per run, and `--require` lists the ones that must hold; still no verdict levels (decision 31). A required fact that does not hold is a problem with the code of its note, exit 1. Without the flag the exit codes stay, but the closing line never says "everything checks out" while a fact does not hold. A later part adds a fact with a new name; no name changes meaning (Q7).
- Revisit if one fixed rule for every user is wanted, and renaming the verdict when the witness arrives is accepted.
44. Records with no batch record are kept apart and are never proof: still the note `records_unbatched`, counted in the summary's `records_unbatched` and left out of `records`; `--body` against one is `body_record_unbatched` (Q8).
45. Four facts, each named on its own, and no `all`: `authority`, `clean-stop`, `no-drops`, `all-batched`. A name verify does not know is `fact_unknown`, exit 2. A body cut short stays the note `body_not_checked` and cannot be required (Q9).

## Verify knows what to expect (2026-12-02)

From `evidence-ledger/verify-expectations-requirements.md` in the project files, Q10 and Q11; why: `evidence-ledger/threat-analysis.md`, findings 2 and 17.

46. Verify trusts only the root authorities given with `--root-authority`. `--public-root-authorities` adds the computer's own public roots for someone who needs them. A batch signed under an authority, checked with no root given, is `batch_authority_untrusted`, so the fact `authority` means "leads to a root the person named" (Q10). Replaces the "computer's public root authorities" part of decision 31.
- Revisit if users commonly sign under an authority that sits below a public root and find the flag a burden.
47. An optional `--service` names the service the batches must come from: a batch naming another is `batch_service_unexpected`. A batch with no service name, in its certificate or its `service.name`, is `batch_service_missing`, flag or no flag, as the proxy always writes one. Verify still runs with nothing but the folder (decision 10). No `--instance` flag for now (Q11).
- Revisit if someone needs to pin the instance as well.

## Hourly certificates carry a Hotline-only purpose (2026-12-02)

From `evidence-ledger/verify-expectations-requirements.md` in the project files, Q12; why: `evidence-ledger/threat-analysis.md`, finding 3.

48. The proxy marks every hourly certificate it makes, self-signed or signed by the file authority, with a certificate policy of Hotline's own, and verify refuses a batch certificate without it as `batch_certificate_policy`. The policy is `2.25.268575753008719489395938004073652210132`, made once from a random UUID (no registration needed), in `vault.BatchSigningPolicy` (Peter, 2026-12-02). It is a policy, not an extended key usage, because Go reads a usage only when each part of its number fits in 64 bits, and a 2.25 number does not. Peter chose it over an IANA private enterprise number (a registration) and over a fixed organisation unit text (which whoever asks for a certificate can usually type in). The batch word stays `hotline.batch.v1` (decision 36), so a folder from before the mark fails on its certificates, not by its word. *2027-01-02: an ordinary OpenBao role cannot hold this number, a role in CEL can ([secret-stores.md](secret-stores.md), decision 11), so it stays.*
- Revisit if a key source to be supported (cert-manager is not confirmed) cannot issue a certificate with that policy.

## The vendor's certificate in the evidence (2026-12-02)

From `evidence-ledger/vendor-certificate-requirements.md` in the project files, Q13 and Q14.

49. Every record of a call over a secure connection, minimal ones and calls that failed after the handshake too, carries `tls.server.hash.sha256`, the SHA-256 fingerprint of the vendor's certificate in capitals, OpenTelemetry's name; the record's hash covers it. Records carry the fingerprint only, not the certificate's subject or issuer, since the batch record keeps the whole certificate (Peter, 2026-12-02, Q14).
- Revisit if people need to search or filter records by the certificate's name without opening the batch records.
50. The batch record keeps each certificate a vendor showed, with the ones above it as sent, under `hotline.batch.vendor_certificates.<fingerprint>`: in the first batch of its chain with a record naming it, and again in the first after each new hourly key. The batch signature covers it. Certificates are matched to records by fingerprint, not by time, as two certificates can be in use at once (Peter, 2026-12-02, Q13). A certificate counts as kept once its batch record is made, so when an exporter loses that batch record, its copy lacks the certificate until the next hourly key: the lost batch shows as `batch_missing`, and the records naming the certificate get `vendor_certificate_not_found` notes, which is accepted (from the code review).
- Revisit if the batch record is getting too many jobs: then the certificate becomes a record of its own in the chain. *Done by 52 (2026-12-03).*
51. Verify refuses a kept certificate whose fingerprint is not the one it is kept under, as `vendor_certificate_mismatch`, and notes a fingerprint no batch record of its run keeps as `vendor_certificate_not_found`, a note since older files may be gone. A batch record whose certificate or signature fails keeps nothing verify trusts. It does not judge whether the vendor's certificate is trusted or valid. *Changed by 54 (2026-12-03): verify checks certificate records and the pointer to them.*
- Revisit if a buyer of the evidence wants verify to check vendor certificates against the public lists of issued certificates.

## The vendor's certificate is a record of its own (2026-12-03)

From `evidence-ledger/certificate-link-requirements.md` in the project files. Why: a search by fingerprint also found batches of other runs and other companies that call the same vendor.

52. The certificate a vendor showed is a record of its own, `hotline.vendor_certificate`, with `tls.server.hash.sha256`, `tls.server.subject`, `tls.server.issuer`, `tls.server.not_after` and `tls.server.certificate_chain`. Each call record keeps `tls.server.hash.sha256` and points to it by its hash in `hotline.vendor_certificate.record_hash`, as call records point to probes. The batch record no longer keeps certificates. The format words stay as they are: breaking changes are fine for now (Peter, 2026-12-03, Q1).
- Revisit if the new record kind needs changes in every exporter rather than reusing the path call and probe records take. Then a batch id on each record is the cheaper fix.
53. The certificate record is in the trace and the batch of the first call of the chain that showed the certificate, just before that call's record, with its span id; it is written again for the first call after each new hourly key, the key asked for at the call, not when the batch closes (Peter, 2026-12-03, Q2). A batch with room for only one more record closes first, so the two stay together; with `maxRecords: 1` a batch holds the two. Exporters queue it in the places kept for batch records, so a queue full of calls does not drop it; one that finds even those full lets it go and counts it, as a batch record, and the calls that point to it get notes (from the code review). The console shows no line for it, in text or JSON.
- Revisit if someone needs every certificate of a run listed in one place without opening calls. Then the record gets a trace of its own, like probes.
54. Verify counts the certificate record as a record, and refuses one whose first certificate is not the one its fingerprint names, or a call that points to a certificate record of another fingerprint, as `vendor_certificate_mismatch`. A pointer to a record not in the run, or in a batch whose signature fails, is a note, `vendor_certificate_not_found`, since older files may be gone. `--span` checks a body against the call, never its certificate record.

## The ledger signs each batch record once (Peter, 2026-12-03)

From `batch-signing/sign-in-ledger-requirements.md` in the project files, Q1 to Q3. Why: the disk queue made drops rare, decision 33 had already weakened what a signed drop list proved, and identical batch records in every copy are what a later witness needs.

55. The ledger signs each batch record once, apart from the calls, and hands the same signed record to every exporter. Exporters never see the vault or a signer, and add nothing: `hotline.batch.dropped_records`, `hotline.batch.dropped_count` and the WARN level for drops are gone, and the batch record is always INFO. A record an exporter dropped is missing from its copy, which then cannot prove that batch (`record_missing`). A batch record the ledger cannot sign is let go with a warning; the chain shows it missing. A stop waits for the signing before the exporters send what they hold (Q1, option B, over keeping an unsigned drop list). Replaces decisions 21, 22 and 27's per-exporter signing. The format word stays `hotline.batch.v1` (decision 36).
- Revisit if drops turn out common in practice, or a copy must prove that a missing record was dropped under load rather than deleted.
56. Every OTLP exporter under `exporters` needs `queueFolder` and `queueDisk`; the config is refused without them. File exporters, the console and the `telemetry` exporter are not touched (Q2).
- Revisit if people often run with no writable disk, such as a read-only container.
57. Verify's fact `no-drops` is gone, with `records_dropped`, `batch_unprovable` and `batch_record_foreign`: a dropped record is a missing record, already a problem. `--require no-drops` is `fact_unknown`, exit 2 (Q3). Changes decision 45.

## A changed certificate record is blamed alone (Peter, 2026-12-04)

58. A certificate record that fails its own check (its certificate is not the one its fingerprint names) is the one `vendor_certificate_mismatch`: the calls that point to it are not checked against it, since they were not changed, and the report points at the changed line only (Q2, option A, over letting the fuzz test accept a problem on every call). A call that points to a sound certificate record of another fingerprint is still a problem. Found by the nightly FuzzVerifyChange; its input is kept in `testdata/fuzz/FuzzVerifyChange`. Changes decision 54.
- Revisit if each call that relies on a broken certificate record must be listed.

## ML-DSA-87 is the default hourly key (Peter, 2026-12-04)

From `post-quantum/requirements.md` in the project files, Q1. Why: the NSA advisory of 2026-12-02 is read by cryptographers as putting 256-bit elliptic curves, Ed25519 among them, in doubt, and every folder carries the hourly key's certificate, so a broken key lets anyone forge old batches.

59. The proxy's hourly key is ML-DSA-87 unless `ledger.signing.hourlyKeyType` says otherwise, in place of Ed25519 (changes decision 30's default). ML-DSA-87 is the highest level, chosen over ML-DSA-65. `ed25519` stays a choice, and the proxy and `validate` warn when it is chosen. Folders signed with Ed25519 still verify. The format word stays `hotline.batch.v1`, since the signature already names its algorithm.
- Revisit if the extra 2 KB per batch record over ML-DSA-65 matters for a large customer and lattice attacks have not improved.

## Verify says whether a run is post-quantum (Peter, 2026-12-04)

From `post-quantum/requirements.md` in the project files, Q2.

60. Verify names a new fact, `post-quantum`: it holds when every key of every batch of a run, from the hourly key up to the root its authorities lead to, is ML-DSA. A forged authority can vouch for a forged hourly key, so the whole chain counts. A run where it does not hold gets the note `key_not_post_quantum`, the code `--require post-quantum` turns into a problem. Any run with an Ed25519, P-256 or RSA key below 3072 bits in that chain also gets the note `batch_key_weak`, naming the key and its certificate. A batch whose signing does not check out is left out of both, as it is of `authority`: its own problem says what is wrong, and the fact does not hold when no batch checked out. Old folders still pass unless the fact is required. Chosen over saying nothing and over refusing weak keys, which would fail old folders. `vault.StrengthOf` says what a key is worth, in one place.
- Revisit if public issuers offer ML-DSA roots (Let's Encrypt aims for early February 2027) and customers want weak keys refused by default.

## Weak signing authorities get a warning (Peter, 2026-12-04)

From `post-quantum/requirements.md` in the project files, Q3.

61. The proxy, `validate` and each reload warn when a certificate in the file `ledger.signing.cert` names has an Ed25519, P-256 or RSA key below 3072 bits, as a forged authority could vouch for a forged hourly key. It still signs. The same warning covers the interception authorities (`docs/decisions/connect.md`).
- Revisit if a customer wants a strict mode: then a setting turns the warning into a refusal.

## The batch certificate is a record of its own (Peter, 2026-12-04)

From `evidence-ledger/signing-certificate-requirements.md` in the project files. Since the default hourly key became ML-DSA-87 (pull request 274), its certificate is about 9.9 KB, and every batch record carried it in full: at a batch every 10 seconds, about 3.6 MB an hour per integration, for a certificate that changes once an hour.

62. The certificate of the hourly key, with the authorities above it, is kept in a record of its own, `hotline.batch_certificate`, named as a vendor certificate record is: `tls.server.hash.sha256`, `tls.server.subject`, `tls.server.issuer`, `tls.server.not_after` and `tls.server.certificate_chain` (the batch certificate first). It sits beside the batch records, outside every batch: no trace, no place in a batch, no record hash. Each batch record points to it with `tls.server.hash.sha256`, its fingerprint, and drops `hotline.batch.certificate` and `hotline.batch.authorities`. The key is made fresh by the proxy, so its fingerprint finds only its own record; the reason vendor certificates point by record hash does not apply (Q1, option B, over a record inside a batch pointed to by record hash, after Peter saw both shapes). The format word stays `hotline.batch.v1`: breaking changes are fine for now.
- Revisit if every pointer in the ledger should be a record hash, so one query shape finds them all.

63. The proxy sends one batch certificate record for each hourly key, for all its chains, just before the first batch record signed with it, in the places each exporter keeps for batch records (Q2, over one per chain: with 1000 integrations, one copy an hour against 1000). Accepted: a hand-over of one integration holds the proxy's batch certificate records too, which name only the service; a search by integration finds the batch records, and their fingerprint finds the certificate; and losing that one record leaves every chain's batches of that hour unchecked.
- Revisit if a hand-over of one integration must hold that integration's lines alone.

64. The file exporter writes the newest batch certificate record again at the start of each new file, so every file holds the certificate of its batches and removing the oldest files never strands one (Q3, over once an hour only, which strands batches under heavy load). It costs one line of about 9.9 KB per new file. Vendor certificate records keep that gap for now.
- Revisit if vendor certificates need the same, or files get small enough for the repeated line to matter.

65. Verify finds a batch certificate record by the fingerprint of the certificate it keeps first, not by the one it claims. A record whose claim is another is `batch_certificate_mismatch`, and only that line is blamed. A batch whose fingerprint leads to no certificate in the folder is `batch_certificate_not_found` and is refused, as a batch whose certificate cannot be read was: nothing it holds can be checked. Copies of one record, as each new file starts with one, are expected and not reported.

## The batch certificate record's copies are checked (Peter, 2026-12-07)

The nightly fuzz found that a changed `tls.server.not_after` or `observed_time` on a batch certificate record passed verify: no signature covers the record (62).

66. Verify reads the subject, issuer and expiry from the certificate a batch certificate record keeps, and a record whose `tls.server.subject`, `tls.server.issuer` or `tls.server.not_after` says otherwise is `batch_certificate_mismatch`, blamed alone. The record's times, severity and resource have nothing to be checked against and stay unchecked; the fuzz test lists them as such (Q1, option B, over leaving the copies unchecked).
- Revisit if the record moves inside a batch, so a record hash covers every field.

67. A call record no longer holds `tls.server.not_after`: it was a leftover copy of the expiry the vendor certificate record keeps, which the call points to (Peter, 2026-12-07).

## Verify in its own package (Peter, 2026-12-07)

68. `hotline-proxy verify` lives in `internal/verify` (`verify.Run`, `verify.Options`), not in the proxy's root package, so its imports prove decision 10: it reaches the ledger, the vault and the file exporter's line reader, and nothing of the running proxy. The two things it shared with the root package moved to `internal/ledger`, beside the hashes they belong to: `ledger.CopySide`, the side name of a body copy's hash, which the proxy writes and verify checks, and `ledger.Fingerprint`, a certificate's fingerprint. Its nightly mutation run tests it with the whole module's tests, as the scenarios that catch its planted bugs live in the root package. Picked over keeping it in the root package, where nothing but habit kept it apart (from the package map review, Q1). Revisit if verify comes to need something only the running proxy has; that would break decision 10 first.

## The notary in its own package (Peter, 2026-12-07)

69. The running part of the ledger, which places each record in its chain's open batch, closes and links batches and signs them, is `internal/notary` (`notary.Notary`, `notary.New`), not the root package's `ledger.go` and its type `book`. It is named for what it gives: it vouches that the records are unchanged and complete, as a notary does, and verify is the one who checks; a witness, later, would check the notary. Picked over `book` (says nothing), `log` (the word of RFC 6962 and 9162, out: it clashes with OpenTelemetry's log records and Go's `log`), `sequencer` (Trillian's word, too generic), `evidence` (two words, ledger and evidence, for one feature) and `proof` (out: it promises more than it gives without the control plane). It cannot go into `internal/ledger`: it sends through `export`, which imports `internal/ledger`, and verify, which shares `internal/ledger`, must not get the live signer. What a call leaves for it is `notary.Finished`; `notary.Record` makes its text valid UTF-8 first, so no caller can forget. The proxy's `Clock` and `Timer` live in `internal/clock`, which both share, and the root package keeps its names for them. The probes' chain is `notary.ProbeChain` (from the package map review, Q2 and Q3). Revisit if the notary comes to need more of the call path than what `Finished` carries.

## The notary defines its exporter; the records are their own package (Peter, 2026-12-07)

70. The notary does not know `internal/export`. It defines the `Exporter` interface it needs (the service name and instance id, `LedgerRecord` and `BatchRecord` for what the hashes cover, and `Call`, `Batch` and `BatchCertificate` to send), and `export.Exporters` implements it. The data those methods pass is the proxy's domain, so it lives in `internal/evidence`, a package of plain values that the proxy, the notary, export and verify all import: `evidence.Call` (a record and its steps), `evidence.Batch`, `evidence.Span` with its `Status`, the event names (`evidence.CallEvent` and the rest), `evidence.Level` and `evidence.LedgerSpans`. It is named for what it holds, the evidence; `ledger` holds the rules for hashing and chaining it, `notary` vouches for it, `export` sends it and `verify` checks it. Picked over the notary owning the data (export would import the notary, and verify would need it for the event names) and over leaving the data in export (the notary would still know export). The file line's own names, such as `export.TraceSpans` and `export.ReadLine`, stay in export (from the package map review, Q4). Revisit if a second notary or exporter needs a narrower interface.

## Rules, keys, signing and checking apart (Peter, 2026-12-07)

71. `internal/ledger` holds rules only and imports nothing of ours: hashes, the tree, batch ids, what a signature covers (`SignedDigest`) and how it is written and read in a batch record (`WithSignature`, `SignatureOf`). Signing is the notary's: it defines `notary.Keys` (`SignerAt(now)`) and `notary.Signer` (`Algorithm`, `Certificate`, `Authorities`, `Sign`), and the proxy hands it the vault's hourly keys, under the config in use, through them. Checking is verify's (`checkSignature`, `signedBy`). The pure rules of signatures, the algorithm names, reading a certificate, checking a signature, a key's strength and the batch signing policy, moved from the vault to `internal/signature`, which holds no key; the vault keeps only the hourly keys. So verify never touches the key store, and the notary knows the vault only through what it needs, which is now the general rule for the proxy's packages (the `hotline-go-proxy` skill, section 4). Picked over moving only the acts (verify would still import the vault) and over interfaces in the ledger (checking is pure, so verify would still need the vault's code). From the package map review, Q5, option 4. Revisit if a second signer, such as a key in secure hardware, needs more than the four methods.

72. Every record gets `log.record.uid`, OpenTelemetry's id for one log record, so the control plane can drop a record a send tried again delivered twice (Peter, 2026-12-18, Q1 of the record id thread). It is a UUID version 7 from `ledger.NewRecordUID`, the code that makes batch ids, without the batch id's counting up from the one before, so ids cannot be guessed from each other. Picked over a ULID, the form OpenTelemetry suggests, in our own code or from `oklog/ulid`: the standard allows a UUID, and this needs no new code or library. It is made when the notary adds the record, from the record's observed time, before the hash, so every copy carries it and verify sees it changed; a batch record gets one when its batch closes, and the batch certificate record one for each key. It sits beside the batch id, the index and the sequence, never instead of them: those serve other purposes. Revisit if ingest needs the shorter 26-letter ULID form.

73. `hotline-proxy verify` checks every record's `log.record.uid` (Peter, 2026-12-20, Q1 of the fuzz failures thread). Every line must hold one, a UUID version 7 in lower case, as `ledger.NewRecordUID` makes it, or it is `record_uid_invalid`. A batch certificate record is covered by no hash and no signature, so a changed id there went unnoticed (the nightly `FuzzVerifyChange` found it the night after decision 72). A reader drops repeats by this id, so an id copied from a real call could make it drop that call. So a batch certificate record whose id another record holds is `batch_certificate_uid_taken`, blamed on that line; only the copies of one batch certificate record share an id. A record, batch record or batch certificate record that fails its own checks is the changed one and is blamed for that instead. Two batch certificate records of different certificates that share an id are both blamed, as nothing tells which one changed. With `--integration`, only that integration's records and batch records are judged, as for every other check. Known gap: an id changed to another well-formed id that no record holds is not noticed on a batch certificate record, as nothing covers it. Picked over listing the field as unchecked in the fuzz test, which would have left the copied id unseen. Revisit if the control plane checks ids itself before it drops a repeat.

## Tripwires (2026-11-25)

- Confirmation: `hotline-proxy verify` passes on the folder a file exporter wrote during a short run of the proxy, and every field of a record is covered by its hash.
- Revisit if batches of 10 seconds are too slow for the control plane, a run often fills a batch at 65,536 records, or a customer needs a signing key that outlives one run.
