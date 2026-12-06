package santhosh

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"

	"github.com/santhosh-tekuri/jsonschema/v6"

	"hotline-proxy/internal/spec"
	"hotline-proxy/internal/splitter"
)

// whole names a whole body in a finding.
const whole = "$"

// partBody is the part of the findings about a body.
const partBody = "body"

// param is a parameter or response header with its compiled schema, nil
// when the spec gives none.
type param struct {
	spec.Param
	schema *jsonschema.Schema
	notes  branchNotes
	// list says the schema wants a list, and object an object.
	list   bool
	object bool
}

// content is one type a body may be sent as, with its compiled schema.
type content struct {
	spec.Content
	schema *jsonschema.Schema
	notes  branchNotes
}

// requestCheck checks the request side of one route, a spec.RequestCheck.
type requestCheck struct {
	params []param
	body   []content
}

// responseCheck checks one response, a spec.ResponseCheck.
type responseCheck struct {
	headers []param
	body    []content
}

// Request builds the check of one route's request side.
func (e *Engine) Request(r spec.RequestSpec) (spec.RequestCheck, error) {
	params, paramsErr := e.params(r.Params)
	body, bodyErr := e.contents(r.Body)
	return &requestCheck{params: params, body: body}, errors.Join(paramsErr, bodyErr)
}

// Response builds the check of one response the spec lists.
func (e *Engine) Response(r spec.ResponseSpec) (spec.ResponseCheck, error) {
	headers, headersErr := e.params(r.Headers)
	body, bodyErr := e.contents(r.Body)
	return &responseCheck{headers: headers, body: body}, errors.Join(headersErr, bodyErr)
}

// errNoProperties marks an object cookie, read one cookie per property,
// whose schema names no properties.
var errNoProperties = errors.New("the schema names no properties, so the cookies of the object cannot be found")

func (e *Engine) params(list []spec.Param) ([]param, error) {
	out := make([]param, len(list))
	var problems []error
	for i, p := range list {
		s, err := e.schema(p.Schema, p.Label)
		problems = append(problems, err)
		out[i] = param{Param: p, schema: s, notes: e.notes, list: slices.Contains(types(s), "array"), object: slices.Contains(types(s), "object")}
		if p.Spread && out[i].object && properties(s) == nil {
			// One cookie per property needs the property names.
			problems = append(problems, fmt.Errorf("%w: %s", errNoProperties, p.Label))
		}
	}
	return out, errors.Join(problems...)
}

func (e *Engine) contents(list []spec.Content) ([]content, error) {
	out := make([]content, len(list))
	var problems []error
	for i, c := range list {
		s, err := e.schema(c.Schema, c.Label)
		problems = append(problems, err)
		out[i] = content{Content: c, schema: s, notes: e.notes}
	}
	return out, errors.Join(problems...)
}

func (q *requestCheck) Params(escapedPath, rawQuery string, header http.Header) []spec.Finding {
	call := splitter.NewCall(escapedPath, rawQuery, header)
	var findings []spec.Finding
	for _, p := range q.params {
		if p.WholeQuery != 0 {
			findings = append(findings, p.checkWhole(rawQuery)...)
			continue
		}
		findings = append(findings, p.check(p.Text(call, p.wants()))...)
	}
	return findings
}

func (q *requestCheck) Body(contentIndex spec.ContentIndex, reads spec.Reads, body []byte) ([]spec.Finding, []spec.Field) {
	return q.body[contentIndex].check(reads, body)
}

func (r *responseCheck) Headers(header http.Header) []spec.Finding {
	var findings []spec.Finding
	for _, h := range r.headers {
		findings = append(findings, h.check(h.Text(splitter.Headers(header), h.wants()))...)
	}
	return findings
}

func (r *responseCheck) Body(contentIndex spec.ContentIndex, reads spec.Reads, body []byte) ([]spec.Finding, []spec.Field) {
	return r.body[contentIndex].check(reads, body)
}

