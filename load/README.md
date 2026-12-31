# Load test

Measures what the proxy costs a call. Part one of the k6 pipeline: it only measures. Pass or fail rules come later. Plan: the `next-steps` proposals and `load-test/pipeline-requirements.md` in the project files.

## Run it

Run `make load`. It builds the proxy and k6 (`make k6`, see below), starts a fake vendor and a fake receiver, and for each line of the Makefile runs k6 three times straight to the vendor and three times through the proxy, alternating. Every repeat is kept as it came: nothing is averaged.

`make load` takes about 93 minutes, so its lines come in three parts that can also run on their own: `make load-small` (the small call at each rate, with the long and the outage lines, about 33 minutes), `make load-bodies` (bigger, streamed and uploaded bodies, about 28 minutes) and `make load-live` (the WebSocket sessions, about 27 minutes). The workflow runs each part as a job of its own; see `docs/decisions/load-runner.md`.

## Sending the numbers to Grafana Cloud

Only when set, so local runs are unchanged. k6's own numbers go by Prometheus remote write: `K6_PROMETHEUS_RW_SERVER_URL`, `K6_PROMETHEUS_RW_USERNAME` and `K6_PROMETHEUS_RW_PASSWORD`. The proxy's own numbers (its `telemetry` destination, not the records of the calls) are passed on by the fake receiver to Grafana's OpenTelemetry address: `GRAFANA_OTLP_ENDPOINT` (ending in `/otlp`), `GRAFANA_OTLP_USERNAME` (the instance id) and `GRAFANA_OTLP_PASSWORD`. In the workflow, the address is the repository variable `GRAFANA_OTLP_ENDPOINT`, the username a secret, and the password is the k6 secret. One load test runs at a time, so neither carries a run id; runs are told apart by time.

Results go to `load/results/run-001`, `run-002` and so on (never overwritten). Each has `repeat-1`, `repeat-2` and `repeat-3` with k6's own summary files and a `result.json`.

One call: `go run ./load/cmd/load -proxy load/out/hotline-proxy -spec specs/aws/ssm/2014-11-06.openapi.yaml -rate 500`.

## What the numbers mean

- **extra p50, p95, p99** are the proxy's delay minus the direct delay, in milliseconds, from k6's `http_req_duration`. p50 is the middle call, p95 and p99 the calls slower than 95 and 99 out of 100. Each repeat runs at a fixed rate (calls keep coming on schedule even when responses slow down).
- **cpu us/call** is the processor time the proxy process used during the run (from `/proc`, or `ps` on a Mac) divided by the calls made, in microseconds. `/proc` counts in hundredths of a second, so very short runs are coarse.
- **allocated KB/call** is the growth of `go.memory.allocated` (memory the proxy handed out, counting memory freed again), from the proxy's own telemetry, from 16 seconds before the run to 16 seconds after it, divided by the calls made. The OpenTelemetry Go library re-reads Go's counters at most every 15 seconds, so the test waits 16 seconds before and after each proxy run; a shorter wait read a stale value and showed 90, 35 and 45 KB for the same load. Use runs of hundreds of calls a second or more. The first line printed names the scenario (call, response size, rate, length, repeats).
- **peak memory** is the highest resident memory of the proxy, sampled once a second during the run.

The fake vendor, receiver and k6 run on the same computer as the proxy, so the numbers compare builds with each other, not with a real deployment.

## Call shapes

`small-json` (SSM `GetParameter`, 200 bytes), `medium-json`, `large-json` and `huge-json` (SSM `GetParametersByPath`, about 30 KB, 115 KB and 500 KB), `slow` (small, after 50 ms) and `xml` (an S3 `ListObjectsV2` of 50 files, about 7 KB of XML). Run `xml` with the S3 spec: `-spec specs/aws/s3/2006-03-01.openapi.yaml`. The others take the SSM spec.

A streamed response, `stream-sse`, is an Anthropic answer of 100 Server-Sent Events (about 13 KB), each sent and flushed on its own, checked against `specs/anthropic/messages/2023-06-01.openapi.yaml`: `-spec specs/anthropic/messages/2023-06-01.openapi.yaml -shape stream-sse`. Each call gives the proxy 100 items to check, each with a record and a span, so its cost per call is about 100 small calls' worth. The delay is to the last event. `make load` runs it at 50 and 100 calls a second (5,000 and 10,000 items a second).

A multipart upload, `multipart`, is an OpenAI transcription: a 300 KiB audio file and the text parts `model` and `language`, checked against `specs/openai/audio/2026-11-24.openapi.yaml`: `-spec specs/openai/audio/2026-11-24.openapi.yaml -shape multipart`. The proxy reads it part by part as it passes and only counts the file. `multipart-long-prompt` adds a 1 MiB `prompt`, a text part the proxy keeps and checks, so it shows what the text parts cost. k6 builds the body itself (`FILE_BYTES`, `PROMPT_BYTES`), as a body that large can't go in an environment variable. `make load` runs them at 100 and 50 calls a second.

## The disk queue and an outage

