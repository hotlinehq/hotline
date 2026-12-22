package spec

import (
	"bytes"
	"encoding/json"
	"fmt"
	"maps"
	"net/url"
	"slices"
	"strconv"
	"strings"

	"go.yaml.in/yaml/v3"

	"hotline-proxy-spec/internal/splitter"
)

// builder turns the spec, read as plain data, into the checks of each
// route. $ref is followed only within the spec.
type builder struct {
	name string
	doc  any
	// engine builds the schema checks of each route; nil when it could not
	// start, so the spec is refused.
	engine   Engine
	schemes  map[string]*credential
	problems []error
	// reported holds the problems problemOnce already added.
	reported map[string]bool
	// marked holds, by keyword, the places each schema summary marks below
	// it, found once for the whole spec: shared schemas are met by many
	// bodies.
	marked map[string]markWalk
	// used holds the x-hotline marks the spec's readers took, by where
	// each is written: a JSON pointer, then the mark's name.
	used map[string]bool
	// whyUnused says, for a mark met only where it cannot be used, why.
	whyUnused map[string]string
	// bodies are the summaries of every body and message schema, to tell
	// the shared schemas they use.
	bodies []*SchemaSummary
	// forms and xmls are the shapes of the places seen so far. Calls that
	// use the same schema share its shape: a shape for each call would take
	// memory for calls times properties.
	forms map[*SchemaSummary]*splitter.FormShape
	xmls  map[*SchemaSummary]*splitter.XMLShape
}

func newBuilder(name string, data []byte, newEngine NewEngine) *builder {
	b := &builder{name: name, schemes: map[string]*credential{}, reported: map[string]bool{}, marked: map[string]markWalk{}, used: map[string]bool{}, whyUnused: map[string]string{}, forms: map[*SchemaSummary]*splitter.FormShape{}, xmls: map[*SchemaSummary]*splitter.XMLShape{}}
	var raw any
	_ = yaml.Unmarshal(data, &raw)
	plain, err := json.Marshal(normalize(raw))
	if err == nil {
		b.doc, err = decodeJSON(plain)
	}
	if err != nil {
		b.problem("%s cannot be read as JSON Schema: %v", name, err)
		return b
	}
	b.readSchemes()
	b.startEngine(newEngine)
	return b
}

// decodeJSON reads the spec, as the JSON data json.Marshal made of it,
// with its numbers kept as written.
func decodeJSON(data []byte) (any, error) {
	d := json.NewDecoder(bytes.NewReader(data))
	d.UseNumber()
	var v any
	err := d.Decode(&v)
	return v, err
}

// normalize makes YAML data plain JSON data: every object key a string.
func normalize(v any) any {
	switch x := v.(type) {
	case map[string]any:
		for key, child := range x {
			x[key] = normalize(child)
		}
		return x
	case map[any]any:
		m := make(map[string]any, len(x))
		for key, child := range x {
			m[fmt.Sprint(key)] = normalize(child)
		}
		return m
	case []any:
		for i, child := range x {
			x[i] = normalize(child)
		}
	}
	return v
}

func (b *builder) problem(format string, args ...any) {
	b.problems = append(b.problems, fmt.Errorf("%w: %s", ErrInvalid, fmt.Sprintf(format, args...)))
}

// use notes that a reader took the marks named, written in the object at
// pointer, whether or not the object has them.
func (b *builder) use(pointer string, marks ...string) {
	for _, mark := range marks {
		b.used[pointer+"/"+mark] = true
	}
}

// unusable notes why the marks a summary gives at o cannot be used where
// they were met, for unusedMarks to say if no reader takes them elsewhere.
func (b *builder) unusable(pointer, mark string, o *SchemaSummary, why string) {
	for _, k := range o.Keywords[mark] {
		b.whyUnused[b.place(pointer, k)+"/"+mark] = why
	}
}

// useKeyword notes that a reader took a mark a schema summary gives;
// pointer is where the schema summarized is written.
func (b *builder) useKeyword(pointer, mark string, k Keyword) {
	b.use(b.place(pointer, k), mark)
}

