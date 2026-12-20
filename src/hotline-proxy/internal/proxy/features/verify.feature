# Agreed with Peter, 2026-11-16. Detail: docs/proxy-ledger.md.
# Proxy part only: no minute entry, no time stamp, no witness (those come with the control plane).
Feature: Checking records with hotline-proxy verify
  hotline-proxy verify reads records as the file exporter writes them, one
  JSON line per call, with the batch records among them. It needs no config,
  no key and no network: everything it checks is in the lines. It checks
  that each record's hash rebuilds from the record, that each batch's root
  rebuilds from its records and is signed by the key the batch names, and
  that each run's batches form an unbroken chain. The file exporter keeps a
  call's spans inside its line, so verify also rebuilds each call's
  hotline.trace.hash from its spans.

  The record of a vendor's certificate is a record like a call's, so it is
  counted: 5 calls to one vendor make 6 records, and the certificate's
  record is at index 0, before the first call (Peter, 2026-12-03).

  It prints one line per run and per problem, in plain words. With
  --format json, which every command takes, it prints one JSON object on
  standard output instead, for scripts and other tools. It exits with 0 when
  everything checks out, 1 when it found a problem, and 2 when it could not
  read its input, in both formats.

  Background:
    Given the proxy's clock is a test clock, so a wait of minutes passes at once
    And a file exporter writing to the folder calls

  Rule: Good records check out

    Scenario: A decimal body field keeps its point in the file
      A whole number and a decimal hash differently, so the file writes a
      decimal such as 2.0 with its point, and verify reads it back as one.
      Given the overlay weight.overlay.yaml:
        """
        overlay: 1.1.0
        info: { title: Weight, version: "1" }
        actions:
          - target: $.components.schemas.Order.properties
            update:
              weight: { type: [number, "null"], x-hotline-record: shop.order.weight }
        """
      And the checkout integration's shop spec has the overlay weight.overlay.yaml
      And the vendor answers 201
      When the app sends POST /orders with "Idempotency-Key: k1" and the json body {"item":"A1","quantity":2,"weight":2.0}
      And the app sends POST /orders with "Idempotency-Key: k2" and the json body {"item":"A1","quantity":2,"weight":1.5}
      And I run hotline-proxy verify calls
      Then it exits with 0
      And the file writes hotline.recorded.shop.order.weight as 2.0 and as 1.5

    Scenario: A whole folder checks out
      When the app sends GET /orders 5 times
      And 30 seconds pass
      And hotline-proxy is stopped
      And I run hotline-proxy verify calls
      Then it exits with 0
      And it prints that checkout's 6 records and their traces in 2 batches check out, and the run ended with a clean stop

    Scenario: Rotated and compressed files are read too
      Given the file exporter starts a new file past 1 KiB and compresses the old ones
      When the app sends GET /orders 50 times
      And hotline-proxy is stopped
      And I run hotline-proxy verify calls
      Then it exits with 0
      And it read every file in the folder, in order

    Scenario: Verify needs no config, no key and no network
      Given the folder calls from a stopped proxy
      When I run hotline-proxy verify calls with no config and no network
      Then it exits with 0

    Scenario: Several runs in one folder are checked one by one
      When the app sends GET /orders
      And hotline-proxy is stopped and started again
      And the app sends GET /orders
      And hotline-proxy is stopped
      And I run hotline-proxy verify calls
      Then it exits with 0
      And it prints 2 runs, each with its own instance, from sequence 0, ending with a clean stop

    Scenario: One integration is checked on its own
      Given the integrations checkout and refunds
      When the app sends GET /orders as checkout 3 times and GET /refunds as refunds 2 times
      And hotline-proxy is stopped
      And only the checkout records, its batch records and the proxy's batch certificate records are kept in the folder
      And I run hotline-proxy verify calls --integration checkout
      Then it exits with 0
      And it prints that checkout's 4 records check out, and mentions no other integration

    Scenario: A run with a named instance shows when it started
      Given the records transform labels service.instance.id { env: POD_NAME } and POD_NAME is checkout-0
      And the folder calls from a stopped proxy, with 1 calls
      When I run hotline-proxy verify calls
      Then it exits with 0
      And it prints the instance checkout-0 with the time its run started

    Scenario: Each integration's chain is reported on its own
      Given the integrations checkout and refunds
      When the app sends GET /orders as checkout and GET /refunds as refunds
      And hotline-proxy is stopped
      And I run hotline-proxy verify calls
      Then it prints one line for checkout and one for refunds, each with its own batches

  Rule: A change shows, and verify says where

    Scenario: A changed record
      Given the folder calls from a stopped proxy, with 3 calls
      When http.response.status_code is changed in the second record
      And I run hotline-proxy verify calls
      Then it exits with 1
      And it prints that the record with that span id does not match its hotline.record.hash

    Scenario: A changed record with its hash recomputed
      Given the folder calls from a stopped proxy, with 3 calls
      When http.response.status_code is changed and hotline.record.hash recomputed in the second record
      And I run hotline-proxy verify calls
      Then it exits with 1
      And it prints that batch 0 of that run does not rebuild its root from its records

    Scenario: A changed record id
      Given the folder calls from a stopped proxy, with 3 calls
      When log.record.uid is changed in the second record
      And I run hotline-proxy verify calls
      Then it exits with 1
      And it prints that the record with that span id does not match its hotline.record.hash

    Scenario: A record deleted from a batch
      Given the folder calls from a stopped proxy, with 3 calls
      When the second record is deleted
      And I run hotline-proxy verify calls
      Then it exits with 1
      And it prints that batch 0 has 3 of 4 records and index 2 is missing

    Scenario: A record added to a batch
      Given the folder calls from a stopped proxy, with 3 calls
      When a copy of the second record with a new span id and recomputed hash is added
      And I run hotline-proxy verify calls
      Then it exits with 1
      And it prints that batch 0 holds a record it does not count

    Scenario: A changed span in a call's trace
      Given the folder calls from a stopped proxy, with 3 calls
      When the end of a span is changed in the second line's spans
      And I run hotline-proxy verify calls
      Then it exits with 1
      And it prints that the trace of the record with that span id does not match its hotline.trace.hash

    Scenario Outline: A span id written another way than the proxy writes it
      Given the folder calls from a stopped proxy, with 3 calls
      When the <field> of the last span in the second line's spans is changed to <id>
      And I run hotline-proxy verify calls
      Then it exits with 1
      And it prints that the trace of the record with that span id does not match its hotline.trace.hash

      Examples:
        | field          | id                             |
        | span_id        | the same id in capital letters |
        | parent_span_id | zeros, which stand for no span |

    Scenario: A span removed from a call's trace
      Given the folder calls from a stopped proxy, with 3 calls
      When one span is removed from the second line's spans
      And I run hotline-proxy verify calls
      Then it exits with 1
      And it prints that the trace of that record does not match its hotline.trace.hash

    Scenario: A changed batch record
      Given the folder calls from a stopped proxy
      When hotline.batch.records is changed in the first batch record
      And I run hotline-proxy verify calls
      Then it exits with 1
      And it prints that the signature of batch 0 does not check out with its key

    Scenario: A changed batch record id
      Given the folder calls from a stopped proxy
      When log.record.uid is changed in the first batch record
      And I run hotline-proxy verify calls
      Then it exits with 1
      And it prints that the signature of batch 0 does not check out with its key

    Scenario: A deleted batch record
      Given the folder calls from a stopped proxy, with calls in 3 batch windows
      When the batch record with sequence 1 is deleted
      And I run hotline-proxy verify calls
      Then it exits with 1
      And it prints that the run's chain is broken: batch 1 is missing
      And it prints that the records naming batch 1 have no batch record

    Scenario: A batch put back in the wrong place
      Given the folder calls from a stopped proxy, with calls in 3 batch windows
      When batch 2's hotline.batch.previous is changed to the root of batch 0
      And I run hotline-proxy verify calls
      Then it exits with 1
      And it prints that the chain is broken between batch 1 and batch 2

    Scenario: A run cut short
      Given the folder calls from a proxy that was killed
      When I run hotline-proxy verify calls
      Then it exits with 0
      And it prints that the run has no last batch: it crashed, or its end is missing

  Rule: Every field the proxy writes is covered

    A record's hash covers every field of its line, not only its
    attributes: its time and observed time, its level, its event, its body
    and its resource (Peter, 2026-11-25). A batch record's
    signature covers the same fields of its own line.

    Scenario Outline: A change to any field of a record shows
      Given the folder calls from a stopped proxy, with 3 calls
      When the <field> of the second record's line is changed
      And I run hotline-proxy verify calls
      Then it exits with 1
      And it prints that the record with that span id does not match its hotline.record.hash

      Examples:
        | field                |
        | time                 |
        | observed_time        |
        | severity             |
        | event                |
        | trace_id             |
        | span_id              |
        | body                 |
        | resource's service.name |

    Scenario: A change to a span's flags shows
      Given the folder calls from a stopped proxy, with 3 calls
      When the flags of the first span in the second line's spans are changed
      And I run hotline-proxy verify calls
      Then it exits with 1
      And it prints that the trace of the record with that span id does not match its hotline.trace.hash

    Scenario Outline: A change to any field of a batch record shows
      Given the folder calls from a stopped proxy
      When the <field> of the first batch record's line is changed
      And I run hotline-proxy verify calls
      Then it exits with 1
      And it prints that the signature of batch 0 does not check out with its key

      Examples:
        | field                |
        | time                 |
        | observed_time        |
        | severity             |
        | resource's service.name |

  Rule: A dropped record is a missing record

    Exporters list no records they dropped, and every exporter sends the
    same signed batch record. A record an exporter dropped is missing from
    its copy, which then cannot prove that batch (Peter, 2026-12-03).

    Scenario: A record the exporter dropped is missing
      Given the file exporter's queue was full for one record of batch 0
      When I run hotline-proxy verify calls
      Then it exits with 1
      And it prints that batch 0 has 3 of 4 records and index 3 is missing

    Scenario: A list of dropped records added to a batch record breaks its signature
      Given the folder calls from a stopped proxy, with 3 calls
      When the second record is deleted and listed in the batch record's hotline.batch.dropped_records, with the signature left as it was
      And I run hotline-proxy verify calls
      Then it exits with 1
      And it prints that the signature of batch 0 does not check out with its key

    Scenario Outline: Another exporter's batch record added to a copy is a repeat
      Every exporter sends the same signed batch record, so a copy holding
      another exporter's holds one batch record twice.
      Given the config sets ledger signing hourlyKeyType <type>
      And two file exporters, neither of them dropped a record of batch 0
      When the second folder's batch record is added to the first folder
      And I run hotline-proxy verify calls
      Then it exits with 0
      And it prints that batch 0 has its batch record sent twice

      Examples:
        | type      |
        | ed25519   |
        | ml-dsa-44 |

  Rule: Each batch's certificate is checked, and said to be the proxy's own

    A batch record points, by its tls.server.hash.sha256, to the batch
    certificate record that keeps the certificate of the key that signed
    it (Peter, 2026-12-04, Q1). The vault makes that certificate, signed by
    the key itself or by an authority (Peter, 2026-11-26). It names the
    service and the key's hour.

    Scenario Outline: A batch certificate that does not check out
      Given the folder calls from a stopped proxy
      When the first batch record's <change>
      And I run hotline-proxy verify calls
      Then it exits with 1
      And it prints that <message>

      Examples:
        | change                                                                    | message                                                                                   |
        | certificate is cut short                                                  | the certificate of batch 0 cannot be read                                                 |
        | certificate is signed by another key                                      | the certificate of batch 0 is not signed by its own key                                   |
        | certificate is swapped for one of another key                             | the signature of batch 0 does not check out with its key                                  |
        | record is signed again with a certificate naming the service another-proxy | the certificate of batch 0 names the service another-proxy, and the batch record hotline-proxy |
        | record is signed again with a certificate whose hour ended before it      | batch 0 was closed outside its certificate's hour                                         |

  Rule: A batch signed under an authority must lead to a root authority you trust

    A root authority is the top authority, which the person checking
    chooses to trust. verify trusts the computer's public root authorities
    and the ones given with --root-authority (Peter, 2026-11-26). It reports
    no levels: a batch is self-signed, or leads to a root you trust. A team
    that runs its own authority checks that the batches are theirs by giving
    their root.

    Scenario: Batches from the proxy's own keys are self-signed
      Given the folder calls from a stopped proxy
      When I run hotline-proxy verify calls --format json
      Then it exits with 0
      And the run's and the summary's batch_signing is self_signed
      And the run or batch has the note key_self_certified

    Scenario Outline: Batches under an authority lead to the root given
      Given <authority>
      And the config signs the hourly keys with the cert batches
      And the folder calls from a stopped proxy
      When I run hotline-proxy verify calls --root-authority root.pem --format json
      Then it exits with 0
      And the run's and the summary's batch_signing is root_authority and root_authorities names "<root>"
      And the report has no note key_self_certified

      Examples:
        | authority                                                                       | root                         |
        | an Ed25519 certificate authority named batches in certs                         | hotline test batch authority |
        | an ECDSA P-256 certificate authority named batches in certs                     | hotline test batch authority |
        | an RSA 2048 certificate authority named batches in certs                        | hotline test batch authority |
        | an ML-DSA-65 certificate authority named batches in certs                       | hotline test batch authority |
        | an Ed25519 certificate authority named batches in certs, below a root authority | hotline test root authority  |

    Scenario: The text output names the root a run's batches lead to
      Given an Ed25519 certificate authority named batches in certs
      And the config signs the hourly keys with the cert batches
      And the folder calls from a stopped proxy
      When I run hotline-proxy verify calls --root-authority root.pem
      Then it exits with 0
      And it prints that checkout's batches lead to the root authority hotline test batch authority

    Scenario: Without its root, an authority is not trusted
      Given an Ed25519 certificate authority named batches in certs
      And the config signs the hourly keys with the cert batches
      And the folder calls from a stopped proxy
      When I run hotline-proxy verify calls --format json
      Then it exits with 1
      And the problems hold one with code batch_authority_untrusted naming "give its root with --root-authority"

    Scenario: A root authority file that cannot be read stops verify
      Given the folder calls from a stopped proxy
      When I run hotline-proxy verify calls --root-authority missing.pem
      Then it exits with 2

    Scenario: A batch closed after its authority expired is refused
      Given a certificate authority named batches in certs that expires in half an hour
      And the config signs the hourly keys with the cert batches
      And the app sends GET /orders
      And 10 seconds pass
      And an hour passes on the proxy's clock
      And the folder calls from a stopped proxy
      When I run hotline-proxy verify calls --root-authority root.pem --format json
      Then it exits with 1
      And the problems hold one with code batch_outside_authority naming "outside the time its authority hotline test batch authority is valid"

    Scenario: A run that gets an authority at a reload is both
      Given the app sends GET /orders
      And 10 seconds pass
      And an Ed25519 certificate authority named batches in certs
      And the signing config is set to the cert batches and reloaded
      And the folder calls from a stopped proxy
      When I run hotline-proxy verify calls --root-authority root.pem --format json
      Then it exits with 0
      And the run's and the summary's batch_signing is both and root_authorities names "hotline test batch authority"

    Scenario Outline: A batch certificate made by hand that does not check out
      Given the folder calls from a stopped proxy
      When the first batch record is signed again by a key whose certificate <made>
      And I run hotline-proxy verify calls --format json
      Then it exits with 1
      And the problems hold one with code <code> naming "<message>"

      Examples:
        | made                                                                          | code                     | message                           |
        | claims to be a certificate authority                                          | batch_certificate_invalid | is a certificate authority       |
        | an authority signed, with the authorities swapped for another authority's      | batch_authority_unlinked | do not link up                    |
        | a certificate that is not an authority signed, named as its authority          | batch_authority_unlinked | do not link up                    |

  Rule: verify checks every signature algorithm a batch record names

    The proxy's own keys are Ed25519 or ML-DSA; another signer may use ECDSA
    or RSA. These records are made by hand, as such a signer would write
    them (Peter, 2026-11-26).

    Scenario Outline: A signature of each algorithm checks out, and a changed one does not
      Given the folder calls from a stopped proxy
      When the first batch record is signed again by a <algorithm> key, its certificate signed by itself
      And I run hotline-proxy verify calls --format json
      Then it exits with 0
      When one byte of the first batch record's signature is changed
      And I run hotline-proxy verify calls --format json
      Then it exits with 1
      And ok is false and the problems hold one with code batch_signature_invalid, the batch, and the file and line where it was found

      Examples:
        | algorithm        |
        | ed25519          |
        | ecdsa-sha256     |
        | rsa-pss-sha256   |
        | rsa-pkcs1-sha256 |
        | ml-dsa-44        |
        | ml-dsa-65        |
        | ml-dsa-87        |

  Rule: Bodies are checked against a record

    Scenario: A body the customer kept matches its record
      Given the vendor answered GET /orders with the json body {"orders":[]}
      And the body was saved as response.json
      When I run hotline-proxy verify calls --body response.json --span 00f067aa0ba902b7 --side response
      Then it exits with 0
      And it prints that the response body matches the record's hotline.response.body.hash

    Scenario: A different body does not match
      Given the vendor answered GET /orders with the json body {"orders":[]}
      When I run hotline-proxy verify calls --body other.json --span 00f067aa0ba902b7 --side response
      Then it exits with 1
      And it prints that the response body does not match

    Scenario Outline: A body check that cannot be made
      Given the vendor answered GET /orders with the json body {"orders":[]}
      When I run hotline-proxy verify calls --body <body> --span <span> --side response
      Then it exits with 1
      And it prints <message>

      Examples:
        | body          | span             | message                         |
        | calls         | 00f067aa0ba902b7 | that the body cannot be read    |
        | response.json | 0000000000000000 | that no record has that span id |

    Scenario: A body kept whole in a full record is checked by itself
      Given the integration has content full and maxBodySize 1MiB
      When the app sends POST /orders with "Idempotency-Key: k1" and the json body {"item":"A1","quantity":2}
      And hotline-proxy is stopped
      And I run hotline-proxy verify calls
      Then it prints that 1 kept body matches its hash

    Scenario: A body cut short by maxBodySize is not checked
      Given the integration has content full and maxBodySize 1KiB
      When the app sends POST /orders with a json body of 3 KiB
      And hotline-proxy is stopped
      And I run hotline-proxy verify calls
      Then it exits with 0
      And it prints that 1 kept body was cut short and could not be checked

    Scenario: A full record with its login hidden checks out
      The content hash covers the content as written, with REDACTED in it
      (Peter, 2026-11-18).
      Given the integration has content full and maxBodySize 1MiB
      When the app sends GET /orders
      And hotline-proxy is stopped
      And I run hotline-proxy verify calls
      Then it exits with 0
      And the line has hotline.content.request.header.authorization REDACTED

  Rule: With --format json, the result is one JSON object

    The object holds a summary, one entry per run, and one entry per
    problem. Each problem has a fixed code for scripts and a message in
    plain words. Values taken from the input are escaped inside the JSON
    strings, as in the console exporter.

      {
        "format": "hotline.verify.v1",
        "ok": false,
        "summary": { "records": 5, "batches": 2, "runs": 1, "problems": 1 },
        "runs": [
          { "integration": "checkout", "instance": "5f0c2e1a-…", "run_started": "2026-11-13T17:41:50.123456Z", "first_sequence": 0, "last_sequence": 1,
            "records": 5, "clean_stop": true, "stopped_at": "2026-11-13T17:42:10Z" }
        ],
        "problems": [
          { "code": "record_hash_mismatch", "integration": "checkout", "instance": "5f0c2e1a-…", "batch": 0, "index": 1,
            "span_id": "00f067aa0ba902b7", "file": "calls/calls.jsonl", "line": 2,
            "message": "the record does not match its hotline.record.hash" }
        ]
      }

    Scenario: Good records give ok true and no problems
      Given the folder calls from a stopped proxy, with 5 calls
      When I run hotline-proxy verify calls --format json
      Then it exits with 0
      And standard output is one JSON object with format hotline.verify.v1 and ok true
      And its summary counts 6 records, 1 run and 0 problems
      And its summary names no exporter

    Scenario Outline: Each problem has its own code
      Given the folder calls from a stopped proxy, with calls in 3 batch windows
      When <change>
      And I run hotline-proxy verify calls --format json
      Then it exits with 1
      And ok is false and the problems hold one with code <code>, the batch, and the file and line where it was found

      Examples:
        | change                                             | code                    |
        | http.response.status_code is changed in a record   | record_hash_mismatch    |
        | a span's end is changed in a record's trace        | trace_hash_mismatch     |
        | a record is changed and its hash recomputed        | batch_root_mismatch     |
        | a record is deleted                                | record_missing          |
        | hotline.batch.records is changed in a batch record | batch_signature_invalid |
        | the batch record with sequence 1 is deleted        | batch_missing           |
        | batch 2's hotline.batch.previous is changed        | chain_broken            |
        | a record's hotline.batch.index is changed to 99    | record_extra            |
        | a changed batch 0 is in the file twice            | chain_broken            |
        | batch 0 is in the file twice, the copy with a changed signature | batch_signature_invalid |
        | a changed record is in the file twice             | record_extra            |
        | batch 0 names a batch before it                    | chain_broken            |

    Scenario Outline: A changed full record has its own code
      Given the integration has content full and maxBodySize 1MiB
      When the app sends POST /orders with "Idempotency-Key: k1" and the json body {"item":"A1","quantity":2}
      And hotline-proxy is stopped
      And <change>
      And I run hotline-proxy verify calls --format json
      Then it exits with 1
      And ok is false and the problems hold one with code <code>, the batch, and the file and line where it was found

      Examples:
        | change                                     | code                  |
        | the kept url.full is changed in the record | content_hash_mismatch |
        | the kept request body is changed           | body_hash_mismatch    |

    Scenario: A batch record without a sequence is named by its id
      Given the folder calls from a stopped proxy
      When the first batch record loses its hotline.batch.sequence
      And I run hotline-proxy verify calls
      Then it exits with 1
      And it prints that the signature of that batch, named by its id, does not check out

    Scenario Outline: Things that are not changes are notes, not problems
      Given <situation>
      When I run hotline-proxy verify calls --format json
      Then the run or batch has the note <note>

      Examples:
        | situation                                       | note             |
        | the folder calls from a proxy that was killed   | no_last_batch    |
        | the folder calls from a stopped proxy           | key_self_certified |
        | a kept body was cut short by maxBodySize        | body_not_checked |
        | the folder calls holds a record twice           | records_repeated      |
        | the folder calls holds batch 0 twice            | batch_record_repeated |

    Scenario Outline: A record or batch sent twice, as a send tried again leaves it, is not a problem
      Given the folder calls holds <what> twice
      When I run hotline-proxy verify calls --format json
      Then it exits with 0
      And its summary counts 4 records, 1 run and 0 problems

      Examples:
        | what     |
        | a record |
        | batch 0  |

    Scenario: A problem that comes from the input cannot break the JSON
      Given a record whose url.full holds a quote, a newline and the character U+009B
      And that record was changed
      When I run hotline-proxy verify calls --format json
      Then standard output is still one valid JSON object, with those characters escaped

    Scenario: A body check in JSON
      Given the vendor answered GET /orders with the json body {"orders":[]}
      And the body was saved as response.json
      When I run hotline-proxy verify calls --body response.json --span 00f067aa0ba902b7 --side response --format json
      Then the JSON has a body entry with span_id 00f067aa0ba902b7, side response and matches true

    Scenario: Input that cannot be read is still JSON
      When I run hotline-proxy verify a folder that does not exist --format json
      Then it exits with 2
      And standard output is one JSON object with ok false and a problem with code folder_unreadable

  Rule: Bad input is refused, not guessed at

    Scenario Outline: Input verify cannot open has its own code
      When I run hotline-proxy verify <input> --format json
      Then it exits with 2
      And it prints <message>
      And the problems hold one with code <code>

      Examples:
        | input                              | message                                     | code                 |
        | a folder that does not exist       | that the folder does not exist              | folder_unreadable    |
        | a batch record of format v9        | that hotline.batch.v9 is not a known format | batch_format_unknown |
        | a compressed file that is not gzip | that the compressed file is not gzip        | file_damaged         |
        | a cut-off compressed file          | that the compressed file ends too soon      | file_damaged         |
        | a rotated file that is a folder    | that the rotated file cannot be read        | file_unreadable      |


  Rule: A line must be one the file exporter could write

    Scenario Outline: A line the exporter could not write is a problem with its own code
      Given the folder calls from a stopped proxy, with 3 calls
      When <change>
      And I run hotline-proxy verify calls --format json
      Then it exits with 1
      And the problems hold one with code <code>, and the file and line where it was found

      Examples:
        | change                                                                     | code                  |
        | the second record's line is cut off in the middle                          | line_not_json         |
        | the second record's line gets a second severity field                      | line_field_repeated   |
        | an attribute is written twice in the second record's line                  | line_field_repeated   |
        | the second record's line gets a second attributes field named Attributes   | line_field_unknown    |
        | the second record's line gets a top-level field verdict                    | line_field_unknown    |
        | a second JSON object is added after the second record's line, on that line | line_trailing_text    |
        | the time of the second record's line is changed to the text soon           | line_time_unreadable  |
        | a line with the event hotline.request.v2 is added                          | line_event_unknown    |
        | the second record's hotline.trace.spans is changed to the number 0         | line_spans_unreadable |
        | the parent of the first span in the second record's line is removed        | line_spans_unreadable |

    Scenario: Decoy attributes under another letter case no longer pass
      The genuine attributes are kept under Attributes and false ones written
      under attributes, so a reader that matches names exactly shows the false ones.
      Given the folder calls from a stopped proxy, with 3 calls
      When the second record's attributes are moved to Attributes and attributes holds http.response.status_code 200
      And I run hotline-proxy verify calls --format json
      Then it exits with 1
      And the problems hold one with code line_field_unknown, and the file and line where it was found

    Scenario: Verify carries on after a refused line
      Given the folder calls from a stopped proxy, with 3 calls
      When http.response.status_code is changed in the third record
      And the first record's line is cut off in the middle
      And I run hotline-proxy verify calls --format json
      Then it exits with 1
      And the problems hold one with code line_not_json
      And the problems hold one with code record_hash_mismatch
      And the problems hold one with code record_missing

    Scenario: Attributes in another order still check out
      Given the folder calls from a stopped proxy, with 3 calls
      When the attributes of the second record's line are written in another order
      And I run hotline-proxy verify calls
      Then it exits with 0

  Rule: Every record has an id of its own

    Every line holds log.record.uid, the record's own id: a UUID version 7,
    the time in milliseconds and then random bits, written in lower case.
    A reader drops a record sent twice by it. A batch certificate record is
    covered by no hash and no signature, so verify checks its id on its
    own: no other record may hold it. The copies of one batch certificate
    record hold the same id, as the proxy sends the same line again (Peter,
    2026-12-20, Q1 of the fuzz failures thread).

    Scenario Outline: An id that is not a UUID version 7 is a problem
      Given the folder calls from a stopped proxy, with 3 calls
      When log.record.uid of <line> is <change>
      And I run hotline-proxy verify calls --format json
      Then it exits with 1
      And the problems hold one with code record_uid_invalid, and the file and line where it was found

      Examples:
        | line                             | change                                                   |
        | the batch certificate record     | changed to "0"                                           |
        | the batch certificate record     | removed                                                  |
        | the batch certificate record     | changed to "0193d0a0-0000-4000-8000-000000000000"        |
        | the batch certificate record     | changed to "0193D0A0-0000-7000-8000-000000000000"        |
        | the batch certificate record     | changed to "0193d0a0-0000-7000-c000-000000000000"        |
        | the batch certificate record     | changed to "0193d0a0x0000-7000-8000-000000000000"        |
        | the second record                | removed                                                  |
        | the first batch record           | changed to "not an id"                                   |

    Scenario Outline: A batch certificate record that takes another record's id is a problem on its line
      Given the folder calls from a stopped proxy, with 3 calls
      When the batch certificate record takes the log.record.uid of <other>
      And I run hotline-proxy verify calls --format json
      Then it exits with 1
      And the problems hold one with code batch_certificate_uid_taken
      And every problem is on the batch certificate record's line

      Examples:
        | other                  |
        | the second record      |
        | the first batch record |

    Scenario: The copies of a batch certificate record share their id
      Given the folder calls from a stopped proxy, with 3 calls
      When the batch certificate record is in the file twice
      And I run hotline-proxy verify calls --format json
      Then it exits with 0

    Scenario: A copy of a batch certificate record that keeps another certificate is blamed alone
      Given the folder calls from a stopped proxy, with 3 calls
      When the batch certificate record is in the file twice, the copy keeping the vendor's certificate
      And I run hotline-proxy verify calls --format json
      Then it exits with 1
      And the problems hold one with code batch_certificate_mismatch
      And the problems hold 0 with code batch_certificate_uid_taken

    Scenario: Two batch certificate records of different certificates that share an id are both blamed
      Nothing tells which of the two was changed.
      Given the folder calls from a stopped proxy, with 3 calls
      When a batch certificate record of the vendor's certificate is added, with the batch certificate record's id
      And I run hotline-proxy verify calls --format json
      Then it exits with 1
      And the problems hold 2 with code batch_certificate_uid_taken

    Scenario: With --integration, another integration's ids are not judged
      Given the integrations checkout and refunds
      When the app sends GET /orders as checkout 3 times and GET /refunds as refunds 2 times
      And hotline-proxy is stopped
      And log.record.uid of the first refunds record is changed to "0"
      And I run hotline-proxy verify calls --integration checkout
      Then it exits with 0

  Rule: Every copy of a record is checked in full

    Scenario Outline: A copy that differs from the record is a problem
      Given the folder calls from a stopped proxy, with 3 calls
      When a copy of the second record is added with its <change>
      And I run hotline-proxy verify calls --format json
      Then it exits with 1
      And the problems hold one with code <code>

      Examples:
        | change                              | code                 |
        | severity changed                    | record_hash_mismatch |
        | time changed                        | record_hash_mismatch |
        | body changed                        | record_hash_mismatch |
        | resource's service.name changed     | record_hash_mismatch |
        | severity changed and hash recomputed | record_extra        |

  Rule: What a line holds, a hash covers

    Scenario Outline: Content added to a record kept without it is a problem
      Given the folder calls from a stopped proxy, with 3 calls
      When <added> is added to the second record
      And I run hotline-proxy verify calls --format json
      Then it exits with 1
      And the problems hold one with code content_unhashed

      Examples:
        | added                              |
        | hotline.content.url.full           |
        | hotline.content.response.body      |

    Scenario: Steps without a trace hash are a problem
      Given the folder calls from a stopped proxy, with 3 calls
      When hotline.trace.hash is removed from the second record and hotline.record.hash recomputed
      And I run hotline-proxy verify calls --format json
      Then it exits with 1
      And the problems hold one with code trace_unhashed

  Rule: Nothing to check is not a pass

    Scenario: An empty folder
      Given the folder empty holds no files
      When I run hotline-proxy verify empty --format json
      Then it exits with 2
      And ok is false and the problems hold one with code folder_empty

    Scenario: An integration that appears nowhere
      Given the folder calls from a stopped proxy, with 3 calls
      When I run hotline-proxy verify calls --integration chekout --format json
      Then it exits with 2
      And ok is false and the problems hold one with code integration_not_found

  Rule: Verify's work follows what the folder holds

    Scenario Outline: A batch record that claims an impossible count
      Given the folder calls from a stopped proxy, with 3 calls
      When hotline.batch.records is changed to <count> in the first batch record, signed again with a key of its own
      And I run hotline-proxy verify calls --format json
      Then it exits with 1
      And the problems hold one with code <code>

      Examples:
        | count               | code                |
        | -1                  | batch_count_invalid |
        | 1.5                 | batch_count_invalid |
        | 9000000000000000000 | record_missing      |

    Scenario: A huge gap in the chain is one finding
      Given the folder calls from a stopped proxy, with calls in 3 batch windows
      When the last batch record's hotline.batch.sequence is changed to 9000000000000000000, signed again with a key of its own
      And I run hotline-proxy verify calls --format json
      Then it exits with 1
      And the problems hold one with code batch_missing, naming the first and the last missing batch

    Scenario: Missing records are given as ranges
      Given the folder calls from a stopped proxy, with 4 calls
      When the second and the fourth records are deleted
      And I run hotline-proxy verify calls
      Then it exits with 1
      And it prints that batch 0 has 3 of 5 records and indexes 2 and 4 are missing

    Scenario: Many findings of one code are counted, not listed, in the text too
      Given the folder calls from a stopped proxy, with 3 calls
      When 500 lines that are not JSON are added
      And I run hotline-proxy verify calls
      Then it exits with 1
      And it prints that 400 more problems with code line_not_json were found and are not listed

    Scenario: Many findings of one code are counted, not listed
      Given the folder calls from a stopped proxy, with 3 calls
      When 500 lines that are not JSON are added
      And I run hotline-proxy verify calls --format json
      Then the problems hold 100 with code line_not_json
      And the report says 400 more of that code were found

  Rule: Verify names the facts it established, and --require makes them a must

    Scenario Outline: A required fact that does not hold is a problem
      Given <situation>
      When I run hotline-proxy verify calls --require <fact> --format json
      Then it exits with 1
      And the problems hold one with code <code>

      Examples:
        | situation                                                                  | fact        | code               |
        | the folder calls from a stopped proxy, with 3 calls                        | authority   | key_self_certified |
        | the folder calls from a proxy that was killed                              | clean-stop  | no_last_batch      |
        | the folder calls from a stopped proxy, with a record naming no batch record | all-batched | records_unbatched  |
        | the folder calls from a stopped proxy whose hourly key is Ed25519           | post-quantum | key_not_post_quantum |

    Scenario Outline: Without --require the same folder exits with 0 and names what does not hold
      Given <situation>
      When I run hotline-proxy verify calls
      Then it exits with 0
      And it does not print that everything checks out
      And it prints that <fact> does not hold

      Examples:
        | situation                                                                  | fact        |
        | the folder calls from a stopped proxy, with 3 calls                        | authority   |
        | the folder calls from a proxy that was killed                              | clean-stop  |
        | the folder calls from a stopped proxy, with a record naming no batch record | all-batched |

    Scenario: Every required fact holds
      Given an ML-DSA-65 certificate authority named batches in certs
      And the config signs the hourly keys with the cert batches
      And the folder calls from a stopped proxy
      When I run hotline-proxy verify calls --root-authority root.pem --require authority,clean-stop,post-quantum,all-batched
      Then it exits with 0
      And it prints that everything checks out

    Scenario: A run carried on with a self-signed key does not hold authority
      Threat analysis, finding 5: the run's end is cut off and made up again,
      signed with a key of someone's own.
      Given an Ed25519 certificate authority named batches in certs
      And the config signs the hourly keys with the cert batches
      And the folder calls from a stopped proxy
      When the last batch record is signed again with a key of its own
      And I run hotline-proxy verify calls --root-authority root.pem --require authority --format json
      Then it exits with 1
      And the problems hold one with code key_self_certified

    Scenario Outline: A fact name verify does not know is refused
      Given the folder calls from a stopped proxy
      When I run hotline-proxy verify calls --require <names> --format json
      Then it exits with 2
      And the problems hold one with code fact_unknown
      And it prints that <name> is not a fact verify knows: authority, clean-stop, post-quantum, all-batched

      Examples:
        | names         | name        |
        | clean-stopp   | clean-stopp |
        | authority,all | all         |
        | no-drops      | no-drops    |

    Scenario: The report holds each run's facts
      Given the folder calls from a stopped proxy
      When I run hotline-proxy verify calls --format json
      Then each run holds authority false, clean-stop true and post-quantum true, and no fact no-drops
      And the summary holds all-batched true

  Rule: Verify says whether a run's signatures are post-quantum, and notes weak keys

    The NSA advisory of 2026-12-02 is read as putting 256-bit elliptic
    curves in doubt. A forged authority can vouch for a forged hourly key,
    so every certificate from the hourly key up to the root counts. The fact
    post-quantum holds when all of them are ML-DSA (a signature built to
    stay safe against a quantum computer). The note batch_key_weak names a
    run with an Ed25519, P-256 or RSA key below 3072 bits anywhere in that
    chain. Old folders still pass unless --require post-quantum is given
    (Peter, 2026-12-04).

    Scenario Outline: The proxy's own hourly keys
      Given the config sets ledger signing hourlyKeyType <type>
      And the folder calls from a stopped proxy
      When I run hotline-proxy verify calls --format json
      Then it exits with 0
      And each run holds post-quantum <post-quantum>
      And the report <weak> note batch_key_weak

      Examples:
        | type      | post-quantum | weak    |
        | ml-dsa-87 | true         | has no  |
        | ml-dsa-44 | true         | has no  |
        | ed25519   | false        | has the |

    Scenario Outline: Under an authority, every certificate up to the root counts
      Given <authority>
      And the config signs the hourly keys with the cert batches
      And the folder calls from a stopped proxy
      When I run hotline-proxy verify calls --root-authority root.pem --format json
      Then it exits with 0
      And each run holds post-quantum <post-quantum>
      And the report <weak> note batch_key_weak

      Examples:
        | authority                                                                         | post-quantum | weak    |
        | an ML-DSA-65 certificate authority named batches in certs                         | true         | has no  |
        | an ML-DSA-65 certificate authority named batches in certs, below a root authority | false        | has the |
        | an ECDSA P-384 certificate authority named batches in certs                       | false        | has no  |
        | an RSA 3072 certificate authority named batches in certs                          | false        | has no  |
        | an ECDSA P-256 certificate authority named batches in certs                       | false        | has the |
        | an RSA 2048 certificate authority named batches in certs                          | false        | has the |
        | an Ed25519 certificate authority named batches in certs                           | false        | has the |

    Scenario: The note names the weak key and where it is
      Given an ECDSA P-256 certificate authority named batches in certs
      And the config signs the hourly keys with the cert batches
      And the folder calls from a stopped proxy
      When I run hotline-proxy verify calls --root-authority root.pem --format json
      Then the notes hold one with code batch_key_weak naming "ECDSA P-256" and "hotline test batch authority"

    Scenario: A batch whose signature fails does not make the run's keys look weak
      Its own problem says what is wrong. The other batches still count, as
      for the fact authority.
      Given the folder calls from a stopped proxy, with calls in 3 batch windows
      When one byte of the first batch record's signature is changed
      And I run hotline-proxy verify calls --require post-quantum --format json
      Then it exits with 1
      And the problems hold one with code batch_signature_invalid
      And each run holds post-quantum true

  Rule: Records with no batch record are never proof

    Scenario: They are counted apart
      Given the folder calls from a stopped proxy, with 3 calls
      When a made-up record naming a batch that is not there is added, with a right hash
      And I run hotline-proxy verify calls --format json
      Then it exits with 0
      And its summary counts 4 records and 1 record with no batch
      And the run or batch has the note records_unbatched

    Scenario: A body is not checked against one
      Threat analysis, finding 10.
      Given the folder calls from a stopped proxy, with 3 calls
      When a made-up record naming a batch that is not there is added, with the hash of fake.json as its request body hash
      And I run hotline-proxy verify calls --body fake.json --span its --side request --format json
      Then it exits with 1
      And the problems hold one with code body_record_unbatched

    Scenario: A cut-short body stays a note, and cannot be required
      Given a kept body was cut short by maxBodySize
      When I run hotline-proxy verify calls --require clean-stop,all-batched --format json
      Then it exits with 0
      And the run or batch has the note body_not_checked

  Rule: The person can say which service they expect

    Scenario Outline: The expected service
      Given the folder calls from a stopped proxy
      When I run hotline-proxy verify calls --service <name> --format json
      Then it exits with <exit>
      And <result>

      Examples:
        | name          | exit | result                                                   |
        | hotline-proxy | 0    | standard output is one JSON object with format hotline.verify.v1 and ok true |
        | billing       | 1    | the problems hold one with code batch_service_unexpected |

    Scenario: A batch with no service name is refused, with or without --service
      Threat analysis, finding 17: a certificate with no name matched a
      batch record with no service.name.
      Given the folder calls from a stopped proxy
      When the first batch record loses its service.name and is signed again with a certificate that has no name
      And I run hotline-proxy verify calls --format json
      Then it exits with 1
      And the problems hold one with code batch_service_missing

  Rule: Hourly certificates carry a policy only Hotline gives them

    Scenario: The proxy marks a self-signed hourly certificate
      Given the folder calls from a stopped proxy
      Then every batch record's certificate holds the Hotline batch signing policy

    Scenario: The proxy marks an hourly certificate its authority signs
      Given an Ed25519 certificate authority named batches in certs
      And the config signs the hourly keys with the cert batches
      And the folder calls from a stopped proxy
      Then every batch record's certificate holds the Hotline batch signing policy

    Scenario: Another certificate under the same authority cannot sign batches
      Threat analysis, finding 3: an authority that also issues certificates
      for websites must not make each of them a batch signer.
      Given an Ed25519 certificate authority named batches in certs
      And the config signs the hourly keys with the cert batches
      And the folder calls from a stopped proxy
      When the first batch record is signed again with a certificate the authority batches issued for a website
      And I run hotline-proxy verify calls --root-authority root.pem --format json
      Then it exits with 1
      And the problems hold one with code batch_certificate_policy

  Rule: Verify checks the certificate records, and the certificate each call points to

    Verify does not judge whether a vendor's certificate is trusted or
    valid: the proxy did when it connected (Peter, 2026-12-02, Q13). It
    checks that each certificate record keeps the certificate its
    fingerprint names, and that each call points to a certificate record
    of the same fingerprint (Peter, 2026-12-03).

    Scenario Outline: A certificate record whose certificate is not the one its fingerprint names is a problem
      Given the folder calls from a stopped proxy
      When the certificate record's tls.server.certificate_chain is <changed>, and its hotline.record.hash recomputed
      And I run hotline-proxy verify calls --format json
      Then it exits with 1
      And the problems hold one with code vendor_certificate_mismatch

      Examples:
        | changed                 |
        | swapped for another     |
        | an empty list           |
        | text that is not base64 |

    Scenario: A changed certificate record is blamed alone, not the calls that point to it
      The calls were not changed, so only the certificate record's own line
      is a problem (Peter, 2026-12-04, Q2).
      Given the folder calls from a stopped proxy
      When the certificate record's tls.server.hash.sha256 is changed, and its hotline.record.hash kept
      And I run hotline-proxy verify calls --format json
      Then it exits with 1
      And the problems hold one with code record_hash_mismatch
      And the problems hold 1 with code vendor_certificate_mismatch

    Scenario: A call that points to a certificate record of another fingerprint is a problem
      Given the folder calls from a stopped proxy
      When the call record's tls.server.hash.sha256 is changed, and its hotline.record.hash recomputed
      And I run hotline-proxy verify calls --format json
      Then it exits with 1
      And the problems hold one with code vendor_certificate_mismatch

    Scenario: A call whose certificate record is not in the folder gets a note
      Older files may have been removed, so the missing certificate record
      is a note. The missing batch is a problem of its own.
      Given the folder calls from a stopped proxy, with calls in 3 batch windows
      When every line of batch 0 is removed
      And I run hotline-proxy verify calls --format json
      Then it exits with 1
      And the problems hold one with code batch_missing
      And the run or batch has the note vendor_certificate_not_found

    Scenario: A certificate record in a batch whose signature fails is not trusted
      Given the folder calls from a stopped proxy
      When the first batch record's signature no longer checks out
      And I run hotline-proxy verify calls --format json
      Then it exits with 1
      And the problems hold one with code batch_signature_invalid
      And the run or batch has the note vendor_certificate_not_found

  Rule: Verify finds each batch's certificate by the fingerprint the batch record points with

    The proxy sends one batch certificate record for each hourly key, and
    the file exporter writes it again at the start of each new file (Peter,
    2026-12-04, Q2 and Q3). A batch with no certificate record of its
    fingerprint in the folder cannot be checked, so it is refused. A
    certificate record is found by the fingerprint of the certificate it
    keeps, so one whose tls.server.hash.sha256 names another is a problem
    of its own.

    Scenario: A batch whose certificate record is not in the folder is refused
      Given the folder calls from a stopped proxy
      When every batch certificate record is removed
      And I run hotline-proxy verify calls --format json
      Then it exits with 1
      And the problems hold one with code batch_certificate_not_found

    Scenario Outline: A certificate record whose certificate is not the one its fingerprint names is a problem
      Given the folder calls from a stopped proxy
      When the batch certificate record's <changed>
      And I run hotline-proxy verify calls --format json
      Then it exits with 1
      And the problems hold one with code batch_certificate_mismatch
      And the problems hold one with code batch_certificate_not_found

      Examples:
        | changed                                             |
        | tls.server.certificate_chain is swapped for another |
        | tls.server.certificate_chain is an empty list       |

    Scenario: A certificate record whose fingerprint alone was changed is blamed alone
      The batches find the certificate they point to by the certificate
      itself, so only the changed line is a problem.
      Given the folder calls from a stopped proxy
      When the batch certificate record's tls.server.hash.sha256 is changed
      And I run hotline-proxy verify calls --format json
      Then it exits with 1
      And the problems hold 1 with code batch_certificate_mismatch
      And the problems hold none with code batch_certificate_not_found

    Scenario Outline: A certificate record whose copied names differ from its certificate is blamed alone
      The record sits outside every batch, so no signature covers it. Its
      subject, issuer and expiry are copied from the certificate it keeps,
      so verify reads them from the certificate and blames a record whose
      copy says otherwise (Peter, 2026-12-07).
      Given the folder calls from a stopped proxy
      When the batch certificate record's <field> is changed
      And I run hotline-proxy verify calls --format json
      Then it exits with 1
      And the problems hold 1 with code batch_certificate_mismatch
      And the problems hold none with code batch_certificate_not_found

      Examples:
        | field                |
        | tls.server.subject   |
        | tls.server.issuer    |
        | tls.server.not_after |

    Scenario: A copy of a certificate record with other authorities is blamed alone
      Every copy of one certificate's record is the same, so verify keeps
      the first and blames a changed copy, whichever file it is in.
      Given the folder calls from a stopped proxy
      When a copy of the batch certificate record is added at the end, with another authority after the certificate
      And I run hotline-proxy verify calls --format json
      Then it exits with 1
      And the problems hold 1 with code batch_certificate_mismatch
      And the problems hold none with code batch_authority_unlinked

    Scenario: Removing the oldest files leaves no batch without its certificate
      Given the file exporter starts a new file past 1 KiB and compresses the old ones
      When the app sends GET /orders in each of 5 batch windows
      And hotline-proxy is stopped
      And the 2 oldest files of the folder are removed
      And I run hotline-proxy verify calls --format json
      Then the problems hold none with code batch_certificate_not_found
