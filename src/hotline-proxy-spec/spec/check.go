package spec

import (
	"cmp"
	"fmt"
	"maps"
	"mime"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"

	"hotline-proxy-spec/internal/splitter"
)

// Finding is one thing a check found: the part of the call, the place in it,
// the rule it broke and what the spec expects. It never holds a value from
// the call.
type Finding struct {
	Part     string
	Place    string
	Rule     string
	Expected string
}

// RuleErrorsCut is the rule of the finding a check adds last when it
// stopped collecting mistakes near its limit, so the findings before it are
// only the first ones it found. The record does not show it as a finding:
// it says the total was cut (Peter, 2026-12-05, PR 2 Q3). It travels as a
// finding, not a flag beside the list, so it keeps the part of the
// findings it cut: an api that leaves that part out of its checks drops it
// with them. A reader that keeps only some findings by rule must decide
// whether it keeps this one too, as the names of a multipart form don't.
const RuleErrorsCut = "errors_cut"

// Body is the copy of a body the proxy kept for the checks.
type Body struct {
	Data []byte
	// TooLarge says the body was longer than the copy.
	TooLarge bool
	// Unsent says the body never went to the vendor whole: the vendor
	// answered, or the call broke off, before the proxy had read all of
	// it from the app. The copy then holds only its start, so the body is
	// not judged; its content type still is (Peter, 2026-12-14).
	Unsent bool
	// Parts, when not nil, is a multipart/form-data body read part by part
	// as it passed, as ReadAsFormParts says; Data is then empty.
	Parts *FormParts
}

// Exchange is a finished call, as the checks see it.
type Exchange struct {
	Method      string
	EscapedPath string
	RawQuery    string
	Header      http.Header
	Body        Body
	// Action is what the request body names as the action, from
	// BodyAction, for a spec that picks routes by a body field.
	Action string
	// Status is 0 when no response came.
	Status         int
	ResponseHeader http.Header
	ResponseBody   Body
}

// Checked is what the checks found on each side, and why some checks were
// left out, if any were.
type Checked struct {
	Request  []Finding
	Response []Finding
	Skipped  string
	// Copied are the marked fields of both bodies.
	Copied []Field
	// ShownFileNames are the marks inside a choice, of a multipart
	// request's files, whose choice the call matched.
	ShownFileNames []ShownFileName
}

// checks are what the spec says about one route: its parameters, who may
// call it, its body and its responses.
type checks struct {
	params []param
	// wholeQuery is how the whole query string is read, when a parameter
	// describes it; 0 when none does.
	wholeQuery Reads
	// security lists the ways to log in, any one of which is enough. Nil
	// or a way with no credentials means none is needed.
	security [][]credential
	body     *bodySpec
	// responses are by status: "200", "2XX" or "default". Nil when the spec
	// lists none, so responses are not checked.
	responses map[string]*response
	// request checks the parameters, login and body against the schemas.
	request RequestCheck
	// marks hold the x-hotline-redact marks by where the value lives
	// ("path", "query", "header" and "response") and then by name. Header
	// names are lower case.
	marks map[string]map[string]mark
	// messages are the WebSocket messages each side may send, for a route
	// that answers 101 with x-async-api; nil otherwise.
	messages *Messages
	// knownHeaders are the names, in lower case, of the route's header
	// parameters, and knownCookies the names of the cookies its cookie
	// parameters read: an object cookie read one cookie per property reads
	// its properties. A header or cookie outside them is reported as unknown.
	knownHeaders, knownCookies map[string]bool
	// queryObjects are the query names an object query parameter written
	// one name per property reads, each with the parameter's name; and
	// freeFormQuery the name of a free-form one, which reads every name.
	queryObjects  map[string]string
	freeFormQuery string
}

