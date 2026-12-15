# Data lineage from the code

Where every field the proxy sends comes from, worked out from the Go code instead of written by hand (Peter, 2026-12-15). The tool is `tools/go-lineage`, run by `make lineage`; the page and the files are described in [docs/architecture/data/README.md](../architecture/data/README.md).

1. **Read the code with Go's own SSA library** (`golang.org/x/tools/go/ssa`), not CodeQL and not gopls. A spike found the sources of 107 of the 154 names of the hand-written lineage in under seven seconds. CodeQL needs a 1 GB closed engine and its own query language; gopls jumps around the code but cannot follow a value.
2. **Q1: sources keep the code's own names**, such as `net/http.Request.Host` or `time.Now`, with no mapping to readable names for now. Revisit if: the code's names are too hard to read on the page; then add a mapping in the rules.
3. **Q2: the output is OpenLineage** (a run event, spec 2.0.2, with the column lineage facet), not a format of our own, so any OpenLineage tool can load it. The page shows, as before, which groups of inputs each field comes from.
4. **Q3: about fifteen rules put each source in a group**, by package and type, in `tools/go-lineage/rules.txt`. A source no rule fits fails `make lineage`. First iteration. Revisit if: the rules need more than about ten exceptions; then mark the places where data enters in the proxy's code.
5. **Q4: the page stays our own `lineage.html`**, reading `openlineage.js`, so it opens from disk with no server; Marquez is not needed. Revisit if: the lineage is shared with people who already run Marquez; `openlineage.json` loads there unchanged.
6. The hand-written `lineage.js` and the `data-lineage` skill are gone, and the short "how" of each field went with them, as the code cannot give it.
7. Two groups were added to the four of before: "Request or response body", as both sides' bodies pass through the same code and the code alone cannot tell them apart, and "Not followed to the end", for a value the walk lost. Revisit if: the body code is split by side, then the body group can go.
8. **Each field has its Go type and an example** (Peter, 2026-12-15). The type comes from the code. When the code only ever sets a field to constants, the field lists them all as its values ("one of ..."), named as their package names them, such as `log.SeverityInfo`; the examples file may not give such a field an example. Other fields take their example from `tools/go-lineage/examples.txt`, filled once from the old `lineage.js`. An example for a field the code no longer sets fails `make lineage`. Both go into the schema facet: the type as `type`, the example as the `description`. Revisit if: the feature tests write records to a file; then take the examples from there.
9. **The page looks like Marquez's lineage view** (Peter, 2026-12-15): a canvas to pan and zoom, boxes you drag (each message keeps its layout in the browser), curved links from row to row, and a side panel with the type, example and sources of what you click.
10. **A constant is listed with its value** (Peter, 2026-12-15), such as `constant "passthrough"`, not as a general "fixed in code". So `error.type` lists every value the code can give it. Only constants assigned directly count: a constant used to work a value out, such as a piece of a joined text, the format of a `fmt.Sprintf` or an input of a library call, is left out.
11. **The JSON Schema library's findings are a group of their own**, "Schema check" (Peter, 2026-12-15), not part of "Proxy itself".

## Tripwires (2026-12-15)

- Confirmation: the lint workflow runs `make lineage` and fails when the committed OpenLineage files differ, and `lineage.html` reads `openlineage.js`.
- Revisit if: see the Revisit if lines in the decisions above.
