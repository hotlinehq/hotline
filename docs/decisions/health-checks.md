# Health check decisions (Peter, 2026-10-31)

*Since [listeners.md](listeners.md) (2026-11-13), every `listen.*` section is a named listener under `listeners`, `listen.admin` is the top-level `admin` section, and `issuers` is `certs`; the old keys are only warned about. The names below are as they were when decided.*

Full wording in [docs/proxy-health-checks.md](../proxy-health-checks.md).

1. `/readyz` says no (503) only before the first config has loaded, while the proxy port is not listening, while the proxy is idle (7), and from the first stop signal on. Never because a reload failed or an exporter is down: one bad shared config edit would otherwise take every copy out of service.
2. `/livez` says no only when the proxy is stuck.
3. After the stop signal the proxy still takes new calls for `--drain-delay` (5 seconds, inside the 25 second stop limit), since Kubernetes needs a moment to stop sending calls and our image has no shell for `sleep`. A second signal skips it.
4. No `listen.admin` means no health checks and one warning; the proxy still runs.
5. Plain HTTP, only `/livez` and `/readyz`, no records. No detail page: the state of each part comes with the proxy's own telemetry, a chapter of its own.
6. The end-to-end tests pass `--drain-delay 0s` unless a scenario sets it, so they stop at once.
7. An idle proxy, whose config has no listeners, is alive but not ready: `/readyz` says no until a config with listeners is in use (Peter, 2026-12-21: "alive not ready"). So a rollout whose tags match no config waits, while the old copies keep taking calls. A startup probe asks `/livez`, not `/readyz`, or Kubernetes would restart an idle proxy over and over (code review). Revisit if apps must start before anyone has written a config for their proxy.

## Tripwires (2026-11-25)

- Confirmation: `/readyz` in `internal/proxy/proxy.go` looks only at whether the proxy is stopping or idle, never at failed reloads or exporters.
- Revisit if a deployment needs a copy taken out of service when its exporter is down, or Kubernetes needs more than the 5 second drain delay.
