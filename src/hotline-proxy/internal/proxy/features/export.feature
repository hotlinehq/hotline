Feature: Sending OpenTelemetry data
  Records and spans go out over OTLP. Standard names come from the
  semconv Go package; Hotline-only fields use the hotline. prefix.
  Tests use a fake OTLP receiver running locally.

  Background:
    Given a fake OTLP receiver

  Scenario: Resource on every signal
    When the proxy sends any signal
    Then its resource has service.name hotline-proxy, service.version and service.instance.id

  Scenario: Labels from the config
    The records section's transform steps run on every record before its
    hash. A labels step sets resource labels, to say where the proxy runs.
    A value is written out, or read from { env: NAME } or { file: path }.
    service.name and service.instance.id may be changed; service.version is
    always the proxy's own (Peter, 2026-10-30).
    Given the records transform labels service.name invoices-proxy, service.instance.id from the env POD_NAME and deployment.environment.name from the file env-name
    When the proxy sends any signal
    Then its resource has service.name invoices-proxy, service.instance.id from POD_NAME and deployment.environment.name from the file
    And service.version is still the proxy's own

  Scenario: Every exporter gets the same labels, and the record's hash covers them
    Labels are no longer set per exporter: the hash covers the resource,
    so every copy of a record must carry the same one (Peter, 2026-11-25).
    Given two OTLP exporters and a file exporter
    And the records transform labels deployment.environment.name staging
    When a call ends
    Then both exporters get deployment.environment.name staging
    And the file line has the same resource
    And the file line has the same log.record.uid
    And the hash checks out when rebuilt from the record alone

  Scenario: A later labels step wins
    Given the records transform labels deployment.environment.name staging, then deployment.environment.name production
    When a call ends
    Then its resource has deployment.environment.name production

  Scenario: One log record per call
    When a call ends
    Then the receiver gets one OTLP log record with all of the record's attributes
    And standard names come from the semconv constants, such as http.request.method and url.full
    And every other field has the exact hotline. name from the spec
    And numbers are numbers, true and false are booleans and header values are lists of strings

  Scenario: No metrics go to exporters
    Exporters get records and spans only. The control plane works out
    counts and latencies from the records (Peter, 2026-11-21).
    When calls end
    Then the receiver gets nothing on /v1/metrics

  Scenario: Metric settings on an exporter are ignored
    metricInterval and temporality were the settings of the counter
    exporters once got. They mean nothing there now, so they are ignored,
    with no error and no warning (Peter, 2026-11-21).
    Given an exporter that sets metricInterval to 0s and temporality to weekly
    When a call ends
    Then the receiver gets the record
    And the proxy logs no warning about metricInterval or temporality

  Scenario: How often each exporter sends, by default
    Records and spans go out every 15 seconds, or sooner once 512 are
    waiting (Peter, 2026-11-01).
    Given an exporter that sets no intervals
    When a call ends
    Then nothing arrives within a second
    And the record and its spans arrive when the proxy stops

  Scenario Outline: Each signal has its own interval
    Given an exporter that sets <setting> to 1h
    When a call ends
    Then no <signal> arrives within a second, but the others do
    And the <signal> arrives when the proxy stops

    Examples:
      | setting        | signal |
      | logInterval    | record |
      | traceInterval  | span   |

  Scenario: Several exporters get the same data
    Given two exporters
    When a call ends
    Then both get the same record and spans

  Scenario: One exporter down
    Given two exporters, one of them down
    When calls end
    Then the other keeps receiving

  Scenario: Default queue size
    Given an exporter with no queue size set
    When the proxy starts
    Then its queue holds 10 000 records

  Scenario: A busy collector never loses a batch
    A batch the collector is too busy for, or that cannot reach it, stays
    first in line and is tried again, for as long as it takes. Only a
    refusal for good drops it (Peter, 2026-11-27).
    Given a receiver that answers the first 2 log sends with 503, each longer than a send may take
    When a call ends
    Then the record arrives on the third send
    And the proxy logs no warning about dropped records

  Scenario: Flushing on shutdown
    Given records waiting in the queue
    When the proxy shuts down
    Then they are sent first, within a time limit