type param struct {
	name     string
	in       string
	required bool
	// deepObject reads an object from name[key]=value query pairs.
	deepObject bool
	explode    bool
	// valuePrefix is the text a path value starts with, taken off before
	// it is read: ;id= or ; for matrix, . for label.
	valuePrefix string
	// itemSeparator is the text between a list's items inside one value:
	// a comma, a space, |, or ; or . for an exploded matrix or label
	// value. Empty when the name comes once per item.
	itemSeparator string
	// itemPrefix is the text each item starts with, taken off before it
	// is read: id= in an exploded matrix value, ;id=3;id=4.
	itemPrefix string
	// objectWrittenNameEqualsValue says an object is written R=100,G=200
	// rather than R,100,G,200.
	objectWrittenNameEqualsValue bool
	// whole is how the whole query string is read, for a parameter in
	// querystring; 0 for any other.
	whole Reads
	// contentReads is how the value of a parameter described with content
	// is read; 0 for one described with a schema.
	contentReads Reads
	// decode says a cookie's value is percent-decoded: style form.
	decode bool
	schema schemaAt
	// record names the record attribute a header is copied to, when the
	// spec marks it x-hotline-record.
	record string
}

type credential struct {
	in   string
	name string
}

type bodySpec struct {
	required bool
	content  []content
}

type content struct {
	mediaType string
	// json is set when the spec marks the type x-hotline-body: json, for a
	// vendor's own name for JSON.
	json bool
	// xmlMark is set when the spec marks the type x-hotline-body: xml.
	xmlMark bool
	// xml is how the body is read as XML; nil when it can't be XML.
	xml *splitter.XMLBody
	// form is how a form or multipart/form-data body is read; nil for
	// any other type.
	form *splitter.FormShape
	// schema is not found when the spec gives the type but no schema.
	schema schemaAt
	// forEngine is the schema as the engine is given it, made once, so a
	// problem with it is reported once; nil when there is none.
	forEngine Schema
	// fields are the body fields marked x-hotline-record.
	fields []field
	// multipart is what a multipart/form-data content says about its
	// parts; nil for any other type.
	multipart *partRules
}

type response struct {
	headers []param
	body    *bodySpec
	// check checks the headers and body against the schemas.
	check ResponseCheck
	// itemSchemas are the item schemas of the streamed media types whose content gives
	// an itemSchema, by media type, lower case; nil when none does.
	itemSchemas map[string]*ItemSchema
}

const (
	partBody   = "body"
	partHeader = "header"
	partStatus = "status"
	// inQueryString is the in of a parameter for the whole query string.
	// Its findings have part query.
	inQueryString = "querystring"
	whole         = "$"
)

// Check checks a finished call against the spec, both sides. A call with
// no route is not checked.
func (s *Spec) Check(e Exchange) Checked {
	found := s.Find(e)
	return s.CheckRequest(found, e).With(s.CheckResponse(found, e))
}

// With joins the check of a request with the check of its response. When both
// left part out, the request's reason is kept.
func (c Checked) With(response Checked) Checked {
	c.Response = response.Response
	c.Copied = append(c.Copied, response.Copied...)
	c.Skipped = cmp.Or(c.Skipped, response.Skipped)
	return c
}

// CheckRequest checks the request side of a call, on the route Find found:
// its parameters, login and body. It can run as soon as the request has
// been sent (Peter, 2026-10-31).
func (s *Spec) CheckRequest(found Route, e Exchange) Checked {
	r := found.r
	if r.segments == nil {
		return Checked{Skipped: "no_spec_route"}
	}
	appQuery := s.appQuery(r, e.RawQuery)
	c := Checked{
		Request: r.checks.request.Params(e.EscapedPath, appQuery, e.Header),
		Copied:  r.checks.copiedHeaders(e.Header),
	}
	c.Request = append(c.Request, r.checks.unknownQuery(appQuery)...)
	query, _ := url.ParseQuery(e.RawQuery)
	cookies := splitter.Cookies(e.Header)
	c.Request = append(c.Request, s.unknownHeaders(r, e.Header)...)
	c.Request = append(c.Request, s.unknownCookies(r, cookies, e.Header)...)
	c.Request = append(c.Request, r.checks.loggedIn(e.Header, query, cookies)...)
	findings, skipped, contentIndex, reads := r.checks.body.gate(e.Header.Get("Content-Type"), e.Body)
	c.Request = append(c.Request, findings...)
	c.Skipped = skipped
	var copied []Field
	switch reads {
	case 0:
		return c
	case ReadsFormParts:
		return r.checks.checkParts(c, contentIndex, *e.Body.Parts)
	}
	findings, copied = r.checks.request.Body(contentIndex, reads, e.Body.Data)
	c.Request = append(c.Request, findings...)
	c.Copied = append(c.Copied, copied...)
	return c
}

