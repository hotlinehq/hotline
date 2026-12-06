// Package santhosh checks calls against JSON Schemas with the
// santhosh-tekuri library, as a spec.Engine. It is the only package that
// knows that library; config hands NewEngine to spec.Parse. It knows
// nothing of OpenAPI: spec hands it plain JSON Schemas.
package santhosh

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"math"
	"math/big"
	"net/url"
	"slices"
	"strconv"
	"strings"

	"github.com/santhosh-tekuri/jsonschema/v6"
	"github.com/santhosh-tekuri/jsonschema/v6/kind"

	"hotline-proxy/internal/spec"
	"hotline-proxy/internal/splitter"
)

// base is where the schemas live inside the JSON Schema compiler. Nothing
// is ever fetched from it.
const base = "https://schemas.hotline.invalid"

// defsURL is the address of the document holding the shared schemas,
// under $defs.
const defsURL = base + "/defs.json"

// errOutside marks a $ref to a document other than the shared schemas.
var errOutside = errors.New("outside the spec")

// errBits marks a whole number too large for its format.
var errBits = errors.New("does not fit")

// Engine compiles the schemas of one spec and builds the checks of its
// routes. It is used while a spec is loaded, by one goroutine.
type Engine struct {
	compiler *jsonschema.Compiler
	// inline compiles schemas that need nothing else, such as
	// { type: string } on a header, apart from the shared ones, and
	// inlined keeps each one by its text, so the same schema is compiled
	// once.
	inline  *jsonschema.Compiler
	inlined map[string]*jsonschema.Schema
	// next numbers the schemas given an address of their own.
	next int
	// notes are the branch notes both compilers found.
	notes branchNotes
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
	e := &Engine{compiler: newCompiler(notes), inline: newCompiler(notes), inlined: map[string]*jsonschema.Schema{}, notes: notes}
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
			problems = append(problems, fmt.Errorf("the schema %s cannot be used: %w", name, err))
		}
	}
	return e, errors.Join(problems...)
}

// escapeToken writes a name as one step of a JSON pointer.
func escapeToken(name string) string {
	return strings.NewReplacer("~", "~0", "/", "~1").Replace(name)
}

// newCompiler makes a JSON Schema compiler set up the way the proxy
// checks: draft 2020-12, formats and JSON text checked, nothing fetched.
// The branch notes it finds go in notes.
func newCompiler(notes branchNotes) *jsonschema.Compiler {
	c := jsonschema.NewCompiler()
	c.DefaultDraft(jsonschema.Draft2020)
	c.UseLoader(outside{})
	c.AssertFormat()
	c.MaxErrors(mostErrors)
	// A string holding JSON, marked with contentMediaType and
	// contentSchema, is read and checked too (Peter, 2026-10-30).
	c.RegisterVocabulary(jsonText())
	// Which branch a failed choice meant, from OpenAPI's discriminator
	// (Peter, 2026-11-22, M3).
	c.RegisterVocabulary(branchVocabulary(notes))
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

// mostDigitsInBits is more digits than any whole number bits checks can
// hold: 64 bits hold at most 19.
const mostDigitsInBits = 20

// bits checks that a whole number fits in a signed integer of that size.
// It tells the number's size from its text, so a long number, or one with
// a huge exponent, is never read.
func bits(size uint) func(any) error {
	limit := new(big.Int).Lsh(big.NewInt(1), size-1)
	low := new(big.Int).Neg(limit)
	return func(v any) error {
		var text string
		switch v := v.(type) {
		case json.Number:
			text = string(v)
		case string:
			text = v
		default:
			return nil // not a number: its own type rule reports it
		}
		negative, digits, ok := wholePart(text)
		if !ok {
			return nil
		}
		if len(digits) > mostDigitsInBits {
			return fmt.Errorf("%w in %d bits", errBits, size)
		}
		n, _ := new(big.Int).SetString("0"+digits, 10)
		if negative {
			n.Neg(n)
		}
		if n.Cmp(low) < 0 || n.Cmp(limit) >= 0 {
			return fmt.Errorf("%w in %d bits", errBits, size)
		}
		return nil
	}
}

// wholePart reads the digits before the point of a number written as text,
// with no leading zeros, from the text alone: the exponent moves the point,
// and no digit is turned into a value. Only the first mostDigitsInBits+1
// digits are kept, enough to tell that a number is too big. ok is false
// for text that is not a number.
func wholePart(text string) (negative bool, digits string, ok bool) {
	if !numberSyntax(text) {
		return false, "", false
	}
	negative = strings.HasPrefix(text, "-")
	mantissa := strings.TrimPrefix(text, "-")
	exponent := 0
	if at := strings.IndexAny(mantissa, "eE"); at >= 0 {
		written := mantissa[at+1:]
		mantissa = mantissa[:at]
		var err error
		if exponent, err = strconv.Atoi(written); err != nil {
			// Past what an int holds; half of it still moves the point
			// past any text, without overflowing below.
			exponent = math.MaxInt / 2
			if strings.HasPrefix(written, "-") {
				exponent = math.MinInt / 2
			}
		}
	}
	whole, fraction, _ := strings.Cut(mantissa, ".")
	// The digits, whole then fraction, with the point after point of them.
	point := len(whole) + exponent
	digit := func(i int) byte {
		if i < len(whole) {
			return whole[i]
		}
		if i-len(whole) < len(fraction) {
			return fraction[i-len(whole)]
		}
		return '0' // the exponent moved the point past the written digits
	}
	first := 0
	for first < point && first < len(whole)+len(fraction) && digit(first) == '0' {
		first++
	}
	if first == len(whole)+len(fraction) {
		return negative, "", true // every written digit is 0: zero, whatever the exponent
	}
	var kept []byte
	for i := first; i < point && len(kept) <= mostDigitsInBits; i++ {
		kept = append(kept, digit(i))
	}
	return negative, string(kept), true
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
		return nil, fmt.Errorf("the schema of %s cannot be used: %w", what, err)
	}
	return compiled, nil
}

