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
	ev := runEvent{
		EventType: "COMPLETE", EventTime: eventTime, Producer: producer, SchemaURL: runEventSchema,
		Job:     jobRef{Namespace: namespace, Name: job},
		Inputs:  inputs(namespace, groups, messages),
		Outputs: make([]dataset, 0, len(messages)),
	}
	for _, m := range messages {
		ev.Outputs = append(ev.Outputs, output(namespace, m))
	}
	body, err := json.Marshal(ev.Outputs)
	if err != nil {
		return nil, fmt.Errorf("writing OpenLineage: %w", err)
	}
	ev.Run.RunID = runID(body)
	out, err := json.MarshalIndent(ev, "", " ")
	if err != nil {
		return nil, fmt.Errorf("writing OpenLineage: %w", err)
	}
	return append(out, '\n'), nil
}

type runEvent struct {
	EventType string    `json:"eventType"`
	EventTime string    `json:"eventTime"`
	Producer  string    `json:"producer"`
	SchemaURL string    `json:"schemaURL"` //nolint:tagliatelle // the name the OpenLineage spec gives
	Run       run       `json:"run"`
	Job       jobRef    `json:"job"`
	Inputs    []dataset `json:"inputs"`
	Outputs   []dataset `json:"outputs"`
}

type run struct {
	RunID string `json:"runId"`
}

type jobRef struct {
	Namespace string `json:"namespace"`
	Name      string `json:"name"`
}

type dataset struct {
	Namespace string `json:"namespace"`
	Name      string `json:"name"`
	Facets    facets `json:"facets"`
}

type facets struct {
	Schema        schemaFacet  `json:"schema"`
	ColumnLineage *columnFacet `json:"columnLineage,omitempty"`
}

type schemaFacet struct {
	Producer  string        `json:"_producer"`  //nolint:tagliatelle // the name the OpenLineage spec gives
	SchemaURL string        `json:"_schemaURL"` //nolint:tagliatelle // the name the OpenLineage spec gives
	Fields    []schemaField `json:"fields"`
}

type schemaField struct {
	Name string `json:"name"`
}

type columnFacet struct {
	Producer  string                 `json:"_producer"`  //nolint:tagliatelle // the name the OpenLineage spec gives
	SchemaURL string                 `json:"_schemaURL"` //nolint:tagliatelle // the name the OpenLineage spec gives
	Fields    map[string]columnField `json:"fields"`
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
		d := dataset{Namespace: namespace, Name: g, Facets: facets{Schema: schema(sorted(used[g]))}}
		out = append(out, d)
	}
	return out
}

func output(namespace string, m Message) dataset {
	names := make([]string, 0, len(m.Fields))
	column := &columnFacet{Producer: producer, SchemaURL: columnFacetSchema, Fields: map[string]columnField{}}
	for _, f := range m.Fields {
		names = append(names, f.Name)
		ins := []inputField{}
		for _, s := range f.From {
			ins = append(ins, inputField{
				Namespace: namespace, Name: s.Group, Field: s.Name,
				Transformations: []transformation{{Type: "DIRECT", Description: setInWords(f.SetIn)}},
			})
		}
		column.Fields[f.Name] = columnField{InputFields: ins}
	}
	return dataset{Namespace: namespace, Name: m.Name, Facets: facets{Schema: schema(names), ColumnLineage: column}}
}

func schema(names []string) schemaFacet {
	fields := make([]schemaField, len(names))
	for i, n := range names {
		fields[i] = schemaField{Name: n}
	}
	return schemaFacet{Producer: producer, SchemaURL: schemaFacetSchema, Fields: fields}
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
