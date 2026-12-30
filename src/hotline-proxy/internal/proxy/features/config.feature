# Answers to the open questions are in docs/proxy-slice-1.md.
Feature: Loading the config file
  The proxy reads one YAML file, hotline-proxy.yaml, at start and again on
  every reload (see reload.feature).

  Scenario: A valid config is read in full
    Given a valid config file
    When the proxy loads it
    Then the proxy listen address is read
    And every OTLP exporter is read with its endpoint
    And every api is read with its hosts and the spec it points to
    And every integration is read with the apis it names
    And spec files are found relative to the folder of the config file

  Scenario: The config's file name and fingerprint go into every record
    The label is the config file's name, without its folder, a + and a
    fingerprint: the first 12 hex characters of a SHA-256 of the config,
    specs and overlays (Peter, 2026-10-31). The fingerprint changes with
    every edit and the name says which config it is, so the config has no
    version field of its own (Peter, 2026-11-01).
    Given a valid config file named hotline-proxy.aws-shop.yaml
    When the proxy loads it
    Then every record carries hotline.config.version hotline-proxy.aws-shop.yaml and a fingerprint

  Scenario: The full example loads
    Given the full example config from proxy-example
    When the proxy loads it
    Then it loads together with both of its specs

  Scenario Outline: Api defaults
    Given an api that <sets>
    When the proxy loads the config
    Then <result>

    Examples:
      | sets                            | result                                       |
      | does not set tlsOrigination     | TLS origination is on                        |
      | sets tlsOrigination to false    | TLS origination is off                       |
      | does not set vendorTimeout      | the proxy waits 60 seconds for the vendor    |
      | sets vendorTimeout to 10s       | the proxy waits 10 seconds for the vendor    |

  Scenario: One api with several hosts
    Given an api that lists the hosts api.talon.one and eu.api.talon.one
    When the proxy loads the config
    Then calls to either host use that api

  Scenario: Hosts match in any case
    Given an api that lists the host API.Talon.One
    When a call goes to api.talon.one
    Then that api is used

  Scenario: Integrations share an api by name
    Each vendor api is written once in the apis section, and integrations
    name the apis they use (Peter, 2026-10-29).
    Given the api talon-one with the host api.talon.one and the Talon.One spec
    And the integrations talon-shop-a and talon-shop-b both naming talon-one
    When either integration calls api.talon.one
    Then both calls use the Talon.One spec

  Scenario: Hundreds of integrations share one api
    A spec is read once and shared by every integration that names its api.
    Given 300 integrations that all name the api talon-one
    When the proxy loads the config
    Then calls from the first and the last of them use the Talon.One spec

  Scenario: An integration may change only vendorTimeout
    Given the api talon-one with vendorTimeout 10s
    And talon-shop-a naming talon-one as it is
    And talon-shop-b naming talon-one with vendorTimeout 5s
    Then calls from talon-shop-a wait 10 seconds for the vendor
    And calls from talon-shop-b wait 5 seconds for the vendor

  Scenario: Built-in not-passed settings
    Given a config file with no not-passed entry
    When the proxy loads it
    Then not-passed calls use TLS origination and may go to any host

  Scenario: A not-passed entry overrides the built-in settings
    Given a config file with a not-passed entry that sets tlsOrigination to false
    When the proxy loads it
    Then not-passed calls use no TLS origination

  Scenario: The same host in two apis of different integrations
    Given two integrations that each name an api for api.talon.one, each with its own spec
    When the proxy loads the config
    Then both are accepted

  Scenario: A config with no integrations
    Given a config file with exporters but no integrations
    When the proxy loads it
    Then it is accepted and every call uses the not-passed settings

  Scenario: A config with no listeners makes the proxy idle
    The proxy runs and takes no calls, until a config with listeners
    comes. It has nothing to send, so it needs no exporters either
    (Peter, 2026-12-22). It says so with "listeners: {}": a section that
    is missing is more likely misspelt, or in a file still being written.

    Given a config file with "listeners: {}" and no exporters
    When the proxy loads it
    Then the proxy starts and logs a warning naming there are no listeners, so the proxy takes no calls

  Scenario Outline: Broken configs are refused
    Given a config file where <problem>
    When the proxy loads it
    Then the config is refused with a message naming the problem

    Examples:
      | problem                                              |
      | the file does not exist                              |
      | the file is not valid YAML                           |
      | the file is empty                                    |
      | the listeners section is missing                     |
      | the listeners section has nothing after its name     |
      | the only listeners are in the old listen section     |
      | an integration has no id                             |
      | there are no exporters                               |
      | an exporter's endpoint is not a valid address        |
      | an exporter's queueSize is zero                      |
      | an exporter has no disk queue                        |
      | an exporter sets queueFolder without queueDisk       |
      | an exporter sets queueDisk without queueFolder       |
      | an exporter's queueDisk is under 64MiB               |
      | an exporter's queueFolder cannot be written to       |
      | two exporters share one queueFolder                  |
      | the telemetry section sets queueFolder               |
      | the ledger's maxRecords is zero                      |
      | the telemetry section's metricInterval is zero       |
      | an exporter's logInterval is not a duration          |
      | an exporter's traceInterval is negative              |
      | an exporter's signals names spans                    |
      | an exporter's signals list is empty                  |
      | an exporter's metricInterval is zero                 |
      | an exporter's temporality is neither cumulative nor delta |
      | an exporter's dropIdleSeriesAfter is not longer than its metricInterval |
      | an exporter's maxSeriesPerMetric is zero             |
      | an exporter's endpoint has no http:// or https://    |
      | an exporter's endpoint has a query                   |
      | an exporter's endpoint has a user name in it         |
      | an exporter sets tls on a plain http:// endpoint     |
      | an exporter sets tls.cert without tls.key            |
      | an exporter's tls.ca file does not exist             |
      | an exporter's tls.ca file holds no certificate       |
      | an exporter's tls.cert file does not exist           |
      | an exporter's header is neither a value, a file nor an env |
      | an exporter's header secret file does not exist      |
      | an exporter's header environment variable is not set |
      | an exporter's compression is neither gzip nor none   |
      | an exporter sets h2c on an https:// endpoint         |
      | an exporter's h2c is neither true nor false          |
      | an exporter sets a resource                          |
      | a records labels step sets service.version           |
      | a records labels step sets service.namespace         |
      | a records labels step has the name "my label"        |
      | a records labels environment variable is not set     |
      | a records transform step is not labels               |
      | a records labels step is not a map                   |
      | the telemetry section's resource sets service.version |
      | the telemetry section's resource sets service.namespace |
      | two integrations have the same ID                    |
      | one integration names two apis with the same host    |
      | an integration names an api that is not in apis      |
      | an integration names an api with a list, not a name  |
      | an api has no spec                                   |
      | an api points to a spec file that does not exist     |
      | a spec is not YAML                                   |
      | a spec is Swagger 2.0, with no openapi line          |
      | a spec is OpenAPI 3.0                                |
      | a spec is OpenAPI 3.1                                |
      | a spec is OpenAPI 3.20                               |
      | a schema in a spec has the type integr               |
      | a $ref in a spec points nowhere                      |
      | a $ref in a spec points to another file              |
      | a vendorTimeout is zero                              |
      | a vendorTimeout is negative                          |
      | a vendorTimeout is not a duration                    |
      | an x-hotline-redact mark is not true or false        |
      | an integration's traceFormat is zipkin               |
      | an integration's traceFormat is empty                |

  Scenario Outline: Settings the proxy does not use start with a warning
    The proxy starts anyway, so a typo never stops traffic, but each one is
    named in a warning log line (Peter, 2026-10-28).
    Given a config file where <problem>
    When the proxy loads it
    Then the proxy starts and logs a warning naming <name>

    Examples:
      | problem                                               | name          |
      | the not-passed entry has an apis list                 | apis          |
      | a field name has a typo, such as tlsOrigintion        | tlsOrigintion |
      | an integration changes tlsOrigination of an api it names | tlsOrigination |
      | there is no admin address                             | admin         |
      | the config still has a listen section                 | listen        |
      | the config still has an issuers section               | issuers       |
      | the telemetry section still has pprof turned on       | telemetry.pprof |
      | the config still has a version field                  | version       |
      | an exporter still sets protocol                       | protocol      |
      | an exporter without metrics sets temporality          | temporality   |

  Scenario: A busy listen address
    Given another program listens on the proxy address
    When the proxy loads the config
    Then the proxy does not start, and says the address is in use

  Scenario: A busy admin address
    Given another program listens on the admin address
    When the proxy loads the config
    Then the proxy does not start, and says the address is in use

  Scenario: Every problem is listed
    Given a config file with three problems
    When the proxy loads it
    Then all three problems are listed, not only the first one

  Scenario: No secret in error messages
    Given a broken config file with an exporter token read from a file
    When the proxy reports the problem
    Then the message holds no secret value
