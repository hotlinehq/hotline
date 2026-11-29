// Command build remakes the views of lineage.json, the one place the
// lineage is written down:
//
//   - lineage.html, the interactive page, with the data inside it so it
//     opens from disk with no server;
//   - fields.md, one table per message, which GitHub shows;
//   - openlineage.json, the same as an OpenLineage run event with the
//     column lineage facet, for lineage tools.
//
// Run it from docs/architecture/data/tool after changing lineage.json:
//
//	GOWORK=off go run ./build
package main

import (
	"bytes"
	"crypto/sha1"
	"encoding/json"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"strings"
)

type lineage struct {
	Commit   string    `json:"commit"`
	Groups   []string  `json:"groups"`
	Sources  []source  `json:"sources"`
	Parts    []part    `json:"parts"`
	Messages []message `json:"messages"`
}

type source struct{ ID, Group, Label string }

type part struct{ ID, Label, File string }

type message struct {
	ID       string  `json:"id"`
	Label    string  `json:"label"`
	Event    string  `json:"event"`
	FileOnly bool    `json:"fileOnly"`
	Fields   []field `json:"fields"`
}

type field struct {
	Name string   `json:"name"`
	Ex   string   `json:"ex"`
	Part string   `json:"part"`
	From []string `json:"from"`
	How  string   `json:"how"`
}

func main() {
	dir := ".."
	if len(os.Args) > 1 {
		dir = os.Args[1]
	}
	raw, err := os.ReadFile(filepath.Join(dir, "lineage.json"))
	if err != nil {
		log.Fatal(err)
	}
	var d lineage
	if err := json.Unmarshal(raw, &d); err != nil {
		log.Fatal(err)
	}
	write(filepath.Join(dir, "lineage.html"), page(filepath.Join(dir, "lineage.html"), raw))
	write(filepath.Join(dir, "fields.md"), []byte(tables(d)))
	event, err := json.MarshalIndent(openLineage(d), "", " ")
	if err != nil {
		log.Fatal(err)
	}
	write(filepath.Join(dir, "openlineage.json"), append(event, '\n'))
}

func write(path string, b []byte) {
	if err := os.WriteFile(path, b, 0o644); err != nil {
		log.Fatal(err)
	}
}

// page puts the data into the page's data script, in place of what was there.
func page(path string, raw []byte) []byte {
	html, err := os.ReadFile(path)
	if err != nil {
		log.Fatal(err)
	}
	const tag = `<script id="data" type="application/json">`
	start := bytes.Index(html, []byte(tag))
	if start < 0 {
		log.Fatalf("%s has no data script", path)
	}
	start += len(tag)
	end := start + bytes.Index(html[start:], []byte("</script>"))
	var data bytes.Buffer
	if err := json.Compact(&data, raw); err != nil {
		log.Fatal(err)
	}
	// "</" inside the data would end the script early.
	safe := bytes.ReplaceAll(data.Bytes(), []byte("</"), []byte(`<\/`))
	out := append([]byte{}, html[:start]...)
	out = append(out, safe...)
	return append(out, html[end:]...)
}

func tables(d lineage) string {
	parts := map[string]part{}
	for _, p := range d.Parts {
		parts[p.ID] = p
	}
	sources := map[string]source{}
	for _, s := range d.Sources {
		sources[s.ID] = s
	}
	cell := func(s string) string { return strings.ReplaceAll(strings.ReplaceAll(s, "|", `\|`), "\n", " ") }
	var b strings.Builder
	fmt.Fprintf(&b, "# Every field the proxy sends, and where it comes from\n\n")
	fmt.Fprintf(&b, "Made by `tool/build` from [lineage.json](lineage.json); do not edit by hand. Read from the code at commit `%s`.\n", d.Commit)
	b.WriteString("The interactive version, where a click on a field lights up its path: [lineage.html](lineage.html), opened from a clone.\n\n")
	b.WriteString("For each field: an example value, the part of the proxy that writes it (file and function), and the data it comes from. Examples are made up but follow the formats in [otel-export.md](../../otel-export.md) and [proxy-ledger.md](../../proxy-ledger.md).\n\n")
	links := make([]string, len(d.Messages))
	for i, m := range d.Messages {
		links[i] = fmt.Sprintf("[%s](#%s)", m.Label, m.ID)
	}
	fmt.Fprintf(&b, "Messages: %s\n", strings.Join(links, ", "))
	for _, m := range d.Messages {
		fmt.Fprintf(&b, "\n<a id=\"%s\"></a>\n## %s\n\nEvent: `%s`. %d fields.\n\n", m.ID, m.Label, m.Event, len(m.Fields))
		b.WriteString("| Field | Example | Made by | Comes from | How |\n|---|---|---|---|---|\n")
		for _, f := range m.Fields {
			p := parts[f.Part]
			from := make([]string, len(f.From))
			for i, s := range f.From {
				from[i] = sources[s].Label
			}
			fmt.Fprintf(&b, "| `%s` | `%s` | %s (`%s`) | %s | %s |\n",
				cell(f.Name), cell(f.Ex), cell(p.Label), cell(p.File), cell(strings.Join(from, ", ")), cell(f.How))
		}
	}
	return b.String()
}

