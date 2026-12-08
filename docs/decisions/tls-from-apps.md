# TLS from apps decisions (Peter, 2026-10-28)

*Since [listeners.md](listeners.md) (2026-11-13), every `listen.*` section is a named listener under `listeners`, `listen.admin` is the top-level `admin` section, and `issuers` is `certs`; the old keys are only warned about. The names below are as they were when decided.*

Full wording in [docs/proxy-tls-from-apps.md](../proxy-tls-from-apps.md).

1. With `listen.tls` set, the proxy port accepts only TLS.
2. Certificate and key are PEM files; on Kubernetes a Secret, usually from cert-manager.
3. Hotline builds nothing for apps to trust the proxy and never makes its own certificate; customers use their own certificate authority.
4. The files are re-read when they change; a broken new pair keeps the old one. Since 2026-10-31 through the shared config reload (file check every 5 seconds, or SIGHUP).
5. Client certificates (mutual TLS) come later, with caller authentication.
6. TLS 1.2 and 1.3 only, Go's default ciphers, nothing to configure.
7. Only HTTP/1.1 over TLS for now; HTTP/2 comes with the Host header ingress. *HTTP/2 over TLS came with the Host header ingress (slice plan).*
8. No record field for it; the proxy's own health data says it once. Changed 2026-10-29: the TLS setup time is recorded as `hotline.timing.app_tls_us`.
9. A missing, broken, mismatched or expired certificate stops the proxy at start. A failed app TLS setup is a debug log line and, later, a count in health data. *The count is `hotline.app_tls.failures` (proxy telemetry 5). Changed 2026-12-08 (Q35, Peter: "remove those debug logs"): the debug lines are gone on every ingress, as debug is off by default and the count already says what kind failed and on which ingress; a failed CONNECT tunnel still has its short record. The count keeps no integration, which would make it high in cardinality (Peter). Revisit if someone needs to find which app or address keeps failing TLS on the TLS port or a transparent ingress.*
10. The warning before the proxy's own certificate expires comes with the health data. *Done as `hotline.certificate.not_after` (proxy telemetry 5).*

## The post-quantum key exchange is pinned by tests (Peter, 2026-12-04)

From `post-quantum/requirements.md` in the project files, item 5. The NSA advisory of 2026-12-02 asks for a post-quantum key exchange first, as recorded traffic can be decrypted later.

- The proxy sets no `CurvePreferences`, so Go's default, which leads with X25519MLKEM768 (today's X25519 mixed with ML-KEM, built to stay safe against a quantum computer), is used with apps on the `tls` part, inside CONNECT tunnels and with vendors. Scenarios in `tls-from-apps.feature` and `connect.feature` pin it: an app and a vendor that accept only X25519MLKEM768 still connect. A change that drops it fails them.
- Revisit if a vendor or app cannot handle the larger hello X25519MLKEM768 makes.

## Tripwires (2026-11-25)

- Confirmation: every TLS setting in `src/hotline-proxy` asks for TLS 1.2 at least (`MinVersion: tls.VersionTLS12`), and none lists ciphers.
- Revisit if a customer needs client certificates, or a rule such as FIPS asks for a chosen list of ciphers.