// checkParts checks a multipart body read part by part: each property's
// text parts, or its JSON part, against the property's schema, then the
// names of all the parts that came, and the types of the file parts.
func (c *checks) checkParts(checked Checked, contentIndex ContentIndex, parts FormParts) Checked {
	if parts.Broken {
		checked.Request = append(checked.Request, Finding{Part: partBody, Place: whole, Rule: "multipart"})
		return checked
	}
	ct := c.body.content[contentIndex]
	rules := ct.multipart
	var properties []FormProperty
	for _, p := range parts.Files {
		properties = append(properties, FormProperty{Name: propertyOf(p.Name), Unchecked: UncheckedFile})
	}
	for _, group := range textByProperty(parts) {
		property := FormProperty{Name: group.property}
		switch value, isJSON := rules.jsonValue(group); {
		case slices.ContainsFunc(group.parts, func(p FormPart) bool { return p.TooLarge }):
			checked.Skipped = cmp.Or(checked.Skipped, "body_too_large")
			property.Unchecked = UncheckedTooLarge
		case isJSON:
			property.JSON = value
		default:
			property.Text = group.parts
		}
		properties = append(properties, property)
	}
	findings, copied, shown := c.request.FormBody(contentIndex, properties)
	checked.Request = append(checked.Request, findings...)
	checked.Copied = append(checked.Copied, copied...)
	checked.ShownFileNames = shown
	checked.Request = append(checked.Request, rules.fileFindings(parts.Files)...)
	return checked
}

// CheckResponse checks the response side of a call, on the route Find found: its
// status, headers and body. It can run as soon as the response has arrived
// (Peter, 2026-10-31).
func (s *Spec) CheckResponse(found Route, e Exchange) Checked {
	r := found.r
	if r.segments == nil {
		return Checked{Skipped: "no_spec_route"}
	}
	var c Checked
	if e.Status == 0 || r.checks.responses == nil {
		return c
	}
	rp := r.checks.response(e.Status)
	if rp == nil {
		c.Response = []Finding{{Part: partStatus, Place: strconv.Itoa(e.Status), Rule: "not_in_spec"}}
		return c
	}
	c.Response = rp.check.Headers(e.ResponseHeader)
	if mt, _, _ := mime.ParseMediaType(e.ResponseHeader.Get("Content-Type")); sequential(mt) {
		// A stream with an itemSchema is checked stream item by stream item, by ItemSchema.
		if rp.itemSchemas[mt] == nil {
			c.Skipped = "streaming"
		}
		return c
	}
	findings, skipped, contentIndex, reads := rp.body.gate(e.ResponseHeader.Get("Content-Type"), e.ResponseBody)
	c.Response = append(c.Response, findings...)
	c.Skipped = skipped
	if reads != 0 {
		findings, copied := rp.check.Body(contentIndex, reads, e.ResponseBody.Data)
		c.Response = append(c.Response, findings...)
		c.Copied = copied
	}
	return c
}

func (c *checks) response(status int) *response {
	for _, key := range []string{strconv.Itoa(status), fmt.Sprintf("%dXX", status/100), "default"} {
		if rp, ok := c.responses[key]; ok {
			return rp
		}
	}
	return nil
}

// appQuery is the app's own part of a raw query: the pairs of the
// proxy's own names, a login key sent in the query and a word that picks
// the route, are taken out, unless a query parameter has the name. Both
// the parameters and the check for unknown names see this query.
func (s *Spec) appQuery(r route, rawQuery string) string {
	if rawQuery == "" {
		return ""
	}
	var kept []string
	for pair := range strings.SplitSeq(rawQuery, "&") {
		escaped, _, _ := strings.Cut(pair, "=")
		name, _ := url.QueryUnescape(escaped)
		own := s.secretQuery[name] || slices.ContainsFunc(r.words, func(w queryWord) bool { return w.name == name })
		if !own || queryParam(r.checks.params, name) {
			kept = append(kept, pair)
		}
	}
	return strings.Join(kept, "&")
}