// unusedMarks refuses every x-hotline mark in the spec that no reader took:
// a mark Hotline cannot use is never quietly ignored (Peter, 2026-12-07,
// rule 5). That is a mark it does not know, one in the wrong kind of
// place, or one somewhere in a schema the readers do not look, such as
// under additionalProperties or not. A component no call uses, of any kind,
// is not looked in: tests and specs keep spare ones. Example values are
// data, not marks, and are not looked in either. The keys of a map of names,
// such as properties or headers, are names, not marks.
func (b *builder) unusedMarks() {
	used := b.componentsUsed()
	var walk func(v any, pointer string, names bool)
	walk = func(v any, pointer string, names bool) {
		switch v := v.(type) {
		case map[string]any:
			for _, key := range slices.Sorted(maps.Keys(v)) {
				at := pointer + token(key)
				switch {
				case names:
					if strings.Count(pointer, "/") == 2 && strings.HasPrefix(pointer, "/components/") && !used[at] {
						continue
					}
					walk(v[key], at, false)
				case strings.HasPrefix(key, "x-hotline-") && !b.used[at]:
					why, known := b.whyUnused[at]
					if !known {
						why = "is not used: Hotline reads its marks only where docs/spec-marks.md says"
					}
					b.problem("%s: %s at %s %s", b.name, key, pointer, why)
				case slices.Contains([]string{"example", "examples", "default", "const", "enum"}, key):
				default:
					walk(v[key], at, isNameMap(key) || pointer == "/components")
				}
			}
		case []any:
			for i, item := range v {
				walk(item, fmt.Sprintf("%s/%d", pointer, i), false)
			}
		}
	}
	b.use("", "x-hotline-action-header", "x-hotline-action-field")
	walk(b.doc, "", false)
}

// isNameMap says the key's object maps names to what they name.
func isNameMap(key string) bool {
	return slices.Contains([]string{"properties", "patternProperties", "dependentSchemas", "$defs", "headers", "encoding"}, key)
}

// componentsUsed are the components the spec's calls use, by pointer: each
// one a $ref outside the components reaches, at any depth, and each shared
// schema a body's summary meets, which covers the branches a discriminator
// finds by name.
func (b *builder) componentsUsed() map[string]bool {
	used := map[string]bool{}
	var todo []any
	meet := func(component string) {
		if !used[component] {
			used[component] = true
			v, _ := b.at(component)
			todo = append(todo, v)
		}
	}
	var refs func(v any)
	refs = func(v any) {
		switch v := v.(type) {
		case map[string]any:
			if ref, ok := v["$ref"].(string); ok {
				if parts := strings.SplitN(ref, "/", 5); len(parts) >= 4 && parts[0] == "#" && parts[1] == "components" {
					meet("/" + strings.Join(parts[1:4], "/"))
				}
			}
			for _, child := range v {
				refs(child)
			}
		case []any:
			for _, child := range v {
				refs(child)
			}
		}
	}
	for name := range sharedNamesMet(b.bodies) {
		meet("/components/schemas/" + name)
	}
	if doc, ok := b.doc.(map[string]any); ok {
		for key, child := range doc {
			if key != "components" {
				refs(child)
			}
		}
	}
	for len(todo) > 0 {
		next := todo[len(todo)-1]
		todo = todo[:len(todo)-1]
		refs(next)
	}
	return used
}

// sharedNamesMet are the names of the shared schemas the summaries meet,
// at any place below them.
func sharedNamesMet(summaries []*SchemaSummary) map[string]bool {
	met := map[string]bool{}
	seen := map[*SchemaSummary]bool{}
	var walk func(o *SchemaSummary)
	walk = func(o *SchemaSummary) {
		if o == nil || seen[o] {
			return
		}
		seen[o] = true
		for _, shared := range o.SharedNames {
			met[shared.Name] = true
		}
		for _, p := range o.Properties {
			walk(p)
		}
		walk(o.Items)
	}
	for _, o := range summaries {
		walk(o)
	}
	return met
}

// problemOnce adds a problem unless the same one was added before, as a
// shared schema's marks are met once for each schema that uses it.
func (b *builder) problemOnce(format string, args ...any) {
	text := fmt.Sprintf(format, args...)
	if !b.reported[text] {
		b.reported[text] = true
		b.problem("%s", text)
	}
}

// token is one step of a JSON pointer, with / and ~ escaped.
func token(name string) string {
	return "/" + strings.NewReplacer("~", "~0", "/", "~1").Replace(name)
}

