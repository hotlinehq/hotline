# The proxy's own telemetry

Agreed with Peter on 2026-10-31, reworked with him on 2026-11-01 (from 27 metrics to 14), and `hotline.exporter.up`, `hotline.config.reload_failed` and `http.server.request.duration` removed on 2026-12-27, and `process.cpu.time` added. Tests: `src/hotline-proxy/internal/proxy/features/telemetry.feature`. Code: `src/hotline-proxy/internal/telemetry/telemetry.go`, `src/hotline-proxy/internal/export/own.go`, `src/hotline-proxy/internal/export/cpu.go` and `src/hotline-proxy-config/telemetry.go`.

## What it does

The proxy sends numbers about itself as OpenTelemetry metrics (numbers sent once a minute, or as often as `telemetry.otlp.metricInterval` says, always as running totals) to the collector the `telemetry` section names, and nowhere else: never mixed with the records and counts of vendor calls. An operator builds a Grafana board and alerts on them, such as "an exporter lost records" or "the certificate expires within 7 days". This replaces a detail page on `/readyz` (health checks, decision 5).

```yaml
telemetry:
  otlp:                       # the same settings as one entry under exporters
    endpoint: http://otel-collector.observability:4318
    resource:                 # optional; labels on every metric
      service.name: payments-proxy
      deployment.environment.name: prod
  disable: [http.server.active_requests, go.*]   # optional; metrics to turn off
```

## What is sent

No number is split by integration, vendor, host, URL or route: a proxy may hold a million integrations and call any vendor, and the numbers stay as few as with one. Labels come only from short fixed lists (the 4 ingresses, status codes, error types, signals, drop reasons) or from the config's few exporters and certificates. The detail for each integration stays in the records, for the control plane.

Every metric is sent with a description, its help text in Grafana, and a unit Grafana can chart: seconds (`s`), bytes (`By`), or a word in braces naming what is counted, such as `{request}`. The last column is the name Grafana Cloud shows: dots become underscores, a unit adds `_seconds` or `_bytes`, and a counter adds `_total`.

| Metric | Kind | Unit | Labels | What it says | In Grafana |
|---|---|---|---|---|---|
| `http.server.active_requests` | up and down count | `{request}` | `hotline.ingress` | calls from apps that the proxy has started and not yet finished; one that keeps growing means calls are stuck, often on a vendor that does not answer | `http_server_active_requests` |
| `hotline.app_tls.failures` | count | `{connection}` | `error.type`, and `hotline.ingress=connect` inside a tunnel | app connections that failed to set up TLS with the proxy, before any call, so no record exists for them | `hotline_app_tls_failures_total` |
| `hotline.exporter.queue.size` | up and down count | `{item}` | `hotline.exporter`, `hotline.signal` (`record`, `span`) | records or spans waiting to be sent | `hotline_exporter_queue_size` |
| `hotline.exporter.queue.oldest.age` | gauge | `s` | `hotline.exporter`, `hotline.signal` | how long the oldest record or span waiting for the exporter, in memory or on disk, has waited; 0 when none waits | `hotline_exporter_queue_oldest_age_seconds` |
| `hotline.exporter.queue.disk.usage` | up and down count | `By` | `hotline.exporter`, `hotline.signal` | bytes the exporter's disk queue files take, for exporters with a `queueFolder` | `hotline_exporter_queue_disk_usage_bytes` |
| `hotline.exporter.sent` | count | `{item}` | `hotline.exporter`, `hotline.signal` | records or spans delivered | `hotline_exporter_sent_total` |
| `hotline.exporter.dropped` | count | `{item}` | `hotline.exporter`, `hotline.signal`, `hotline.drop.reason` (`queue_full`, `send_failed`) | records or spans lost: the queue overflowed, or the receiver refused the send or could not be reached | `hotline_exporter_dropped_total` |
| `hotline.certificate.not_after` | gauge | `s` | `hotline.certificate.use` (`<listener>.<part>`, such as `apps.tls` or `apps.connect`, or `ledger.signing`) | when the proxy's own certificate, the CONNECT certificate authority or the batch signing authority expires, in seconds since 1970 | `hotline_certificate_not_after_seconds` |
| `hotline.spec_check.queue.memory.usage` | up and down count | `By` | none | memory the bodies of spec checks waiting for a worker hold now; at most `specChecks.queueMemory` | `hotline_spec_check_queue_memory_usage_bytes` |
| `hotline.spec_check.queue.size` | up and down count | `{check}` | none | spec checks waiting for a worker now | `hotline_spec_check_queue_size` |
| `hotline.spec_check.dropped` | count | `{check}` | none | spec checks skipped because the line was full; their records say `hotline.schema.skipped=overloaded` | `hotline_spec_check_dropped_total` |
| `hotline.panics.caught` | count | `{panic}` | `hotline.panic.place` (`check`, `record`, `websocket`, `transparent`, `probe`) | panics the proxy caught in work on what an app or a vendor sent; only that work failed, and the proxy went on. A failed check's record says `hotline.schema.skipped=check_failed`. Any panic is a bug: the log has its stack (2026-12-04) | `hotline_panics_caught_total` |
| `go.memory.used`, `go.memory.limit`, `go.memory.gc.goal`, `go.goroutine.count` | gauges | `By`, `{goroutine}` | as the standard says | the Go runtime's memory and goroutines; the limit only when `GOMEMLIMIT` is set | `go_memory_used_bytes` and so on |
| `go.memory.allocated` | count | `By` | as the standard says | memory the program handed out since it started, counting memory freed again; the load test divides its growth by the calls made | `go_memory_allocated_bytes_total` |
| `process.cpu.time` | count | `s` | `cpu.mode` (`user`, `system`) | seconds the processor spent on the proxy since it started; its rate is the share of one processor in use (Peter, 2026-12-27) | `process_cpu_time_seconds_total` |

