# The transparent ingress

Since 2026-11-13 the config names each port in `listeners`; see [proxy-listeners.md](proxy-listeners.md).

For programs that cannot be told about a proxy. A firewall on the same machine sends their secure connections to a proxy listener with the `transparent` part (once called `listen.intercept`), and the program never knows. The spec is `proxy-spec.md` (Peter, 2026-11-08).

## Config

```yaml
certs:
  customer: { cert: { file: ./ca/cert.pem }, key: { file: ./ca/key.pem } }
listeners:
  sidecar:
    address: tcp://127.0.0.1:8444    # a port of its own: raw TLS cannot share the proxy port
    transparent:
      cert: customer                 # a name from the certs section
      integration: ci-lint           # the ID of every call on this port, also listed under integrations; not_passed if left out
      passthrough: [pinned.example.com, "*.internal.example.com"]   # relayed untouched, empty by default
      ech: { relay: [outer.example.net] }                            # ECH outer names relayed untouched, empty by default
```

A missing address, a missing cert or a cert name that is not in `certs` stops the start. Calls here say `hotline.ingress=transparent`. Adding or moving the listener, and a renewed certificate authority, take effect on a reload.

## How a connection is handled

1. The proxy reads the first message of the TLS handshake without answering it. It finds the site name (the SNI) and whether the handshake carries encrypted client hello (ECH, where the real name is hidden and only an outer name shows).
2. Not a TLS handshake: closed, with a minimal record `error.type=not_tls`.
3. ECH with an outer name in `ech.relay`: relayed untouched. Any other ECH marker is handled like a handshake without one, under the name it shows. Real ECH and a fake marker (GREASE, which Chrome, Firefox and Go from 1.28 send when they have no ECH keys) look the same in the first message, so the proxy tells them apart by what the client does next (Peter, 2026-12-20). A real ECH client sees a certificate for the outer name, with no ECH keys offered, and hangs up with an "ECH required" alert, then retries without ECH. That first try gets a minimal record `error.type=ech_rejected`. A fake marker goes on like any call. A marker with no site name is always fake, because real ECH always shows an outer name.
4. A site name in `passthrough`: relayed untouched, dialed by name (never by the address the program chose), through the internal address guard. The record is minimal with `hotline.intercept.mode=passthrough` and `hotline.intercept.reason` (`passthrough` or `ech`), written when the relay ends.
5. No site name: the host is the original destination IP (on a CONNECT or captured tunnel, the address in the CONNECT). It is checked against `passthrough` like a site name, so a listed host is relayed even when the handshake names no site (Peter, 2026-11-12). If there is no such address, closed with `error.type=no_sni`.
6. Otherwise the proxy shows a certificate for the host, signed by the named certificate authority, and hands the connection to the same server as a CONNECT tunnel. Each call is `hotline.ingress=intercept`; a `Host` for another host gets 421.

The target port is the original port when the proxy can read it, else 443.

## The original destination

The address and port a redirected connection was first sent to sit at the TCP level, below TLS, so the handshake cannot tell them. Linux keeps them in the connection's record. `proxy.Options.OriginalDestination` (optional, `func(net.Conn) (netip.AddrPort, error)`) reads them: the program fills it for IPv4 on Linux, tests pass a fake. Left empty, calls with no site name are refused.

## Without a firewall

The port is an ordinary TCP port that expects TLS, so a program can also be sent there by DNS or a hosts file entry. Then the original port and calls by bare IP do not work.

## Not built here

The firewall rules (the GitHub Action and the setup guide do that), IPv6 original destinations, and a certificate expiry gauge for this certificate authority.
