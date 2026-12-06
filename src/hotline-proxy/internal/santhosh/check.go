package santhosh

import (
	"encoding/base64"
	"errors"
	"fmt"
	"slices"
	"sort"
	"strconv"
	"strings"

	"github.com/santhosh-tekuri/jsonschema/v6"
	"github.com/santhosh-tekuri/jsonschema/v6/kind"

	"hotline-proxy/internal/spec"
	"hotline-proxy/internal/splitter"
)

// types are the types a schema allows, following $ref.
func types(s *jsonschema.Schema) []string {
	for ; s != nil; s = s.Ref {
		if s.Types != nil {
			return s.Types.ToStrings()
		}
	}
	return nil
}

// validate checks a value against a schema and turns what is wrong into
// findings about part, sorted by place. base names the value: a
// parameter's name, or $ for a body.
func validate(s *jsonschema.Schema, notes branchNotes, instance any, part, base string) []spec.Finding {
	return findingsOf(s.Validate(instance), notes, instance, part, base)
}

// findingsOf turns what a check of instance found wrong into findings, as
// validate does.
func findingsOf(err error, notes branchNotes, instance any, part, base string) []spec.Finding {
	var invalid *jsonschema.ValidationError
	if !errors.As(err, &invalid) {
		return nil
	}
	joinPlaces(invalid, nil)
	v := &checkedValue{value: instance, insideJSON: map[string]any{}}
	r := reportedErrors{notes: notes, value: v}
	r.collect(invalid)
	var findings []spec.Finding
	cut := false
	for _, n := range r.noBranch {
		// A choice's discriminator names no branch: the place is the
		// property, and the expected values come from the spec.
		findings = append(findings, spec.Finding{Part: part, Place: v.placeOf(base, n.location), Rule: "discriminator", Expected: strings.Join(n.values, ", ")})
	}
	for _, e := range r.leaves {
		place := v.placeOf(base, e.InstanceLocation)
		switch k := e.ErrorKind.(type) {
		case *kind.Required:
			for _, name := range k.Missing {
				findings = append(findings, spec.Finding{Part: part, Place: place + "." + name, Rule: "required"})
			}
		case *kind.AdditionalProperties:
			for _, name := range k.Properties {
				findings = append(findings, spec.Finding{Part: part, Place: place + "." + name, Rule: "additionalProperties"})
			}
		case *kind.DependentRequired:
			for _, name := range k.Missing {
				findings = append(findings, spec.Finding{Part: part, Place: place + "." + name, Rule: "dependentRequired"})
			}
		case *kind.ContentMediaType:
			// A string that should hold JSON doesn't.
			findings = append(findings, spec.Finding{Part: part, Place: place, Rule: "json"})
		case *kind.ContentEncoding:
			// A string that should be base64 text isn't.
			findings = append(findings, spec.Finding{Part: part, Place: place, Rule: "base64"})
		case *kind.ErrorLimit:
			// The check stopped near mostErrors, so the findings are only
			// the first ones.
			cut = true
		case *kind.InvalidNumberLength, *kind.LargeNumber:
			// A rule needed the value of a number too long to read.
			findings = append(findings, spec.Finding{Part: part, Place: place, Rule: "number_too_long"})
		default:
			findings = append(findings, spec.Finding{Part: part, Place: place, Rule: rule(e.ErrorKind), Expected: expected(e.ErrorKind)})
		}
	}
	sort.SliceStable(findings, func(i, j int) bool { return findings[i].Place < findings[j].Place })
	// Two rules can say the same thing at one place, as a contentEncoding
	// written both on a property and on the schema it names; once is enough.
	seen := map[spec.Finding]bool{}
	findings = slices.DeleteFunc(findings, func(f spec.Finding) bool {
		repeated := seen[f]
		seen[f] = true
		return repeated
	})
	if cut {
		findings = append(findings, spec.Finding{Part: part, Place: base, Rule: spec.RuleErrorsCut})
	}
	return findings
}

// rule names the broken rule by its JSON Schema keyword.
func rule(k jsonschema.ErrorKind) string {
	switch k.(type) {
	case *kind.Not:
		return "not"
	case *kind.FalseSchema:
		return "false"
	}
	path := append([]string{"schema"}, k.KeywordPath()...)
	return path[len(path)-1]
}

// reportedErrors gathers the errors of one failed check that say what is
// wrong, and so become findings.
type reportedErrors struct {
	notes  branchNotes
	value  *checkedValue
	leaves []*jsonschema.ValidationError
	// noBranch are the failed choices whose branch note picks no branch.
	noBranch []noBranchPicked
}

// collect finds the errors that say what is wrong, leaving out those that
// only group others. For anyOf, oneOf and not the error itself is kept:
// the errors of each choice would only confuse. A choice with a branch
// note is the exception: the errors of the branch its value picks are
// kept in its place (Peter, 2026-11-22, Q1).
func (r *reportedErrors) collect(e *jsonschema.ValidationError) {
	switch e.ErrorKind.(type) {
	case *kind.AnyOf, *kind.OneOf:
		branch, noBranch := r.notes.pickedBranch(e, r.value.at(e.InstanceLocation))
		switch {
		case branch != nil:
			r.collect(branch)
		case noBranch != nil:
			r.noBranch = append(r.noBranch, *noBranch)
		default:
			r.leaves = append(r.leaves, e)
		}
		return
	case *kind.Not:
		r.leaves = append(r.leaves, e)
		return
	}
	if len(e.Causes) == 0 {
		r.leaves = append(r.leaves, e)
		return
	}
	for _, cause := range e.Causes {
		r.collect(cause)
	}
}

