# Requirements and decisions: docs/decisions/control-plane.md, "A proxy asks about integrations".
Feature: Integrations that the control plane tells of
  A config from the control plane names no integrations. The proxy asks the
  control plane about an ID the first time an app sends it, and remembers the
  answer in memory. The call goes on to the vendor and never waits. Its spec
  check, its record and its numbers wait for the answer, so the first call is
  checked and recorded for its integration too, and a call counts as
  not_known only once the control plane said that it does not know the ID
  (Peter, 2026-12-23, Q8, Q32 and Q34). When the proxy has to stop first, or
  too many calls wait, the record says not_confirmed next to the ID
  (Peter, 2026-12-24).

  The apis and integrations of these scenarios are those of the other
  features, only that the control plane has the integrations, and gives each
  a UUID of version 7.

  Scenario: The first call is checked and recorded for its integration once the answer comes
    The app sends no login key, which the spec asks for, so a call that is
    checked is invalid.
    Given the control plane has the integrations, not the config
    When the app calls the vendor
    Then the app has its answer, and no record is made yet
    When the control plane answers
    And the app calls the vendor
    Then the 2 records are of the app's integration
    And the 2 records say url.template /v2/customer_sessions/{customerSessionId} and hotline.schema.status invalid
    And the control plane was asked 1 time

  Scenario: An integration without the api that a call goes to gets a short record
    Given the control plane has the integrations, not the config
    When the app calls a vendor of no api
    And the control plane answers
    Then the 1 record is of the app's integration
    And the 1 record has no url.template

  Scenario: A call with an ID that the control plane does not know is recorded as not known
    Given a fake OTLP receiver for the proxy's own telemetry
    And the control plane has the integrations, not the config
    When the app calls the vendor
    And the control plane answers that it does not know the ID
    And the app calls the vendor
    Then the telemetry says 2 for hotline.integration.unknown
    And the proxy logs the ID that the control plane does not know, once
    And the 2 records say hotline.integration.state not_known
    And the 2 records have the ID that the app sent
    And the control plane was asked 1 time

  Scenario Outline: An ID that no control plane makes is not asked about
    Given the control plane has the integrations, not the config
    When the app calls the vendor with the ID <id>
    Then the control plane was asked 0 times
    And the 1 record says hotline.integration.id <id> and hotline.integration.state not_known

    Examples:
      | id                                   |
      | talon-shop-a                         |
      | 7f1f7e6c-2f6b-4a43-9d1c-7c5d1c1f7b11 |

  Scenario: A call whose answer never comes is recorded as not confirmed when the proxy stops
    Given a console exporter
    And the control plane has the integrations, not the config
    When the app calls the vendor
    And the proxy stops
    Then the 1 record says hotline.integration.state not_confirmed
    And the 1 record has the ID that the app sent
    And the console says that nobody confirmed the integration
    And the 1 record has no url.template
    And the ledger has a last batch for not-confirmed, with 1 call and the vendor's certificate

  Scenario Outline: The ledger of calls of no known integration checks out on its own
    An app may have sent any ID, so these records are together in one chain,
    and not in one for each ID.
    Given an OTLP exporter and a file exporter
    And the control plane has the integrations, not the config
    When the app calls the vendor
    And <answer>
    And the proxy stops
    And I run hotline-proxy verify calls --integration <chain> --format json
    Then it exits with 0
    And its summary counts 2 records and 0 record with no batch

    Examples:
      | answer                                                   | chain         |
      | no answer comes                                          | not-confirmed |
      | the control plane answers that it does not know the ID   | not-passed    |

  Scenario: An answer that comes while the proxy stops still counts
    Given the control plane has the integrations, not the config
    When the app calls the vendor
    And the proxy starts stopping
    And the control plane answers
    Then the 1 record is of the app's integration

  Scenario: A call waits for a config with the api of its new integration
    Given the config lacks the api yet
    And the control plane has the integrations, not the config
    When the app calls the vendor
    And the control plane answers
    Then the app has its answer, and no record is made yet
    When the config comes with the api
    Then the 1 record says url.template /v2/customer_sessions/{customerSessionId} and hotline.schema.status invalid

  Scenario: A call waits a minute at most for a config with the api
    Given the waits of the proxy end only when time passes
    And the config lacks the api yet
    And the control plane has the integrations, not the config
    When the app calls the vendor
    And the control plane answers
    And a minute passes for the call that waits
    Then the 1 record is of the app's integration
    And the 1 record has no url.template

  Scenario: A call that waits for an api hears that the integration has another one
    Given the control plane has the integrations, not the config
    When the app calls the vendor
    And the control plane answers with a name that the api had before
    Then the app has its answer, and no record is made yet
    When the control plane tells the new name
    Then the 1 record says url.template /v2/customer_sessions/{customerSessionId} and hotline.schema.status invalid

  Scenario: A changed integration is used by the next call
    Given the control plane has the integrations, not the config
    When the app calls the vendor
    And the control plane answers
    And the control plane says that the integration has no apis any more
    And the app calls the vendor
    Then the 2 records are of the app's integration
    And record 1 has url.template /v2/customer_sessions/{customerSessionId}
    And record 2 has no url.template

  Scenario: The ledger of a deleted integration ends with a last batch
    Given the control plane has the integrations, not the config
    When the app calls the vendor
    And the control plane answers
    And the control plane answers that it does not know the ID
    Then the ledger has a last batch for the app's integration, with 1 call and the vendor's certificate

  Scenario: The ledger of an integration goes on over a reload
    Given the control plane has the integrations, not the config
    When the app calls the vendor
    And the control plane answers
    And the proxy is told to reload
    And the app calls the vendor
    And the proxy stops
    Then the ledger has a last batch for the app's integration, with 2 calls and the vendor's certificate

  Scenario: Every call in a tunnel is of the ID its CONNECT had
    Given an interception certificate authority named customer in certs, which the connect part picks
    And an app that trusts the interception certificate authority
    And the control plane has the integrations, not the config
    When the app opens a tunnel to api.talon.one:443 as integration talon-shop-a
    And the app calls the vendor in the tunnel
    And the control plane answers
    And the app calls the vendor in the tunnel
    Then the 2 records are of the app's integration
    And the 2 records say url.template /v2/customer_sessions/{customerSessionId} and hotline.ingress connect

  Scenario Outline: The user name of a SOCKS5 sign-in is asked about, not replaced by the listener's integration
    Given a certificate authority named customer in certs
    And the socks5 listener picks it with integration "ci-lint"
    And an app that trusts the interception certificate authority
    And the control plane has the integrations, not the config
    When the app asks the socks5 listener for api.talon.one:443 signed in as talon-shop-a and names api.talon.one in the handshake
    And the app calls the vendor in the tunnel
    And <what is said>
    Then the 1 record has the ID that the app sent
    And the 1 record <says>

    Examples:
      | what is said                                          | says                                                                                        |
      | the control plane answers                             | says url.template /v2/customer_sessions/{customerSessionId} and hotline.ingress socks5       |
      | the control plane answers that it does not know the ID | says hotline.integration.state not_known and hotline.ingress socks5                         |

  Scenario: An upload is checked part by part though its answer comes after it
    Given the OpenAI audio spec from specs
    And the control plane has the integrations, not the config
    When the app uploads 300 KiB of audio/mpeg named "memo.mp3" to OpenAI's /v1/audio/transcriptions with the text parts "language=en"
    And the control plane answers
    Then the vendor got the upload byte for byte
    And the request results are body $.model required

  Scenario: An upload too large to keep is recorded without a check when its answer comes after it
    Given the OpenAI audio spec from specs
    And the control plane has the integrations, not the config
    When the app uploads 3 MiB of audio/mpeg named "memo.mp3" to OpenAI's /v1/audio/transcriptions with the text parts "language=en"
    And the control plane answers
    Then the 1 record says hotline.schema.status skipped and hotline.schema.skipped body_too_large

  Scenario: The items of a stream are checked when the answer comes before the vendor's
    Given the Anthropic spec
    And the Anthropic vendor streams the response "Hello!"
    And the control plane has the integrations, not the config
    And the control plane answers before the vendor does
    When the app asks for a streamed message
    Then there are 8 stream item records, each hotline.schema.status valid

  Scenario: A stream is one call when the answer comes after it
    Given the Anthropic spec
    And the Anthropic vendor streams the response "Hello!"
    And the control plane has the integrations, not the config
    When the app asks for a streamed message
    And the control plane answers
    Then the app got every byte as the vendor sent it
    And the 1 record is of the app's integration
    And the 1 record says hotline.schema.status valid

  Scenario: A WebSocket session is recorded for its integration, without its messages, when the answer comes after its start
    Given the Kraken spec
    And the control plane has the integrations, not the config
    When an app opens the Kraken WebSocket
    And the control plane answers
    And the app sends add_order with req_id 7
    And the app closes the Kraken WebSocket
    Then there are 0 message records
    And there is one call record and one session record
    And every record is of the app's integration

  Scenario: Bodies of waiting calls hold 64 MiB at most, and the checks of the rest are skipped
    The vendor's answers are kept too, so 31 calls fit.
    Given a fake OTLP receiver for the proxy's own telemetry
    And the control plane has the integrations, not the config
    When the app makes 33 calls with a body of 2 MiB
    Then the telemetry says 33 for hotline.integration.waiting
    When the control plane answers
    Then the 33 records are of the app's integration
    And 2 of them say hotline.schema.skipped overloaded

  Scenario: At most 10,000 calls wait, and the rest are not confirmed
    A call that the proxy refuses waits for the answer too.
    Given a fake OTLP receiver for the proxy's own telemetry
    And the control plane has the integrations, not the config
    When the app makes 10001 calls to an address inside the network
    Then 1 record comes, and nobody confirmed its integration
    And the telemetry says 1 for hotline.integration.not_confirmed
    And the telemetry says 10000 for hotline.integration.waiting
    When the control plane answers
    Then the telemetry says 0 for hotline.integration.waiting
    And the telemetry says 1 for hotline.integration.not_confirmed

  Scenario: A call of a known integration keeps it when it cannot wait for the api
    Given a fake OTLP receiver for the proxy's own telemetry
    And the config lacks the api yet
    And the control plane has the integrations, not the config
    When the app makes 1 call to an address inside the network
    And the control plane answers
    And the app makes 10000 calls to an address inside the network
    Then 1 record comes, all of the app's integration
    And the telemetry says 10000 for hotline.integration.waiting

  Scenario Outline: What the records of waiting calls are made from takes 64 MiB at most
    Given the control plane has the integrations, not the config
    When the app makes 80 calls <with>
    Then 8 records come, and nobody confirmed their integration
    When the control plane answers
    Then 72 more records come, all of the app's integration

    Examples:
      | with                                            |
      | with 900 KiB of headers                         |
      | with a method of 900 KiB                        |
      | with a method of 900 KiB that the proxy refuses |

  @alone
  Scenario: A refused call that waits keeps only what its record has
    Given the control plane has the integrations, not the config
    When the app makes 200 calls of 900 KiB that the proxy refuses
    Then they hold less than 32 MiB while they wait
    When the control plane answers
    Then 200 records come, all of the app's integration