// at finds the value at a JSON pointer, such as /components/schemas/Order.
func (b *builder) at(pointer string) (any, bool) {
	v := b.doc
	for _, part := range strings.Split(strings.TrimPrefix(pointer, "/"), "/") {
		part = strings.NewReplacer("~1", "/", "~0", "~").Replace(part)
		var found bool
		switch x := v.(type) {
		case map[string]any:
			v, found = x[part]
		case []any:
			i, err := strconv.Atoi(part)
			found = err == nil && i >= 0 && i < len(x)
			if found {
				v = x[i]
			}
		}
		if !found {
			return nil, false
		}
	}
	return v, true
}

// object follows any $ref and returns the object found, with its pointer.
// A $ref to another file, or to nothing, is a problem.
func (b *builder) object(v any, pointer, where string) (map[string]any, string) {
	for range 16 {
		m, ok := v.(map[string]any)
		if !ok {
			return nil, ""
		}
		ref, isRef := m["$ref"].(string)
		if !isRef {
			return m, pointer
		}
		if !strings.HasPrefix(ref, "#") {
			b.problem("%s: the $ref %s points to another file", where, ref)
			return nil, ""
		}
		pointer, _ = url.PathUnescape(strings.TrimPrefix(ref, "#"))
		if v, ok = b.at(pointer); !ok {
			b.problem("%s: the $ref %s points nowhere", where, ref)
			return nil, ""
		}
	}
	b.problem("%s: a $ref goes round in a circle", where)
	return nil, ""
}

// readSchemes reads how apps log in. Every way but an API key is sent in
// the Authorization header; mutual TLS sends nothing the proxy can see.
func (b *builder) readSchemes() {
	schemes, _ := b.at("/components/securitySchemes")
	m, _ := schemes.(map[string]any)
	for name, v := range m {
		scheme, _ := b.object(v, "/components/securitySchemes"+token(name), b.name+" security scheme "+name)
		switch str(scheme, "type") {
		case "apiKey":
			b.schemes[name] = &credential{in: str(scheme, "in"), name: str(scheme, "name")}
		case "http", "oauth2", "openIdConnect":
			b.schemes[name] = &credential{in: "header", name: "Authorization"}
		}
	}
}

func str(m map[string]any, key string) string {
	s, _ := m[key].(string)
	return s
}

// checks builds the checks of one route. template is the route as the
// spec writes it, and operationKeys say where the operation sits in its
// path item: ["get"], or ["additionalOperations", "COPY"].
func (b *builder) checks(template string, operationKeys []string, where string) *checks {
	itemPointer := "/paths" + token(template)
	itemValue, _ := b.at(itemPointer)
	item, itemPointer := b.object(itemValue, itemPointer, where)
	var pointer strings.Builder
	pointer.WriteString(itemPointer)
	op := item
	for _, key := range operationKeys {
		pointer.WriteString(token(key))
		op, _ = op[key].(map[string]any)
	}
	opPointer := pointer.String()
	c := &checks{marks: map[string]map[string]mark{"path": {}, "query": {}, "header": {}, "response": {}}}
	c.params = b.params(c.marks, where, item["parameters"], itemPointer+"/parameters", op["parameters"], opPointer+"/parameters")
	c.wholeQuery = b.wholeQuery(c.params, where)
	c.security = b.security(op)
	if v, ok := op["requestBody"]; ok {
		body, pointer := b.object(v, opPointer+"/requestBody", where)
		c.body = b.bodySpec(body, pointer, where, "the request body")
		if c.body != nil {
			c.body.required, _ = body["required"].(bool)
		}
	}
	if responses, ok := op["responses"].(map[string]any); ok {
		c.responses = map[string]*response{}
		for code, v := range responses {
			r, pointer := b.object(v, opPointer+"/responses"+token(code), where)
			if len(code) == 3 && strings.HasSuffix(strings.ToUpper(code), "XX") {
				code = strings.ToUpper(code)
			}
			c.responses[code] = b.response(c.marks, r, pointer, where, code)
		}
	}
	b.use(opPointer, "x-hotline-messages")
	if _, ok := op["x-hotline-messages"]; ok {
		b.problem("%s: x-hotline-messages is replaced by x-async-api, see docs/spec-marks.md", where)
	}
	if v, ok := op["x-async-api"]; ok {
		c.messages = b.asyncAPI(v, opPointer+"/x-async-api", where)
	}
	b.clashes(c, where)
	return c
}

