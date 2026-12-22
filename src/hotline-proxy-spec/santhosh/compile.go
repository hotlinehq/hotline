// Package santhosh checks calls against JSON Schemas with the
// santhosh-tekuri library, as a spec.Engine. It is the only package that
// knows that library; config hands NewEngine to spec.Parse. It knows
// nothing of OpenAPI: spec hands it plain JSON Schemas.
package santhosh

import (
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"math/big"
	"net/url"
	"slices"
	"strings"

	"github.com/santhosh-tekuri/jsonschema/v6"

	"hotline-proxy-spec/internal/splitter"
	"hotline-proxy-spec/spec"
)

// base is where the schemas live inside the JSON Schema compiler. Nothing
// is ever fetched from it.
const base = "https://schemas.hotline.invalid"

// defsURL is the address of the document holding the shared schemas,
// under $defs.
const defsURL = base + "/defs.json"

// errOutside marks a $ref to a document other than the shared schemas.
var errOutside = errors.New("outside the spec")

// errNowhere marks a $ref within the spec to a place it does not have.
var errNowhere = errors.New("points nowhere")

// errBits marks a whole number too large for its format.
var errBits = errors.New("does not fit")

// Engine compiles the schemas of one spec and builds the checks of its
// routes. It is used while a spec is loaded, by one goroutine.
type Engine struct {
	compiler *jsonschema.Compiler
	// inline compiles schemas that need nothing else, such as
	// { type: string } on a header, apart from the shared ones.
	inline *jsonschema.Compiler
	// compiled keeps each schema of a route compiled, by its text, so the
	// same schema is compiled once, whether a summary or a check asks
	// for it first.
	compiled map[string]compiledSchema
	// next numbers the schemas given an address of their own.
	next int
	// notes are the branch notes both compilers found.
	notes branchNotes
	// hints builds the hints of the compiled schemas, each schema once.
	hints *hintBuilder
	// summaries builds the summaries of the compiled schemas, each place
	// once.
	summaries *summarizer
}

// compiledSchema is one schema of a route as compiling it ended.
type compiledSchema struct {
	schema *jsonschema.Schema
	err    error
}

// outside refuses every document but the shared schemas, so a $ref to
// another file or address is a problem.
type outside struct{}

func (outside) Load(address string) (any, error) {
	return nil, fmt.Errorf("%w: %s", errOutside, address)
}

// NewEngine compiles the shared schemas of one spec, which other schemas
// name as "#/$defs/<name>". It is a spec.NewEngine. A broken shared
// schema is a problem, even when no route uses it.
func NewEngine(defs map[string]spec.Schema) (spec.Engine, error) {
	notes := branchNotes{}
	keywords := keywordsFound{}
	e := &Engine{
		compiler: newCompiler(notes, keywords), inline: newCompiler(notes, keywords),
		compiled: map[string]compiledSchema{}, notes: notes,
		hints:     &hintBuilder{nodes: map[*jsonschema.Schema]*hintNode{}, without: map[*hintNode]bool{}},
		summaries: &summarizer{keywords: keywords, made: map[string]*spec.SchemaSummary{}},
	}
	doc := make(map[string]any, len(defs))
	for name, s := range defs {
		doc[name] = s
	}
	// AddResource fails only for an address that is not absolute or was
	// added before. A new compiler and the fixed defsURL meet neither.
	_ = e.compiler.AddResource(defsURL, map[string]any{"$defs": doc})
	var problems []error
	for _, name := range slices.Sorted(maps.Keys(defs)) {
		if _, err := e.compile(defsURL + "#" + (&url.URL{Fragment: "/$defs/" + escapeToken(name)}).EscapedFragment()); err != nil {
			problems = append(problems, fmt.Errorf("the schema %s cannot be used: %w", name, inSpecWords(err)))
		}
	}
	return e, errors.Join(problems...)
}

