# Proxy telemetry decisions (Peter, 2026-10-31)

Full wording in [docs/proxy-telemetry.md](../proxy-telemetry.md).

1. Metrics only, to `telemetry` only. No `telemetry` section: nothing measured, one warning at start.
2. No label grows with traffic: never by integration, vendor, host, URL or route.
3. Standard names where they exist, even "development" ones: `otel.sdk.*` for queues and sends, `http.server.active_requests`, `http.server.request.duration` (seconds, standard labels, no `http.route`). Our own: `hotline.proxy.overhead` (seconds, by ingress, 8 fixed limits from 0.00005 to 0.1). *Replaced for `http.server.request.duration` by "No server duration" (2026-12-27), below.*
4. State as 1 or 0 gauges: `hotline.exporter.state`, `hotline.config.reload.last_success`, `hotline.config.restart_needed`; plus `hotline.config.reloads` and `hotline.config.info`.
5. Certificates: `hotline.certificate.not_after`, a time; failed app TLS setups: `hotline.app_tls.failures`.
6. The Go runtime numbers, from the OpenTelemetry contrib module.
7. Every metric can be turned off with `telemetry.disable` (exact name or ending in `*`); an unknown name is a warning.
8. The dropped records and reload warnings stay in the log.
9. `http.server.request.duration` carries exemplars (Q31, Peter, 2026-12-08): the call is measured with its record's trace on the context, so each bucket keeps the trace id of the latest sampled call that fell in it, and Grafana opens that call's trace from the chart. Revisit if: exemplars make the export noticeably larger. *Replaced for `http.server.request.duration` by "No server duration" (2026-12-27), below.*

Reworked with Peter on 2026-11-01, from 27 metrics to 14: no unit on 1 or 0 gauges (no `_ratio`); `hotline.exporter.up`, `.queue.size`, `.sent`, `.dropped` replace `otel.sdk.*` and `hotline.exporter.state`; config is only `hotline.config.reload_failed` and `hotline.config.restart_needed`; `hotline.proxy.overhead` and the info metrics are gone; four Go numbers; every metric has a description and a unit Grafana can chart. Points 3 and 4 above are replaced by this.

## No metrics to exporters (Peter, 2026-11-21)

Replaced by "Call metrics to exporters" below (Peter, 2026-12-19): points 1, 3 and 4 no longer hold.

1. The `hotline.requests` counter is removed: exporters get records and spans only. There was no use case yet, and the control plane works out counts and latencies from the records. Revisit if: no metrics at all should leave the proxy.
2. The proxy's own telemetry stays, and no number in it is ever split by integration.
3. `metricInterval` and `temporality` under an exporter are ignored, with no error and no warning, since only edge versions exist so far. Revisit if: a stable release ships and old configs need a clear message.
4. The setting lives on `config.Telemetry` (`MetricInterval`), not on `config.Exporter`, so an exporter cannot carry a setting it ignores. Its `Delta` is gone (Peter, 2026-12-20): the proxy's own sums are always running totals, and `telemetry.otlp.temporality` is ignored with a warning. See config-reload.md, decision 13.

## Call metrics to exporters (Peter, 2026-12-19)

Working out counts and latencies from the records on the fly is an optimisation for later; the proxy now sends them itself. Requirements and the questions behind them: `control-plane/proxy-call-metrics/requirements.md` in the project files.

