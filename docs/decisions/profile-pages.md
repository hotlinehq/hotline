# Profile pages decisions (Peter, 2026-11-07)

*Since [listeners.md](listeners.md) (2026-11-13), every `listen.*` section is a named listener under `listeners`, `listen.admin` is the top-level `admin` section, and `issuers` is `certs`; the old keys are only warned about, and since 2027-01-02 as any name that is not a setting, with no word on the new one. The names below are as they were when decided.*

Full wording in [features/profile-pages.feature](../../src/hotline-proxy/internal/proxy/features/profile-pages.feature).

1. `telemetry.pprof: true` serves Go's profile pages on the admin port: `/debug/pprof/` (processor, memory, goroutines and so on) and `/debug/vars` (the exact total of bytes handed out). No section of its own: it sits in the existing `telemetry` section, and works without a `telemetry.otlp` exporter.
2. Off by default. The admin port has no password and a processor profile makes the proxy work extra, so the proxy logs one warning at start when it is on.
3. On without `listen.admin` is a config warning, and there are no pages.
4. Changing it takes effect on a reload, which starts the admin port again with or without the pages (config-reload.md, decision 9, 2026-12-20). It needed a restart before.
5. The load test turns it on by writing it into the config it generates. The old `-tags loadprofile` build and `HOTLINE_LOAD_PPROF_ADDR` are gone.
6. Sending profiles to a profile store (Pyroscope) is not part of the proxy. OpenTelemetry has no stable profiles signal in the Go SDK yet, no vendor library and no Grafana Alloy in the product: OpenTelemetry stays the facade, and a Collector (contrib) is the only middle piece if one is needed. The load test may upload its saved files by itself later.

## Only the command line turns them on (Peter, 2026-12-29, proxy health Q101)

This replaces points 1 to 5 above.

1. `--profile-address 127.0.0.1:6060` on `hotline-proxy run` serves the profile pages at that address, for the program's whole life. No config can turn them on, from a file or from a control plane, as one config of a control plane goes to many proxies.
2. They are never on the admin port, whose address a config sets: the person who starts the proxy picks who can reach them, such as this machine only. The proxy logs a warning at start, as they have no password. An address it cannot listen on stops it at start.
3. One wait on a lock in 100 is sampled while they are served, for the mutex page.
4. `telemetry.pprof`, which turned them on until then, is only a warning that names the new option, so a config of then still loads. An empty value says nothing, so it is ignored without a warning. *Since 2027-01-02 the warning is the one of any name that is not a setting, as old names are not kept.*
5. The load test starts the proxy with the option. A build from before it lacks the option, so the runner asks the build's help first and writes `telemetry.pprof: true` for an older one, which serves the pages on its admin port as it did.

## Tripwires (2026-11-25)

- Confirmation: the profile pages are served only with `--profile-address`, and the proxy then logs one warning (`serveProfilePages` in `cmd/profile.go`).
- Revisit if the OpenTelemetry Go SDK gets a stable profiles signal, or the proxy runs where its command line cannot be changed.