// inSpecWords says a $ref that points nowhere as the spec writes it,
// #/components/schemas/..., not as the address the engine gave the shared
// schemas.
func inSpecWords(err error) error {
	var missing *jsonschema.JSONPointerNotFoundError
	if !errors.As(err, &missing) || !strings.HasPrefix(missing.URL, defsURL+"#") {
		return err
	}
	ref := strings.Replace(pointerOf(missing.URL), "#/$defs/", "#/components/schemas/", 1)
	return fmt.Errorf("the $ref %s %w", ref, errNowhere)
}

// escapeToken writes a name as one step of a JSON pointer.
func escapeToken(name string) string {
	return strings.NewReplacer("~", "~0", "/", "~1").Replace(name)
}

// newCompiler makes a JSON Schema compiler set up the way the proxy
// checks: draft 2020-12, formats and JSON text checked, nothing fetched.
// The branch notes it finds go in notes, and the summary keywords in
// keywords.
func newCompiler(notes branchNotes, keywords keywordsFound) *jsonschema.Compiler {
	c := jsonschema.NewCompiler()
	c.DefaultDraft(jsonschema.Draft2020)
	c.UseLoader(outside{})
	c.AssertFormat()
	c.MaxErrors(mostErrors)
	// A string holding JSON, marked with contentMediaType and
	// contentSchema, is read and checked too (Peter, 2026-10-30), by the
	// library itself (2026-12-06, Q4). Every contentMediaType and
	// contentEncoding is checked, even with no contentSchema. JSON is read
	// with the splitter, as a body is: it keeps less in memory.
	c.AssertContent()
	c.RegisterContentMediaType(&jsonschema.MediaType{
		Name: "application/json",
		Validate: func(b []byte) error {
			_, err := splitter.JSON(b)
			return err
		},
		UnmarshalJSON: splitter.JSON,
	})
	// Which branch a failed choice meant, from OpenAPI's discriminator
	// (Peter, 2026-11-22, M3).
	c.RegisterVocabulary(branchVocabulary(notes))
	c.RegisterVocabulary(summaryVocabulary(keywords))
	c.AssertVocabs()
	for _, f := range ignoredFormats() {
		c.RegisterFormat(&jsonschema.Format{Name: f, Validate: func(any) error { return nil }})
	}
	c.RegisterFormat(&jsonschema.Format{Name: "int32", Validate: bits(32)})
	c.RegisterFormat(&jsonschema.Format{Name: "int64", Validate: bits(64)})
	return c
}

// mostErrors is how many errors one check collects before it stops, so a
// body with a great many mistakes costs no more than that to check
// (Peter, 2026-12-05, PR 2 Q1). A million wrong items in a 2 MiB body
// built 675 MiB and took up to 2.6 seconds before.
const mostErrors = 1000

// ignoredFormats are the formats the JSON Schema library knows but the
// proxy does not check. Only date-time, date, email, uuid, uri, ipv4, ipv6,
// int32 and int64 are checked as rules (Peter, 2026-10-29).
func ignoredFormats() []string {
	return []string{
		"json-pointer", "relative-json-pointer", "duration", "period", "hostname", "time",
		"iri", "uri-reference", "iri-reference", "uri-template", "semver", "regex",
		"idn-email", "idn-hostname",
	}
}

// bits checks that a whole number fits in a signed integer of that size:
// a number, or text written as one. It reads the number with the
// library's own guarded reader (Peter, 2026-12-06, Q3), so a number too
// long to read, or with an exponent past the library's limit, does not
// fit. Only the whole part counts; a fraction is the type rule's to
// report.
func bits(size uint) func(any) error {
	limit := new(big.Int).Lsh(big.NewInt(1), size-1)
	low := new(big.Int).Neg(limit)
	return func(v any) error {
		number, isNumber := v.(json.Number)
		if text, isText := v.(string); isText {
			typed, _ := splitter.Typed(text)
			number, isNumber = typed.(json.Number)
		}
		if !isNumber {
			return nil // not a number: its own type rule reports it
		}
		n, problem := jsonschema.ReadNumber(number)
		if problem != nil {
			return fmt.Errorf("%w in %d bits", errBits, size)
		}
		whole := new(big.Int).Quo(n.Num(), n.Denom())
		if whole.Cmp(low) < 0 || whole.Cmp(limit) >= 0 {
			return fmt.Errorf("%w in %d bits", errBits, size)
		}
		return nil
	}
}

