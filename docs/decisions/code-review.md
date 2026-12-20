# Code review

The code review of 2026-12-01 found nine bugs that our tests passed. Four came from one pull request (#248) whose code and tests the same session wrote: the tests shared the code's assumptions. The decomplect review checks the design, not whether the results are right.

1. **An independent code review on every pull request that changes proxy code (Peter, 2026-12-02, Q4).** Proxy code is the Go files under `src/hotline-proxy` other than `*_test.go`. Docs, diagrams and test-only changes skip it, to keep the cost low.
2. **The reviewer is the `proxy-reviewer` agent** (`.claude/agents/proxy-reviewer.md`), which runs in a fresh context, not in the session that wrote the code. It looks for wrong results with a concrete case: unusual valid input from `src/hotline-testkit/tricky`, a stop or reload at each step, concurrency, swallowed errors and the ledger. It does not edit; the author fixes or answers each finding before merge, and the pull request says what it found.
3. **A security check on the branch before a pull request that changes proxy code (Peter, 2026-12-04, Q2).** The code review looks for wrong results, and neither it nor decomplect looks at a change the way an attacker would. An attack surface analysis of main on 2026-12-04 found 21 such flaws, among them a request that could stop the proxy. `/security-review` always runs. The Claude Security plugin's branch scan also runs when a change touches listeners, TLS, the internal-address guard, config, the spec check, `verify` or the ledger. Its cost is kept for those areas because it costs more per run.

## Tripwires (2026-12-02)

- Confirmation: `CLAUDE.md` asks for the `proxy-reviewer` agent, and `.claude/agents/proxy-reviewer.md` exists.
- Revisit if: reviews keep finding real bugs in pull requests that change only docs or tests; or a month of reviews finds nothing a test or the decomplect review did not.
- Confirmation (2026-12-04): `CLAUDE.md` asks for `/security-review` and the branch scan, and `.claude/settings.json` enables `claude-security@claude-plugins-official`.
- Revisit if (2026-12-04): one branch scan costs under about a dollar at list price. Then run it on every pull request that changes proxy code. Also revisit if a month of branch scans finds nothing that `/security-review` did not.
