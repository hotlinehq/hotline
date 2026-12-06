package spec

import (
	"net/http"

	"hotline-proxy/internal/splitter"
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
	// The parts of a multipart/form-data body are checked one property at
	// a time, as they came, and then the names that came together (Peter,
	// 2026-11-24, M4). Their findings place a property as $.model, and a
	// field inside one as $.session.type. A part not checked, a file or a
	// text part too large to keep, is still named in FormPartNames.
	//
	// TextPart checks the text parts of one property against its schema,
	// read as a form is: model, or timestamp_granularities[] twice, or
	// chunking_strategy[type] nested. It copies the property's marked
	// fields.
	TextPart(contentIndex ContentIndex, property string, parts []FormPart) ([]Finding, []Field)
	// JSONPart checks one part sent as JSON, the whole value of property,
	// and copies its marked fields.
	JSONPart(contentIndex ContentIndex, property string, value []byte) ([]Finding, []Field)
	// FormPartNames checks the property names that came, each once: the
	// required ones there, and no name the schema does not allow.
	FormPartNames(contentIndex ContentIndex, came []string) []Finding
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

// Content is one type a body may be sent as.
type Content struct {
	// Schema is nil when the spec gives none: the body is then only
	// checked to be readable.
	Schema Schema
	// XML is how the body is read as XML, nil when it can't be XML.
	XML *splitter.XMLBody
	// Marked are the fields the spec marks x-hotline-record.
	Marked []Marked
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
}
