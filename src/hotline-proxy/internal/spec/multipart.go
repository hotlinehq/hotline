package spec

import (
	"mime"
	"slices"
	"strings"
)

// FormParts is a multipart/form-data body as the proxy read it, part by
// part, as it passed: the text parts kept, the file parts only counted
// (Peter, 2026-11-24, M4).
type FormParts struct {
	// Text and Files are the text parts and the file parts, each in the
	// order they came.
	Text  []FormPart
	Files []FormPart
	// Broken says the body did not keep to the multipart framing: no
	// boundary, a part without a name, or a body cut off before its
	// closing boundary.
	Broken bool
}

// FormPart is one part of a multipart/form-data body.
type FormPart struct {
	// Name is the part's name in the form, such as model or
	// timestamp_granularities[].
	Name string
	// FileName is the file name the app gave, empty when it gave none.
	FileName    string
	ContentType string
	// Size is the bytes of the part's content.
	Size int64
	// Value is a text part's content; nil for a file part, and for a text
	// part not kept.
	Value []byte
	// TooLarge says a text part was not kept, as the text parts together
	// were over the limit.
	TooLarge bool
}

// RecordedFile is one file part of a call, as the record lists it.
type RecordedFile struct {
	Name string
	// FileName is REDACTED unless the spec marks the file
	// x-hotline-redact false.
	FileName    string
	ContentType string
	Size        int64
}

// partRules is what a multipart/form-data content says about its parts, by
// property name: which are files, and which are sent as JSON.
type partRules struct {
	files map[string]fileRule
	// jsonParts are the properties sent as one JSON part: their encoding
	// lists a JSON type, or, listing none, they are an object or a list of
	// objects, as OpenAPI 3.2 says (Peter, 2026-11-24, Q6).
	jsonParts map[string]bool
	// jsonLists are the JSON properties that are lists, each part one item,
	// so their parts are always read as a list, even when one came.
	jsonLists map[string]bool
	// text are the properties the schema decides are not files. A part
	// of any other property is read as it came: a file when it gives a
	// file name (Peter, 2026-12-07, rule 3).
	text map[string]bool
	// asItCame are the properties whose schemas leave open how they are
	// read: a part of one sent as JSON is read as JSON.
	asItCame map[string]bool
	// inChoice are the files whose names a choice shows: x-hotline-redact
	// false inside a oneOf, anyOf, then or else. The check of each call
	// says which of them it matched (Peter, 2026-12-07, Q3).
	inChoice []ShownFileName
}

// fileRule is what the spec says about one file part.
type fileRule struct {
	// types are the content types encoding lists for it, such as audio/*;
	// empty when it lists none, and any type passes (Peter, 2026-11-24,
	// Q2).
	types []string
	// showName says the spec marks the part x-hotline-redact false outside
	// any choice, so the record shows its file name; hidden otherwise (Q4).
	showName bool
}

const multipartForm = "multipart/form-data"

// ReadAsFormParts says whether a request on the route, sent as contentType,
// is read part by part as it passes: a multipart/form-data body whose spec
// content is multipart/form-data. isFile says, from a part's headers,
// whether it is a file, whose content is counted and never kept: one the
// spec calls a file, or one the spec leaves open that gives a file name.
func (s *Spec) ReadAsFormParts(found Route, contentType string) (isFile func(part FormPart) bool, ok bool) {
	rules := found.partRules(contentType)
	if rules == nil {
		return nil, false
	}
	return func(part FormPart) bool {
		property := propertyOf(part.Name)
		_, file := rules.files[property]
		return file || !rules.text[property] && part.FileName != ""
	}, true
}