Every `make load` line gives the proxy's exporter a disk queue (`-disk-queue`: `queueFolder` in a fresh folder of the run, `queueDisk: 1GiB`), so every build is measured as it runs with one (Peter, 2026-11-27). In normal traffic the disk is not touched. `make load-compare` leaves it off, since an older build refuses the setting.

`-outage 20s` has the fake receiver answer records and spans with 503 for 20 seconds in the middle of each proxy repeat, as a collector in a short outage does, so the memory queue fills and the rest goes to disk. The repeat then waits until the proxy has sent everything. `make load` has one such line: the small call at 1000 a second, 60 second repeats. After the usual table it prints, per repeat, the records and spans the proxy lost by its own count (`hotline.exporter.dropped`; it should be 0), the most bytes its disk queue files took at once (`hotline.exporter.queue.disk.usage`), the longest an item waited (`hotline.exporter.queue.oldest.age`) and how long it took, once the receiver was back, until nothing waited. The extra delay in the first table shows that the calls did not wait meanwhile; compare it with the line at 1000 a second without an outage. The line sends the proxy's numbers every second (`-metric-interval 1s`), so the waits are read to the second.

## Judging a fix against main

`make load-compare BASE_PROXY=<the built hotline-proxy of main>` runs one repeat of main and one of this checkout, taking turns, three times over for each of nine lines (small 1000 a second, 30 KB at 400, 115 KB at 200 and 500, 500 KB at 50, XML at 500, and small at 5000, 10000 and 20000, past what the proxy can handle). `compare.txt` opens with the two commits measured; give the other one as `BASE_COMMIT=<commit id>`. The spread between one build's three repeats is the noise of the computer. Nothing is averaged. The table at the end (also in `load/results/compare.txt`) lists every repeat and gives the range of change of the branch against main: from its best repeat to its worst. If even the worst repeat is below main, the fix is real, not noise.

Other lines can be given instead, for example only the uploads: `make load-compare BASE_PROXY=... LOAD_RUNS='"multipart 100 $(OPENAI_AUDIO_SPEC)" "multipart-long-prompt 50 $(OPENAI_AUDIO_SPEC)"'`.

In CI: Actions tab, "load test", Run workflow, pick the branch and fill in `compare_with` with a full commit id, for example the one `git rev-parse origin/main` prints. A branch name is refused: the run may wait hours for the load machine, and the branch could move meanwhile. A run whose two sides have the same proxy code stops before measuring.

## Keeping the proxy off the other programs' cores

On a 4 core computer the proxy, k6, and the fake vendor and receiver all compete for the same cores, so at a few thousand calls a second a slow run may only show a computer that is full. `-proxy-cpus 0,1` (or `HOTLINE_LOAD_PROXY_CPUS`) starts the proxy under `taskset` on those cores; start the load test itself on the others, for example `HOTLINE_LOAD_PROXY_CPUS=0,1 taskset -c 2,3 make load`. The workflow does this on its own runner (2 cores, so core 0 for the proxy and core 1 for the rest), see `docs/decisions/load-runner.md`. Linux only, and unset by default, so a laptop run is unchanged.

## Profiles and the exact memory number

The runner starts the proxy with `--profile-address`, so it serves Go's profile pages at an address of their own (off by default in the proxy; see `docs/decisions/profile-pages.md`). An older build without that option gets `telemetry.pprof: true` in its config instead, and serves the pages on its admin port, as it did. The lines marked `-profile` (115 KB at 200 a second, 500 KB at 50, XML at 500, the small call at 5000) run once more after the repeats, not counted in the numbers, and save `profile/cpu.pprof` (where processor time goes), `profile/allocs.pprof` (where memory is handed out) and `profile/mutex.pprof` (which locks goroutines waited on, and how long, over the same middle of the run as `cpu.pprof`: the proxy samples one wait in 100 while its profile pages are on) in the run folder. Open one with `go tool pprof -http=: load/results/run-005/profile/allocs.pprof`.

