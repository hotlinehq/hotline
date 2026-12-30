Feature: The proxy's own telemetry
  The proxy sends numbers about itself as OpenTelemetry metrics to the
  telemetry section only, never mixed with the records of vendor calls:
  calls in flight, how long calls take, failed TLS setups with apps, each
  exporter, certificates and the Go runtime (Peter, 2026-11-01,
  2026-12-27). Standard names where OpenTelemetry has one,
  hotline. for our own. Every metric has a description and a unit that
  Grafana can chart. No number is
  split by integration, vendor, host, URL or route, so a proxy with a
  million integrations sends as few numbers as one with one (Peter,
  2026-10-31). Every metric can be turned off by name.

  Background:
    Given a fake OTLP receiver for the proxy's own telemetry

  Scenario: Own data goes only to the telemetry section
    When a call ends
    Then the telemetry receiver gets the metric http.server.active_requests
    And the telemetry receiver gets no log records
    And the product receiver gets no metric

  Scenario: The proxy's own numbers carry the namespace hotline
    Grafana Cloud keeps no instrumentation scope, so the namespace is how a
    query tells Hotline's metrics apart (Peter, 2026-12-19).
    When a call ends
    Then the telemetry receiver gets http.server.active_requests with service.namespace hotline in its resource

  Scenario: Calls in flight, by ingress only
    Given a vendor that keeps the call waiting
    When an app starts a forward proxy GET call over http
    Then http.server.active_requests is 1 for hotline.ingress forward_proxy
    And it has no label but hotline.ingress
    And once the call ends it is 0

  Scenario: The proxy's own time per call is not a metric
    Records and traces already carry it for every call (Peter, 2026-11-01).
    When an app makes a forward proxy GET call over http and the vendor answers 200
    Then the telemetry receiver gets no metric hotline.proxy.overhead

  Scenario: The proxy's own numbers go out once a minute
    Unless telemetry.otlp.metricInterval says otherwise (Peter,
    2026-11-01): one data point a minute is what Grafana Cloud's standard
    pricing covers. The telemetry section gets only metrics, so a
    logInterval or traceInterval there is ignored with a warning.
    Given the telemetry section does not set metricInterval
    When a call ends
    Then the telemetry receiver gets no metric within a second
    And the telemetry receiver gets the metric http.server.active_requests once the proxy stops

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

  Scenario: No number about the config is sent
    A failed reload is a warning in the log, and the proxy tells the
    control plane over OpAMP with the reason (Peter, 2026-12-27).
    When the proxy starts
    Then the telemetry receiver gets no metric starting with hotline.config.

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

  Scenario: The processor time the proxy used
    process.cpu.time, as the standard names it: the seconds the processor
    spent on the proxy since it started, in user code and in the system. The
    proxy details chart reads it as a rate, the share of a processor in use
    (Peter, 2026-12-27, proxy health Q83).
    Given the system says the proxy used 1.5 seconds in its own code and 0.25 seconds in the system
    When the proxy starts
    Then process.cpu.time is 1.5 for cpu.mode user
    And process.cpu.time is 0.25 for cpu.mode system
    And it has no label but cpu.mode

  Scenario: The processor time can be turned off
    Given the telemetry section turns off process.cpu.time
    When the proxy starts
    Then the telemetry receiver gets no metric process.cpu.time
    And the proxy logs no warning naming process.cpu.time

  Scenario Outline: Each metric has its unit and a description
    Given the proxy port takes TLS
    When a call ends
    Then the telemetry receiver gets <name> with unit "<unit>" and a description

    Examples:
      | name                              | unit        |
      | http.server.active_requests       | {request}   |
      | hotline.exporter.queue.size       | {item}      |
      | hotline.exporter.queue.oldest.age | s           |
      | hotline.exporter.sent             | {item}      |
      | hotline.certificate.not_after     | s           |
      | go.memory.used                    | By          |
      | go.goroutine.count                | {goroutine} |
      | go.memory.allocated               | By          |
      | process.cpu.time                  | s           |

  Scenario: Failed TLS setups have their unit and a description
    Given the proxy port takes TLS
    When an app sends plain HTTP to the TLS port
    Then the telemetry receiver gets hotline.app_tls.failures with unit "{connection}" and a description

  Scenario: Dropped items have their unit and a description
    Given a product exporter over HTTP that refuses every log export with 400
    When a call ends
    Then the telemetry receiver gets hotline.exporter.dropped with unit "{item}" and a description

  Scenario: One metric turned off
    Given the telemetry section turns off http.server.active_requests
    When a call ends
    Then the telemetry receiver gets the metric hotline.spec_check.queue.size
    And the telemetry receiver gets no metric http.server.active_requests

  Scenario: A group of metrics turned off with a star
    Given the telemetry section turns off go.*
    When the proxy starts
    Then the telemetry receiver gets no metric starting with go.
    And the telemetry receiver gets the metric hotline.spec_check.queue.size

  Scenario Outline: Each metric the proxy sends about itself can be turned off by its name
    The control plane refuses to turn off one its proxy details read, so a
    name the proxy does not know would let that rule miss it (2026-12-29).
    Given the telemetry section turns off <metric>
    When the proxy starts
    Then the telemetry receiver gets no metric <metric>
    And the proxy logs no warning naming <metric>

    Examples:
      | metric                                |
      | hotline.spec_check.dropped            |
      | hotline.spec_check.queue.memory.usage |
      | hotline.panics.caught                 |
      | hotline.integration.waiting           |
      | hotline.integration.unknown           |
      | hotline.integration.not_confirmed     |

  Scenario: The size of the spec check queue can be turned off by its name
    The receiver checks its other metrics once this one has come, so only
    the warning is checked here.
    Given the telemetry section turns off hotline.spec_check.queue.size
    When the proxy starts
    Then the proxy logs no warning naming hotline.spec_check.queue.size

  Scenario: A name that matches none of the proxy's metrics is a warning
    Given the telemetry section turns off hotline.spec_check.queue.siez
    When the proxy starts
    Then the proxy logs a warning naming hotline.spec_check.queue.siez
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
      Then the telemetry receiver gets the metric http.server.active_requests
      And the old telemetry receiver gets no more sends

    Scenario: The old receiver gets the numbers up to the reload
      Given the telemetry section does not set metricInterval
      And the proxy runs
      When the config file changes so that the telemetry section goes to another receiver
      And the proxy checks its files
      Then the old telemetry receiver got the metric http.server.active_requests

    Scenario: A reload turns off a metric
      Given the proxy runs
      When the config file changes so that the telemetry section turns off go.*
      And the proxy checks its files
      Then the telemetry sends soon leave out every metric starting with go.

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

    Scenario: A telemetry section added on a reload keeps counting from the start
      Without a telemetry section the numbers are still measured.
      Given a config with no telemetry section
      And a vendor that keeps the call waiting
      When an app starts a forward proxy GET call over http
      And the config file changes so that a telemetry section is added
      And the proxy checks its files
      Then http.server.active_requests is 1 for hotline.ingress forward_proxy
      And once the call ends it is 0

    Scenario: A telemetry section removed on a reload stops the sends
      Given the proxy runs
      When the config file changes so that the telemetry section is removed
      And the proxy checks its files
      Then the telemetry receiver soon gets no more sends
