package santhosh

import (
	"net/url"
	"slices"
	"strings"

	"hotline-proxy/internal/spec"
	"hotline-proxy/internal/splitter"
)

// isNameRule says a rule is about which names an object holds. Such a rule
// still applies to a property that came but is not checked.
func isNameRule(rule string) bool {
	switch rule {
	case "required", "additionalProperties", "propertyNames", "minProperties", "maxProperties", "dependentRequired":
		return true
	}
	return false
}

// FormBody checks a multipart/form-data body as one object, with one
// library check (Peter, 2026-12-06, Q6), so the body's whole schema
// applies: oneOf, if and then, rules across properties. A property not
// checked holds empty text as a stand-in; the rules about which names came
// see it, and nothing found in its value is reported.
func (q *requestCheck) FormBody(contentIndex spec.ContentIndex, properties []spec.FormProperty) ([]spec.Finding, []spec.Field) {
	c := q.body[contentIndex]
	object := map[string]any{}
	asJSON := map[string]bool{}
	var unchecked []string
	var findings []spec.Finding
	for _, p := range properties {
		value, problem := formValue(p)
		if problem != "" {
			findings = append(findings, spec.Finding{Part: partBody, Place: whole + "." + p.Name, Rule: problem})
		}
		if p.Unchecked || problem != "" {
			value = ""
			unchecked = append(unchecked, p.Name)
		}
		if p.JSON != nil && problem == "" {
			asJSON[p.Name] = true
		}
		object[p.Name] = value
	}
	var checked any = object
	if c.schema != nil {
		var found []spec.Finding
		found, checked = validateText(c.schema, c.notes, object, partBody, whole, asJSON)
		findings = append(findings, withoutStandIns(found, properties, unchecked)...)
	}
	var fields []spec.Field
	for _, m := range c.Marked {
		if slices.Contains(unchecked, m.Path[0]) {
			continue
		}
		if value, ok := spec.RecordValue(readNumber(spec.ValueAt(checked, m.Path)), m.Types); ok {
			fields = append(fields, spec.Field{Name: m.Name, Value: value})
		}
	}
	return findings, fields
}

// formValue is one property's value: its JSON, or its text parts read as
// a form is. problem names what could not be read: json or form.
func formValue(p spec.FormProperty) (value any, problem string) {
	switch {
	case p.Unchecked:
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
	form, err := splitter.FormValues(values)
	if err != nil {
		return nil, "form"
	}
	return form[p.Name], ""
}

// withoutStandIns leaves out what was found in the value of a property not
// checked, keeping the rules about which names came. A finding belongs to
// the property with the longest name its place starts with, so a part named
// file.purpose is its own, not inside a file named file.
func withoutStandIns(findings []spec.Finding, properties []spec.FormProperty, unchecked []string) []spec.Finding {
	return slices.DeleteFunc(findings, func(f spec.Finding) bool {
		owner := ""
		for _, p := range properties {
			place := whole + "." + p.Name
			inside := f.Place == place || strings.HasPrefix(f.Place, place+".") || strings.HasPrefix(f.Place, place+"[")
			if inside && len(p.Name) > len(owner) {
				owner = p.Name
			}
		}
		if owner == "" || !slices.Contains(unchecked, owner) {
			return false
		}
		return f.Place != whole+"."+owner || !isNameRule(f.Rule)
	})
}
