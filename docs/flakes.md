# Flaky tests

A flaky test is one that sometimes fails and sometimes passes on the same code. Each one is a bug: in the test, or in the proxy. It costs a rerun, and worse, it teaches everyone to rerun a red build instead of reading it (Peter, 2026-11-24).

## Rules

1. **A flaky failure is a bug.** Never rerun until green and move on. Add it to the log below (date, test, cause, fix) and fix it within a day. Never skip or turn off a test to get green.
2. **Never wait a fixed time and hope.** A test waits for something to happen with `eventually`, which checks again and again up to `waitLimit`. A wait the scenario acts out, such as a vendor that sends the rest of its answer later, uses `pause`. Both are in `src/hotline-proxy/internal/proxy/wait_test.go`. `make lint` and CI refuse `time.Sleep` in the proxy's feature and end-to-end tests, the `src/hotline-proxy/*_test.go` files (`.github/scripts/check-test-waits.sh`).
3. **Never pick a port and let it go.** A port the system picks and the test closes can go to the next server at once. Ports the test gives the proxy, and the ports of vendors that refuse connections, come from `reservedPorts` in `src/hotline-proxy/internal/proxy/ports_test.go`: a range the system never picks by itself, each port handed out once while the suite runs. Test processes side by side, such as fuzz workers, each start at their own block of 100. A test server listens on port 0 and stays open.
4. **Fake clock waits are named.** A step that lets fake time pass first waits until the proxy waits for what the step means, never for any pending timer (see "the response stays quiet" in `steps_forward_test.go`).
5. **Every timing branch has a test that forces it.** The coverage check needs every line. A line that runs only when timing goes one way makes the build fail now and then, so such a branch gets a test that runs it every time. When `make cover` fails, it lists the lines no test ran.

## Log

| Date | Test | Cause | Fix |
|---|---|---|---|
| 2026-11-18 | export gzip | a race in the exporter's gzip writer | PR 185 |
| 2026-11-19, 2026-11-21 | A changed config file is picked up with no signal | the start noted its files after opening its ports | PR 197 |
| 2026-11-19, 2026-11-21 | nightly FuzzFirstBytes stalled | a slow connect hung the fuzz worker | PR 198 |
| 2026-11-19 | A first message that is not a usable client hello | two listeners got the same freed port | reserved ports (rule 3) |
| 2026-11-23 | A failure is red | the refused vendor's freed port went to another server | reserved ports (rule 3) |
| 2026-11-23 | coverage of the WebSocket frame reader | a stop cut the reader before it reached a message cut short | PR 216 |
| 2026-11-23 | every package failed to build | the module proxy dropped a download | downloads first, three tries |
| 2026-11-23 | nightly race detector | the suite passed go test's 10 minute limit | `-timeout 25m` |
| 2026-11-24 | A vendor response that goes quiet | fake time passed before the proxy waited for the vendor | PR 218 |
| 2026-11-25 | nightly FuzzFirstBytes, before fuzzing | fuzz workers have back-to-back process ids, so their reserved ports started one apart and two took the same port | each process starts at its own block of 100 reserved ports |
| 2026-12-01 | export: stops trying again once its context ends | the sender's own send began before the stop and waited a second to try the gone collector again, and the stop waited for it | the sender's sends end when the stop's time does; a new test makes the stop meet a waiting send every time |
| 2026-12-02 | A field marked x-hotline-record is copied as sent | the app's side numbers a WebSocket message only after writing it to the vendor, so under load the vendor's reply can be numbered first and the records swap places (`appSideTap.Write` in `wsmessages.go`) | the app's message is numbered just before it is written; the fake network can now hold a write until the vendor's answer was read, and "The app's message is numbered before the vendor's answer to it" does so every time |
| 2026-12-02 | An address that never answers gets only its share of the wait | the share is half the time left, and real time passes before the dial takes it, so "tcp connect" lasted 4.999999 seconds while the test wanted at least 5 | the test wants about 5 seconds, from 4.9 |
| 2026-12-04 | A file name written in any way RFC 2231 and RFC 7578 allow is hidden (`multipart-bodies.feature:153`) | "no line holds jane" also read the base64 of the run's random certificates and signatures, which now and then spell "jane" by chance: about one run in four | the step skips hash, signature and certificate fields, which hold no file name |
| 2026-12-04 | A body larger than the whole line cannot wait (`spec-check-line.feature:37`) | seen once, in a run with coverage on: the last small order was checked, not skipped as `overloaded`; not yet found | open |
| 2026-12-07 | A stop lets a session at any step run to its end (`websocket.feature:89`) | a bug in the test: at the close step the vendor sends "ok" before it reaches its close, so under load the app's part ended first, and `reachHold` in `steps_midcall_test.go` took any end of the app's part for a call that never reached the step | an app's part that ends without an error now waits for the step; "A session whose app is done before the vendor's close is held still waits for that close" makes the vendor reach its close only after the app's part ended, every time |
| 2026-12-09 | warns when the disk queue cannot be written (`export/disk_test.go`), seen as `testing: can't write testlog.txt: file too large` | a bug in the test: it limited every file of the test process to 20 bytes, and `go test`'s own log of the files a test opens is written by the same process, so when that log flushed during the window the package failed | the limit is now a megabyte, which the test log stays under, and the record queued meanwhile is 2 megabytes, so only the disk queue's write fails, every time |
| 2026-12-14 | A record dropped by one exporter is missing from that exporter's copy only (`ledger.feature:655`) | under load the three calls can close more than one batch, and the two exporters get the batches in another order, so the step compared the file's first batch with a different OTLP batch: 2 runs in 200 with 8 runs side by side, on main too | the step compares the file's first batch with the OTLP batch of the same `hotline.batch.id`: 0 in 400 |
| 2026-12-14 | Each record names its batch and its place in it (`ledger.feature:171`) | not found yet; likely as `ledger.feature:655` above, three calls under load closing more than one batch: 6 runs in 80 on main with 8 runs side by side | not fixed yet: waiting for Peter |
| 2026-12-14 | nightly FuzzFirstBytes: 3 bytes took over 2 seconds twice in a row | unknown: the input alone takes a millisecond, and the run kept nothing else | each worker now keeps its last 1,000 inputs, and where every goroutine waits when an input is slow twice (fuzzing decision 8) |
