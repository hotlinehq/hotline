# What the proxy produces

Everything about the data `hotline-proxy` sends out: which messages, every field in them, and where each field comes from. Drawn from the code, at the commit each file names.

Shown on GitHub:

- [flow.md](flow.md): how one call's data moves through the proxy, and every change made to it, with a diagram GitHub draws.
- [fields.md](fields.md): every OpenTelemetry message the proxy sends (call record, call trace, stream, stream item, WebSocket session and message, probe record and trace, batch record) and the extra fields `content: full` adds to the file exporters' lines. For each field: an example, the part of the proxy that writes it, and the data it comes from.

From a clone:

- [lineage.html](lineage.html): the same as `fields.md`, as a page. Pick a message with the buttons, click a field, and its path from your app or the vendor, through the part of the proxy, lights up. Open it from disk: `open docs/architecture/data/lineage.html`. GitHub shows HTML files as text, so it only works from a clone.
- [data-flow.c4](data-flow.c4): the data flow as LikeC4 views, part of the same model as [../hotline.c4](../hotline.c4), with your app on the left and the vendor on the right: `dataFlow` (the call), `dataRecords` (how a record is made and sent) and `dataFields` (which part writes which fields).

  ```
  pkill -f likec4
  npx likec4@1.60.0 start docs/architecture
  ```

  Then open http://localhost:5173/view/dataFlow.

## Keeping it true

- [lineage.json](lineage.json) is the one place the lineage is written. Change it, then remake `lineage.html`, `fields.md` and [openlineage.json](openlineage.json) (the same data as an [OpenLineage](https://openlineage.io) run event, with its column lineage facet, for lineage tools):

  ```
  cd docs/architecture/data/tool && GOWORK=off go run ./build
  ```

- `tool/scan` reads the proxy's Go code and lists every field it sets, with the file, line and function. Run it after a change to the records and compare its list with `lineage.json`:

  ```
  cd docs/architecture/data/tool && GOWORK=off go run ./scan ../../../../src/hotline-proxy
  ```

  The field names come from that scan. Where each field comes from, and the examples, are written by hand from reading the code.

`tool` is its own Go module, outside `go.work`, so it never becomes part of the proxy's build; hence `GOWORK=off`.
