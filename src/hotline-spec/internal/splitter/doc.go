// Package splitter turns the text of a call into the Go data a JSON Schema
// checks: a JSON, XML or form body, and the values of path, query, header
// and cookie parameters, as OpenAPI writes them. It knows nothing of JSON
// Schema: what a value must be is the schema engine's to decide (Peter,
// 2026-12-06, Q2).
package splitter

// maxDepth is how deep a body is read: the names in one form field, or
// the open elements in XML. Reading goes one level deeper in memory for
// each, so without a limit a 2 MB body nested very deep took some 300 MB
// (security scan, 2026-11-18). Real bodies stay far below it.
const maxDepth = 64