`hotline.exporter` is the exporter's endpoint as the config writes it. `hotline.signal` is `record` or `span`, and `batch` on `hotline.exporter.dropped` for a ledger batch record let go after 64 waited for that exporter (2026-11-25). A batch record the ledger could not sign is not counted there: no exporter got it, and the proxy logs a warning (2026-12-03). It was also `count`, for the `hotline.requests` counter, until that counter was removed (Peter, 2026-11-21).

`error.type` on a call is the record's error type, such as `dns_error`. On a failed TLS setup it is `tls_untrusted_by_app` (the app refused the certificate), `plain_http` (plain HTTP on the TLS port), `tls_version` (only TLS versions the proxy does not take) or `tls_handshake_failed`.

A set of labels nobody used sends nothing.

**Labels on every metric.** The `resource` labels of the `telemetry` section, plus `service.name` (`hotline-proxy` unless set there), `service.version`, `service.instance.id`, `process.runtime.name` and `process.runtime.version` (the Go it was built with), which the proxy sets. Grafana Cloud, like Prometheus, turns `service.name` into `job` and `service.instance.id` into `instance` on every metric, and puts the other resource labels in `target_info`.

**Charts this allows.** Calls in flight per ingress; TLS failures by reason; each exporter's queue, how long its oldest item has waited, and the share of items lost (`dropped` against `sent`); days until each certificate expires, as `(hotline_certificate_not_after_seconds - time()) / 86400`; memory used against its limit.

## Reworked (Peter, 2026-11-01)

The first set had 27 metrics, many overlapping. Reworked to 14:

- **No unit on the 1 or 0 gauges,** so Prometheus adds no `_ratio`.
- **`http.server.active_requests` stays,** by ingress only: it shows calls stuck on a vendor that hangs, which a duration histogram (now the call metric `http.client.request.duration`) only sees once they end.
- **`http.server.request.duration`**, removed on 2026-12-27 (see below), was split by ingress, status code and error type only; method and scheme are gone.
- **`hotline.proxy.overhead` is gone:** every record and trace already carries the proxy's own time on each call.
- **The ten `otel.sdk.*` metrics and `hotline.exporter.state` are replaced by four `hotline.exporter.*` ones,** named after the config's word, `exporters`, all with the same exporter label, so one exporter's numbers line up on one board row. The queue's capacity is gone: it is the `queueSize` setting.
- **Config was one 1 or 0 gauge, removed on 2026-12-27 (see below),** `hotline.config.reload_failed`; `hotline.config.restart_needed` went once no setting needed a restart (2026-12-20). `hotline.config.info`, `hotline.config.reloads` and `hotline.config.reload.last_success` are gone, and so are the TLS and CONNECT flags, which are in the config.
- **Five Go numbers,** not eight: `go.memory.allocated` was added on 2026-11-02 for the load test. `go.memory.allocations`, `go.processor.limit` and `go.config.gogc` are not sent.
- **Every metric has a description and a unit** Grafana can chart.

## Decisions (Peter, 2026-10-31)

Changed by the rework above where they name metrics: decisions 1, 2, 3, 5 and 8.

