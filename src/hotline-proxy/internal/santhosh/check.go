package santhosh

import (
	"encoding/json"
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

// scalar turns text from a query, header, cookie, form or XML into the
// number or true/false the schema wants. A number is told from its text
// alone, never read, so its length does not matter here: the JSON Schema
// library refuses one too long to read, where a rule reads it.
func scalar(text string, want []string) any {
	// A plus sign is taken before digits only, so "+-5" stays text.
	number := text
	if rest, found := strings.CutPrefix(text, "+"); found && rest != "" && rest[0] >= '0' && rest[0] <= '9' {
		number = rest
	}
	switch {
	case slices.Contains(want, "integer") && integerSyntax(number),
		slices.Contains(want, "number") && numberSyntax(number):
		return json.Number(number)
	case slices.Contains(want, "boolean") && (text == "true" || text == "false"):
		return text == "true"
	}
	return text
}

// integerSyntax says text is a whole number written in digits, with an
// optional minus sign.
func integerSyntax(text string) bool {
	rest, ok := digitsFirst(strings.TrimPrefix(text, "-"))
	return ok && rest == ""
}

// numberSyntax says text is written as a JSON number.
func numberSyntax(text string) bool {
	text, ok := digitsFirst(strings.TrimPrefix(text, "-"))
	if !ok {
		return false
	}
	if rest, found := strings.CutPrefix(text, "."); found {
		if text, ok = digitsFirst(rest); !ok {
			return false
		}
	}
	if rest, found := strings.CutPrefix(strings.ToLower(text), "e"); found {
		if sign := rest[:min(1, len(rest))]; sign == "+" || sign == "-" {
			rest = rest[1:] // one sign at most
		}
		if text, ok = digitsFirst(rest); !ok {
			return false
		}
	}
	return text == ""
}

// digitsFirst takes the digits off the start of text. ok says there was
// at least one.
func digitsFirst(text string) (rest string, ok bool) {
	rest = strings.TrimLeft(text, "0123456789")
	return rest, len(rest) < len(text)
}

// coerce turns text from a query, header, cookie or form into the number
// or true/false the schema wants, so the schema can check it.
func coerce(v any, s *jsonschema.Schema) any {
	c := coercion{checksLeft: mostErrors}
	return c.value(v, s)
}

// coercion is one value's turning of text into what the schema wants.
// checksLeft counts the values that may still fail both ways: each builds
// its errors twice, so a list of many such values would cost far more
// than the check that follows, which stops near mostErrors. Past it, a
// value is kept as a number, unchecked here; by then the check that
// follows has as many mistakes as it reports. A value whose text passes
// spends nothing, so a valid list is never cut short.
type coercion struct{ checksLeft int }

func (c *coercion) value(v any, s *jsonschema.Schema) any {
	if s == nil {
		return v
	}
	// whole keeps the keywords beside a $ref, which the loop below steps
	// past to find the types; the text-or-number choice checks them too.
	whole := s
	for s.Ref != nil && s.Types == nil && s.Properties == nil && s.Items2020 == nil {
		s = s.Ref
	}
	switch x := v.(type) {
	case string:
		value := scalar(x, types(s))
		// Written as a number where the schema allows text too: the number
		// is checked first, and the text it arrived as when the number
		// fails (Peter, 2026-12-06, PR 2 Q7).
		if _, isNumber := value.(json.Number); isNumber && slices.Contains(types(s), "string") && c.checksLeft > 0 &&
			whole.Validate(value) != nil {
			if whole.Validate(x) == nil {
				return x
			}
			c.checksLeft-- // failed both ways: errors the check will report anyway
		}
		return value
	case []any:
		for i := range x {
			item := s.Items2020
			if i < len(s.PrefixItems) {
				item = s.PrefixItems[i]
			}
			x[i] = c.value(x[i], item)
		}
	case map[string]any:
		for key := range x {
			prop := s.Properties[key]
			if extra, ok := s.AdditionalProperties.(*jsonschema.Schema); ok && prop == nil {
				prop = extra
			}
			x[key] = c.value(x[key], prop)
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
// insideJSON means "inside JSON text" only on a string: on an object it
// is an ordinary property name, since an app can send a property with that
// very name. Taken as the marker there, it made walk skip a level and read
// past the end of a shorter list (F201, Peter, 2026-12-04). A property
// name only ever follows an object, so on a string the token is always the
// marker, and every index the location gives is in its list.
func (v *checkedValue) walk(location []string, step func(token string, inList bool)) any {
	instance := v.value
	for i, token := range location {
		if text, ok := instance.(string); ok && token == insideJSON {
			// The value is JSON text; the place carries on inside it.
			instance = v.readInside(location[:i], text)
			continue
		}
		if list, ok := instance.([]any); ok {
			n, _ := strconv.Atoi(token)
			step(token, true)
			instance = list[n]
			continue
		}
		step(token, false)
		if m, ok := instance.(map[string]any); ok {
			instance = m[token]
		}
	}
	return instance
}

// readInside reads the JSON text of the string at location, once.
func (v *checkedValue) readInside(location []string, text string) any {
	key := fmt.Sprintf("%q", location)
	if read, ok := v.insideJSON[key]; ok {
		return read
	}
	read, _ := splitter.JSON([]byte(text))
	v.insideJSON[key] = read
	return read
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
