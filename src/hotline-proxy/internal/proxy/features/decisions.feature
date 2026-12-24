Feature: The code still follows the decision log
  Each file in docs/decisions ends with a Tripwires section. Its
  Confirmation line says how to check that the code still follows that
  decision, and each scenario here is one such line, named after its file,
  so a pull request that goes back on a decision fails here. Some scenarios
  repeat what another feature file tests, on purpose: this file holds every
  check in one place (Peter, 2026-11-25, tripwires decisions 2 and 3).

  "Proxy code" is every Go file of this module and of the spec rules in
  ../hotline-spec but their tests, read without their comments, so a
  word in a comment never counts. "The proxy code in X"
  and "the package X" start from this module's folder, src/hotline-proxy;
  "the file X" and "the workflow X" from the repository's root.

  Rule: Rules about the proxy's source

    Scenario: tripwires. Every decision file has a Confirmation line and a scenario here
      Then every file in docs/decisions ends with Tripwires, a Confirmation and a Revisit if line
      And every file in docs/decisions has a scenario in this feature named after it

    Scenario: aws-sqs. The proxy never reads the Authorization header
      Then the text "\"Authorization\"" is in proxy code only in internal/ingress/forward.go, ../hotline-spec/spec/compile.go and internal/opamp/opamp.go

    Scenario: capture. Only a capture listener reads the capture headers
      Then the text "captureHeader" is in proxy code only in internal/ingress/capture.go
      And the text "captureProcess(" is in proxy code only in internal/ingress/capture.go

    Scenario: socks5. Only the socks5 listener reads a SOCKS5 greeting, with no library
      Then the text "readSocks5(" is in proxy code only in internal/ingress/socks5.go
      And the proxy code in internal/ingress/socks5.go does not import "golang.org/x/net/proxy"

    Scenario: internal-guard. Every connection to a vendor goes through the guard
      The guarded dialer in internal/egress/dial.go opens every connection to a vendor. The
      only other dialers are the one the program hands to it, and the check
      of the proxy's own socket file.
      Then the text "net.Dial" is in proxy code only in cmd/main.go and internal/ingress/listen.go

    Scenario: otlp-encoder. No gRPC
      Then no proxy code imports "google.golang.org/grpc"

    Scenario: tls-from-apps. TLS 1.2 at least, and no chosen ciphers
      Then no proxy code holds "CipherSuites"
      And no proxy code holds "tls.VersionTLS10"
      And no proxy code holds "tls.VersionTLS11"

    Scenario: probe. Probes run on 2 workers
      Then the proxy code in internal/probe/probe.go matches "probeWorkers = 2"

    Scenario: packages. A record is built from plain facts, in one place
      Then the text "record.Call(" is in proxy code only in internal/ingress/record.go
      And the proxy code in internal/record/call.go does not import "sync"
      And the proxy code in internal/record/facts.go does not import "hotline-proxy/internal/clock"

    Scenario: packages. Egress sends to the vendor and never writes to the app
      Then the text "egress.Send(" is in proxy code only in internal/ingress/forward.go
      And the proxy code in internal/egress/send.go does not hold "ResponseWriter"
      And the proxy code in internal/egress/egress.go does not hold "ResponseWriter"
      And the proxy code in internal/egress/dial.go does not hold "ResponseWriter"

    Scenario: packages. Tap knows the ledger's body hash only through its own interface
      Then the proxy code in internal/tap/body.go does not import "hotline-proxy/internal/ledger"

    Scenario: packages. The trace context is read and written in ingress alone
      Then the proxy code in internal/record/facts.go holds "SpanIDs SpanIDs"
      And the proxy code in internal/ingress/tracecontext.go holds "func readTrace("
      And the proxy code in internal/probe/ids.go holds "func newTraceID("

    Scenario: packages. Ingress knows the proxy's services through its own interfaces
      Then the proxy code in internal/ingress/handler.go does not import "hotline-proxy/internal/export"
      And the proxy code in internal/ingress/handler.go does not import "hotline-proxy/internal/telemetry"
      And the proxy code in internal/ingress/handler.go does not import "hotline-proxy/internal/ledger"
      And the proxy code in internal/ingress/handler.go holds "Own Counters"
      And the proxy code in internal/ingress/handler.go holds "Notary Recorder"
      And the proxy code in internal/ingress/handler.go holds "Checks CheckLine"
      And the proxy code in internal/checks/check.go holds "func (l *Line) NewCheck() *Check"
      And the proxy code in internal/ingress/handler.go holds "Relays Dialer"

    Scenario: packages. Config, record and ingress know other packages only through what they need
      Then the proxy code in internal/config/config.go does not import "hotline-spec/santhosh"
      And the proxy code in internal/record/facts.go does not import "hotline-proxy/internal/ledger"
      And the proxy code in internal/record/facts.go holds "Body(side string, traceID [16]byte, spanID [8]byte) Hash"

    Scenario: packages. Only proxy knows the notary; a record is an evidence.Call
      Then the proxy code in internal/ingress/handler.go does not import "hotline-proxy/internal/notary"
      And the proxy code in internal/probe/probe.go does not import "hotline-proxy/internal/notary"
      And the proxy code in internal/record/call.go does not import "hotline-proxy/internal/notary"
      And the proxy code in internal/notary/notary.go holds "call evidence.Call, vendor *evidence.CertificateChain) string"

    Scenario: packages. The spec rules know nothing of the proxy
      Then the file src/hotline-spec/go.mod does not hold "hotline-proxy v"
      And the file src/hotline-spec/go.mod does not hold "hotline-proxy-config"

    Scenario: control-plane. The API code is made from its file and uses the standard library alone
      Then the file .github/workflows/lint.yml holds "make api-code"
      And the file .github/workflows/lint.yml holds ".github/scripts/check-api-imports.sh"
      And the file .github/workflows/lint.yml holds ".github/scripts/check-api-rules.sh"

    Scenario: control-plane. The schema is changed by a command, and CI checks who imports whom
      Then the file .github/workflows/test.yml holds "make test-postgres"
      And the file src/hotline-control-plane/cmd/main.go holds "return migrate(ctx, store, logger)"
      And the file src/hotline-control-plane/internal/postgres/schema.go holds "goose.NewProvider"
      And the file .github/workflows/lint.yml holds "package arrows of the control plane"

    Scenario: control-plane. Passwords are hashed with Argon2id, and logs go to OpenTelemetry too
      Then the file src/hotline-control-plane/internal/accounts/password.go holds "argon2.IDKey"
      And the file src/hotline-control-plane/internal/adminapi/login.go holds "__Host-hotline-session"
      And the file src/hotline-control-plane/cmd/logs.go holds "slog.NewMultiHandler"

    Scenario: control-plane. The API file states who may call what, and people join with one-time tokens
      Then the file src/hotline-control-plane/internal/adminapi/openapi.yaml holds "security: [{ session: [admin], organization: [] }]"
      And the file src/hotline-control-plane/internal/adminapi/safety_test.go holds "operationsOfFile()"
      And the file src/hotline-control-plane/internal/accounts/invitation.go holds "linkLife = 24 * time.Hour"

    Scenario: control-plane. A call names its organization in a header, and an API key says it itself
      Then the file src/hotline-control-plane/internal/adminapi/openapi.yaml holds "name: X-Org"
      And the file src/hotline-control-plane/internal/adminapi/login.go holds "X-Org"
      And the file src/hotline-control-plane-app/src/api.ts holds "X-Org"

    Scenario: control-plane. A proxy asks about an ID it has not seen, and the call's record waits
      Then the file src/hotline-proxy/internal/opamp/asking.go holds "io.github.hotlinehq.integrations"
      And the file src/hotline-control-plane/internal/opampserver/asking.go holds "io.github.hotlinehq.integrations"
      And the file src/hotline-proxy/internal/record/checked.go holds "hotline.integration.state"

    Scenario: control-plane. The number of proxies in each state goes to the collector
      Then the file src/hotline-control-plane/cmd/metrics.go holds "hotline.control_plane.proxies"
      And the file src/hotline-control-plane/internal/postgres/proxies.go holds "GROUP BY organization_id, state"

    Scenario: control-plane. Users log in with Google, which is believed only for its own emails
      Then the file src/hotline-control-plane/cmd/main.go holds "google-client-file"
      And the file src/hotline-control-plane/internal/googlelogin/googlelogin.go holds "github.com/coreos/go-oidc/v3/oidc"
      And the file src/hotline-control-plane/internal/googlelogin/googlelogin.go holds "@gmail.com"
      And the file src/hotline-control-plane/internal/postgres/schema/00001_accounts.sql holds "google_id text"

    Scenario: control-plane. A proxy token is known by its start, and only its hash is stored
      Then the file src/hotline-control-plane/internal/proxies/token.go holds "hotline_proxy_"
      And the file src/hotline-control-plane/internal/postgres/schema/00001_accounts.sql holds "secret_hash bytea"

    Scenario: control-plane. Proxies connect over OpAMP on a port of their own, and deleted tokens are looked for
      Then the file src/hotline-control-plane/cmd/main.go holds "127.0.0.1:4320"
      And the file src/hotline-control-plane/cmd/main.go holds "proxiesFollowEvery = 5 * time.Second"
      And the file src/hotline-control-plane/internal/opampserver/opampserver.go holds "github.com/open-telemetry/opamp-go/server"

    Scenario: control-plane. A proxy config is checked with the proxy's own rules, and holds no secrets
      Then the file src/hotline-control-plane/internal/proxyconfigs/settings.go holds "proxyconfig.ValidateWithoutMachine"
      And the file src/hotline-control-plane/internal/proxyconfigs/settings.go holds "the value of a header may be a secret"
      And the file src/hotline-control-plane/internal/adminapi/openapi.yaml holds "/api/v1/proxy-configs/{proxyConfigId}/versions"

    Scenario: connect. Host certificates last 24 hours and stay in memory
      Then the proxy code in internal/ingress/interceptor.go matches "leafLife\s+= 24 \* time.Hour"
      And the proxy code in internal/ingress/interceptor.go does not import "os"

    Scenario: config-reload. One check every 5 seconds, and SIGHUP
      Then the proxy code in cmd/main.go matches "checkEvery\s+= 5 \* time.Second"
      And the proxy code in cmd/main.go holds "syscall.SIGHUP"

    Scenario: config-reload. A config reaches the machine in one place, which a validation leaves out
      Then in the folder src/hotline-proxy-config only machine.go imports "os"

    Scenario: file-export. Lines are written with jsontext
      Then the proxy code in internal/export/line.go holds "jsontext.NewEncoder"

    Scenario: forwarder. Our own forwarder, not Go's reverse proxy
      Then no proxy code holds "httputil.ReverseProxy"
      And the proxy code in internal/ingress/handler.go holds "h.Forward.Forward("

    Scenario: glossary. One word per thing
      Then the file GLOSSARY.md exists
      And the package internal/export declares no type named Sink
      And the package ../hotline-proxy-config declares no type named Intercept

    Scenario: proxy-telemetry. No request counter to exporters
      Then no proxy code holds "hotline.requests"

    Scenario: spec-checks. A content's place has its own type, and reading stops 64 levels deep
      Then the proxy code in ../hotline-spec/spec/schemacheck.go holds "type ContentIndex int"
      And the proxy code in ../hotline-spec/internal/splitter/doc.go matches "maxDepth\s+= 64"

    Scenario: websockets. Sessions and messages have records of their own
      Then the proxy code in internal/evidence/evidence.go holds "hotline.websocket.session"
      And the proxy code in internal/evidence/evidence.go holds "hotline.websocket.message"

    Scenario: program. No context kept in a struct, and long-lived signals close once
      Then the linter containedctx is on in .golangci.yaml
      And the proxy code in internal/onetime/event.go holds "type Event struct"

  Rule: Rules about the repository's other files

    Scenario: fuzzing. Fuzz workers keep their output, and the fuzz run is nightly
      Then every package with a fuzz test calls fuzzlog.Capture()
      And the file .github/workflows/fuzz.yml holds "0 1 * * *"

    Scenario: mutation. The nightly run plants bugs in the core files
      Then the file .github/workflows/fuzz.yml holds "gremlins/cmd/gremlins@v0.7.0"
      And the file .github/workflows/fuzz.yml holds ".github/scripts/mutation.sh"

    Scenario: code-review. An independent reviewer checks every change, on each push
      Then the file CLAUDE.md holds "code-reviewer"
      And the file .claude/agents/code-reviewer.md exists
      And the file CLAUDE.md holds "run it again on each push, on the commits since the last review, with the earlier findings"
      And the file CLAUDE.md holds "make check"
      And the file Makefile holds "$(MAKE) test-postgres"
      And the file src/hotline-testkit/tricky/tricky.go holds "func JSONNumbers()"
      And the file src/hotline-testkit/tricky/tricky.go holds "func JSONSchemas()"

    Scenario: setting-values. Every allowed setting value is in some scenario
      Then the proxy code in ../hotline-proxy-config/choices.go holds "func Choices()"
      And the file src/hotline-proxy/internal/proxy/features_test.go holds "settings.unused()"

    Scenario: held-steps. Stop, reload and WebSocket tables hold a call at each step
      Then the file src/hotline-proxy/internal/proxy/features/mid-call.feature exists
      And the file src/hotline-proxy/internal/proxy/fakes_test.go holds "func (n *network) holdAt("

    Scenario: lint. Stale skips fail lint
      Then the linter nolintlint is on in .golangci.yaml

    Scenario: streamed-responses. The Anthropic spec gives its stream an itemSchema
      Then the file specs/anthropic/messages/2023-06-01.openapi.yaml holds "itemSchema"

    Scenario: load-runner. The load test starts only on main or by hand
      Then the workflow load-test.yml starts only on a push to main or by hand
      And the workflow load-test.yml has no concurrency group
      And only the workflow load-test.yml names the runner "hotline-load"
      And the file .github/workflows/load-test.yml holds "=~ ^[0-9a-f]{40}$ ]]"
      And the file .github/workflows/load-test.yml holds "ls-tree -d HEAD src/hotline-proxy src/hotline-spec"
      And the file Makefile holds "small-json 20000 $(SSM_SPEC)"

    Scenario: floci-example. Floci is pinned and its workflow starts on main, by hand, or on pull requests that change the shop
      Then the file examples/aws-shop/floci/up.sh matches "floci/floci:\d+\.\d+\.\d+"
      And the workflow aws-shop-floci.yml starts only on a push to main, by hand, or on a pull request that changes certain files

    Scenario: docs-site. The docs site is built at GitHub's free address, on main, by hand, or on pull requests that change it
      Then the file site/astro.config.mjs holds "base: '/hotline'"
      And the file site/astro.config.mjs holds "src/hotline-control-plane/internal/adminapi/openapi.yaml"
      And the file .github/workflows/docs-site.yml holds "src/hotline-control-plane/internal/adminapi/openapi.yaml"
      And the workflow docs-site.yml starts only on a push to main, by hand, or on a pull request that changes certain files

    Scenario: security. A goroutine runs its work through the panic catcher, or says why not
      Then the file .github/workflows/lint.yml holds ".github/scripts/check-goroutines.sh"
      And the proxy code in internal/checks/line.go holds "l.catcher.Run("

    Scenario: security. The spec check has a limit on mistakes and on number length
      Then the proxy code in ../hotline-spec/santhosh/compile.go holds "c.MaxErrors(mostErrors)"
      And the file src/hotline-proxy/go.mod holds "=> github.com/petercipov/jsonschema/v6"

    Scenario: tests-in-ci. make test runs nothing under the race detector
      Then the Makefile's test target does not hold "-race"

    Scenario: sut-tests. Tests are shaped around a SUT struct named after its area
      Then the file .claude/skills/sut-tests/SKILL.md holds "The type is always named `<area>SUT`"

    Scenario: sqs-example. The SQS spec is made from AWS's model
      Then the file tools/aws-openapi/smithy/convert_test.go holds "made the committed SQS spec from the committed SQS model"

    Scenario: slice-plan. Every built item points to a doc that exists
      Then every link in docs/decisions/slice-plan.md leads to a file that exists

    Scenario: data-lineage. The lineage is worked out from the code, and CI checks it is up to date
      Then the file .github/workflows/lint.yml holds "make lineage"
      And the file site/package.json holds "docs/architecture/data/openlineage.json"

    Scenario: transparent. The real firewall redirect is tested where it can be
      Then the file src/hotline-proxy/internal/proxy/features/end-to-end-transparent.feature holds "a firewall redirects its connection to the listener"

  Rule: Behaviour of the proxy

    Scenario Outline: listeners and slice-1. Old sections and unknown fields only give warnings
      Given a config file where <problem>
      When the proxy loads it
      Then the proxy starts and logs a warning naming <name>

      Examples:
        | problem                                        | name          |
        | the config still has a listen section          | listen        |
        | the config still has an issuers section        | issuers       |
        | a field name has a typo, such as tlsOrigintion | tlsOrigintion |

    Scenario: slice-1. No forwarding headers are added
      Given an app call
      When the proxy forwards it
      Then the vendor gets no X-Forwarded-For or Via header

    Scenario: host-header. The older Upgrade: h2c handshake is ignored
      When an app sends "GET /v2/x" with "Host: api.talon.one" and "Upgrade: h2c"
      Then the connection stays HTTP/1.1
      And the vendor gets the call

    Scenario: transparent-redirect. A redirected call is a Host header call
      When an app sends "PUT /v2/customer_sessions/sess-1" with "Host: api.talon.one"
      Then the record says hotline.ingress host_header

    Scenario: url-in-path. A squashed slash gets 400 and a minimal record
      When an app sends "GET /https:/api.talon.one/v2/x" with "Host: localhost:8080"
      Then the proxy answers 400 with "Proxy-Status: hotline; error=http_request_error"
      And the record is minimal with hotline.ingress url_in_path, http.response.status_code 400 and error.type http_request_error

    Scenario: trace-context. The app's trace is in the record's own trace fields
      Given the shop spec
      When the app sends GET /orders with "traceparent: 00-4bf92f3577b34da6a3ce929d0e0e4736-00f067aa0ba902b7-01"
      Then the record's trace_id is 4bf92f3577b34da6a3ce929d0e0e4736 and its trace's flags are 01

    Scenario: disk-queue. A busy collector loses nothing, the disk keeps the order, and no call waits
      Given a fake OTLP receiver
      And an exporter with queueSize 3 and a disk queue, whose collector is busy
      When 10 calls end one after another
      And the collector is back, and 1 more call ends at once
      Then the collector gets records 1 to 11 in the order of the calls
      And the proxy logs no warning about dropped records
      And no call was blocked or slowed

    Scenario: ledger. Every field of a record is covered by its hash
      The list of covered fields is closed: a field the proxy starts to send
      fails here until the hash covers it (Peter, 2026-11-25).
      Given the shop spec
      And the proxy's clock is a test clock, so a wait of minutes passes at once
      When the app sends GET /orders
      And 10 seconds pass
      Then every LogRecord field the receiver got, on the call record and the batch record, is one the hash or signature covers, in a scope named hotline-proxy
      And the hash checks out when rebuilt from the record alone

    Scenario: ledger. verify passes on the folder a file exporter wrote
      Given the proxy's clock is a test clock, so a wait of minutes passes at once
      And a file exporter writing to the folder calls
      When the app sends GET /orders 5 times
      And 30 seconds pass
      And hotline-proxy is stopped
      And I run hotline-proxy verify calls
      Then it exits with 0

    @e2e
    Scenario: health-checks. An exporter that is down keeps the proxy ready
      Given a fake OTLP receiver that refuses connections
      And the hotline-proxy program runs with integration test-shop for the test vendor
      Then GET /readyz on the admin port answers 200

    @e2e
    Scenario: health-checks. An idle proxy is alive but not ready
      Given a config file with no listeners
      When the hotline-proxy program runs with that config
      Then GET /livez on the admin port answers 200
      And GET /readyz on the admin port answers 503

    @e2e
    Scenario: profile-pages. Off by default, the admin port has no profile pages
      Given a fake OTLP receiver
      And the hotline-proxy program runs with integration test-shop for the test vendor
      Then GET /debug/pprof/ on the admin port answers 404

    @e2e
    Scenario: console-export. Calls on standard output, logs on standard error
      Given a fake OTLP receiver
      And the hotline-proxy program runs with a console exporter and integration test-shop for the test vendor
      When the Go client calls the test vendor
      And the program gets SIGTERM
      Then it exits with code 0
      And standard output shows the call as two plain lines
      And standard error has plain lines, from the start to the stop
