# TLS from apps decisions (Peter, 2026-10-28)

*Since [listeners.md](listeners.md) (2026-11-13), every `listen.*` section is a named listener under `listeners`, `listen.admin` is the top-level `admin` section, and `issuers` is `certs`; the old keys are only warned about, and since 2027-01-02 as any name that is not a setting, with no word on the new one. The names below are as they were when decided.*

Full wording in [docs/proxy-tls-from-apps.md](../proxy-tls-from-apps.md).

1. With `listen.tls` set, the proxy port accepts only TLS.
2. Certificate and key are PEM files; on Kubernetes a Secret, usually from cert-manager.
3. Hotline builds nothing for apps to trust the proxy and never makes its own certificate; customers use their own certificate authority.
4. The files are re-read when they change; a broken new pair keeps the old one. Since 2026-10-31 through the shared config reload (file check every 5 seconds, or SIGHUP).
5. Client certificates (mutual TLS) come later, with caller authentication.
6. TLS 1.2 and 1.3 only, Go's default ciphers, nothing to configure. *Changed 2026-12-31: TLS 1.3 or higher only, see below.*
7. Only HTTP/1.1 over TLS for now; HTTP/2 comes with the Host header ingress. *HTTP/2 over TLS came with the Host header ingress (slice plan).*
8. No record field for it; the proxy's own health data says it once. Changed 2026-10-29: the TLS setup time is recorded as `hotline.timing.app_tls_us`.
9. A missing, broken, mismatched or expired certificate stops the proxy at start. A failed app TLS setup is a debug log line and, later, a count in health data. *The count is `hotline.app_tls.failures` (proxy telemetry 5). Changed 2026-12-08 (Q35, Peter: "remove those debug logs"): the debug lines are gone on every ingress, as debug is off by default and the count already says what kind failed and on which ingress; a failed CONNECT tunnel still has its short record. The count keeps no integration, which would make it high in cardinality (Peter). Revisit if someone needs to find which app or address keeps failing TLS on the TLS port or a transparent ingress.*
10. The warning before the proxy's own certificate expires comes with the health data. *Done as `hotline.certificate.not_after` (proxy telemetry 5).*

## The post-quantum key exchange is pinned by tests (Peter, 2026-12-04)

From `post-quantum/requirements.md` in the project files, item 5. The NSA advisory of 2026-12-02 asks for a post-quantum key exchange first, as recorded traffic can be decrypted later.

- The proxy sets no `CurvePreferences`, so Go's default, which leads with X25519MLKEM768 (today's X25519 mixed with ML-KEM, built to stay safe against a quantum computer), is used with apps on the `tls` part, inside CONNECT tunnels and with vendors. Scenarios in `tls-from-apps.feature` and `connect.feature` pin it: an app and a vendor that accept only X25519MLKEM768 still connect. A change that drops it fails them.
- Revisit if a vendor or app cannot handle the larger hello X25519MLKEM768 makes.
- *Changed 2026-12-31, see below: the proxy now sets `CurvePreferences` itself.*

## TLS 1.3 everywhere, and no 256-bit curve alone (Peter, 2026-12-31)

From the post-quantum review after the US government statements of 2 and 3 December 2026 (`post-quantum/review-2026-12-31.md` in the project files, Q2 to Q6). TLS 1.2 cannot use a post-quantum key exchange (how the two ends agree on a secret key), so recorded traffic could be read later, and 256-bit elliptic curves (X25519, P-256) are in doubt.

11. Every TLS connection of the proxy needs TLS 1.3 or higher (`proxyconfig.MinTLSVersion`): the `tls` part and every listener that signs (CONNECT, transparent, capture, admin), vendor calls, the probe, OTLP exporters and OpAMP. No peer of ours still uses TLS 1.2 (Peter). An app on TLS 1.2 counts as `tls_version` in `hotline.app_tls.failures`; a vendor on it fails the call with `tls_protocol_error`; a collector on it gets nothing.
12. With apps, vendors and the probe the proxy takes the mixed ML-KEM key exchanges first (X25519MLKEM768, SecP256r1MLKEM768, SecP384r1MLKEM1024), then plain P-384 as the only fallback (`proxyconfig.CurvesWithP384`). Plain X25519 and P-256 are refused. Exporters and OpAMP take the mixed ones only (`proxyconfig.PostQuantumCurves`), as the customer runs both ends. Peter asked for P-384 as a fallback: it answers the doubt about 256-bit curves, though not a future quantum computer.
13. Every record, minimal ones too, names the key exchange of each side: the standard `tls.curve` for the vendor, `hotline.app_tls.curve` for the app, by IANA name (`secp384r1` for plain P-384). Both are labels on `http.client.requests`, so the control plane counts fallbacks per integration and vendor. A handshake with no call after it is not counted, and neither is a request the proxy refuses before forwarding it (its short record has no curve). Inside a tunnel the app's key exchange is that of TLS inside the tunnel, or of the TLS port's connection for plain HTTP in a tunnel opened there. Chosen over records only and over a new metric (Q6).
14. The lists live in `hotline-proxy-config`, beside `StrengthOf`. The vendor transport gets its TLS setup from the wiring (`egress.NewTransport` takes a `*tls.Config`), so `egress` keeps depending on `clock` alone.

- Not covered by a scenario any more: a host's ML-DSA-87 and P-384 certificates side by side. Go's client always offers ML-DSA on TLS 1.3, and the only way to make it ask for P-384, TLS 1.2, is now refused. A P-256 authority still covers the P-384 host certificates.
- Revisit if a customer's collector, a vendor or an app cannot do TLS 1.3 (11), if the call count shows no P-384 fallback for a month: then mixed ML-KEM only everywhere (12), or if the extra labels make too many series (13).

## Tripwires (2026-11-25)

- Confirmation: every TLS setting in `src/hotline-proxy` asks for TLS 1.3 at least (`proxyconfig.MinTLSVersion`), and none lists ciphers. `decisions.feature` checks that no proxy code names TLS 1.0, 1.1 or 1.2.
- Revisit if a customer needs client certificates, or a rule such as FIPS asks for a chosen list of ciphers.
