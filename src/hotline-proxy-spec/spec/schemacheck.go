package spec

import (
	"net/http"
	"slices"

	"hotline-proxy-spec/internal/splitter"
)

// The contract between spec and a JSON Schema engine (Peter, 2026-11-06).
// spec reads and reasons about OpenAPI: routes, parameters, content types,
// $ref, x-hotline marks. An engine sees only JSON Schema, and builds the
// checks of each route from a plain description of it. spec keeps those
// checks in its route table and picks one for each call.

// Schema is one JSON Schema 2020-12, as Go's json package decodes an
// object, with numbers as json.Number. Its $ref only ever names a shared
// schema, as "#/$defs/<name>", or a place inside one. spec writes the
// schema true as {} and false as {"not": {}}.
type Schema = map[string]any

// BranchNote is the one key outside JSON Schema that an engine must read.
// The other OpenAPI keys spec leaves in, such as discriminator, xml and
// x-hotline-record, are unknown keywords, which an engine ignores. spec
// writes it, on a schema with oneOf or anyOf, from what the spec's OpenAPI
// discriminator says (Peter, 2026-11-22, M3, Q2), and drops any a spec's
// author wrote. Its value is an object:
//
//	{"property": "type", "choice": "oneOf",
//	 "values": {"text": 0, "image": 1}, "default": 1}
//
// property is the field whose value picks the branch. choice says which
// list the branches are counted in, "oneOf" or "anyOf". values maps each
// value of the field to its branch's position in that list, counted from
// 0, and default, when there is one, is the branch for a missing field or
// a value with no branch of its own. Each position is a json.Number, like
// every number in a Schema. The note never changes pass or fail, as
// OpenAPI says of a discriminator: when the choice fails, an engine
// reports the problems of the branch the note picks, or one problem with
// rule "discriminator" at the field when it picks none.
const BranchNote = "x-hotline-branch"

// NewEngine makes the engine of one spec's schemas. defs are the shared
// schemas by name, which the schemas given later name in $ref. It compiles
// them all, so a broken one is found even when no route uses it. It is
// called once, when the spec is loaded.
type NewEngine func(defs map[string]Schema) (Engine, error)

// Engine builds the checks of each route. It is used while the spec is
// loaded, by one goroutine. An error is a problem with a schema, and the
// spec is refused.
type Engine interface {
	// Request builds the check of one route's request side.
	Request(r RequestSpec) (RequestCheck, error)
	// Response builds the check of one response the spec lists.
	Response(r ResponseSpec) (ResponseCheck, error)
	// SchemaSummary describes a schema the way spec's own readers need it: the
	// x-hotline marks, the XML notes, files and parameter shapes. The
	// schema is compiled once, and Request and Response use the same
	// compiled form. It is nil when s is nil or cannot be compiled: Request
	// or Response then reports why.
	SchemaSummary(s Schema) *SchemaSummary
}

// SummaryKeywords are the keywords a SchemaSummary keeps: spec's own marks,
// OpenAPI's xml notes, and the JSON Schema keywords spec reads to tell a
// file or a message apart.
func SummaryKeywords() []string {
	return []string{
		"x-hotline-record", "x-hotline-match", "x-hotline-redact", "x-hotline-id-tuple",
		"xml", "format", "contentMediaType", "const",
	}
}

// SchemaSummary is what the schemas at one place of a value say, gathered
// through $ref, allOf, anyOf, oneOf, then, else and dependentSchemas, as
// the engine checks them (Peter, 2026-12-07, Q1 C). It is built once,
// when the spec loads, and never changes. A schema that names itself gives
// a SchemaSummary that holds itself.
type SchemaSummary struct {
	// Types are every type a schema here names, null left out, each once.
	Types []string
	// Keywords hold each of SummaryKeywords found here, by keyword, the
	// schema nearest the place first: a property's own before the one its
	// $ref names.
	Keywords map[string][]Keyword
	// SharedNames are the shared schemas met here, such as Order, in the
	// order they were met.
	SharedNames []SharedName
	// Said is what each schema here writes that tells how the place is
	// read, for Reading to decide by.
	Said []Said
	// Properties are the summaries of the properties any schema here names.
	Properties map[string]*SchemaSummary
	// Items is the summary of a list's items; nil when no schema here has
	// items.
	Items *SchemaSummary
}

// SharedName is a shared schema met at a place: its name, where it is
// written, and whether it applies to every value there, as Keyword's
// Always says.
type SharedName struct {
	Name   string
	At     string
	Always bool
}

