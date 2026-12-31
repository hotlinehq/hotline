Feature: Call metrics
  Every OTLP exporter gets two metrics of the calls, over /v1/metrics,
  unless its signals leave metrics out (Peter, 2026-12-19). Both follow
  the OpenTelemetry names: http.client.requests counts the calls, and
  http.client.request.duration is an exponential histogram of how long
  they took, in seconds. Requirements:
  control-plane/proxy-call-metrics/requirements.md in the project files.

  Background:
    Given a fake OTLP receiver
    And the exporter gets every signal

  Scenario: A call is counted with its integration, host, route, method and status
    When a call ends
    Then the receiver gets http.client.requests 1 with the record's hotline.integration.id, server.address, url.template, http.request.method, http.response.status_code and tls.curve
    And the count has the unit {request} and no error.type

  Scenario: A failed call's count has its error.type
    error.type is only on a failed call, as the convention says.
    When an app sends "GET /v2/x" over HTTP/1.0 with no Host header
    Then the receiver gets http.client.requests 1 with the record's hotline.integration.id, http.request.method, http.response.status_code and error.type

  Scenario: A minimal record is counted with its host and no route
    Given a not-passed call with the built-in settings
    When an app sends "GET /a" with "Host: api.x.com"
    Then the receiver gets http.client.requests 1 with the record's hotline.integration.state, server.address, http.request.method, http.response.status_code and tls.curve

  Scenario: A call over TLS is counted with both key exchanges
    So the control plane can count who falls back to P-384, per
    integration and vendor (Peter, 2026-12-31).
    Given a proxy certificate for the name hotline-proxy from the test certificate authority
    And a config file whose tls part points to its cert and key files
    And an app that trusts the test certificate authority
    When the app sends its call over TLS to the proxy
    Then the receiver gets http.client.requests 1 with the record's hotline.integration.id, server.address, url.template, http.request.method, http.response.status_code, tls.curve and hotline.app_tls.curve

  Scenario: The duration is an exponential histogram in seconds
    The histogram has no status and no error.type, and has the ingress,
    so a chart of one proxy's slowest calls has a line per ingress
    (Peter, 2026-12-27).
    When a call ends
    Then the receiver gets http.client.request.duration with the record's hotline.integration.id, server.address, url.template, http.request.method and hotline.ingress
    And the duration is an exponential histogram in s of 1 call, whose sum is the record's hotline.timing.total_us in seconds
    And the duration holds the call's trace id and span id as an exemplar

  Scenario: Every exporter sends running totals once a minute
    Given the fake clock
    When a call ends and is counted
    And a minute passes
    And a call ends and is counted
    And a minute passes
    Then the receiver got http.client.requests 1, then 2, both counted from the same start

  Scenario: With temporality delta, each send holds only its own minute
    Given the fake clock
    And the exporter sets temporality to delta
    When a call ends and is counted
    And a minute passes
    And a call ends and is counted
    And a minute passes
    Then the receiver got http.client.requests 1, then 1, the second counted from the first send

  Scenario: A series with no call for a while is forgotten
    A call after that starts it again at 0, with a new start (Peter,
    2026-12-19, Q12).
    Given the fake clock
    And the exporter sets dropIdleSeriesAfter to 3m
    When a call ends and is counted
    And 4 minutes pass, one at a time
    Then the receiver got http.client.requests 2 times
    When a call ends and is counted
    And a minute passes
    Then the last http.client.requests is 1, counted from a later start

  Scenario: Past maxSeriesPerMetric, new series share one overflow series
    Every call is still counted (Peter, 2026-12-19, Q13).
    Given the exporter sets maxSeriesPerMetric to 2
    When calls end with the methods GET, POST and PATCH
    Then http.client.requests has 1 for GET and 2 with otel.metric.overflow true

  Scenario: An exporter's signals pick what it gets
    Without logs and traces, an exporter keeps no disk queue, as metrics are
    not queued.
    Given a second exporter
    And the first exporter sets signals to [logs]
    And the second exporter sets signals to [metrics], with no disk queue
    When a call ends
    Then the first receiver gets the record, no spans and no metrics
    And the second receiver gets the call metrics, no record and no spans

  Scenario: The call metrics' resource is the records'
    When a call ends
    Then the call metrics come with the record's resource, service.namespace hotline among it
