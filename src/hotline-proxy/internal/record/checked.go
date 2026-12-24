package record

import (
	"slices"
	"time"

	"go.opentelemetry.io/otel/attribute"

	"hotline-spec/spec"
)

// recordedPrefix starts the name of every field copied because the spec
// marks it x-hotline-record, so a copied value never mixes with what the
// proxy measures itself (Peter, 2026-11-27). The mark rpc.method is
// recorded as hotline.recorded.rpc.method. The spec package refuses mark
// names the proxy writes itself (ownStarts and ownExact), so the name with
// this prefix taken off never clashes with one of the proxy's own.
const recordedPrefix = "hotline.recorded."

// checked is what the checks found, as the record holds it, with the
// status: valid, invalid, or skipped when nothing was found but part of
// the check did not run (Peter, 2026-10-31). most is how many findings of
// one side the record lists, specChecks.maxRecordedErrors.
func checked(attrs []attribute.KeyValue, found spec.Checked, ran bool, most int) []attribute.KeyValue {
	for _, f := range found.Copied {
		name := recordedPrefix + f.Name
		switch v := f.Value.(type) {
		case string:
			attrs = append(attrs, attribute.String(name, v))
		case bool:
			attrs = append(attrs, attribute.Bool(name, v))
		case int64:
			attrs = append(attrs, attribute.Int64(name, v))
		case float64:
			attrs = append(attrs, attribute.Float64(name, v))
		}
	}
	status := "valid"
	if found.Skipped != "" {
		attrs = append(attrs, attribute.String("hotline.schema.skipped", found.Skipped))
		status = "skipped"
	}
	if len(found.Request) > 0 || len(found.Response) > 0 {
		status = "invalid"
	}

	// A fixed pair, not a map built for every call.
	sides := [2]struct {
		name     string
		findings []spec.Finding
	}{{"request", found.Request}, {"response", found.Response}}
	for _, one := range sides {
		side, findings := one.name, one.findings
		if len(findings) == 0 {
			continue
		}
		key := "hotline.schema." + side + ".errors"
		findings, cut := withoutCut(findings)
		if cut {
			attrs = append(attrs, attribute.Bool(key+"_cut", true))
		}
		if len(findings) > most || cut {
			attrs = append(attrs, attribute.Int(key+"_total", len(findings)))
			findings = findings[:min(len(findings), most)]
		}
		values := make([]attribute.Value, len(findings))
		for i, r := range findings {
			entry := []attribute.KeyValue{attribute.String("part", r.Part), attribute.String("rule", r.Rule)}
			if r.Place != "" {
				entry = append(entry, attribute.String("place", r.Place))
			}
			if r.Expected != "" {
				entry = append(entry, attribute.String("expected", r.Expected))
			}
			values[i] = attribute.MapValue(entry...)
		}
		attrs = append(attrs, attribute.Slice(key, values...))
	}
	if !ran {
		// No part was checked, so the call is neither valid nor invalid.
		return attrs
	}
	return append(attrs, attribute.String("hotline.schema.status", status))
}

// withoutCut takes out the findings that say a check stopped collecting
// mistakes near its limit, and says whether there were any: the total is
// then cut, and the record says so in errors_cut (Peter, 2026-12-05, PR 2
// Q3). The findings are copied only when one is taken out.
func withoutCut(findings []spec.Finding) ([]spec.Finding, bool) {
	if !slices.ContainsFunc(findings, isCut) {
		return findings, false
	}
	return slices.DeleteFunc(slices.Clone(findings), isCut), true
}

func isCut(f spec.Finding) bool { return f.Rule == spec.RuleErrorsCut }

// filesAttr lists the file parts of a multipart request body: each one's
// name in the form, size, content type and file name, which is REDACTED
// unless the spec marks it x-hotline-redact false (Peter, 2026-11-24, M4,
// Q4 and Q5). The file itself is never read.
func filesAttr(files []spec.RecordedFile) attribute.KeyValue {
	values := make([]attribute.Value, len(files))
	for i, f := range files {
		values[i] = attribute.MapValue(
			attribute.String("name", f.Name),
			attribute.Int64("size", f.Size),
			attribute.String("content_type", f.ContentType),
			attribute.String("file_name", f.FileName),
		)
	}
	return attribute.Slice("hotline.request.files", values...)
}

// micros is the time from one moment to the next in whole microseconds,
// from their wall clock readings, which the trace's spans carry. So a
// record's hotline.timing.total_us is exactly its call span's length.
// end.Sub(start) would use the monotonic readings instead, which differ
// from the wall clock's by a few nanoseconds, and so by a whole
// microsecond in about one call in 150.
//
// Both times are cut to whole microseconds first, as the ledger cuts every
// span time before it is hashed and sent, so the length matches the span
// as sent (2026-11-25).
func micros(from, to time.Time) int64 {
	return to.UnixMicro() - from.UnixMicro()
}

// withIntegration adds the integration a record is of, and says so when nobody
// could confirm it.
func withIntegration(attrs []attribute.KeyValue, id string, unconfirmed bool) []attribute.KeyValue {
	attrs = append(attrs, attribute.String("hotline.integration.id", orNotPassed(id)))
	if unconfirmed {
		attrs = append(attrs, attribute.Bool("hotline.integration.confirmed", false))
	}
	return attrs
}

// orNotPassed is the app's id for the call, or not-passed when it sent none.
func orNotPassed(id string) string {
	if id == "" {
		return "not-passed"
	}
	return id
}
