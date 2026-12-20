package registry

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"sort"
	"strconv"
	"strings"
)

// proxyScope is the instrumentation scope of the proxy's own metrics.
// A metric received under another scope comes from a library.
const proxyScope = "hotline-proxy"

var (
	errReceived   = errors.New("the received metrics cannot be read")
	errNotSent    = errors.New("made in the code, but no test received it")
	errNotFound   = errors.New("received from the proxy, but not found in its code")
	errDiffers    = errors.New("the code and what the tests received differ")
	errAttrType   = errors.New("an attribute has two types")
	errNoSections = errors.New("received on no receiver section")
	errListed     = errors.New("received by a test, so it does not belong on the list of untested metrics")
)

// Received is what the proxy's tests received of one metric, over every
// scenario.
type Received struct {
	Name, Kind, Unit, Description, Scope string
	// SentTo are the config sections whose receivers got it: exporters,
	// telemetry or both.
	SentTo []string
	// Points is how many data points arrived, and each attribute's Points
	// how many of them held it.
	Points     int
	Attributes []ReceivedAttribute
	// untested marks a metric of the hand-written list, whose kind, unit
	// and description only the code gives.
	untested bool
}

// ReceivedAttribute is one attribute key a metric's data points held.
type ReceivedAttribute struct {
	Key string `json:"key"`
	// Type is string, int, double or boolean.
	Type   string `json:"type"`
	Points int    `json:"points"`
}

// receivedLine is one line of the file the tests write: one metric of
// one export to one receiver. Its writer is metricLine in
// src/hotline-proxy/internal/proxy/received_metrics_test.go.
type receivedLine struct {
	Name        string              `json:"name"`
	Kind        string              `json:"kind"`
	Unit        string              `json:"unit"`
	Description string              `json:"description"`
	Scope       string              `json:"scope"`
	Section     string              `json:"section"`
	Points      int                 `json:"points"`
	Attributes  []ReceivedAttribute `json:"attributes"`
}

// sharedSection is the section of a receiver that stands in for an
// exporter and the telemetry section at once, so it names neither.
const sharedSection = "shared"

// ReadReceived reads the file the tests write, a line of JSON for each
// metric of each export, and adds up the lines of each metric. Lines that
// disagree on a metric's kind, unit, description or scope, or on an
// attribute's type, are refused.
func ReadReceived(data []byte) ([]Received, error) {
	byName := map[string]*Received{}
	var names []string
	d := json.NewDecoder(bytes.NewReader(data))
	d.DisallowUnknownFields()
	for n := 1; d.More(); n++ {
		var line receivedLine
		if err := d.Decode(&line); err != nil {
			return nil, fmt.Errorf("%w: line %d: %w", errReceived, n, err)
		}
		r := byName[line.Name]
		if r == nil {
			r = &Received{Name: line.Name, Kind: line.Kind, Unit: line.Unit, Description: line.Description, Scope: line.Scope}
			byName[line.Name] = r
			names = append(names, line.Name)
		}
		if err := r.add(line); err != nil {
			return nil, fmt.Errorf("%w: line %d: %w", errReceived, n, err)
		}
	}
	slices.Sort(names)
	out := make([]Received, 0, len(names))
	for _, name := range names {
		out = append(out, *byName[name])
	}
	return out, nil
}

// add counts one line into what was received of its metric.
func (r *Received) add(line receivedLine) error {
	if line.Kind != r.Kind || line.Unit != r.Unit || line.Description != r.Description || line.Scope != r.Scope {
		return fmt.Errorf("%w: %s arrived with two kinds, units, descriptions or scopes", errDiffers, r.Name)
	}
	if line.Section != sharedSection && !slices.Contains(r.SentTo, line.Section) {
		r.SentTo = append(r.SentTo, line.Section)
		slices.Sort(r.SentTo)
	}
	r.Points += line.Points
	for _, a := range line.Attributes {
		i := slices.IndexFunc(r.Attributes, func(b ReceivedAttribute) bool { return b.Key == a.Key })
		switch {
		case i < 0:
			r.Attributes = append(r.Attributes, a)
		case r.Attributes[i].Type != a.Type:
			return fmt.Errorf("%w: %s on %s is %s and %s", errAttrType, a.Key, r.Name, r.Attributes[i].Type, a.Type)
		default:
			r.Attributes[i].Points += a.Points
		}
	}
	return nil
}

