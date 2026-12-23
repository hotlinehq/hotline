package specdiff

// who says which programs a change can break: those that send a part to the vendor, and
// those that read it. The same type says who uses a part, so a change breaks a program
// when both have somebody in common.
//
// This is the whole table of what breaks a program (Peter, 2026-12-23: "can you copy
// those rules from oas diff"). oasdiff, github.com/oasdiff/oasdiff, has 311 rules for it.
// Most say the same for each place in a spec: what a program sends may not get narrower,
// what it reads may not get wider, and what it uses may not go away.
type who int

const (
	nobody  who = 0
	senders who = 1
	readers who = 2
	anybody     = senders | readers

	// narrower is a change that allows less than before, and wider one that allows more.
	narrower = senders
	wider    = readers
)

// other is who is at the other end: what a program sends, the vendor reads.
func (w who) other() who {
	return w&senders<<1 | w&readers>>1
}

// place says what a part of a spec is, and so what its keys mean.
type place int

const (
	// asWhole is a part that is compared as one: a text, a number, or what we know nothing of.
	asWhole place = iota
	inInfo
	inServer
	inPathItem
	inOperation
	inParameter
	inBody
	inResponse
	inMedia
	inEncoding
	inScheme
	inFlows
	inFlow
	inSchema
	inAsyncAPI
	inChannel
	inAsyncOperation
	inReply
	inMessage
)

// shape says how the parts under a key are found again in the other version.
type shape int

const (
	// one is a single part.
	one shape = iota
	// named is a map from names to parts.
	named
	// listed is a list whose order says nothing.
	listed
	// ordered is a list whose order counts.
	ordered
	// open is a schema that allows anything when it is not there.
	open
	// openNamed is a map from names to such schemas.
	openNamed
	// highest and lowest are limits.
	highest
	lowest
	// turned is a yes or no, which is no when it is not there.
	turned
	// elsewhere is compared together with other keys.
	elsewhere
)

// rule is about one key of a place.
type rule struct {
	inside place
	as     shape
	// noun is what a reader calls the part, its key when empty.
	noun string
	// hidden leaves the noun out of the way to what is in the part.
	hidden bool
	// to is who uses what is in the part, those who use the part around it when nobody.
	to who
	// flips has senders and readers change places.
	flips bool
	// added, removed and changed are who such a change can break. For a yes or no, added
	// is for a yes, and removed for a no.
	added, removed, changed who
}

