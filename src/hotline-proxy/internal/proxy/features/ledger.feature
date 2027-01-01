# Agreed with Peter, 2026-11-16. Detail: docs/proxy-ledger.md.
Feature: Records a third party can trust
  Every record, minimal or full, carries a SHA-256 hash of everything it
  holds. Every 10 seconds, or at 65,536 records, the proxy puts the hashes
  of an integration's records into a tree. Each exporter signs the tree's
  root with the proxy's own ML-DSA-87 key, which the vault makes in memory
  every hour. Each integration has its own batches and its own chain. Each
  batch points to the one before, so a missing batch shows. The batch leaves
  as one OTLP log record per exporter, beside the call records. No secret is
  needed to check anything.

  A hash, in plain words: a short fingerprint of some bytes. Anyone can
  compute it, and a change to the bytes changes it. It proves nothing alone;
  the proof is that it rebuilds a root the proxy signed.

  Background:
    Given the shop spec
    And the proxy's clock is a test clock, so a wait of minutes passes at once

  Rule: Every record carries a hash, and no key is needed to check it

    The hash covers every field the proxy sends on the record (Peter,
    2026-11-25): the word hotline.record.v1, then every attribute but the
    hash itself, in name order, then the time, the observed time, the trace
    id, the span id, the level as a number and as text, the event name, the
    body and the resource. A record carries no trace flags (Peter,
    2026-11-29).

    Scenario: A full record carries a hash and no signature
      Given the vendor answers 201 with "X-Request-Id: r1"
      When the app sends POST /orders with "Idempotency-Key: k1" and the json body {"item":"A1","quantity":2}
      Then the record has hotline.record.hash
      And the record has no hotline.signature or hotline.signature_key_id
      And the record has no trace flags
      And the hash checks out when rebuilt from the record alone

    Scenario: A minimal record carries a hash and a place in a batch too
      When the app sends GET /orders with no integration ID
      Then the record is minimal
      And the record has hotline.record.hash, hotline.batch.id and hotline.batch.index
      And the hash checks out when rebuilt from the record alone

    Scenario Outline: A change to the record shows
      Given the vendor answers 201
      When the app sends POST /orders with "Idempotency-Key: k1" and the json body {"item":"A1","quantity":2}
      And <change> in the received record
      Then the hash no longer checks out

      Examples:
        | change                               |
        | http.response.status_code is changed |
        | url.full is changed                  |
        | the trace_id is changed              |
        | the timestamp is changed             |
        | the observed time is changed         |
        | the level is changed                 |
        | the event name is changed            |
        | a body is added                      |
        | a resource label is changed          |
        | hotline.request.body.hash is changed |
        | hotline.trace.hash is changed        |
        | hotline.batch.index is changed       |
        | log.record.uid is changed            |
        | an attribute is added                |
        | an attribute is removed              |

    Scenario: A changed record whose hash was recomputed no longer fits its batch
      When the app sends GET /orders
      And http.response.status_code is changed and hotline.record.hash recomputed in the received record
      Then the hash checks out
      But the batch's root no longer rebuilds from its records

  Rule: Every record has an id of its own, the same in every copy

    Each record carries log.record.uid, OpenTelemetry's id for one log
    record: a UUID version 7, the time the record was written in
    milliseconds, then random bits. It is made once, before the record's
    hash, so every exporter and every send tried again carries the same id,
    and whoever reads the records can drop a repeat by it (Peter,
    2026-12-18). It sits beside the batch id and index, not in their place.

    Scenario: Every record has its own id, made when it was written
      When the app sends GET /orders 3 times
      And 10 seconds pass
      Then every record the exporter got, its batch record and batch certificate record too, has log.record.uid, a UUID version 7 of its observed time
      And no two of them have the same log.record.uid

  Rule: Each body has its own hash, salted with the call's trace id and span id

    The body hash is SHA-256 of: the word hotline.body.v1, the word request
    or response, the trace id (16 bytes), the span id (8 bytes), then the
    body as it passed. The salt is public: it hides that two calls had the
    same body, not one short body from a guesser.

    Scenario: The call's body
      When the app sends POST /orders with "Idempotency-Key: k1" and the json body {"item":"A1","quantity":2}
      Then hotline.request.body.hash is the body hash of the body the vendor got, with the record's trace id and span id
      And the record holds no A1

    Scenario: The response's body
      Given the vendor answers 200 and the json body {"orders":[]}
      When the app sends GET /orders
      Then hotline.response.body.hash is the body hash of the body the app got, with the record's trace id and span id

    Scenario: The same body in two calls gives two different hashes
      Given the vendor answers 200 and the json body {"ok":true}
      When the app sends GET /orders twice
      Then the two records have different hotline.response.body.hash

    Scenario: A body larger than the copy kept for the checks is hashed whole
      When the app sends POST /orders with "Idempotency-Key: k1" and a json body of 3 MiB
      Then hotline.request.body.hash is the body hash of the body the vendor got, with the record's trace id and span id

    Scenario: An answer cut off half way is hashed over the bytes that passed
      Given the vendor closes the connection after 1000 of 5000 promised bytes
      When the app sends GET /orders
      Then hotline.response.body.hash is the body hash of those 1000 bytes

    Scenario: An empty body has a hash too
      Given the vendor answers 201 with no body
      When the app sends GET /orders
      Then hotline.request.body.hash and hotline.response.body.hash are both there
      And each is the body hash of zero bytes, with the record's trace id and span id

    Scenario: A minimal record has both body hashes
      When the app sends POST /orders with no integration ID and a json body
      Then the record is minimal
      And it has hotline.request.body.hash and hotline.response.body.hash

    Scenario: A tunnel relayed untouched is in the ledger, without body hashes
      Given an interception certificate authority named customer in certs, which the connect part picks
      And an app that trusts the interception certificate authority
      And the connect part lists *.example.com in passthrough
      And the app also trusts the vendors' own certificate authority
      When the app opens a tunnel to pinned.example.com:443
      And the app closes its connections
      Then the record has hotline.record.hash, hotline.batch.id and hotline.batch.index
      And the record has no hotline.request.body.hash or hotline.response.body.hash

    Scenario: A failed TLS handshake is in the ledger, without body hashes
      Given an interception certificate authority named customer in certs, which the connect part picks
      And an app that does not trust the interception certificate authority
      When the app opens a tunnel to api.talon.one:443 as integration talon-shop-a
      Then the record has hotline.record.hash, hotline.batch.id and hotline.batch.index
      And the record has no hotline.request.body.hash or hotline.response.body.hash

    Scenario: A connection a tcp listener relays is in the ledger, without body hashes
      Given a certificate authority named customer in certs
      And pinned.example.com on port 6379 answers "+PONG" to what it gets
      And the original destination of the connection is 192.0.2.250:6379
      And the listeners are:
        """
        apps:
          address: tcp://{apps}
        sidecar:
          address: tcp://{sidecar}
          protocol: tcp
          transparent: { integration: ci-lint }
        """
      When the app sends "PING" to the listener sidecar
      Then the record has hotline.record.hash, hotline.batch.id and hotline.batch.index
      And the record has no hotline.request.body.hash or hotline.response.body.hash

  Rule: The call's trace has a hash, and the record's hash covers it

    Scenario: A trace has a hash
      When the app sends GET /orders
      Then the record has hotline.trace.hash
      And the trace hash checks out when rebuilt from the spans alone

    Scenario: A change to the trace shows
      When the app sends GET /orders
      And a span's end is changed in the received trace
      Then the trace hash no longer checks out

  Rule: Records are grouped into signed batches

    The batch's tree is built as in Certificate Transparency (RFC 6962): a
    record's leaf is SHA-256 of 0x00 and its hash, an inner node is SHA-256
    of 0x01, the left and the right. The ledger signs each batch record
    once, and every exporter sends the same one (Peter, 2026-12-03). The
    signature covers the batch record as a record's
    hash covers a record, with the word hotline.batch.v1: every attribute but
    the signature, then its time, observed time, level, event name and
    resource.

    Scenario: Each record names its batch and its place in it
      When the app sends GET /orders 3 times
      Then the records have the same hotline.batch.id, a UUID version 7
      And their hotline.batch.index are 1, 2 and 3, in the order they were written, after the vendor's certificate record at 0

    Scenario: A batch record follows its records through the exporter
      The batch holds the 3 calls and the record of their vendor's
      certificate.
      When the app sends GET /orders 3 times
      And 10 seconds pass
      Then the exporter got a log record with event.name hotline.ledger.batch
      And it has hotline.batch.format hotline.batch.v1, hotline.batch.records 4 and hotline.batch.root
      And the root rebuilds from the 4 records' hashes
      And hotline.batch.signature checks out with the key of the batch certificate it points to

    Scenario: A batch closes early when it is full
      Given ledger batches hold at most 3 records
      When the app sends GET /orders 4 times
      Then the vendor's certificate record and the first 2 records are in one batch, and the 3rd and the 4th in the next

    Scenario: No calls in a batch window, no batch record
      When the app sends GET /orders
      And 30 seconds pass with no more calls
      Then the exporter got 1 batch record, with hotline.batch.records 2, the call's and its certificate's
      And no integration sent a batch record for the windows without calls

    Scenario: The sequence counts only the batches that were sent
      When the app sends GET /orders
      And 30 seconds pass with no calls
      And the app sends GET /orders
      And 10 seconds pass
      Then the two batch records have hotline.batch.sequence 0 and 1, and the second's previous is the root of the first

    Scenario: Batches form a chain
      When the app sends GET /orders in each of 3 batch windows
      Then the checkout batch records have hotline.batch.sequence 0, 1 and 2, with one hotline.batch.instance
      And batch 0 has no hotline.batch.previous
      And each later batch's hotline.batch.previous is the root of the batch before

    Scenario: Each integration has its own chain
      Given the integrations checkout and refunds
      When the app sends GET /orders as checkout and GET /refunds as refunds
      And 10 seconds pass
      Then there is one batch record with hotline.batch.integration checkout and one with refunds
      And each holds only its own integration's record and the record of its vendor's certificate
      And each chain starts at sequence 0

    Scenario: Calls with no known integration go in the not-passed chain
      When the app sends GET /orders with no integration ID
      And 10 seconds pass
      Then the minimal record is in a batch with hotline.batch.integration not-passed

    Scenario: An integration added by a reload starts its own chain
      Given the integration checkout
      When the app sends GET /orders as checkout
      And 10 seconds pass
      And refunds is added to the config and reloaded
      And the app sends GET /orders as checkout and GET /refunds as refunds
      And 10 seconds pass
      Then the refunds chain starts at sequence 0
      And the checkout chain goes on unbroken

    Scenario: An integration removed by a reload closes its chain
      Given the integrations checkout and refunds
      When the app sends GET /refunds as refunds
      And refunds is removed from the config and reloaded
      Then the refunds chain ends with a batch with hotline.batch.last true

    # When the chain's batch already closed, its last batch is sent empty.
    # It names the config of the chain's batches, not the new config, which
    # has no refunds (Peter, 2026-11-17, from the decomplect review).
    Scenario: An empty last batch names the config its chain had
      Given the integrations checkout and refunds
      When the app sends GET /refunds as refunds
      And 10 seconds pass
      And refunds is removed from the config and reloaded
      Then the refunds chain ends with an empty last batch of the config of the batch before it

    # A record is made after the response has gone back, so a reload can come
    # between a call's start and its record. The record goes in a batch of
    # the config the call started with (Peter, 2026-11-16).
    Scenario: A call in flight during a reload is batched with the config it started with
      Given the integration checkout
      And the vendor holds its answer to the next call
      When the app sends GET /orders as checkout, which waits for the vendor
      And the config is changed and reloaded
      And the vendor answers the call it held
      And the app sends GET /orders as checkout
      And 10 seconds pass
      Then the two records are in two batches of the checkout chain, one after the other, the first with the vendor's certificate record
      And each batch's hotline.batch.config is the config of the record in it

    Scenario: The first record after a reload starts a new batch, even within the window
      Given the integration checkout
      When the app sends GET /orders as checkout
      And the config is changed and reloaded
      And the app sends GET /orders as checkout
      And 10 seconds pass
      Then the two records are in two batches of the checkout chain, one after the other, the first with the vendor's certificate record
      And each batch's hotline.batch.config is the config of the record in it

    Scenario: A call in flight when its integration is removed stays in its integration's chain
      Given the integrations checkout and refunds
      When the app sends GET /refunds as refunds
      And the vendor holds its answer to the next call
      And the app sends GET /refunds as refunds, which waits for the vendor
      And refunds is removed from the config and reloaded
      And the vendor answers the call it held
      And 10 seconds pass
      Then the refunds chain goes on unbroken after its last batch
      And the held call's record is in the refunds chain, after the last batch

    Scenario: Batch ids sort by time
      When the app sends GET /orders in each of 3 batch windows
      Then the batch ids, sorted as text, are in sequence order

    Scenario: The defaults
      Given no ledger section in the config
      When hotline-proxy starts
      Then its batch settings are every 10 seconds and at most 65,536 records

    Scenario: A batch carries the version and the config hash
      When the app sends GET /orders
      And 10 seconds pass
      Then the batch record has hotline.batch.version, the proxy's version
      And hotline.batch.config is the SHA-256 of the config and its specs as loaded, which hotline.config.version is cut from

    Scenario: A secret read from a file does not change the config hash
      Given the OTLP exporter's Authorization header is read from a file
      When the app sends GET /orders
      And the file's token changes and the proxy restarts
      And the app sends GET /orders
      Then hotline.batch.config is the same as before

    Scenario: A config reload changes the config hash from the next batch on
      When the app sends GET /orders
      And 10 seconds pass
      And the config is changed and reloaded
      And the app sends GET /orders
      And 10 seconds pass
      Then the batch after the reload has a different hotline.batch.config
      And it still follows the chain of the batches before

    Scenario: The call and the response are not changed
      When the app sends GET /orders
      Then the vendor got no header it would not have got without the proxy
      And the app got no header it would not have got without the proxy

  Rule: The proxy makes its own key, in memory, every hour

    Scenario: The key is new on every start and never written to disk
      When the app sends GET /orders
      And hotline-proxy is stopped and started again
      And the app sends GET /orders
      And hotline-proxy is stopped
      Then the two runs sign with different batch certificates
      And no file the proxy wrote holds a private key

    Scenario: Each key comes with a certificate it signed itself, for its hour
      A self-signed certificate vouches for nothing outside the folder yet,
      but it gives the key a name and an hour, so a certificate from a
      trusted source can take its place later (Peter, 2026-11-26).
      When the app sends GET /orders
      And 10 seconds pass
      Then the batch certificate is for an ML-DSA-87 key, signed by that key
      And the batch record's certificate names the service hotline-proxy
      And it is valid from the proxy's start for one hour
      And the batch record's certificate is not a certificate authority
      And the batch certificate record's chain holds that certificate alone

    Scenario Outline: The config can choose another key type
      ML-DSA is a signature that stays safe against a future quantum
      computer. ML-DSA-87, its highest level, is the default since the NSA
      advisory of 2026-12-02 put 256-bit elliptic curves such as Ed25519 in
      doubt (Peter, 2026-12-04). Ed25519 and the lower ML-DSA levels stay
      a choice.
      Given the config sets ledger signing hourlyKeyType <type>
      When the app sends GET /orders
      And 10 seconds pass
      Then the batch certificate is for an <key> key, signed by that key
      And the batch record's hotline.batch.signature starts with <type>:
      And hotline.batch.signature checks out with the key of the batch certificate it points to

      Examples:
        | type      | key       |
        | ed25519   | Ed25519   |
        | ml-dsa-44 | ML-DSA-44 |
        | ml-dsa-65 | ML-DSA-65 |
        | ml-dsa-87 | ML-DSA-87 |

    Scenario: Choosing an Ed25519 key starts with a warning
      Ed25519 still signs, so a config that names it keeps working, but the
      warning says it may be forged later (Peter, 2026-12-04).
      Given the config sets ledger signing hourlyKeyType ed25519
      When the app sends GET /orders
      Then the proxy logged a warning with "hourlyKeyType ed25519" and "ml-dsa-87"

    Scenario: The certificate names the service the labels give
      Given the records transform labels service.name shop-proxy
      When the app sends GET /orders
      And 10 seconds pass
      Then the batch record's certificate names the service shop-proxy

    Scenario: The key changes every hour within a run
      When the app sends GET /orders
      And 10 seconds pass
      And an hour passes on the proxy's clock
      And the app sends GET /orders
      And 10 seconds pass
      Then the batches after it point to a new batch certificate
      And the chain goes on unbroken across the change

  Rule: Each record names the vendor's certificate, and points to a certificate record that keeps it

    Every record of a call over a secure connection carries
    tls.server.hash.sha256, the SHA-256 fingerprint of the certificate the
    vendor showed, in capitals, as OpenTelemetry names and writes it
    (Peter, 2026-12-02, Q13). The certificate itself is kept in a record
    of its own, a hotline.vendor_certificate record, with the ones above it
    as the vendor sent them. Each call record points to it by its
    hotline.record.hash, in hotline.vendor_certificate.record_hash, as call
    records point to probes, so a search finds exactly that record and no
    other run's (Peter, 2026-12-03, Q1). The certificate record is in the
    batch and the trace of the first call of the chain that showed the
    certificate, just before that call's record (Q2), and is written again
    for the first call after each new hourly key, so it is still found
    after older files are removed.

    Scenario: A record names the vendor's certificate by its fingerprint
      When the app sends GET /orders
      Then the record's tls.server.hash.sha256 is the fingerprint of the vendor's certificate

    Scenario: A minimal record names it too
      When the app sends POST /orders with no integration ID and a json body
      Then the record is minimal
      And the record's tls.server.hash.sha256 is the fingerprint of the vendor's certificate

    Scenario: A certificate record keeps the vendor's certificates, and the record points to it
      When the app sends GET /orders
      Then a certificate record keeps the vendor's certificates, with their fingerprint, subject, issuer and expiry
      And the record's hotline.vendor_certificate.record_hash is the certificate record's hotline.record.hash

    Scenario: The certificate record is in the batch and the trace of the first call that showed it
      When the app sends GET /orders
      And 10 seconds pass
      Then the certificate record is in the call's trace, in the call's batch, just before the call's record
      And the batch record keeps no vendor certificate

    Scenario: A certificate record is written once for each hourly key
      When the app sends GET /orders
      And 10 seconds pass
      And the app sends GET /orders
      And 10 seconds pass
      And an hour passes on the proxy's clock
      And the app sends GET /orders
      And 10 seconds pass
      Then there are 2 certificate records, in the first and the third batch
      And the first 2 records point to the first certificate record, and the third to the second

    Scenario: A batch with room for only one more record closes before a new certificate
      A call and the record of its certificate stay in one batch.
      Given ledger batches hold at most 3 records
      When the app sends GET /orders
      And the vendor shows another certificate from now on
      And the app sends GET /orders
      Then the second call and the record of the vendor's new certificate are together at the start of the next batch

    Scenario: A queue full of calls still takes the certificate record
      The calls after it point to it, so it takes the places a queue keeps
      for batch records (from the code review, 2026-12-03).
      Given an OTLP exporter and a file exporter
      And the file exporter's queue is full
      When the app sends GET /orders 2 times
      Then the file holds the certificate record that both calls point to

  Rule: The batch certificate is a record of its own, sent once for each hourly key

    The hourly key's certificate, with the authorities above it, is kept
    in a hotline.batch_certificate record, named as a vendor certificate
    record is: tls.server.hash.sha256, subject, issuer, not_after and
    certificate_chain, the batch certificate first. It is outside every
    batch: no trace, no place in a batch. Each batch record points to it
    by its fingerprint, in tls.server.hash.sha256 (Peter, 2026-12-04, Q1).
    The proxy has one hourly key for all its chains, so it sends one
    certificate record for all of them (Q2), just before the first batch
    record signed with that key. The file exporter writes the latest one
    again at the start of each new file, so every file holds the
    certificate of every batch in it (Q3).

    Scenario: One certificate record for every chain
      Given the integrations checkout and refunds
      When the app sends GET /orders as checkout and GET /refunds as refunds
      And 10 seconds pass
      Then the exporter got 1 batch certificate record and 2 batch records
      And both batch records point to the batch certificate record by its tls.server.hash.sha256
      And the batch certificate record has no trace and no place in a batch
      And the batch certificate record names the certificate's subject, issuer and expiry
      And no batch record holds hotline.batch.certificate or hotline.batch.authorities

    Scenario: The certificate record comes before the first batch record it signs
      Given an OTLP exporter and a file exporter
      When the app sends GET /orders
      And 10 seconds pass
      Then the file holds the batch certificate record before the first batch record

    Scenario: A new hourly key sends a new certificate record
      When the app sends GET /orders
      And 10 seconds pass
      And an hour passes on the proxy's clock
      And the app sends GET /orders
      And 10 seconds pass
      Then the exporter got 2 batch certificate records, and each batch record points to the one of its hour

    Scenario: A file exporter added on a reload gets the certificate record before its first batch record
      When the app sends GET /orders
      And 10 seconds pass
      And the config file changes so that a file exporter is added
      And the proxy checks its files
      And the app sends GET /orders
      And 10 seconds pass
      Then the file holds the batch certificate record before the first batch record

    Scenario: Each new file starts with the certificate record
      Given an OTLP exporter and a file exporter
      And the file exporter has maxFileSize 1KiB and maxFiles 50
      When the app sends GET /orders in each of 3 batch windows
      Then every file of the folder holds the batch certificate record that each of its batch records points to, before them
      And every copy of the batch certificate record has the log.record.uid the OTLP exporter got

  Rule: A certificate authority from certs can vouch for the hourly keys

    A certificate authority is a key whose job is to vouch for other keys
    by signing their certificates. With ledger.signing.cert, the authority
    the config names in certs signs each hourly key's certificate. The
    proxy still makes the keys itself, in memory (Peter, 2026-11-26).

    Scenario Outline: The authority signs the hourly key's certificate
      Given <authority>
      And the config signs the hourly keys with the cert batches
      When the app sends GET /orders
      And 10 seconds pass
      Then the batch record's certificate is signed by the batches authority
      And the batch record's certificate names the service hotline-proxy
      And it is valid from the proxy's start for one hour
      And the batch record's certificate is not a certificate authority
      And the batch certificate record's chain holds, after it, the batches authority's certificate<more>
      And hotline.batch.signature checks out with the key of the batch certificate it points to

      Examples:
        | authority                                                                | more             |
        | an Ed25519 certificate authority named batches in certs                  |                  |
        | an Ed25519 certificate authority named batches in certs, below a root authority | , then the root's |

    Scenario Outline: A cert that cannot vouch for the keys stops the proxy
      Given <cert>
      And the config signs the hourly keys with the cert <name>
      When the proxy loads the config
      Then the config is refused with a message naming "ledger.signing" and "<message>"

      Examples:
        | cert                                                                                | name    | message                          |
        | a certificate named batches in certs that is not a certificate authority            | batches | is not a certificate authority   |
        | a certificate authority named batches in certs, followed by a root that did not sign it | batches | the authorities do not link up   |
        | an Ed25519 certificate authority named batches in certs                             | nowhere | which is not in certs            |

    Scenario: A signing cert whose files cannot be read stops the proxy
      Given a cert named batches in certs whose files do not exist
      And the config signs the hourly keys with the cert batches
      When the proxy loads the config
      Then the config is refused with a message naming "certs.batches.cert"

    Scenario: A key type the proxy does not make stops the proxy
      Given the config sets ledger signing hourlyKeyType rsa
      When the proxy loads the config
      Then the config is refused with a message naming "hourlyKeyType rsa" and "ml-dsa-87, ml-dsa-65, ml-dsa-44, ed25519"

    Scenario: A new authority at a reload vouches for a new key at once
      So no batch is signed under an authority after it was replaced.
      Given an Ed25519 certificate authority named batches in certs
      And the config signs the hourly keys with the cert batches
      When the app sends GET /orders
      And 10 seconds pass
      And the batches cert is replaced with another certificate authority and the config reloaded
      And the app sends GET /orders
      And 10 seconds pass
      Then the next batch's certificate is new and signed by the new authority

    Scenario: A proxy that goes idle still signs its batches under the authority
      The idle config has no ledger section, but the batch holds calls made
      before it (Peter, 2026-12-22).
      Given an Ed25519 certificate authority named batches in certs
      And the config signs the hourly keys with the cert batches
      When the app sends GET /orders
      And the proxy goes idle
      And 10 seconds pass
      Then the batch record's certificate is signed by the batches authority

    Scenario: A reload with a cert that is not an authority keeps the old one
      Given an Ed25519 certificate authority named batches in certs
      And the config signs the hourly keys with the cert batches
      When the app sends GET /orders
      And 10 seconds pass
      And the batches cert is replaced with a certificate that is not a certificate authority and the config reloaded
      And the app sends GET /orders
      And 10 seconds pass
      Then the next batch's certificate is the same, signed by the first authority
      And the proxy logs a warning that the reload failed, naming ledger.signing

    Scenario Outline: An authority with a weak key signs, with a warning
      A forged authority could vouch for a forged hourly key. Every
      certificate in the authority's file counts (Peter, 2026-12-04).
      Given <authority>
      And the config signs the hourly keys with the cert batches
      When the app sends GET /orders
      Then the proxy logged a warning <with> "ledger.signing", "<key>" and "could be forged"

      Examples:
        | authority                                                                           | with    | key         |
        | an Ed25519 certificate authority named batches in certs                             | with    | Ed25519     |
        | an ECDSA P-256 certificate authority named batches in certs                         | with    | ECDSA P-256 |
        | an RSA 2048 certificate authority named batches in certs                            | with    | RSA 2048    |
        | an ML-DSA-65 certificate authority named batches in certs, below a root authority   | with    | Ed25519     |
        | an ML-DSA-65 certificate authority named batches in certs                           | with no | ML-DSA-65   |
        | an ECDSA P-384 certificate authority named batches in certs                         | with no | ECDSA P-384 |

    Scenario: An authority that expires keeps signing, with a warning
      As Envoy and HAProxy keep an expired certificate, the proxy keeps
      signing, so no call goes unrecorded; verify refuses those batches
      (Peter, 2026-11-26).
      Given a fake OTLP receiver for the proxy's own telemetry
      And a certificate authority named batches in certs that expires in half an hour
      And the config signs the hourly keys with the cert batches
      When the app sends GET /orders
      And 10 seconds pass
      And an hour passes on the proxy's clock
      And the app sends GET /orders
      And 10 seconds pass
      Then the proxy logged a warning with "the ledger's signing authority has expired" and "cert=batches"
      And hotline.certificate.not_after is the batches authority's expiry for hotline.certificate.use ledger.signing

  Rule: A run has a name, and a clean stop is marked

    The instance is the run's service.instance.id: the label the records
    section gives it, or a random id per run. Every batch also says when
    its run started, so two runs of the same instance are told apart
    (Peter, 2026-11-27).

    Scenario: The instance is random per run
      Given no service.instance.id label in the config
      When the app sends GET /orders
      And hotline-proxy is stopped and started again
      And the app sends GET /orders
      And hotline-proxy is stopped
      Then the two runs' hotline.batch.instance are different
      And each is that run's service.instance.id
      And each batch's hotline.batch.run_started is when its run started

    Scenario: The instance is the service.instance.id label, and the start time tells its runs apart
      Given the records transform labels service.instance.id { env: POD_NAME } and POD_NAME is invoices-proxy-0
      When the app sends GET /orders
      And hotline-proxy is stopped and started again
      And the app sends GET /orders
      And hotline-proxy is stopped
      Then both runs' batches have hotline.batch.instance invoices-proxy-0
      And each is that run's service.instance.id
      And their hotline.batch.run_started are different
      And each run's sequence starts at 0

    Scenario: A clean stop closes one last batch
      When the app sends GET /orders
      And hotline-proxy is stopped
      Then the last batch record has hotline.batch.last true and covers that call
      And no other batch has hotline.batch.last

    Scenario: The last batch is sent on a clean stop even with no calls in it
      When the app sends GET /orders
      And 10 seconds pass
      And hotline-proxy is stopped
      Then the last batch record has hotline.batch.records 0 and hotline.batch.last true

    Scenario: A crash leaves no last batch
      When the app sends GET /orders
      And 10 seconds pass
      And hotline-proxy is killed
      Then no batch record has hotline.batch.last

  Rule: The ledger signs each batch record once, the same for every exporter

    The ledger signs each batch record once, apart from the calls, and
    hands the same signed record to every exporter; exporters add nothing
    to it. A record an exporter dropped is not listed anywhere: it is
    missing from that exporter's copy, so its batch cannot be proven from
    that copy (Peter, 2026-12-03). The batch record does not name its
    exporter (Peter, 2026-11-29).

    Scenario: Every exporter gets the same signed batch record
      Given an OTLP exporter and a file exporter
      When the app sends GET /orders 3 times
      And 10 seconds pass
      Then each exporter got one batch record, at level INFO, with no hotline.exporter
      And both batch records are the same in every attribute
      And no batch record has hotline.batch.dropped_records or hotline.batch.dropped_count
      And each batch record's hotline.batch.signature checks out with the key of the batch certificate it points to

    Scenario: A record dropped by one exporter is missing from that exporter's copy only
      Given an OTLP exporter and a file exporter
      And the file exporter's queue is full for one record
      When the app sends GET /orders 3 times
      And 10 seconds pass
      Then the file got 2 call records and the OTLP exporter 3
      And both batch records are the same in every attribute
      And that batch cannot be proven from the file's copy

    Scenario: A batch record waits for room and is not dropped
      Given the file exporter's queue is full
      When the app sends GET /orders
      And 10 seconds pass
      And the queue has room again
      Then the file got the batch record

    Scenario: Batch records wait in the queue while the collector is busy
      A batch record waits in its exporter's queue, behind the records it
      covers, in places kept for batch records, and is tried again like
      any record until the collector takes it (Peter, 2026-11-27).
      Given the OTLP exporter's collector is busy
      When the app sends GET /orders in each of 3 batch windows
      And the collector is no longer busy
      Then the collector got all 3 batch records, in order
      And none of them has hotline.batch.lost_batches