1. **Removed on 2026-12-27, see below.** **An exporter's state is a 1 or 0 gauge,** next to the counts of sent and lost records, like HAProxy's server state and Envoy's `server.live`. No time of the last good send.
2. **The queue and send numbers use OpenTelemetry's SDK metric names,** though the standard still marks them "development". If the standard renames them, we follow and say so in the release notes. Numbers with no standard name use `hotline.`.
3. **Replaced by the 2026-11-01 rework; since 2026-12-27 no config metric is left, see below.** **The config's state is a count plus two 1 or 0 gauges:** `hotline.config.reloads`, `hotline.config.reload.last_success` (as Prometheus does) and `hotline.config.restart_needed`. A change put back as it was clears `restart_needed`, as it is compared with the config the proxy started with.
4. **Without a `telemetry` section nothing of the proxy's own is sent,** and the proxy logs one warning at start. The numbers are still measured, so a section added on a reload gets the totals since the start (2026-12-20).
5. **The proxy's own time is a small histogram,** `hotline.proxy.overhead`, by ingress only, in seconds (Peter first asked for microseconds, then for seconds so it reads like the standard histograms on one board).
6. **Removed on 2026-12-27, see below.** **Each call's total time is the standard `http.server.request.duration`,** in seconds, with the standard's labels. `http.route` is left out on purpose: for the proxy it is the vendor's route, and grows with apis.
7. **The warnings about dropped records stay** (once a minute per exporter, and once at shutdown), so `kubectl logs` still shows a problem when the telemetry receiver is down or not set up. So do the reload warnings.
8. **The Go runtime numbers are sent,** from `go.opentelemetry.io/contrib/instrumentation/runtime` (Apache-2.0, the OpenTelemetry project).
9. **Every metric can be turned off on its own** with `telemetry.disable`: exact names, or a name ending in `*` for every name that starts with what is before it. A turned off metric is not sent; it is still measured, so turning it on again on a reload gives its total since the start (2026-12-20). A name that matches none of ours is a config warning, so a typo is seen.
10. **`telemetry` changes on a reload** (2026-12-20, Q18): where the numbers go, how often, their resource and what `disable` leaves out. The place they went before gets them up to the reload. Sums are always running totals; `temporality` is ignored with a warning. Details: [decisions/config-reload.md](decisions/config-reload.md), decision 13.
11. **Profile pages are off by default.** Only the command line turns them on: `--profile-address 127.0.0.1:6060` serves Go's profile pages (`/debug/pprof/`, `/debug/vars`) there for the program's whole life, for finding why a proxy is slow, with a warning at start because they have no password. No config can turn them on; `telemetry.pprof`, which did until 2026-12-29, is only warned about. Details: [decisions/profile-pages.md](decisions/profile-pages.md).

Chosen without a question: the certificate expiry is a time, not "days left", so it does not change every day; telemetry is sent on the same timing as the exporters; when the telemetry receiver itself is down only the warning lines show it.

## No exporter state (Peter, 2026-12-27)

`hotline.exporter.up` is no longer sent. When the receiver is down, its state cannot reach it, so the number says nothing in the one case it was made for. A failing exporter shows in `hotline.exporter.dropped`, `hotline.exporter.queue.size` and `hotline.exporter.queue.oldest.age`, and the control plane sees a proxy that sends nothing by the data that stops arriving. A config that names it in `telemetry.disable` now gets the warning for a name that matches none of the proxy's metrics.

## No reload state (Peter, 2026-12-27)

`hotline.config.reload_failed` is no longer sent. A proxy run by the control plane tells it over OpAMP whether each config was applied or failed, with the reason, and the control plane shows that; it needs no data in the observability source. A failed reload is still a warning in the log. A proxy with a config file and no control plane shows a failed reload only in its log. A config that names the metric in `telemetry.disable` now gets the warning for a name that matches none of the proxy's metrics.

## No server duration (Peter, 2026-12-27)

`http.server.request.duration` is no longer sent. It held the same time as the call metric `http.client.request.duration`, the record's `hotline.timing.total_us`, and that one now carries `hotline.ingress` too, so a chart of one proxy's slowest calls has a line per ingress from it, with finer buckets and the slowest call of each series as an exemplar. What is lost is the split of the time by status and error type; `http.client.requests` still counts calls by both. The time now goes to the OTLP exporters that send metrics, not to the `telemetry` section, so a proxy with no such exporter has no latency number. A config that names it in `telemetry.disable` now gets the warning for a name that matches none of the proxy's metrics.
