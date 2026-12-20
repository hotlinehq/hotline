# Config reload decisions (Peter, 2026-10-31)

*Since [listeners.md](listeners.md) (2026-11-13), every `listen.*` section is a named listener under `listeners`, `listen.admin` is the top-level `admin` section, and `issuers` is `certs`; the old keys are only warned about. The names below are as they were when decided.*

Full wording in [docs/proxy-config-reload.md](../proxy-config-reload.md).

1. One mechanism for every file, with two triggers: a check every 5 seconds (identity, time and size; no full read) and SIGHUP for "now". Kubernetes sends no signal when a mounted file changes.
2. Certificates (`listen.tls`, `listen.connect`) use the same check, replacing the check on each new connection.
3. Watched: exactly the files the last load read or tried to read; a missing overlay is watched until it arrives.
4. Live: integrations, apis, specs, overlays, keys, trace settings, certificates. Restart: listen addresses, adding or removing listen.tls or listen.connect, exporters (Envoy's split). *Replaced by decision 9 (2026-12-20): listeners, the admin port and exporters change live too.*
5. `hotline.config.version` = config file name + `+` + first 12 hex of a SHA-256 over the config, specs and overlays (not keys or certificates).
6. A failed reload is a warning in the log, and counted in the proxy's own telemetry (since 2026-10-31).

## Config from the control plane (Peter, 2026-12-20)

The spike and its 16 answers: `config-reload/opentelemetry-reload-spike.md` and `opamp-requirements.md` in the project files.

7. **Two sources, one at a time.** The config comes from `--config` or from Hotline's control plane over OpAMP (`--opamp-server`), built into the proxy, no extra process. Given both, the proxy refuses to start (Q1, Q9). The other flags: `--opamp-token-env` or `--opamp-token-file` (never a plain token; read again for each connection and sent as `Authorization: Bearer`, Q3, Q15), `--opamp-trust-file`, `--opamp-tag name=value` (the tags the control plane picks a config by, sent as non-identifying attributes), and `--opamp-start-timeout`, 30 seconds unless set (Q10).
8. **What travels.** The server sends the config, specs and overlays, each named by the path the config uses, with the role config, spec or overlay (Q4). No secret travels: the proxy takes no telemetry or connection settings offers (Q13). Every setting may be a plain value, `{ env: NAME }` or `{ file: path }` (Q4, Q14); only the reference goes into `hotline.config.version` (Q5), and a missing one is logged by setting and name, and refuses the config, from either source.
9. **The whole config changes live** (Q7, Q8). A listener whose name and shape stay is kept; one that is new or changed starts on its port, taken over without closing it when the address is the same; a replaced one drains in the background, as at a stop. The same for the admin port. Exporters of a new config start at once; the ones they replace first let go of their files and queue folders, what waits in memory for one with a queueFolder goes to its disk, and the new one sends it from there; an exporter whose queue folder no exporter of the new config names sends what it held from memory instead, so nothing is left on a disk nobody reads (code review). A port no listener uses any more closes at once. What a reload replaced ends when a stop's time does. Two parts still need a restart: the records labels, since every record's hash and the hourly key's certificate cover them, and the `telemetry` section, until Peter decides otherwise.
10. **Replies.** "Applied", with the fingerprint as the attribute `hotline.config.version`, or "failed" with each problem on a line, the old config still in use. A failed reload of the proxy's own files, such as a broken certificate, goes into the health report instead (Q7, Peter), and so does a setting that waits for a restart (code review). A problem names a referenced value by its reference, never by what it holds, as problems go to the control plane (security review).
11. **Transport.** WebSocket, falling back to plain HTTP asked every 5 seconds when the server answers the WebSocket handshake without taking it; a server that cannot be reached is tried again over WebSocket (Q11, Q12). Over the fallback, WebSocket is tried again every minute, so a refusal that passes, such as an expired token, does not keep the proxy off it for good (code review). `ws://` and `http://` are plain, `wss://` and `https://` use TLS.
12. **The config is its own module**, `hotline-proxy-config`, read from a set of named files (`proxyconfig.Files`: the disk, or `NamedFiles` from the server). Building specs is the proxy's adapter in `internal/config` (Q16).

## Tripwires (2026-11-25)

- Confirmation: `cmd/main.go` checks the files every 5 seconds (`checkEvery`) and reloads at once on SIGHUP, through one reload path for every file.
- Revisit if a change must take effect in under 5 seconds, or the check every 5 seconds shows up in a profile, or the records labels must change without a restart, or the control plane's load from the HTTP fallback grows too high (Q12), or outages of the control plane stop new copies from starting when they are needed (Q6).
