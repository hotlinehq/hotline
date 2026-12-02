# Calls held at each step

Bugs 1 and 7 of the 2026-12-01 review were a stop arriving in the middle of a call, at a moment no test could reach: the fakes answered at once and never stopped midway. Two holds existed, each added for one bug.

1. **The fakes can hold a call at each step of its way to the vendor (Peter, 2026-12-02, Q6):** the name lookup, the connection, the vendor's answer to the TLS handshake, the vendor's answer, half its body and the end of it; for a WebSocket, the vendor's 101, its answer to a message and its close. `network.holdAt` in `fakes_test.go` picks the step; the call waits there until the scenario lets it go on.
2. **Stop, reload and the WebSocket switch each get one table, a row per step** (`features/mid-call.feature`, and the WebSocket one in `features/websocket.feature`): a stop lets a call or session at any step finish and record once; a reload lets a call finish on the config it started with. Every goroutine must be gone after each scenario, as for every scenario.
3. **First run:** all 18 rows passed, so the proxy already handles a stop or a reload at every step.

## Tripwires (2026-12-02)

- Confirmation: `features/mid-call.feature` exists, and `fakes_test.go` has `holdAt`.
- Revisit if: a new lifecycle event (such as a certificate change) or a new step (such as HTTP/2 streams) appears; it gets its own table. If the tables keep finding nothing, they still guard against a later change.
