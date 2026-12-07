# Package decisions (Peter, 2026-12-07)

From the package map review of the proxy, in the project thread. Picture: `/mnt/project-files/package-map/`. Earlier steps of the same review: ledger decisions 68 to 71, probe decision 26, spec-checks decision 71.

1. **The user defines the interface.** A package knows another only through what it needs: a small interface in the package that uses it, never a wide one from the package that offers it. The notary knows the vault this way, and so do the probe, checks and record (Peter, 2026-12-07).
2. **The root package holds the wiring only.** `proxy.go`, `reload.go` and `keys.go` build the parts, start and stop them, and reload them. Everything else lives in its own package under `internal/`, each with the dependencies it needs and no more (Q9).
3. The packages that came out of the root, Q9:
   - `internal/telemetry`: the proxy's own numbers (`Own`), named telemetry so it is not taken for the calls' metrics.
   - `internal/ingress`: everything from an app's connection to its call's record. The listeners, TLS from apps and the certificates the proxy makes for them; the ingresses, which work out which call each request is; and the call while it is live: the vendor call, its bodies, its checks, its stream or WebSocket session, and when each record is made. It was first three packages, `listen`, `ingress` and `call`; Peter merged them into one (Q11, 2026-12-07): the line between them was not real, since the ingresses used most of the call's parts, and the call needed the app's connection from listen.
   - `internal/record`: what each record and trace says, built from plain facts.
   - Two more merges into their only user (Peter, 2026-12-07): `labels` into `telemetry`, the forwarder (`forward`) into `ingress` (Q12; [forwarder.md](forwarder.md), item 9), and the vendor dialer with the internal address guard (`dial`) into `ingress` too, now `internal/ingress/dial.go` (Q13).
   - `ingress` knows the probes only as `ingress.Prober`, which the probe package implements (Q14, [probe.md](probe.md), decision 26), so ingress does not import probe.
   - `pathprobe`, which sends a path probe's packets, is part of `probe`, its only user (Q15): its own system calls were no reason for a package of their own.
   - Hiding the file names in the kept copy of an upload (`hideFileNames`, `internal/record/keptform.go`) is part of `record`, its only user (Q16): it works on the finished copy at record time, not on bytes as they pass, so it never belonged in `tap` (then named `traffic`). It stays in record rather than ingress, with the result passed in `Facts`: hiding file names is the same job as hiding the URL and headers, which record does with `spec.Hide`, so the rules of what a record shows stay in one place (Peter, "ok"). Revisit if ingress needs the hidden copy before the record is built, such as to save it to disk.

   - `traffic` is renamed `tap` (Q17, Peter): it reads a call's bytes as they pass and never changes them, as a tap on a line listens without touching it. `traffic` said too little about what it does. Request content was weighed and left out, since it reads responses, streams and WebSocket frames too.
4. **The call is split in two** (Peter, "split it"). Once a call, stream, stream item, session or WebSocket message has ended, package ingress gathers what it left behind into plain values (`record.Facts`, `Item`, `Streamed`, `Socket`, `Message`, `Short`), waiting for its checks first. Package record turns them into a `notary.Finished`: the attributes, the spans and the content. It holds nothing live, no lock, clock or check line, so each record can be tested from a value alone. The probe's side effect, telling the probes how the call went, stays in ingress, which hands record the probe's attributes. record knows the ledger only as `record.Hashes`.
5. `notary.Finished` stays in the notary for now. Moving it into `internal/evidence` was put off until the other packages had moved (probe decision 26, Open). Revisit now that they have: record and probe are its users outside the notary.

## Tripwires (2026-12-07)

- Confirmation: a call's record is built in one place, `record.Call`, called only from `internal/ingress/record.go`; and `internal/record` holds nothing live, so its files import no `sync` and no clock.
- Revisit if a record needs something only the live call can answer at build time, or `internal/ingress` grows so large that one of its parts, the listeners, the ingresses or the live call, is worth reading and testing on its own again.
