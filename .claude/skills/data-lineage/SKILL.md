---
name: data-lineage
description: Make or update the report of what hotline-proxy produces: every OpenTelemetry message and field it sends, with an example and where each field comes from (docs/architecture/data/lineage.html, lineage.js, fields.md). Use when asked for the lineage page or report, or when a change adds, removes or renames a record, span or batch field.
---

# The data lineage report

The report lives in `docs/architecture/data/`. Lineage here means, for each field the proxy sends, the data it is made from and the part of the proxy that makes it.

- `lineage.js` is the data, and the only file you edit by hand.
- `lineage.html` is the page. It reads `lineage.js` with a plain script tag, so it opens from disk (`open docs/architecture/data/lineage.html`) with no server. Buttons pick one message; a click on a field lights up its path. Change the page only when its layout must change.
- `fields.md` is the same data as tables, for GitHub, which does not run HTML. Write it from `lineage.js` every time `lineage.js` changes.

No build code: no scripts, no Python (Peter, 2026-11-29). You read the code and write the files.

## 1. List every field the code sets

From the repo root, every fixed field name and every semantic convention, outside tests:

```
rg -n --no-heading -o 'attribute\.(String|Int|Int64|Bool|Float64|StringSlice|Slice|Map)\("[^"]+"' src/hotline-proxy -g '!*_test.go'
rg -n --no-heading -o 'semconv\.[A-Z][A-Za-z]+' src/hotline-proxy -g '!*_test.go' | sort -u
rg -n 'Event *= *"' src/hotline-proxy/internal/export/readline.go
```

Leave out labels of the proxy's own numbers (`own.go`, `internal/export/own.go`: `hotline.exporter`, `hotline.signal`, `hotline.drop.reason`, `hotline.certificate.use`) and `verify.go`, which only reads. Names built at run time (a `+` or a variable) need the code around them: for example `"hotline.probe." + q.id` gives one field per probe question.

Compare the list with the `name`s in `lineage.js`. Every field the code sets must be in some message; every name in `lineage.js` must still be in the code.

## 2. Place each field

For each field, read the function that sets it (the file and function `rg` found) and decide:

- **message**: which messages carry it. The messages are the events in `readline.go` (call record `hotline.request`, stream, stream item, WebSocket session and message, probe, batch `hotline.ledger.batch`), the two traces (call, probe), and one file-only message for what `content: full` adds to file lines. Every record also carries the envelope (`time`, `observed_time`, `trace_id`, `span_id`, `flags`, `severity`, `event`), the resource (`service.*` and the `records.transform` labels) and the ledger fields (`hotline.trace.hash`, `hotline.batch.id`, `hotline.batch.index`, `hotline.record.hash`); a batch record has no trace fields and no ledger place.
- **part**: an `id` from `parts` (ingress finder, vendor call timing, body tap, stream and WebSocket reader, spec checks, redaction, record builder, full content, probes, evidence ledger, exporters). Add a part only for a new stage of the proxy, with the files that hold it.
- **from**: `id`s from `sources`: what came in from the app's request, the vendor's response, the connections, or the proxy itself (clock, config and spec, ledger state, latest probe).
- **how**: a few words starting with what was done: copied, counted, hashed, redacted, filtered, checked, timed, worked out. Start with "copied" only when the value passes unchanged.
- **ex**: one example value, in the format `docs/otel-export.md` and `docs/proxy-ledger.md` give. Keep one story across a message (the Stripe checkout call). Cut hashes short with `…`.

Naming rules for rows (Peter, 2026-11-27):

- One row per full field name. No `*` and no grouped names, except headers copied straight from the request or response: `http.request.header.*`, `http.response.header.*`, `hotline.content.request.header.*`, `hotline.content.response.header.*`.
- Values a spec marks `x-hotline-record` are one row, `hotline.recorded.*`, with real examples.
- A name that depends on the call or the config is written with `<...>`, such as `<each records.transform label>`.
- Fields only for the file exporters go in the file-only message (`"fileOnly": true`), never in an OpenTelemetry one.
- Span names are rows too, as `span: <name>`.

## 3. Write lineage.js

`window.LINEAGE = { commit, groups, sources, parts, messages, contentNote }`. Each message is `{ id, label, event, fileOnly?, fields }`; each field is `{ id, name, ex, part, from, how }`. Give each field an `id` unique in the file, `f:<message id>:<n>`. Sort each message's fields by `name`, in plain character order. Set `commit` to `git rev-parse --short HEAD` of the code you read.

## 4. Write fields.md

Rewrite it whole from `lineage.js`, in this shape:

- the title, a line saying it is written from `lineage.js` by the `data-lineage` skill and read at commit `<commit>`, a link to `lineage.html`, and a line of links to each message (`[Call record](#call)`, ...);
- per message: `<a id="<message id>"></a>`, `## <label>`, `Event: \`<event>\`. <n> fields.`, then a table `| Field | Example | Made by | Comes from | How |`, one row per field in the same order, the part as `<label> (\`<files>\`)` and the sources by their labels. Escape `|` in cells.

## 5. Check before you push

- Open the page and click through every message button and a few fields; the browser console shows no errors. With Playwright, open `file://<repo>/docs/architecture/data/lineage.html`, click each `.tb` button, and listen for `pageerror`.
- The step 1 list and `lineage.js` agree, both ways.
- If a part of the proxy or the way data moves changed, update `flow.md` (its steps and Mermaid diagram) and `data-flow.c4`, keeping the app on the left and the vendor on the right, then run `npx likec4@1.60.0 validate docs/architecture`.
