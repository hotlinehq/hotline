# Probe decisions (Peter, 2026-11-21 and 2026-11-22)

From the spike on finding out why a connection to a vendor fails, in the project thread. Report, lab test and requirements: `connection-diagnosis/report.md` and `connection-diagnosis/probe-slice-1/requirements.md` in the project files. What the proxy sends: [docs/otel-export.md](../otel-export.md), "Probes".

1. A **probe** is a check of a vendor's host and port after calls to it fail to connect. It finds out which side of the connection the problem is on and sends one record and one trace. It is not a health check (that is `/livez` and `/readyz`, and later the vendor health check, which runs on a schedule and is off by default). The word was chosen over "diagnosis" and "connection probe".
2. What starts one: a call with `error.type` `dns_error`, `dns_timeout`, `connection_refused`, `connection_timeout`, `destination_unavailable`, `tls_certificate_error` or `tls_protocol_error`. Not `destination_ip_prohibited` (the proxy's own rule), and not a failure after the connection worked.
3. One probe per host and port, shared by every integration and api calling it, so thousands of failing calls make one probe. At most one runs for a host and port at a time.
4. Backoff: the first failure probes at once; while calls keep failing the next is due after `backoff.first` (1m), then the wait doubles up to `backoff.longest` (15m). The schedule ends when a call to the host and port connects, or when none has failed for `backoff.quietAfter` (15m). The next probe starts only when a call failed since the last one, so a vendor nobody calls is not probed.
5. Probes run on 2 workers, off the call path. The call gets its `502` or `504` at once, as before.
6. Slice 1 asks three questions with the code calls already use (the same resolver, dialer, internal address guard and certificate authorities): `name_resolves`, `port_accepts_us` and `tls_works`, each `yes`, `no` or `not_checked`, with evidence lines. Each step waits at most `probeTimeout` (2s). It sends no HTTP request. Questions after the first "no" are `not_checked` and have no span.
7. `hotline.probe.side` is the side of the first "no": `our_side`, `between`, `vendor_side`, or `none`. The verdicts are `dns_name_not_found`, `dns_failed`, `refused_by_vendor`, `no_answer`, `unreachable`, `tls_cut_by_vendor`, `tls_certificate_failed`, `tls_failed` and `reachable_now`.
8. The record has event name `hotline.probe`, severity WARN (INFO for `reachable_now`), and the verdict as a plain sentence in its body. It goes into the ledger on its own chain, `hotline.probe`, which a reload keeps, and `hotline-proxy verify` checks it.
9. The trace: a root span `probe`, linked to the call span of the failed call that made it due, and one span per question asked.
10. Every call record links to the latest probe of its host and port while the schedule runs, failed or not: `hotline.probe.record_hash` and `hotline.probe.trace_id`. A failed call also gets `hotline.probe.side`, `hotline.probe.verdict` and `hotline.probe.time`. With no probe finished, or once the vendor recovered, nothing is attached (Peter, 2026-11-22).
11. Config, per api only, on by default (Peter, Q2): `probe: { enabled, backoff: { first, longest, quietAfter }, probeTimeout }`. A wait that is zero or less, or `first` longer than `longest`, makes the config invalid. An unknown setting, and a `probe` section on an integration, is a warning and is ignored, as for every other setting. Hosts outside the apis use the defaults.
12. Two apis on one host: the more careful setting wins: off when either is off, and the longer of each wait.
13. A reload keeps each schedule. New settings apply from the next wait: the wait already set runs out first. Turning the probe off ends the schedule at the next failure or due time.
14. The console prints one line: the time, `PROBE`, the host and port, the side and the sentence.
15. The file exporter writes the body as `body`, and a span's links as `links`, each with `trace_id` and `span_id`. The ledger's trace hash does not cover links yet.
16. The shop example on Floci ends with a call to SQS on a closed port, on purpose, so a probe shows in Grafana Cloud.
17. Later slices: our public IP, `egressIPLookup`, `allowedEgressIPs` and the control address, then the vendor health check.

## Slice 2: path probes (Peter, 2026-11-22)

Requirements: `connection-diagnosis/probe-slice-2/requirements.md` in the project files.

18. Two more questions, from our side outwards: `path_reaches_vendor` ("Does the network path reach the vendor?") and `host_up` ("Is the vendor's machine up?"). The order is `name_resolves`, `path_reaches_vendor`, `host_up`, `port_accepts_us`, `tls_works`, and the side is still that of the first "no".
19. The path is traced only when the vendor's port gives no answer or cannot be reached (Q1). A refusal or a TLS failure sends no path packets.
20. The trace sends packets that may cross 1 router, then 2, and so on, over TCP to the call's port and over UDP to ports from 33434, up to `maxHops` (20, from 1 to 64; two apis on one host take the smaller), and gives up after 3 silent routers in a row. Each packet waits at most `probeTimeout`. Only the vendor IP the probe resolved is traced, never an internal one.
21. `host_up` is yes when the vendor's machine answered the UDP trace ("port unreachable"), else when it answers a ping, where the system allows one (Q2): Linux with `ping_group_range`, as Docker sets it, and macOS. With the packets the probe can send, the path reaches the vendor exactly when its machine answers, so the two questions agree; `host_up` carries the UDP and ping evidence.
22. A "no" from `path_reaches_vendor` points `between`, or `our_side` when the last router that answered has one of our private addresses. With the path traced, a "no" from `port_accepts_us` points to the vendor.
23. New verdicts: `silent_drop_at_vendor` (the machine answers, its port does not), `silent_drop` (silence, naming the last router that answered), `path_stops_on_our_side`, and `rejected_by_firewall` ("administratively prohibited", ICMP 3 with code 9, 10 or 13, naming the firewall). `unreachable` names the router that said so. No confidence field: a guess says "most likely" in its sentence (Q3).
24. Each packet of the trace is a span `hop` under the `path_reaches_vendor` span, with `hotline.probe.hop.ttl`, `.answer`, `.from`, `.icmp_type`, `.icmp_code` and `network.transport`. Child spans, not span events, because the exporters have none and adding them would change the ledger's trace hash.
25. No root and no extra capability: the path probe sender (`internal/probe/pathprobe.go` and its send files; package `internal/pathprobe` until Q15, 2026-12-07, when Peter merged it into probe, its only user) uses an ordinary socket with `IP_RECVERR` on Linux, and the ICMP socket any user may open on macOS, matching each router's error to its packet by the ports it quotes. Elsewhere, and over IPv6, nothing is sent and both questions are `not_checked`, with the reason. New direct dependency: `golang.org/x/net` (BSD), for ICMP.

## Its own package (Peter, 2026-12-07)

26. The probes live in `internal/probe`, apart from the proxy's root. A probe knows the rest only through what it needs: `probe.Network` (look up a name, open one connection), which the proxy fills with the plain resolver and dialer it was given, never the dialer calls use with its tries and trace phases; `probe.Recorder` (`Record`), which the notary is; and the "is this IP internal" rule, passed to `probe.New` as a function, so calls and probes keep one list of internal ranges in `internal/ingress/dial.go`. The proxy keeps two calls: `NoteCall` after each call and `Stop` at shutdown. Since Q14 (Peter, 2026-12-07) a call knows the probes only through `ingress.Prober`, an interface of the one method `NoteCall`, which takes plain values (endpoint, TLS, internal IPs allowed, error type, peer, the call's span) and gives back the record's `hotline.probe.*` attributes; the probes sort the error into an outcome themselves, so ingress does not import probe. From the package map review. Revisit if probes must judge addresses differently from calls.
   Open (Peter, 2026-12-07): the probe still imports the notary, only for `notary.Finished` and `ProbeChain`. Moving `Finished` into `internal/evidence` (passing the config to `Record` as its own argument, and moving the certificate chain with it) is put off until the other packages move.

## Tripwires (2026-11-25)

- Confirmation: probes run on 2 workers (`probeWorkers` in `internal/probe/probe.go`), off the call path.
- Revisit if probes often wait for a free worker, or a vendor complains about the probes, or customers ask for the vendor health check before calls fail.
