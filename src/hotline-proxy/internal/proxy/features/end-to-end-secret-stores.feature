@e2e
Feature: The running program and its secret stores
  A proxy that needs a secret store to start waits for it: it is alive, so
  Kubernetes leaves it running, but not ready, so no calls are sent to it
  (Peter, 2027-01-01). One that runs keeps what it read and goes on.

  Background:
    Given an OpenBao that keeps the token first-token for the exporter

  Scenario: The program waits for a store that is down, and starts once it is back
    Given that OpenBao is down
    When the hotline-proxy program is started with integration test-shop for the test vendor
    Then within 5 seconds standard error says "waiting for a secret store before the proxy starts"
    And the waiting proxy is alive but not ready on the admin port
    When that OpenBao is back
    Then within 20 seconds standard error says "hotline proxy started"
    And a new call through the proxy reaches the test vendor
    And the receiver is sent the Authorization first-token

  Scenario: A program that waits for a store stops when told to
    Given that OpenBao is down
    When the hotline-proxy program is started with integration test-shop for the test vendor
    Then within 5 seconds standard error says "waiting for a secret store before the proxy starts"
    When the program gets SIGTERM
    Then it exits with code 0

  Scenario: validate reads the secrets too
    When hotline-proxy validates the config with the OpenBao
    Then it exits with code 0
    And standard error says "config is valid"

  Scenario: validate says that a store is down
    Given that OpenBao is down
    When hotline-proxy validates the config with the OpenBao
    Then it exits with code 1
    And standard error says "the secret store cannot be reached: main"

  Scenario: A config from the control plane that needs a store that is down is used once it is back
    Given the control plane holds the config of integration test-shop for the test vendor
    When hotline-proxy runs with the control plane at ws and ""
    And that OpenBao is down
    And the control plane sends a config with a second secret in the OpenBao
    Then the control plane is told the config failed, naming "the secret store cannot be reached"
    When that OpenBao is back
    Then within 20 seconds standard error says "the secret store answers again"
    And the control plane is told the new config is applied, with another hotline.config.version

  Scenario: A HUP signal meanwhile does not make the program forget the config that waits
    Given the control plane holds the config of integration test-shop for the test vendor
    When hotline-proxy runs with the control plane at ws and ""
    And that OpenBao is down
    And the control plane sends a config with a second secret in the OpenBao
    Then the control plane is told the config failed, naming "the secret store cannot be reached"
    When the program gets SIGHUP
    And that OpenBao is back
    Then within 20 seconds standard error says "the secret store answers again"
    And the control plane is told the new config is applied, with another hotline.config.version
