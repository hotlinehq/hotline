@e2e
Feature: Profile pages at an address given on the command line
  Go's profile pages (where processor time and memory go) can be served to
  find out why a proxy is slow. They are off by default: they have no
  password, and a processor profile makes the proxy do extra work while it
  is taken. Only the command line turns them on, with --profile-address,
  so no config can, whether from a file or from a control plane. They are
  served there for the program's whole life, never on the admin port: the
  person who starts the proxy picks who can reach them, such as this
  machine only. They are /debug/pprof/ and, with the exact total of bytes
  the proxy has handed out, /debug/vars (Peter, 2026-11-07, moved to the
  command line 2026-12-29, proxy health Q101).

  Scenario: Off by default, the admin port has no profile pages
    Given a fake OTLP receiver
    And the hotline-proxy program runs with integration test-shop for the test vendor
    Then GET /debug/pprof/ on the admin port answers 404
    And GET /debug/vars on the admin port answers 404
    And GET /livez on the admin port answers 200
    When the program gets SIGTERM
    Then it exits with code 0

  Scenario: Turned on, the address serves the profile pages, and the admin port still none
    Given a fake OTLP receiver
    And the program is started with --profile-address
    And the hotline-proxy program runs with integration test-shop for the test vendor
    Then GET /debug/pprof/ at the profile address answers 200
    And GET /debug/pprof/heap at the profile address answers 200
    And GET /debug/pprof/goroutine at the profile address answers 200
    And GET /debug/vars at the profile address answers 200
    And GET /debug/pprof/ on the admin port answers 404
    And standard error says "Go's profile pages are served at"
    When the program gets SIGTERM
    Then it exits with code 0

  Scenario: Turned on, waits on locks are sampled
    One wait on a lock in 100 is kept, so the mutex page shows which locks
    calls wait on; the load test saves it as mutex.pprof (2026-12-20).
    Given a fake OTLP receiver
    And the program is started with --profile-address
    And the hotline-proxy program runs with integration test-shop for the test vendor
    Then GET /debug/pprof/mutex?debug=1 at the profile address says "sampling period=100"
    When the program gets SIGTERM
    Then it exits with code 0

  Scenario: A config that still turns them on is warned about, and serves none
    telemetry.pprof turned them on until 2026-12-29.
    Given a fake OTLP receiver
    And the telemetry section still has pprof turned on
    And the hotline-proxy program runs with integration test-shop for the test vendor
    Then GET /debug/pprof/ on the admin port answers 404
    And standard error says "--profile-address"
    When the program gets SIGTERM
    Then it exits with code 0

  Scenario: An address the program cannot listen on stops it at start
    Given a valid config file
    When hotline-proxy is run with "run --config hotline-proxy.yaml --profile-address nowhere"
    Then it exits with code 1
    And standard error says "the profile pages cannot be served at nowhere"