// Build writes the registry from the metrics the code makes and those the
// tests received, with the list of untested metrics among them. It fails, naming every problem, when a metric of the code
// was never received, when one received from the proxy is not in its code,
// or when the two disagree on a metric's kind, unit or description. A
// metric received under another scope is a library's, taken as received.
func Build(made []Made, received []Received) ([]byte, error) {
	got := map[string]Received{}
	for _, r := range received {
		if before, twice := got[r.Name]; twice && (before.untested || r.untested) {
			return nil, fmt.Errorf("%w: %s", errListed, r.Name)
		}
		got[r.Name] = r
	}
	var problems []error
	var out []entry
	for _, m := range made {
		r, ok := got[m.Name]
		if !ok {
			problems = append(problems, fmt.Errorf("%w: %s (%s)", errNotSent, m.Name, m.File))
			continue
		}
		delete(got, m.Name)
		if r.untested {
			r.Kind, r.Unit, r.Description = m.Kind, m.Unit, m.Description
		}
		for _, d := range []struct{ what, code, tests string }{
			{"kind", m.Kind, r.Kind}, {"unit", m.Unit, r.Unit}, {"description", m.Description, r.Description},
		} {
			if d.code != d.tests {
				problems = append(problems, fmt.Errorf("%w: %s's %s is %q in the code and %q in the tests", errDiffers, m.Name, d.what, d.code, d.tests))
			}
		}
		out = append(out, entry{Received: r, file: m.File})
	}
	for _, r := range got {
		if r.Scope == proxyScope {
			problems = append(problems, fmt.Errorf("%w: %s", errNotFound, r.Name))
			continue
		}
		out = append(out, entry{Received: r, library: r.Scope})
	}
	attrs, err := attributeTypes(out)
	if err != nil {
		problems = append(problems, err)
	}
	for _, e := range out {
		if len(e.SentTo) == 0 {
			problems = append(problems, fmt.Errorf("%w: %s", errNoSections, e.Name))
		}
	}
	if len(problems) > 0 {
		sort.Slice(problems, func(i, j int) bool { return problems[i].Error() < problems[j].Error() })
		return nil, errors.Join(problems...)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return write(attrs, out), nil
}

// entry is one metric of the registry, and where it comes from: a file of
// the proxy's code, or a library's scope.
type entry struct {
	Received
	file, library string
}

// attributeTypes are the type of every attribute key, which must be the
// same on every metric.
func attributeTypes(entries []entry) (map[string]string, error) {
	types := map[string]string{}
	var problems []string
	for _, e := range entries {
		for _, a := range e.Attributes {
			if before, seen := types[a.Key]; seen && before != a.Type {
				// In a fixed order, as the entries come in any.
				two := []string{before, a.Type}
				slices.Sort(two)
				problems = append(problems, fmt.Sprintf("%s is %s and %s", a.Key, two[0], two[1]))
			}
			types[a.Key] = a.Type
		}
	}
	if len(problems) > 0 {
		slices.Sort(problems)
		return nil, fmt.Errorf("%w: %s", errAttrType, strings.Join(slices.Compact(problems), "; "))
	}
	return types, nil
}

// write is the registry as YAML, in a fixed order, so the file changes
// only when a metric does. Texts are written as JSON strings, which YAML
// reads the same.
func write(attrs map[string]string, entries []entry) []byte {
	var b bytes.Buffer
	b.WriteString("# The metrics the Hotline proxy sends, in OpenTelemetry's registry format\n")
	b.WriteString("# (Weaver's definition/2). Written by `make metrics` from the proxy's code\n")
	b.WriteString("# and what its tests received: do not edit it by hand.\n")
	b.WriteString("file_format: definition/2\nattributes:\n")
	keys := make([]string, 0, len(attrs))
	for k := range attrs {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	for _, k := range keys {
		fmt.Fprintf(&b, "- key: %s\n  type: %s\n  brief: \"\"\n  stability: development\n", k, attrs[k])
	}
	b.WriteString("metrics:\n")
	for _, e := range entries {
		fmt.Fprintf(&b, "- name: %s\n  instrument: %s\n  unit: %s\n  brief: %s\n  stability: development\n",
			e.Name, e.Kind, strconv.Quote(e.Unit), strconv.Quote(e.Description))
		if len(e.Attributes) > 0 {
			b.WriteString("  attributes:\n")
			for _, a := range sortedAttributes(e.Attributes) {
				level := "recommended"
				if a.Points == e.Points {
					level = "required"
				}
				fmt.Fprintf(&b, "  - ref: %s\n    requirement_level: %s\n", a.Key, level)
			}
		}
		b.WriteString("  annotations:\n    hotline:\n")
		sentTo := slices.Sorted(slices.Values(e.SentTo))
		fmt.Fprintf(&b, "      sent_to: [%s]\n", strings.Join(sentTo, ", "))
		if e.library != "" {
			fmt.Fprintf(&b, "      library: %s\n", strconv.Quote(e.library))
		} else {
			fmt.Fprintf(&b, "      code: %s\n", e.file)
		}
	}
	return b.Bytes()
}

func sortedAttributes(in []ReceivedAttribute) []ReceivedAttribute {
	out := slices.Clone(in)
	sort.Slice(out, func(i, j int) bool { return out[i].Key < out[j].Key })
	return out
}