// wants is what the parameter's schema wants, as far as splitting needs
// to know.
func (p param) wants() splitter.Wants {
	w := splitter.Wants{List: p.list, Object: p.object}
	for name := range properties(p.schema) {
		w.Properties = append(w.Properties, name)
	}
	return w
}

// properties are the properties a schema names, following $ref.
func properties(s *jsonschema.Schema) map[string]*jsonschema.Schema {
	for ; s != nil; s = s.Ref {
		if s.Properties != nil {
			return s.Properties
		}
	}
	return nil
}

func (p param) check(values any) []spec.Finding {
	if values == nil {
		if p.Required {
			return []spec.Finding{{Part: p.In, Place: p.Name, Rule: "required"}}
		}
		return nil
	}
	if p.schema == nil {
		return nil
	}
	instance, problem := p.Value(values, p.wants())
	if problem != nil {
		return []spec.Finding{{Part: p.In, Place: p.Name, Rule: problem.Rule, Expected: problem.Expected}}
	}
	if p.ContentReads != spec.ReadsJSON {
		// JSON already holds numbers and text as written: a JSON string of
		// digits stays text.
		instance = coerce(instance, p.schema)
	}
	return validate(p.schema, p.notes, instance, p.In, p.Name)
}

// checkWhole checks the whole query string, as its media type reads it.
// Its places read like those of query parameters: limit, not $.limit;
// the whole value is $.
func (p param) checkWhole(rawQuery string) []spec.Finding {
	if rawQuery == "" {
		if p.Required {
			return []spec.Finding{{Part: p.In, Place: whole, Rule: "required"}}
		}
		return nil
	}
	instance, err := splitter.WholeQuery(rawQuery, p.WholeQuery)
	if err != nil {
		return []spec.Finding{{Part: p.In, Place: whole, Rule: "querystring"}}
	}
	if p.schema == nil {
		return nil
	}
	if p.WholeQuery != spec.ReadsJSON {
		instance = coerce(instance, p.schema) // as for a parameter whose content is JSON
	}
	findings := validate(p.schema, p.notes, instance, p.In, whole)
	for i := range findings {
		if name, ok := strings.CutPrefix(findings[i].Place, whole+"."); ok {
			findings[i].Place = name
		}
	}
	return findings
}

// check reads a body and checks it against the schema of its content,
// copying its marked fields.
func (c content) check(reads spec.Reads, data []byte) ([]spec.Finding, []spec.Field) {
	var instance any
	switch reads {
	case spec.ReadsXML:
		var err error
		instance, err = c.XML.Read(data)
		var root *splitter.RootError
		switch {
		case errors.As(err, &root):
			return []spec.Finding{{Part: partBody, Place: whole, Rule: "xml_root", Expected: root.Want}}, nil
		case err != nil:
			return []spec.Finding{{Part: partBody, Place: whole, Rule: "xml"}}, nil
		case c.XML.Shape == nil:
			return nil, nil
		}
		instance = coerce(instance, c.schema)
	case spec.ReadsForm:
		values, err := splitter.Form(data)
		if err != nil {
			return []spec.Finding{{Part: partBody, Place: whole, Rule: "form"}}, nil
		}
		instance = coerce(values, c.schema)
	default: // spec.ReadsJSON
		if c.schema == nil {
			// No schema, so no marked fields: the body need only be JSON.
			if !json.Valid(data) {
				return []spec.Finding{{Part: partBody, Place: whole, Rule: "json"}}, nil
			}
			return nil, nil
		}
		var err error
		if instance, err = splitter.JSON(data); err != nil {
			return []spec.Finding{{Part: partBody, Place: whole, Rule: "json"}}, nil
		}
	}
	// The marked fields are picked from the value santhosh needs whole
	// anyway, so the body is read once.
	var fields []spec.Field
	for _, m := range c.Marked {
		if value, ok := spec.RecordValue(spec.ValueAt(instance, m.Path), m.Types); ok {
			fields = append(fields, spec.Field{Name: m.Name, Value: value})
		}
	}
	if c.schema == nil {
		return nil, fields
	}
	return validate(c.schema, c.notes, instance, partBody, whole), fields
}
