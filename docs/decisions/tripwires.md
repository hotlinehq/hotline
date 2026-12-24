# Tripwires on decisions (Peter, 2026-11-25)

From the ADR check of 2026-11-25 (`decomplect/adr-check-2026-11-25.md` in the project files), which found 24 decision files with no way to check them.

1. Every decision file ends with a "Tripwires" section: a **Confirmation** line, how to check the code still follows the decision, and a **Revisit if** line, the fact that would make us rethink it (Q1).
2. Each Confirmation line is also an automated check, so a pull request that goes back on a decision fails (Q1).
3. The checks live in one feature file for each program, one scenario per Confirmation line, named after its decision file, even where another feature file tests the same thing (Q2, Q3). They are in Gherkin, as the tests of the proxy's behaviour are.
    - The control plane's are in `src/hotline-control-plane/internal/decisions/features/decisions.feature`, and run with its own tests (Peter, 2026-12-24, Q45: "one file in each program"). All were in the proxy's file before, from the time when there was no control plane. Our pick was a feature file next to each decision, run by a small program in `tools`.
    - The proxy's are in `src/hotline-proxy/internal/proxy/features/decisions.feature`, with those of what belongs to neither program, such as the docs site and CI. A decision about both programs, such as asking about integrations, has a scenario in each file.
    - One check in the proxy's file reads both, so no decision is without a scenario.
    - The control plane's file has one step, "the file X holds Y", of its own. Revisit if it needs the steps that read Go code: then the two share them.
4. A new decision file gets its Tripwires section and its scenario in the same pull request.

## Tripwires

- Confirmation: every file in `docs/decisions` ends with a Tripwires section holding a Confirmation and a Revisit if line, and one of the two `decisions.feature` files has a scenario named after each file.
- Revisit if a feature file grows too slow for `make test`, or most of its scenarios only repeat other feature files, or there is a third program.