// params are the route's parameters: those of the path first, then the
// method's own, which win over a path one of the same name. Their
// x-hotline-redact marks go in marks, read after any $ref is followed.
func (b *builder) params(marks map[string]map[string]mark, where string, itemParams any, itemPointer string, opParams any, opPointer string) []param {
	var params []param
	for _, set := range []struct {
		list    any
		pointer string
	}{{itemParams, itemPointer}, {opParams, opPointer}} {
		list, _ := set.list.([]any)
		for i, v := range list {
			m, pointer := b.object(v, fmt.Sprintf("%s/%d", set.pointer, i), where)
			b.redactMark(marks, where, str(m, "in"), str(m, "name"), m)
			b.use(pointer, "x-hotline-redact", "x-hotline-record")
			p := b.param(m, pointer, where)
			if p == nil {
				continue
			}
			same := slices.IndexFunc(params, func(q param) bool {
				return q.in == p.in && strings.EqualFold(q.name, p.name)
			})
			if same >= 0 {
				params[same] = *p
				continue
			}
			params = append(params, *p)
		}
	}
	return params
}

func (b *builder) param(m map[string]any, pointer, where string) *param {
	p := &param{name: str(m, "name"), in: str(m, "in")}
	if p.name == "" || p.in == "" {
		return nil
	}
	if mark, marked := m["x-hotline-record"]; marked {
		p.record = b.headerMark(mark, p.in, p.name, where)
	}
	// OpenAPI says these headers are described elsewhere, so a header
	// parameter with their name is ignored.
	if p.in == partHeader && slices.Contains([]string{"accept", "content-type", "authorization"}, strings.ToLower(p.name)) {
		return nil
	}
	p.required, _ = m["required"].(bool)
	label := p.in + " " + p.name
	if p.in == inQueryString {
		return b.queryString(p, m, pointer, where)
	}
	style := str(m, "style")
	if style != "" && !slices.Contains(allowedStyles(p.in), style) {
		b.problem("%s: %s has style %s, which OpenAPI does not allow in a %s parameter: use one of %s",
			where, label, style, p.in, strings.Join(allowedStyles(p.in), ", "))
	}
	// A cookie's style is form unless it says cookie, and form
	// percent-decodes the value (Peter, 2026-11-23, M3 part 2, Q3).
	p.decode = p.in == "cookie" && style != "cookie"
	p.schema, p.contentReads = b.schemaOrContent(m, pointer, label, where)
	if p.contentReads != 0 {
		// A value described with content is read whole by its media
		// type, so no style applies.
		return p
	}
	// The style in effect is the one the spec writes, or else the first
	// OpenAPI allows where the parameter lives.
	styleInEffect := style
	if styleInEffect == "" && len(allowedStyles(p.in)) > 0 {
		styleInEffect = allowedStyles(p.in)[0]
	}
	p.deepObject = styleInEffect == "deepObject"
	// explode is true by default only for the form and cookie styles,
	// as OpenAPI says.
	p.explode = styleInEffect == "form" || styleInEffect == "cookie"
	if explode, ok := m["explode"].(bool); ok {
		p.explode = explode
	}
	p.itemSeparator = itemSeparator(p.in, styleInEffect, p.explode)
	p.valuePrefix, p.itemPrefix = valuePrefix(styleInEffect, p.name, p.explode)
	// An exploded path or header object is written R=100,G=200, and one
	// in matrix style ;R=100;G=200.
	p.objectWrittenNameEqualsValue = p.explode && (p.in == "path" || p.in == partHeader)
	return p
}

// allowedStyles are the styles OpenAPI allows for a parameter that lives
// in in. The first is the one used when the spec names none.
func allowedStyles(in string) []string {
	return map[string][]string{
		"path":     {"simple", "matrix", "label"},
		"query":    {"form", "spaceDelimited", "pipeDelimited", "deepObject"},
		partHeader: {"simple"},
		"cookie":   {"form", "cookie"},
	}[in]
}