// RecordFiles lists the file parts of a request on the route, sent as
// contentType, as the record holds them: the file name REDACTED unless the
// spec marks the file x-hotline-redact false (Q4), outside any choice or in
// one the call matched, as its check gave them in matched.
func (s *Spec) RecordFiles(found Route, contentType string, files []FormPart, matched []ShownFileName) []RecordedFile {
	rules := found.partRules(contentType)
	if rules == nil || len(files) == 0 {
		return nil
	}
	shown := s.FileNameShown(found, contentType, matched)
	recorded := make([]RecordedFile, len(files))
	for i, f := range files {
		name := redacted
		if shown(f.Name) {
			name = f.FileName
		}
		recorded[i] = RecordedFile{Name: f.Name, FileName: name, ContentType: f.ContentType, Size: f.Size}
	}
	return recorded
}

// FileNameShown says, by a part's name, whether the file name it gives may
// be shown, in the record and in the copy content: full keeps: only when the
// spec marks its file property x-hotline-redact false (Peter, 2026-11-24,
// Q4, and 2026-11-26), outside any choice, or inside one the call
// matched, as its check gave them in matched (2026-12-07, Q3). With no
// spec, or no multipart content on the route, no file name is shown. s may
// be nil, for a call with no spec.
func (s *Spec) FileNameShown(found Route, contentType string, matched []ShownFileName) func(partName string) bool {
	rules := found.partRules(contentType)
	return func(partName string) bool {
		property := propertyOf(partName)
		return rules != nil && (rules.files[property].showName ||
			slices.ContainsFunc(matched, func(m ShownFileName) bool { return m.Property == property }))
	}
}

// partRules are the rules of the route's multipart/form-data content, for
// a request sent as contentType; nil when it is not read part by part.
func (found Route) partRules(contentType string) *partRules {
	if found.r.segments == nil || found.r.checks.body == nil {
		return nil
	}
	mediaType, _, err := mime.ParseMediaType(contentType)
	if err != nil || mediaType != multipartForm {
		return nil
	}
	c, _ := found.r.checks.body.find(mediaType)
	if c == nil {
		return nil
	}
	return c.multipart
}

// propertyOf is the property a part's name belongs to: the name before any
// bracket, so timestamp_granularities[] and chunking_strategy[type] belong
// to timestamp_granularities and chunking_strategy, as in a form.
func propertyOf(name string) string {
	property, _, _ := strings.Cut(name, "[")
	return property
}

// partRulesOf reads which properties of a multipart/form-data content's
// schema are files: a property, or a list's items, with format binary or a
// contentMediaType; each file's types come from the content's encoding. It
// also reads which are sent as JSON. The properties come from the schema's
// summary, so a property written under allOf counts too. pointer is
// where the schema summarized is written in the spec.
func (b *builder) partRulesOf(media map[string]any, o *SchemaSummary, pointer string) *partRules {
	rules := &partRules{files: map[string]fileRule{}, jsonParts: map[string]bool{}, jsonLists: map[string]bool{}, text: map[string]bool{}, asItCame: map[string]bool{}}
	if o == nil {
		return rules
	}
	encoding, _ := media["encoding"].(map[string]any)
	for name, p := range o.Properties {
		entry, _ := encoding[name].(map[string]any)
		var listed []string
		if types := str(entry, "contentType"); types != "" {
			for t := range strings.SplitSeq(types, ",") {
				listed = append(listed, strings.TrimSpace(t))
			}
		}
		_, style := entry["style"]
		_, explode := entry["explode"]
		reading := p.Reading()
		list := reading == AsList
		switch {
		case reading == AsFile || list && p.Items.Reading() == AsFile:
			// Two schemas here that disagree refuse the spec, so a file
			// name is never shown because one of them allowed it.
			redact, marked := b.oneMark(p, "x-hotline-redact", pointer)
			shown := marked && redact.Value == false
			written, always := markedAt(p, "x-hotline-redact")
			always = shown && always
			if shown && !always {
				for _, at := range written {
					rules.inChoice = append(rules.inChoice, ShownFileName{Property: name, At: at})
				}
			}
			rules.files[name] = fileRule{types: listed, showName: always}
			continue
		case style || explode:
			// A style says the property is written as a form is, and
			// OpenAPI then ignores its contentType, as Stripe's spec has it.
		case listed != nil:
			rules.jsonParts[name] = slices.ContainsFunc(listed, func(t string) bool { return isJSON(strings.ToLower(t)) })
		case reading == AsItCame:
			// The schemas leave it open: read the part as it came.
			rules.asItCame[name] = true
			continue
		default:
			rules.jsonParts[name] = reading == AsObject || list && p.Items.Reading() == AsObject
		}
		rules.text[name] = true
		rules.jsonLists[name] = rules.jsonParts[name] && list
	}
	return rules
}

