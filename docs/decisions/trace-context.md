# Trace context decisions (Peter, 2026-10-31)

Full wording in [docs/proxy-trace-context.md](../proxy-trace-context.md).

1. Each record carries the app's trace id and flags in the log record's own trace fields, never in attributes of our own. *Changed 2026-11-29 (Peter): the record carries no flags; the call's spans keep them ([ledger.md](ledger.md) decision 34).*
2. The span id is a new one for the proxy's step; the app's span id is not recorded.
3. No trace id, or one the proxy can't read, gets a new one, so every record has one.
4. `traceFormat` per integration: `w3c` (default), `b3`, `xray` or `jaeger`.
5. `traceForward` per integration, off by default, sends our trace id and span id to the vendor.
6. The trace id, span id and flags are signed with the record. *The signatures were replaced by the evidence ledger (2026-11-16): the record's hash covers the trace id and span id, but not the flags ([ledger.md](ledger.md), [proxy-ledger.md](../proxy-ledger.md)). Ledger decision 15 (2026-11-25, built) adds the flags to the hash, with every other field of the record. Ledger decision 34 (2026-11-29) takes them off the record and out of its hash.*
7. No traces (spans) are sent for now; the call timeline design waits in the project files. *Replaced: every call sends a trace since 2026-10-31 (slice plan, "each call's timings as a trace").*

## Tripwires (2026-11-25)

- Confirmation: the app's trace id sits in the log record's own trace field, its flags on the call's spans, and no attribute of ours repeats them.
- Revisit if a vendor needs our trace id by default, so `traceForward` should be on unless turned off.