// checkedValue is the value one check read, with the JSON text inside its
// strings read as it is needed. Each piece of that text is read once per
// check, however many errors lie inside it: read again for every error,
// a large text with many errors cost far more than the check itself
// (F204, Peter, 2026-12-05).
type checkedValue struct {
	value any
	// insideJSON holds the JSON text read so far, by the location of its
	// string, written with %q so no two locations share a key.
	insideJSON map[string]any
}

// placeOf writes where a value sits: $.lines[1].sku in a body, tag[1] or
// filter.status in a parameter.
func (v *checkedValue) placeOf(base string, location []string) string {
	var b strings.Builder
	b.WriteString(base)
	v.walk(location, func(token string, inList bool) {
		if inList {
			b.WriteString("[" + token + "]")
		} else {
			b.WriteString("." + token)
		}
	})
	return b.String()
}

// at is the value at a location.
func (v *checkedValue) at(location []string) any {
	return v.walk(location, func(string, bool) {})
}

// walk follows a location into the value, reading on inside a string
// that holds JSON, and gives the value it ends at. step hears each token
// it follows, and whether it is a place in a list.
//
// A place that goes on past a string is inside the JSON the string holds:
// a string has no places of its own, and the library checks JSON text only
// where a contentSchema says (Peter, 2026-12-06, Q4). So no marker token is
// needed, and a property with any name is an ordinary property (F201).
func (v *checkedValue) walk(location []string, step func(token string, inList bool)) any {
	instance := v.value
	for i, token := range location {
		if text, ok := instance.(string); ok {
			instance = v.readInside(location[:i], text)
		}
		if list, ok := instance.([]any); ok {
			step(token, true)
			// The library names only places that are there; an index past
			// the list still ends the walk rather than the program.
			n, _ := strconv.Atoi(token)
			instance = nil
			if n >= 0 && n < len(list) {
				instance = list[n]
			}
			continue
		}
		step(token, false)
		if m, ok := instance.(map[string]any); ok {
			instance = m[token]
		}
	}
	return instance
}

// readInside reads the JSON text of the string at location, once: as it
// is, or base64 text holding it, as a Kinesis record's Data is.
func (v *checkedValue) readInside(location []string, text string) any {
	key := fmt.Sprintf("%q", location)
	if read, ok := v.insideJSON[key]; ok {
		return read
	}
	read, err := splitter.JSON([]byte(text))
	if err != nil {
		if raw, decodeErr := base64.StdEncoding.DecodeString(text); decodeErr == nil {
			read, _ = splitter.JSON(raw)
		}
	}
	v.insideJSON[key] = read
	return read
}

// joinPlaces gives every error inside a contentSchema its whole place. The
// library checks the JSON a string holds as a value of its own: the
// contentSchema error holds the string's place, and the errors under it
// places inside that JSON. base is the place of the value e's own place
// starts from.
func joinPlaces(e *jsonschema.ValidationError, base []string) {
	if len(base) > 0 {
		e.InstanceLocation = append(slices.Clone(base), e.InstanceLocation...)
	}
	if _, isContent := e.ErrorKind.(*kind.ContentSchema); isContent {
		base = e.InstanceLocation
	}
	for _, cause := range e.Causes {
		joinPlaces(cause, base)
	}
}

// expected is what the spec asks for, taken from the schema, never from
// the value.
func expected(k jsonschema.ErrorKind) string {
	switch k := k.(type) {
	case *kind.Type:
		return strings.Join(k.Want, " or ")
	case *kind.Format:
		return k.Want
	case *kind.Enum:
		want := make([]string, len(k.Want))
		for i, w := range k.Want {
			want[i] = fmt.Sprint(w)
		}
		return strings.Join(want, ", ")
	case *kind.Const:
		return fmt.Sprint(k.Want)
	case *kind.Pattern:
		return k.Want
	case *kind.Minimum:
		return k.Want.RatString()
	case *kind.Maximum:
		return k.Want.RatString()
	case *kind.ExclusiveMinimum:
		return k.Want.RatString()
	case *kind.ExclusiveMaximum:
		return k.Want.RatString()
	case *kind.MultipleOf:
		return k.Want.RatString()
	case *kind.MinLength:
		return strconv.Itoa(k.Want)
	case *kind.MaxLength:
		return strconv.Itoa(k.Want)
	case *kind.MinItems:
		return strconv.Itoa(k.Want)
	case *kind.MaxItems:
		return strconv.Itoa(k.Want)
	case *kind.MinProperties:
		return strconv.Itoa(k.Want)
	case *kind.MaxProperties:
		return strconv.Itoa(k.Want)
	}
	return ""
}