// itemSeparator is the text between a list's items inside one value of a
// parameter in a style, empty when the name comes once per item, as
// OpenAPI's style table writes them: an exploded matrix list is
// ;id=3;id=4, an exploded label list .3.4.
func itemSeparator(in, style string, explode bool) string {
	switch {
	case explode && style == "matrix":
		return ";"
	case explode && style == "label":
		return "."
	case in == "path" || in == partHeader:
		return ","
	case explode:
		return ""
	case style == "spaceDelimited":
		return " "
	case style == "pipeDelimited":
		return "|"
	}
	return ","
}

// valuePrefix is the text a path value in style starts with, and
// itemPrefix the text each of its items starts with, as OpenAPI's style
// table writes them: ;id=5 in matrix, ;id=3;id=4 exploded, and .5 in
// label.
func valuePrefix(style, name string, explode bool) (prefix, itemPrefix string) {
	switch {
	case style == "matrix" && explode:
		return ";", name + "="
	case style == "matrix":
		return ";" + name + "=", ""
	case style == "label":
		return ".", ""
	}
	return "", ""
}

// schemaOrContent is the schema of a parameter or header, and how its value is
// read when the spec describes it with content, one media type and its
// schema, instead of a schema alone. OpenAPI allows one or the other, and
// content with exactly one media type.
func (b *builder) schemaOrContent(m map[string]any, pointer, label, where string) (schemaAt, Reads) {
	v, hasContent := m["content"]
	if !hasContent {
		return schemaOf(m, pointer, label), 0
	}
	if _, hasSchema := m["schema"]; hasSchema {
		b.problem("%s: %s has both schema and content, but OpenAPI allows only one", where, label)
		return schemaAt{}, 0
	}
	listed, _ := v.(map[string]any)
	if len(listed) != 1 {
		b.problem("%s: %s must have content with exactly one media type", where, label)
		return schemaAt{}, 0
	}
	var schema schemaAt
	var reads Reads
	for mediaType, v := range listed {
		media, _ := v.(map[string]any)
		schema, reads = schemaOf(media, pointer+"/content"+token(mediaType), label), readsOf(mediaType)
	}
	return schema, reads
}

// readsOf is how a value of the media type is read: as a form, as JSON,
// or as text.
func readsOf(mediaType string) Reads {
	switch mt := strings.ToLower(mediaType); {
	case mt == "application/x-www-form-urlencoded":
		return ReadsForm
	case isJSON(mt):
		return ReadsJSON
	}
	return ReadsText
}

// queryString reads a parameter that is the whole query string. OpenAPI
// 3.2 says it has content with exactly one media type, which says how the
// query string is read; nil when it has not.
func (b *builder) queryString(p *param, m map[string]any, pointer, where string) *param {
	if _, has := m["content"]; !has {
		b.problem("%s: the querystring parameter %s must have content with exactly one media type", where, p.name)
		return nil
	}
	p.schema, p.whole = b.schemaOrContent(m, pointer, inQueryString+" "+p.name, where)
	if p.whole == 0 {
		return nil
	}
	return p
}

// wholeQuery refuses what OpenAPI 3.2 forbids: more than one
// parameter for the whole query string, or one beside query parameters.
// It returns how the query string is read, 0 when no parameter
// describes it.
func (b *builder) wholeQuery(params []param, where string) Reads {
	var whole, query int
	var reads Reads
	for _, p := range params {
		switch {
		case p.whole != 0:
			whole++
			reads = p.whole
		case p.in == "query":
			query++
		}
	}
	switch {
	case whole > 1:
		b.problem("%s: only one querystring parameter may describe the query string", where)
	case whole == 1 && query > 0:
		b.problem("%s: a querystring parameter cannot sit beside query parameters", where)
	}
	return reads
}

// security is the method's own list of ways to log in, or the spec's.
func (b *builder) security(op map[string]any) [][]credential {
	v, ok := op["security"]
	if !ok {
		v, _ = b.at("/security")
	}
	list, _ := v.([]any)
	var ways [][]credential
	for _, item := range list {
		requirement, _ := item.(map[string]any)
		var way []credential
		for _, name := range slices.Sorted(maps.Keys(requirement)) {
			if cred := b.schemes[name]; cred != nil {
				way = append(way, *cred)
			}
		}
		if len(way) == 0 {
			// A way that needs nothing: the route is open to all.
			return nil
		}
		ways = append(ways, way)
	}
	return ways
}

