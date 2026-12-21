package santhosh

import (
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"slices"
	"strings"

	"github.com/santhosh-tekuri/jsonschema/v6"

	"hotline-proxy-spec/internal/splitter"
	"hotline-proxy-spec/spec"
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
	hints  hints
	notes  branchNotes
	// wants is what the schema wants, as far as splitting needs to know,
	// worked out once from its summary.
	wants splitter.Wants
}

// content is one type a body may be sent as, with its compiled schema.
type content struct {
	spec.Content
	schema *jsonschema.Schema
	hints  hints
	notes  branchNotes
	// markWays and fileWays are the ways to each of Content.Marked and
	// Content.ShownFileNames, in the same order.
	markWays, fileWays []ways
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
		out[i] = param{Param: p, schema: s, hints: e.hints.hints(s), notes: e.notes, wants: e.wants(s)}
		if p.In == "cookie" && p.Spread && out[i].wants.Object && out[i].wants.Properties == nil {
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
		out[i] = content{Content: c, schema: s, hints: e.hints.hints(s), notes: e.notes}
		finder := &wayFinder{root: s, places: map[string][]toMark{}, cut: map[string][]*jsonschema.Schema{}}
		for _, m := range c.Marked {
			ways, err := finder.waysTo(m.Path, m.At)
			out[i].markWays = append(out[i].markWays, ways)
			if err != nil {
				problems = append(problems, fmt.Errorf("%s: the x-hotline-record mark %s at %s %w", c.Label, m.Name, m.At, err))
			}
		}
		for _, f := range c.ShownFileNames {
			ways, err := finder.waysTo([]string{f.Property}, f.At)
			out[i].fileWays = append(out[i].fileWays, ways)
			if err != nil {
				problems = append(problems, fmt.Errorf("%s: the x-hotline-redact mark at %s %w", c.Label, f.At, err))
			}
		}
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
		findings = append(findings, p.check(p.Text(call, p.wants))...)
	}
	return findings
}

func (q *requestCheck) Body(contentIndex spec.ContentIndex, reads spec.Reads, body []byte) ([]spec.Finding, []spec.Field) {
	return q.body[contentIndex].check(reads, body)
}

func (r *responseCheck) Headers(header http.Header) []spec.Finding {
	var findings []spec.Finding
	for _, h := range r.headers {
		findings = append(findings, h.check(h.Text(splitter.Headers(header), h.wants))...)
	}
	return findings
}

func (r *responseCheck) Body(contentIndex spec.ContentIndex, reads spec.Reads, body []byte) ([]spec.Finding, []spec.Field) {
	return r.body[contentIndex].check(reads, body)
}

// wants is what a parameter's compiled schema wants, as far as splitting
// needs to know, from its summary, so it is read the way every other place
// is (Peter, 2026-12-07, rules 2 and 3): split as a list or an object when
// the schema says so, or read as it came when its choices disagree.
func (e *Engine) wants(s *jsonschema.Schema) splitter.Wants {
	summary := e.summaries.summary([]*jsonschema.Schema{s}, nil)
	w := splitter.Wants{AsItCame: true}
	switch summary.Reading() {
	case spec.AsList:
		w = splitter.Wants{List: true}
	case spec.AsObject:
		w = splitter.Wants{Object: true, Properties: slices.Sorted(maps.Keys(summary.Properties))}
	case spec.AsText, spec.AsFile:
		w = splitter.Wants{}
	}
	return w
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
	instance, problem := p.Value(values, p.wants)
	if problem != nil {
		return []spec.Finding{{Part: p.In, Place: p.Name, Rule: problem.Rule, Expected: problem.Expected}}
	}
	if p.ContentReads == spec.ReadsJSON {
		// JSON already holds numbers and text as written: a JSON string of
		// digits stays text.
		return validate(p.schema, p.notes, instance, p.In, p.Name)
	}
	findings, _ := validateText(p.schema, p.hints, p.notes, instance, p.In, p.Name, nil)
	return findings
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
	instance, err := splitter.WholeQuery(rawQuery, p.WholeQuery, p.Form)
	if err != nil {
		return []spec.Finding{{Part: p.In, Place: whole, Rule: "querystring"}}
	}
	if p.schema == nil {
		return nil
	}
	var findings []spec.Finding
	if p.WholeQuery == spec.ReadsJSON {
		findings = validate(p.schema, p.notes, instance, p.In, whole) // as for a parameter whose content is JSON
	} else {
		findings, _ = validateText(p.schema, p.hints, p.notes, instance, p.In, whole, nil)
	}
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
	case spec.ReadsForm:
		var err error
		if instance, err = splitter.Form(data, c.Form); err != nil {
			return []spec.Finding{{Part: partBody, Place: whole, Rule: "form"}}, nil
		}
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
	var findings []spec.Finding
	switch {
	case c.schema == nil:
	case reads == spec.ReadsJSON:
		findings = validate(c.schema, c.notes, instance, partBody, whole)
	default:
		// XML and forms are text: the check decides which pieces are
		// numbers, and the marked fields are copied as it checked them.
		findings, instance = validateText(c.schema, c.hints, c.notes, instance, partBody, whole, nil)
	}
	// The marked fields are picked from the value santhosh needs whole
	// anyway, so the body is read once.
	return findings, c.copied(&choiceCheck{value: instance})
}

// copied are the marked fields of the value choices checks, each once: a
// mark inside a choice only when the value matched that choice. A field
// in one of the choices' stand-ins is not copied.
func (c content) copied(choices *choiceCheck) []spec.Field {
	var fields []spec.Field
	done := map[string]bool{}
	for i, m := range c.Marked {
		id := strings.Join(append(slices.Clone(m.Path), m.Name), "\x00")
		if done[id] || slices.Contains(choices.standIns, m.Path[0]) || !choices.any(c.markWays[i]) {
			continue
		}
		if value, ok := spec.RecordValue(readNumber(spec.ValueAt(choices.value, m.Path)), m.Types); ok {
			done[id] = true
			fields = append(fields, spec.Field{Name: m.Name, Value: value})
		}
	}
	return fields
}

// shownFileNames are the file names a choice shows whose choice the value
// matched.
func (c content) shownFileNames(choices *choiceCheck) []spec.ShownFileName {
	var shown []spec.ShownFileName
	for i, f := range c.ShownFileNames {
		if choices.any(c.fileWays[i]) {
			shown = append(shown, f)
		}
	}
	return shown
}
