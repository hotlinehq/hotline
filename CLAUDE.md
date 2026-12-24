# Hotline Project

Read [memory.md](memory.md) first: it is a short index of decisions already made, the slice plan, and where the detail lives. Add new decisions to the matching file in `docs/decisions/`, and keep memory.md short.

## Asking Peter questions

Whenever you ask Peter to decide something (requirements, design, which option), use the decomplect skill's Interview mode (Peter, 2026-11-18):

- One question per message, numbered (Q1, Q2, ...). Wait for the answer, say in one line what is now decided, then ask the next.
- Context first: two to four plain sentences on what exists today and why the question comes up. Answer from the code and docs whatever they can answer; ask only what Peter alone can decide.
- Then the question in one sentence, your pick with a one-sentence reason, and a small tradeoff table, following the skill's `references/tradeoff-table.md`:
  - today's behaviour as the first column, two to four rows of criteria, words in every cell, marked 🟢 good, 🟡 challenge, 🔴 blocking, ? unknown. No totals;
  - a hard constraint, something the decision must meet rather than a preference, gets `(must)` after its label and goes first. A 🔴 there rules the option out: say so in the cell ("🔴 leaks the key: out") and keep the column, so it shows why the option lost;
  - when the call is close (the runner-up loses on only one or two rows), end with a "Flips if" line: the fact you could observe that would make the runner-up win, such as a number crossing a limit or a use case arriving.
- Record each answer where the topic's decisions live, and turn its "Flips if" line into a "Revisit if" line there.

## Code review

Every pull request gets an independent review by the [`code-reviewer` agent](.claude/agents/code-reviewer.md), next to the decomplect review, except one that changes only diagrams (Peter, 2026-12-02, widened 2026-12-23). The agent reviews in a fresh context, so it does not share the assumptions of the session that wrote the change.

- Review the whole branch before opening the pull request. After that, run it again on each push, on the commits since the last review, with the earlier findings: most later commits fix a finding, and a quick fix tends to break the cases next to it.
- Fix or answer each finding before pushing, and say in the pull request what each round found.

See [docs/decisions/code-review.md](docs/decisions/code-review.md).

## Before every push

A task is done only when these checks pass. Show their output in your reply to Peter.

- `make check`, with `make postgres` running: lint, the Go tests, the database tests and coverage, in that order.
- `make app-test` when the change touches the browser app (`src/hotline-control-plane-app`).
- When the change touches what they are made from, the generated files are up to date: `make metrics-file`, `make api-code`, `make arch-rules` and `make lineage` leave no change in git.

CI runs the same checks.

## Security check before a pull request

Before opening a pull request that changes proxy code (Go files under `src/hotline-proxy`, `src/hotline-proxy-config` and `src/hotline-spec` other than `*_test.go`), run a security check on the branch, next to the code review (Peter, 2026-12-04):

- Always run `/security-review`. It is built into Claude Code and reads the branch's changes once.
- When the change touches how calls come in or are read, also run `/claude-security scan my branch` from the Claude Security plugin. That covers listeners and ingresses, TLS, the internal-address guard, config and its validation, the spec check, `verify`, and the ledger. The plugin's agents read the changes and the code around them, and an independent agent checks each finding. It costs more, so run it only for these areas.
- Fix or answer each finding before pushing. The repo is public, so the pull request says only how many findings each check reported and that they were fixed. It does not say how to exploit them.

If `/claude-security` is not available in the session, say so in the pull request and run `/security-review` alone. See [docs/decisions/code-review.md](docs/decisions/code-review.md).

## Development Approach

This project uses **Test-Driven Development (TDD)**. Write tests before writing implementation code.

**Question every type** (Peter, 2026-12-07). Before adding or keeping a type, check that it is needed at all: a wrapper that only carries values another type already holds, or that its user could take as plain arguments, goes. Then check that its name says what it is, not when it was made (`notary.Finished` failed both and was removed). Do the same in code reviews.

## Testing

- **Proxy behaviour**: Gherkin feature files in `src/hotline-proxy/internal/proxy/features/`, run by [godog](https://github.com/cucumber/godog). See the `hotline-go-proxy` skill for the system under test approach.
- **Decision checks**: a `decisions.feature` for each program, also run by godog. The control plane's is in `src/hotline-control-plane/internal/decisions` ([docs/decisions/tripwires.md](docs/decisions/tripwires.md)).
- **Everything else, and small solitary tests**: [Ginkgo](https://onsi.github.io/ginkgo/) + [Gomega](https://onsi.github.io/gomega/)
- **Run tests**: `go test ./...` from the relevant module directory
- **Every Ginkgo test and godog step uses a SUT struct** (Peter, 2026-11-28); fuzz tests and benchmarks do not. SUT means system under test: the part a test drives and checks. Each `Describe` or `Context` holds one `sut` value of a type named `<area>SUT`; its struct, at the bottom of the file, builds the system with `for...` methods, acts and answers in domain words, keeps defaults and setup error checks inside, and hides waiting. Test bodies are build, act, check, in a few lines. For godog, one small sut per area, each with its own steps. See the [`sut-tests` skill](.claude/skills/sut-tests/SKILL.md).

### Test structure

Each package has a suite bootstrap file (e.g. `suite_test.go`) that wires Ginkgo into `go test`:

```go
package mypkg_test

import (
    "testing"
    . "github.com/onsi/ginkgo/v2"
    . "github.com/onsi/gomega"
)

func TestMypkg(t *testing.T) {
    RegisterFailHandler(Fail)
    RunSpecs(t, "Mypkg Suite")
}
```

Tests live in `*_test.go` files using Ginkgo's `Describe`/`Context`/`It` blocks and Gomega matchers (`Expect(...).To(...)`).

### TDD workflow

1. Write a failing `It` block describing the behaviour.
2. Run `go test ./...` — confirm it fails.
3. Write the minimum implementation to make it pass.
4. Run `go test ./...` — confirm it passes.
5. Refactor, keeping tests green.
