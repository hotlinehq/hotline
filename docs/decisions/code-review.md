# Code review

The code review of 2026-12-01 found nine bugs that our tests passed. Four came from one pull request (#248) whose code and tests the same session wrote: the tests shared the code's assumptions. The decomplect review checks the design, not whether the results are right.

1. **An independent code review on every pull request that changes proxy code (Peter, 2026-12-02, Q4).** Proxy code is the Go files under `src/hotline-proxy` other than `*_test.go`. Docs, diagrams and test-only changes skip it, to keep the cost low.
2. **The reviewer is the `proxy-reviewer` agent** (`.claude/agents/proxy-reviewer.md`), which runs in a fresh context, not in the session that wrote the code. It looks for wrong results with a concrete case: unusual valid input from `internal/tricky`, a stop or reload at each step, concurrency, swallowed errors and the ledger. It does not edit; the author fixes or answers each finding before merge, and the pull request says what it found.

## Tripwires (2026-12-02)

- Confirmation: `CLAUDE.md` asks for the `proxy-reviewer` agent, and `.claude/agents/proxy-reviewer.md` exists.
- Revisit if: reviews keep finding real bugs in pull requests that change only docs or tests; or a month of reviews finds nothing a test or the decomplect review did not.