const namespace = "hotline-proxy"

// openLineage is one run event: the source groups are its input datasets,
// the OpenTelemetry messages its outputs, and each field lists the inputs
// it is made from.
func openLineage(d lineage) map[string]any {
	group := map[string]string{}
	for _, s := range d.Sources {
		group[s.ID] = s.Group
	}
	parts := map[string]part{}
	for _, p := range d.Parts {
		parts[p.ID] = p
	}
	var inputs []any
	for _, g := range d.Groups {
		var fields []any
		for _, s := range d.Sources {
			if s.Group == g {
				fields = append(fields, map[string]string{"name": s.ID, "description": s.Label})
			}
		}
		inputs = append(inputs, map[string]any{"namespace": namespace, "name": g, "facets": map[string]any{"schema": map[string]any{
			"_producer": namespace, "_schemaURL": "https://openlineage.io/spec/facets/1-1-1/SchemaDatasetFacet.json", "fields": fields}}})
	}
	var outputs []any
	for _, m := range d.Messages {
		if m.FileOnly {
			continue
		}
		fields := map[string]any{}
		for _, f := range m.Fields {
			p := parts[f.Part]
			kind := "INDIRECT"
			if strings.HasPrefix(f.How, "copied") {
				kind = "DIRECT"
			}
			var in []any
			for _, s := range f.From {
				in = append(in, map[string]any{"namespace": namespace, "name": group[s], "field": s,
					"transformations": []any{map[string]string{"type": kind, "description": f.How + " (" + p.Label + ", " + p.File + ")"}}})
			}
			fields[f.Name] = map[string]any{"inputFields": in}
		}
		outputs = append(outputs, map[string]any{"namespace": namespace, "name": m.Label + " (" + m.Event + ")", "facets": map[string]any{
			"columnLineage": map[string]any{"_producer": namespace, "_schemaURL": "https://openlineage.io/spec/facets/1-2-0/ColumnLineageDatasetFacet.json", "fields": fields}}})
	}
	return map[string]any{
		"eventType": "COMPLETE", "eventTime": "2026-11-27T00:00:00Z", "producer": namespace,
		"schemaURL": "https://openlineage.io/spec/2-0-2/OpenLineage.json#/$defs/RunEvent",
		"run":       map[string]string{"runId": runID(namespace + d.Commit)},
		"job":       map[string]string{"namespace": namespace, "name": namespace + "@" + d.Commit},
		"inputs":    inputs, "outputs": outputs,
	}
}

// runID is a name-based UUID (version 5, URL namespace), so the same commit
// always gives the same run id.
func runID(name string) string {
	ns := []byte{0x6b, 0xa7, 0xb8, 0x11, 0x9d, 0xad, 0x11, 0xd1, 0x80, 0xb4, 0x00, 0xc0, 0x4f, 0xd4, 0x30, 0xc8}
	h := sha1.Sum(append(ns, name...))
	u := h[:16]
	u[6] = u[6]&0x0f | 0x50
	u[8] = u[8]&0x3f | 0x80
	return fmt.Sprintf("%x-%x-%x-%x-%x", u[0:4], u[4:6], u[6:8], u[8:10], u[10:16])
}
