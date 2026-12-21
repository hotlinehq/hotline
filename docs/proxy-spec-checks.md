# Checking calls against the vendor's OpenAPI spec: requirements

*Agreed with Peter, 2026-10-29. Built in two steps: the shared apis in the config (decisions 10 and 11), then the checks. Scenarios: `src/hotline-proxy/internal/proxy/features/checks.feature`.*

## What the feature is

The proxy checks each call against our copy of the vendor's OpenAPI spec (the vendor's published description of its API). Peter's point (2026-10-29): a check is not only about the JSON body. For each route the spec describes every part of the request, and says which parts are required:

- **path values**, like `{sessionId}` in `/v1/customer_sessions/{sessionId}`;
- **query values**, like `?page=2`;
- **headers**, like `Idempotency-Key`;
- **cookies** (rare in vendor APIs);
- **the body**, in JSON or form data, with its content type.

All of these take part in the check. The response is checked the same way: its status code, its headers and its body.

## Already settled by earlier decisions

- **Both ways.** Requests and responses are checked (spec section 1; capabilities review item 15).
- **Never in the way.** The call streams through untouched. Each side is checked as soon as it is whole, alongside the call: the request once it is sent, the response once it has arrived. The app never waits for them, and they never block, change or refuse a call (Peter, 2026-10-31). The proxy only reports; the control plane judges.
- **Results name the place and the rule, never the value.** They go in `hotline.schema.request.errors` and `hotline.schema.response.errors`, for example `$.amount required missing`.
- **Skipped checks say why**, in `hotline.schema.skipped`: `body_too_large` (over 2 MiB; 1 MiB until 2026-11-01), `body_not_sent` (the request body never went to the vendor whole, so only its start was seen; decision 72 in `docs/decisions/spec-checks.md`), `no_spec_route`, `streaming`, `unsupported_content_type`, `overloaded`, and `check_failed` when the check itself failed on a bug: the proxy logs it with its stack and counts it in `hotline.panics.caught`, and the call goes on as if no check had run (security decision 1, 2026-12-04).
- **Body types.** JSON and form data (`application/x-www-form-urlencoded`, as Stripe uses) are checked. Anything else is skipped with `unsupported_content_type`.
- **Who gets checked.** Only calls with a known integration and a host in its `apis`. `not-passed` and unknown IDs get a minimal record and no checks.
- **Spec versions.** Only OpenAPI 3.2 loads (Peter, 2026-11-21). Any other version stops the proxy with a message saying to change the line to `openapi: 3.2.0`. New 3.2 parts the proxy can't check yet are skipped quietly; `webhooks` and `callbacks` are loaded and ignored. Detail: [spec-support/](spec-support/roadmap.md).

## Open questions

None. All nine were answered; see the decisions below.

## Decisions

1. **Extra values not in the spec** (Peter, 2026-10-29). A query value the spec doesn't name is reported. Extra body fields follow the schema's own rule (`additionalProperties`). *Since 2026-12-07 (Peter), a request header or cookie the route's spec does not list is reported too*, as `{part: header, place: x-team-id, rule: not_in_spec}` (the header's name in lower case) or `{part: cookie, place: theme, rule: not_in_spec}`, never its value. Never unknown: the headers HTTP, clients, proxies, the proxy's ingresses and tracing add (`Host`, `User-Agent`, `Accept` and its kin, the `Content-` headers that carry the body, `Transfer-Encoding`, `TE`, `Trailer`, `Connection`, `Keep-Alive`, `Upgrade`, `Expect`, `Cache-Control`, `Pragma`, `Date`, `Origin`, `Referer`, `Range`, every `If-` header, `Via`, `Forwarded`, every `X-Forwarded-` header, `Proxy-Authorization`, `Proxy-Connection`, `traceparent`, `tracestate`, `baggage`, every `Sec-WebSocket-` header, `Authorization` and `Cookie`), the login headers and cookies of the spec's security section, and its `x-hotline-action-header`. An object cookie read one cookie per property knows its properties' names. The headers AWS SDKs add to sign and retry a call (`X-Amz-Date`, `Amz-Sdk-Invocation-Id` and the rest) are listed in our AWS specs instead, by `tools/aws-openapi`, on every path. Response headers stay unchecked for unknown names. The findings follow `checks`: no `headers`, no unknown header; no `cookies`, no unknown cookie.
2. **How a result names the part** (Peter, 2026-10-29; made structured the same day). Each result is a small structured entry, not a sentence, so nobody has to parse text later:
   - `part`: `path`, `query`, `header`, `cookie`, `body` or `status`;
   - `place`: the name (`page`, `Idempotency-Key`) or, in a body, where in it (`$.cartItems[0].quantity`); none for `status`;
   - `rule`: one word from a fixed list, using JSON Schema's own keyword names where one exists: `required`, `type`, `format`, `minimum`, `maximum`, `enum`, `pattern`, `not_in_spec`, `content_type`, and so on;
   - `expected`: what the spec asks for (`integer`, `1`, `uuid`). It comes from the spec, never from the call.
   Never values from the call. In OpenTelemetry the list is a list of key and value maps, which log records allow.
