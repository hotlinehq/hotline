# Every field the proxy sends, and where it comes from

Written from [lineage.js](lineage.js) by the `data-lineage` skill; do not edit by hand. Read from the code at commit `70fc9c3`.
The interactive version, where a click on a field lights up its path: [lineage.html](lineage.html), opened from a clone.

For each field: an example value, the part of the proxy that writes it (file and function), and the data it comes from. Examples are made up but follow the formats in [otel-export.md](../../otel-export.md) and [proxy-ledger.md](../../proxy-ledger.md).

Messages: [Call record](#call), [Call trace](#calltrace), [Stream record](#stream), [Stream item record](#item), [WebSocket session record](#session), [WebSocket message record](#message), [Probe record](#probe), [Probe trace](#probetrace), [Batch record](#batch), [File line extras (content: full)](#filecontent)

<a id="call"></a>
## Call record

Event: `hotline.request`. 54 fields.

| Field | Example | Made by | Comes from | How |
|---|---|---|---|---|
| `<each records.transform label>` | `deployment.environment "prod"` | Exporters (`internal/export describe, appendRecord, batch.go`) | Config and vendor spec | copied from the program and the config |
| `client.address` | `"10.0.4.17"` | Ingress finder (`handler.go ServeHTTP, findIngress, integrationID`) | App connection: IP, TLS, tunnel | copied from the connection, never a header |
| `error.type` | `"connection_timeout" (only when it failed)` | Vendor call timing (`handler.go clientTrace, classify; trace.go`) | Vendor: DNS, connect, IP reached, Clock | worked out: the step that failed and why |
| `event` | `"hotline.request"` | Exporters (`internal/export describe, appendRecord, batch.go`) | Config and vendor spec | fixed for each kind of message |
| `flags` | `"01"` | Ingress finder (`handler.go ServeHTTP, findIngress, integrationID`) | traceparent header | copied from traceparent, or new |
| `hotline.batch.id` | `"01936d2f-8a41-7c3e-9b2a-5f0e1d7c4a90"` | Evidence ledger (`ledger.go book.record, book.close`) | Ledger state: batches, keys | the record's place in its batch |
| `hotline.batch.index` | `17` | Evidence ledger (`ledger.go book.record, book.close`) | Ledger state: batches, keys | the record's place in its batch |
| `hotline.client.cancelled` | `false` | Record builder (`record.go record, full`) | App connection: IP, TLS, tunnel | worked out: the app left before the end |
| `hotline.config.version` | `"hotline-proxy.aws-shop.yaml+a3f9c21e07b4"` | Record builder (`record.go record, full`) | Config and vendor spec | copied |
| `hotline.ingress` | `"forward_proxy"` | Ingress finder (`handler.go ServeHTTP, findIngress, integrationID`) | Request line: method, vendor address, App connection: IP, TLS, tunnel | worked out from how the request came |
| `hotline.integration.id` | `"checkout"` | Ingress finder (`handler.go ServeHTTP, findIngress, integrationID`) | Proxy-Authorization user name, Config and vendor spec | copied; not-passed when the config does not name it |
| `hotline.probe.record_hash` | `"sha256:91a7…"` | Probes (`probe.go, path.go`) | Latest probe of the vendor | copied from the latest probe of the endpoint |
| `hotline.probe.side` | `"vendor" (failed calls only)` | Probes (`probe.go, path.go`) | Latest probe of the vendor | copied from the latest probe of the endpoint |
| `hotline.probe.time` | `"2026-11-27T14:09:58.120Z" (failed calls only)` | Probes (`probe.go, path.go`) | Latest probe of the vendor | copied from the latest probe of the endpoint |
| `hotline.probe.trace_id` | `"7c2e…"` | Probes (`probe.go, path.go`) | Latest probe of the vendor | copied from the latest probe of the endpoint |
| `hotline.probe.verdict` | `"silent_drop_at_vendor" (failed calls only)` | Probes (`probe.go, path.go`) | Latest probe of the vendor | copied from the latest probe of the endpoint |
| `hotline.record.hash` | `"sha256:e3b0c44298fc1c14…"` | Evidence ledger (`ledger.go book.record, book.close`) | Ledger state: batches, keys | hashed over every other field and the resource |
| `hotline.recorded.*` | `hotline.recorded.rpc.method "Charge.create", hotline.recorded.messaging.destination.name "invoices"` | Spec checks (`speccheck.go, internal/spec`) | Request body: JSON, XML, form, Request headers, Multipart upload: text and file parts, Config and vendor spec, Response body: JSON, XML | copied from body values and headers the spec marks x-hotline-record, each as hotline.recorded.<name> (hotline#239) |
| `hotline.request.body.hash` | `"sha256:9f86d081884c7d65…"` | Body tap (`body.go tap`) | Request body: JSON, XML, form, traceparent header | hashed, salted with trace and span id |
| `hotline.request.files` | `[{name "file", size 48213, content_type "audio/mpeg", file_name "REDACTED"}]` | Stream, WebSocket and upload reader (`stream.go, websocket.go, wsmessages.go, parts.go`) | Multipart upload: text and file parts, Config and vendor spec | read part by part; file name REDACTED unless marked |
| `hotline.response.body.hash` | `"sha256:2c26b46b68ffc68f…"` | Body tap (`body.go tap`) | Response body: JSON, XML, traceparent header | hashed, salted with trace and span id |
| `hotline.schema.request.errors` | `[{part "body", rule "required", place "/email", expected "string"}]` | Spec checks (`speccheck.go, internal/spec`) | Request body: JSON, XML, form, Response body: JSON, XML, Request headers, Response headers, Config and vendor spec, Multipart upload: text and file parts | checked; at most 20 per side |
| `hotline.schema.request.errors_total` | `34 (only past 20)` | Spec checks (`speccheck.go, internal/spec`) | Request body: JSON, XML, form, Response body: JSON, XML, Request headers, Response headers, Config and vendor spec, Multipart upload: text and file parts | checked; at most 20 per side |
| `hotline.schema.response.errors` | `[{part "header", rule "type", place "ratelimit-reset"}]` | Spec checks (`speccheck.go, internal/spec`) | Request body: JSON, XML, form, Response body: JSON, XML, Request headers, Response headers, Config and vendor spec, Multipart upload: text and file parts | checked; at most 20 per side |
| `hotline.schema.response.errors_total` | `21 (only past 20)` | Spec checks (`speccheck.go, internal/spec`) | Request body: JSON, XML, form, Response body: JSON, XML, Request headers, Response headers, Config and vendor spec, Multipart upload: text and file parts | checked; at most 20 per side |
| `hotline.schema.skipped` | `"overloaded"` | Spec checks (`speccheck.go, internal/spec`) | Request body: JSON, XML, form, Response body: JSON, XML, Config and vendor spec, Multipart upload: text and file parts | checked against the spec |
| `hotline.schema.status` | `"valid", "invalid" or "skipped"` | Spec checks (`speccheck.go, internal/spec`) | Request body: JSON, XML, form, Response body: JSON, XML, Config and vendor spec, Multipart upload: text and file parts | checked against the spec |
| `hotline.timing.total_us` | `184213` | Record builder (`record.go record, full`) | Clock | worked out: start to end, whole microseconds |
| `hotline.trace.hash` | `"sha256:ef2d127de37b942b…"` | Evidence ledger (`ledger.go book.record, book.close`) | Clock, traceparent header | hashed over the spans |
| `http.request.body.size` | `342` | Body tap (`body.go tap`) | Request body: JSON, XML, form | counted as it passed |
| `http.request.header.*` | `http.request.header.content-type ["application/json"]` | Redaction (`internal/spec redact.go Redact, Hide`) | Request headers, Config and vendor spec | copied from the request headers, only these names: content-type, content-length, date, retry-after, request-id, x-request-id, ratelimit-*, and any the spec marks x-hotline-redact false; secrets never |
| `http.request.method` | `"POST"` | Record builder (`record.go record, full`) | Request line: method, vendor address | copied |
| `http.response.body.size` | `1893` | Body tap (`body.go tap`) | Response body: JSON, XML | counted as it passed |
| `http.response.header.*` | `http.response.header.content-type ["application/json"]` | Redaction (`internal/spec redact.go Redact, Hide`) | Response headers, Config and vendor spec | copied from the response headers, only these names: content-type, content-length, date, retry-after, request-id, x-request-id, ratelimit-*, and any the spec marks x-hotline-redact false; secrets never |
| `http.response.status_code` | `200` | Record builder (`record.go record, full`) | Status and protocol, Vendor: DNS, connect, IP reached | copied, or the proxy's own error status |
| `network.peer.address` | `"52.6.168.31"` | Vendor call timing (`handler.go clientTrace, classify; trace.go`) | Vendor: DNS, connect, IP reached | copied: the IP reached |
| `network.protocol.version` | `"2"` | Record builder (`record.go record, full`) | Status and protocol | copied |
| `observed_time` | `"2026-11-27T14:10:24.012345Z"` | Evidence ledger (`ledger.go book.record, book.close`) | Clock | cut to whole microseconds |
| `process.executable.path` | `"/Applications/Shop.app/Contents/MacOS/Shop"` | Ingress finder (`handler.go ServeHTTP, findIngress, integrationID`) | Mac program (capture ingress) | copied from the capture tunnel |
| `process.pid` | `4127` | Ingress finder (`handler.go ServeHTTP, findIngress, integrationID`) | Mac program (capture ingress) | copied from the capture tunnel |
| `server.address` | `"api.stripe.com"` | Ingress finder (`handler.go ServeHTTP, findIngress, integrationID`) | Request line: method, vendor address, Request headers | copied: the vendor host the app named |
| `server.port` | `443` | Record builder (`record.go record, full`) | Request line: method, vendor address, Config and vendor spec | copied |
| `service.instance.id` | `"proxy-eu-1" from records.transform labels, or a random id per run` | Exporters (`internal/export describe, appendRecord, batch.go`) | Config and vendor spec | copied from the program and the config |
| `service.name` | `"hotline-proxy"` | Exporters (`internal/export describe, appendRecord, batch.go`) | Config and vendor spec | copied from the program and the config |
| `service.version` | `"0.9.0"` | Exporters (`internal/export describe, appendRecord, batch.go`) | Config and vendor spec | copied from the program and the config |
| `severity` | `"INFO", "WARN" or "ERROR"` | Exporters (`internal/export describe, appendRecord, batch.go`) | Status and protocol, Vendor: DNS, connect, IP reached | worked out from status and error type |
| `span_id` | `"00f067aa0ba902b7"` | Ingress finder (`handler.go ServeHTTP, findIngress, integrationID`) | traceparent header | copied from traceparent, or new |
| `time` | `"2026-11-27T14:10:24.000000Z"` | Evidence ledger (`ledger.go book.record, book.close`) | Clock | cut to whole microseconds |
| `tls.protocol.version` | `"1.3"` | Record builder (`record.go record, full`) | Vendor TLS certificate | copied |
| `tls.server.not_after` | `"2027-03-14T23:59:59Z"` | Record builder (`record.go record, full`) | Vendor TLS certificate | copied |
| `trace_id` | `"4bf92f3577b34da6a3ce929d0e0e4736"` | Ingress finder (`handler.go ServeHTTP, findIngress, integrationID`) | traceparent header | copied from traceparent, or new |
| `url.full` | `"https://api.stripe.com/v1/customers/REDACTED?expand=REDACTED"` | Redaction (`internal/spec redact.go Redact, Hide`) | Request line: method, vendor address, Config and vendor spec | redacted: values REDACTED unless marked safe |
| `url.scheme` | `"https"` | Record builder (`record.go record, full`) | Request line: method, vendor address, Config and vendor spec | copied |
| `url.template` | `"/v1/customers/{customer}"` | Redaction (`internal/spec redact.go Redact, Hide`) | Config and vendor spec | copied from the spec route |

<a id="calltrace"></a>
## Call trace

Event: `spans of one call`. 16 fields.

| Field | Example | Made by | Comes from | How |
|---|---|---|---|---|
| `dns.question.name` | `"api.stripe.com" (on dns lookup)` | Vendor call timing (`handler.go clientTrace, classify; trace.go`) | Vendor: DNS, connect, IP reached | copied |
| `hotline.connection.reused` | `false (on vendor call)` | Vendor call timing (`handler.go clientTrace, classify; trace.go`) | Vendor: DNS, connect, IP reached | copied |
| `span: app tls handshake` | `first call on an app TLS connection` | Record builder (`record.go record, full`) | traceparent header, Clock | under the app's span |
| `span: dns lookup` | `` | Vendor call timing (`handler.go clientTrace, classify; trace.go`) | Vendor: DNS, connect, IP reached, Clock | timed by the transport hooks |
| `span: hotline call` | `kind server, under the app span` | Record builder (`record.go record, full`) | traceparent header, Clock | under the app's span |
| `span: receive response` | `` | Vendor call timing (`handler.go clientTrace, classify; trace.go`) | Vendor: DNS, connect, IP reached, Clock | timed by the transport hooks |
| `span: request spec check` | `` | Spec checks (`speccheck.go, internal/spec`) | Clock | timed by the check queue |
| `span: response spec check` | `` | Spec checks (`speccheck.go, internal/spec`) | Clock | timed by the check queue |
| `span: response to app` | `sending the response back` | Record builder (`record.go record, full`) | traceparent header, Clock | under the app's span |
| `span: routing` | `finding the vendor and the spec route` | Record builder (`record.go record, full`) | traceparent header, Clock | under the app's span |
| `span: send call` | `` | Vendor call timing (`handler.go clientTrace, classify; trace.go`) | Vendor: DNS, connect, IP reached, Clock | timed by the transport hooks |
| `span: tcp connect` | `` | Vendor call timing (`handler.go clientTrace, classify; trace.go`) | Vendor: DNS, connect, IP reached, Clock | timed by the transport hooks |
| `span: vendor call` | `kind client` | Vendor call timing (`handler.go clientTrace, classify; trace.go`) | Vendor: DNS, connect, IP reached, Clock | timed by the transport hooks |
| `span: vendor tls handshake` | `` | Vendor call timing (`handler.go clientTrace, classify; trace.go`) | Vendor: DNS, connect, IP reached, Clock | timed by the transport hooks |
| `span: wait for check worker` | `error.type "overloaded" when it gave way` | Spec checks (`speccheck.go, internal/spec`) | Clock | timed by the check queue |
| `span: wait for vendor` | `` | Vendor call timing (`handler.go clientTrace, classify; trace.go`) | Vendor: DNS, connect, IP reached, Clock | timed by the transport hooks |

<a id="stream"></a>
## Stream record

Event: `hotline.stream`. 24 fields.

| Field | Example | Made by | Comes from | How |
|---|---|---|---|---|
| `<each records.transform label>` | `deployment.environment "prod"` | Exporters (`internal/export describe, appendRecord, batch.go`) | Config and vendor spec | copied from the program and the config |
| `event` | `"hotline.stream"` | Exporters (`internal/export describe, appendRecord, batch.go`) | Config and vendor spec | fixed for each kind of message |
| `flags` | `"01"` | Ingress finder (`handler.go ServeHTTP, findIngress, integrationID`) | traceparent header | copied from traceparent, or new |
| `hotline.batch.id` | `"01936d2f-8a41-7c3e-9b2a-5f0e1d7c4a90"` | Evidence ledger (`ledger.go book.record, book.close`) | Ledger state: batches, keys | the record's place in its batch |
| `hotline.batch.index` | `17` | Evidence ledger (`ledger.go book.record, book.close`) | Ledger state: batches, keys | the record's place in its batch |
| `hotline.ingress` | `"forward_proxy"` | Ingress finder (`handler.go ServeHTTP, findIngress, integrationID`) | Request line: method, vendor address, App connection: IP, TLS, tunnel | worked out from how the request came |
| `hotline.integration.id` | `"checkout"` | Ingress finder (`handler.go ServeHTTP, findIngress, integrationID`) | Proxy-Authorization user name, Config and vendor spec | copied; not-passed when the config does not name it |
| `hotline.record.hash` | `"sha256:e3b0c44298fc1c14…"` | Evidence ledger (`ledger.go book.record, book.close`) | Ledger state: batches, keys | hashed over every other field and the resource |
| `hotline.stream.duration_us` | `8420117` | Stream, WebSocket and upload reader (`stream.go, websocket.go, wsmessages.go, parts.go`) | Streamed items: Server-Sent Events, JSON Lines, JSON sequences, Clock | worked out: how long, and how it ended |
| `hotline.stream.end` | `"complete" or "cut"` | Stream, WebSocket and upload reader (`stream.go, websocket.go, wsmessages.go, parts.go`) | Streamed items: Server-Sent Events, JSON Lines, JSON sequences, Clock | worked out: how long, and how it ended |
| `hotline.stream.hash` | `"sha256:b5bb…"` | Stream, WebSocket and upload reader (`stream.go, websocket.go, wsmessages.go, parts.go`) | Streamed items: Server-Sent Events, JSON Lines, JSON sequences, traceparent header | counted and hashed as the stream passed |
| `hotline.stream.items` | `128` | Stream, WebSocket and upload reader (`stream.go, websocket.go, wsmessages.go, parts.go`) | Streamed items: Server-Sent Events, JSON Lines, JSON sequences, Config and vendor spec | counted; each item checked against the spec |
| `hotline.stream.items_invalid` | `0` | Stream, WebSocket and upload reader (`stream.go, websocket.go, wsmessages.go, parts.go`) | Streamed items: Server-Sent Events, JSON Lines, JSON sequences, Config and vendor spec | counted; each item checked against the spec |
| `hotline.stream.size` | `40211` | Stream, WebSocket and upload reader (`stream.go, websocket.go, wsmessages.go, parts.go`) | Streamed items: Server-Sent Events, JSON Lines, JSON sequences, traceparent header | counted and hashed as the stream passed |
| `hotline.trace.hash` | `"sha256:ef2d127de37b942b…"` | Evidence ledger (`ledger.go book.record, book.close`) | Clock, traceparent header | hashed over the spans |
| `observed_time` | `"2026-11-27T14:10:24.012345Z"` | Evidence ledger (`ledger.go book.record, book.close`) | Clock | cut to whole microseconds |
| `server.address` | `"api.stripe.com"` | Ingress finder (`handler.go ServeHTTP, findIngress, integrationID`) | Request line: method, vendor address, Request headers | copied: the vendor host the app named |
| `service.instance.id` | `"proxy-eu-1" from records.transform labels, or a random id per run` | Exporters (`internal/export describe, appendRecord, batch.go`) | Config and vendor spec | copied from the program and the config |
| `service.name` | `"hotline-proxy"` | Exporters (`internal/export describe, appendRecord, batch.go`) | Config and vendor spec | copied from the program and the config |
| `service.version` | `"0.9.0"` | Exporters (`internal/export describe, appendRecord, batch.go`) | Config and vendor spec | copied from the program and the config |
| `severity` | `"INFO", "WARN" or "ERROR"` | Exporters (`internal/export describe, appendRecord, batch.go`) | Status and protocol, Vendor: DNS, connect, IP reached | worked out from status and error type |
| `span_id` | `"00f067aa0ba902b7"` | Ingress finder (`handler.go ServeHTTP, findIngress, integrationID`) | traceparent header | copied from traceparent, or new |
| `time` | `"2026-11-27T14:10:24.000000Z"` | Evidence ledger (`ledger.go book.record, book.close`) | Clock | cut to whole microseconds |
| `trace_id` | `"4bf92f3577b34da6a3ce929d0e0e4736"` | Ingress finder (`handler.go ServeHTTP, findIngress, integrationID`) | traceparent header | copied from traceparent, or new |

<a id="item"></a>
## Stream item record

Event: `hotline.stream.item`. 22 fields.

| Field | Example | Made by | Comes from | How |
|---|---|---|---|---|
| `<each records.transform label>` | `deployment.environment "prod"` | Exporters (`internal/export describe, appendRecord, batch.go`) | Config and vendor spec | copied from the program and the config |
| `event` | `"hotline.stream.item"` | Exporters (`internal/export describe, appendRecord, batch.go`) | Config and vendor spec | fixed for each kind of message |
| `flags` | `"01"` | Ingress finder (`handler.go ServeHTTP, findIngress, integrationID`) | traceparent header | copied from traceparent, or new |
| `hotline.batch.id` | `"01936d2f-8a41-7c3e-9b2a-5f0e1d7c4a90"` | Evidence ledger (`ledger.go book.record, book.close`) | Ledger state: batches, keys | the record's place in its batch |
| `hotline.batch.index` | `17` | Evidence ledger (`ledger.go book.record, book.close`) | Ledger state: batches, keys | the record's place in its batch |
| `hotline.ingress` | `"forward_proxy"` | Ingress finder (`handler.go ServeHTTP, findIngress, integrationID`) | Request line: method, vendor address, App connection: IP, TLS, tunnel | worked out from how the request came |
| `hotline.integration.id` | `"checkout"` | Ingress finder (`handler.go ServeHTTP, findIngress, integrationID`) | Proxy-Authorization user name, Config and vendor spec | copied; not-passed when the config does not name it |
| `hotline.record.hash` | `"sha256:e3b0c44298fc1c14…"` | Evidence ledger (`ledger.go book.record, book.close`) | Ledger state: batches, keys | hashed over every other field and the resource |
| `hotline.recorded.*` | `hotline.recorded.rpc.method "Charge.create", hotline.recorded.messaging.destination.name "invoices"` | Spec checks (`speccheck.go, internal/spec`) | Request headers, Config and vendor spec, Streamed items: Server-Sent Events, JSON Lines, JSON sequences | copied from body values and headers the spec marks x-hotline-record, each as hotline.recorded.<name> (hotline#239) |
| `hotline.schema.response.errors (per item)` | `[{part "body", rule "enum", place "/type"}]` | Spec checks (`speccheck.go, internal/spec`) | Streamed items: Server-Sent Events, JSON Lines, JSON sequences, Config and vendor spec | checked against the item schema |
| `hotline.schema.status (per item)` | `"valid"` | Spec checks (`speccheck.go, internal/spec`) | Streamed items: Server-Sent Events, JSON Lines, JSON sequences, Config and vendor spec | checked against the item schema |
| `hotline.stream.item.index` | `3` | Stream, WebSocket and upload reader (`stream.go, websocket.go, wsmessages.go, parts.go`) | Streamed items: Server-Sent Events, JSON Lines, JSON sequences | counted, one record per item |
| `hotline.stream.item.size` | `214` | Stream, WebSocket and upload reader (`stream.go, websocket.go, wsmessages.go, parts.go`) | Streamed items: Server-Sent Events, JSON Lines, JSON sequences | counted, one record per item |
| `hotline.trace.hash` | `"sha256:ef2d127de37b942b…"` | Evidence ledger (`ledger.go book.record, book.close`) | Clock, traceparent header | hashed over the spans |
| `observed_time` | `"2026-11-27T14:10:24.012345Z"` | Evidence ledger (`ledger.go book.record, book.close`) | Clock | cut to whole microseconds |
| `service.instance.id` | `"proxy-eu-1" from records.transform labels, or a random id per run` | Exporters (`internal/export describe, appendRecord, batch.go`) | Config and vendor spec | copied from the program and the config |
| `service.name` | `"hotline-proxy"` | Exporters (`internal/export describe, appendRecord, batch.go`) | Config and vendor spec | copied from the program and the config |
| `service.version` | `"0.9.0"` | Exporters (`internal/export describe, appendRecord, batch.go`) | Config and vendor spec | copied from the program and the config |
| `severity` | `"INFO", "WARN" or "ERROR"` | Exporters (`internal/export describe, appendRecord, batch.go`) | Status and protocol, Vendor: DNS, connect, IP reached | worked out from status and error type |
| `span_id` | `"00f067aa0ba902b7"` | Ingress finder (`handler.go ServeHTTP, findIngress, integrationID`) | traceparent header | copied from traceparent, or new |
| `time` | `"2026-11-27T14:10:24.000000Z"` | Evidence ledger (`ledger.go book.record, book.close`) | Clock | cut to whole microseconds |
| `trace_id` | `"4bf92f3577b34da6a3ce929d0e0e4736"` | Ingress finder (`handler.go ServeHTTP, findIngress, integrationID`) | traceparent header | copied from traceparent, or new |

<a id="session"></a>
## WebSocket session record

Event: `hotline.websocket.session`. 32 fields.

| Field | Example | Made by | Comes from | How |
|---|---|---|---|---|
| `<each records.transform label>` | `deployment.environment "prod"` | Exporters (`internal/export describe, appendRecord, batch.go`) | Config and vendor spec | copied from the program and the config |
| `event` | `"hotline.websocket.session"` | Exporters (`internal/export describe, appendRecord, batch.go`) | Config and vendor spec | fixed for each kind of message |
| `flags` | `"01"` | Ingress finder (`handler.go ServeHTTP, findIngress, integrationID`) | traceparent header | copied from traceparent, or new |
| `hotline.batch.id` | `"01936d2f-8a41-7c3e-9b2a-5f0e1d7c4a90"` | Evidence ledger (`ledger.go book.record, book.close`) | Ledger state: batches, keys | the record's place in its batch |
| `hotline.batch.index` | `17` | Evidence ledger (`ledger.go book.record, book.close`) | Ledger state: batches, keys | the record's place in its batch |
| `hotline.ingress` | `"forward_proxy"` | Ingress finder (`handler.go ServeHTTP, findIngress, integrationID`) | Request line: method, vendor address, App connection: IP, TLS, tunnel | worked out from how the request came |
| `hotline.integration.id` | `"checkout"` | Ingress finder (`handler.go ServeHTTP, findIngress, integrationID`) | Proxy-Authorization user name, Config and vendor spec | copied; not-passed when the config does not name it |
| `hotline.record.hash` | `"sha256:e3b0c44298fc1c14…"` | Evidence ledger (`ledger.go book.record, book.close`) | Ledger state: batches, keys | hashed over every other field and the resource |
| `hotline.trace.hash` | `"sha256:ef2d127de37b942b…"` | Evidence ledger (`ledger.go book.record, book.close`) | Clock, traceparent header | hashed over the spans |
| `hotline.websocket.close.code` | `1000` | Stream, WebSocket and upload reader (`stream.go, websocket.go, wsmessages.go, parts.go`) | WebSocket messages from the app, WebSocket messages and close from the vendor | copied from the close message |
| `hotline.websocket.close.from` | `"app", "vendor" or "none"` | Stream, WebSocket and upload reader (`stream.go, websocket.go, wsmessages.go, parts.go`) | WebSocket messages from the app, WebSocket messages and close from the vendor | copied from the close message |
| `hotline.websocket.close.reason` | `"bye"` | Stream, WebSocket and upload reader (`stream.go, websocket.go, wsmessages.go, parts.go`) | WebSocket messages from the app, WebSocket messages and close from the vendor | copied from the close message |
| `hotline.websocket.closed_first` | `"app" (when no close message came)` | Stream, WebSocket and upload reader (`stream.go, websocket.go, wsmessages.go, parts.go`) | WebSocket messages from the app, WebSocket messages and close from the vendor | copied from the close message |
| `hotline.websocket.duration_us` | `600000000` | Stream, WebSocket and upload reader (`stream.go, websocket.go, wsmessages.go, parts.go`) | WebSocket messages from the app, WebSocket messages and close from the vendor, Clock | counted and timed |
| `hotline.websocket.from_app.hash` | `"sha256:d473…"` | Stream, WebSocket and upload reader (`stream.go, websocket.go, wsmessages.go, parts.go`) | WebSocket messages from the app, traceparent header | counted and hashed as it passed |
| `hotline.websocket.from_app.pings` | `12` | Stream, WebSocket and upload reader (`stream.go, websocket.go, wsmessages.go, parts.go`) | WebSocket messages from the app, WebSocket messages and close from the vendor, Clock | counted and timed |
| `hotline.websocket.from_app.pongs` | `0` | Stream, WebSocket and upload reader (`stream.go, websocket.go, wsmessages.go, parts.go`) | WebSocket messages from the app, WebSocket messages and close from the vendor, Clock | counted and timed |
| `hotline.websocket.from_app.size` | `2048` | Stream, WebSocket and upload reader (`stream.go, websocket.go, wsmessages.go, parts.go`) | WebSocket messages from the app, traceparent header | counted and hashed as it passed |
| `hotline.websocket.from_vendor.hash` | `"sha256:4b22…"` | Stream, WebSocket and upload reader (`stream.go, websocket.go, wsmessages.go, parts.go`) | WebSocket messages and close from the vendor, traceparent header | counted and hashed as it passed |
| `hotline.websocket.from_vendor.pings` | `0` | Stream, WebSocket and upload reader (`stream.go, websocket.go, wsmessages.go, parts.go`) | WebSocket messages from the app, WebSocket messages and close from the vendor, Clock | counted and timed |
| `hotline.websocket.from_vendor.pongs` | `12` | Stream, WebSocket and upload reader (`stream.go, websocket.go, wsmessages.go, parts.go`) | WebSocket messages from the app, WebSocket messages and close from the vendor, Clock | counted and timed |
| `hotline.websocket.from_vendor.size` | `918334` | Stream, WebSocket and upload reader (`stream.go, websocket.go, wsmessages.go, parts.go`) | WebSocket messages and close from the vendor, traceparent header | counted and hashed as it passed |
| `hotline.websocket.unread_from_index` | `5120 (only when reading gave up)` | Stream, WebSocket and upload reader (`stream.go, websocket.go, wsmessages.go, parts.go`) | WebSocket messages from the app, WebSocket messages and close from the vendor | where reading gave up |
| `observed_time` | `"2026-11-27T14:10:24.012345Z"` | Evidence ledger (`ledger.go book.record, book.close`) | Clock | cut to whole microseconds |
| `server.address` | `"api.stripe.com"` | Ingress finder (`handler.go ServeHTTP, findIngress, integrationID`) | Request line: method, vendor address, Request headers | copied: the vendor host the app named |
| `service.instance.id` | `"proxy-eu-1" from records.transform labels, or a random id per run` | Exporters (`internal/export describe, appendRecord, batch.go`) | Config and vendor spec | copied from the program and the config |
| `service.name` | `"hotline-proxy"` | Exporters (`internal/export describe, appendRecord, batch.go`) | Config and vendor spec | copied from the program and the config |
| `service.version` | `"0.9.0"` | Exporters (`internal/export describe, appendRecord, batch.go`) | Config and vendor spec | copied from the program and the config |
| `severity` | `"INFO", "WARN" or "ERROR"` | Exporters (`internal/export describe, appendRecord, batch.go`) | Status and protocol, Vendor: DNS, connect, IP reached | worked out from status and error type |
| `span_id` | `"00f067aa0ba902b7"` | Ingress finder (`handler.go ServeHTTP, findIngress, integrationID`) | traceparent header | copied from traceparent, or new |
| `time` | `"2026-11-27T14:10:24.000000Z"` | Evidence ledger (`ledger.go book.record, book.close`) | Clock | cut to whole microseconds |
| `trace_id` | `"4bf92f3577b34da6a3ce929d0e0e4736"` | Ingress finder (`handler.go ServeHTTP, findIngress, integrationID`) | traceparent header | copied from traceparent, or new |

<a id="message"></a>
## WebSocket message record

Event: `hotline.websocket.message`. 25 fields.

| Field | Example | Made by | Comes from | How |
|---|---|---|---|---|
| `<each records.transform label>` | `deployment.environment "prod"` | Exporters (`internal/export describe, appendRecord, batch.go`) | Config and vendor spec | copied from the program and the config |
| `event` | `"hotline.websocket.message"` | Exporters (`internal/export describe, appendRecord, batch.go`) | Config and vendor spec | fixed for each kind of message |
| `flags` | `"01"` | Ingress finder (`handler.go ServeHTTP, findIngress, integrationID`) | traceparent header | copied from traceparent, or new |
| `hotline.batch.id` | `"01936d2f-8a41-7c3e-9b2a-5f0e1d7c4a90"` | Evidence ledger (`ledger.go book.record, book.close`) | Ledger state: batches, keys | the record's place in its batch |
| `hotline.batch.index` | `17` | Evidence ledger (`ledger.go book.record, book.close`) | Ledger state: batches, keys | the record's place in its batch |
| `hotline.ingress` | `"forward_proxy"` | Ingress finder (`handler.go ServeHTTP, findIngress, integrationID`) | Request line: method, vendor address, App connection: IP, TLS, tunnel | worked out from how the request came |
| `hotline.integration.id` | `"checkout"` | Ingress finder (`handler.go ServeHTTP, findIngress, integrationID`) | Proxy-Authorization user name, Config and vendor spec | copied; not-passed when the config does not name it |
| `hotline.record.hash` | `"sha256:e3b0c44298fc1c14…"` | Evidence ledger (`ledger.go book.record, book.close`) | Ledger state: batches, keys | hashed over every other field and the resource |
| `hotline.trace.hash` | `"sha256:ef2d127de37b942b…"` | Evidence ledger (`ledger.go book.record, book.close`) | Clock, traceparent header | hashed over the spans |
| `hotline.websocket.message.direction` | `"from_vendor"` | Stream, WebSocket and upload reader (`stream.go, websocket.go, wsmessages.go, parts.go`) | WebSocket messages from the app, WebSocket messages and close from the vendor | counted, one record per message |
| `hotline.websocket.message.index` | `42` | Stream, WebSocket and upload reader (`stream.go, websocket.go, wsmessages.go, parts.go`) | WebSocket messages from the app, WebSocket messages and close from the vendor | counted, one record per message |
| `hotline.websocket.message.name` | `"ticker" or "unknown"` | Spec checks (`speccheck.go, internal/spec`) | WebSocket messages from the app, WebSocket messages and close from the vendor, Config and vendor spec | named by the spec's message list |
| `hotline.websocket.message.role` | `"push"` | Spec checks (`speccheck.go, internal/spec`) | WebSocket messages from the app, WebSocket messages and close from the vendor, Config and vendor spec | named by the spec's message list |
| `hotline.websocket.message.size` | `311` | Stream, WebSocket and upload reader (`stream.go, websocket.go, wsmessages.go, parts.go`) | WebSocket messages from the app, WebSocket messages and close from the vendor | counted, one record per message |
| `hotline.websocket.message.unpacked_size` | `1204 (compressed messages only)` | Stream, WebSocket and upload reader (`stream.go, websocket.go, wsmessages.go, parts.go`) | WebSocket messages from the app, WebSocket messages and close from the vendor | counted, one record per message |
| `hotline.websocket.operation` | `"subscribe"` | Spec checks (`speccheck.go, internal/spec`) | WebSocket messages from the app, WebSocket messages and close from the vendor, Config and vendor spec | named by the spec's message list |
| `messaging.message.conversation_id` | `"req-7"` | Spec checks (`speccheck.go, internal/spec`) | WebSocket messages from the app, WebSocket messages and close from the vendor, Config and vendor spec | copied from the field the spec pairs messages by |
| `observed_time` | `"2026-11-27T14:10:24.012345Z"` | Evidence ledger (`ledger.go book.record, book.close`) | Clock | cut to whole microseconds |
| `service.instance.id` | `"proxy-eu-1" from records.transform labels, or a random id per run` | Exporters (`internal/export describe, appendRecord, batch.go`) | Config and vendor spec | copied from the program and the config |
| `service.name` | `"hotline-proxy"` | Exporters (`internal/export describe, appendRecord, batch.go`) | Config and vendor spec | copied from the program and the config |
| `service.version` | `"0.9.0"` | Exporters (`internal/export describe, appendRecord, batch.go`) | Config and vendor spec | copied from the program and the config |
| `severity` | `"INFO", "WARN" or "ERROR"` | Exporters (`internal/export describe, appendRecord, batch.go`) | Status and protocol, Vendor: DNS, connect, IP reached | worked out from status and error type |
| `span_id` | `"00f067aa0ba902b7"` | Ingress finder (`handler.go ServeHTTP, findIngress, integrationID`) | traceparent header | copied from traceparent, or new |
| `time` | `"2026-11-27T14:10:24.000000Z"` | Evidence ledger (`ledger.go book.record, book.close`) | Clock | cut to whole microseconds |
| `trace_id` | `"4bf92f3577b34da6a3ce929d0e0e4736"` | Ingress finder (`handler.go ServeHTTP, findIngress, integrationID`) | traceparent header | copied from traceparent, or new |

<a id="probe"></a>
## Probe record

Event: `hotline.probe`. 29 fields.

| Field | Example | Made by | Comes from | How |
|---|---|---|---|---|
| `<each records.transform label>` | `deployment.environment "prod"` | Exporters (`internal/export describe, appendRecord, batch.go`) | Config and vendor spec | copied from the program and the config |
| `event` | `"hotline.probe"` | Exporters (`internal/export describe, appendRecord, batch.go`) | Config and vendor spec | fixed for each kind of message |
| `flags` | `"01"` | Ingress finder (`handler.go ServeHTTP, findIngress, integrationID`) | traceparent header | copied from traceparent, or new |
| `hotline.batch.id` | `"01936d2f-8a41-7c3e-9b2a-5f0e1d7c4a90"` | Evidence ledger (`ledger.go book.record, book.close`) | Ledger state: batches, keys | the record's place in its batch |
| `hotline.batch.index` | `17` | Evidence ledger (`ledger.go book.record, book.close`) | Ledger state: batches, keys | the record's place in its batch |
| `hotline.probe.host_up.answer` | `"yes", "no" or "not_checked"` | Probes (`probe.go, path.go`) | Vendor: DNS, connect, IP reached, Clock | asked of the network |
| `hotline.probe.host_up.evidence` | `["SYN sent 3 times, no answer"]` | Probes (`probe.go, path.go`) | Vendor: DNS, connect, IP reached, Clock | what the probe saw |
| `hotline.probe.name_resolves.answer` | `"yes", "no" or "not_checked"` | Probes (`probe.go, path.go`) | Vendor: DNS, connect, IP reached, Clock | asked of the network |
| `hotline.probe.name_resolves.evidence` | `["SYN sent 3 times, no answer"]` | Probes (`probe.go, path.go`) | Vendor: DNS, connect, IP reached, Clock | what the probe saw |
| `hotline.probe.path_reaches_vendor.answer` | `"yes", "no" or "not_checked"` | Probes (`probe.go, path.go`) | Vendor: DNS, connect, IP reached, Clock | asked of the network |
| `hotline.probe.path_reaches_vendor.evidence` | `["SYN sent 3 times, no answer"]` | Probes (`probe.go, path.go`) | Vendor: DNS, connect, IP reached, Clock | what the probe saw |
| `hotline.probe.port_accepts_us.answer` | `"yes", "no" or "not_checked"` | Probes (`probe.go, path.go`) | Vendor: DNS, connect, IP reached, Clock | asked of the network |
| `hotline.probe.port_accepts_us.evidence` | `["SYN sent 3 times, no answer"]` | Probes (`probe.go, path.go`) | Vendor: DNS, connect, IP reached, Clock | what the probe saw |
| `hotline.probe.side` | `"vendor"` | Probes (`probe.go, path.go`) | Vendor: DNS, connect, IP reached, Clock | worked out from the answers |
| `hotline.probe.tls_works.answer` | `"yes", "no" or "not_checked"` | Probes (`probe.go, path.go`) | Vendor: DNS, connect, IP reached, Clock | asked of the network |
| `hotline.probe.tls_works.evidence` | `["SYN sent 3 times, no answer"]` | Probes (`probe.go, path.go`) | Vendor: DNS, connect, IP reached, Clock | what the probe saw |
| `hotline.probe.verdict` | `"silent_drop_at_vendor"` | Probes (`probe.go, path.go`) | Vendor: DNS, connect, IP reached, Clock | worked out from the answers |
| `hotline.record.hash` | `"sha256:e3b0c44298fc1c14…"` | Evidence ledger (`ledger.go book.record, book.close`) | Ledger state: batches, keys | hashed over every other field and the resource |
| `hotline.trace.hash` | `"sha256:ef2d127de37b942b…"` | Evidence ledger (`ledger.go book.record, book.close`) | Clock, traceparent header | hashed over the spans |
| `observed_time` | `"2026-11-27T14:10:24.012345Z"` | Evidence ledger (`ledger.go book.record, book.close`) | Clock | cut to whole microseconds |
| `server.address` | `"api.stripe.com"` | Probes (`probe.go, path.go`) | Vendor: DNS, connect, IP reached, Clock | copied from the failed call |
| `server.port` | `443` | Probes (`probe.go, path.go`) | Vendor: DNS, connect, IP reached, Clock | copied from the failed call |
| `service.instance.id` | `"proxy-eu-1" from records.transform labels, or a random id per run` | Exporters (`internal/export describe, appendRecord, batch.go`) | Config and vendor spec | copied from the program and the config |
| `service.name` | `"hotline-proxy"` | Exporters (`internal/export describe, appendRecord, batch.go`) | Config and vendor spec | copied from the program and the config |
| `service.version` | `"0.9.0"` | Exporters (`internal/export describe, appendRecord, batch.go`) | Config and vendor spec | copied from the program and the config |
| `severity` | `"INFO", "WARN" or "ERROR"` | Exporters (`internal/export describe, appendRecord, batch.go`) | Status and protocol, Vendor: DNS, connect, IP reached | worked out from status and error type |
| `span_id` | `"00f067aa0ba902b7"` | Ingress finder (`handler.go ServeHTTP, findIngress, integrationID`) | traceparent header | copied from traceparent, or new |
| `time` | `"2026-11-27T14:10:24.000000Z"` | Evidence ledger (`ledger.go book.record, book.close`) | Clock | cut to whole microseconds |
| `trace_id` | `"4bf92f3577b34da6a3ce929d0e0e4736"` | Ingress finder (`handler.go ServeHTTP, findIngress, integrationID`) | traceparent header | copied from traceparent, or new |

<a id="probetrace"></a>
## Probe trace

Event: `spans of one probe`. 13 fields.

| Field | Example | Made by | Comes from | How |
|---|---|---|---|---|
| `hotline.probe.answer` | `"no"` | Probes (`probe.go, path.go`) | Vendor: DNS, connect, IP reached, Clock | asked of the network (on its span) |
| `hotline.probe.evidence` | `["certificate expired 2026-11-20"]` | Probes (`probe.go, path.go`) | Vendor: DNS, connect, IP reached, Clock | what the probe saw (on its span) |
| `hotline.probe.hop.answer` | `"time_exceeded"` | Probes (`probe.go, path.go`) | Vendor: DNS, connect, IP reached, Clock | on the hop span |
| `hotline.probe.hop.from` | `"62.40.98.1"` | Probes (`probe.go, path.go`) | Vendor: DNS, connect, IP reached, Clock | on the hop span: the router that answered |
| `hotline.probe.hop.icmp_code` | `0` | Probes (`probe.go, path.go`) | Vendor: DNS, connect, IP reached, Clock | on the hop span |
| `hotline.probe.hop.icmp_type` | `11` | Probes (`probe.go, path.go`) | Vendor: DNS, connect, IP reached, Clock | on the hop span |
| `hotline.probe.hop.ttl` | `7` | Probes (`probe.go, path.go`) | Vendor: DNS, connect, IP reached, Clock | on the hop span |
| `hotline.probe.points_to` | `"vendor"` | Probes (`probe.go, path.go`) | Vendor: DNS, connect, IP reached, Clock | which side the question points to (on its span) |
| `hotline.probe.question` | `"Does the encryption (TLS) work?"` | Probes (`probe.go, path.go`) | Vendor: DNS, connect, IP reached, Clock | copied from the question (on its span) |
| `network.transport` | `"udp"` | Probes (`probe.go, path.go`) | Vendor: DNS, connect, IP reached, Clock | on the hop span |
| `span: <one per question>` | `"name_resolves", "path_reaches_vendor", "host_up", "port_accepts_us", "tls_works"` | Probes (`probe.go, path.go`) | Vendor: DNS, connect, IP reached, Clock | one span per question asked |
| `span: hop` | `"hop"` | Probes (`probe.go, path.go`) | Vendor: DNS, connect, IP reached, Clock | one span per hop on the route to the vendor |
| `span: probe` | `linked to the failed call span` | Probes (`probe.go, path.go`) | Vendor: DNS, connect, IP reached, Clock | timed by the probe |

<a id="batch"></a>
## Batch record

Event: `hotline.ledger.batch`. 25 fields.

| Field | Example | Made by | Comes from | How |
|---|---|---|---|---|
| `<each records.transform label>` | `deployment.environment "prod"` | Exporters (`internal/export describe, appendRecord, batch.go`) | Config and vendor spec | copied from the program and the config |
| `event` | `"hotline.ledger.batch"` | Exporters (`internal/export describe, appendRecord, batch.go`) | Config and vendor spec | fixed for each kind of message |
| `hotline.batch.authorities` | `["MIIC…"] (only under an authority)` | Exporters (`internal/export describe, appendRecord, batch.go`) | Ledger state: batches, keys | signed with the hourly key |
| `hotline.batch.certificate` | `"MIIB…" (base64 DER)` | Exporters (`internal/export describe, appendRecord, batch.go`) | Ledger state: batches, keys | signed with the hourly key |
| `hotline.batch.config` | `"sha256:5e88…"` | Evidence ledger (`ledger.go book.record, book.close`) | Ledger state: batches, keys, Config and vendor spec | copied |
| `hotline.batch.dropped_count` | `2048 (past 1,024 drops)` | Exporters (`internal/export describe, appendRecord, batch.go`) | Ledger state: batches, keys | counted: records this exporter dropped |
| `hotline.batch.dropped_records` | `[{index 3, hash "sha256:…"}] or []` | Exporters (`internal/export describe, appendRecord, batch.go`) | Ledger state: batches, keys | counted: records this exporter dropped |
| `hotline.batch.format` | `"hotline.batch.v3"` | Evidence ledger (`ledger.go book.record, book.close`) | Ledger state: batches, keys | tree of record hashes, chained |
| `hotline.batch.instance` | `"proxy-eu-1" (the service.instance.id label) or a random id per run` | Evidence ledger (`ledger.go book.record, book.close`) | Config and vendor spec | copied from the resource's service.instance.id (hotline#238) |
| `hotline.batch.integration` | `"checkout"` | Evidence ledger (`ledger.go book.record, book.close`) | Ledger state: batches, keys, Config and vendor spec | copied |
| `hotline.batch.last` | `true (clean stop only)` | Evidence ledger (`ledger.go book.record, book.close`) | Ledger state: batches, keys | tree of record hashes, chained |
| `hotline.batch.previous` | `"sha256:a1b2…" (not on sequence 0)` | Evidence ledger (`ledger.go book.record, book.close`) | Ledger state: batches, keys | tree of record hashes, chained |
| `hotline.batch.records` | `512` | Evidence ledger (`ledger.go book.record, book.close`) | Ledger state: batches, keys | tree of record hashes, chained |
| `hotline.batch.root` | `"sha256:7d86…"` | Evidence ledger (`ledger.go book.record, book.close`) | Ledger state: batches, keys | tree of record hashes, chained |
| `hotline.batch.run_started` | `"2026-11-27T18:20:11.482913Z"` | Evidence ledger (`ledger.go book.record, book.close`) | Clock | when this run of the proxy started, to the microsecond, on every batch (hotline#238) |
| `hotline.batch.sequence` | `41` | Evidence ledger (`ledger.go book.record, book.close`) | Ledger state: batches, keys | tree of record hashes, chained |
| `hotline.batch.signature` | `"ed25519:MEUCIQ…"` | Exporters (`internal/export describe, appendRecord, batch.go`) | Ledger state: batches, keys | signed with the hourly key |
| `hotline.batch.version` | `"0.9.0"` | Evidence ledger (`ledger.go book.record, book.close`) | Ledger state: batches, keys | tree of record hashes, chained |
| `hotline.exporter` | `"https://otel-collector:4318" or "calls/"` | Exporters (`internal/export describe, appendRecord, batch.go`) | Ledger state: batches, keys | signed with the hourly key |
| `observed_time` | `"2026-11-27T14:10:24.012345Z"` | Evidence ledger (`ledger.go book.record, book.close`) | Clock | cut to whole microseconds |
| `service.instance.id` | `"proxy-eu-1" from records.transform labels, or a random id per run` | Exporters (`internal/export describe, appendRecord, batch.go`) | Config and vendor spec | copied from the program and the config |
| `service.name` | `"hotline-proxy"` | Exporters (`internal/export describe, appendRecord, batch.go`) | Config and vendor spec | copied from the program and the config |
| `service.version` | `"0.9.0"` | Exporters (`internal/export describe, appendRecord, batch.go`) | Config and vendor spec | copied from the program and the config |
| `severity` | `"INFO", "WARN" or "ERROR"` | Exporters (`internal/export describe, appendRecord, batch.go`) | Status and protocol, Vendor: DNS, connect, IP reached | worked out from status and error type |
| `time` | `"2026-11-27T14:10:24.000000Z"` | Evidence ledger (`ledger.go book.record, book.close`) | Clock | cut to whole microseconds |

<a id="filecontent"></a>
## File line extras (content: full)

Event: `file exporters only, beside the record`. 11 fields.

| Field | Example | Made by | Comes from | How |
|---|---|---|---|---|
| `hotline.content.hash` | `"sha256:4e07408562bedb8b…"` | Record builder (`record.go record, full`) | Request headers, Response headers, Request line: method, vendor address | hashed over the content fields |
| `hotline.content.request.body` | `"email=ana%40example.com&name=Ana" (base64 in the file)` | Full content (`record.go content, withBodies`) | Request body: JSON, XML, form, Multipart upload: text and file parts | copied, cut at maxBodySize; in an upload, file names hidden |
| `hotline.content.request.body.hash` | `"sha256:6b86…" (only when the copy was rewritten)` | Full content (`record.go content, withBodies`) | Multipart upload: text and file parts | hashed over the rewritten upload copy |
| `hotline.content.request.body.redacted` | `true` | Full content (`record.go content, withBodies`) | Multipart upload: text and file parts, Config and vendor spec | worked out: upload file names were hidden |
| `hotline.content.request.body.truncated` | `true` | Full content (`record.go content, withBodies`) | Request body: JSON, XML, form, Config and vendor spec | worked out: longer than maxBodySize |
| `hotline.content.request.header.*` | `hotline.content.request.header.authorization ["REDACTED"]` | Full content (`record.go content, withBodies`) | Request headers, Config and vendor spec | copied from every request header, secrets REDACTED |
| `hotline.content.response.body` | `{"id":"cus_Q2x8",…} (base64 in the file)` | Full content (`record.go content, withBodies`) | Response body: JSON, XML | copied, cut at maxBodySize |
| `hotline.content.response.body.truncated` | `true` | Full content (`record.go content, withBodies`) | Response body: JSON, XML, Config and vendor spec | worked out: longer than maxBodySize |
| `hotline.content.response.header.*` | `hotline.content.response.header.set-cookie ["REDACTED"]` | Full content (`record.go content, withBodies`) | Response headers, Config and vendor spec | copied from every response header, secrets REDACTED |
| `hotline.content.stream.body.truncated` | `true` | Full content (`record.go content, withBodies`) | Streamed items: Server-Sent Events, JSON Lines, JSON sequences, Config and vendor spec | worked out: the stream was longer than maxBodySize |
| `hotline.content.url.full` | `"https://api.stripe.com/v1/customers/cus_Q2x8?expand=sources"` | Full content (`record.go content, withBodies`) | Request line: method, vendor address, Config and vendor spec | the address as sent, secrets REDACTED |