// Reading is how a place of a call is read before its check: as a list,
// an object, a file, text, or as it came.
type Reading int

const (
	// AsItCame reads a value the way it was sent: a name repeated is a
	// list, bracket names or child elements are an object, a part with a
	// file name is a file, a part sent as JSON is JSON, and anything else
	// is text. The schema library alone then says whether it passes.
	AsItCame Reading = iota
	AsText
	AsList
	AsObject
	AsFile
)

// Said is what one schema at a place writes that tells how the place is
// read: its types, null left out, its format, and whether it gives a
// contentMediaType; and whether it applies to every value there. The
// engine reports these as written, and spec alone reads them.
type Said struct {
	Types            []string
	Format           string
	ContentMediaType bool
	Always           bool
}

// readings are how one schema's words read its place: by its types, with
// a string of format binary, or any schema with a contentMediaType, a
// file, as OpenAPI 3.0 and 3.1 write a file.
func (s Said) readings() []Reading {
	file := s.ContentMediaType || s.Format == "binary"
	if len(s.Types) == 0 && file {
		return []Reading{AsFile}
	}
	var readings []Reading
	for _, t := range s.Types {
		switch {
		case t == "array":
			readings = append(readings, AsList)
		case t == "object":
			readings = append(readings, AsObject)
		case t == "string" && file:
			readings = append(readings, AsFile)
		default:
			readings = append(readings, AsText)
		}
	}
	return readings
}

// Reading is how the place is read, decided once by one rule (Peter,
// 2026-12-07, rule 3): what the schemas that always apply say, when they
// agree; else what the choices say, when they all agree; else as it came.
// Schemas that always apply and say file and text agree on file, as
// allOf [{type: string}, {format: binary}] means one; choices that do
// leave it open. With no type named at all, properties say an object and
// items a list.
func (o *SchemaSummary) Reading() Reading {
	if o == nil {
		return AsItCame
	}
	for _, always := range []bool{true, false} {
		var readings []Reading
		for _, said := range o.Said {
			for _, r := range said.readings() {
				if said.Always == always && !slices.Contains(readings, r) {
					readings = append(readings, r)
				}
			}
		}
		if always && slices.Contains(readings, AsFile) {
			readings = slices.DeleteFunc(readings, func(r Reading) bool { return r == AsText })
		}
		switch len(readings) {
		case 0:
			continue
		case 1:
			return readings[0]
		}
		return AsItCame
	}
	switch {
	case o.Properties != nil && o.Items == nil:
		return AsObject
	case o.Items != nil && o.Properties == nil:
		return AsList
	}
	return AsItCame
}

// Keyword is one keyword's value and where it is written: a JSON pointer
// that starts #/$defs/ inside the shared schemas, or else / followed by the
// place inside the schema summarized, such as /properties/metadata.
type Keyword struct {
	Value any
	At    string
	// Always says the schema that writes it applies to every value at
	// the place: the place's own, or one its $ref or allOf names, never a
	// branch of anyOf, oneOf, then or else.
	Always bool
	// Types are the types the place has where the schema that writes it
	// applies, null left out: those it names itself or through its $ref
	// and allOf, and those every value at the place has. A keyword in a
	// choice is judged by that choice alone (Peter, 2026-12-07, rule 4).
	Types []string
}

// First is the first value of keyword here, and whether there is one.
func (o *SchemaSummary) First(keyword string) (Keyword, bool) {
	if o == nil || len(o.Keywords[keyword]) == 0 {
		return Keyword{}, false
	}
	return o.Keywords[keyword][0], true
}

// RequestCheck checks the request side of one route. It is safe to use
// from many goroutines at once.
type RequestCheck interface {
	// Params checks the parameters: each one there when required, and its
	// value against its schema. It gets the request as Go's http server
	// gives it, unparsed, but with the proxy's own query names (a login
	// key, a word that picks the route) taken out of the query unless a
	// query parameter has the name.
	Params(escapedPath, rawQuery string, header http.Header) []Finding
	// Body checks a body and copies its marked fields. content is the
	// place in the route's Body list of the content it was sent as, and
	// reads how to read it; spec has found both, and the body is not empty
	// and small enough to check.
	Body(contentIndex ContentIndex, reads Reads, body []byte) ([]Finding, []Field)
	// FormBody checks a multipart/form-data body as one value, an object
	// with a property for each name that came, after all its parts are
	// read (Peter, 2026-12-06, Q6), and copies its marked fields. Its
	// findings place a property as $.model, and a field inside one as
	// $.session.type. A property not checked, a file or a text part too
	// large to keep, is still there, so the rules about which names came
	// see it, but nothing about its value is reported. It also gives the
	// ShownFileNames whose choice the body matched.
	FormBody(contentIndex ContentIndex, properties []FormProperty) ([]Finding, []Field, []ShownFileName)
}

