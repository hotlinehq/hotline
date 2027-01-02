# Health check decisions (Peter, 2026-10-31)

*Since [listeners.md](listeners.md) (2026-11-13), every `listen.*` section is a named listener under `listeners`, `listen.admin` is the top-level `admin` section, and `issuers` is `certs`; the old keys are only warned about, and since 2027-01-02 as any name that is not a setting, with no word on the new one. The names below are as they were when decided.*

Full wording in [docs/proxy-health-checks.md](../proxy-health-checks.md).

1. `/readyz` says no (503) only before the first config has loaded, while the proxy port is not listening, while the proxy is idle (7), and from the first stop signal on. Never because a reload failed or an exporter is down: one bad shared config edit would otherwise take every copy out of service.
2. `/livez` says no only when the proxy is stuck.
3. After the stop signal the proxy still takes new calls for `--drain-delay` (5 seconds, inside the 25 second stop limit), since Kubernetes needs a moment to stop sending calls and our image has no shell for `sleep`. A second signal skips it.
4. No `listen.admin` means no health checks and one warning; the proxy still runs. *Replaced by decision 8 (2026-12-30).*
5. Plain HTTP, only `/livez` and `/readyz`, no records. No detail page: the state of each part comes with the proxy's own telemetry, a chapter of its own.
6. The end-to-end tests pass `--drain-delay 0s` unless a scenario sets it, so they stop at once.
7. An idle proxy, whose config has no listeners, is alive but not ready: `/readyz` says no until a config with listeners is in use (Peter, 2026-12-21: "alive not ready"). So a rollout whose tags match no config waits, while the old copies keep taking calls. A startup probe asks `/livez`, not `/readyz`, or Kubernetes would restart an idle proxy over and over (code review). Revisit if apps must start before anyone has written a config for their proxy.

8. **Only the command line sets the admin port** (Peter, 2026-12-30, from the config page review, Q5). The flag is `--admin-address`: `tcp://:8081` unless set, `tcp://host:port` or `unix://path` like a listener's address, and empty for none. It is plain HTTP only, never TLS. The port opens when the program starts, before any config, and stays open for the program's whole life, so a proxy waiting for the control plane answers on the same port as a running one, and the port that took "waiting" checks on `:8081` is gone. A wrong value is a usage error (exit code 2) and a busy port stops the program (exit code 1). An `admin` section in a config is ignored with a warning that names the flag, so a config of before still loads (since 2027-01-02 the warning is the one of any name that is not a setting). Why: the health checks belong to whoever deploys the proxy, as the Kubernetes probes name the port, so a config the control plane writes must never move or close it. Upgrade the proxies before the control plane: a proxy of an older build reads its admin port from the config, and closes it on the first config the new control plane sends, which has none. Revisit if a deployment needs TLS or a client certificate on the health checks, or needs to move the port without a restart.

## Tripwires (2026-11-25)

- Confirmation: `/readyz` in `internal/proxy/health.go` looks only at whether the proxy is stopping or idle, never at failed reloads or exporters.
- Revisit if a deployment needs a copy taken out of service when its exporter is down, or Kubernetes needs more than the 5 second drain delay.