func (b *builder) bodySpec(m map[string]any, pointer, where, what string) *bodySpec {
	listed, ok := m["content"].(map[string]any)
	if !ok {
		return nil
	}
	body := &bodySpec{}
	for _, mediaType := range slices.Sorted(maps.Keys(listed)) {
		media, _ := listed[mediaType].(map[string]any)
		mark, marked := media["x-hotline-body"]
		b.use(pointer+"/content"+token(mediaType), "x-hotline-body")
		if marked && mark != "json" && mark != "xml" {
			b.problem("%s: x-hotline-body of %s %s must be json or xml", where, what, mediaType)
		}
		at := pointer + "/content" + token(mediaType)
		ct := content{
			mediaType: mediaType,
			json:      mark == "json",
			xmlMark:   mark == "xml",
			schema:    schemaOf(media, at, what+" "+mediaType),
		}
		summary := b.summarize(&ct, where)
		ct.fields = b.fields(summary, ct.schema.pointer)
		// XML is read by the schema's shape, built only where a body can
		// be XML: by the mark, by its type, or by a wildcard type.
		if ct.xmlMark || splitter.IsXML(strings.ToLower(mediaType)) || strings.Contains(mediaType, "*") {
			ct.xml = xmlBody(summary, b.xmls)
		}
		if strings.EqualFold(mediaType, multipartForm) {
			ct.multipart = b.partRulesOf(media, summary, ct.schema.pointer)
		}
		// A body is read as a form by the call's content type, which a
		// wildcard type here may match, so every content has its shape.
		ct.form = formShape(summary, b.forms)
		body.content = append(body.content, ct)
	}
	return body
}

func (b *builder) response(marks map[string]map[string]mark, m map[string]any, pointer, where, code string) *response {
	r := &response{body: b.bodySpec(m, pointer, where, "the "+code+" response")}
	headers, _ := m["headers"].(map[string]any)
	for _, name := range slices.Sorted(maps.Keys(headers)) {
		if strings.EqualFold(name, "Content-Type") {
			continue
		}
		h, hp := b.object(headers[name], pointer+"/headers"+token(name), where)
		b.redactMark(marks, where, "response", name, h)
		b.use(hp, "x-hotline-redact", "x-hotline-record")
		if _, marked := h["x-hotline-record"]; marked {
			b.problem("%s: x-hotline-record on the %s response header %s: a mark goes only on a header of the call", where, code, name)
		}
		required, _ := h["required"].(bool)
		label := "the " + code + " response header " + name
		if style := str(h, "style"); style != "" && !slices.Contains(allowedStyles(partHeader), style) {
			b.problem("%s: %s has style %s, but a header's style is simple", where, label, style)
		}
		explode, _ := h["explode"].(bool)
		schema, reads := b.schemaOrContent(h, hp, label, where)
		header := param{name: name, in: partHeader, required: required, schema: schema, contentReads: reads}
		if reads == 0 {
			header.explode, header.itemSeparator, header.objectWrittenNameEqualsValue = explode, ",", explode
		}
		r.headers = append(r.headers, header)
	}
	r.check = b.responseCheck(r, where)
	r.itemSchemas = b.itemSchemas(m, pointer, where, code)
	return r
}

// redactMark reads the x-hotline-redact mark of the value named name, which lives
// in in, from m, the parameter or header once any $ref is followed. A
// cookie has no entry: cookies are never recorded.
func (b *builder) redactMark(marks map[string]map[string]mark, where, in, name string, m map[string]any) {
	value, marked := m["x-hotline-redact"]
	if !marked || name == "" {
		return
	}
	if in == inQueryString {
		b.problem("%s: x-hotline-redact on the querystring parameter %s: its values are redacted by name, or whole when it is JSON or text", where, name)
		return
	}
	var found mark
	switch value {
	case true:
		found = redact
	case false:
		found = keep
	default:
		b.problem("%s: x-hotline-redact on %s must be true or false", where, name)
		return
	}
	if in != "path" && in != "query" {
		name = strings.ToLower(name)
	}
	if byName, ok := marks[in]; ok {
		byName[name] = found
	}
}
