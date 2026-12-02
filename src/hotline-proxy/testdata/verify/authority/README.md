# A folder signed under a root authority

`calls/calls.jsonl` is a file exporter's folder from one call, whose batches are signed under the authority in `root.pem` (the `batches` authority of the verify scenarios, signed by the test root). It holds no key. The end-to-end scenario in `features/program.feature` uses it to check that `hotline-proxy verify` trusts the computer's own root authorities only with `--public-root-authorities`. Verify checks each certificate at the time its batch was closed, so the folder never expires.

To make it again, run the verify scenario "Every required fact holds" and copy its `calls` folder and `root.pem`.
