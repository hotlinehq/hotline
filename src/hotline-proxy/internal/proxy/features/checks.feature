# Answers to the open questions are in docs/proxy-spec-checks.md.
Feature: Checking calls against the vendor's spec
  Every part of a call is checked against our copy of the vendor's OpenAPI
  spec: path values, query values, headers, cookies and the body, and in
  the response the status, headers and body. The checks run after the response
  has gone back to the app and never change it.

  Each result is a structured entry with the part, the place, the rule and
  what the spec expects, never a value from the call. A result is written
  here as "part place rule expected"; several are joined by "; ".

  The request is checked as soon as it has been sent, while the proxy
  waits for the vendor, and the response as soon as it has arrived, while the
  proxy sends it on: never in the call's way (Peter, 2026-10-31).

  The check's status, hotline.schema.status, is on the record: valid when
  nothing was found, invalid when the call or the response broke the spec,
  and skipped when nothing was found but part of the check did not run.
  The trace has a "request spec check" and a "response spec check" span, with
  no attribute. Each is ok when its side passed and error when it broke
  the spec; a skipped check leaves it unset, since nothing was proven
  (Peter, 2026-10-31).

  Background:
    Given the shop spec

  Rule: The status of the check

    Scenario Outline: The status is on the record, and each span says how its side went
      Given the vendor answers <answer>
      When the app sends <call>
      Then the record says hotline.schema.status=<status>
      And the "request spec check" span ends with status <request>
      And the "response spec check" span ends with status <response>

      Examples:
        | answer                                                          | call                                                                                 | status  | request | response |
        | 201                                                             | POST /orders with "Idempotency-Key: k1" and the json body {"item":"A1","quantity":2} | valid   | ok      | ok       |
        | 400                                                             | GET /orders?limit=abc                                                                | invalid | error   | ok       |
        | 418                                                             | GET /orders                                                                          | invalid | ok      | error    |
        | 201                                                             | POST /orders with "Idempotency-Key: k1" and a json body of 3 MiB                     | skipped | unset   | ok       |
        | 200 with "Content-Type: text/event-stream" and the body data: x | GET /orders                                                                          | skipped | ok      | unset    |

    Scenario: A call that got no response has no response check
      Given the vendor refuses the connection
      When the app sends GET /orders
      Then the "request spec check" span ends with status ok
      And the trace has no "response spec check" span

    Scenario Outline: An error answer from the vendor fails no span
      Only a breakdown fails a span: a timeout, a lost connection, a
      failed TLS setup. The vendor's own answer, even a 5xx, does not
      (Peter, 2026-10-31).
      Given the vendor answers <status>
      When the app sends GET /orders
      Then the "vendor call" span ends with status unset
      And the "hotline call" span ends with status unset

      Examples:
        | status |
        | 404    |
        | 503    |

  Rule: Every part of the request is checked

    Scenario: A call that matches the spec has no results
      Given the vendor answers 201
      When the app sends POST /orders with "Idempotency-Key: k1" and the json body {"item":"A1","quantity":2}
      Then the app got the vendor's answer
      And the record has no request results
      And the record has no response results

    Scenario Outline: A mistake in one part is reported in that part
      When the app sends <call>
      Then the request results are <results>

      Examples:
        | call                                                                                                          | results                               |
        | GET /orders?limit=abc                                                                                         | query limit type integer              |
        | GET /orders?limit=500                                                                                         | query limit maximum 100               |
        | GET /orders?lmit=5                                                                                            | query lmit not_in_spec                |
        | GET /orders?tag=new&tag=old                                                                                   | query tag[1] enum new, paid           |
        | GET /orders?filter[status]=lost                                                                               | query filter.status enum open, closed |
        | GET /orders with "Cookie: session=abc"                                                                        | cookie session type integer           |
        | GET /orders/1234                                                                                              | path orderId format uuid              |
        | POST /orders and the json body {"item":"A1","quantity":2}                                                     | header Idempotency-Key required       |
        | POST /orders with "Idempotency-Key: k1" and the json body {"item":"A1"}                                       | body $.quantity required              |
        | POST /orders with "Idempotency-Key: k1" and the json body {"item":"A1","quantity":0}                          | body $.quantity minimum 1             |
        | POST /orders with "Idempotency-Key: k1" and the json body {"item":"A1","quantity":1,"note":"x"}               | body $.note additionalProperties      |
        | POST /orders with "Idempotency-Key: k1" and the json body {"item":"A1","quantity":1,"lines":[{"sku":"a"},{}]} | body $.lines[1].sku required          |

    Scenario: Results never hold values from the call
      When the app sends GET /orders?limit=secret-value&filter[status]=other-secret
      Then no result holds secret-value or other-secret

    Scenario: Several mistakes are all reported
      When the app sends GET /orders?limit=abc&lmit=5
      Then the request results are query limit type integer; query lmit not_in_spec

    Scenario: Calls are matched to the route before they are checked
      When the app sends GET /nowhere
      Then the record says hotline.schema.skipped=no_spec_route

  Rule: A header or cookie the spec does not list is reported

    A request header or cookie the route's spec does not list is reported,
    as an unknown query name is: part header or cookie, the name as the
    place (a header's in lower case), and rule not_in_spec, never its value
    (Peter, 2026-12-07). A fixed list of headers that HTTP, clients, proxies
    and tracing add is never reported, nor are the login headers the spec's
    security section names. A cookie has no such list.

    Scenario Outline: A header or cookie the spec does not list is reported by name
      When the app sends <call>
      Then the request results are <results>

      Examples:
        | call                                                        | results                                              |
        | GET /orders with "X-Team-Id: t1"                            | header x-team-id not_in_spec                         |
        | GET /orders with "X-Team-Id: t1; X-Team-Id: t2"             | header x-team-id not_in_spec                         |
        | GET /orders with "X-Team-Id: t1; X-Debug: 1"                | header x-debug not_in_spec; header x-team-id not_in_spec |
        | GET /orders with "Cookie: theme=dark"                       | cookie theme not_in_spec                             |
        | GET /orders with "Cookie: session=5; Cookie: theme=dark"            | cookie theme not_in_spec                             |
        | GET /orders?lmit=5 with "X-Team-Id: t1"                     | query lmit not_in_spec; header x-team-id not_in_spec |

    Scenario: An unknown header or cookie never shows its value
      When the app sends GET /orders with "X-Team-Id: secret-value; Cookie: theme=other-secret"
      Then no result holds secret-value or other-secret

    Scenario Outline: A header the spec lists is not reported, in any letter case
      Given the vendor answers 201
      When the app sends POST /orders with "<header>: k1" and the json body {"item":"A1","quantity":2}
      Then the record has no request results

      Examples:
        | header          |
        | Idempotency-Key |
        | idempotency-key |
        | IDEMPOTENCY-KEY |

    Scenario Outline: A header that HTTP, clients, proxies or tracing add is never reported
      When the app sends GET /orders with "<header>"
      Then the record has no request results

      Examples:
        | header                                                            |
        | User-Agent: shop/1                                                |
        | Accept: application/json                                          |
        | Accept-Encoding: gzip                                             |
        | Accept-Language: cs                                               |
        | Cache-Control: no-cache                                           |
        | If-None-Match: abc                                                |
        | If-Modified-Since: Mon, 07 Dec 2026 10:00:00 GMT                  |
        | Range: bytes=0-10                                                 |
        | Origin: https://shop.test                                         |
        | Referer: https://shop.test/                                       |
        | Via: 1.1 gateway                                                  |
        | Forwarded: for=10.0.0.1                                           |
        | X-Forwarded-For: 10.0.0.1                                         |
        | X-Forwarded-Proto: https                                          |
        | traceparent: 00-4bf92f3577b34da6a3ce929d0e0e4736-00f067aa0ba902b7-01 |
        | tracestate: shop=1                                                |
        | baggage: team=shop                                                |

  Rule: The body's type must be one the spec lists

    Scenario: A content type the spec doesn't list is reported
      When the app sends POST /payments and the json body {"amount":1,"currency":"eur"}
      Then the request results are body $ content_type application/x-www-form-urlencoded

    Scenario: A body where the spec expects none is reported
      When the app sends GET /orders and the json body {"item":"A1"}
      Then the request results are body $ not_in_spec

    Scenario: A missing required body is reported
      When the app sends POST /orders with "Idempotency-Key: k1"
      Then the request results are body $ required

    Scenario: A body that is not valid JSON is reported
      When the app sends POST /orders with "Idempotency-Key: k1" and the json body {"item":
      Then the request results are body $ json

    Scenario: A listed format the proxy can't read is skipped
      When the app sends PUT /files/a.pdf and the pdf body %PDF-1.7
      Then the record says hotline.schema.skipped=unsupported_content_type
      And the record has no request results

    Scenario: A body larger than 2 MiB is not checked
      When the app sends POST /orders with "Idempotency-Key: k1" and a json body of 3 MiB
      Then the record says hotline.schema.skipped=body_too_large
      And the record has no request results

    Scenario: A body the vendor stopped before it was all sent is not checked
      The vendor answered without reading the body, so the body never
      went through whole, and the proxy does not judge the part it saw
      (Peter, 2026-12-14, Q1). The body is larger than the vendor takes
      before it reads, so it is always cut.
      Given the vendor answers 401 without reading the body
      When the app sends POST /orders with "Idempotency-Key: k1" and a json body of 1.5 MiB
      Then the record says hotline.schema.skipped=body_not_sent
      And the record has no request results

    Scenario: A call that failed before it was sent still has its missing body reported
      An app that sent no body had nothing left to send.
      Given the vendor refuses the connection
      When the app sends POST /orders with "Idempotency-Key: k1"
      Then the request results are body $ required

  Rule: Form bodies are read the way Stripe writes them

    Scenario Outline: A form body is checked like JSON
      When the app sends POST /payments and the form body <body>
      Then the request results are <results>

      Examples:
        | body                                                          | results                               |
        | amount=abc&currency=eur&metadata[order]=6735                  | body $.amount type integer            |
        | amount=5                                                      | body $.currency required              |
        | amount=5&currency=eur&items[0][price]=p1&items[1][quantity]=x | body $.items[1].quantity type integer |

    Scenario: A valid form body has no results
      When the app sends POST /payments and the form body amount=5&currency=eur&metadata[order]=6735&items[0][price]=p1&items[0][quantity]=2
      Then the record has no request results

    Scenario: A form body whose names are all numbers is still an object
      Found by fuzzing (2026-11-18): such a body stopped the whole proxy.
      When the app sends POST /payments and the form body 0=x&1=y
      Then the request results are body $.amount required; body $.currency required

    Scenario Outline: A form field nested more than 64 names deep is not read
      A field such as metadata[a][a]...[a] is read only up to 64 names, so a
      small body cannot make the proxy build a huge tree (security scan,
      2026-11-18).
      When the app sends POST /payments and a form body whose metadata field is <names> names deep
      Then the request results are <results>

      Examples:
        | names | results                       |
        | 64    | body $.metadata.a type string |
        | 65    | body $ form                   |

  Rule: Formats are checked

    Scenario Outline: A wrong format is reported
      When the app sends GET /formats?<name>=<wrong>
      Then the request results are query <name> format <name>

      Examples:
        | name      | wrong                |
        | date-time | 2026-13-45T00:00:00Z |
        | date      | yesterday            |
        | email     | not-an-email         |
        | uuid      | 1234                 |
        | uri       | no-scheme            |
        | ipv4      | 300.1.1.1            |
        | ipv6      | zz::1                |
        | int32     | 3000000000           |
        | int64     | 9223372036854775808  |

    Scenario Outline: Other formats are ignored
      When the app sends GET /formats?<name>=<value>
      Then the record has no request results

      Examples:
        | name      | value       |
        | hostname  | -not-a-host |
        | stripe-id | anything    |

  Rule: The login key must be present, and its value is never read

    Scenario: A missing login key is reported
      When the app sends GET /orders without the login key
      Then the request results are header Authorization required

    Scenario: A route open to all needs no login key
      When the app sends GET /public without the login key
      Then the record has no request results

  Rule: The response is checked the same way

    Scenario: A response body that breaks the spec is reported
      Given the vendor answers 200 with "X-Request-Id: r1" and the json body {"item":"A1"}
      When the app sends GET /orders/0b4e7d2a-5c55-4b36-9f6e-8a0d1f2b3c4d
      Then the response results are body $.quantity required

    Scenario: A missing required response header is reported
      Given the vendor answers 200 and the json body {"item":"A1","quantity":1}
      When the app sends GET /orders/0b4e7d2a-5c55-4b36-9f6e-8a0d1f2b3c4d
      Then the response results are header X-Request-Id required

    Scenario: A status the spec doesn't list is reported, and the response is not checked further
      Given the vendor answers 418 and the json body {"nonsense":true}
      When the app sends GET /orders
      Then the response results are status 418 not_in_spec

    Scenario: A default response matches any status
      Given the vendor answers 503 and the json body {}
      When the app sends GET /orders/0b4e7d2a-5c55-4b36-9f6e-8a0d1f2b3c4d
      Then the response results are body $.message required

    Scenario: A streaming response is not checked
      Given the vendor answers 200 with "Content-Type: text/event-stream" and the body data: x
      When the app sends GET /orders
      Then the record says hotline.schema.skipped=streaming
      And the record has no response results

  Rule: At most 20 results each way, unless the config says more

    A record lists at most specChecks.maxRecordedErrors results for each
    side, the request and the response, 20 unless set. When there are more,
    the record says how many in errors_total. The number is a whole number
    from 1 to 1,000, since a check stops collecting near 1,000 (Peter,
    2026-12-07).

    Scenario: Many mistakes are capped, with the total
      When the app sends POST /orders with "Idempotency-Key: k1" and an order with 25 lines without a sku
      Then the record has 20 request results
      And the record says hotline.schema.request.errors_total=25

    Scenario: The total is left out when nothing was cut
      When the app sends POST /orders with "Idempotency-Key: k1" and an order with 3 lines without a sku
      Then the record has 3 request results
      And the record has no hotline.schema.request.errors_total
      And the record has no hotline.schema.request.errors_cut

    Scenario: The config can raise the cap
      Given specChecks.maxRecordedErrors is 30
      When the app sends POST /orders with "Idempotency-Key: k1" and an order with 25 lines without a sku
      Then the record has 25 request results
      And the record has no hotline.schema.request.errors_total

    Scenario: The config can lower the cap
      Given specChecks.maxRecordedErrors is 5
      When the app sends POST /orders with "Idempotency-Key: k1" and an order with 25 lines without a sku
      Then the record has 5 request results
      And the record says hotline.schema.request.errors_total=25

    Scenario Outline: The cap is a whole number from 1 to 1,000
      Given specChecks.maxRecordedErrors is <value>
      Then the proxy <starts>

      Examples:
        | value | starts                                                                                     |
        | 1     | starts                                                                                     |
        | 1000  | starts                                                                                     |
        | 0     | refuses the config: specChecks.maxRecordedErrors must be a whole number from 1 to 1000     |
        | 1001  | refuses the config: specChecks.maxRecordedErrors must be a whole number from 1 to 1000     |
        | many  | refuses the config: specChecks.maxRecordedErrors must be a whole number from 1 to 1000     |

    Scenario: A new cap applies on reload
      Given specChecks.maxRecordedErrors is 30
      And the proxy starts
      When specChecks.maxRecordedErrors is changed to 5 and the proxy is told to reload
      And the app sends POST /orders with "Idempotency-Key: k1" and an order with 25 lines without a sku
      Then the record has 5 request results

    Scenario: A check stops counting near 1,000 mistakes, and the record says the total was cut
      One check stops collecting mistakes once it has found 1,000, so a
      body with a great many of them costs no more than that to check.
      Parts of the check that had found nothing yet still run to their
      end, so the total can end a little above 1,000 (Peter, 2026-12-05,
      PR 2 Q1 and Q3).
      When the app sends POST /orders with "Idempotency-Key: k1" and an order with 5000 lines without a sku
      Then the record has 20 request results
      And the record says hotline.schema.request.errors_cut=true
      And the record's hotline.schema.request.errors_total is from 1000 to 1010

    Scenario: A total of under 1,000 is not cut
      When the app sends POST /orders with "Idempotency-Key: k1" and an order with 25 lines without a sku
      Then the record has no hotline.schema.request.errors_cut

  Rule: A number too long to read is reported where a rule reads it

    Reading a number costs time that grows quickly with its length, so the
    JSON Schema library does not read a number longer than 4,096
    characters, or with an exponent above 4,096 or below -4,096, such as
    1e1000000: short to write, but a million digits once read. A rule that
    needs its value, such as minimum or const, reports it as
    number_too_long at its place, and the rest is still checked. A number
    no rule reads costs nothing and is not reported; type integer tells a
    whole number from its text (Peter, 2026-12-06, PR 2 Q6). Below,
    «4097-digits» stands for a number written with that many digits.

    Scenario Outline: A long number is reported at its place, and the rest is still checked
      When the app sends <call>
      Then the request results are <results>

      Examples:
        | call                                                                                          | results                                                  |
        | GET /orders?limit=«4096-digits»                                                               | query limit maximum 100                                  |
        | GET /orders?limit=«4097-digits»                                                               | query limit number_too_long                              |
        | POST /orders with "Idempotency-Key: k1" and the json body {"item":5,"quantity":«4097-digits»} | body $.item type string; body $.quantity number_too_long |
        | POST /orders with "Idempotency-Key: k1" and the json body {"item":"A1","quantity":1e4097}     | body $.quantity number_too_long                          |
        | POST /orders with "Idempotency-Key: k1" and the json body {"item":"A1","quantity":-1e4096}    | body $.quantity minimum 1                                |
        | POST /payments and the form body amount=«4097-digits»                                         | body $.currency required                                 |

  Rule: Calls without a known integration are not checked

    Scenario: A not-passed call has no results
      Given the app sends no integration ID
      When the app sends GET /orders?limit=abc
      Then the record has no request results

  Rule: Which parts run is a list on the api

    The api names the parts to check in checks: path, query, headers,
    cookies and body for the request, and status, response-headers and
    response-body for the response. Finding the route and its template always
    happens. Leaving checks out checks every part; checks: [] finds the
    route only. A part left out leaves no result and no skipped reason
    (Peter, 2026-11-08).

    Scenario Outline: A part left out is not checked
      Given the shop spec with checks <picked>
      And the vendor answers <answer>
      When the app sends <call>
      Then the record has no request or response results
      And the record says hotline.schema.status=valid

      Examples:
        | left out         | picked                                                                   | answer                                                                   | call                                                                    |
        | path             | [query, headers, cookies, body, status, response-headers, response-body] | 200 with "X-Request-Id: r1" and the json body {"item":"A1","quantity":1} | GET /orders/1234                                                        |
        | query            | [path, headers, cookies, body, status, response-headers, response-body]  | 200                                                                      | GET /orders?limit=abc                                                   |
        | headers          | [path, query, cookies, body, status, response-headers, response-body]    | 201                                                                      | POST /orders with "X-Team-Id: t1" and the json body {"item":"A1","quantity":2} |
        | cookies          | [path, query, headers, body, status, response-headers, response-body]    | 200                                                                      | GET /orders with "Cookie: session=abc; Cookie: theme=dark"                      |
        | body             | [path, query, headers, cookies, status, response-headers, response-body] | 201                                                                      | POST /orders with "Idempotency-Key: k1" and the json body {"item":"A1"} |
        | status           | [path, query, headers, cookies, body, response-headers, response-body]   | 418                                                                      | GET /orders                                                             |
        | response-headers | [path, query, headers, cookies, body, status, response-body]             | 200 and the json body {"item":"A1","quantity":1}                         | GET /orders/0b4e7d2a-5c55-4b36-9f6e-8a0d1f2b3c4d                        |
        | response-body    | [path, query, headers, cookies, body, status, response-headers]          | 200 with "X-Request-Id: r1" and the json body {"item":"A1"}              | GET /orders/0b4e7d2a-5c55-4b36-9f6e-8a0d1f2b3c4d                        |

    Scenario: A part in the list is still checked
      Given the shop spec with checks [query]
      When the app sends GET /orders?limit=abc with "Cookie: session=abc"
      Then the request results are query limit type integer

    Scenario: A response part in the list is still checked
      Given the shop spec with checks [response-body]
      And the vendor answers 200 with "X-Request-Id: r1" and the json body {"item":"A1"}
      When the app sends GET /orders/1234
      Then the record has no request results
      And the response results are body $.quantity required

    Scenario: An empty list finds the route only
      Given the shop spec with checks []
      And the vendor answers 418
      When the app sends POST /orders and the json body {"item":"A1"}
      And the record has url.template /orders
      And the record has no request or response results
      And the record has no hotline.schema.status
      And the trace has no "request spec check" span
      And the trace has no "response spec check" span

    Scenario: A large body is not even looked at when no body is picked
      A body over 2 MiB is skipped when the body is checked. With no body
      picked there is nothing to skip, and the proxy keeps no copy of it.
      Given the shop spec with checks [path, query, headers, cookies]
      And the vendor answers 201
      When the app sends POST /orders with "Idempotency-Key: k1" and a json body of 3 MiB
      Then the record has no request or response results
      And the record has no hotline.schema.skipped
      And the record says hotline.schema.status=valid

    Scenario Outline: An unknown check name stops the proxy at start
      The old names reply-headers and reply-body are unknown too: since
      2026-11-19 the checks say response-headers and response-body, and
      breaking changes are allowed (Peter, 2026-11-19).

      Given the shop spec with the unknown check "<name>"
      When the proxy loads the config
      Then the config is refused with a message naming the problem

      Examples:
        | name          |
        | queery        |
        | reply-headers |
        | reply-body    |
