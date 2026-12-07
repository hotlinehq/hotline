// The data behind lineage.html: every message the proxy sends, field by field,
// with where each field comes from. Kept by the data-lineage skill (.claude/skills/data-lineage).
window.LINEAGE = {
 "commit": "470ed65",
 "sources": [
  {
   "id": "app.auth",
   "group": "Request from your app",
   "label": "Proxy-Authorization user name",
   "types": [
    "http",
    "multipart",
    "stream",
    "websocket"
   ]
  },
  {
   "id": "app.line",
   "group": "Request from your app",
   "label": "Request line: method, vendor address",
   "types": [
    "http",
    "multipart",
    "stream",
    "websocket"
   ]
  },
  {
   "id": "app.headers",
   "group": "Request from your app",
   "label": "Request headers",
   "types": [
    "http",
    "multipart",
    "stream",
    "websocket"
   ]
  },
  {
   "id": "app.trace",
   "group": "Request from your app",
   "label": "traceparent header",
   "types": [
    "http",
    "multipart",
    "stream",
    "websocket"
   ]
  },
  {
   "id": "app.body",
   "group": "Request from your app",
   "label": "Request body: JSON, XML, form",
   "types": [
    "http",
    "stream"
   ]
  },
  {
   "id": "app.parts",
   "group": "Request from your app",
   "label": "Multipart upload: text and file parts",
   "types": [
    "multipart"
   ]
  },
  {
   "id": "app.ws",
   "group": "Request from your app",
   "label": "WebSocket messages from the app",
   "types": [
    "websocket"
   ]
  },
  {
   "id": "v.status",
   "group": "Response from the vendor",
   "label": "Status and protocol",
   "types": [
    "http",
    "multipart",
    "stream",
    "websocket"
   ]
  },
  {
   "id": "v.headers",
   "group": "Response from the vendor",
   "label": "Response headers",
   "types": [
    "http",
    "multipart",
    "stream",
    "websocket"
   ]
  },
  {
   "id": "v.body",
   "group": "Response from the vendor",
   "label": "Response body: JSON, XML",
   "types": [
    "http",
    "multipart"
   ]
  },
  {
   "id": "v.items",
   "group": "Response from the vendor",
   "label": "Streamed items: Server-Sent Events, JSON Lines, JSON sequences",
   "types": [
    "stream"
   ]
  },
  {
   "id": "v.ws",
   "group": "Response from the vendor",
   "label": "WebSocket messages and close from the vendor",
   "types": [
    "websocket"
   ]
  },
  {
   "id": "app.conn",
   "group": "Connections",
   "label": "App connection: IP, TLS, tunnel",
   "types": [
    "http",
    "multipart",
    "stream",
    "websocket"
   ]
  },
  {
   "id": "app.process",
   "group": "Connections",
   "label": "Mac program (capture ingress)",
   "types": [
    "http",
    "multipart",
    "stream",
    "websocket"
   ]
  },
  {
   "id": "v.net",
   "group": "Connections",
   "label": "Vendor: DNS, connect, IP reached",
   "types": [
    "http",
    "multipart",
    "stream",
    "websocket"
   ]
  },
  {
   "id": "v.tls",
   "group": "Connections",
   "label": "Vendor TLS certificate",
   "types": [
    "http",
    "multipart",
    "stream",
    "websocket"
   ]
  },
  {
   "id": "p.clock",
   "group": "Proxy itself",
   "label": "Clock",
   "types": [
    "http",
    "multipart",
    "stream",
    "websocket"
   ]
  },
  {
   "id": "p.config",
   "group": "Proxy itself",
   "label": "Config and vendor spec",
   "types": [
    "http",
    "multipart",
    "stream",
    "websocket"
   ]
  },
  {
   "id": "p.ledger",
   "group": "Proxy itself",
   "label": "Ledger state: batches, keys",
   "types": [
    "http",
    "multipart",
    "stream",
    "websocket"
   ]
  },
  {
   "id": "p.probe",
   "group": "Proxy itself",
   "label": "Latest probe of the vendor",
   "types": [
    "http",
    "multipart",
    "stream",
    "websocket"
   ]
  }
 ],
 "parts": [
  {
   "id": "ingress",
   "label": "Ingress finder",
   "file": "handler.go ServeHTTP, findIngress, integrationID"
  },
  {
   "id": "transport",
   "label": "Vendor call timing",
   "file": "internal/ingress handler.go clientTrace, classify; internal/record trace.go"
  },
  {
   "id": "tap",
   "label": "Body tap",
   "file": "internal/traffic/body.go Tap"
  },
  {
   "id": "split",
   "label": "Stream, WebSocket and upload reader",
   "file": "internal/ingress stream.go, websocket.go, wsmessages.go; internal/record stream.go, websocket.go; internal/traffic"
  },
  {
   "id": "checks",
   "label": "Spec checks",
   "file": "speccheck.go, internal/checks, internal/spec"
  },
  {
   "id": "redact",
   "label": "Redaction",
   "file": "internal/spec redact.go Redact, Hide"
  },
  {
   "id": "build",
   "label": "Record builder",
   "file": "internal/record call.go Call, full"
  },
  {
   "id": "content",
   "label": "Full content",
   "file": "internal/record call.go content, withBodies"
  },
  {
   "id": "probes",
   "label": "Probes",
   "file": "internal/probe/probe.go, internal/probe/path.go"
  },
  {
   "id": "ledger",
   "label": "Evidence ledger",
   "file": "internal/notary Notary.Record, Notary.close"
  },
  {
   "id": "exporters",
   "label": "Exporters",
   "file": "internal/export describe, appendRecord, batch.go"
  }
 ],
 "groups": [
  "Request from your app",
  "Response from the vendor",
  "Connections",
  "Proxy itself"
 ],
 "messages": [
  {
   "id": "call",
   "label": "Call record",
   "event": "hotline.request",
   "fields": [
    {
     "name": "<each records.transform label>",
     "part": "exporters",
     "from": [
      "p.config"
     ],
     "how": "copied from the program and the config",
     "ex": "deployment.environment \"prod\"",
     "id": "f:call:10"
    },
    {
     "name": "client.address",
     "part": "ingress",
     "from": [
      "app.conn"
     ],
     "how": "copied from the connection, never a header",
     "ex": "\"10.0.4.17\"",
     "id": "f:call:13"
    },
    {
     "name": "error.type",
     "part": "transport",
     "from": [
      "v.net",
      "p.clock"
     ],
     "how": "worked out: the step that failed and why",
     "ex": "\"connection_timeout\" (only when it failed)",
     "id": "f:call:17"
    },
    {
     "name": "event",
     "part": "exporters",
     "from": [
      "p.config"
     ],
     "how": "fixed for each kind of message",
     "ex": "\"hotline.request\"",
     "id": "f:call:6"
    },
    {
     "name": "hotline.batch.id",
     "part": "ledger",
     "from": [
      "p.ledger"
     ],
     "how": "the record's place in its batch",
     "ex": "\"01936d2f-8a41-7c3e-9b2a-5f0e1d7c4a90\"",
     "id": "f:call:60"
    },
    {
     "name": "hotline.batch.index",
     "part": "ledger",
     "from": [
      "p.ledger"
     ],
     "how": "the record's place in its batch",
     "ex": "17",
     "id": "f:call:61"
    },
    {
     "name": "hotline.client.cancelled",
     "part": "build",
     "from": [
      "app.conn"
     ],
     "how": "worked out: the app left before the end",
     "ex": "false",
     "id": "f:call:40"
    },
    {
     "name": "hotline.config.version",
     "part": "build",
     "from": [
      "p.config"
     ],
     "how": "copied",
     "ex": "\"hotline-proxy.aws-shop.yaml+a3f9c21e07b4\"",
     "id": "f:call:41"
    },
    {
     "name": "hotline.ingress",
     "part": "ingress",
     "from": [
      "app.line",
      "app.conn"
     ],
     "how": "worked out from how the request came",
     "ex": "\"forward_proxy\"",
     "id": "f:call:12"
    },
    {
     "name": "hotline.integration.id",
     "part": "ingress",
     "from": [
      "app.auth",
      "p.config"
     ],
     "how": "copied; not-passed when the config does not name it",
     "ex": "\"checkout\"",
     "id": "f:call:11"
    },
    {
     "name": "hotline.probe.record_hash",
     "part": "probes",
     "from": [
      "p.probe"
     ],
     "how": "copied from the latest probe of the endpoint",
     "ex": "\"sha256:91a7…\"",
     "id": "f:call:26"
    },
    {
     "name": "hotline.probe.side",
     "part": "probes",
     "from": [
      "p.probe"
     ],
     "how": "copied from the latest probe of the endpoint",
     "ex": "\"vendor\" (failed calls only)",
     "id": "f:call:28"
    },
    {
     "name": "hotline.probe.time",
     "part": "probes",
     "from": [
      "p.probe"
     ],
     "how": "copied from the latest probe of the endpoint",
     "ex": "\"2026-11-27T14:09:58.120Z\" (failed calls only)",
     "id": "f:call:30"
    },
    {
     "name": "hotline.probe.trace_id",
     "part": "probes",
     "from": [
      "p.probe"
     ],
     "how": "copied from the latest probe of the endpoint",
     "ex": "\"7c2e…\"",
     "id": "f:call:27"
    },
    {
     "name": "hotline.probe.verdict",
     "part": "probes",
     "from": [
      "p.probe"
     ],
     "how": "copied from the latest probe of the endpoint",
     "ex": "\"silent_drop_at_vendor\" (failed calls only)",
     "id": "f:call:29"
    },
    {
     "name": "hotline.record.hash",
     "part": "ledger",
     "from": [
      "p.ledger"
     ],
     "how": "hashed over every other field and the resource",
     "ex": "\"sha256:e3b0c44298fc1c14…\"",
     "id": "f:call:62"
    },
    {
     "name": "hotline.recorded.*",
     "part": "checks",
     "from": [
      "app.body",
      "app.headers",
      "app.parts",
      "p.config",
      "v.body"
     ],
     "how": "copied from body values and headers the spec marks x-hotline-record, each as hotline.recorded.<name> (hotline#239)",
     "ex": "hotline.recorded.rpc.method \"Charge.create\", hotline.recorded.messaging.destination.name \"invoices\"",
     "id": "f:call:52"
    },
    {
     "name": "hotline.request.body.hash",
     "part": "tap",
     "from": [
      "app.body",
      "app.trace"
     ],
     "how": "hashed, salted with trace and span id",
     "ex": "\"sha256:9f86d081884c7d65…\"",
     "id": "f:call:24"
    },
    {
     "name": "hotline.request.files",
     "part": "split",
     "from": [
      "app.parts",
      "p.config"
     ],
     "how": "read part by part; file name REDACTED unless marked",
     "ex": "[{name \"file\", size 48213, content_type \"audio/mpeg\", file_name \"REDACTED\"}]",
     "id": "f:call:42"
    },
    {
     "name": "hotline.response.body.hash",
     "part": "tap",
     "from": [
      "v.body",
      "app.trace"
     ],
     "how": "hashed, salted with trace and span id",
     "ex": "\"sha256:2c26b46b68ffc68f…\"",
     "id": "f:call:25"
    },
    {
     "name": "hotline.schema.request.errors",
     "part": "checks",
     "from": [
      "app.body",
      "v.body",
      "app.headers",
      "v.headers",
      "p.config",
      "app.parts"
     ],
     "how": "checked; at most 20 per side",
     "ex": "[{part \"body\", rule \"required\", place \"/email\", expected \"string\"}]",
     "id": "f:call:55"
    },
    {
     "name": "hotline.schema.request.errors_cut",
     "part": "checks",
     "from": [
      "app.body",
      "v.body",
      "app.headers",
      "v.headers",
      "p.config",
      "app.parts"
     ],
     "how": "checked; true when a check stopped near 1,000 mistakes",
     "ex": "true (only when cut)",
     "id": "f:call:65"
    },
    {
     "name": "hotline.schema.request.errors_total",
     "part": "checks",
     "from": [
      "app.body",
      "v.body",
      "app.headers",
      "v.headers",
      "p.config",
      "app.parts"
     ],
     "how": "checked; at most 20 per side",
     "ex": "34 (only past 20, or when cut)",
     "id": "f:call:57"
    },
    {
     "name": "hotline.schema.response.errors",
     "part": "checks",
     "from": [
      "app.body",
      "v.body",
      "app.headers",
      "v.headers",
      "p.config",
      "app.parts"
     ],
     "how": "checked; at most 20 per side",
     "ex": "[{part \"header\", rule \"type\", place \"ratelimit-reset\"}]",
     "id": "f:call:56"
    },
    {
     "name": "hotline.schema.response.errors_cut",
     "part": "checks",
     "from": [
      "app.body",
      "v.body",
      "app.headers",
      "v.headers",
      "p.config",
      "app.parts"
     ],
     "how": "checked; true when a check stopped near 1,000 mistakes",
     "ex": "true (only when cut)",
     "id": "f:call:66"
    },
    {
     "name": "hotline.schema.response.errors_total",
     "part": "checks",
     "from": [
      "app.body",
      "v.body",
      "app.headers",
      "v.headers",
      "p.config",
      "app.parts"
     ],
     "how": "checked; at most 20 per side",
     "ex": "21 (only past 20, or when cut)",
     "id": "f:call:58"
    },
    {
     "name": "hotline.schema.skipped",
     "part": "checks",
     "from": [
      "app.body",
      "v.body",
      "p.config",
      "app.parts"
     ],
     "how": "checked against the spec; check_failed when the check itself failed",
     "ex": "\"overloaded\"",
     "id": "f:call:54"
    },
    {
     "name": "hotline.schema.status",
     "part": "checks",
     "from": [
      "app.body",
      "v.body",
      "p.config",
      "app.parts"
     ],
     "how": "checked against the spec",
     "ex": "\"valid\", \"invalid\" or \"skipped\"",
     "id": "f:call:53"
    },
    {
     "name": "hotline.timing.total_us",
     "part": "build",
     "from": [
      "p.clock"
     ],
     "how": "worked out: start to end, whole microseconds",
     "ex": "184213",
     "id": "f:call:21"
    },
    {
     "name": "hotline.trace.hash",
     "part": "ledger",
     "from": [
      "p.clock",
      "app.trace"
     ],
     "how": "hashed over the spans",
     "ex": "\"sha256:ef2d127de37b942b…\"",
     "id": "f:call:59"
    },
    {
     "name": "hotline.vendor_certificate.record_hash",
     "part": "ledger",
     "from": [
      "v.tls",
      "p.ledger"
     ],
     "how": "copied: the hash of the record that keeps the vendor's certificate",
     "ex": "\"sha256:5c1d…\"",
     "id": "f:call:64"
    },
    {
     "name": "http.request.body.size",
     "part": "tap",
     "from": [
      "app.body"
     ],
     "how": "counted as it passed",
     "ex": "342",
     "id": "f:call:22"
    },
    {
     "name": "http.request.header.*",
     "part": "redact",
     "from": [
      "app.headers",
      "p.config"
     ],
     "how": "copied from the request headers, only these names: content-type, content-length, date, retry-after, request-id, x-request-id, ratelimit-*, and any the spec marks x-hotline-redact false; secrets never",
     "ex": "http.request.header.content-type [\"application/json\"]",
     "id": "f:call:35"
    },
    {
     "name": "http.request.method",
     "part": "build",
     "from": [
      "app.line"
     ],
     "how": "copied",
     "ex": "\"POST\"",
     "id": "f:call:15"
    },
    {
     "name": "http.response.body.size",
     "part": "tap",
     "from": [
      "v.body"
     ],
     "how": "counted as it passed",
     "ex": "1893",
     "id": "f:call:23"
    },
    {
     "name": "http.response.header.*",
     "part": "redact",
     "from": [
      "v.headers",
      "p.config"
     ],
     "how": "copied from the response headers, only these names: content-type, content-length, date, retry-after, request-id, x-request-id, ratelimit-*, and any the spec marks x-hotline-redact false; secrets never",
     "ex": "http.response.header.content-type [\"application/json\"]",
     "id": "f:call:36"
    },
    {
     "name": "http.response.status_code",
     "part": "build",
     "from": [
      "v.status",
      "v.net"
     ],
     "how": "copied, or the proxy's own error status",
     "ex": "200",
     "id": "f:call:16"
    },
    {
     "name": "network.peer.address",
     "part": "transport",
     "from": [
      "v.net"
     ],
     "how": "copied: the IP reached",
     "ex": "\"52.6.168.31\"",
     "id": "f:call:18"
    },
    {
     "name": "network.protocol.version",
     "part": "build",
     "from": [
      "v.status"
     ],
     "how": "copied",
     "ex": "\"2\"",
     "id": "f:call:37"
    },
    {
     "name": "observed_time",
     "part": "ledger",
     "from": [
      "p.clock"
     ],
     "how": "cut to whole microseconds",
     "ex": "\"2026-11-27T14:10:24.012345Z\"",
     "id": "f:call:1"
    },
    {
     "name": "process.executable.path",
     "part": "ingress",
     "from": [
      "app.process"
     ],
     "how": "copied from the capture tunnel",
     "ex": "\"/Applications/Shop.app/Contents/MacOS/Shop\"",
     "id": "f:call:20"
    },
    {
     "name": "process.pid",
     "part": "ingress",
     "from": [
      "app.process"
     ],
     "how": "copied from the capture tunnel",
     "ex": "4127",
     "id": "f:call:19"
    },
    {
     "name": "server.address",
     "part": "ingress",
     "from": [
      "app.line",
      "app.headers"
     ],
     "how": "copied: the vendor host the app named",
     "ex": "\"api.stripe.com\"",
     "id": "f:call:14"
    },
    {
     "name": "server.port",
     "part": "build",
     "from": [
      "app.line",
      "p.config"
     ],
     "how": "copied",
     "ex": "443",
     "id": "f:call:32"
    },
    {
     "name": "service.instance.id",
     "part": "exporters",
     "from": [
      "p.config"
     ],
     "how": "copied from the program and the config",
     "ex": "\"proxy-eu-1\" from records.transform labels, or a random id per run",
     "id": "f:call:9"
    },
    {
     "name": "service.name",
     "part": "exporters",
     "from": [
      "p.config"
     ],
     "how": "copied from the program and the config",
     "ex": "\"hotline-proxy\"",
     "id": "f:call:7"
    },
    {
     "name": "service.version",
     "part": "exporters",
     "from": [
      "p.config"
     ],
     "how": "copied from the program and the config",
     "ex": "\"0.9.0\"",
     "id": "f:call:8"
    },
    {
     "name": "severity",
     "part": "exporters",
     "from": [
      "v.status",
      "v.net"
     ],
     "how": "worked out from status and error type",
     "ex": "\"INFO\", \"WARN\" or \"ERROR\"",
     "id": "f:call:5"
    },
    {
     "name": "span_id",
     "part": "ingress",
     "from": [
      "app.trace"
     ],
     "how": "copied from traceparent, or new",
     "ex": "\"00f067aa0ba902b7\"",
     "id": "f:call:3"
    },
    {
     "name": "time",
     "part": "ledger",
     "from": [
      "p.clock"
     ],
     "how": "cut to whole microseconds",
     "ex": "\"2026-11-27T14:10:24.000000Z\"",
     "id": "f:call:0"
    },
    {
     "name": "tls.protocol.version",
     "part": "build",
     "from": [
      "v.tls"
     ],
     "how": "copied",
     "ex": "\"1.3\"",
     "id": "f:call:38"
    },
    {
     "name": "tls.server.hash.sha256",
     "part": "build",
     "from": [
      "v.tls"
     ],
     "how": "hashed: SHA-256 of the vendor's certificate, in capitals",
     "ex": "\"D434EEFC6BA0…\"",
     "id": "f:call:63"
    },
    {
     "name": "trace_id",
     "part": "ingress",
     "from": [
      "app.trace"
     ],
     "how": "copied from traceparent, or new",
     "ex": "\"4bf92f3577b34da6a3ce929d0e0e4736\"",
     "id": "f:call:2"
    },
    {
     "name": "url.full",
     "part": "redact",
     "from": [
      "app.line",
      "p.config"
     ],
     "how": "redacted: values REDACTED unless marked safe",
     "ex": "\"https://api.stripe.com/v1/customers/REDACTED?expand=REDACTED\"",
     "id": "f:call:33"
    },
    {
     "name": "url.scheme",
     "part": "build",
     "from": [
      "app.line",
      "p.config"
     ],
     "how": "copied",
     "ex": "\"https\"",
     "id": "f:call:31"
    },
    {
     "name": "url.template",
     "part": "redact",
     "from": [
      "p.config"
     ],
     "how": "copied from the spec route",
     "ex": "\"/v1/customers/{customer}\"",
     "id": "f:call:34"
    }
   ]
  },
  {
   "id": "calltrace",
   "label": "Call trace",
   "event": "spans of one call",
   "fields": [
    {
     "name": "dns.question.name",
     "part": "transport",
     "from": [
      "v.net"
     ],
     "how": "copied",
     "ex": "\"api.stripe.com\" (on dns lookup)",
     "id": "f:calltrace:11"
    },
    {
     "name": "hotline.connection.reused",
     "part": "transport",
     "from": [
      "v.net"
     ],
     "how": "copied",
     "ex": "false (on vendor call)",
     "id": "f:calltrace:12"
    },
    {
     "name": "span: app tls handshake",
     "part": "build",
     "from": [
      "app.trace",
      "p.clock"
     ],
     "how": "under the app's span",
     "ex": "first call on an app TLS connection",
     "id": "f:calltrace:2"
    },
    {
     "name": "span: dns lookup",
     "part": "transport",
     "from": [
      "v.net",
      "p.clock"
     ],
     "how": "timed by the transport hooks",
     "ex": "",
     "id": "f:calltrace:5"
    },
    {
     "name": "span: hotline call",
     "part": "build",
     "from": [
      "app.trace",
      "p.clock"
     ],
     "how": "under the app's span",
     "ex": "kind server, under the app span",
     "id": "f:calltrace:0"
    },
    {
     "name": "span: receive response",
     "part": "transport",
     "from": [
      "v.net",
      "p.clock"
     ],
     "how": "timed by the transport hooks",
     "ex": "",
     "id": "f:calltrace:10"
    },
    {
     "name": "span: request spec check",
     "part": "checks",
     "from": [
      "p.clock"
     ],
     "how": "timed by the check queue",
     "ex": "",
     "id": "f:calltrace:13"
    },
    {
     "name": "span: response spec check",
     "part": "checks",
     "from": [
      "p.clock"
     ],
     "how": "timed by the check queue",
     "ex": "",
     "id": "f:calltrace:14"
    },
    {
     "name": "span: response to app",
     "part": "build",
     "from": [
      "app.trace",
      "p.clock"
     ],
     "how": "under the app's span",
     "ex": "sending the response back",
     "id": "f:calltrace:3"
    },
    {
     "name": "span: routing",
     "part": "build",
     "from": [
      "app.trace",
      "p.clock"
     ],
     "how": "under the app's span",
     "ex": "finding the vendor and the spec route",
     "id": "f:calltrace:1"
    },
    {
     "name": "span: send call",
     "part": "transport",
     "from": [
      "v.net",
      "p.clock"
     ],
     "how": "timed by the transport hooks",
     "ex": "",
     "id": "f:calltrace:8"
    },
    {
     "name": "span: tcp connect",
     "part": "transport",
     "from": [
      "v.net",
      "p.clock"
     ],
     "how": "timed by the transport hooks",
     "ex": "",
     "id": "f:calltrace:6"
    },
    {
     "name": "span: vendor call",
     "part": "transport",
     "from": [
      "v.net",
      "p.clock"
     ],
     "how": "timed by the transport hooks",
     "ex": "kind client",
     "id": "f:calltrace:4"
    },
    {
     "name": "span: vendor tls handshake",
     "part": "transport",
     "from": [
      "v.net",
      "p.clock"
     ],
     "how": "timed by the transport hooks",
     "ex": "",
     "id": "f:calltrace:7"
    },
    {
     "name": "span: wait for check worker",
     "part": "checks",
     "from": [
      "p.clock"
     ],
     "how": "timed by the check queue",
     "ex": "error.type \"overloaded\" when it gave way",
     "id": "f:calltrace:15"
    },
    {
     "name": "span: wait for vendor",
     "part": "transport",
     "from": [
      "v.net",
      "p.clock"
     ],
     "how": "timed by the transport hooks",
     "ex": "",
     "id": "f:calltrace:9"
    }
   ]
  },
  {
   "id": "stream",
   "label": "Stream record",
   "event": "hotline.stream",
   "fields": [
    {
     "name": "<each records.transform label>",
     "part": "exporters",
     "from": [
      "p.config"
     ],
     "how": "copied from the program and the config",
     "ex": "deployment.environment \"prod\"",
     "id": "f:stream:10"
    },
    {
     "name": "event",
     "part": "exporters",
     "from": [
      "p.config"
     ],
     "how": "fixed for each kind of message",
     "ex": "\"hotline.stream\"",
     "id": "f:stream:6"
    },
    {
     "name": "hotline.batch.id",
     "part": "ledger",
     "from": [
      "p.ledger"
     ],
     "how": "the record's place in its batch",
     "ex": "\"01936d2f-8a41-7c3e-9b2a-5f0e1d7c4a90\"",
     "id": "f:stream:21"
    },
    {
     "name": "hotline.batch.index",
     "part": "ledger",
     "from": [
      "p.ledger"
     ],
     "how": "the record's place in its batch",
     "ex": "17",
     "id": "f:stream:22"
    },
    {
     "name": "hotline.ingress",
     "part": "ingress",
     "from": [
      "app.line",
      "app.conn"
     ],
     "how": "worked out from how the request came",
     "ex": "\"forward_proxy\"",
     "id": "f:stream:12"
    },
    {
     "name": "hotline.integration.id",
     "part": "ingress",
     "from": [
      "app.auth",
      "p.config"
     ],
     "how": "copied; not-passed when the config does not name it",
     "ex": "\"checkout\"",
     "id": "f:stream:11"
    },
    {
     "name": "hotline.record.hash",
     "part": "ledger",
     "from": [
      "p.ledger"
     ],
     "how": "hashed over every other field and the resource",
     "ex": "\"sha256:e3b0c44298fc1c14…\"",
     "id": "f:stream:23"
    },
    {
     "name": "hotline.stream.duration_us",
     "part": "split",
     "from": [
      "v.items",
      "p.clock"
     ],
     "how": "worked out: how long, and how it ended",
     "ex": "8420117",
     "id": "f:stream:18"
    },
    {
     "name": "hotline.stream.end",
     "part": "split",
     "from": [
      "v.items",
      "p.clock"
     ],
     "how": "worked out: how long, and how it ended",
     "ex": "\"complete\" or \"cut\"",
     "id": "f:stream:19"
    },
    {
     "name": "hotline.stream.hash",
     "part": "split",
     "from": [
      "v.items",
      "app.trace"
     ],
     "how": "counted and hashed as the stream passed",
     "ex": "\"sha256:b5bb…\"",
     "id": "f:stream:17"
    },
    {
     "name": "hotline.stream.items",
     "part": "split",
     "from": [
      "v.items",
      "p.config"
     ],
     "how": "counted; each item checked against the spec",
     "ex": "128",
     "id": "f:stream:14"
    },
    {
     "name": "hotline.stream.items_invalid",
     "part": "split",
     "from": [
      "v.items",
      "p.config"
     ],
     "how": "counted; each item checked against the spec",
     "ex": "0",
     "id": "f:stream:15"
    },
    {
     "name": "hotline.stream.size",
     "part": "split",
     "from": [
      "v.items",
      "app.trace"
     ],
     "how": "counted and hashed as the stream passed",
     "ex": "40211",
     "id": "f:stream:16"
    },
    {
     "name": "hotline.trace.hash",
     "part": "ledger",
     "from": [
      "p.clock",
      "app.trace"
     ],
     "how": "hashed over the spans",
     "ex": "\"sha256:ef2d127de37b942b…\"",
     "id": "f:stream:20"
    },
    {
     "name": "observed_time",
     "part": "ledger",
     "from": [
      "p.clock"
     ],
     "how": "cut to whole microseconds",
     "ex": "\"2026-11-27T14:10:24.012345Z\"",
     "id": "f:stream:1"
    },
    {
     "name": "server.address",
     "part": "ingress",
     "from": [
      "app.line",
      "app.headers"
     ],
     "how": "copied: the vendor host the app named",
     "ex": "\"api.stripe.com\"",
     "id": "f:stream:13"
    },
    {
     "name": "service.instance.id",
     "part": "exporters",
     "from": [
      "p.config"
     ],
     "how": "copied from the program and the config",
     "ex": "\"proxy-eu-1\" from records.transform labels, or a random id per run",
     "id": "f:stream:9"
    },
    {
     "name": "service.name",
     "part": "exporters",
     "from": [
      "p.config"
     ],
     "how": "copied from the program and the config",
     "ex": "\"hotline-proxy\"",
     "id": "f:stream:7"
    },
    {
     "name": "service.version",
     "part": "exporters",
     "from": [
      "p.config"
     ],
     "how": "copied from the program and the config",
     "ex": "\"0.9.0\"",
     "id": "f:stream:8"
    },
    {
     "name": "severity",
     "part": "exporters",
     "from": [
      "v.status",
      "v.net"
     ],
     "how": "worked out from status and error type",
     "ex": "\"INFO\", \"WARN\" or \"ERROR\"",
     "id": "f:stream:5"
    },
    {
     "name": "span_id",
     "part": "ingress",
     "from": [
      "app.trace"
     ],
     "how": "copied from traceparent, or new",
     "ex": "\"00f067aa0ba902b7\"",
     "id": "f:stream:3"
    },
    {
     "name": "time",
     "part": "ledger",
     "from": [
      "p.clock"
     ],
     "how": "cut to whole microseconds",
     "ex": "\"2026-11-27T14:10:24.000000Z\"",
     "id": "f:stream:0"
    },
    {
     "name": "trace_id",
     "part": "ingress",
     "from": [
      "app.trace"
     ],
     "how": "copied from traceparent, or new",
     "ex": "\"4bf92f3577b34da6a3ce929d0e0e4736\"",
     "id": "f:stream:2"
    }
   ]
  },
  {
   "id": "item",
   "label": "Stream item record",
   "event": "hotline.stream.item",
   "fields": [
    {
     "name": "<each records.transform label>",
     "part": "exporters",
     "from": [
      "p.config"
     ],
     "how": "copied from the program and the config",
     "ex": "deployment.environment \"prod\"",
     "id": "f:item:10"
    },
    {
     "name": "event",
     "part": "exporters",
     "from": [
      "p.config"
     ],
     "how": "fixed for each kind of message",
     "ex": "\"hotline.stream.item\"",
     "id": "f:item:6"
    },
    {
     "name": "hotline.batch.id",
     "part": "ledger",
     "from": [
      "p.ledger"
     ],
     "how": "the record's place in its batch",
     "ex": "\"01936d2f-8a41-7c3e-9b2a-5f0e1d7c4a90\"",
     "id": "f:item:19"
    },
    {
     "name": "hotline.batch.index",
     "part": "ledger",
     "from": [
      "p.ledger"
     ],
     "how": "the record's place in its batch",
     "ex": "17",
     "id": "f:item:20"
    },
    {
     "name": "hotline.ingress",
     "part": "ingress",
     "from": [
      "app.line",
      "app.conn"
     ],
     "how": "worked out from how the request came",
     "ex": "\"forward_proxy\"",
     "id": "f:item:12"
    },
    {
     "name": "hotline.integration.id",
     "part": "ingress",
     "from": [
      "app.auth",
      "p.config"
     ],
     "how": "copied; not-passed when the config does not name it",
     "ex": "\"checkout\"",
     "id": "f:item:11"
    },
    {
     "name": "hotline.record.hash",
     "part": "ledger",
     "from": [
      "p.ledger"
     ],
     "how": "hashed over every other field and the resource",
     "ex": "\"sha256:e3b0c44298fc1c14…\"",
     "id": "f:item:21"
    },
    {
     "name": "hotline.recorded.*",
     "part": "checks",
     "from": [
      "app.headers",
      "p.config",
      "v.items"
     ],
     "how": "copied from body values and headers the spec marks x-hotline-record, each as hotline.recorded.<name> (hotline#239)",
     "ex": "hotline.recorded.rpc.method \"Charge.create\", hotline.recorded.messaging.destination.name \"invoices\"",
     "id": "f:item:17"
    },
    {
     "name": "hotline.schema.response.errors (per item)",
     "part": "checks",
     "from": [
      "v.items",
      "p.config"
     ],
     "how": "checked against the item schema",
     "ex": "[{part \"body\", rule \"enum\", place \"/type\"}]",
     "id": "f:item:16"
    },
    {
     "name": "hotline.schema.status (per item)",
     "part": "checks",
     "from": [
      "v.items",
      "p.config"
     ],
     "how": "checked against the item schema",
     "ex": "\"valid\"",
     "id": "f:item:15"
    },
    {
     "name": "hotline.stream.item.index",
     "part": "split",
     "from": [
      "v.items"
     ],
     "how": "counted, one record per item",
     "ex": "3",
     "id": "f:item:13"
    },
    {
     "name": "hotline.stream.item.size",
     "part": "split",
     "from": [
      "v.items"
     ],
     "how": "counted, one record per item",
     "ex": "214",
     "id": "f:item:14"
    },
    {
     "name": "hotline.trace.hash",
     "part": "ledger",
     "from": [
      "p.clock",
      "app.trace"
     ],
     "how": "hashed over the spans",
     "ex": "\"sha256:ef2d127de37b942b…\"",
     "id": "f:item:18"
    },
    {
     "name": "observed_time",
     "part": "ledger",
     "from": [
      "p.clock"
     ],
     "how": "cut to whole microseconds",
     "ex": "\"2026-11-27T14:10:24.012345Z\"",
     "id": "f:item:1"
    },
    {
     "name": "service.instance.id",
     "part": "exporters",
     "from": [
      "p.config"
     ],
     "how": "copied from the program and the config",
     "ex": "\"proxy-eu-1\" from records.transform labels, or a random id per run",
     "id": "f:item:9"
    },
    {
     "name": "service.name",
     "part": "exporters",
     "from": [
      "p.config"
     ],
     "how": "copied from the program and the config",
     "ex": "\"hotline-proxy\"",
     "id": "f:item:7"
    },
    {
     "name": "service.version",
     "part": "exporters",
     "from": [
      "p.config"
     ],
     "how": "copied from the program and the config",
     "ex": "\"0.9.0\"",
     "id": "f:item:8"
    },
    {
     "name": "severity",
     "part": "exporters",
     "from": [
      "v.status",
      "v.net"
     ],
     "how": "worked out from status and error type",
     "ex": "\"INFO\", \"WARN\" or \"ERROR\"",
     "id": "f:item:5"
    },
    {
     "name": "span_id",
     "part": "ingress",
     "from": [
      "app.trace"
     ],
     "how": "copied from traceparent, or new",
     "ex": "\"00f067aa0ba902b7\"",
     "id": "f:item:3"
    },
    {
     "name": "time",
     "part": "ledger",
     "from": [
      "p.clock"
     ],
     "how": "cut to whole microseconds",
     "ex": "\"2026-11-27T14:10:24.000000Z\"",
     "id": "f:item:0"
    },
    {
     "name": "trace_id",
     "part": "ingress",
     "from": [
      "app.trace"
     ],
     "how": "copied from traceparent, or new",
     "ex": "\"4bf92f3577b34da6a3ce929d0e0e4736\"",
     "id": "f:item:2"
    }
   ]
  },
  {
   "id": "session",
   "label": "WebSocket session record",
   "event": "hotline.websocket.session",
   "fields": [
    {
     "name": "<each records.transform label>",
     "part": "exporters",
     "from": [
      "p.config"
     ],
     "how": "copied from the program and the config",
     "ex": "deployment.environment \"prod\"",
     "id": "f:session:10"
    },
    {
     "name": "event",
     "part": "exporters",
     "from": [
      "p.config"
     ],
     "how": "fixed for each kind of message",
     "ex": "\"hotline.websocket.session\"",
     "id": "f:session:6"
    },
    {
     "name": "hotline.batch.id",
     "part": "ledger",
     "from": [
      "p.ledger"
     ],
     "how": "the record's place in its batch",
     "ex": "\"01936d2f-8a41-7c3e-9b2a-5f0e1d7c4a90\"",
     "id": "f:session:29"
    },
    {
     "name": "hotline.batch.index",
     "part": "ledger",
     "from": [
      "p.ledger"
     ],
     "how": "the record's place in its batch",
     "ex": "17",
     "id": "f:session:30"
    },
    {
     "name": "hotline.ingress",
     "part": "ingress",
     "from": [
      "app.line",
      "app.conn"
     ],
     "how": "worked out from how the request came",
     "ex": "\"forward_proxy\"",
     "id": "f:session:12"
    },
    {
     "name": "hotline.integration.id",
     "part": "ingress",
     "from": [
      "app.auth",
      "p.config"
     ],
     "how": "copied; not-passed when the config does not name it",
     "ex": "\"checkout\"",
     "id": "f:session:11"
    },
    {
     "name": "hotline.record.hash",
     "part": "ledger",
     "from": [
      "p.ledger"
     ],
     "how": "hashed over every other field and the resource",
     "ex": "\"sha256:e3b0c44298fc1c14…\"",
     "id": "f:session:31"
    },
    {
     "name": "hotline.trace.hash",
     "part": "ledger",
     "from": [
      "p.clock",
      "app.trace"
     ],
     "how": "hashed over the spans",
     "ex": "\"sha256:ef2d127de37b942b…\"",
     "id": "f:session:28"
    },
    {
     "name": "hotline.websocket.close.code",
     "part": "split",
     "from": [
      "app.ws",
      "v.ws"
     ],
     "how": "copied from the close message",
     "ex": "1000",
     "id": "f:session:24"
    },
    {
     "name": "hotline.websocket.close.from",
     "part": "split",
     "from": [
      "app.ws",
      "v.ws"
     ],
     "how": "copied from the close message",
     "ex": "\"app\", \"vendor\" or \"none\"",
     "id": "f:session:23"
    },
    {
     "name": "hotline.websocket.close.reason",
     "part": "split",
     "from": [
      "app.ws",
      "v.ws"
     ],
     "how": "copied from the close message",
     "ex": "\"bye\"",
     "id": "f:session:25"
    },
    {
     "name": "hotline.websocket.closed_first",
     "part": "split",
     "from": [
      "app.ws",
      "v.ws"
     ],
     "how": "copied from the close message",
     "ex": "\"app\" (when no close message came)",
     "id": "f:session:26"
    },
    {
     "name": "hotline.websocket.duration_us",
     "part": "split",
     "from": [
      "app.ws",
      "v.ws",
      "p.clock"
     ],
     "how": "counted and timed",
     "ex": "600000000",
     "id": "f:session:22"
    },
    {
     "name": "hotline.websocket.from_app.hash",
     "part": "split",
     "from": [
      "app.ws",
      "app.trace"
     ],
     "how": "counted and hashed as it passed",
     "ex": "\"sha256:d473…\"",
     "id": "f:session:15"
    },
    {
     "name": "hotline.websocket.from_app.pings",
     "part": "split",
     "from": [
      "app.ws",
      "v.ws",
      "p.clock"
     ],
     "how": "counted and timed",
     "ex": "12",
     "id": "f:session:18"
    },
    {
     "name": "hotline.websocket.from_app.pongs",
     "part": "split",
     "from": [
      "app.ws",
      "v.ws",
      "p.clock"
     ],
     "how": "counted and timed",
     "ex": "0",
     "id": "f:session:19"
    },
    {
     "name": "hotline.websocket.from_app.size",
     "part": "split",
     "from": [
      "app.ws",
      "app.trace"
     ],
     "how": "counted and hashed as it passed",
     "ex": "2048",
     "id": "f:session:14"
    },
    {
     "name": "hotline.websocket.from_vendor.hash",
     "part": "split",
     "from": [
      "v.ws",
      "app.trace"
     ],
     "how": "counted and hashed as it passed",
     "ex": "\"sha256:4b22…\"",
     "id": "f:session:17"
    },
    {
     "name": "hotline.websocket.from_vendor.pings",
     "part": "split",
     "from": [
      "app.ws",
      "v.ws",
      "p.clock"
     ],
     "how": "counted and timed",
     "ex": "0",
     "id": "f:session:20"
    },
    {
     "name": "hotline.websocket.from_vendor.pongs",
     "part": "split",
     "from": [
      "app.ws",
      "v.ws",
      "p.clock"
     ],
     "how": "counted and timed",
     "ex": "12",
     "id": "f:session:21"
    },
    {
     "name": "hotline.websocket.from_vendor.size",
     "part": "split",
     "from": [
      "v.ws",
      "app.trace"
     ],
     "how": "counted and hashed as it passed",
     "ex": "918334",
     "id": "f:session:16"
    },
    {
     "name": "hotline.websocket.unread_from_index",
     "part": "split",
     "from": [
      "app.ws",
      "v.ws"
     ],
     "how": "where reading gave up",
     "ex": "5120 (only when reading gave up)",
     "id": "f:session:27"
    },
    {
     "name": "observed_time",
     "part": "ledger",
     "from": [
      "p.clock"
     ],
     "how": "cut to whole microseconds",
     "ex": "\"2026-11-27T14:10:24.012345Z\"",
     "id": "f:session:1"
    },
    {
     "name": "server.address",
     "part": "ingress",
     "from": [
      "app.line",
      "app.headers"
     ],
     "how": "copied: the vendor host the app named",
     "ex": "\"api.stripe.com\"",
     "id": "f:session:13"
    },
    {
     "name": "service.instance.id",
     "part": "exporters",
     "from": [
      "p.config"
     ],
     "how": "copied from the program and the config",
     "ex": "\"proxy-eu-1\" from records.transform labels, or a random id per run",
     "id": "f:session:9"
    },
    {
     "name": "service.name",
     "part": "exporters",
     "from": [
      "p.config"
     ],
     "how": "copied from the program and the config",
     "ex": "\"hotline-proxy\"",
     "id": "f:session:7"
    },
    {
     "name": "service.version",
     "part": "exporters",
     "from": [
      "p.config"
     ],
     "how": "copied from the program and the config",
     "ex": "\"0.9.0\"",
     "id": "f:session:8"
    },
    {
     "name": "severity",
     "part": "exporters",
     "from": [
      "v.status",
      "v.net"
     ],
     "how": "worked out from status and error type",
     "ex": "\"INFO\", \"WARN\" or \"ERROR\"",
     "id": "f:session:5"
    },
    {
     "name": "span_id",
     "part": "ingress",
     "from": [
      "app.trace"
     ],
     "how": "copied from traceparent, or new",
     "ex": "\"00f067aa0ba902b7\"",
     "id": "f:session:3"
    },
    {
     "name": "time",
     "part": "ledger",
     "from": [
      "p.clock"
     ],
     "how": "cut to whole microseconds",
     "ex": "\"2026-11-27T14:10:24.000000Z\"",
     "id": "f:session:0"
    },
    {
     "name": "trace_id",
     "part": "ingress",
     "from": [
      "app.trace"
     ],
     "how": "copied from traceparent, or new",
     "ex": "\"4bf92f3577b34da6a3ce929d0e0e4736\"",
     "id": "f:session:2"
    }
   ]
  },
  {
   "id": "message",
   "label": "WebSocket message record",
   "event": "hotline.websocket.message",
   "fields": [
    {
     "name": "<each records.transform label>",
     "part": "exporters",
     "from": [
      "p.config"
     ],
     "how": "copied from the program and the config",
     "ex": "deployment.environment \"prod\"",
     "id": "f:message:10"
    },
    {
     "name": "event",
     "part": "exporters",
     "from": [
      "p.config"
     ],
     "how": "fixed for each kind of message",
     "ex": "\"hotline.websocket.message\"",
     "id": "f:message:6"
    },
    {
     "name": "hotline.batch.id",
     "part": "ledger",
     "from": [
      "p.ledger"
     ],
     "how": "the record's place in its batch",
     "ex": "\"01936d2f-8a41-7c3e-9b2a-5f0e1d7c4a90\"",
     "id": "f:message:22"
    },
    {
     "name": "hotline.batch.index",
     "part": "ledger",
     "from": [
      "p.ledger"
     ],
     "how": "the record's place in its batch",
     "ex": "17",
     "id": "f:message:23"
    },
    {
     "name": "hotline.ingress",
     "part": "ingress",
     "from": [
      "app.line",
      "app.conn"
     ],
     "how": "worked out from how the request came",
     "ex": "\"forward_proxy\"",
     "id": "f:message:12"
    },
    {
     "name": "hotline.integration.id",
     "part": "ingress",
     "from": [
      "app.auth",
      "p.config"
     ],
     "how": "copied; not-passed when the config does not name it",
     "ex": "\"checkout\"",
     "id": "f:message:11"
    },
    {
     "name": "hotline.record.hash",
     "part": "ledger",
     "from": [
      "p.ledger"
     ],
     "how": "hashed over every other field and the resource",
     "ex": "\"sha256:e3b0c44298fc1c14…\"",
     "id": "f:message:24"
    },
    {
     "name": "hotline.trace.hash",
     "part": "ledger",
     "from": [
      "p.clock",
      "app.trace"
     ],
     "how": "hashed over the spans",
     "ex": "\"sha256:ef2d127de37b942b…\"",
     "id": "f:message:21"
    },
    {
     "name": "hotline.websocket.message.direction",
     "part": "split",
     "from": [
      "app.ws",
      "v.ws"
     ],
     "how": "counted, one record per message",
     "ex": "\"from_vendor\"",
     "id": "f:message:14"
    },
    {
     "name": "hotline.websocket.message.index",
     "part": "split",
     "from": [
      "app.ws",
      "v.ws"
     ],
     "how": "counted, one record per message",
     "ex": "42",
     "id": "f:message:13"
    },
    {
     "name": "hotline.websocket.message.name",
     "part": "checks",
     "from": [
      "app.ws",
      "v.ws",
      "p.config"
     ],
     "how": "named by the spec's message list",
     "ex": "\"ticker\" or \"unknown\"",
     "id": "f:message:17"
    },
    {
     "name": "hotline.websocket.message.role",
     "part": "checks",
     "from": [
      "app.ws",
      "v.ws",
      "p.config"
     ],
     "how": "named by the spec's message list",
     "ex": "\"push\"",
     "id": "f:message:18"
    },
    {
     "name": "hotline.websocket.message.size",
     "part": "split",
     "from": [
      "app.ws",
      "v.ws"
     ],
     "how": "counted, one record per message",
     "ex": "311",
     "id": "f:message:15"
    },
    {
     "name": "hotline.websocket.message.unpacked_size",
     "part": "split",
     "from": [
      "app.ws",
      "v.ws"
     ],
     "how": "counted, one record per message",
     "ex": "1204 (compressed messages only)",
     "id": "f:message:16"
    },
    {
     "name": "hotline.websocket.operation",
     "part": "checks",
     "from": [
      "app.ws",
      "v.ws",
      "p.config"
     ],
     "how": "named by the spec's message list",
     "ex": "\"subscribe\"",
     "id": "f:message:19"
    },
    {
     "name": "messaging.message.conversation_id",
     "part": "checks",
     "from": [
      "app.ws",
      "v.ws",
      "p.config"
     ],
     "how": "copied from the field the spec pairs messages by",
     "ex": "\"req-7\"",
     "id": "f:message:20"
    },
    {
     "name": "observed_time",
     "part": "ledger",
     "from": [
      "p.clock"
     ],
     "how": "cut to whole microseconds",
     "ex": "\"2026-11-27T14:10:24.012345Z\"",
     "id": "f:message:1"
    },
    {
     "name": "service.instance.id",
     "part": "exporters",
     "from": [
      "p.config"
     ],
     "how": "copied from the program and the config",
     "ex": "\"proxy-eu-1\" from records.transform labels, or a random id per run",
     "id": "f:message:9"
    },
    {
     "name": "service.name",
     "part": "exporters",
     "from": [
      "p.config"
     ],
     "how": "copied from the program and the config",
     "ex": "\"hotline-proxy\"",
     "id": "f:message:7"
    },
    {
     "name": "service.version",
     "part": "exporters",
     "from": [
      "p.config"
     ],
     "how": "copied from the program and the config",
     "ex": "\"0.9.0\"",
     "id": "f:message:8"
    },
    {
     "name": "severity",
     "part": "exporters",
     "from": [
      "v.status",
      "v.net"
     ],
     "how": "worked out from status and error type",
     "ex": "\"INFO\", \"WARN\" or \"ERROR\"",
     "id": "f:message:5"
    },
    {
     "name": "span_id",
     "part": "ingress",
     "from": [
      "app.trace"
     ],
     "how": "copied from traceparent, or new",
     "ex": "\"00f067aa0ba902b7\"",
     "id": "f:message:3"
    },
    {
     "name": "time",
     "part": "ledger",
     "from": [
      "p.clock"
     ],
     "how": "cut to whole microseconds",
     "ex": "\"2026-11-27T14:10:24.000000Z\"",
     "id": "f:message:0"
    },
    {
     "name": "trace_id",
     "part": "ingress",
     "from": [
      "app.trace"
     ],
     "how": "copied from traceparent, or new",
     "ex": "\"4bf92f3577b34da6a3ce929d0e0e4736\"",
     "id": "f:message:2"
    }
   ]
  },
  {
   "id": "certificate",
   "label": "Vendor certificate record",
   "event": "hotline.vendor_certificate",
   "fields": [
    {
     "name": "<each records.transform label>",
     "part": "exporters",
     "from": [
      "p.config"
     ],
     "how": "copied from the program and the config",
     "ex": "deployment.environment \"prod\"",
     "id": "f:certificate:0"
    },
    {
     "name": "event",
     "part": "exporters",
     "from": [
      "p.config"
     ],
     "how": "fixed for each kind of message",
     "ex": "\"hotline.vendor_certificate\"",
     "id": "f:certificate:1"
    },
    {
     "name": "hotline.batch.id",
     "part": "ledger",
     "from": [
      "p.ledger"
     ],
     "how": "the record's place in its batch",
     "ex": "\"01936d2f-8a41-7c3e-9b2a-5f0e1d7c4a90\"",
     "id": "f:certificate:2"
    },
    {
     "name": "hotline.batch.index",
     "part": "ledger",
     "from": [
      "p.ledger"
     ],
     "how": "the record's place in its batch",
     "ex": "16",
     "id": "f:certificate:3"
    },
    {
     "name": "hotline.integration.id",
     "part": "ingress",
     "from": [
      "app.auth",
      "p.config"
     ],
     "how": "copied from the call that showed it",
     "ex": "\"checkout\"",
     "id": "f:certificate:4"
    },
    {
     "name": "hotline.record.hash",
     "part": "ledger",
     "from": [
      "p.ledger"
     ],
     "how": "hashed over every other field and the resource",
     "ex": "\"sha256:5c1d…\"",
     "id": "f:certificate:5"
    },
    {
     "name": "hotline.trace.hash",
     "part": "ledger",
     "from": [
      "app.trace"
     ],
     "how": "hashed over no spans: the record has none",
     "ex": "\"sha256:4f53cda18c2baa0c…\"",
     "id": "f:certificate:6"
    },
    {
     "name": "observed_time",
     "part": "ledger",
     "from": [
      "p.clock"
     ],
     "how": "cut to whole microseconds",
     "ex": "\"2026-11-27T14:10:24.012345Z\"",
     "id": "f:certificate:7"
    },
    {
     "name": "service.instance.id",
     "part": "exporters",
     "from": [
      "p.config"
     ],
     "how": "copied from the program and the config",
     "ex": "\"proxy-eu-1\" from records.transform labels, or a random id per run",
     "id": "f:certificate:8"
    },
    {
     "name": "service.name",
     "part": "exporters",
     "from": [
      "p.config"
     ],
     "how": "copied from the program and the config",
     "ex": "\"hotline-proxy\"",
     "id": "f:certificate:9"
    },
    {
     "name": "service.version",
     "part": "exporters",
     "from": [
      "p.config"
     ],
     "how": "copied from the program and the config",
     "ex": "\"0.9.0\"",
     "id": "f:certificate:10"
    },
    {
     "name": "severity",
     "part": "exporters",
     "from": [
      "p.config"
     ],
     "how": "fixed: always INFO",
     "ex": "\"INFO\"",
     "id": "f:certificate:11"
    },
    {
     "name": "span_id",
     "part": "ingress",
     "from": [
      "app.trace"
     ],
     "how": "copied from the call that showed it",
     "ex": "\"00f067aa0ba902b7\"",
     "id": "f:certificate:12"
    },
    {
     "name": "time",
     "part": "ledger",
     "from": [
      "p.clock"
     ],
     "how": "copied: the time of the call that showed it, cut to whole microseconds",
     "ex": "\"2026-11-27T14:10:24.000000Z\"",
     "id": "f:certificate:13"
    },
    {
     "name": "tls.server.certificate_chain",
     "part": "ledger",
     "from": [
      "v.tls"
     ],
     "how": "copied: the certificates as the vendor sent them, base64 of each",
     "ex": "[\"MIID…\", \"MIIB…\"]",
     "id": "f:certificate:14"
    },
    {
     "name": "tls.server.hash.sha256",
     "part": "ledger",
     "from": [
      "v.tls"
     ],
     "how": "hashed: SHA-256 of the vendor's certificate, in capitals",
     "ex": "\"D434EEFC6BA0…\"",
     "id": "f:certificate:15"
    },
    {
     "name": "tls.server.issuer",
     "part": "ledger",
     "from": [
      "v.tls"
     ],
     "how": "copied from the vendor's certificate",
     "ex": "\"CN=DigiCert Global G2 TLS RSA SHA256 2020 CA1,O=DigiCert Inc,C=US\"",
     "id": "f:certificate:16"
    },
    {
     "name": "tls.server.not_after",
     "part": "ledger",
     "from": [
      "v.tls"
     ],
     "how": "copied from the vendor's certificate",
     "ex": "\"2027-03-14T23:59:59Z\"",
     "id": "f:certificate:17"
    },
    {
     "name": "tls.server.subject",
     "part": "ledger",
     "from": [
      "v.tls"
     ],
     "how": "copied from the vendor's certificate",
     "ex": "\"CN=api.stripe.com,O=Stripe\\\\, Inc,L=South San Francisco,ST=California,C=US\"",
     "id": "f:certificate:18"
    },
    {
     "name": "trace_id",
     "part": "ingress",
     "from": [
      "app.trace"
     ],
     "how": "copied from the call that showed it",
     "ex": "\"4bf92f3577b34da6a3ce929d0e0e4736\"",
     "id": "f:certificate:19"
    }
   ]
  },
  {
   "id": "probe",
   "label": "Probe record",
   "event": "hotline.probe",
   "fields": [
    {
     "name": "<each records.transform label>",
     "part": "exporters",
     "from": [
      "p.config"
     ],
     "how": "copied from the program and the config",
     "ex": "deployment.environment \"prod\"",
     "id": "f:probe:10"
    },
    {
     "name": "event",
     "part": "exporters",
     "from": [
      "p.config"
     ],
     "how": "fixed for each kind of message",
     "ex": "\"hotline.probe\"",
     "id": "f:probe:6"
    },
    {
     "name": "hotline.batch.id",
     "part": "ledger",
     "from": [
      "p.ledger"
     ],
     "how": "the record's place in its batch",
     "ex": "\"01936d2f-8a41-7c3e-9b2a-5f0e1d7c4a90\"",
     "id": "f:probe:26"
    },
    {
     "name": "hotline.batch.index",
     "part": "ledger",
     "from": [
      "p.ledger"
     ],
     "how": "the record's place in its batch",
     "ex": "17",
     "id": "f:probe:27"
    },
    {
     "name": "hotline.probe.host_up.answer",
     "part": "probes",
     "from": [
      "v.net",
      "p.clock"
     ],
     "how": "asked of the network",
     "ex": "\"yes\", \"no\" or \"not_checked\"",
     "id": "f:probe:19"
    },
    {
     "name": "hotline.probe.host_up.evidence",
     "part": "probes",
     "from": [
      "v.net",
      "p.clock"
     ],
     "how": "what the probe saw",
     "ex": "[\"SYN sent 3 times, no answer\"]",
     "id": "f:probe:20"
    },
    {
     "name": "hotline.probe.name_resolves.answer",
     "part": "probes",
     "from": [
      "v.net",
      "p.clock"
     ],
     "how": "asked of the network",
     "ex": "\"yes\", \"no\" or \"not_checked\"",
     "id": "f:probe:15"
    },
    {
     "name": "hotline.probe.name_resolves.evidence",
     "part": "probes",
     "from": [
      "v.net",
      "p.clock"
     ],
     "how": "what the probe saw",
     "ex": "[\"SYN sent 3 times, no answer\"]",
     "id": "f:probe:16"
    },
    {
     "name": "hotline.probe.path_reaches_vendor.answer",
     "part": "probes",
     "from": [
      "v.net",
      "p.clock"
     ],
     "how": "asked of the network",
     "ex": "\"yes\", \"no\" or \"not_checked\"",
     "id": "f:probe:17"
    },
    {
     "name": "hotline.probe.path_reaches_vendor.evidence",
     "part": "probes",
     "from": [
      "v.net",
      "p.clock"
     ],
     "how": "what the probe saw",
     "ex": "[\"SYN sent 3 times, no answer\"]",
     "id": "f:probe:18"
    },
    {
     "name": "hotline.probe.port_accepts_us.answer",
     "part": "probes",
     "from": [
      "v.net",
      "p.clock"
     ],
     "how": "asked of the network",
     "ex": "\"yes\", \"no\" or \"not_checked\"",
     "id": "f:probe:21"
    },
    {
     "name": "hotline.probe.port_accepts_us.evidence",
     "part": "probes",
     "from": [
      "v.net",
      "p.clock"
     ],
     "how": "what the probe saw",
     "ex": "[\"SYN sent 3 times, no answer\"]",
     "id": "f:probe:22"
    },
    {
     "name": "hotline.probe.side",
     "part": "probes",
     "from": [
      "v.net",
      "p.clock"
     ],
     "how": "worked out from the answers",
     "ex": "\"vendor\"",
     "id": "f:probe:11"
    },
    {
     "name": "hotline.probe.tls_works.answer",
     "part": "probes",
     "from": [
      "v.net",
      "p.clock"
     ],
     "how": "asked of the network",
     "ex": "\"yes\", \"no\" or \"not_checked\"",
     "id": "f:probe:23"
    },
    {
     "name": "hotline.probe.tls_works.evidence",
     "part": "probes",
     "from": [
      "v.net",
      "p.clock"
     ],
     "how": "what the probe saw",
     "ex": "[\"SYN sent 3 times, no answer\"]",
     "id": "f:probe:24"
    },
    {
     "name": "hotline.probe.verdict",
     "part": "probes",
     "from": [
      "v.net",
      "p.clock"
     ],
     "how": "worked out from the answers",
     "ex": "\"silent_drop_at_vendor\"",
     "id": "f:probe:12"
    },
    {
     "name": "hotline.record.hash",
     "part": "ledger",
     "from": [
      "p.ledger"
     ],
     "how": "hashed over every other field and the resource",
     "ex": "\"sha256:e3b0c44298fc1c14…\"",
     "id": "f:probe:28"
    },
    {
     "name": "hotline.trace.hash",
     "part": "ledger",
     "from": [
      "p.clock",
      "app.trace"
     ],
     "how": "hashed over the spans",
     "ex": "\"sha256:ef2d127de37b942b…\"",
     "id": "f:probe:25"
    },
    {
     "name": "observed_time",
     "part": "ledger",
     "from": [
      "p.clock"
     ],
     "how": "cut to whole microseconds",
     "ex": "\"2026-11-27T14:10:24.012345Z\"",
     "id": "f:probe:1"
    },
    {
     "name": "server.address",
     "part": "probes",
     "from": [
      "v.net",
      "p.clock"
     ],
     "how": "copied from the failed call",
     "ex": "\"api.stripe.com\"",
     "id": "f:probe:13"
    },
    {
     "name": "server.port",
     "part": "probes",
     "from": [
      "v.net",
      "p.clock"
     ],
     "how": "copied from the failed call",
     "ex": "443",
     "id": "f:probe:14"
    },
    {
     "name": "service.instance.id",
     "part": "exporters",
     "from": [
      "p.config"
     ],
     "how": "copied from the program and the config",
     "ex": "\"proxy-eu-1\" from records.transform labels, or a random id per run",
     "id": "f:probe:9"
    },
    {
     "name": "service.name",
     "part": "exporters",
     "from": [
      "p.config"
     ],
     "how": "copied from the program and the config",
     "ex": "\"hotline-proxy\"",
     "id": "f:probe:7"
    },
    {
     "name": "service.version",
     "part": "exporters",
     "from": [
      "p.config"
     ],
     "how": "copied from the program and the config",
     "ex": "\"0.9.0\"",
     "id": "f:probe:8"
    },
    {
     "name": "severity",
     "part": "exporters",
     "from": [
      "v.status",
      "v.net"
     ],
     "how": "worked out from status and error type",
     "ex": "\"INFO\", \"WARN\" or \"ERROR\"",
     "id": "f:probe:5"
    },
    {
     "name": "span_id",
     "part": "ingress",
     "from": [
      "app.trace"
     ],
     "how": "copied from traceparent, or new",
     "ex": "\"00f067aa0ba902b7\"",
     "id": "f:probe:3"
    },
    {
     "name": "time",
     "part": "ledger",
     "from": [
      "p.clock"
     ],
     "how": "cut to whole microseconds",
     "ex": "\"2026-11-27T14:10:24.000000Z\"",
     "id": "f:probe:0"
    },
    {
     "name": "trace_id",
     "part": "ingress",
     "from": [
      "app.trace"
     ],
     "how": "copied from traceparent, or new",
     "ex": "\"4bf92f3577b34da6a3ce929d0e0e4736\"",
     "id": "f:probe:2"
    }
   ]
  },
  {
   "id": "probetrace",
   "label": "Probe trace",
   "event": "spans of one probe",
   "fields": [
    {
     "name": "hotline.probe.answer",
     "part": "probes",
     "from": [
      "v.net",
      "p.clock"
     ],
     "how": "asked of the network (on its span)",
     "ex": "\"no\"",
     "id": "f:probetrace:3"
    },
    {
     "name": "hotline.probe.evidence",
     "part": "probes",
     "from": [
      "v.net",
      "p.clock"
     ],
     "how": "what the probe saw (on its span)",
     "ex": "[\"certificate expired 2026-11-20\"]",
     "id": "f:probetrace:5"
    },
    {
     "name": "hotline.probe.hop.answer",
     "part": "probes",
     "from": [
      "v.net",
      "p.clock"
     ],
     "how": "on the hop span",
     "ex": "\"time_exceeded\"",
     "id": "f:probetrace:9"
    },
    {
     "name": "hotline.probe.hop.from",
     "part": "probes",
     "from": [
      "v.net",
      "p.clock"
     ],
     "how": "on the hop span: the router that answered",
     "ex": "\"62.40.98.1\"",
     "id": "f:probetrace:8"
    },
    {
     "name": "hotline.probe.hop.icmp_code",
     "part": "probes",
     "from": [
      "v.net",
      "p.clock"
     ],
     "how": "on the hop span",
     "ex": "0",
     "id": "f:probetrace:11"
    },
    {
     "name": "hotline.probe.hop.icmp_type",
     "part": "probes",
     "from": [
      "v.net",
      "p.clock"
     ],
     "how": "on the hop span",
     "ex": "11",
     "id": "f:probetrace:10"
    },
    {
     "name": "hotline.probe.hop.ttl",
     "part": "probes",
     "from": [
      "v.net",
      "p.clock"
     ],
     "how": "on the hop span",
     "ex": "7",
     "id": "f:probetrace:7"
    },
    {
     "name": "hotline.probe.points_to",
     "part": "probes",
     "from": [
      "v.net",
      "p.clock"
     ],
     "how": "which side the question points to (on its span)",
     "ex": "\"vendor\"",
     "id": "f:probetrace:4"
    },
    {
     "name": "hotline.probe.question",
     "part": "probes",
     "from": [
      "v.net",
      "p.clock"
     ],
     "how": "copied from the question (on its span)",
     "ex": "\"Does the encryption (TLS) work?\"",
     "id": "f:probetrace:2"
    },
    {
     "name": "network.transport",
     "part": "probes",
     "from": [
      "v.net",
      "p.clock"
     ],
     "how": "on the hop span",
     "ex": "\"udp\"",
     "id": "f:probetrace:12"
    },
    {
     "name": "span: <one per question>",
     "part": "probes",
     "from": [
      "v.net",
      "p.clock"
     ],
     "how": "one span per question asked",
     "ex": "\"name_resolves\", \"path_reaches_vendor\", \"host_up\", \"port_accepts_us\", \"tls_works\"",
     "id": "f:probetrace:1"
    },
    {
     "name": "span: hop",
     "part": "probes",
     "from": [
      "v.net",
      "p.clock"
     ],
     "how": "one span per hop on the route to the vendor",
     "ex": "\"hop\"",
     "id": "f:probetrace:6"
    },
    {
     "name": "span: probe",
     "part": "probes",
     "from": [
      "v.net",
      "p.clock"
     ],
     "how": "timed by the probe",
     "ex": "linked to the failed call span",
     "id": "f:probetrace:0"
    }
   ]
  },
  {
   "id": "batch",
   "label": "Batch record",
   "event": "hotline.ledger.batch",
   "fields": [
    {
     "name": "<each records.transform label>",
     "part": "exporters",
     "from": [
      "p.config"
     ],
     "how": "copied from the program and the config",
     "ex": "deployment.environment \"prod\"",
     "id": "f:batch:7"
    },
    {
     "name": "event",
     "part": "exporters",
     "from": [
      "p.config"
     ],
     "how": "fixed for each kind of message",
     "ex": "\"hotline.ledger.batch\"",
     "id": "f:batch:3"
    },
    {
     "name": "hotline.batch.config",
     "part": "ledger",
     "from": [
      "p.ledger",
      "p.config"
     ],
     "how": "copied",
     "ex": "\"sha256:5e88…\"",
     "id": "f:batch:18"
    },
    {
     "name": "hotline.batch.format",
     "part": "ledger",
     "from": [
      "p.ledger"
     ],
     "how": "tree of record hashes, chained",
     "ex": "\"hotline.batch.v1\"",
     "id": "f:batch:12"
    },
    {
     "name": "hotline.batch.instance",
     "part": "ledger",
     "from": [
      "p.config"
     ],
     "how": "copied from the resource's service.instance.id (hotline#238)",
     "ex": "\"proxy-eu-1\" (the service.instance.id label) or a random id per run",
     "id": "f:batch:16"
    },
    {
     "name": "hotline.batch.integration",
     "part": "ledger",
     "from": [
      "p.ledger",
      "p.config"
     ],
     "how": "copied",
     "ex": "\"checkout\"",
     "id": "f:batch:15"
    },
    {
     "name": "hotline.batch.last",
     "part": "ledger",
     "from": [
      "p.ledger"
     ],
     "how": "tree of record hashes, chained",
     "ex": "true (clean stop only)",
     "id": "f:batch:13"
    },
    {
     "name": "hotline.batch.previous",
     "part": "ledger",
     "from": [
      "p.ledger"
     ],
     "how": "tree of record hashes, chained",
     "ex": "\"sha256:a1b2…\" (not on sequence 0)",
     "id": "f:batch:9"
    },
    {
     "name": "hotline.batch.records",
     "part": "ledger",
     "from": [
      "p.ledger"
     ],
     "how": "tree of record hashes, chained",
     "ex": "512",
     "id": "f:batch:11"
    },
    {
     "name": "hotline.batch.root",
     "part": "ledger",
     "from": [
      "p.ledger"
     ],
     "how": "tree of record hashes, chained",
     "ex": "\"sha256:7d86…\"",
     "id": "f:batch:8"
    },
    {
     "name": "hotline.batch.run_started",
     "part": "ledger",
     "from": [
      "p.clock"
     ],
     "how": "when this run of the proxy started, to the microsecond, on every batch (hotline#238)",
     "ex": "\"2026-11-27T18:20:11.482913Z\"",
     "id": "f:batch:17"
    },
    {
     "name": "hotline.batch.sequence",
     "part": "ledger",
     "from": [
      "p.ledger"
     ],
     "how": "tree of record hashes, chained",
     "ex": "41",
     "id": "f:batch:10"
    },
    {
     "name": "hotline.batch.signature",
     "part": "ledger",
     "from": [
      "p.ledger"
     ],
     "how": "signed with the hourly key",
     "ex": "\"ml-dsa-87:hUvR3Wq…\"",
     "id": "f:batch:24"
    },
    {
     "name": "hotline.batch.version",
     "part": "ledger",
     "from": [
      "p.ledger"
     ],
     "how": "tree of record hashes, chained",
     "ex": "\"0.9.0\"",
     "id": "f:batch:14"
    },
    {
     "name": "observed_time",
     "part": "ledger",
     "from": [
      "p.clock"
     ],
     "how": "cut to whole microseconds",
     "ex": "\"2026-11-27T14:10:24.012345Z\"",
     "id": "f:batch:1"
    },
    {
     "name": "service.instance.id",
     "part": "exporters",
     "from": [
      "p.config"
     ],
     "how": "copied from the program and the config",
     "ex": "\"proxy-eu-1\" from records.transform labels, or a random id per run",
     "id": "f:batch:6"
    },
    {
     "name": "service.name",
     "part": "exporters",
     "from": [
      "p.config"
     ],
     "how": "copied from the program and the config",
     "ex": "\"hotline-proxy\"",
     "id": "f:batch:4"
    },
    {
     "name": "service.version",
     "part": "exporters",
     "from": [
      "p.config"
     ],
     "how": "copied from the program and the config",
     "ex": "\"0.9.0\"",
     "id": "f:batch:5"
    },
    {
     "name": "severity",
     "part": "ledger",
     "from": [
      "p.ledger"
     ],
     "how": "copied: always INFO",
     "ex": "\"INFO\"",
     "id": "f:batch:2"
    },
    {
     "name": "time",
     "part": "ledger",
     "from": [
      "p.clock"
     ],
     "how": "cut to whole microseconds",
     "ex": "\"2026-11-27T14:10:24.000000Z\"",
     "id": "f:batch:0"
    },
    {
     "name": "tls.server.hash.sha256",
     "part": "ledger",
     "from": [
      "p.ledger"
     ],
     "how": "hashed: SHA-256 of the batch certificate, in capitals; points to its batch certificate record",
     "ex": "\"9F2C…41AB\"",
     "id": "f:batch:22"
    }
   ]
  },
  {
   "id": "batchcertificate",
   "label": "Batch certificate record",
   "event": "hotline.batch_certificate",
   "fields": [
    {
     "name": "<each records.transform label>",
     "part": "exporters",
     "from": [
      "p.config"
     ],
     "how": "copied from the program and the config",
     "ex": "deployment.environment \"prod\"",
     "id": "f:batchcertificate:0"
    },
    {
     "name": "event",
     "part": "exporters",
     "from": [
      "p.config"
     ],
     "how": "fixed for each kind of message",
     "ex": "\"hotline.batch_certificate\"",
     "id": "f:batchcertificate:1"
    },
    {
     "name": "observed_time",
     "part": "ledger",
     "from": [
      "p.clock"
     ],
     "how": "cut to whole microseconds",
     "ex": "\"2026-11-27T14:10:24.012345Z\"",
     "id": "f:batchcertificate:2"
    },
    {
     "name": "service.instance.id",
     "part": "exporters",
     "from": [
      "p.config"
     ],
     "how": "copied from the program and the config",
     "ex": "\"proxy-eu-1\" from records.transform labels, or a random id per run",
     "id": "f:batchcertificate:3"
    },
    {
     "name": "service.name",
     "part": "exporters",
     "from": [
      "p.config"
     ],
     "how": "copied from the program and the config",
     "ex": "\"hotline-proxy\"",
     "id": "f:batchcertificate:4"
    },
    {
     "name": "service.version",
     "part": "exporters",
     "from": [
      "p.config"
     ],
     "how": "copied from the program and the config",
     "ex": "\"0.9.0\"",
     "id": "f:batchcertificate:5"
    },
    {
     "name": "severity",
     "part": "ledger",
     "from": [
      "p.ledger"
     ],
     "how": "copied: always INFO",
     "ex": "\"INFO\"",
     "id": "f:batchcertificate:6"
    },
    {
     "name": "time",
     "part": "ledger",
     "from": [
      "p.clock"
     ],
     "how": "the time the hourly key first signed a batch, cut to whole microseconds",
     "ex": "\"2026-11-27T14:10:24.000000Z\"",
     "id": "f:batchcertificate:7"
    },
    {
     "name": "tls.server.certificate_chain",
     "part": "ledger",
     "from": [
      "p.ledger"
     ],
     "how": "copied: the hourly key's certificate, then each authority above it, base64 of each",
     "ex": "[\"MIIc…\"]",
     "id": "f:batchcertificate:8"
    },
    {
     "name": "tls.server.hash.sha256",
     "part": "ledger",
     "from": [
      "p.ledger"
     ],
     "how": "hashed: SHA-256 of the batch certificate, in capitals",
     "ex": "\"9F2C…41AB\"",
     "id": "f:batchcertificate:9"
    },
    {
     "name": "tls.server.issuer",
     "part": "ledger",
     "from": [
      "p.ledger"
     ],
     "how": "copied from the batch certificate",
     "ex": "\"CN=hotline-proxy\" (self-signed; or the authority)",
     "id": "f:batchcertificate:10"
    },
    {
     "name": "tls.server.not_after",
     "part": "ledger",
     "from": [
      "p.ledger"
     ],
     "how": "copied from the batch certificate: the end of the key's hour",
     "ex": "\"2026-11-27T15:10:25Z\"",
     "id": "f:batchcertificate:11"
    },
    {
     "name": "tls.server.subject",
     "part": "ledger",
     "from": [
      "p.ledger"
     ],
     "how": "copied from the batch certificate: the service",
     "ex": "\"CN=hotline-proxy\"",
     "id": "f:batchcertificate:12"
    }
   ]
  },
  {
   "id": "filecontent",
   "label": "File line extras (content: full)",
   "event": "file exporters only, beside the record",
   "fileOnly": true,
   "fields": [
    {
     "id": "f:filecontent:0",
     "name": "hotline.content.hash",
     "ex": "\"sha256:4e07408562bedb8b…\"",
     "part": "build",
     "from": [
      "app.headers",
      "v.headers",
      "app.line"
     ],
     "how": "hashed over the content fields"
    },
    {
     "id": "f:filecontent:1",
     "name": "hotline.content.request.body",
     "ex": "\"email=ana%40example.com&name=Ana\" (base64 in the file)",
     "part": "content",
     "from": [
      "app.body",
      "app.parts"
     ],
     "how": "copied, cut at maxBodySize; in an upload, file names hidden"
    },
    {
     "id": "f:filecontent:2",
     "name": "hotline.content.request.body.hash",
     "ex": "\"sha256:6b86…\" (only when the copy was rewritten)",
     "part": "content",
     "from": [
      "app.parts"
     ],
     "how": "hashed over the rewritten upload copy"
    },
    {
     "id": "f:filecontent:3",
     "name": "hotline.content.request.body.redacted",
     "ex": "true",
     "part": "content",
     "from": [
      "app.parts",
      "p.config"
     ],
     "how": "worked out: upload file names were hidden"
    },
    {
     "id": "f:filecontent:4",
     "name": "hotline.content.request.body.truncated",
     "ex": "true",
     "part": "content",
     "from": [
      "app.body",
      "p.config"
     ],
     "how": "worked out: longer than maxBodySize"
    },
    {
     "id": "f:filecontent:5",
     "name": "hotline.content.request.header.*",
     "ex": "hotline.content.request.header.authorization [\"REDACTED\"]",
     "part": "content",
     "from": [
      "app.headers",
      "p.config"
     ],
     "how": "copied from every request header, secrets REDACTED"
    },
    {
     "id": "f:filecontent:6",
     "name": "hotline.content.response.body",
     "ex": "{\"id\":\"cus_Q2x8\",…} (base64 in the file)",
     "part": "content",
     "from": [
      "v.body"
     ],
     "how": "copied, cut at maxBodySize"
    },
    {
     "id": "f:filecontent:7",
     "name": "hotline.content.response.body.truncated",
     "ex": "true",
     "part": "content",
     "from": [
      "v.body",
      "p.config"
     ],
     "how": "worked out: longer than maxBodySize"
    },
    {
     "id": "f:filecontent:8",
     "name": "hotline.content.response.header.*",
     "ex": "hotline.content.response.header.set-cookie [\"REDACTED\"]",
     "part": "content",
     "from": [
      "v.headers",
      "p.config"
     ],
     "how": "copied from every response header, secrets REDACTED"
    },
    {
     "id": "f:filecontent:9",
     "name": "hotline.content.stream.body.truncated",
     "ex": "true",
     "part": "content",
     "from": [
      "v.items",
      "p.config"
     ],
     "how": "worked out: the stream was longer than maxBodySize"
    },
    {
     "id": "f:filecontent:10",
     "name": "hotline.content.url.full",
     "ex": "\"https://api.stripe.com/v1/customers/cus_Q2x8?expand=sources\"",
     "part": "content",
     "from": [
      "app.line",
      "p.config"
     ],
     "how": "the address as sent, secrets REDACTED"
    }
   ]
  }
 ],
 "contentNote": "content: full adds hotline.content.* fields and the bodies, but only to the file exporters, never to OpenTelemetry, so they are not shown here."
};
