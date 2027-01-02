# Project memory

Decisions already made, so a new session does not have to dig through old threads and pull requests. This file is a short index, read by every session, so keep it small: one line per item here, and the detail in `docs/decisions/` or `docs/`. Add new decisions to the right decisions file, and a line here only for a new topic (Peter, 2026-11-02).

## Where the rules live

- How to test and the TDD loop: [CLAUDE.md](CLAUDE.md).
- The proxy's own words, each with a short definition and the words to avoid: [GLOSSARY.md](GLOSSARY.md). Check new names against it (Peter, 2026-11-19).
- How to write, test and review proxy code in Go: the [`hotline-go-proxy` skill](.claude/skills/hotline-go-proxy/SKILL.md). It covers the system under test, testing only through the proxy's ways in and out, and no test-only code.
- Describe each problem in plain words first, with the fix and its tests, and build only after Peter approves (Peter, 2026-11-02).
- Ask Peter one question at a time, each with context, a pick and a tradeoff table (must rows first, a "Flips if" line for a close call), as decomplect's Interview mode does: [CLAUDE.md](CLAUDE.md) (Peter, 2026-11-18).
- Keep to one thread at a time. Do not watch CI or subscribe to pull requests unless Peter asks. When Peter says stop, stop and wait for his go-ahead. If a short "yes" could answer more than one question, ask which one first (Peter, 2026-11-02).
- Always ask decomplect to decide every new or changed name (a type, function, field, parameter, record attribute or config key) before showing it to Peter or building it; never pick one alone (Peter, 2026-11-24, after `content int` in a contract proposal).
- Whenever a name looks misleading, new or old, ask decomplect for advice before keeping it (Peter, 2026-11-26).
- Check every new name against decomplect's naming rule before proposing it: a name says what it holds without opening its definition, and a name too general to fit half the code is out (Peter, 2026-11-23).
- Before proposing a fix to a library Hotline uses, check whether the library already supports the use case and whether its public API is already enough to reach it; propose a fix only when neither holds, and show Peter that weighing (Peter, 2026-12-06, after a fork fix for places inside contentSchema that the library's errors already gave).
- Hotline reads a schema only through the engine's summary of the compiled schemas (`SchemaSummary`), never by walking the raw spec, so `allOf`, `oneOf` and the rest count everywhere (Peter, 2026-12-07, decision 61).
- Schema checks follow seven rules with few written exceptions: how a place is read is decided once, marks in a choice are judged by that choice, and a mark Hotline cannot use refuses the spec ([docs/proxy-spec-checks.md](docs/proxy-spec-checks.md), Peter, 2026-12-07, decisions 64 to 70).
- Ask Peter before changing a contract, such as the exported functions and types one package offers another, and show him the new one first (Peter, 2026-11-07).
- Every number in a pull request description, commit message or doc is well defined: say what was measured, over what (whole process or proxy only, per call or in total, allocated over time or held at once), how, and its unit (Peter, 2026-11-02).
- Every `x-hotline-` mark in a vendor spec, with its use and an example: [docs/spec-marks.md](docs/spec-marks.md). A new mark is added only when a real example needs it, and listed there in the same pull request (Peter, 2026-11-01).
- The proxy's spec and examples: `proxy-spec.md` and `proxy-example/`, kept by Peter outside this repository.
- What the proxy sends over OpenTelemetry, field by field: [docs/otel-export.md](docs/otel-export.md). Its own numbers, for the `telemetry` section: [docs/proxy-telemetry.md](docs/proxy-telemetry.md).
- The public docs site, its tool (Starlight in `site/`), look and page style: [docs/decisions/docs-site.md](docs/decisions/docs-site.md) (Peter, 2026-12-19).

## Code layout

- Examples of apps using Hotline live in `examples/`, each its own Go module listed in `go.work`. The first was `examples/aws-sqs-invoices` (AWS SDK for Go v2, invoice PDF jobs over SQS; [docs/proxy-sqs-example.md](docs/proxy-sqs-example.md), Peter, 2026-10-30), renamed `examples/aws-shop` on 2026-11-01: one program, four apps (`checkout`, `invoices`, `mailer`, `refunds`), each its own integration, and `run-shop.sh` running the whole story. It uses only AWS resources that already exist and never creates or removes any. Detail: [docs/proxy-shop-example.md](docs/proxy-shop-example.md). `run-shop.sh` pays a new order each run (`A-` plus the date and time; any `A-` number is a sample order with A-1001's lines), since an order is invoiced only once, and retries the invoices step while the topic passes the job on (Peter, 2026-11-01).
- The SQS examples and tests use Peter's own AWS account, `192325781350`, in `eu-west-1`, so the example runs against real AWS as is. The recorded signed call in `testdata/aws/sqs-sendmessage-signed.http` keeps `123456789012`, since changing its body would break its signature (Peter, 2026-10-30).
- Stable vendor specs live in `specs/<vendor>/<api>/<vendor version>.openapi.yaml` (for example `specs/aws/sqs/2012-11-05.openapi.yaml`), the vendor's api only. Overlays are test or example specific and live with them, never in `specs/`. Rules: [specs/README.md](specs/README.md) (Peter, 2026-10-30).
- The proxy is its own Go module, `hotline-proxy`, in `src/hotline-proxy/`: the `proxy` package at the top, then `cmd/` (the program), `features/`, `internal/` and `testdata/`. The metrics code stays in module `hotline`, in `src/hotline/metrics/`. Both are listed in `go.work` (Peter, 2026-10-30). The old OpenTelemetry Collector add-on (`src/otel-hotline`) and its collector build (`src/otelcol-dev`) were removed as not needed yet; `src/hotline` stays for the coming new metrics (Peter, 2026-12-06).

- The proxy's packages know each other only through what they need: the user defines the interface (Peter, 2026-12-07). The wiring is `internal/proxy` (the root package until Q22); the rest lives in `internal/` packages, and a finished call is handed to `internal/record` as plain facts: [docs/decisions/packages.md](docs/decisions/packages.md). Earlier steps: `internal/verify`, `notary`, `evidence`, `signature`, `clock` (ledger decisions 68 to 71), `probe` (probe decision 26), `checks` and `tap`, first named `traffic` (spec-checks decision 71). Picture: `/mnt/project-files/package-map/`.
- The spec rules (`spec`, `santhosh`, `overlay`) are their own module, `src/hotline-spec`, shared with the control plane (packages decision 9, Peter, 2026-12-21). The converter of older OpenAPI files is another, `src/hotline-spec-convert`, for the control plane and the Stripe tool (decision 10, Peter, 2026-12-23).
- The control plane is its own module and program, `src/hotline-control-plane`: the OpenAPI file first, Go code made from it by `make api-code` through our own templates, standard library only for the API. It keeps everything in PostgreSQL; `hotline-control-plane migrate` changes the schema, and each schema works with the version before and after it (Peter, 2026-12-22). The first user, the server admin, is made with `hotline-control-plane create-server-admin`, never through the API; users log in with a password, or with Google when `--google-client-file` is set (only those who were invited), or at `/login/NAME` with their organization's own login service (OpenID Connect), which then alone opens that organization, next to recovery codes; they get a session cookie, a signed token that lets in for 10 minutes without the database; each API call states in the OpenAPI file which role it needs, and one inside an organization names it in the header `X-Org` (Peter, 2026-12-23), and tests made from the file check it; people join an organization, or set a new password, with one-time tokens an admin passes on; proxies connect over OpAMP on a port of their own (4320) with a proxy token, which an admin makes and which may name tags they must have, and each gets the proxy config that fits its tags, live, with the apis of its integrations and their specs ([docs/connect-a-proxy.md](docs/connect-a-proxy.md)); API specs are uploaded in steps, to a link that works for 15 minutes, converted to OpenAPI 3.2 with only what the proxy reads (from OpenAPI 3.0, 3.1 and AsyncAPI 3), and checked in the background with the rules proxies use; a version that is ready never changes; an organization keeps the apis of vendors, each with one exact version of a spec, and its customers as integrations, whose IDs the control plane makes and whose tags say which proxies know them; a proxy asks about an ID the first time it sees it, and the check and the record of the call wait for the answer, never the call; programs call the API with API keys, each for one organization and with capabilities such as `integrations:write`; a browser app in React and strict TypeScript, `src/hotline-control-plane-app`, uses only that API and is built into the program by `make app`; logs go through slog to standard error and to an OpenTelemetry collector, which also gets how many proxies each organization has in each state: [docs/decisions/control-plane.md](docs/decisions/control-plane.md)
- Read the clock once per event, where it happens, and pass the time on; don't read it again further down (packages decision 8, Peter, 2026-12-20).

## Testing, in one line each

- Proxy behaviour: Gherkin feature files in `src/hotline-proxy/internal/proxy/features/`, run by godog, as is the control plane's `decisions.feature`. Everything else: Ginkgo and Gomega.
- The whole proxy is the system under test (the thing a test drives and checks), with fake vendors and a fake OTLP receiver at its edges.
- Every test is shaped around a SUT struct: one `sut` per `Describe` or `Context`, and one small sut per area for godog. The [`sut-tests` skill](.claude/skills/sut-tests/SKILL.md); decision in [docs/decisions/sut-tests.md](docs/decisions/sut-tests.md) (Peter, 2026-11-28).
- Never change production code just so a test can reach it.
- A flaky test is a bug: log it in [docs/flakes.md](docs/flakes.md) and fix it, never just rerun. Tests wait with `eventually` or `pause` (no `time.Sleep`), and take ports from `reservedPorts`, never a port picked and let go (Peter, 2026-11-24).
- Never add a lint skip on your own: no new `//nolint`, exclusion rule or turned-off check. Fix the cause instead, and when no clean fix exists, raise it with Peter first. Decisions so far: [docs/decisions/lint.md](docs/decisions/lint.md) (Peter, 2026-11-24).
- Run `make lint` before every push; CI lint finds what tests miss (Peter, 2026-11-02). It needs golangci-lint v2.15 built with the repo's Go: `GOTOOLCHAIN=go1.27.4 go install github.com/golangci/golangci-lint/v2/cmd/golangci-lint@v2.15.0` (v2.13 cannot read Go 1.27).
- Run `make test`, `make test-postgres` (needs `make postgres`) and then `make cover` before every push and before opening a pull request (Peter, 2026-11-16). CI fails when any function is below 100% covered, and `make cover` lists the ones that are. Cover a gap with a test through the proxy's ways in and out, never by removing the check.
- GitHub Actions are pinned to exact commits, with the tag in a comment; Dependabot updates them (Aikido finding, 2026-11-02).

## Slice plan

The proxy is built in small slices, tests first. Each item, with its decisions in full: [docs/decisions/slice-plan.md](docs/decisions/slice-plan.md).

- Built: slice 1 ([docs/proxy-slice-1.md](docs/proxy-slice-1.md)), the program, TLS from apps, health checks, vendor URL in path, internal address guard, Host header ingress, shared vendor apis, spec checks (with cheap loading of large specs), transparent redirect, AWS and SQS, the SQS example, XML bodies and S3, the shop example steps 1 and 3, CONNECT ingress, named certificate authorities and the `checks` list, the transparent ingress, OTLP protocols, record levels and resource labels, signatures, body fields, overlays, microsecond timings, config reload, proxy telemetry, traces, the Docker image, the file exporter, the console exporter, the evidence ledger with `hotline-proxy verify` (which replaced the signatures) and its signing sources, memory and a file authority, WebSockets slices 1 and 2 (each message checked against the spec; #191), probe slice 1 (why a vendor cannot be reached; #206), minimal webhooks (roadmap M5: Stripe's whole spec from `tools/stripe-openapi`, Slack incoming webhooks), and multipart request bodies (roadmap M4: read part by part as they pass, OpenAI audio and Stripe file uploads).
- In progress: the load test with k6, including pooled body buffers and the spec check queue (`specChecks.queueMemory`).
- Still to come: the Node, Java and Rust clients in the end-to-end tests.

## Earlier decisions

- Say "ingress", never "door", for the ways apps reach the proxy (Peter, 2026-10-29).
- Breaking changes to the config and the records are allowed (Peter, 2026-11-19).
- OTLP exporters get records, spans and two call metrics, `http.client.requests` and `http.client.request.duration`, picked with `signals`; `service.namespace` is always `hotline` ([decisions/proxy-telemetry.md](docs/decisions/proxy-telemetry.md), Peter, 2026-12-19).
- The load test uses k6 (Peter, 2026-10-27).

## Decisions by topic

Open only the file for the topic at hand.

- Slice 1: [docs/decisions/slice-1.md](docs/decisions/slice-1.md)
- Probes of vendors whose calls fail to connect: [docs/decisions/probe.md](docs/decisions/probe.md)
- Program: [docs/decisions/program.md](docs/decisions/program.md)
- TLS from apps: [docs/decisions/tls-from-apps.md](docs/decisions/tls-from-apps.md)
- Vendor URL in path: [docs/decisions/url-in-path.md](docs/decisions/url-in-path.md)
- Internal address guard: [docs/decisions/internal-guard.md](docs/decisions/internal-guard.md)
- Host header ingress: [docs/decisions/host-header.md](docs/decisions/host-header.md)
- Spec checks and shared apis: [docs/decisions/spec-checks.md](docs/decisions/spec-checks.md)
- Edge proxy spec support (OpenAPI 3.2 only, minimal webhooks; the gaps, support list and roadmap): [docs/spec-support/roadmap.md](docs/spec-support/roadmap.md)
- Transparent redirect: [docs/decisions/transparent-redirect.md](docs/decisions/transparent-redirect.md)
- CONNECT ingress: [docs/decisions/connect.md](docs/decisions/connect.md)
- Transparent ingress: [docs/decisions/transparent.md](docs/decisions/transparent.md)
- Glossary words (certificate authority, transparent, response, exporter): [docs/decisions/glossary.md](docs/decisions/glossary.md)
- WebSockets (slice 1: bytes and a session record; slice 2: each message named by `x-hotline-match`, checked, and recorded with a span of its own; messages written in AsyncAPI's shapes under `x-async-api`, with operation, role and correlation id on each record and span, a Kraken load case, and the message scenarios on the shared Kraken spec in `specs/kraken`): [docs/decisions/websockets.md](docs/decisions/websockets.md)
- Streamed responses (roadmap M2: each Server-Sent Event, JSON Lines line and JSON sequence record checked against 3.2's `itemSchema`, a record and a span per item, a stream record at the end, split like WebSocket; Anthropic's messages stream first; a `support` app in the shop): [docs/decisions/streamed-responses.md](docs/decisions/streamed-responses.md)
- Listeners (named ports under `listeners`, `certs` with `mode`, the admin port only on the command line since 2026-12-30; replaces `listen` and `issuers`): [docs/decisions/listeners.md](docs/decisions/listeners.md)
- Secret stores (secrets and certificates from OpenBao under `secretStores`; an authority's key never leaves the store, which issues instead; `fallback` while it is down; certificates no longer shared on the control plane): [docs/decisions/secret-stores.md](docs/decisions/secret-stores.md)
- File exporter (every call as a line of JSON in a local folder; `content: full` for bodies and every header): [docs/decisions/file-export.md](docs/decisions/file-export.md)
- Console exporter (two coloured lines per call on standard output, like mitmdump): [docs/decisions/console-export.md](docs/decisions/console-export.md)
- SOCKS5 ingress (a `socks5` listener part; after the greeting, bytes handled by port as on capture; integration from a known user name, else the part's setting, else not-passed): [docs/decisions/socks5.md](docs/decisions/socks5.md)
- Capture ingress (macOS, chosen apps, as a CONNECT with capture headers on the socket file listen.capture; `--capture` flag still to come): [docs/decisions/capture.md](docs/decisions/capture.md)
- AWS and SQS: [docs/decisions/aws-sqs.md](docs/decisions/aws-sqs.md)
- SQS example: [docs/decisions/sqs-example.md](docs/decisions/sqs-example.md)
- Shop example on Floci (a free local AWS, Terraform, a workflow, full traffic to a file, Grafana Cloud): [docs/decisions/floci-example.md](docs/decisions/floci-example.md)
- Tripwires on decisions (a Confirmation and a Revisit if line per file, each checked by the `decisions.feature` of the proxy or of the control plane): [docs/decisions/tripwires.md](docs/decisions/tripwires.md)
- Health check: [docs/decisions/health-checks.md](docs/decisions/health-checks.md)
- Config reload, and the config from the control plane over OpAMP (`--opamp-server`; the config is its own module, `src/hotline-proxy-config`; the whole config changes live, no setting needs a restart, and every config field has a `reload` tag; `ValidateWithoutMachine` checks a config for the control plane and touches nothing on the machine): [docs/decisions/config-reload.md](docs/decisions/config-reload.md)
- Load test runner: [docs/decisions/load-runner.md](docs/decisions/load-runner.md)
- Proxy telemetry: [docs/decisions/proxy-telemetry.md](docs/decisions/proxy-telemetry.md)
- Profile pages only from the command line, `--profile-address`, off by default: [docs/decisions/profile-pages.md](docs/decisions/profile-pages.md)
- Trace context: [docs/decisions/trace-context.md](docs/decisions/trace-context.md)
- Own OTLP encoder for records and spans, `h2c`, and no more gRPC: [docs/decisions/otlp-encoder.md](docs/decisions/otlp-encoder.md)
- Own forwarder, `Forwarder` in `internal/ingress` (was `internal/forward`), instead of Go's reverse proxy; one request copy: [docs/decisions/forwarder.md](docs/decisions/forwarder.md)
- The control plane's Docker image (one version number with the proxy, no Node.js inside, SBOM with the app's libraries, Compose example): [docs/control-plane-docker-image.md](docs/control-plane-docker-image.md)
- Tests in CI (a workflow for each program, a pull request runs only what it affects; no race detector; ports picked again when taken): [docs/decisions/tests-in-ci.md](docs/decisions/tests-in-ci.md)
- Fuzzing (nightly `fuzz.yml`, and `fuzz-pr.yml` on pull requests; rules about the answer, mostly at the unit level, a little through the ingresses; shared unusual inputs in `src/hotline-testkit/tricky`; `FuzzSimulation` runs the whole proxy on a fake clock and network): [docs/decisions/fuzzing.md](docs/decisions/fuzzing.md)
- Mutation testing (nightly Gremlins on the core files; a planted bug no test catches fails the job): [docs/decisions/mutation.md](docs/decisions/mutation.md)
- Security (a panic fails only its call, through the panic catcher `internal/panics`; CI refuses a goroutine with no catcher; every growing thing has a named limit, so the spec check stops near 1,000 mistakes and the JSON Schema library reads no number over 4,096 characters; full reports stay in the private `hotline-strategic`): [docs/decisions/security.md](docs/decisions/security.md)
- Code review (an independent `code-reviewer` agent on every pull request that changes code, tests or docs, again on each later push, and `make check` before every push): [docs/decisions/code-review.md](docs/decisions/code-review.md)
- Setting values (every allowed value of a fixed-choice setting in some scenario, checked by the feature run): [docs/decisions/setting-values.md](docs/decisions/setting-values.md)
- Calls held at each step (fakes hold lookup to close; stop, reload and WebSocket tables): [docs/decisions/held-steps.md](docs/decisions/held-steps.md)
- Data lineage, worked out from the Go code by `make lineage` and written as OpenLineage (no more hand-written lineage.js): [docs/decisions/data-lineage.md](docs/decisions/data-lineage.md)
- Evidence ledger (record hashes, signed batches per integration, `hotline-proxy verify`; no more `fingerprintKey`): [docs/decisions/ledger.md](docs/decisions/ledger.md)
- Disk queue of an OTLP exporter (`queueFolder`, `queueDisk`; a busy collector never loses a batch; a call never waits): [docs/decisions/disk-queue.md](docs/decisions/disk-queue.md)