func (e *Engine) compileSchema(s spec.Schema) (*jsonschema.Schema, error) {
	if target, ok := onlyRef(s); ok {
		return e.compile(defsURL + target)
	}
	if !standsAlone(s) {
		// It names shared schemas: given an address of its own, with
		// each $ref pointing into the shared ones.
		e.next++
		address := fmt.Sprintf("%s/route/%d.json", base, e.next)
		// AddResource fails only for an address that is not absolute or
		// was added before, and each address here is new.
		_ = e.compiler.AddResource(address, toShared(s))
		return e.compile(address)
	}
	// Printed with Go's syntax, maps in key order, so the same schema
	// always gives the same text.
	text := fmt.Sprintf("%#v", s)
	if compiled, ok := e.inlined[text]; ok {
		return compiled, nil
	}
	e.next++
	address := fmt.Sprintf("%s/inline/%d.json", base, e.next)
	_ = e.inline.AddResource(address, s) // a new address, as above
	compiled, err := e.inline.Compile(address)
	if err != nil {
		return nil, err
	}
	e.inlined[text] = compiled
	return compiled, nil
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

// insideJSON is the location token between a string that holds JSON and a
// place inside that JSON. It can't be a JSON property name the proxy sees,
// since the JSON reader never gives a name holding a zero byte from text
// that doesn't write one.
const insideJSON = "\x00json"

// jsonText checks a string marked contentMediaType: application/json with
// a contentSchema, such as an SQS message in MessageBody: the string must
// be JSON, and that JSON must match the contentSchema. The JSON Schema
// library can do this itself, but reports the wrong place for the string,
// so the proxy does it here. With contentEncoding: base64 beside them, as
// for a Kinesis record's Data, the string is base64 text and is decoded
// first.
func jsonText() *jsonschema.Vocabulary {
	return &jsonschema.Vocabulary{
		URL: "https://spec.hotline.invalid/vocab/json-text",
		Compile: func(ctx *jsonschema.CompilerContext, obj map[string]any) (jsonschema.SchemaExt, error) {
			mediaType, _ := obj["contentMediaType"].(string)
			if _, ok := obj["contentSchema"]; !ok || !strings.EqualFold(mediaType, "application/json") {
				return nil, nil
			}
			encoding, _ := obj["contentEncoding"].(string)
			return &jsonTextSchema{
				inner:  ctx.Enqueue([]string{"contentSchema"}),
				base64: strings.EqualFold(encoding, "base64"),
			}, nil
		},
	}
}

type jsonTextSchema struct {
	inner  *jsonschema.Schema
	base64 bool
}

func (s *jsonTextSchema) Validate(ctx *jsonschema.ValidatorContext, v any) {
	text, isText := v.(string)
	if isText && s.base64 {
		raw, err := base64.StdEncoding.DecodeString(text)
		if err != nil {
			ctx.AddError(&kind.ContentEncoding{Want: "base64"})
			return
		}
		text = string(raw)
	}
	decoded, err := splitter.JSON([]byte(text))
	if !isText || err != nil {
		ctx.AddError(&kind.ContentMediaType{Want: "application/json"})
		return
	}
	if err := ctx.Validate(s.inner, decoded, []string{insideJSON}); err != nil {
		ctx.AddErr(err)
	}
}
