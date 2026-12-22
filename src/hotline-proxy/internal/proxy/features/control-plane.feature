@e2e
Feature: The config from the control plane
  In place of --config, the proxy can get its config from Hotline's
  control plane over OpAMP, OpenTelemetry's protocol between a central
  server and the programs it manages (Peter, 2026-12-20). The proxy sends
  its --opamp-tag tags, the control plane picks a config by them and sends
  it with its specs and overlays, each named by the path the config uses,
  and the proxy replies whether it applied it. The token is read from an
  environment variable or a file, again for each connection, and sent as
  a bearer token. No secret travels in an OpAMP message: a config holds
  only references to them, read on the proxy's machine. The proxy speaks
  WebSocket, and falls back to plain HTTP, asking every 5 seconds, when
  WebSocket is refused. At start it waits up to --opamp-start-timeout, 30
  seconds unless set, then exits; a running proxy keeps its config when
  the control plane goes away.

  Background:
    Given the control plane holds the config of integration test-shop for the test vendor

  Scenario: The proxy starts on the config the control plane sends for its tags
    When hotline-proxy runs with the control plane at ws and "--opamp-tag zone=eu"
    Then the control plane sees the tag zone=eu
    And the control plane is told the config is applied, with the hotline.config.version the proxy logged

  Scenario: The proxy sends its token as a bearer token
    Given the token file holds first-token
    When hotline-proxy runs with the control plane at ws and "--opamp-token-file token"
    Then the control plane got the bearer token first-token

  Scenario: A new config from the control plane is used at once
    When hotline-proxy runs with the control plane at ws and ""
    And the control plane sends a config with integration other-shop too
    Then the control plane is told the new config is applied, with another hotline.config.version

  Scenario: The proxy goes on without the control plane, and takes a new config once it is back
    # The control plane is no part of a call, and must not become one (Peter, 2026-12-22).
    When hotline-proxy runs with the control plane at ws and ""
    Then the control plane is told the config is applied, with the hotline.config.version the proxy logged
    When the control plane goes away
    Then a new call through the proxy reaches the test vendor
    And the proxy is ready
    When the control plane comes back with a config with integration other-shop too
    Then the control plane is told the new config is applied, with another hotline.config.version
    And a new call through the proxy reaches the test vendor

  Scenario: A proxy waits idle until the control plane has a config with listeners for it
    Given the control plane holds a config with no listeners
    When hotline-proxy runs idle with the control plane at ws
    Then the control plane is told the config is applied, with the hotline.config.version the proxy logged
    And GET /readyz on the admin port answers 503
    When the control plane sends the config of integration test-shop for the test vendor
    Then the control plane is told the new config is applied, with another hotline.config.version
    And GET /readyz on the admin port answers 200
    And a new call through the proxy reaches the test vendor

  Scenario Outline: A broken config from the control plane is refused, and the old one stays
    When hotline-proxy runs with the control plane at ws and ""
    And the control plane sends a config <broken>
    Then the control plane is told the config failed, naming "<problem>"
    And the proxy is ready

    Examples:
      | broken                           | problem                     |
      | that is not valid YAML           | not valid YAML              |
      | whose spec is not valid          | test-vendor.yaml            |
      | with no file for the role config | no file has the role config |

  Scenario Outline: A broken first config is refused, and with no other the proxy gives up
    Given the control plane holds a config <broken>
    When hotline-proxy is run with the control plane at ws and "--opamp-start-timeout 2s"
    Then it exits with code 1
    And the control plane is told the config failed, naming "<problem>"

    Examples:
      | broken                           | problem                     |
      | that is not valid YAML           | not valid YAML              |
      | with no file for the role config | no file has the role config |

  Scenario: The proxy reads its token from an environment variable
    Given the environment variable OPAMP_TOKEN holds second-token
    When hotline-proxy runs with the control plane at ws and "--opamp-token-env OPAMP_TOKEN"
    Then the control plane got the bearer token second-token

  Scenario: A token variable that is not set is named in a warning, and the proxy connects without it
    When hotline-proxy runs with the control plane at ws and "--opamp-token-env HOTLINE_NO_SUCH_TOKEN"
    Then standard error says "HOTLINE_NO_SUCH_TOKEN" within 5 seconds
    And the control plane is told the config is applied, with the hotline.config.version the proxy logged

  Scenario: A HUP signal loads the config the control plane sent again
    When hotline-proxy runs with the control plane at ws and ""
    And the program gets SIGHUP
    Then standard error says "config reloaded" within 5 seconds

  Scenario: Over plain HTTP the proxy asks for its config
    When hotline-proxy runs with the control plane at http and ""
    Then the control plane is told the config is applied, with the hotline.config.version the proxy logged

  Scenario: The proxy falls back to plain HTTP when WebSocket is refused
    Given the control plane does not take WebSocket
    When hotline-proxy runs with the control plane at ws and ""
    Then the control plane is told the config is applied, with the hotline.config.version the proxy logged

  Scenario: A broken file on the proxy's own disk shows in the health report
    The control plane's config was fine, so its status stays applied.

    Given the control plane holds the config of integration test-shop for the test vendor with TLS on the proxy port
    When hotline-proxy runs with the control plane at ws and ""
    And the proxy's certificate file is broken
    Then the control plane is told the proxy is unhealthy, naming "cert.pem"
    And the control plane is told the config is applied, with the hotline.config.version the proxy logged

  Scenario: With no config from the control plane, the proxy gives up
    Given the control plane holds no config
    When hotline-proxy is run with the control plane at ws and "--opamp-start-timeout 1s"
    Then it exits with code 1
    And standard error says "no config from the OpAMP server within 1s"

  Scenario Outline: A wrong control plane setting stops the proxy at start
    When hotline-proxy is run with "run <arguments>"
    Then it exits with code 1
    And standard error says "<message>"

    Examples:
      | arguments                                                         | message                                 |
      | --opamp-server ftp://localhost:1                                  | must start with ws://, wss://, http://  |
      | --opamp-server ws://localhost:1 --opamp-trust-file missing.pem    | OpAMP trust file refused                |