3. **A body type the spec doesn't list** (Peter, 2026-10-29). A content type the spec doesn't list for the route is reported (`part: body`, `rule: content_type`), and so is a body where the spec expects none (`part: body`, `rule: not_in_spec`). The skip reason `unsupported_content_type` stays only for formats the spec lists but the proxy can't read, like XML or file uploads.
4. **A response status the spec doesn't list** (Peter, 2026-10-29). With no `default` response in the spec, it is reported as `{part: status, rule: not_in_spec}`, and the response's headers and body are not checked, since there is no schema for them. A `default` response matches any status.
5. **A limit on results** (Peter, 2026-10-29). At most 20 results for the request and 20 for the response; since 2026-12-07 (Peter) the number is `specChecks.maxRecordedErrors`, a whole number from 1 to 1,000, 20 unless set, one for the whole proxy, and a reload may change it. When there are more, the record also gives the total, in `hotline.schema.request.errors_total` and `hotline.schema.response.errors_total`.
   - **A limit on the work** (Peter, 2026-12-05, security PR 2 Q1 and Q3). One check stops collecting problems once it has found about 1,000, so a body with a great many of them costs no more than that to check. Parts of the check that had found nothing yet still run to their end, so whether the call is valid never changes, and the total can end a little above 1,000. The record then says `hotline.schema.request.errors_cut=true` (or `response`), and `errors_total` counts only the problems found. The cap is the JSON Schema library's compiler setting `MaxErrors`, in Peter's fork (Peter, 2026-12-06, Q5: a compiler setting, like the library's other settings). Revisit if: the control plane never reads `errors_cut`, and the count alone is enough.
   - **A number too long to read is not read** (Peter, 2026-12-06, security PR 2 Q6, replacing Q2 and Q4). Reading a number costs time that grows quickly with its length, so the JSON Schema library (Peter's fork) reads no number longer than 4,096 characters, or with an exponent above 4,096 or below -4,096, such as `1e1000000`: short to write, but a million digits once read. Where a rule needs the number's value (`minimum`, `maximum`, `multipleOf`, `const`, `enum`, `uniqueItems`), it is reported as `{rule: number_too_long}` at its place, and the rest of the body is still checked. A number no rule reads costs nothing and is not reported: `type: integer` and `format: int32` or `int64` tell it from its text. This holds in a JSON body, inside JSON text in a string, and in a query, header, cookie, form or XML value, which is taken as a number only when it is written as one. Inside a choice (`anyOf`, `oneOf`, `not`) the finding is the choice's own, as for any value that fails every branch. Hotline had its own stricter guard of 100 characters and an exponent of 1,000; it was dropped so one limit lives in one place. Revisit if: long numbers are wanted as a finding in themselves, as suspicious data, not only to save time.
   - **Text or a number** (Peter, 2026-12-06, security PR 2 Q7). A query, header, cookie, form or XML value arrives as text. When its schema allows both text and a number, text written as a number is checked as a number first, and as the text it arrived as when that fails; it passes when either passes, and otherwise the number's findings are reported. So `enum: ["123"]` passes `?id=123`, also beside a `$ref`, and `minimum` is checked only while the number reading passes. The choice is made on the value's own schema, so a rule a parent schema adds to it, such as an `allOf` on the object holding it, is not seen when choosing (Peter, 2026-12-06, PR 2 Q8): such a value can be reported as a number when its text would pass. Revisit if: a vendor's specs allow both only to mean "a number, sometimes quoted", and a value under the `minimum` must be reported; or parent rules on such values turn up in real specs, so the whole value must be checked both ways.
   - **JSON text inside a string is read once per check** (security PR 2). Writing the place of each problem inside it used to read the whole text again for every problem.
6. **Formats are checked** (Peter, 2026-10-29). The common, clearly defined formats are checked as rules: `date-time`, `date`, `email`, `uuid`, `uri`, `ipv4`, `ipv6`, `int32` and `int64`. Other formats are ignored. A miss is `{rule: format, expected: uuid}`.
7. **The login key must be present** (Peter, 2026-10-29). When the spec's security section asks for a key or token, the proxy checks only that it is there, and reports a missing one as `{part: header, place: Authorization, rule: required}` (or the query or cookie it lives in). The value is never read, checked or recorded.
8. **Spec features in the first version** (Peter, 2026-10-29). Only OpenAPI 3.1; a 3.0 spec is refused when loaded (since 2026-11-21: only OpenAPI 3.2, and 3.1 is refused too). Shared parts (`$ref`) only within the same file. Lists and objects in query values in the usual OpenAPI ways (`?tag=a&tag=b`, `?filter[status]=open`). Stripe's form bodies (`metadata[order]=…`, `items[0][price]=…`) turned into a JSON-like shape for the schema. Callbacks, webhooks and XML come later.
9. **A broken spec is a config problem** (Peter, 2026-10-29). A schema the proxy can't use (a wrong type name, a `$ref` that points nowhere, a link to another file, an OpenAPI version other than 3.2) stops the proxy at start, is listed by `hotline-proxy validate`, and on a later reload keeps the old config.
10. **One spec, shared by all integrations** (Peter, 2026-10-29). Many integrations can use the same vendor spec, for example hundreds of integrations all calling Talon.One. A spec file is read, checked and turned into ready-to-use schemas once, and every integration that names it uses that one copy. Memory and start time grow with the number of different spec files, not with the number of integrations. The loader already reads each spec file once by its path; the schemas built for checks follow the same rule.
11. **Each vendor api is named once in the config** (Peter, 2026-10-29). The full example is `src/hotline-proxy/internal/proxy/testdata/proxy-example/hotline-proxy.yaml`, a copy of the spec's `proxy-example/hotline-proxy.yaml`.
    ```yaml
    apis:                              # each vendor api, once
      talon-one:
        hosts: [api.talon.one]
        spec: ./specs/talon-one.openapi.yaml
        vendorTimeout: 10s
      stripe:
        hosts: [api.stripe.com]
        spec: ./specs/stripe.openapi.yaml

    integrations:
      - id: talon-shop-a
        apis: [talon-one, stripe]      # names from the apis section
      - id: talon-shop-b
        apis:
          - { api: talon-one, vendorTimeout: 5s }   # an integration may change only vendorTimeout
      - id: not-passed                 # calls with no ID or an unknown ID; optional
        # no apis: these settings apply to any host, and these calls are never checked
        tlsOrigination: false          # built-in default true since 2026-11-01
        vendorTimeout: 30s             # built-in default 60s
        allowInternalIPs: false        # built-in default false
    ```
    - `hosts`, `spec`, `tlsOrigination` and `allowInternalIPs` belong to the api; an integration may change only `vendorTimeout`.
    - An integration naming an api that doesn't exist, or two of its apis sharing a host, is a config problem: refused at start and by `validate`.
    - `not-passed` stays an entry under `integrations`, with its settings written on itself, since it has no apis. An `apis` list on it is ignored with a warning, as today.
    - The old form (hosts and spec written inside each integration) is dropped, since nothing has been released yet.

## How a schema is read: seven rules (Peter, 2026-12-07)

The checks follow these rules, with few written exceptions. The reasons are decisions 64 to 70 in [decisions/spec-checks.md](decisions/spec-checks.md).

1. **The schema library alone decides pass or fail.** Hotline only turns the call into a value and reads its own marks.
2. **One reader.** Every question Hotline asks of a schema goes through one summary of it, built once when the spec loads. A discriminator's branch is found through `$ref` and `allOf`, as the summary looks.
3. **How a place is read is decided once.** A place is read as a list, an object, a file, a JSON part, or an XML shape or root name by one rule. Leave `null` out, then: the schemas that always apply decide; else the choices (`anyOf`, `oneOf`, `then`, `else`) decide when they all agree; else the value is read as it came (a name sent more than once is a list, bracket names or child elements are an object, a part with a file name is a file, a part sent as JSON is JSON, anything else is text), and the library says whether it passes.
4. **A mark inside a choice counts only when the call matched that choice**, and is judged by that choice's own schema. A WebSocket match mark sits outside choices, or the spec is refused.
5. **A mark Hotline cannot use refuses the spec, always**: an unknown `x-hotline-` key, one in the wrong kind of place, one inside a list or on the body itself, one where the reader does not look, or one past a limit.
6. **Lists and objects are written as OpenAPI's styles say, the same in every part.** Spaces around a header's commas are dropped where the header is split; a text header keeps them. In a form or upload, a name sent more than once is a list where the schema says list. A query object written as its properties (`?lat=1&lng=2`) is one object. Where one value is wanted and a name comes twice, the first value is checked; a header sent twice is joined by `, `.
7. **Every limit is in the table below, and reaching one is never silent.**

The exceptions kept: Stripe's bracket names in forms and uploads; files and text too large to keep stand in as empty text; `007`, `+5`, `1e3` and `1.0` are numbers, and only `true` and `false` are booleans; a place that allows text and a number reads digits as a number; WebSocket names are read before the check, from the marked fields only, and a `const` is compared as written; a discriminator never changes pass or fail.

### Limits

| Limit | Where | When it is reached |
|---|---|---|
| 2 MiB | a body, a WebSocket message, a stream item, an upload's text part | skipped as `body_too_large`; an upload's text part is not checked |
| 64 levels | a form or an XML body | finding `form` or `xml` |
| 10,000 levels | a JSON body (Go's own reader) | finding `json` |
| 1,000 parts, 16 KiB of headers a part | an upload | finding `multipart` |
| 1,000 errors | one check | the check stops; the record says `errors_cut` |
| `specChecks.maxRecordedErrors`, 20 unless set | findings a record lists, each side | the rest are counted in `errors_total` |
| 1,000 places | places one schema marks with one mark | the spec is refused |
| 16 ways | ways through choices to one mark | the spec is refused |

## Details settled while building

- A JSON body that cannot be read is reported as `{part: body, place: $, rule: json}`; a form body with a broken escape as `rule: form`.
- Checks use the JSON Schema library `santhosh-tekuri/jsonschema` (Apache-2.0), which follows the JSON Schema version OpenAPI 3.2 uses (Draft 2020-12, as in 3.1). Formats other than the agreed list are switched off in it.
- **Loading a large spec stays cheap** (Peter, 2026-11-01). The JSON Schema library copies all it has read each time it builds a check for a new place in the spec, so one check per call made loading grow with the calls times the shared shapes: the SSM spec (152 calls, 1,189 shapes) took 1.3 seconds and about 950 MB of short-lived memory. Now a schema that is only a `$ref` within the spec uses the check already built for the shape it names, and a schema that needs nothing else from the spec, such as `{ type: string }` on a header, is built apart from the spec, once for each distinct text. SSM now takes about 0.5 seconds and 300 MB, and keeps 4.8 MB instead of 6.3 MB. The vendor spec files are unchanged. The SSM spec is the size test in `src/hotline-proxy-spec/santhosh/santhosh_test.go`.
- **Checks wait in a line capped by memory** (Peter, 2026-11-02, found by the load test: large responses at about 450 a second filled every core with checks, and every call then waited about a second). Checks run on one worker per processor core the proxy may use. A check that finds every worker busy waits in a line, holding its body copy in memory, never on disk. `specChecks.queueMemory` caps the memory the waiting copies take: plain bytes or `KiB`, `MiB`, `GiB`, at least 1 byte, 64 MiB unless set, and a reload may change it. When a new check does not fit, the oldest waiting checks that hold a body give way: each is skipped as `overloaded`, and its record goes out at once. A body larger than the whole cap is skipped when no worker is free. A free worker takes a check of any size.
  - One line and one cap for requests and responses. A response check that needs the route from the request's body joins the line once the request's check has ended.
  - Traces show the wait as `wait for check worker` under each spec check; a skipped one is an error with `error.type=overloaded`. Own telemetry: `hotline.spec_check.queue.memory.usage`, `hotline.spec_check.queue.size`, `hotline.spec_check.dropped`.
  - When the time to stop runs out, checks still waiting are skipped as `overloaded`, and the proxy logs how many (`stop ran out of time, skipped the spec checks still waiting`).

## Which parts run (Peter, 2026-11-08)

`checks` on an api picks the parts to check: `path`, `query`, `headers`, `cookies`, `body` for the request, `status`, `response-headers`, `response-body` for the response, and `messages` for a WebSocket's messages (Peter, 2026-11-19; [spec-marks.md](spec-marks.md), x-async-api). Finding the route and its template always happens. Leaving `checks` out checks every part; `checks: []` checks none, so the record has the route template but no `hotline.schema.*` attributes and the trace has no spec check spans. An unknown name stops the start. A part left out leaves no result and no skipped reason. A body copy is kept only when `body` (request) or `response-body` is picked; the one exception is a spec that names the route's action in the request body (AWS), which needs that body to find the route. It applies on every ingress.

```yaml
apis:
  stripe:
    hosts: [api.stripe.com]
    spec: ./specs/stripe.yaml
    checks: [path, query, headers, status]   # no bodies
```

## What changes in the proxy spec

- Section 1: "JSON checks" becomes checks of every part of the call (path, query, headers, cookies, body; and the response's status, headers and body).
- Section 4.1: `hotline.schema.request.errors` and `hotline.schema.response.errors` become lists of structured entries (`part`, `place`, `rule`, `expected`), at most 20 each, plus the new `hotline.schema.request.errors_total` and `hotline.schema.response.errors_total`.
- The example record in `proxy-example/README.md` changes to the structured form.
- Section 2: the config gains the top-level `apis` section, and integrations name their apis (decision 11). The full example in `proxy-example/hotline-proxy.yaml` changes to match.
- The example Stripe spec gains a route with a form body (`POST /v1/payment_intents`), so form checks can be shown and tested.
