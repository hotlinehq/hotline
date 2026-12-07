# Package decisions (Peter, 2026-12-07)

From the package map review of the proxy, in the project thread. Picture: `/mnt/project-files/package-map/`. Earlier steps of the same review: ledger decisions 68 to 71, probe decision 26, spec-checks decision 71.

1. **The user defines the interface.** A package knows another only through what it needs: a small interface in the package that uses it, never a wide one from the package that offers it. The notary knows the vault this way, and so do the probe, checks and record (Peter, 2026-12-07).
2. **The root package holds the wiring only.** `proxy.go`, `reload.go` and `keys.go` build the parts, start and stop them, and reload them. Everything else lives in its own package under `internal/`, each with the dependencies it needs and no more (Q9).
3. The packages that came out of the root, Q9:
   - `internal/dial`: the vendor dialer and the internal address guard (`Dialer`, `Internal`, `ErrProhibited`).
   - `internal/telemetry`: the proxy's own numbers (`Own`), named telemetry so it is not taken for the calls' metrics.
   - `internal/listen`: the app side's listeners, TLS from apps and the certificates the proxy makes for them (`TLSOnlyListener`, `Interceptor`, `Tunnel`, `Process`).
   - `internal/call`: a forwarded call while it is live: the vendor call, its bodies, its checks, its stream or WebSocket session, and when each record is made (`Services`, `ServeCall`, `Refused`, `RecordShort`).
   - `internal/ingress`: the ways apps reach the proxy, and which call each request is (`Handler`, `Listening`, `OriginalDestination`).
   - `internal/record`: what each record and trace says, built from plain facts.
4. **The call is split in two** (Peter, "split it"). Once a call, stream, stream item, session or WebSocket message has ended, package call gathers what it left behind into plain values (`record.Facts`, `Item`, `Streamed`, `Socket`, `Message`, `Short`), waiting for its checks first. Package record turns them into a `notary.Finished`: the attributes, the spans and the content. It holds nothing live, no lock, clock or check line, so each record can be tested from a value alone. The probe's side effect, telling the probes how the call went, stays in call, which hands record the probe's attributes. record knows the ledger only as `record.Hashes`.
5. `notary.Finished` stays in the notary for now. Moving it into `internal/evidence` was put off until the other packages had moved (probe decision 26, Open). Revisit now that they have: record and probe are its users outside the notary.

## Tripwires (2026-12-07)

- Confirmation: a call's record is built in one place, `record.Call`, called only from `internal/call/record.go`; and `internal/record` holds nothing live, so its files import no `sync` and no clock.
- Revisit if a record needs something only the live call can answer at build time, or `internal/call` grows past about 2,500 lines again.
