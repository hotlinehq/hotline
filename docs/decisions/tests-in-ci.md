# Tests in CI

- `make test` runs no test with the race detector (Peter, 2026-11-11). With coverage on, it made CI too slow: the metrics tests went from seconds to minutes. The race detector found one real race before it was removed, the body's end running twice on a WebSocket (#139); run `go test -race` by hand when changing code that runs on several goroutines.
- The metrics packages (`src/hotline/...`) measure only their own coverage; the proxy packages measure coverage of both modules.
- No flaky tests: the rules (wait with `eventually` or `pause`, never `time.Sleep`; ports from `reservedPorts`; a test for every timing branch) and the log of flakes found are in [docs/flakes.md](../flakes.md) (Peter, 2026-11-24).
- The test world picks new ports and starts the proxy again, up to three times, when a port it picked itself is taken (#139), as the end-to-end test does (#115).
- The path probe's tests send a real ping on loopback, through the ICMP socket an ordinary user may open (#208). Linux allows it only for the groups in `net.ipv4.ping_group_range`: Docker allows every group, but GitHub's Ubuntu runner and a plain Linux machine allow none. The test and fuzz workflows set `sudo sysctl -w net.ipv4.ping_group_range="0 2147483647"` first; do the same before `make test` on Linux outside Docker. macOS needs nothing.
- The feature scenarios run side by side in one `go test` run, one for each core Go may use, not one after another (Peter, 2026-12-20). It took `internal/proxy` from about 4.5 minutes to about 2 on four cores. `HOTLINE_CONCURRENCY` sets a smaller number by hand. Splitting the run into 4 processes was turned down for one run. Scenarios that measure or change something of the whole process (its memory, its environment variables) are tagged `@alone` and run after the rest, one at a time; measuring the memory end to end, from the proxy's own `go.memory.allocated`, was turned down for `@alone`. The check for goroutines left running looks only at those carrying the scenario's pprof label, as every goroutine a labelled goroutine starts inherits its label (`leftovers_test.go`); a goroutine the Go runtime starts itself, such as a `time.AfterFunc` callback, carries none and is not checked.
  - Revisit if: scenarios fail now and then with more than 4 side by side on a Mac, or many more scenarios need `@alone`.

## Tripwires (2026-11-25)

- Confirmation: `make test` runs nothing under the race detector.
- Revisit if a race reaches `main` that the nightly race job did not catch, or the test workflow gets fast enough to run the race detector on every pull request.
