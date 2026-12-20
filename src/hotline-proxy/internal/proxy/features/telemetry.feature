Feature: The proxy's own telemetry
  The proxy sends numbers about itself as OpenTelemetry metrics to the
  telemetry section only, never mixed with the records of vendor calls:
  calls in flight, how long calls take, failed TLS setups with apps, each
  exporter, config reloads, certificates and the Go runtime: 16 metrics
  (Peter, 2026-11-01). Standard names where OpenTelemetry has one,
  hotline. for our own. Every metric has a description and a unit that
  Grafana can chart; a 1 or 0 gauge has no unit, so its Prometheus name
  gets no _ratio ending. No number is
  split by integration, vendor, host, URL or route, so a proxy with a
  million integrations sends as few numbers as one with one (Peter,
  2026-10-31). Every metric can be turned off by name.

  Background:
    Given a fake OTLP receiver for the proxy's own telemetry

  Scenario: Own data goes only to the telemetry section
    When a call ends
    Then the telemetry receiver gets the metric http.server.request.duration
    And the telemetry receiver gets no log records
    And the product receiver gets no metric

  Scenario: The proxy's own numbers carry the namespace hotline
    Grafana Cloud keeps no instrumentation scope, so the namespace is how a
    query tells Hotline's metrics apart (Peter, 2026-12-19).
    When a call ends
    Then the telemetry receiver gets http.server.request.duration with service.namespace hotline in its resource

  Scenario: Calls in flight, by ingress only
    Given a vendor that keeps the call waiting
    When an app starts a forward proxy GET call over http
    Then http.server.active_requests is 1 for hotline.ingress forward_proxy
    And it has no label but hotline.ingress
    And once the call ends it is 0

  Scenario: The time each call takes, as the standard measures it
    When an app makes a forward proxy GET call over http and the vendor answers 200
    Then the telemetry receiver gets the histogram http.server.request.duration with unit s
    And its range limits are 0.005, 0.01, 0.025, 0.05, 0.075, 0.1, 0.25, 0.5, 0.75, 1, 2.5, 5, 7.5 and 10
    And it counts 1 call for http.response.status_code 200 and hotline.ingress forward_proxy
    And it has no label but http.response.status_code, error.type and hotline.ingress

  Scenario: A bucket keeps one of its calls as an example
    An exemplar is one call's trace id kept in the bucket the call fell
    in, so Grafana can open that call's trace from the chart. Each
    bucket keeps the latest call it got, and only a sampled trace can be
    one (Peter, 2026-12-08, Q31).
    When an app makes a forward proxy GET call over http and the vendor answers 200
    Then http.server.request.duration counts 1 call for http.response.status_code 200 and hotline.ingress forward_proxy
    And its bucket holds an exemplar with the call's trace id

  Scenario: A call the proxy fails names its error type
    Given the vendor's name does not resolve
    When an app makes a forward proxy GET call over http
    Then http.server.request.duration counts 1 call with error.type dns_error

  Scenario: The proxy's own time per call is not a metric
    Records and traces already carry it for every call (Peter, 2026-11-01).
    When an app makes a forward proxy GET call over http and the vendor answers 200
    Then the telemetry receiver gets the histogram http.server.request.duration
    And the telemetry receiver gets no metric hotline.proxy.overhead

  Scenario: The proxy's own numbers go out once a minute
    Unless telemetry.otlp.metricInterval says otherwise (Peter,
    2026-11-01): one data point a minute is what Grafana Cloud's standard
    pricing covers. The telemetry section gets only metrics, so a
    logInterval or traceInterval there is ignored with a warning.
    Given the telemetry section does not set metricInterval
    When a call ends
    Then the telemetry receiver gets no metric within a second
    And the telemetry receiver gets the metric http.server.request.duration once the proxy stops

  Scenario Outline: Settings of the products' exporters mean nothing for telemetry
    The telemetry section gets only the proxy's own metrics, so the
    settings of what a products' exporter gets are ignored with a warning.
    Given the telemetry section sets <setting>
    Then the proxy logs a warning naming telemetry.otlp.<setting>

    Examples:
      | setting             |
      | logInterval         |
      | traceInterval       |
      | signals             |
      | dropIdleSeriesAfter |
      | maxSeriesPerMetric  |

  Scenario: Sums are always running totals
    A send that fails then loses nothing: the next one makes up for it.
    The temporality setting is gone, and ignored with a warning (Peter,
    2026-12-20).
    Given the telemetry section sets temporality to delta
    When a call ends
    Then the telemetry sums are running totals
    And the proxy logs a warning naming telemetry.otlp.temporality

  Scenario Outline: The telemetry section speaks h2c when asked
    As an exporter does: with h2c true, a plain http:// endpoint gets
    HTTP/2 from the first byte (Peter, 2026-11-08).
    Given the telemetry receiver is plain and offers h2c
    And the telemetry section sets h2c to <h2c>
    When a call ends
    Then every request to the telemetry receiver came over <protocol>

    Examples:
      | h2c   | protocol |
      | true  | HTTP/2.0 |
      | false | HTTP/1.1 |

  Scenario Outline: Telemetry compression
    As an exporter does: gzip unless compression is none.
    Given the telemetry section <sets>
    When a call ends
    Then every request to the telemetry receiver is <encoding>

    Examples:
      | sets                     | encoding |
      | does not set compression | gzipped  |
      | sets compression to gzip | gzipped  |
      | sets compression to none | plain    |

  Scenario: The queue of each exporter
    When a call ends
    Then hotline.exporter.queue.size is sent for that exporter and hotline.signal record
    And hotline.exporter.queue.size is sent for that exporter and hotline.signal span
    And hotline.exporter.queue.oldest.age is sent for that exporter and hotline.signal record
    And the telemetry receiver gets no metric starting with otel.sdk.

  Scenario: The disk queue of each exporter
    Given the exporter keeps a disk queue
    When a call ends
    Then hotline.exporter.queue.disk.usage is sent for that exporter and hotline.signal record
    And hotline.exporter.queue.disk.usage is sent for that exporter and hotline.signal span
    And the telemetry receiver gets hotline.exporter.queue.disk.usage with unit "By" and a description

  Scenario: How long the oldest waiting record has waited
    Given the exporter keeps a disk queue, and its collector is busy
    When a call ends
    Then hotline.exporter.queue.oldest.age counts some for that exporter and hotline.signal record

  Scenario: Records sent fine are counted
    The 3 calls' records and the record of their vendor's certificate.
    When 3 calls end
    Then hotline.exporter.sent counts 4 for that exporter and hotline.signal record

  Scenario: Spans sent fine are counted
    Given a vendor reached over a new https connection
    When a call ends
    Then hotline.exporter.sent counts 14 for that exporter and hotline.signal span

  Scenario: Records lost in a refused send are counted
    The call's record and the record of its vendor's certificate.
    Given a product exporter over HTTP that refuses every log export with 400
    When a call ends
    Then hotline.exporter.dropped counts 2 for that exporter, hotline.signal record and hotline.drop.reason send_failed

  Scenario: An exporter that works shows as up
    When a call ends
    Then hotline.exporter.up is 1 for that exporter

  Scenario: An exporter that is down shows as down, and up again once it works
    Given a product exporter that is down
    When a call ends
    Then hotline.exporter.up turns 0 for that exporter
    When the exporter comes back and another call ends
    Then hotline.exporter.up turns 1 for that exporter

  Scenario: The config at start
    When the proxy starts
    Then hotline.config.reload_failed is 0
    And hotline.config.restart_needed is 0
    And the telemetry receiver gets no metric hotline.config.info
    And the telemetry receiver gets no metric hotline.config.reloads

  Scenario: A failed reload stays visible
    Given the proxy runs
    When the config file changes so that it is not valid YAML
    And the proxy checks its files
    Then hotline.config.reload_failed turns 1

  Scenario: A good reload after a failed one clears the failure
    Given the proxy runs
    And the config file changes so that it is not valid YAML
    And the proxy checks its files
    When the config file changes so that talon-shop-b also uses Talon.One
    And the proxy checks its files
    Then hotline.config.reload_failed turns 0

  Scenario: A change that needs a restart shows until the restart
    Given the proxy runs
    When the config file changes so that the records labels change
    And the proxy checks its files
    Then hotline.config.restart_needed turns 1

  Scenario: A change put back no longer needs a restart
    Given the proxy runs
    And the config file changes so that the records labels change
    And the proxy checks its files
    When the config file is put back as it was
    And the proxy checks its files
    Then hotline.config.restart_needed turns 0

  Scenario: The proxy's own certificate
    The expiry is a time in seconds since 1970, so an alert reads "expires
    within 7 days" and the number does not change every day.
    Given the proxy port takes TLS with a certificate that expires in 90 days
    When the proxy starts
    Then hotline.certificate.not_after is that certificate's expiry for hotline.certificate.use proxy.tls

  Scenario: A renewed certificate shows its new date
    Given the proxy port takes TLS with a certificate that expires in 90 days
    And the proxy runs
    When the cert and key files are replaced with a certificate that expires in 120 days
    And the proxy checks its files
    Then hotline.certificate.not_after turns to the new certificate's expiry for hotline.certificate.use proxy.tls

  Scenario: The CONNECT certificate authority
    Given CONNECT is an ingress with a certificate authority that expires in 200 days
    When the proxy starts
    Then hotline.certificate.not_after is that certificate authority's expiry for hotline.certificate.use proxy.connect

  Scenario: Each certificate is named by its listener and part
    Given a certificate authority named customer in certs
    And a proxy certificate for the name hotline-proxy from the test certificate authority
    And the certs are:
      """
      shop: { cert: ./ca/cert.pem, key: ./ca/key.pem }
      team: { cert: ./tls/cert.pem, key: ./tls/key.pem }
      """
    And the admin port has tls: { cert: team }
    And the listeners are:
      """
      apps:
        address: tcp://{apps}
        tls: { cert: shop, mode: sign }
      sidecar:
        address: tcp://{sidecar}
        transparent: { cert: shop }
      mac:
        address: unix://{dir}/mac.sock
        capture: { cert: shop }
      """
    When the proxy starts
    Then hotline.certificate.not_after is reported for apps.tls, sidecar.transparent, mac.capture and admin.tls

  Scenario Outline: Failed TLS setups with apps are counted
    Given the proxy port takes TLS
    When an app <does>
    Then hotline.app_tls.failures counts 1 with error.type <type> and hotline.ingress <ingress>

    Examples:
      | does                                                         | type                 | ingress |
      | that does not trust the proxy opens TLS                      | tls_untrusted_by_app | none    |
      | sends plain HTTP to the TLS port                             | plain_http           | none    |
      | that allows only TLS 1.1 opens TLS                           | tls_version          | none    |
      | that does not trust the certificate authority opens a tunnel | tls_untrusted_by_app | connect |

  Scenario: The Go runtime, five numbers
    go.memory.limit is the fifth, sent only when a memory limit is set
    with GOMEMLIMIT. go.memory.allocated, the memory handed out since the
    start, is there for the load test (Peter, 2026-11-02).
    When the proxy starts
    Then the telemetry receiver gets the metrics go.memory.used and go.goroutine.count
    And the telemetry receiver gets the metric go.memory.gc.goal
    And the telemetry receiver gets the metric go.memory.allocated
    And the telemetry receiver gets no metric go.memory.allocations
    And the telemetry receiver gets no metric go.processor.limit
    And the telemetry receiver gets no metric go.config.gogc

  Scenario Outline: Each metric has its unit and a description
    A 1 or 0 gauge has no unit, so Prometheus adds no _ratio to its name
    (Peter, 2026-11-01).
    Given the proxy port takes TLS
    When a call ends
    Then the telemetry receiver gets <name> with unit "<unit>" and a description

    Examples:
      | name                              | unit        |
      | http.server.active_requests       | {request}   |
      | http.server.request.duration      | s           |
      | hotline.exporter.up               |             |
      | hotline.exporter.queue.size       | {item}      |
      | hotline.exporter.queue.oldest.age | s           |
      | hotline.exporter.sent             | {item}      |
      | hotline.config.reload_failed      |             |
      | hotline.config.restart_needed     |             |
      | hotline.certificate.not_after     | s           |
      | go.memory.used                    | By          |
      | go.goroutine.count                | {goroutine} |
      | go.memory.allocated               | By          |

  Scenario: Failed TLS setups have their unit and a description
    Given the proxy port takes TLS
    When an app sends plain HTTP to the TLS port
    Then the telemetry receiver gets hotline.app_tls.failures with unit "{connection}" and a description

  Scenario: Dropped items have their unit and a description
    Given a product exporter over HTTP that refuses every log export with 400
    When a call ends
    Then the telemetry receiver gets hotline.exporter.dropped with unit "{item}" and a description

  Scenario: One metric turned off
    Given the telemetry section turns off http.server.request.duration
    When a call ends
    Then the telemetry receiver gets the metric hotline.exporter.up
    And the telemetry receiver gets no metric http.server.request.duration

  Scenario: A group of metrics turned off with a star
    Given the telemetry section turns off go.*
    When the proxy starts
    Then the telemetry receiver gets no metric starting with go.
    And the telemetry receiver gets the metric hotline.exporter.up

  Scenario: A name that matches none of the proxy's metrics is a warning
    Given the telemetry section turns off hotline.exporter.upp
    When the proxy starts
    Then the proxy logs a warning naming hotline.exporter.upp
    And the proxy runs

  Scenario: Without a telemetry section nothing of the proxy's own is sent
    Given a config with no telemetry section
    When a call ends
    Then the proxy logs a warning that its own telemetry is not sent
    And the product receiver gets no metric

  Rule: The telemetry section changes on a reload
    One set of numbers is measured for the proxy's whole life, and only
    where it goes changes, so a counter keeps its total across a reload
    (Peter, 2026-12-20, Q18). The place the numbers went before gets them
    up to the reload.

    Scenario: A reload sends the numbers to a new receiver
      Given the proxy runs
      When the config file changes so that the telemetry section goes to another receiver
      And the proxy checks its files
      Then http.server.request.duration counts 1 call for http.response.status_code 200 and hotline.ingress forward_proxy
      And the old telemetry receiver gets no more sends

    Scenario: The old receiver gets the numbers up to the reload
      Given the telemetry section does not set metricInterval
      And the proxy runs
      When the config file changes so that the telemetry section goes to another receiver
      And the proxy checks its files
      Then the old telemetry receiver got http.server.request.duration counting 1 call

    Scenario: A reload turns off a metric
      Given the proxy runs
      When the config file changes so that the telemetry section turns off go.*
      And the proxy checks its files
      Then the telemetry sends soon leave out every metric starting with go.
      And the proxy does not log that a change needs a restart

    Scenario: A reload changes how often the numbers go out
      Given the telemetry section does not set metricInterval
      And the proxy runs
      When the config file changes so that the telemetry section sends every 20ms
      And the proxy checks its files
      Then the telemetry receiver soon gets several sends a second

    Scenario: A reload changes the resource of the numbers
      Given the proxy runs
      When the config file changes so that the telemetry resource gains deployment.environment.name staging
      And the proxy checks its files
      Then the telemetry sends soon carry deployment.environment.name staging in their resource

    Scenario: A telemetry section added on a reload gets the totals since the start
      Without a telemetry section the numbers are still measured.
      Given a config with no telemetry section
      When a call ends
      And the config file changes so that a telemetry section is added
      And the proxy checks its files
      Then http.server.request.duration counts 1 call for http.response.status_code 200 and hotline.ingress forward_proxy

    Scenario: A telemetry section removed on a reload stops the sends
      Given the proxy runs
      When the config file changes so that the telemetry section is removed
      And the proxy checks its files
      Then the telemetry receiver soon gets no more sends
