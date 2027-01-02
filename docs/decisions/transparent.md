# Transparent ingress decisions (Peter, 2026-11-08)

*Since [listeners.md](listeners.md) (2026-11-13), every `listen.*` section is a named listener under `listeners`, `listen.admin` is the top-level `admin` section, and `issuers` is `certs`; the old keys are only warned about, and since 2027-01-02 as any name that is not a setting, with no word on the new one. The names below are as they were when decided.*

Full wording in [docs/proxy-transparent.md](../proxy-transparent.md).

1. A port of its own, `listen.intercept`, with `address`, `issuer` (a name from `issuers`), `integration` (default not-passed), `passthrough` and `ech.relay` (both empty by default).
2. The target is the site name in the handshake, else the original destination IP; port is the original port, else 443.
3. ECH is answered as the outer name with no ECH keys; the client retries without it. A fake ECH marker (GREASE) looks the same in the first message, so the proxy no longer closes on a marker: it handles the handshake like any other, and records `ech_rejected` only when the client hangs up with the "ECH required" alert (Peter, 2026-12-20, Q1). This is what Envoy, HAProxy, nginx and mitmproxy do, and what RFC 9849 asks of a server without ECH keys. A marker with no site name is fake, so the original destination stands in for the name. The tests play Chrome with the uTLS library, used only in tests (Peter, 2026-12-20, Q2).
4. Nothing unread is relayed except the `passthrough` and `ech.relay` lists.
5. New contract: optional `proxy.Options.OriginalDestination func(net.Conn) (netip.AddrPort, error)`, approved by Peter on 2026-11-08.
6. The real firewall redirect is tested by one `@e2e` scenario that is skipped where the test cannot change the firewall.

## Tripwires (2026-11-25)

- Confirmation: one `@e2e` scenario tests the real firewall redirect, and is skipped where the test cannot change the firewall.
- Revisit if a client with real ECH goes on without ECH after seeing the outer name's certificate, instead of hanging up and retrying (2026-12-20; replaces "Revisit if curl or Chrome do not retry": Chrome's fake marker was being dropped).
