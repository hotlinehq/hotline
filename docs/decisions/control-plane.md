# Control plane decisions

The requirements are `control-plane/administration/requirements.md` in the project files; the numbers A1 to A40 there are the answers behind these decisions.

1. **A module and program of its own**, `src/hotline-control-plane`, in this repository (Peter, 2026-12-21, A14). It is built in 15 pull requests; the first brings the admin API's file, its code and a health check.
   - Revisit if the control plane needs another licence.
2. **The OpenAPI file is written first**, `internal/adminapi/openapi.yaml`, version 3.1, and Go code is made from it by mainline oapi-codegen through our own templates (Peter, 2026-12-21, A7, A10: "without runtime library", "own our own code template"). The code imports Go's standard library alone, with `encoding/json/v2` and the standard `uuid` package.
   - Confirmation: CI runs `make api-code` and fails when the committed code differs; `check-api-imports.sh` fails when the API code imports anything from outside the standard library.
3. **The file's rules are checked by generated code.** For each operation the templates write one call of package `internal/operation` that states what the request holds and the rules it keeps. That package, written by hand, reads the request once and checks as it reads.
4. **The generator stops at a rule it does not know**, such as `uniqueItems`, a login rule, a cookie or a misspelt word, so the published file never promises a check that is not made. A template can stop only by failing, so it takes a slice past the end of the message it wants to show. Each operation states its own `security`, `[]` for none, as the generator drops a misspelt login rule of the whole file and tells nobody. A rule is added to the templates and to package `operation` together, when an operation first needs it.
   - Confirmation: `check-api-rules.sh` changes the sample file one rule at a time and expects the generator to stop each time.
5. **Every error is an RFC 9457 problem** (Peter, 2026-12-21, A8), also a 404, a 405 and a panic. A request that breaks rules gets a `422` that lists each place, such as `body.items[0].sku`, at most 100. A request that cannot be read gets a `400`, `413` or `415`. A 500 tells the caller nothing; the log has the rest.
   - A text that is not UTF-8 is refused, and a problem that must repeat one shows replacement characters.
6. **What the file does not name is ignored**: a field of a body or a parameter of a query (Peter, 2026-12-22). So a newer program can talk to an older control plane, and a proxy in front may add parameters. The price is that a misspelt optional name is not pointed out. As the readers ignore other fields, a request in the file may not say `additionalProperties`; the generator stops at it.
   - Revisit if misspelt names that nobody notices turn out to cause real trouble.
7. **Generated types stay in `internal/adminapi`** (Peter, 2026-12-21, A6). They are turned into the control plane's own types there, which carry no JSON tags.
8. **`/livez` alone for now.** `/readyz` comes with the database, as ready will mean the database can be reached.
9. **Which package may import which is checked from the second pull request on**, when the first domain package comes. Now there are two arrows: `cmd` to `adminapi`, and `adminapi` to `operation`.

## Tripwires

- Confirmation: CI fails when the API code imports anything outside Go's standard library, when the generated code differs from the OpenAPI file, and when the generator takes a rule it does not check.
- Revisit if oapi-codegen changes what its templates get so often that keeping ours costs more than a generator of our own, or a rule we need cannot be written in a template.