1. Every OTLP exporter gets `http.client.requests`, a counter, and `http.client.request.duration`, an exponential histogram in seconds, over `/v1/metrics`. `file` and `console` get none. (Q2, Q3, Q6)
2. The counter's attributes: `hotline.integration.id`, `server.address`, `url.template`, `http.request.method`, `http.response.status_code` and, on a failed call only, `error.type`. The histogram's: the same, without status and `error.type`. A call of no known integration has `hotline.integration.state` in place of the ID, so made-up IDs do not take the series of real integrations (2026-12-24). `server.address` is on every record that has a host, minimal records too. (Q1, Q5, Q10) *The histogram also has `hotline.ingress` since 2026-12-27, see "No server duration" below.*
3. Each OTLP exporter has `signals: [logs, traces, metrics]`, all three by default. An exporter without logs gets no ledger batch records, and one without logs and traces needs no disk queue. (Q8, Q9)
4. Running totals sent once a minute by default, from `metricInterval` and `temporality`, which now mean something under an exporter. (Q4)
5. `service.namespace` is always `hotline` on every signal, the proxy's own telemetry too, and a config that sets it is refused. Grafana Cloud keeps no `otel_scope_name` label, so the namespace is what finds Hotline's metrics. (Q11)
6. A series with no call for `dropIdleSeriesAfter` (10 minutes) is forgotten and starts again at 0. Past `maxSeriesPerMetric` (2 000), new series share one `otel.metric.overflow=true` series. (Q12, Q13)
7. The proxy keeps the series itself, `internal/callmetrics` with the histogram in `internal/exponential`, instead of the OpenTelemetry SDK, which cannot forget an idle series. The histogram's tests are ported from the SDK and from go-expohisto; where they disagree, the SDK wins: a very small number gets its true bucket, and a number that would need a scale below -10 is refused. (Q14)
8. Revisit if: series counts grow past what the stack's pricing covers, or the control plane computes the metrics from the records on the fly.

## No exporter state (Peter, 2026-12-27)

`hotline.exporter.up` is removed: a receiver that is down never gets the 0, and the lost and waiting counts already show a failing exporter. The reason is in [docs/proxy-telemetry.md](../proxy-telemetry.md). The tripwire below guards it. Revisit if an exporter can fail in a way that loses nothing and leaves no item waiting.

## No reload state (Peter, 2026-12-27)

`hotline.config.reload_failed` is removed: the control plane learns of a failed config over OpAMP, with the reason, so its details need no metric, and the log keeps the warning. The reason is in [docs/proxy-telemetry.md](../proxy-telemetry.md). Revisit if proxies with a config file and no control plane need a failed reload on a board.

## No server duration, and the ingress on the call duration (Peter, 2026-12-27)

`http.server.request.duration` is removed, and `http.client.request.duration` gets `hotline.ingress`. Both held the record's `hotline.timing.total_us`, so one histogram is enough; the call one has finer buckets and exemplars, and the ingress gives the control plane's chart of a proxy's slowest calls a line per ingress (proxy health Q81 and Q87). Its exemplars stay as they were: the slowest call of each series, per send. The split of the time by status and error type is lost; the count keeps both. The time now goes only to OTLP exporters whose `signals` include `metrics`, not to the `telemetry` section: a proxy with no such exporter has no latency number. Proxy configs of the control plane always have one (decision 48 of the control plane). This replaces decision 9 above, and point 2 of the call metrics gains the ingress on the histogram. Revisit if the ingress grows the call series past what the stack's pricing covers, or a proxy with no metrics exporter needs its latency on a health board.

## Processor time (Peter, 2026-12-27)

`process.cpu.time` is sent to `telemetry`, as the standard names it (a release candidate there): seconds the processor spent on the proxy since it started, by `cpu.mode` `user` and `system`. The proxy details chart reads its rate, the share of one processor in use (proxy health Q83). The Go runtime module has no processor time, and the contrib host module would bring a library that reads the system's own files, so the proxy reads it with one system call, `getrusage`, the same on Linux and macOS, where it runs. It reads it through a small adapter, `Options.ProcessorTime`, with two versions: the system's reading, and one in memory that holds given numbers, so the scenarios check the exact seconds sent from outside the proxy (Peter, 2026-12-28, proxy health Q95). Revisit if the proxy is built for Windows, which has no such call, or the standard renames it.

## Every own metric can be named in `disable` (2026-12-29)

The list of the proxy's own metrics, which `telemetry.disable` is checked against, missed the spec check, panic and integration metrics: naming one was warned about as matching nothing, though the proxy turned it off. The list now has them, and a scenario names each. The control plane reads the same list to refuse turning off a metric the proxy details read (control plane decision 53, Q100). Revisit if a new own metric is added: it goes on the list too.

## Tripwires (2026-11-25)

- Confirmation: no proxy code names `hotline.requests`.
- Confirmation: no proxy code names `hotline.exporter.up`, `hotline.config.reload_failed` or `http.server.request.duration` (2026-12-27).
- Revisit if: see the Revisit if lines in the decisions above.
