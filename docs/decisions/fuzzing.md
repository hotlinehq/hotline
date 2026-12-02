# Fuzzing

Fuzzing makes up input after input, changing each one a little, and keeps any input that breaks a rule. It is Go's own `go test -fuzz`. Requirements: `fuzzing/requirements.md` in the Hotline project files (Peter, 2026-11-18).

1. **Three rules for every input.** The proxy never panics (stops on an error such as reading past the end of a list), it answers within 2 seconds, and a normal call still works after it. A body's record must also arrive within the 2 seconds, its spec check included.
2. **Both ways in (Peter, 2026-11-18).**
   - *Through the proxy's ways in*, in `src/hotline-proxy/fuzz_test.go`: the real proxy with the test world's fakes, sent input the way an app or a vendor sends it. These follow the testing rule, and `go test` runs their saved inputs (the seeds and `testdata/fuzz/`), in well under a second.
     - `FuzzFirstBytes`: the first bytes on the transparent listener, and after a capture CONNECT on the capture socket file.
     - `FuzzRequest`: a raw request on the proxy port.
     - `FuzzRequestBody`: a JSON, form or XML body checked against a spec.
     - `FuzzResponse`: a vendor's response, content type and body.
     - `FuzzVerify`: the files `hotline-proxy verify` reads.
     - `FuzzStreamedResponse`: a vendor's Server-Sent Events, sent in two pieces cut at any place, checked against the Anthropic spec. The stream's record must arrive within the 2 seconds too (2026-11-22, M2).
   - *Straight at the parsers*, in `fuzz_parsers_test.go` and a `fuzz_test.go` in `internal/spec/read`, `internal/santhosh` and `internal/export`: `FuzzReadHello`, `FuzzSentID`, `FuzzSSEEvents` (the events read whole and one byte at a time must be the same, each valid JSON), `FuzzLineItems` (the same for JSON Lines and JSON sequences, no stream item holding the byte that ends it), `FuzzForm`, `FuzzXML`, `FuzzDecodeJSON`, `FuzzReadLine`. They call inner functions, a written exception to the testing rule for fuzzing only. To keep it from spreading, they are built only with the `fuzz` tag, so `make test`, CI, lint and the coverage count never see them. An input they find gets a behaviour test with its fix. A parser that moves takes its fuzz test along, or the test is deleted: it is no contract.
3. **Nightly.** `.github/workflows/fuzz.yml` runs each target for 5 minutes at 01:00 UTC (02:00 in Prague in winter), on GitHub's own machines, which cost nothing for this public repository, and by hand from the Actions tab. A failing job saves the input as the artifact `fuzz-<target>`; nothing is pushed. A person adds the input to `testdata/fuzz/<target>/` with the fix.
4. **Found on the first runs (2026-11-18):**
   - A form body whose names are all numbers, such as `0=x`, stopped the whole proxy (spec-checks decision 17).
   - A header value that is not UTF-8 made the collector refuse the whole send, losing every record in it. Every text of a record is now made valid UTF-8 before the ledger hashes it (otlp-encoder decision).
   - Two exporter queues shared one gzip writer, so two sends at once mixed their bodies. The collector refused the broken ones (HTTP 400, records lost), and sometimes the fuzz process crashed. Each sender now has its own zipper (PR 185).
5. **Spot crashes and races sooner (Peter, 2026-11-18).**
   - Go sends a fuzz worker's output nowhere, so a crash showed only "fuzzing process hung or terminated unexpectedly". Each package with fuzz tests calls `fuzzlog.Capture()` (`internal/fuzzlog`) from its `TestMain`, so a new target gets it too: when `HOTLINE_FUZZ_LOGS` names a folder, a worker writes its error output to `worker-<pid>.log` there. Inside a worker Go throws away what `f.Fatal` says, so a fuzz test whose setup fails also writes `fuzz setup failed:` and the error to error output, which left the log empty on 2026-11-25. A failing job prints each panic or setup failure in its log and saves the logs with the input.
   - A nightly `race` job in the same workflow runs every test, the `fuzz` tag included, under Go's race detector, which flags two goroutines touching the same memory. Pull requests skip it to stay fast. Its first run found the admin port's certificate set after the own telemetry had started reading it; it is now set before.
   - Revisit if the race job takes longer than about 15 minutes, or a race slips past it into a fuzz crash: then run the exporter fuzz targets under the race detector too.

6. **Fuzz the answer, mostly at the unit level (Peter, 2026-12-02).** The fuzz targets above check only that nothing crashes, so a wrong answer passed them: the review of 2026-12-01 found nine bugs that way. New targets check a rule about the right answer, on the function that gives it, in an untagged `fuzz_internal_test.go`, so `go test` and coverage run their seeds. A minimal fuzz through an ingress sits on top, to catch an ingress that skips the shared function.
   - `FuzzSiteNames` (`internal/config`): a passthrough or ECH relay entry and a host name give one answer, however each is spelled (case, final dot). Its first run found that an entry written with a final dot never matched; entries are now read with `config.SiteName`, as hosts already were.
   - `FuzzAddressGuard`: an address is refused exactly when it lies in a reserved range, written out in the test, and an IPv6 form of an IPv4 address (mapped, IPv4-compatible, NAT64, 6to4) exactly when that IPv4 address is.
   - `FuzzVerifyChange`: one changed field of one line of a folder the proxy wrote makes `verify` exit with 1 (or 2 when the line cannot be read), and every problem names the changed line or a batch line. Its first runs found two lines blamed wrongly: a record moved onto another's index made the other look extra, and a batch record with a changed count made its records look extra. A record whose own hash fails now gives its index up to one whose hash checks, and a batch record whose signature fails is not used to judge its records. A later run found that a batch record whose sequence was changed to 10,000,000 made `verify` write a problem for every batch in the gap and run out of memory; a gap is now one problem, "batches 1 to 9999999 are missing". A line whose event `verify` does not know is skipped, so an older `verify` reads a newer folder; renaming the last batch line's event therefore hides it, which looks like a folder a killed proxy left, the cut end only a witness can catch.
   - `FuzzPassthroughSpellings`, through the CONNECT ingress: every spelling of a listed site is relayed untouched.
   - A wrong input found is fixed, and kept as a named seed of its target (Peter: wrong input is fixed at the unit level). It gets a Gherkin row too only when a user of the proxy sees it, such as a passthrough entry written with a final dot.
   - Unusual inputs from the standards live in `internal/tricky`, shared by fuzz seeds and tests; add to it when a bug teaches a new one.
   - Revisit if a later bug comes from code that skips a shared function: then fuzz more through the ingresses.

## Tripwires (2026-11-25)

- Confirmation: every package with a fuzz test calls `fuzzlog.Capture()` in its tests, and `fuzz.yml` runs at 01:00 UTC (`0 1 * * *`).
- Revisit if: see the Revisit if lines in the decisions above.
