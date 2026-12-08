# Own OTLP encoder for records and spans (Peter, 2026-11-07 and 2026-11-08)

Scope, spike and numbers: [docs/otlp-encoder-scope.md](../otlp-encoder-scope.md). How it is sent: [docs/proxy-otlp-protocols.md](../proxy-otlp-protocols.md), points 10 to 16.

1. The call record and the call's spans are written as standard OTLP protobuf by the proxy itself, once for every exporter. The OpenTelemetry log and trace exporters are gone.
2. The counter `hotline.requests` and the proxy's own numbers stay on the OpenTelemetry metrics library. *`hotline.requests` was removed on 2026-11-21; only the proxy's own numbers use the metrics library now ([proxy-telemetry.md](proxy-telemetry.md), "No metrics to exporters").*
3. The bar was at least 15% less proxy processor time on the small call at 5000 a second, and no worse on large calls. The spike met it.
4. gzip at its fastest level. `klauspost/compress` saved too little to add a module.
5. Traces stay; they are not made optional.
6. The old path is replaced outright, with no hidden switch.
7. `h2c: true` per exporter, for a plain `http://` endpoint only; HTTP/2 over TLS needs no setting.
8. Only the call span's parent, the app's span, is marked remote.
9. One pull request for the encoder, the sender, `h2c` and the removal of gRPC.
10. No gRPC: the proxy sends only over HTTP, for records, spans and counts. The `protocol` setting is gone, endpoints must be `http://` or `https://` URLs, and old configs get no special handling: a leftover `protocol` is warned about and ignored. grpc-go left the program and go.mod on 2026-12-08: OpenTelemetry 1.48's metrics HTTP exporter no longer imports it, and the tests use the gRPC-free `go.opentelemetry.io/proto/slim/otlp` types. Revisit if a new dependency brings `google.golang.org/grpc` back into `go list -deps ./cmd`.
11. Every text of a record and its trace is valid UTF-8 (found by fuzzing, 2026-11-18). OTLP text must be UTF-8, and a collector refuses a whole send that holds anything else, so a vendor header with one stray byte lost every record in the send. Before the ledger hashes a record, each byte that is not UTF-8 becomes the replacement character, `U+FFFD`, so the hash, the file lines and the OTLP send all hold the same text.

## Tripwires (2026-11-25)

- Confirmation: no code in `src/hotline-proxy` imports `google.golang.org/grpc`.
- Revisit if the OpenTelemetry Go log and trace exporters reach the same processor time on the small call, or a customer's collector takes only gRPC.
