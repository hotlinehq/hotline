# The SOCKS5 ingress

For apps that reach the internet through a SOCKS5 proxy (RFC 1928) rather than an HTTP proxy: Go's `net/http` with `HTTPS_PROXY=socks5h://...`, curl and Python with a `socks5h://` proxy, `ssh -D`, and Node through undici's `Socks5ProxyAgent` (Peter, 2026-12-09). SOCKS5 is a short binary greeting in which the app names a host and port; after it, the connection carries the app's own bytes to that host, as a CONNECT tunnel does. Decisions: [decisions/socks5.md](decisions/socks5.md).

## The listener

```yaml
certs:
  shop: { cert: { file: ./ca/shop.pem }, key: { file: ./ca/shop-key.pem } }   # a certificate authority

listeners:
  socks:
    address: tcp://127.0.0.1:1080
    socks5:
      cert: shop                         # signs a certificate for each site, as connect does
      integration: checkout              # when the user name names no integration, see below; not-passed when left out
      passthrough: [pinned.example.com]  # relayed untouched
      ports: [80, 443, 8443]             # read as calls; [80, 443] when left out
```

The `socks5` part needs a listener of its own, as `transparent` and `capture` do, since a SOCKS5 greeting is not HTTP. `protocol: tcp` is not a setting there: `ports: []` relays every port.

## How the proxy handles a connection

- **The greeting.** The proxy takes two ways to sign in: none, and a user name and password (RFC 1929). It picks the user name whenever the app offers it. The password is never read, and every sign-in succeeds: the user name only names the integration.
- **The integration.** The user name, as the user name of `Proxy-Authorization` is on CONNECT, when the config knows it. Otherwise (no sign-in, or a name the config does not know) the part's `integration`, and `not_known` or `not_passed` when the part has none. A proxy that asks a control plane about integrations also takes a name that is a UUID of version 7, and the call is then `not_known` when nobody knows it, also when the part has an `integration` ([decision 37](decisions/control-plane.md)).
- **The request.** Only the command that reaches a host over TCP is served. The host may be a name (`socks5h`, the proxy looks it up), an IPv4 or an IPv6 address. Binding a port and relaying UDP get reply 7, command not supported; a whole request the proxy cannot serve (another version, an unknown kind of address, a host name that is not one, port 0) gets reply 1, general failure, so the app reports a refusal. The proxy grants the request before it connects anywhere, as CONNECT answers 200 first.
- **The app's bytes**, as on the capture ingress, by the port asked for. On a port in `ports`, a TLS handshake is served as on the transparent ingress: the site comes from the handshake, with the host asked for when it names none, and a site in `passthrough` is relayed untouched. Plain HTTP is served like any other call, unless the host is in `passthrough`. When the app asked for an address (a `socks5://` URL, where the app looks the name up itself), each call's `Host` header names the site and the proxy dials that name; a call that names a site in `passthrough` gets 421. The proxy waits for a whole HTTP method before deciding. HTTP/2 without TLS is not served, as on every ingress. Bytes that are neither are closed and recorded with `error.type=not_http`. Every other port is relayed untouched at once, so a database or SSH connection keeps working.
- **The internal address guard** applies, as on every ingress.

## Records

Every call says `hotline.ingress=socks5`. A connection that never became a call gets a short record with the integration, the app's address, the host when known, and `hotline.timing.total_us`:

| What happened | Record |
| --- | --- |
| A port not in `ports`, relayed | `hotline.intercept.mode=passthrough`, `hotline.intercept.reason=tcp` |
| A host in `passthrough`, relayed | `hotline.intercept.mode=passthrough`, `hotline.intercept.reason=passthrough` |
| The relayed host cannot be reached, or is internal | `error.type=destination_unavailable` or `destination_ip_prohibited` |
| The app does not trust the certificate authority | `error.type=tls_untrusted_by_app` |
| Neither TLS nor HTTP on a read port | `error.type=not_http` |
| Binding a port or relaying UDP | `error.type=socks5_command_unsupported` |
| No way to sign in the proxy takes | `error.type=socks5_method_unsupported` |
| A greeting that is not usable SOCKS5 | `error.type=not_socks5` |

A connection that sends nothing, or nothing after the greeting on a port in `ports`, makes no record; on any other port the proxy relays at once, so the relay is recorded. A greeting cut short by the proxy stopping makes no record either.

## Trying it

With the listener above:

```
HTTPS_PROXY=socks5h://checkout:x@127.0.0.1:1080 go run ./my-app
curl --proxy socks5h://checkout:x@127.0.0.1:1080 --cacert ./ca/shop.pem https://api.example.com/
```

Scenarios: `src/hotline-proxy/internal/proxy/features/socks5.feature`.