// ResponseCheck checks one response the spec lists, the way RequestCheck
// checks a request.
type ResponseCheck interface {
	// Headers checks the response's headers.
	Headers(header http.Header) []Finding
	// Body checks a response body, as RequestCheck.Body does.
	Body(contentIndex ContentIndex, reads Reads, body []byte) ([]Finding, []Field)
}

// ContentIndex is the place of a content in RequestSpec.Body or
// ResponseSpec.Body, counted from 0, in the order spec lists them (Peter,
// 2026-11-24, Q7). Revisit if the engine ever sorts or merges contents:
// then a handle to the compiled schema.
type ContentIndex int

// Reads is how a body is read before it is checked. The splitter, which
// does the reading, defines it.
type Reads = splitter.Reads

const (
	ReadsJSON      = splitter.ReadsJSON
	ReadsXML       = splitter.ReadsXML
	ReadsForm      = splitter.ReadsForm
	ReadsText      = splitter.ReadsText
	ReadsFormParts = splitter.ReadsFormParts
)

// RequestSpec is what the spec says about one route's request.
type RequestSpec struct {
	Params []Param
	// Body holds each content the request body may be sent as, in the
	// order RequestCheck.Body numbers them. Empty when the spec lists no
	// body.
	Body []Content
}

// ResponseSpec is what the spec says about one response.
type ResponseSpec struct {
	// Headers are the response's headers, each with In "header".
	Headers []Param
	Body    []Content
}

// Param is one parameter of a route, or a header of a response: how it is
// written, which the splitter reads, and what the spec asks of it.
type Param struct {
	splitter.Written
	Required bool
	// Schema is nil when the spec gives none: the parameter is then only
	// checked for being there.
	Schema Schema
	// Label names the parameter in a problem, such as "query limit".
	Label string
}

// FormProperty is one property of a multipart/form-data body, as its
// parts came.
type FormProperty struct {
	Name string
	// Text are its text parts, read as a form is: model, or
	// timestamp_granularities[] twice, or chunking_strategy[type] nested.
	Text []FormPart
	// JSON is its value when it is sent as JSON: one part, or a list of
	// its parts, each one item.
	JSON []byte
	// Unchecked says why it came but is not checked; empty when it is
	// checked.
	Unchecked Unchecked
}

// Unchecked is why a property of a form that came is not checked. The
// check of the form sees empty text in its place either way, but a choice
// counts the two apart: a branch that fails only on a file is met, while
// text too large to keep makes no choice count, as its empty stand-in may
// match a branch the real text would not.
type Unchecked string

const (
	// UncheckedFile is a property sent as a file.
	UncheckedFile Unchecked = "file"
	// UncheckedTooLarge is text too large to keep.
	UncheckedTooLarge Unchecked = "too_large"
)

// Content is one type a body may be sent as.
type Content struct {
	// Schema is nil when the spec gives none: the body is then only
	// checked to be readable.
	Schema Schema
	// XML is how the body is read as XML, nil when it can't be XML.
	XML *splitter.XMLBody
	// Form is how a form or multipart/form-data body is read, nil for any
	// other type: where a name sent more than once is a list, and where
	// names that are all numbers stay an object.
	Form *splitter.FormShape
	// Marked are the fields the spec marks x-hotline-record.
	Marked []Marked
	// ShownFileNames are the file properties marked x-hotline-redact
	// false inside a choice. FormBody says which of them the call matched.
	ShownFileNames []ShownFileName
	// Label names the content in a problem, such as "the request body
	// application/json".
	Label string
}

// Marked is one body field the spec marks x-hotline-record. Its value is
// copied when it is of one of the types; RecordValue turns it into the
// Field's value.
type Marked struct {
	// Path is the property names from the top: ["box", "weight"]. A
	// field inside a list is never marked.
	Path []string
	// Name is the record attribute it is copied to: shop.weight.
	Name string
	// Types are string, number, integer or boolean; null is left out.
	Types []string
	// At is where the mark is written, as SchemaSummary gives it. A mark
	// inside a choice (oneOf, anyOf, then, else) is copied only when the
	// value matched that choice (Peter, 2026-12-07, Q3).
	At string
}

// ShownFileName is a file property whose file name the spec shows inside a
// choice, and where that mark is written, as SchemaSummary gives it.
type ShownFileName struct {
	Property string
	At       string
}
