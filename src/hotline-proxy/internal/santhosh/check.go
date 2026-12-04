package santhosh

import (
	"encoding/json"
	"errors"
	"fmt"
	"math/big"
	"slices"
	"sort"
	"strconv"
	"strings"

	"github.com/santhosh-tekuri/jsonschema/v6"
	"github.com/santhosh-tekuri/jsonschema/v6/kind"

	"hotline-proxy/internal/spec"
)

func scalar(text string, want []string) any {
	switch {
	case slices.Contains(want, "integer") && isInteger(text),
		slices.Contains(want, "number") && isNumber(text):
		return json.Number(text)
	case slices.Contains(want, "boolean") && (text == "true" || text == "false"):
		return text == "true"
	}
	return text
}

func isInteger(text string) bool {
	_, ok := new(big.Int).SetString(text, 10)
	return ok
}

func isNumber(text string) bool {
	_, err := strconv.ParseFloat(text, 64)
	return err == nil
}

// coerce turns text from a query, header, cookie or form into the number
// or true/false the schema wants, so the schema can check it.
func coerce(v any, s *jsonschema.Schema) any {
	if s == nil {
		return v
	}
	for s.Ref != nil && s.Types == nil && s.Properties == nil && s.Items2020 == nil {
		s = s.Ref
	}
	switch x := v.(type) {
	case string:
		return scalar(x, types(s))
	case []any:
		for i := range x {
			item := s.Items2020
			if i < len(s.PrefixItems) {
				item = s.PrefixItems[i]
			}
			x[i] = coerce(x[i], item)
		}
	case map[string]any:
		for key := range x {
			prop := s.Properties[key]
			if extra, ok := s.AdditionalProperties.(*jsonschema.Schema); ok && prop == nil {
				prop = extra
			}
			x[key] = coerce(x[key], prop)
		}
	}
	return v
}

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
	var invalid *jsonschema.ValidationError
	if !errors.As(s.Validate(instance), &invalid) {
		return nil
	}
	r := reportedErrors{notes: notes, instance: instance}
	r.collect(invalid)
	var findings []spec.Finding
	for _, n := range r.noBranch {
		// A choice's discriminator names no branch: the place is the
		// property, and the expected values come from the spec.
		findings = append(findings, spec.Finding{Part: part, Place: placeOf(base, instance, n.location), Rule: "discriminator", Expected: strings.Join(n.values, ", ")})
	}
	for _, e := range r.leaves {
		place := placeOf(base, instance, e.InstanceLocation)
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
		default:
			findings = append(findings, spec.Finding{Part: part, Place: place, Rule: rule(e.ErrorKind), Expected: expected(e.ErrorKind)})
		}
	}
	sort.SliceStable(findings, func(i, j int) bool { return findings[i].Place < findings[j].Place })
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
	notes    branchNotes
	instance any
	leaves   []*jsonschema.ValidationError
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
		branch, noBranch := r.notes.pickedBranch(e, valueAt(r.instance, e.InstanceLocation))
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

// placeOf writes where a value sits: $.lines[1].sku in a body, tag[1] or
// filter.status in a parameter.
func placeOf(base string, instance any, location []string) string {
	var b strings.Builder
	b.WriteString(base)
	walk(instance, location, func(token string, inList bool) {
		if inList {
			b.WriteString("[" + token + "]")
		} else {
			b.WriteString("." + token)
		}
	})
	return b.String()
}

// valueAt is the value at a location in the instance.
func valueAt(instance any, location []string) any {
	return walk(instance, location, func(string, bool) {})
}

// walk follows a location into the instance, reading on inside a string
// that holds JSON, and gives the value it ends at. step hears each token
// it follows, and whether it is a place in a list.
//
// insideJSON means "inside JSON text" only on a string: on an object it
// is an ordinary property name, since an app can send a property with that
// very name. Taken as the marker there, it made walk skip a level and read
// past the end of a shorter list (F201, Peter, 2026-12-04). A property
// name only ever follows an object, so on a string the token is always the
// marker, and every index the location gives is in its list.
func walk(instance any, location []string, step func(token string, inList bool)) any {
	for _, token := range location {
		if text, ok := instance.(string); ok && token == insideJSON {
			// The value is JSON text; the place carries on inside it.
			instance, _ = jsonschema.UnmarshalJSON(strings.NewReader(text))
			continue
		}
		if list, ok := instance.([]any); ok {
			i, _ := strconv.Atoi(token)
			step(token, true)
			instance = list[i]
			continue
		}
		step(token, false)
		if m, ok := instance.(map[string]any); ok {
			instance = m[token]
		}
	}
	return instance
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
