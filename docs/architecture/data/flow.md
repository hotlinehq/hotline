# How data flows through the proxy

What happens to one call's data on its way through `hotline-proxy`, read from the code at commit `a8b3845`. Every field this produces, with an example and where it comes from: [fields.md](fields.md).

## The one rule that shapes everything

The proxy never changes the bodies. The vendor and the app get the same bytes. Every change below happens to the proxy's own copies, on the way to the record.

```mermaid
flowchart LR
  app([Your app])
  subgraph proxy [hotline-proxy]
    ingress[Ingress finder]
    rewrite[Request rewrite]
    tap[Body tap]
    split[Stream, WebSocket and upload reader]
    checks[Spec checks]
    build[Record builder]
    redact[Redaction]
    content[Full content]
    clean[Text cleaner]
    ledger[Evidence ledger]
    exporters[Exporters]
  end
  vendor([Vendor API])
  otlp([OTLP backend])
  files([Record files])
  terminal([Terminal])

  app -- request --> ingress --> rewrite --> tap
  tap -- same bytes --> vendor
  vendor -- response --> tap
  tap -- same bytes --> app
  tap -- streams, WebSocket, uploads --> split --> checks
  tap -- copy up to 2 MiB --> checks
  checks -- findings, copied fields --> build
  tap -- sizes, body hashes --> build
  build <--> redact
  tap -. content: full .-> content
  build --> clean
  content --> clean
  clean --> ledger --> exporters
  exporters -- records, traces, batches --> otlp
  exporters -- JSON lines --> files
  exporters -- lines --> terminal
```

## Every change, in order

1. **Ingress finder** (`handler.go`): works out the ingress and the vendor address, reads the integration id from `Proxy-Authorization` (an id the config does not name becomes `not-passed`), and makes the trace context.
2. **Request rewrite** (`handler.go rewrite`): the only change to what the vendor gets: the vendor address and Host, no offer to switch to HTTP/2, and `traceparent` when the integration's trace setting says so.
3. **Body tap** (`body.go`), one per side. Each piece that passes goes to four parts: a byte count; a hash salted with the call's trace and span id; a copy for the file exporters (only with `content: full`, up to `maxBodySize`); a copy for the spec checks (up to 2 MiB, or only the text parts of a multipart upload).
4. **Stream, WebSocket and upload reader** (`stream.go`, `wsframes.go`, `wsmessages.go`, `parts.go`): cuts streamed responses, WebSocket messages and multipart uploads into items, each checked and recorded on its own.
5. **Spec checks** (`speccheck.go`, `internal/spec`): findings, the route (for specs that name the action in the body), and the values the spec marks `x-hotline-record`, recorded as `hotline.recorded.<name>`. The check's copy is given back afterwards.
6. **Record builder** (`record.go`): a full record when the api has a spec, minimal otherwise (sizes, plus the raw address when `urlFull` is on). Findings are cut to 20 per side.
7. **Redaction** (`internal/spec/redact.go`): path and query values become `REDACTED` unless the spec marks them safe; only a short list of headers is kept; secrets such as `authorization` and `cookie` never; upload file names hidden.
8. **Full content** (`record.go content`), only with `content: full`, for the file exporters: the address as sent and every header, secrets still `REDACTED`, bodies cut at `maxBodySize`, and `hotline.content.hash`.
9. **Text cleaner** (`record.go validText`): any byte that is not valid UTF-8 becomes the replacement character.
10. **Evidence ledger** (`ledger.go`): times cut to whole microseconds, a hash of the trace, the record's place in its integration's batch, then one hash over the whole record, resource labels included. Batches close every 10 seconds or when full, and point to the batch before.
11. **Exporters** (`internal/export`): add the `records.transform` labels to every record's resource, write each record once and queue it for each exporter. OTLP and the console never get the full content; the file exporters do. Each exporter signs its own batch record.
12. **The proxy's own numbers** (`own.go`): counts and durations by ingress, status and error type, read from the record.
