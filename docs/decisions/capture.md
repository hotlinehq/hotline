# Capture ingress decisions (Peter, 2026-11-10)

*Since [listeners.md](listeners.md) (2026-11-13), every `listen.*` section is a named listener under `listeners`, `listen.admin` is the top-level `admin` section, and `issuers` is `certs`; the old keys are only warned about, and since 2027-01-02 as any name that is not a setting, with no word on the new one. The names below are as they were when decided.*

Full wording in [docs/proxy-capture.md](../proxy-capture.md). The macOS side lives in `petercipov/hotline-macos-capture`; the plan is `mitmproxy-ideas/capture-connect-plan.md` in the project files.

1. Hotline never runs the programs it captures; it only watches for the apps named by `--capture`.
2. Each captured connection is a standard CONNECT to the proxy port with the headers `Hotline-Capture` (version, now 1), `Hotline-Capture-Pid` and `Hotline-Capture-Program`, plus a standard `User-Agent: HotlineCapture/<version>`. This replaces the earlier framed JSON messages, the control connection and the use of `listen.intercept`. *Partly replaced by 11 (2026-11-12): the headers stand, but the CONNECT goes over the capture socket file, and only capture version 2 is taken.*
3. Captured tunnels are served by the existing CONNECT ingress (`listen.connect`) and handled like intercepted connections inside, with `hotline.ingress=capture`. *Replaced by 12 (2026-11-12).*
4. The app list is not sent to the proxy. Hotline passes it to the helper at start; a new list means a new start. Nothing new in `proxy.Options`.
5. ~~The capture headers count only from a loopback address.~~ Replaced on 2026-11-12, see 11.
6. `listen.connect` gets a `passthrough` list, same meaning as for the transparent ingress, for captured and ordinary tunnels. Contract: `config.Passthrough` and `Config.ConnectPassthrough`.
7. Records: `hotline.ingress=capture`, `process.pid`, `process.executable.path`. The extension's User-Agent is not recorded (Peter).
8. The extension checks every 2 seconds that the proxy answers and captures nothing while it does not. An empty connection makes no record.
9. One Hotline captures all chosen programs.
10. Later: the `--capture` flag (unpacking and starting the signed helper app, embedded in the macOS binary), which needs a Mac.
11. (Peter, 2026-11-12) The extension sends its CONNECT over `listen.capture`, a socket file, not the proxy port: any program on the Mac could reach a loopback port and name a program. A shared secret was turned down, as it can leak. The capture headers on the proxy port are ignored from now on, which breaks extension 0.1.x. Only the proxy's user and root can open the socket file (mode 0600), and the extension runs as root, so the proxy believes the headers there without asking who is on the other end; a check for root was built and then dropped as not needed (Peter). Hotline's default path is `~/Library/Application Support/Hotline/capture.sock`. Capture version 2 of the macOS side goes with it: the proxy takes only version 2 and refuses version 1 with `400`.
12. (Peter, 2026-11-12) `listen.capture` is an object with its own `path`, `issuer` and `passthrough`, no longer borrowing `listen.connect`, and `listen.proxy` may be left out when `listen.capture` or `listen.intercept` is set, so Hotline on a Mac can take captured connections with no port open. This replaces point 3's use of `listen.connect` for captured tunnels.
13. (Peter, 2026-11-13) A captured tunnel is not always TLS, since the extension hands over every connection of a captured program. The config says how each is handled, by the port the app called, as HAProxy's modes do, instead of a guess: `listen.capture` `http` lists the ports read as calls (TLS, else plain HTTP), 80 and 443 by default; every other port is relayed untouched with `hotline.intercept.reason=tcp`. Bytes that are neither TLS nor HTTP on an http port are recorded as `not_http`. Several listeners, each with its own mode, come later as their own change.
14. (Peter, 2026-12-09) When the extension hands over only an address, a plain HTTP call's `Host` header names the site, which the proxy reads and dials, as on the SOCKS5 ingress: see [socks5.md](socks5.md), point 9, and its Revisit line for names only the app can look up.

## Tripwires (2026-11-25)

- Confirmation: the capture headers are read only in `captureProcess` in `capture.go`, which only a capture listener reaches; a forward proxy port never reads them.
- Revisit if the macOS side needs capture version 3, or capture is wanted on an operating system other than macOS, or the extension stops running as root.
