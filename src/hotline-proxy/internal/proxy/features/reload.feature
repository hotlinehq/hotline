Feature: Reloading the config without a restart
  The proxy checks its files every 5 seconds, and a HUP signal reloads at
  once. The files are what it read at load: the config, the specs, the
  overlays, the key files and the certificates. A file counts as changed
  when it is another file than before, or its time or size changed; it is
  read in full only then. The new config is checked like at start and used
  only if all of it is valid; new calls use it, calls in progress finish on
  the old one. A broken config is not used and is logged as a warning.
  Every setting changes this way: none needs a restart (Peter,
  2026-12-20). Every record carries a fingerprint of the config, specs and overlays (Peter,
  2026-10-31).

  Background:
    Given a config with integration talon-shop-a for Talon.One

  Scenario: A changed config is used once the proxy checks its files
    When an app calls Talon.One as talon-shop-b
    And the config file changes so that talon-shop-b also uses Talon.One
    And the proxy checks its files
    And an app calls Talon.One as talon-shop-b
    Then record 1 has no url.template
    And record 2 has url.template /v2/customer_sessions/{customerSessionId}
    And the proxy logs that the config was reloaded

  Scenario: A reload is asked for directly
    When the config file changes so that talon-shop-b also uses Talon.One
    And the proxy is told to reload
    And an app calls Talon.One as talon-shop-b
    Then record 1 has url.template /v2/customer_sessions/{customerSessionId}

  Scenario: Files that did not change change nothing
    When an app calls Talon.One as talon-shop-a
    And the proxy checks its files
    And an app calls Talon.One as talon-shop-a
    Then record 1 and record 2 carry the same hotline.config.version
    And the proxy does not log that the config was reloaded

  Scenario Outline: A broken config is not used
    When the config file changes so that <problem>
    And the proxy checks its files
    And an app calls Talon.One as talon-shop-a
    Then record 1 has url.template /v2/customer_sessions/{customerSessionId}
    And the proxy logs a warning that the reload failed, naming <named>

    Examples:
      | problem                             | named             |
      | it is not valid YAML                | is not valid YAML |
      | talon-shop-a's spec file is missing | cannot be read    |
      | talon-shop-a's spec says OpenAPI 3.1 | Hotline reads OpenAPI 3.2 only |

  Scenario: A fixed config after a broken one is used
    When the config file changes so that it is not valid YAML
    And the proxy checks its files
    And the config file changes so that talon-shop-b also uses Talon.One
    And the proxy checks its files
    And an app calls Talon.One as talon-shop-b
    Then record 1 has url.template /v2/customer_sessions/{customerSessionId}

  Scenario: A changed spec alone is noticed, and changes the version
    When an app calls Talon.One as talon-shop-a
    And the Talon.One spec file changes so that it has no paths
    And the proxy checks its files
    And an app calls Talon.One as talon-shop-a
    Then record 2 has no url.template
    And record 1 and record 2 carry different hotline.config.version

  Scenario: An overlay named only by the new config is watched until it arrives
    When the config file changes so that Talon.One has the overlay no-paths.yaml
    And the proxy checks its files
    Then the proxy logs a warning that the reload failed, naming no-paths.yaml
    When the overlay file no-paths.yaml arrives, removing every path
    And the proxy checks its files
    And an app calls Talon.One as talon-shop-a
    Then record 1 has no url.template

  Rule: Any setting may be written out, or read from { env: NAME } or { file: path }
    So a config sent over the network needs no secret in it (Peter,
    2026-12-20). Only the reference counts in the fingerprint, never the
    value it holds, and a file named this way is watched like a key file.

    Scenario Outline: A setting read from the environment or a file is used
      When the config file changes so that talon-shop-b also uses Talon.One, with its id read from <reference>
      And the proxy checks its files
      And an app calls Talon.One as talon-shop-b
      Then record 1 has url.template /v2/customer_sessions/{customerSessionId}

      Examples:
        | reference                     |
        | the environment variable SHOP |
        | the file shop-id              |

    Scenario Outline: A reference that cannot be read is named in the warning, without its value
      When the config file changes so that talon-shop-b also uses Talon.One, with its id read from <reference>, which is missing
      And the proxy checks its files
      Then the proxy logs a warning that the reload failed, naming <named>

      Examples:
        | reference                     | named                                                         |
        | the environment variable SHOP | integrations[1].id: the environment variable SHOP is not set |
        | the file shop-id              | integrations[1].id: the file shop-id cannot be read          |

    Scenario: A changed referenced file is noticed, but keeps the version
      When the config file changes so that talon-shop-b also uses Talon.One, with its id read from the file shop-id
      And the proxy checks its files
      And an app calls Talon.One as talon-shop-b
      And the file shop-id changes to talon-shop-c
      And the proxy checks its files
      And an app calls Talon.One as talon-shop-c
      Then record 2 has url.template /v2/customer_sessions/{customerSessionId}
      And record 1 and record 2 carry the same hotline.config.version

    Scenario: Another reference changes the version
      When the config file changes so that talon-shop-b also uses Talon.One, with its id read from the environment variable SHOP
      And the proxy checks its files
      And an app calls Talon.One as talon-shop-b
      And the config file changes so that talon-shop-b's id is read from the environment variable OTHER_SHOP, not SHOP
      And the proxy checks its files
      And an app calls Talon.One as talon-shop-b
      Then record 1 and record 2 carry different hotline.config.version

  Rule: Listeners and the admin port change at once
    A reload may change the whole config (Peter, 2026-12-20). A listener
    that keeps its name and shape stays as it is. One that moves, or gains
    or loses a part, is replaced: the new one takes over the port when the
    address stays, without closing it, and the old one finishes its calls,
    as at a stop. A port no listener uses any more is closed.

    Scenario Outline: A listener or admin change is used at once
      When the config file changes so that <change>, and talon-shop-b also uses Talon.One
      And the proxy checks its files
      And an app calls Talon.One as talon-shop-b
      Then the proxy logs that <part> started
      And record 1 has url.template /v2/customer_sessions/{customerSessionId}

      Examples:
        | change                                   | part                 |
        | the proxy listener moves to another port | listener proxy       |
        | the admin port moves to another port     | the admin port       |
        | the connect part is added                | listener proxy       |
        | the transparent listener is added        | listener transparent |
        | the capture listener is added            | listener capture     |
        | telemetry.pprof is turned on             | the admin port       |

    @alone
    Scenario: Lock waits are sampled only while the profile pages are on
      Sampling is set for the whole program, so this runs alone.
      Given the telemetry section turns on the profile pages
      And the proxy runs
      And lock waits are sampled
      When the config file changes so that telemetry.pprof is turned off
      And the proxy checks its files
      Then lock waits are not sampled

    Scenario: A listener that takes TLS from now on is used at once
      When the config file changes so that the tls part is added
      And the proxy checks its files
      Then the proxy logs that listener proxy started

    Scenario: A listener that does not change stays as it is
      When the config file changes so that talon-shop-b also uses Talon.One
      And the proxy checks its files
      Then the proxy does not log that listener proxy started

    Scenario: The port a listener left is closed
      When the config file changes so that the proxy listener moves to another port
      And the proxy checks its files
      Then the old port of listener proxy takes no more connections

    Scenario: The admin port can be removed
      When the config file changes so that the admin section is removed
      And the proxy checks its files
      And an app calls Talon.One as talon-shop-a
      Then record 1 has url.template /v2/customer_sessions/{customerSessionId}

    Scenario: The admin port can be added again
      When the config file changes so that the admin section is removed
      And the proxy checks its files
      And the config file changes so that the admin section comes back on another port
      And the proxy checks its files
      Then the proxy logs that the admin port started

    Scenario: A listener whose socket cannot be opened leaves the old config in use
      When the config file changes so that a capture listener whose folder is a file is added
      And the proxy checks its files
      Then the proxy logs a warning that the reload failed, naming capture.sock
      And an app calls Talon.One as talon-shop-a

  Rule: A config with no listeners makes the proxy idle
    The proxy closes its ports and takes no calls, until a config with
    listeners comes. Calls still open, and those in tunnels still open,
    run and are recorded under the config before (Peter, 2026-12-22).

    Scenario: An idle proxy takes no calls
      When the config file changes so that it has no listeners and no exporters
      And the proxy checks its files
      Then the old port of listener proxy takes no more connections
      And the proxy logs a warning that there are no listeners, so the proxy takes no calls

    Scenario: An idle proxy takes calls once its config has listeners
      When the config file changes so that it has no listeners and no exporters
      And the proxy checks its files
      And the config file changes so that its listeners and exporters come back
      And the proxy checks its files
      And an app calls Talon.One as talon-shop-a
      Then record 1 has url.template /v2/customer_sessions/{customerSessionId}

  Rule: Exporters change at once
    The exporters of the new config start at once. The ones they replace
    let go of their files and queue folders first: what waits in memory
    for an exporter with a queueFolder goes to its disk, and the new
    exporter sends it from there (Peter, 2026-12-20).

    Scenario: A file exporter that is added gets the next calls
      When the config file changes so that a file exporter is added
      And the proxy checks its files
      And an app calls Talon.One as talon-shop-a
      Then calls.jsonl has one line

    Scenario: A file exporter that is removed gets no more calls
      Given a file exporter
      When an app calls Talon.One as talon-shop-a
      And the config file changes so that the file exporter is removed
      And the proxy checks its files
      And an app calls Talon.One as talon-shop-a
      Then calls.jsonl has one line

    Scenario: A changed exporter sends from its queue folder what it held
      Given the exporter sends records every minute
      And a fake OTLP receiver for the proxy's own telemetry
      When an app calls Talon.One as talon-shop-a
      And hotline.exporter.queue.size counts 2 for that exporter and hotline.signal record
      And the config file changes so that the exporter sends records every 20ms
      And the proxy checks its files
      And an app calls Talon.One as talon-shop-a
      Then the exporter gets 2 records while the proxy runs

    Scenario: An exporter whose queue folder moves sends what it held from memory
      Nothing reads the old folder any more, so what the old exporter held
      is sent from its memory, not left on that disk.

      Given the exporter sends records every minute
      And a fake OTLP receiver for the proxy's own telemetry
      When an app calls Talon.One as talon-shop-a
      And hotline.exporter.queue.size counts 2 for that exporter and hotline.signal record
      And the config file changes so that the exporter keeps its queue in another folder
      And the proxy checks its files
      Then the exporter gets 1 records while the proxy runs

    Scenario: Records that cannot go to the queue folder are named in a warning
      The proxy's own numbers show when the record waits in memory.
      Given the exporter sends records every minute
      And a fake OTLP receiver for the proxy's own telemetry
      When an app calls Talon.One as talon-shop-a
      And hotline.exporter.queue.size counts some for that exporter and hotline.signal record
      And the config file changes so that the exporter's queue folder cannot take files and the exporter sends records every 20ms
      And the proxy checks its files
      Then the proxy logs a warning that the replaced exporters lost what they held

    Scenario: A stop does not wait for a replaced exporter longer than its own time
      The exporters a reload replaced send what they hold while the stop
      runs, and end when its time does.

      When the config file changes so that there is one more exporter
      And the proxy checks its files
      And an app calls Talon.One as talon-shop-a
      And the config file changes so that the exporter that is down is removed
      And the proxy checks its files
      Then the proxy stops, with 1 second to stop

    Scenario: An exporter that is added does not need a restart
      When the config file changes so that there is one more exporter, and talon-shop-b also uses Talon.One
      And the proxy checks its files
      And an app calls Talon.One as talon-shop-b
      Then record 1 has url.template /v2/customer_sessions/{customerSessionId}

    Scenario: An exporter of call metrics only changes too
      Given the exporter sends call metrics only
      When the config file changes so that there is one more exporter
      And the proxy checks its files
      Then the proxy logs that the config was reloaded

    Scenario: Exporters that cannot start leave the old config in use
      The new exporters are refused, the old ones start again, and a port
      the new config opened is closed again.

      When the config file changes so that a file exporter whose folder lock cannot be opened is added and the admin port moves
      And the proxy checks its files
      Then the proxy logs a warning that the reload failed, naming .lock
      And nothing listens at the new admin port
      And an app calls Talon.One as talon-shop-a

  Rule: The records labels change at once
    Every record's hash and every batch's signature cover the labels the
    record is sent with. So a change to them ends every run with a last
    batch, as a stop does, and the next records start new runs, sent with
    the new labels and signed with a new hourly key whose certificate
    names the service they give (Peter, 2026-12-20).

    Scenario: Changed records labels are used at once, and the ledger stays sound
      Given a file exporter
      When an app calls Talon.One as talon-shop-a
      And the config file changes so that the records labels change
      And the proxy checks its files
      And an app calls Talon.One as talon-shop-a
      Then record 2 is sent with deployment.environment.name staging
      And hotline-proxy verify finds every record and batch of the file sound

    Scenario: A records step with no labels keeps the runs going
      No labels and an empty list of them send the same, so nothing ends.

      When an app calls Talon.One as talon-shop-a
      And the config file changes so that a records step with no labels is added
      And the proxy checks its files
      And an app calls Talon.One as talon-shop-a
      Then the batch records come from one run

    Scenario: A record waiting in the queue folder keeps the labels it was hashed with
      Each queued record holds its own resource, so the new exporter sends
      it with the labels its hash covers (Peter, 2026-12-20).

      Given the exporter sends records every minute
      And a fake OTLP receiver for the proxy's own telemetry
      When an app calls Talon.One as talon-shop-a
      And hotline.exporter.queue.size counts 2 for that exporter and hotline.signal record
      And the config file changes so that the records labels change and the exporter sends records every 20ms
      And the proxy checks its files
      And an app calls Talon.One as talon-shop-a
      Then the exporter gets 2 records while the proxy runs
      And record 1 is sent without deployment.environment.name
      And record 2 is sent with deployment.environment.name staging

    Scenario: A new service.instance.id ends the run and starts one under the new name
      Given a file exporter
      When an app calls Talon.One as talon-shop-a
      And the config file changes so that the records labels give service.instance.id shop-proxy-2
      And the proxy checks its files
      And an app calls Talon.One as talon-shop-a
      Then the two runs' hotline.batch.instance are different
      And each is that run's service.instance.id
      And hotline-proxy verify finds every record and batch of the file sound

    Scenario: A new service.name gets a new hourly key that names it
      When an app calls Talon.One as talon-shop-a
      And the config file changes so that the records labels give service.name shop-proxy
      And the proxy checks its files
      And an app calls Talon.One as talon-shop-a
      Then the two runs sign with different batch certificates
      And the second run's batch certificate names the service shop-proxy