// unknownQuery reports query names the spec does not know. With a
// parameter for the whole query string there are none: its schema says
// which names may come.
func (c *checks) unknownQuery(appQuery string) []Finding {
	if c.wholeQuery != 0 {
		return nil
	}
	query, _ := url.ParseQuery(appQuery)
	var findings []Finding
	for _, key := range slices.Sorted(maps.Keys(query)) {
		if c.queryOwner(key) == "" {
			findings = append(findings, Finding{Part: "query", Place: key, Rule: "not_in_spec"})
		}
	}
	return findings
}

// unknownHeaders reports the request headers the route's spec does not
// list, by their names in lower case, never their values (Peter,
// 2026-12-07). The headers HTTP, clients, proxies and tracing add, the
// spec's login headers and its action header are never unknown.
func (s *Spec) unknownHeaders(r route, header http.Header) []Finding {
	var names []string
	for name := range header {
		lower := strings.ToLower(name)
		if !r.checks.knownHeaders[lower] && !standardHeader(lower) && !s.secretHeaders[lower] && !strings.EqualFold(name, s.actionHeader) {
			names = append(names, lower)
		}
	}
	slices.Sort(names)
	findings := make([]Finding, len(names))
	for i, name := range names {
		findings[i] = Finding{Part: partHeader, Place: name, Rule: "not_in_spec"}
	}
	return findings
}

// unknownCookies reports the cookies the route's spec does not list, by
// their names, never their values (Peter, 2026-12-07). A cookie the spec's
// security section logs in with is never unknown. Only a cookie written as
// name=value is reported: a bare word in the Cookie header, which Go reads
// as a name with no value, may be a token, and is not written to the
// record.
func (s *Spec) unknownCookies(r route, cookies map[string][]string, header http.Header) []Finding {
	named := map[string]bool{}
	for _, line := range header.Values("Cookie") {
		for part := range strings.SplitSeq(line, ";") {
			if name, _, written := strings.Cut(strings.TrimSpace(part), "="); written {
				named[name] = true
			}
		}
	}
	var findings []Finding
	for _, name := range slices.Sorted(maps.Keys(cookies)) {
		if named[name] && !r.checks.knownCookies[name] && !s.loginCookies[name] {
			findings = append(findings, Finding{Part: "cookie", Place: name, Rule: "not_in_spec"})
		}
	}
	return findings
}

// standardHeader says whether a request header, in lower case, is one that
// HTTP itself, clients, proxies, the proxy's ingresses or tracing add, so
// no spec lists it and it is never unknown (Peter, 2026-12-07, Q1 B).
// Accept, Content-Type and Authorization are here too, as OpenAPI says a
// spec does not list them as parameters.
func standardHeader(name string) bool {
	switch name {
	case "host", "user-agent", "accept", "accept-encoding", "accept-language", "accept-charset",
		"content-type", "content-length", "content-encoding", "content-language",
		"transfer-encoding", "te", "trailer", "connection", "keep-alive", "upgrade", "expect",
		"cache-control", "pragma", "date", "origin", "referer", "range",
		"via", "forwarded", "proxy-authorization", "proxy-connection",
		"traceparent", "tracestate", "baggage",
		"authorization", "cookie":
		return true
	}
	for _, prefix := range []string{"if-", "x-forwarded-", "sec-websocket-"} {
		if strings.HasPrefix(name, prefix) {
			return true
		}
	}
	return false
}

// queryHasNames says whether the query is read name by name: false for a
// query string read whole as JSON or text.
func (c *checks) queryHasNames() bool {
	return c.wholeQuery == 0 || c.wholeQuery == ReadsForm
}

// queryParam says whether a query parameter has the name, or reads it
// as name[key].
func queryParam(params []param, key string) bool {
	for _, p := range params {
		if p.in == "query" && (p.name == key || p.deepObject && strings.HasPrefix(key, p.name+"[")) {
			return true
		}
	}
	return false
}

// queryOwner is the name of the query parameter that reads the query name
// key: the one of that name, a deepObject one it is written inside, an
// object one written one name per property, or a free-form one. Empty
// when none does.
func (c *checks) queryOwner(key string) string {
	for _, p := range c.params {
		if p.in == "query" && (p.name == key || p.deepObject && strings.HasPrefix(key, p.name+"[")) {
			return p.name
		}
	}
	if owner, ok := c.queryObjects[key]; ok {
		return owner
	}
	return c.freeFormQuery
}