func rules() map[place]map[string]rule {
	schemas := map[string]rule{
		"type": {as: elsewhere}, "enum": {as: elsewhere}, "const": {as: elsewhere},
		"properties": {as: elsewhere}, "required": {as: elsewhere},

		"maxLength": {as: highest}, "maxItems": {as: highest}, "maxProperties": {as: highest}, "maxContains": {as: highest},
		"maximum": {as: highest}, "exclusiveMaximum": {as: highest},
		"minLength": {as: lowest}, "minItems": {as: lowest}, "minProperties": {as: lowest}, "minContains": {as: lowest},
		"minimum": {as: lowest}, "exclusiveMinimum": {as: lowest},

		"additionalProperties":  {inside: inSchema, as: open, noun: "any other field"},
		"unevaluatedProperties": {inside: inSchema, as: open, noun: "any other field"},
		"patternProperties":     {inside: inSchema, as: openNamed, noun: "each field named like"},
		"propertyNames":         {inside: inSchema, as: open, noun: "each field name"},
		"items":                 {inside: inSchema, as: open, noun: "each item"},
		"unevaluatedItems":      {inside: inSchema, as: open, noun: "any other item"},
		"additionalItems":       {inside: inSchema, as: open, noun: "any other item"},
		"contentSchema":         {inside: inSchema, as: open, noun: "what is in the text"},
		"dependentSchemas":      {inside: inSchema, as: openNamed, noun: "with the field"},
		"then":                  {inside: inSchema, as: open},
		"else":                  {inside: inSchema, as: open},
		"schema":                {inside: inSchema, as: open, hidden: true},

		"allOf":       {inside: inSchema, as: listed, noun: "part", added: narrower, removed: wider},
		"anyOf":       {inside: inSchema, as: listed, noun: "choice", added: wider, removed: narrower},
		"oneOf":       {inside: inSchema, as: listed, noun: "choice", added: wider, removed: narrower},
		"prefixItems": {inside: inSchema, as: ordered, noun: "item", added: narrower, removed: wider},
		"contains":    {inside: inSchema, noun: "an item", added: narrower, removed: wider},
		"not":         {inside: inSchema, noun: "what is not allowed", flips: true, added: narrower, removed: wider},
		"if":          {inside: inSchema, to: anybody, added: narrower, removed: wider},
		"$defs":       {inside: inSchema, as: named, noun: "schema"},
		"definitions": {inside: inSchema, as: named, noun: "schema"},

		"nullable": {as: turned, added: wider, removed: narrower},
		"readOnly": {as: turned, added: senders}, "writeOnly": {as: turned, added: readers}, "uniqueItems": {as: turned, added: narrower, removed: wider},
	}
	for _, name := range []string{"pattern", "format", "multipleOf", "contentEncoding", "contentMediaType", "dependentRequired"} {
		schemas[name] = rule{added: narrower, removed: wider, changed: anybody}
	}
	bodies := map[string]rule{
		"required": {as: turned, added: narrower, removed: wider},
		"content":  {inside: inMedia, as: named, noun: "content type", removed: anybody},
	}
	parameters := map[string]rule{
		"schema": {inside: inSchema, as: open, hidden: true},
	}
	for _, name := range []string{"in", "style", "explode", "allowReserved", "allowEmptyValue"} {
		parameters[name] = rule{added: anybody, removed: anybody, changed: anybody}
	}
	encoding := rule{inside: inEncoding, as: named, noun: "encoding of"}
	encodings := map[string]rule{
		"encoding":    encoding,
		"contentType": {added: anybody, removed: anybody, changed: anybody},
		"headers":     {inside: inParameter, as: named, noun: "header", removed: anybody},
	}
	for name, one := range parameters {
		if name != "schema" {
			encodings[name] = one
		}
	}
	for name, one := range bodies {
		parameters[name] = one
	}
	schemes := map[string]rule{}
	for _, name := range []string{"type", "name", "in", "scheme", "openIdConnectUrl"} {
		schemes[name] = rule{changed: anybody}
	}
	schemes["flows"] = rule{inside: inFlows}
	flow := map[string]rule{}
	for _, name := range []string{"authorizationUrl", "deviceAuthorizationUrl", "tokenUrl", "refreshUrl"} {
		flow[name] = rule{removed: anybody, changed: anybody}
	}
	for _, name := range []string{"scopes", "availableScopes"} {
		flow[name] = rule{as: named, noun: "permission", removed: anybody}
	}
	flows := map[string]rule{}
	for _, name := range []string{"implicit", "password", "clientCredentials", "authorizationCode", "deviceAuthorization"} {
		flows[name] = rule{inside: inFlow, removed: anybody}
	}
	return map[place]map[string]rule{
		inInfo:      {},
		inServer:    {"security": {as: elsewhere}},
		inPathItem:  itemRules(),
		inOperation: operationRules(),
		inParameter: parameters,
		inBody:      bodies,
		inResponse: {
			"headers": {inside: inParameter, as: named, noun: "header", removed: anybody},
			"content": bodies["content"],
		},
		inMedia: {
			"schema":     {inside: inSchema, as: open, hidden: true},
			"itemSchema": {inside: inSchema, as: open, noun: "each item"},
			"encoding":   encoding,
		},
		inEncoding: encodings,
		inScheme:   schemes,
		inFlows:    flows,
		inFlow:     flow,
		inSchema:   schemas,
		inAsyncAPI: {
			"operations": {inside: inAsyncOperation, as: named, noun: "operation", removed: anybody},
			"messages":   {inside: inMessage, as: named, noun: "message"},
		},
		inChannel: {
			"messages": {as: elsewhere},
		},
		inAsyncOperation: {
			"security": {as: elsewhere},
			"action":   {changed: anybody},
			"messages": {inside: inMessage, as: listed, noun: "message", removed: anybody},
			"reply":    {inside: inReply, flips: true, removed: anybody},
		},
		inReply: {
			"messages": {inside: inMessage, as: listed, noun: "message", removed: anybody},
		},
		inMessage: {
			"payload":     {inside: inSchema, as: open, hidden: true},
			"headers":     {inside: inSchema, as: open},
			"contentType": {added: anybody, removed: anybody, changed: anybody},
		},
	}
}

// methods are the calls a path can have by name.
func methods() []string {
	return []string{"get", "put", "post", "delete", "options", "head", "patch", "trace", "query"}
}

// itemRules leave out what is compared with each call.
func itemRules() map[string]rule {
	item := map[string]rule{"servers": {as: elsewhere}, "parameters": {as: elsewhere}, "additionalOperations": {as: elsewhere}}
	for _, method := range methods() {
		item[method] = rule{as: elsewhere}
	}
	return item
}

func operationRules() map[string]rule {
	return map[string]rule{
		"servers": {as: elsewhere}, "parameters": {as: elsewhere}, "security": {as: elsewhere}, "callbacks": {as: elsewhere},
		"responses":   {as: elsewhere},
		"requestBody": {inside: inBody, noun: "request body", to: senders, removed: anybody},
		"x-async-api": {inside: inAsyncAPI, noun: "messages", hidden: true},
	}
}
