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

[lineage.js](lineage.js) is the one place the lineage is written: every message, every field, its example, the part of the proxy that writes it and the data it comes from. The `data-lineage` skill ([.claude/skills/data-lineage](../../../.claude/skills/data-lineage/SKILL.md)) says how to bring it up to date after a change to the records: list every field the code sets, place each one, then rewrite `lineage.js` and `fields.md`. There is no build code; the page reads `lineage.js` as it is.

The field names come from the code; where each field comes from, and the examples, are written from reading it.
