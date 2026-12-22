# Security

Decisions from the attack surface analysis of main on 2026-12-04, and the plan made from it with Peter. The full reports are in the private `hotline-strategic` repository, under `security/` (Q5): this repository is public, so it says what was decided and why, never how to exploit a flaw that is not yet fixed.

1. **A panic in the work on one call fails only that call (Peter, 2026-12-04, Q1).** A panic is Go's way of stopping on a bug, such as reading past the end of a list. Go's HTTP server catches a panic in a call it serves, but nothing caught one in a goroutine of the proxy's own, so one body that made the spec check panic stopped the whole proxy, and every app's traffic with it. Now a panic catcher, `internal/panics`, runs that work:
   - a spec check that panics leaves its call recorded as usual, with `hotline.schema.status=skipped` and `hotline.schema.skipped=check_failed`. The call itself is never failed because of its check;
   - a WebSocket side whose reading panics records the messages from there on with the same reason;
   - a connection to the transparent listener whose work panics is closed, alone;
   - a record whose building panics is lost, and the records that wait for it still go out; a probe that panics ends alone.
   - Each caught panic is logged once as an error, with its value, its stack, and the ingress and integration when known, never a body, and counted in `hotline.panics.caught` by `hotline.panic.place`.
   - The owner of the work sets the failed outcome before the work starts, and the work replaces it when it ends. So no code runs only on a panic, which no test could reach, and the 100% coverage check still holds.
2. **A caught panic is only logged and counted (Peter, 2026-12-04, Q8).** It doesn't change `/readyz`, so bad bodies sent again and again can't keep the proxy out of service. Any caught panic is still a bug to fix: the fuzz tests fail on the catcher's log line as on a crash (fuzzing decision 1).
3. **CI refuses a goroutine with no panic catcher (Peter, 2026-12-04, Q3).** `.github/scripts/check-goroutines.sh`, in the lint workflow, reads proxy code outside tests with Go's own parser and fails on a `go` statement unless the comment right above it says `// uncaught: <reason>`. A goroutine whose work reads what an app or a vendor sent runs that work through the catcher; the marker then says so. Loops that read no call data (the exporters, the disk queue, the servers' loops, stop and reload) and plain byte copies keep today's behaviour, each with its reason. The check has its own test, `check-goroutines-test.sh`, run by the test workflow.
4. **Each cleanup pull request adds a check against its kind of bug, together with the fix (Peter, 2026-12-04, Q3).** The check must fail before the fix and pass after it. For a panic that was the goroutine check above, and the fuzz target `FuzzShippedSpecBody`, which sends bodies through the spec check with the specs that ship with Hotline.

5. **Anything that grows with what a caller sends has a named limit and a test that goes past it (Peter, 2026-12-05, PR 2).** A list, a count or a piece of work that grows with the size or shape of a body, a header or a value needs a constant with a name and a reason, and a test that sends more than the limit. The spec check's first examples: it stops collecting problems near 1,000 (`mostErrors`), reads no number longer than 4,096 characters or with an exponent beyond 4,096 (in the JSON Schema library, since PR 2 Q6), and reads JSON text inside a string once per check. The memory tests in `src/hotline-spec/santhosh` send a body made to cost the check a lot; before the fix each ran for over five minutes. The rule is in the `hotline-go-proxy` skill and in the `proxy-reviewer` agent's checklist, so new code meets it from the start.

## Tripwires (2026-12-04)

- Confirmation: the lint workflow runs `check-goroutines.sh`, and the spec check worker runs each check through the catcher.
- Revisit if: a caught panic is ever found to have left records or the ledger wrong. Then stop the proxy cleanly instead (Q1). Also revisit if caught panics go unnoticed because no alert watches `hotline.panics.caught` (Q8).
- Confirmation (2026-12-05): the spec check's compiler sets the library's `MaxErrors(mostErrors)`, and `go.mod` points the library at Peter's fork, whose `readNumber` refuses a number too long to read (2026-12-06).
- Revisit if: Peter's fork of the JSON Schema library falls far behind upstream `santhosh-tekuri/jsonschema`, and moving to a new upstream version costs more than the cap saves (PR 2 Q1).
