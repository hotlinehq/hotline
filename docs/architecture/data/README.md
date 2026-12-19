# What the proxy produces

Everything about the data `hotline-proxy` sends out: which messages, every field in them, and where each field comes from.

- [Where each field comes from](https://hotlinehq.github.io/hotline/reference/lineage/), on the docs site: every message the proxy sends (each record, its trace, and the extra fields `content: full` adds to the file exporters' lines), field by field, with its type, an example value, the package that sets it and the sources its value comes from. Laid out like Marquez: drag the boxes, pan and zoom, click a field to light up its path and see its details on the side. To see a change before it is merged, run the site locally (`site/README.md`) and open http://localhost:4321/hotline/reference/lineage/.
- [openlineage.json](openlineage.json): the same lineage as one [OpenLineage](https://openlineage.io) run event: one input dataset per group of sources, one output dataset per message, and the column lineage facet saying which sources each field comes from. Any OpenLineage tool, such as Marquez, can load it.
- [data-flow.c4](data-flow.c4): the data flow as LikeC4 views, part of the same model as [../hotline.c4](../hotline.c4), with your app on the left and the vendor on the right: `dataFlow` (the call), `dataRecords` (how a record is made and sent) and `dataFields` (which part writes which fields).

  ```
  pkill -f likec4
  npx likec4@1.61.1 start docs/architecture
  ```

  Then open http://localhost:5173/view/dataFlow.

## Keeping it true

The lineage is worked out from the code, not written by hand (Peter, 2026-12-15). `make lineage` runs [tools/go-lineage](../../../tools/go-lineage), which reads the proxy's Go code in SSA form (every variable set once, so a value can be followed back to where it was made). For every field the proxy sets, it walks the value backwards: through function calls and returns, struct fields and the places that write them, until it reaches something outside the proxy's code, such as `net/http.Request.Host` or `time.Now`. It writes `openlineage.json`, which the docs site copies when it is built.

What the code alone cannot say is in [tools/go-lineage/rules.txt](../../../tools/go-lineage/rules.txt): which calls make a field, which struct types are the messages, which library calls a value passes through, and which group each source belongs to. A source no group fits fails `make lineage`, so a new one is never missed.

Examples of values are in [tools/go-lineage/examples.txt](../../../tools/go-lineage/examples.txt), one line per field: the message, the field and the example, cut by tabs. A field the code only sets to constants gets its example from the code. An example for a field that is gone fails `make lineage`.

CI runs `make lineage` and fails when the committed file differs. After a change to the records, run it and commit `openlineage.json`.

Known limits of this first version: it reads the code for Linux only; bodies of both sides pass through the same code, so their sources are one group; a field whose value the walk lost shows under "Not followed to the end".
