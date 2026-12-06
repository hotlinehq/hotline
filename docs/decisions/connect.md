# CONNECT ingress decisions (Peter, 2026-10-29)

*Since [listeners.md](listeners.md) (2026-11-13), every `listen.*` section is a named listener under `listeners`, `listen.admin` is the top-level `admin` section, and `issuers` is `certs`; the old keys are only warned about. The names below are as they were when decided.*

Full wording in [docs/proxy-connect.md](../proxy-connect.md). Why: a proxy deployed apart from the apps needs the hop to it encrypted, with no change in the app.

1. The certificate authority comes from the customer: an `issuers` section names each certificate authority with its `cert` and `key` files, and `listen.connect: { issuer: name }` picks one (Peter, 2026-11-08; the inline `listen.connect: { cert, key }` is removed and refused at start). Re-read on change (since 2026-10-31 through the shared config reload). Without it, `CONNECT` gets `501`.
2. Hotline builds nothing for apps to trust the certificate authority; the setup guide shows how per language.
3. Every host is intercepted; pinned hosts go in `NO_PROXY`. No blind tunnel.
4. The integration ID comes from `Proxy-Authorization` on the `CONNECT`, for the whole tunnel; one inside is ignored. `CONNECT` works on plain and TLS ports.
5. Host certificates: made on first use, memory only, 24 hours.
6. HTTP/2 and HTTP/1.1 inside the tunnel. `CONNECT` over HTTP/2 works too: the tunnel is that `CONNECT`'s own stream, so many tunnels share one connection (Peter, 2026-10-30).
7. Calls go to the `CONNECT` host and port; another host gets `421`.
8. One record per call, `hotline.ingress=connect`; `hotline.timing.app_tls_us` on the first call of each connection; an app that doesn't trust the certificate authority gets a minimal record with `tls_untrusted_by_app`.
9. `hotline.timing.app_tls_us` also on TLS from apps (changes TLS from apps decision 8).
10. The certificate authority is made only for Hotline; files that are not a certificate authority stop the start; over a year gets a warning.
11. Plain HTTP inside a tunnel is allowed, handled like a forward proxy `http` call.

Found while building: Go's client offers HTTP/2 to an `https` proxy address and then speaks HTTP/1.1, so the proxy sets up TLS with apps itself and picks the HTTP version from the app's first bytes.

## Weak authority keys get a warning (Peter, 2026-12-04)

From `post-quantum/requirements.md` in the project files, Q3. The NSA advisory of 2026-12-02 is read as putting 256-bit elliptic curves in doubt, and whoever breaks the interception authority's key can pose as any vendor to the apps that trust it.

- The proxy, `validate` and each reload warn when a certificate in the file of an authority that signs (every part that signs: `connect`, transparent, capture, and `tls` or `admin` in mode sign) has an Ed25519, P-256 or RSA key below 3072 bits. It still starts: public issuers do not offer ML-DSA authorities yet. `vault.StrengthOf` decides what is weak, the same rule verify's `batch_key_weak` uses. Chosen over accepting quietly and over refusing, which would stop existing configs. A cert used by several parts gets one line per part.
- Revisit if a customer wants a strict mode: then a setting turns the warning into a refusal.
- Certificates the proxy makes for a host have an ML-DSA-87 key when every certificate in the authority's file has an ML-DSA key (`vault.ChainPostQuantum`, the rule verify uses, worked out once per authority) and Go's `hello.SupportsCertificate` accepts the ML-DSA-87 certificate for the app's hello, and a P-384 key otherwise, in place of P-256. The choice follows Go's own `Config.Certificates`: candidates in order, the first that `SupportsCertificate` accepts, the last unchecked; this replaced a hand-written check of TLS 1.3 and the offered schemes, so Go's rules (version both sides use, schemes, server name) apply (Peter, 2026-12-04). The ML-DSA-87 certificate is made only when the hello offers ML-DSA-87, as Go's autocert looks at the hello before making a certificate: browsers do not offer it yet, and making one for nothing cost 2.8 ms per new host against 1.1 ms for P-384 alone, plus about 100 KB, spent on every app that cannot use it (review of PR 275; Peter, 2026-12-04). A client that offers ML-DSA-87 on purpose still costs one ML-DSA-87 certificate per new host, as before. Revisit if most apps offer ML-DSA-87: the test then saves nothing. The proxy makes one key of each kind when it starts using an authority (at start or after a reload), and every host certificate of that kind uses it; keys never leave memory. This answers a review finding that an app inventing host names made the proxy create a new ML-DSA-87 key for each one: clients check a certificate's name, dates and signature, never whether another site shares its key, and mitmproxy has long done the same. Measured on a cloud machine, a new ML-DSA-87 host now costs about 1.2 ms in place of 1.6 ms, as only the signature remains (Q1 and Q2, Peter, 2026-12-06). No limit on new certificates per second: signing still costs work for every invented name. Revisit if a flood of invented host names is seen to slow the proxy, since only a limit puts a ceiling on that work. A host keeps one certificate of each kind, in ranges of slots of their own, 4,096 for each kind (Q3, Peter, 2026-12-06): a kept ML-DSA-87 certificate takes about 14 KB with the key shared, against about 112 KB before, so all 4,096 take about 56 MB. A new certificate is signed outside the lock, so other handshakes do not wait for it. Go's check also asks that the certificate match the server name the app sends, so a tunnel to an IP address whose app offers ML-DSA-87 and names a host gets P-384, after an ML-DSA-87 certificate is made and kept for it; an app that checks names refuses either certificate there anyway. Not covered by a scenario: an app on TLS 1.3 that does not offer ML-DSA-87, since Go's client always offers it, and that server name mismatch. ML-DSA under a weaker authority would add nothing, as whoever breaks the authority can make another certificate (Q4, Peter: "we must adapt to the new world").
- Revisit if all the apps a customer runs accept ML-DSA: then drop the P-384 fallback.

## Tripwires (2026-11-25)

- Confirmation: host certificates live 24 hours (`leafLife` in `connect.go`) and `connect.go` does not import `os`, so they are never written to disk; a tunnel's bytes are relayed unread only for hosts on a `passthrough` list.
- Revisit if an app pins certificates and cannot use `NO_PROXY`, or the host certificates kept in memory grow large because apps call many hosts.
