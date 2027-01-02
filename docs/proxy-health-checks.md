# Health checks on the admin port

Agreed with Peter on 2026-10-31. Tests: `src/hotline-proxy/internal/proxy/features/health-checks.feature` (end to end, against the built program) and the admin row in `features/config.feature`.

## What it does

Kubernetes asks each copy of the proxy two questions over plain HTTP, on the admin port, never on the proxy port. Only the command line sets it, with `--admin-address` (Peter, 2026-12-30): `tcp://:8081` unless set, `tcp://host:port` or `unix://path`, and empty for none.

- `GET /livez`: "is the process alive?" If the answer is no, Kubernetes restarts the proxy.
- `GET /readyz`: "should I send you calls?" If the answer is no, Kubernetes stops sending new calls to this copy but leaves it running.

Yes is `200`, no is `503`. `HEAD` works too. Any other path gets `404`, any other method `405`. Health check calls make no records and no counts. The answer is only a yes or a no: the state of each part comes with the proxy's own telemetry: [proxy-telemetry.md](proxy-telemetry.md).

## Decisions (Peter, 2026-10-31)

1. `/readyz` says no only before the first config and all its specs have loaded and the proxy port listens, while the proxy is idle because its config has no listeners (Peter, 2026-12-21), and from the first stop signal on. The admin port opens when the program starts, before any config, and stays open for its whole life (Peter, 2026-12-30). A busy or wrong `--admin-address` stops the program at once. A Kubernetes startup probe asks `/livez`: with `/readyz` it would restart an idle proxy over and over.
2. A failed config reload will never make `/readyz` say no; the proxy keeps the last good config. Every copy usually reads the same file, so one bad edit would otherwise take every copy out of service at once. (Reload itself is a later chapter.)
3. A bad config at start stops the proxy (exit code 1), so a rollout with a bad config halts while the old copies keep serving. A proxy that gets its config from the control plane waits instead, for the control plane or for a good config, and answers on the admin port meanwhile: `/livez` yes and `/readyz` no, so such a rollout halts too (Peter, 2026-12-22, [connect-a-proxy.md](connect-a-proxy.md)).
4. An exporter that is down never makes `/readyz` say no.
5. On the stop signal `/readyz` says no at once, and calls in progress finish.
6. `/livez` says no only when the proxy is stuck: if the admin port answers, the proxy is alive.
7. After the stop signal the proxy keeps taking new calls for `--drain-delay` (5 seconds unless set, part of the 25 second `--shutdown-timeout`), then closes the proxy port. Kubernetes needs a few seconds to stop sending calls to a copy, and our image has no shell for the usual `sleep` before stopping. A second signal skips the wait; `--drain-delay 0s` turns it off.
8. `--admin-address=` (empty) turns the health checks off. An `admin` section in the config, where the admin port was written until 2026-12-30, is ignored with a warning, as any name that is not a setting.
9. Plain HTTP only on the admin port, never TLS (Peter, 2026-12-30). It must never be in a Kubernetes Service or Ingress; only the kubelet (the Kubernetes agent on each machine) calls it. The health checks answer until the very end of a stop.

## Kubernetes probe settings

```yaml
containers:
  - name: hotline-proxy
    args: ["run", "--format", "json", "--config", "/etc/hotline/hotline-proxy.yaml"]
    ports:
      - { name: proxy, containerPort: 8080 }
    livenessProbe:
      httpGet: { path: /livez, port: 8081 }
      periodSeconds: 10
    readinessProbe:
      httpGet: { path: /readyz, port: 8081 }
      periodSeconds: 2
terminationGracePeriodSeconds: 30
```

The same probes work for a sidecar. The admin port (`8081` here) is left out of the Service.
