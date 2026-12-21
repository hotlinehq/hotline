package santhosh

import (
	"errors"
	"net/url"
	"slices"

	"github.com/santhosh-tekuri/jsonschema/v6"
	"github.com/santhosh-tekuri/jsonschema/v6/kind"

	"hotline-proxy-spec/internal/splitter"
	"hotline-proxy-spec/spec"
)

// FormBody checks a multipart/form-data body as one object, with one
// library check (Peter, 2026-12-06, Q6), so the body's whole schema
// applies: oneOf, if and then, rules across properties. A property not
// checked holds empty text as a stand-in; the rules about which names came
// see it, and nothing found in its value is reported.
func (q *requestCheck) FormBody(contentIndex spec.ContentIndex, properties []spec.FormProperty) ([]spec.Finding, []spec.Field, []spec.ShownFileName) {
	c := q.body[contentIndex]
	object := map[string]any{}
	asJSON := map[string]bool{}
	var unchecked []string
	unread := false
	var findings []spec.Finding
	for _, p := range properties {
		value, problem := formValue(p, c.Form)
		if problem != "" {
			findings = append(findings, spec.Finding{Part: partBody, Place: whole + "." + p.Name, Rule: problem})
		}
		if p.Unchecked != "" || problem != "" {
			value = ""
			unchecked = append(unchecked, p.Name)
		}
		unread = unread || p.Unchecked == spec.UncheckedTooLarge || problem != ""
		if p.JSON != nil && problem == "" {
			asJSON[p.Name] = true
		}
		object[p.Name] = value
	}
	var checked any = object
	if c.schema != nil {
		var err error
		checked, err = checkText(c.schema, c.hints, object, asJSON)
		findings = append(findings, findingsOf(withoutStandIns(err, unchecked), c.notes, checked, partBody, whole)...)
	}
	choices := &choiceCheck{value: checked, standIns: unchecked, unread: unread}
	return findings, c.copied(choices), c.shownFileNames(choices)
}

// formValue is one property's value: its JSON, or its text parts read as
// a form is. problem names what could not be read: json or form.
func formValue(p spec.FormProperty, shape *splitter.FormShape) (value any, problem string) {
	switch {
	case p.Unchecked != "":
		return "", ""
	case p.JSON != nil:
		value, err := splitter.JSON(p.JSON)
		if err != nil {
			return nil, "json"
		}
		return value, ""
	}
	values := url.Values{}
	for _, part := range p.Text {
		values.Add(part.Name, string(part.Value))
	}
	form, err := splitter.FormValues(values, shape)
	if err != nil {
		return nil, "form"
	}
	return form[p.Name], ""
}

// withoutStandIns leaves out the errors found in the value of a property
// not checked, from a check's errors, keeping the rules about which names
// came, which the library reports at the object holding them. A property
// is told by the first step of an error's place, never by how the place
// is written, so a part named x.y is never inside one named x. An error
// that only groups others goes when they all do. A choice stays, as it
// says what is wrong itself, unless a branch failed only on files: that
// branch is then met. nil when nothing is left.
func withoutStandIns(err error, unchecked []string) error {
	var invalid *jsonschema.ValidationError
	if len(unchecked) == 0 || !errors.As(err, &invalid) {
		return err
	}
	var keep func(e *jsonschema.ValidationError) bool
	keep = func(e *jsonschema.ValidationError) bool {
		if len(e.InstanceLocation) > 0 && slices.Contains(unchecked, e.InstanceLocation[0]) {
			return false
		}
		switch k := e.ErrorKind.(type) {
		case *kind.ContentSchema, *kind.Not:
			// The places under a contentSchema are inside its JSON.
			return true
		case *kind.AnyOf, *kind.OneOf:
			// A choice is reported as itself, unless a branch failed only
			// on files: then that branch is met, and so is the choice
			// (Peter, 2026-12-06).
			branches := len(e.Causes)
			e.Causes = slices.DeleteFunc(e.Causes, func(c *jsonschema.ValidationError) bool { return !keep(c) })
			met := branches - len(e.Causes)
			if oneOf, isOneOf := k.(*kind.OneOf); isOneOf {
				return len(oneOf.Subschemas) > 0 || met != 1
			}
			return met == 0
		}
		if len(e.Causes) == 0 {
			return true
		}
		e.Causes = slices.DeleteFunc(e.Causes, func(c *jsonschema.ValidationError) bool { return !keep(c) })
		return len(e.Causes) > 0
	}
	if !keep(invalid) {
		return nil
	}
	return invalid
}
