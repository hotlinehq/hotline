# SOCKS5 ingress decisions (Peter, 2026-12-09)

Full wording in [docs/proxy-socks5.md](../proxy-socks5.md). Requirements: `socks5-ingress/requirements.md` in the project files. Why: some apps and tools reach the internet through a SOCKS5 proxy rather than an HTTP proxy (Go's `net/http` with `HTTPS_PROXY=socks5h://...`, curl, Python, `ssh -D`), and their calls were not seen.

1. A listener part `socks5`, with `cert`, `integration`, `passthrough` and `ports`. It needs a listener of its own, as `transparent` and `capture` do, since a SOCKS5 greeting is not HTTP. Its records say `hotline.ingress=socks5`; the name says the exact protocol, and a later SOCKS4 would get its own part (Q3).
2. After the greeting, the bytes are handled as on the capture ingress, by the port the app asked for: `ports`, `[80, 443]` when left out, are read as calls, TLS or else plain HTTP; every other port is relayed untouched at once, with a short record (`hotline.intercept.reason=tcp`), so a database or SSH connection keeps working. Chosen over reading every port as CONNECT does, which would close every connection that is not HTTP (Q1).
3. The integration is the user name of SOCKS5's sign-in (RFC 1929) when the app sends one, else the part's `integration` setting. As on CONNECT, an unknown user name means no integration, the password is never read, and the ID is judged once for the whole connection. The proxy chooses the sign-in with a user name whenever the app offers it (Q2).
4. Only the SOCKS5 command that reaches a host over TCP is taken. Binding a port and relaying UDP get reply 7, command not supported, and a record with `error.type=socks5_command_unsupported`.
5. The proxy grants the request before it connects anywhere, as CONNECT answers 200 first; a vendor that cannot be reached shows in the call's record. The reply names no address of its own (`0.0.0.0:0`).
6. A greeting that is not usable SOCKS5 (another version, no methods, cut short, a sign-in or request that does not follow the RFC, an unknown kind of address, a host name that is not one, port 0) is closed and recorded with `error.type=not_socks5`, after reply 1 (general failure) when the request was whole; an app that offers no way to sign in the proxy takes gets reply `FF` and `socks5_method_unsupported`. A connection that sends nothing makes no record. This changed the draft, which counted bad greetings in the proxy's own numbers only, so they show like the transparent ingress's `not_tls`.
7. No new dependency: the greeting is read with the standard library.
8. Example: the Go shop example runs over SOCKS5 with `HTTPS_PROXY=socks5h://<app>:x@127.0.0.1:1080`, each app named by its user name. Java was turned down as the example (Peter).

## Tripwires

- Confirmation: only `internal/ingress/socks5.go` reads a SOCKS5 greeting (`readSocks5`), and it imports no SOCKS5 library.
- Revisit if an app needs UDP through SOCKS5 (HTTP/3), or a vendor's API is called on a port nobody thought to list, so its calls go unchecked.
