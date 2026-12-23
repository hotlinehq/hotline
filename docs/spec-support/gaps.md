# What Hotline does not support from OpenAPI and AsyncAPI

What the proxy can't read today, checked 2026-11-21 against `hotlinehq/hotline` main (commit f00ecbf), mostly `src/hotline-proxy/internal/spec/` and `internal/santhosh/` (since 2026-12-21 `src/hotline-spec/spec/` and `santhosh/`).

What the edge proxy will support is in [support-list.md](support-list.md), and the order of the work in [roadmap.md](roadmap.md).

How to read the marks:
- **[code]**: read in the code on main.
- **[inferred]**: follows from the code, but not run or tested.
- **Matters**: how much the gap hurts recording and checking vendor traffic. **High** means real vendors hit it and a bad call can pass, or a good call is flagged. **Low** means rare, or only a note in the spec.

One fact first: the schema checker on main is the santhosh JSON Schema library (Peter's fork), set to Draft 2020-12. Replacing it with katydid was abandoned for now (spec-checks 53, Peter, 2026-11-26). So the JSON Schema section below is short, and the katydid gaps are kept only in case that plan comes back.

## 1. Spec versions

Only the newest versions need support (Peter, 2026-11-21), so OpenAPI 3.0, Swagger 2.0 and AsyncAPI 2.x are not gaps.

| Gap | Matters | Source |
|---|---|---|
| Fixed on 2026-11-21 (M0): only `openapi: 3.2.*` loads now. Its new parts load but are skipped quietly until built; `itemSchema` was built in M2, `QUERY` and `additionalOperations` in M3 (2026-11-22), and `in: querystring` in M3 part 2 (2026-11-23). | Medium: `itemSchema` is how 3.2 describes Server-Sent Events | [code] `spec.go` Parse |
| A standalone AsyncAPI file is not read. Messages exist only inside an OpenAPI file, under `x-async-api`. The control plane converts one to that form (2026-12-23). | Medium | [code] `messages.go` |

## 2. OpenAPI: servers and paths

| Gap | Matters | Source |
|---|---|---|
| Fixed on 2026-11-23 (second sweep): every `servers` entry is read for its base path (like `/v1`), and `servers` on a path or an operation take over from the ones above, as OpenAPI says. Only the base path is used. | Medium | [code] `spec.go` basePaths |
| Fixed on 2026-11-21 (M1): the host of a servers address is no longer parsed, so a variable in it (`https://{region}.api.com/v1`) keeps the base path `/v1`. A variable in the path is treated like a path value. | Medium | [code] `spec.go` basePath |
| `$ref` to another file (a split spec) is refused. Specs must be bundled into one file. A path or a call that is only a `$ref`, even within the file, is not refused: it is read as having no calls. The control plane joins split specs and writes such paths out (2026-12-23); a spec in the proxy's own config file has to be so already. | Medium | [code] `compile.go` object |
| `webhooks` (the 3.1 top-level section) is not read. Calls the vendor makes to the app are not checked. | Medium: Stripe, GitHub, Slack send webhooks | [code] only `paths` is read |
| `callbacks` are not read. | Low to medium | [code] |
| `links` are not read. | Low: a note for humans | [code] |

## 3. OpenAPI: parameters

| Gap | Matters | Source |
|---|---|---|
| Fixed on 2026-11-23 (second sweep): every style OpenAPI lists is read, `matrix` and `label` path values (`;id=5`, `.5`) and `spaceDelimited` and `pipeDelimited` query lists included. A style OpenAPI does not allow where the parameter lives refuses the spec. | Low: rare in vendor APIs | [code] `compile.go` param |
| Fixed on 2026-12-07 (schema rules, decision 68): an exploded query object that is not `deepObject` (`?lat=1&lng=2`) is read as one object, and a free-form one takes every query name no other parameter reads. | None | [code] splitter `written.go` spread |
| Fixed on 2026-11-23 (second sweep): a parameter or response header described with `content` instead of `schema` is read by its one media type (JSON, form or text) and checked. Both, or `content` without exactly one media type, refuse the spec. | Low | [code] `compile.go` schemaOrContent |
| `allowReserved` and `allowEmptyValue` are ignored. | Low | [code] |
| Fixed on 2026-12-07 (decision 62): unknown request headers and cookies are reported as `not_in_spec`, except a fixed list of standard headers. Unknown response headers are still not. | Low | [code] `unknownHeaders` |
| `Accept`, `Content-Type` and `Authorization` header parameters are skipped, as OpenAPI says. | None | [code] |

## 4. OpenAPI: request and response bodies

| Gap | Matters | Source |
|---|---|---|
| Only JSON (and `+json`), XML, `application/x-www-form-urlencoded` and, since 2026-11-24 (M4), `multipart/form-data` request bodies are read. `text/plain`, `application/octet-stream` and NDJSON sent whole, with no `itemSchema`, are skipped as `unsupported_content_type`. | Medium to high: uploads are common | [code] `check.go` reads |
| `encoding` is read for a multipart file part's types since 2026-11-24 (M4); its `headers`, and `encoding` in forms, are still ignored. | Low | [code] `multipart.go` |
| Fixed on 2026-11-22 (M2): each Server-Sent Event (`text/event-stream`), each JSON Lines line and each JSON sequence record is checked against its `itemSchema`. A stream whose spec gives no `itemSchema` is still skipped as `streaming`. | High for AI vendors | [code] `stream.go`, `internal/tap/sse.go`, `internal/tap/lines.go` |
| Bodies over 2 MiB are skipped (`body_too_large`). | Medium | [code], a chosen limit |
| Unknown response headers are not reported; a status the spec doesn't list is. | Low | [code] |

## 5. OpenAPI: security schemes

| Gap | Matters | Source |
|---|---|---|
| Only whether a credential is present is checked, never its form. `http` basic and bearer, `oauth2` and `openIdConnect` all mean "some Authorization header". | Low: by design, credentials are never read | [code] `readSchemes` |
| OAuth scopes are ignored. | Low | [code] |
| `mutualTLS` sends nothing the proxy sees, so it counts as no login. | Low | [code] |

## 6. JSON Schema (santhosh, Draft 2020-12)

| Gap | Matters | Source |
|---|---|---|
| Fixed on 2026-11-22 (M3): a failed `oneOf` or `anyOf` with a `discriminator` reports the problems of the branch its field picks, using `mapping`, the schema names and `defaultMapping`. Pass or fail is unchanged, as OpenAPI says. The `allOf` form is loaded and ignored. | Low to medium | [code] `discriminator.go`, santhosh `branch.go` |
| Formats checked: only date-time, date, email, uuid, uri, ipv4, ipv6, int32, int64. Others (hostname, time, duration, uri-reference, regex and more) pass anything. Unknown formats pass too. | Low | [code] `ignoredFormats` |
| `contentMediaType` with `contentSchema` is checked only for `application/json`, with optional base64. Other inner types are not. | Low | [code] `jsonText` |
| Remote `$ref` and `$id` addresses outside the spec are refused. | Low | [code] `outside` loader |
| `xml` notes: namespaces are ignored and a DOCTYPE is refused. | Low | docs/spec-marks.md |
| `example`, `examples`, `default`, `readOnly` and `writeOnly` are notes only; a `readOnly` field sent in a request is not flagged. | Low | [inferred] library default |

Only if the abandoned katydid plan comes back (spec-checks 53): `contains`, `prefixItems`, `propertyNames` and `unevaluated*` are silently ignored, and `uniqueItems`, `$defs` references and boolean schemas are refused. Detail: `katydid-sole-engine/draft2020-12-results.md` in the project files. That would turn several Low rows above into High.

## 7. AsyncAPI (inside `x-async-api`)

| Gap | Matters | Source |
|---|---|---|
| Protocols: only WebSocket after an HTTP `101`. Kafka, MQTT, AMQP, NATS, SNS/SQS as AsyncAPI, and SSE described as AsyncAPI are not read. | Medium: SQS and SNS are covered by OpenAPI instead | [code] |
| `servers` and `channels` are not read. One WebSocket is one channel; the route's OpenAPI path stands in for the channel address. | Low for WebSockets | [code] only operations and defaultContentType are allowed |
| Channel parameters (values in the address) are not read; the OpenAPI path and query parameters cover the WebSocket's URL. | Low | [code] |
| Bindings (`ws` query and headers, and others) are ignored silently. | Low: OpenAPI parameters cover the upgrade call | [code] key never read |
| Fixed on 2026-11-21 (M1): traits on an operation or a message refuse the spec, saying to write what they add into the operation or message itself. Merging them in comes later if a vendor needs it. | Medium: vendors use traits to share these | [code] `messages.go` |
| Message `headers` are not read, and `correlationId` in `$message.header` refuses the spec. WebSocket messages have no headers. | Low for WebSockets | [code] `correlation` |
| `correlationId` reads one field only; a list index reads one item, so a tool call with several calls records only the first id. | Medium for multi-call AI tool use | [code] and docs/spec-marks.md |
| `reply.address` and `reply.channel` refuse the spec (dynamic reply addresses such as a reply topic). | Low for WebSockets | [code] |
| `schemaFormat` (Avro, Protobuf, RAML schemas) is not supported: a payload must be a `$ref` to an OpenAPI JSON Schema. Since 2026-11-21 (M1), a `schemaFormat` that is not JSON Schema, on a message or its payload, refuses the spec instead of being ignored. | Low to medium | [code] `messages.go` |
| An inline payload schema is refused; it must be a `$ref` to `components/schemas`. | Low: a style rule | [code] |
| Non-JSON messages (binary, `audio/pcm`, Protobuf, MessagePack) are recorded as `unknown` and not checked. One content type per side. | Medium: realtime audio APIs | [code] |
| Messages are named only by `x-hotline-match` marks; there is no AsyncAPI way to name them, and a match mark inside a list is refused. | Low: our own choice | [code] |
| Operation `security`, `tags`, `externalDocs`, message `examples` and `summary` are ignored. | None | [code] |
| No pairing in the proxy: an unanswered request or a wrong reply is found later, in the data store. | By design (Q5) | docs/spec-marks.md |

## What looks worth doing first

1. Streamed responses: done (M2). Each Server-Sent Event, JSON Lines line and JSON sequence record is checked.
2. Multipart bodies: done (M4), the text parts are checked and the file parts counted.
3. Server variables in the host: done (M1), the base path is kept.
4. AsyncAPI traits: done (M1), they refuse the spec.