// loggedIn reports the credentials of the first way to log in when no way
// is complete. Only whether a credential is there is checked, never its
// value.
func (c *checks) loggedIn(header http.Header, query url.Values, cookies map[string][]string) []Finding {
	if len(c.security) == 0 {
		return nil
	}
	var first []Finding
	for i, way := range c.security {
		var missing []Finding
		for _, cred := range way {
			if !cred.present(header, query, cookies) {
				missing = append(missing, Finding{Part: cred.in, Place: cred.name, Rule: "required"})
			}
		}
		if len(missing) == 0 {
			return nil
		}
		if i == 0 {
			first = missing
		}
	}
	return first
}

func (cred credential) present(header http.Header, query url.Values, cookies map[string][]string) bool {
	switch cred.in {
	case "query":
		return query.Has(cred.name)
	case "cookie":
		_, ok := cookies[cred.name]
		return ok
	}
	return header.Get(cred.name) != ""
}

// gate makes the checks of a body that need no schema: whether the spec
// lists a body here, whether one is required, and whether its content type
// is one the spec lists. It returns the place of the content to check the
// body as and how to read it, 0 when the body is not checked. A body that
// cannot be read, is too large to check, or was not sent whole, is
// skipped, and the reason returned.
func (b *bodySpec) gate(contentType string, body Body) (findings []Finding, skipped string, contentIndex ContentIndex, reads Reads) {
	empty := len(body.Data) == 0 && !body.TooLarge && body.Parts == nil
	switch {
	case b == nil && empty:
		return nil, "", 0, 0
	case b == nil:
		return []Finding{{Part: partBody, Place: whole, Rule: "not_in_spec"}}, "", 0, 0
	case empty && body.Unsent:
		// An empty copy of a body cut short is not a missing body: the
		// content type below is still checked.
	case empty && b.required:
		return []Finding{{Part: partBody, Place: whole, Rule: "required"}}, "", 0, 0
	case empty:
		return nil, "", 0, 0
	}
	mediaType, _, err := mime.ParseMediaType(contentType)
	if err != nil {
		mediaType = ""
	}
	c, i := b.find(mediaType)
	if c == nil {
		listed := make([]string, len(b.content))
		for i, c := range b.content {
			listed[i] = c.mediaType
		}
		return []Finding{{Part: partBody, Place: whole, Rule: "content_type", Expected: strings.Join(listed, ", ")}}, "", 0, 0
	}
	if body.Unsent {
		return nil, "body_not_sent", 0, 0
	}
	reads = c.reads(mediaType, body)
	switch {
	case reads == 0:
		return nil, "unsupported_content_type", 0, 0
	case body.TooLarge:
		return nil, "body_too_large", 0, 0
	}
	return nil, "", i, reads
}

// find picks the content for a media type: the exact type first, then
// type/* and */*. It returns the content and its place in the list.
func (b *bodySpec) find(mediaType string) (*content, ContentIndex) {
	major, _, _ := strings.Cut(mediaType, "/")
	for _, want := range []string{mediaType, major + "/*", "*/*"} {
		for i, c := range b.content {
			// The spec may write the type with parameters, such as
			// application/json; charset=utf-8: they never tell types apart.
			if listed, _, _ := strings.Cut(c.mediaType, ";"); strings.EqualFold(strings.TrimSpace(listed), want) {
				return &b.content[i], ContentIndex(i)
			}
		}
	}
	return nil, -1
}

// reads is how a body of this content, sent as mediaType, is read; 0
// when it can't be. A multipart/form-data content is read only part by
// part, as the body passed.
func (c *content) reads(mediaType string, body Body) Reads {
	switch {
	case c.multipart != nil && body.Parts != nil:
		return ReadsFormParts
	case c.multipart != nil:
		return 0
	case c.xmlMark || !c.json && splitter.IsXML(mediaType) && c.xml != nil:
		return ReadsXML
	case c.json || isJSON(mediaType):
		return ReadsJSON
	case mediaType == "application/x-www-form-urlencoded":
		return ReadsForm
	}
	return 0
}

func isJSON(mediaType string) bool {
	return mediaType == "application/json" || strings.HasSuffix(mediaType, "+json")
}
