package lineage

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"strings"
)

// The OpenLineage version the output follows (Peter, 2026-12-15, Q2): one
// run event, the inputs as one dataset per input group, the messages as
// one dataset each, and the column lineage facet saying, for every field,
// which inputs it comes from.
const (
	runEventSchema    = "https://openlineage.io/spec/2-0-2/OpenLineage.json#/$defs/RunEvent"
	schemaFacetSchema = "https://openlineage.io/spec/facets/1-1-1/SchemaDatasetFacet.json#/$defs/SchemaDatasetFacet"
	columnFacetSchema = "https://openlineage.io/spec/facets/1-2-0/ColumnLineageDatasetFacet.json#/$defs/ColumnLineageDatasetFacet"
	producer          = "https://github.com/hotlinehq/hotline/tree/main/tools/go-lineage"
	// eventTime is fixed, so the file changes only when the lineage does.
	eventTime = "1970-01-01T00:00:00Z"
)

// OpenLineage writes the messages as one OpenLineage run event of the
// job named job, in namespace. The groups give the input datasets, in
// order.
func OpenLineage(namespace, job string, groups []string, messages []Message) ([]byte, error) {
	outputs := make([]dataset, 0, len(messages))
	for _, m := range messages {
		outputs = append(outputs, output(namespace, m))
	}
	body, err := json.Marshal(outputs)
	if err != nil {
		return nil, fmt.Errorf("writing OpenLineage: %w", err)
	}
	// A map, as the spec's names such as schemaURL are not in the camel
	// case Go's JSON names here keep to; JSON writes its keys sorted.
	ev := map[string]any{
		"eventType": "COMPLETE", "eventTime": eventTime, "producer": producer, "schemaURL": runEventSchema,
		"run":     run{RunID: runID(body)},
		"job":     jobRef{Namespace: namespace, Name: job},
		"inputs":  inputs(namespace, groups, messages),
		"outputs": outputs,
	}
	out, err := json.MarshalIndent(ev, "", " ")
	if err != nil {
		return nil, fmt.Errorf("writing OpenLineage: %w", err)
	}
	return append(out, '\n'), nil
}

type run struct {
	RunID string `json:"runId"`
}

type jobRef struct {
	Namespace string `json:"namespace"`
	Name      string `json:"name"`
}

// dataset is an input or output dataset. Its facets are maps, as the
// spec names their common fields _producer and _schemaURL.
type dataset struct {
	Namespace string         `json:"namespace"`
	Name      string         `json:"name"`
	Facets    map[string]any `json:"facets"`
}

// schemaField is one field of a dataset: its name, and for a message's
// field its Go type and an example, as the description.
type schemaField struct {
	Name        string `json:"name"`
	Type        string `json:"type,omitempty"`
	Description string `json:"description,omitempty"`
}

// facet starts a facet with the fields every facet has.
func facet(schemaURL string, fields any) map[string]any {
	return map[string]any{"_producer": producer, "_schemaURL": schemaURL, "fields": fields}
}

type columnField struct {
	InputFields []inputField `json:"inputFields"`
}

type inputField struct {
	Namespace       string           `json:"namespace"`
	Name            string           `json:"name"`
	Field           string           `json:"field"`
	Transformations []transformation `json:"transformations"`
}

// transformation says where the code sets the field, in its description.
type transformation struct {
	Type        string `json:"type"`
	Description string `json:"description"`
}

func inputs(namespace string, groups []string, messages []Message) []dataset {
	used := map[string]map[string]bool{}
	for _, m := range messages {
		for _, f := range m.Fields {
			for _, s := range f.From {
				if used[s.Group] == nil {
					used[s.Group] = map[string]bool{}
				}
				used[s.Group][s.Name] = true
			}
		}
	}
	out := []dataset{}
	for _, g := range groups {
		if used[g] == nil {
			continue
		}
		names := sorted(used[g])
		fields := make([]schemaField, len(names))
		for i, n := range names {
			fields[i] = schemaField{Name: n}
		}
		d := dataset{Namespace: namespace, Name: g, Facets: map[string]any{"schema": facet(schemaFacetSchema, fields)}}
		out = append(out, d)
	}
	return out
}

func output(namespace string, m Message) dataset {
	fields := make([]schemaField, 0, len(m.Fields))
	columns := map[string]columnField{}
	for _, f := range m.Fields {
		field := schemaField{Name: f.Name, Type: f.Type}
		switch {
		case len(f.Values) > 0:
			field.Description = "one of " + strings.Join(f.Values, ", ")
		case f.Example != "":
			field.Description = "for example " + f.Example
		}
		fields = append(fields, field)
		ins := []inputField{}
		for _, s := range f.From {
			ins = append(ins, inputField{
				Namespace: namespace, Name: s.Group, Field: s.Name,
				Transformations: []transformation{{Type: "DIRECT", Description: setInWords(f.SetIn)}},
			})
		}
		columns[f.Name] = columnField{InputFields: ins}
	}
	return dataset{Namespace: namespace, Name: m.Name, Facets: map[string]any{
		"schema": facet(schemaFacetSchema, fields), "columnLineage": facet(columnFacetSchema, columns),
	}}
}

func setInWords(places []string) string {
	return "set in " + strings.Join(places, ", ")
}

// runID is a UUID made from the content, so the same lineage always gets
// the same run.
func runID(content []byte) string {
	h := sha256.Sum256(content)
	h[6] = h[6]&0x0f | 0x50 // version 5: made from a name
	h[8] = h[8]&0x3f | 0x80
	return fmt.Sprintf("%x-%x-%x-%x-%x", h[0:4], h[4:6], h[6:8], h[8:10], h[10:16])
}
