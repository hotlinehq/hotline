# SQS example decisions (Peter, 2026-10-30)

Full wording in [docs/proxy-sqs-example.md](../proxy-sqs-example.md).

1. The example: a shop asks for an invoice PDF by putting a job on SQS; a worker renders it. Job fields: `schemaVersion`, `eventId` (not job ID), `orderId`, `templateId`, `language`, `requestedAt`, optional `sendTo`.
2. Three integrations will each have their own queue and message schema on one shared SQS spec, through one overlay per queue that pins `QueueUrl` and adds the message schema. Overlays live with tests and examples, never in `specs/`. The invoices overlay and its proxy config are test data, together in `src/hotline-proxy/testdata/aws/` (Peter, 2026-10-30); the end-to-end test runs that config with only its addresses changed.
3. Stable vendor specs live in `specs/<vendor>/<api>/<version>.openapi.yaml`; the SQS one is generated from AWS's Smithy model, and a test keeps it in step.
4. Tests use a fake SQS, never real AWS; running against AWS is a manual step in the example's README.
5. Other AWS services (S3, DynamoDB) come later.
6. A binary field's length is checked as the length of its base64 text: `tools/aws-openapi` turns Smithy's length in bytes into 4 characters for every 3 bytes, rounded up (Peter, 2026-12-06). Copying the byte count refused valid values near the limit: a 4,627-byte ML-DSA-87 signature is 6,172 characters, above KMS's 6,144. Chosen over raising the limit in one overlay, which left the other 6 binary fields too strict. A value up to 2 bytes over the limit has the same base64 length and passes; counting exact bytes would need the proxy to read `maxLength` against the standard (Peter, 2026-12-06: specs follow the model, the proxy follows JSON Schema).

## Tripwires (2026-11-25)

- Confirmation: a test in `tools/aws-openapi/smithy/convert_test.go` makes the committed SQS spec from the committed SQS model and fails when they differ.
- Revisit if the fake SQS answers differently from real AWS in a way a test missed.