// schema compiles one schema of a route, the cheap way when it can, and
// names it as what in a problem. The compiler copies all it has read each
// time it meets a new place, so a check per call made loading grow with
// the calls times the shapes; the SSM spec took about 950 MB of
// short-lived memory (Peter, 2026-11-01). So a schema that is only a $ref
// uses the check of the shared schema it names, built once, and a schema
// that needs nothing else is compiled apart from the shared ones, once for
// each text.
func (e *Engine) schema(s spec.Schema, what string) (*jsonschema.Schema, error) {
	if s == nil {
		return nil, nil //nolint:nilnil // no schema, so nothing to check
	}
	compiled, err := e.compileSchema(s)
	if err != nil {
		return nil, fmt.Errorf("the schema of %s cannot be used: %w", what, inSpecWords(err))
	}
	return compiled, nil
}

func (e *Engine) compileSchema(s spec.Schema) (*jsonschema.Schema, error) {
	if target, ok := onlyRef(s); ok {
		return e.compile(defsURL + target)
	}
	// Printed with Go's syntax, maps in key order, so the same schema
	// always gives the same text.
	text := fmt.Sprintf("%#v", s)
	if c, ok := e.compiled[text]; ok {
		return c.schema, c.err
	}
	e.next++
	var c compiledSchema
	if standsAlone(s) {
		address := fmt.Sprintf("%s/inline/%d.json", base, e.next)
		// AddResource fails only for an address that is not absolute or
		// was added before, and each address here is new.
		_ = e.inline.AddResource(address, s)
		c.schema, c.err = e.inline.Compile(address)
	} else {
		// It names shared schemas: given an address of its own, with
		// each $ref pointing into the shared ones.
		address := fmt.Sprintf("%s/route/%d.json", base, e.next)
		_ = e.compiler.AddResource(address, toShared(s)) // a new address, as above
		c.schema, c.err = e.compile(address)
	}
	e.compiled[text] = c
	return c.schema, c.err
}

// SchemaSummary describes a schema of the spec, compiled once: nil when it has
// none or cannot be compiled, which the check that uses it reports.
func (e *Engine) SchemaSummary(s spec.Schema) *spec.SchemaSummary {
	compiled, err := e.schema(s, "")
	if compiled == nil || err != nil {
		return nil
	}
	return e.summaries.summary([]*jsonschema.Schema{compiled}, nil)
}

// onlyRef is the $ref of v, when v holds nothing but a $ref within the
// shared schemas.
func onlyRef(v map[string]any) (string, bool) {
	if len(v) != 1 {
		return "", false
	}
	ref, ok := v["$ref"].(string)
	return ref, ok && strings.HasPrefix(ref, "#")
}

// toShared copies JSON data, pointing each $ref within the document into
// the shared schemas' document.
func toShared(v any) any {
	switch x := v.(type) {
	case map[string]any:
		out := make(map[string]any, len(x))
		for key, child := range x {
			if ref, isText := child.(string); key == "$ref" && isText && strings.HasPrefix(ref, "#") {
				child = defsURL + ref
			}
			out[key] = toShared(child)
		}
		return out
	case []any:
		out := make([]any, len(x))
		for i, child := range x {
			out[i] = toShared(child)
		}
		return out
	}
	return v
}

// standsAlone tells whether a schema needs nothing else: it has no
// reference to elsewhere and names no place others could point to.
func standsAlone(v any) bool {
	switch x := v.(type) {
	case map[string]any:
		for key, value := range x {
			switch key {
			case "$ref", "$dynamicRef", "$id", "$anchor", "$dynamicAnchor", "$schema", "$vocabulary":
				return false
			}
			if !standsAlone(value) {
				return false
			}
		}
	case []any:
		for _, value := range x {
			if !standsAlone(value) {
				return false
			}
		}
	}
	return true
}

func (e *Engine) compile(address string) (*jsonschema.Schema, error) {
	return e.compiler.Compile(address)
}