// binary says a schema describes a file: format binary, as specs written
// the 3.0 way say, or a contentMediaType, as 3.1 and 3.2 say.
func binary(o *SchemaSummary) bool {
	if o == nil {
		return false
	}
	_, media := o.First("contentMediaType")
	return media || slices.ContainsFunc(o.Keywords["format"], func(k Keyword) bool { return k.Value == "binary" })
}

// fileFindings are the file parts whose type the spec does not list.
func (f *partRules) fileFindings(files []FormPart) []Finding {
	var findings []Finding
	for _, p := range files {
		property := propertyOf(p.Name)
		if types := f.files[property].types; !typeListed(types, p.ContentType) {
			findings = append(findings, Finding{Part: partBody, Place: whole + "." + property, Rule: "content_type", Expected: strings.Join(types, ", ")})
		}
	}
	return findings
}

// propertyParts are the text parts of one property, in the order they
// came.
type propertyParts struct {
	property string
	parts    []FormPart
}

// textByProperty groups the text parts by the property they belong to, in
// the order each property first came.
func textByProperty(parts FormParts) []propertyParts {
	var grouped []propertyParts
	at := map[string]int{}
	for _, p := range parts.Text {
		property := propertyOf(p.Name)
		i, ok := at[property]
		if !ok {
			i = len(grouped)
			at[property] = i
			grouped = append(grouped, propertyParts{property: property})
		}
		grouped[i].parts = append(grouped[i].parts, p)
	}
	return grouped
}

// jsonValue is the JSON value of a property sent as JSON: its one part, or
// a list of its parts, each one item, when the property is a list or came
// as several parts. ok is false
// when the property is not sent as JSON, or a part names a place inside it,
// as session[type] does: such parts are read as text.
func (f *partRules) jsonValue(group propertyParts) (value []byte, ok bool) {
	sentAsJSON := f.asItCame[group.property] && !slices.ContainsFunc(group.parts, func(p FormPart) bool { return !isJSON(mediaTypeOf(p.ContentType)) })
	if !f.jsonParts[group.property] && !sentAsJSON || slices.ContainsFunc(group.parts, func(p FormPart) bool { return p.Name != group.property }) {
		return nil, false
	}
	if len(group.parts) == 1 && !f.jsonLists[group.property] {
		return group.parts[0].Value, true
	}
	value = []byte{'['}
	for i, p := range group.parts {
		if i > 0 {
			value = append(value, ',')
		}
		value = append(value, p.Value...)
	}
	return append(value, ']'), true
}

// mediaTypeOf is a part's media type, in lower case, without its
// parameters; empty when it has none or it does not parse.
func mediaTypeOf(contentType string) string {
	mediaType, _, _ := mime.ParseMediaType(contentType)
	return mediaType
}

// typeListed says whether a part's content type is one of types, which may
// end in /*; any type is when types is empty. A part that gives no type is
// text/plain, as RFC 7578 says.
func typeListed(types []string, contentType string) bool {
	if len(types) == 0 {
		return true
	}
	mediaType, _, err := mime.ParseMediaType(contentType)
	if contentType == "" {
		mediaType, err = "text/plain", nil
	}
	if err != nil {
		return false
	}
	major, _, _ := strings.Cut(mediaType, "/")
	return slices.ContainsFunc(types, func(t string) bool {
		return strings.EqualFold(t, mediaType) || strings.EqualFold(t, major+"/*") || t == "*/*"
	})
}