With `GRAFANA_PYROSCOPE_URL` (Grafana Cloud's Pyroscope address, a repository variable in the workflow), `GRAFANA_PYROSCOPE_USERNAME` and `GRAFANA_PYROSCOPE_PASSWORD` (a token that may write profiles; the workflow reuses the `K6_PROMETHEUS_RW_PASSWORD` secret, so that token needs the `profiles:write` scope too) set, the runner also uploads `cpu.pprof` and `allocs.pprof` to Pyroscope under `hotline-proxy{shape,rate,label}`. Without the address nothing is sent, and a failed upload is only a warning. Only the load test does this; the proxy never sends profiles anywhere. 

The same setting also serves `/debug/vars`. When the runner finds that page, it reads the proxy's total bytes handed out from it at once, so it does not wait the 2 times 16 seconds for the telemetry number (about 32 seconds less per repeat). A proxy without the setting (for example an older `main`) is still measured the old way, with the wait.

The proxy sends its own numbers every second unless `HOTLINE_LOAD_METRIC_INTERVAL` (or `-metric-interval`) says otherwise; the workflow sets `60s` for `make load`, so Grafana gets one point a minute for each series: within a window the proxy keeps the latest value of a gauge and the total of a counter. A long interval needs a proxy started with `--profile-address`, which serves its memory exactly (`make load` has it; `make load-compare` may measure an older build without it, so it stays at 1s); the runner refuses the combination.

## Many specs at once

`-more-specs specs/aws` makes the proxy load the spec of every folder in `specs/aws` besides the one in `-spec` (12 more, about 5 MB of YAML), each on a host of its own that no call goes to. Calls still go to `-spec`'s api, so the lines show what a proxy that knows many apis costs in memory. `make load` has two such lines, `large-json` at 200 a second and `huge-json` at 50, labelled `all-specs`. An idle proxy with all of them loaded held about 114 MB resident when tried by hand.

## Very high rates, and a long run

`make load` also sends the small call at 5000, 10000 and 20000 a second, and once at 5000 a second for 120 seconds (label `long`) to show memory that creeps up slowly. k6, the fake vendor and the proxy share one computer, so at some rate k6 itself cannot send fast enough: k6 then reports dropped iterations (calls it did not make) and the achieved rate falls below the one asked for. Read that as the limit of the test computer, not of the proxy.

## WebSockets

The `live-plain`, `live-alone` and `live-context` shapes open Gemini Live sessions instead of calls: `-sessions 50` keeps 50 open at once, each for the whole repeat. Each app sends a setup, then 40 ms of 16 kHz audio every 40 ms (25 messages a second, about 1.8 KB each), and the fake vendor answers each chunk with 40 ms of its own 24 kHz audio (about 2.7 KB) and every 25 chunks asks for a tool call, which the app answers. So a session carries about 50 messages a second, both ways together. The proxy names and checks each message against `load/live/live.openapi.yaml`, Gemini Live's opening call with its operations and messages listed in AsyncAPI's shapes (`x-async-api`, see `docs/spec-marks.md`).

The `kraken-plain`, `kraken-alone` and `kraken-context` shapes open sessions on a fake Kraken (Spot WebSocket v2, market data), checked against `specs/kraken/spot-websocket/v2.openapi.yaml`; the real Kraken is never called. Each app subscribes to the order book of BTC/USD and of a pair Kraken does not know, so it gets a reply and a snapshot, and a failure, then sends a ping every 40 ms (25 a second). The fake Kraken answers each ping with a pong carrying the same `req_id`, and an update of the book (about 0.3 KB), and sends a heartbeat once a second. So a session carries about 75 small messages a second, both ways together, and shows every role: requests, replies, an answer and pushes. The delay is from a ping leaving to its pong arriving. The `make load` lines copy the Gemini ones: 20, 50 and 100 sessions plain, 50 packed alone and 50 packed against earlier messages.

The shapes differ only in how messages are packed: `plain` not at all, `alone` each message compressed on its own (`no_context_takeover`), `context` each against the earlier ones, as most apps do.

Stock k6 cannot do the last: its WebSockets use `gorilla/websocket`, which only packs each message alone. So the load test runs its own k6: `make k6` builds k6 v1.8.3 with `load/k6ws` added, by xk6 v1.5.1, into `load/out/k6`, and builds it again only when that code changes. `load/k6ws` is a separate module, kept out of `go.work` so k6's own modules never change the proxy's, and only passes the call on to `load/live`, which runs either vendor's session with `coder/websocket` and is tested in this module. The workflow builds this k6 too, instead of downloading one.

One line: `go run ./load/cmd/load -k6 load/out/k6 -proxy load/out/hotline-proxy -spec load/live/live.openapi.yaml -shape live-context -sessions 50`, or for Kraken `-spec specs/kraken/spot-websocket/v2.openapi.yaml -shape kraken-context`.

What the table says, per repeat:

- **messages**: both ways, through the proxy.
- **extra p50, p95, p99**: from a chunk of audio (or a ping, for Kraken) leaving the app to the vendor's answer arriving, through the proxy minus direct, in milliseconds.
- **cpu us/msg** and **KB/msg**: the proxy's processor time and memory handed out, per message.
- **peak MB** and **KB/session**: the proxy's highest resident memory, and its growth over the memory just before the repeat, per open session.
- **records/s** and **spans/s**: the message records, and the spans sent with WebSocket ones, that the receiver got per second of the repeat.
- **checked**, **skipped**, **unknown**: messages whose check ran, whose check did not (by reason in `result.json`, such as `overloaded`), and that matched no schema. **unread**: sessions whose messages could not all be read, for lack of room for the copies. **dropped**: records and spans the proxy's exporters lost, by the proxy's own count (`hotline.exporter.dropped`).

The proxy sends records and spans every 15 seconds unless 512 are waiting, so after each repeat the runner waits until it has a record for every message k6 counted, for at most 20 seconds. The lines marked `-profile` (100 sessions plain, 50 packed against earlier messages) save profiles as the call lines do.

These answer one open question from the WebSocket requirements: whether a record and a span per audio chunk stay. They do while the receiver gets as many records as there were messages and nothing is skipped.
