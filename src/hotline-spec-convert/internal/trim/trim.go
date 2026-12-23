// Package trim leaves in an OpenAPI 3.2 file only what the proxy reads, so that a
// proxy gets and loads less (Peter, 2026-12-23). It stays a valid OpenAPI file.
package trim

import (
	"slices"
	"strings"

	"go.yaml.in/yaml/v3"

	"hotline-spec-convert/internal/yamldoc"
)

// place says what a part of the file is, and so which of its keys stay.
type place int

const (
	// whole is a part that stays as it is.
	whole place = iota
	inDocument
	inInfo
	inServer
	inVariable
	inComponents
	inPathItem
	inOperation
	inParameter
	inBody
	inResponse
	inMedia
	inEncoding
	inScheme
	inAsyncAPI
	inAsyncOperation
	inMessage
	inCorrelationID
	inSchema
	// named is added to a place for a map from names to such parts.
	named place = 100
)

// kept gives the keys of each place that stay, and what each holds. The parts of a
// list are those of the place itself. A schema is not here, as it may have keywords
// that OpenAPI does not know.
func kept() map[place]map[string]place {
	return map[place]map[string]place{
		inDocument: {
			"openapi": whole, "info": inInfo, "servers": inServer, "paths": named + inPathItem, "components": inComponents,
			"security": whole, "jsonSchemaDialect": whole, "$self": whole,
		},
		inInfo:     {"title": whole, "version": whole},
		inServer:   {"url": whole, "name": whole, "variables": named + inVariable},
		inVariable: {"enum": whole, "default": whole},
		inComponents: {
			"schemas": named + inSchema, "responses": named + inResponse, "parameters": named + inParameter, "requestBodies": named + inBody,
			"headers": named + inParameter, "securitySchemes": named + inScheme, "pathItems": named + inPathItem, "mediaTypes": named + inMedia,
			"x-async-api": inAsyncAPI,
		},
		inPathItem: {
			"$ref": whole, "servers": inServer, "parameters": inParameter, "get": inOperation, "put": inOperation, "post": inOperation,
			"delete": inOperation, "options": inOperation, "head": inOperation, "patch": inOperation, "trace": inOperation, "query": inOperation,
			"additionalOperations": named + inOperation,
		},
		inOperation: {
			"servers": inServer, "parameters": inParameter, "requestBody": inBody, "responses": named + inResponse, "security": whole,
			"x-async-api": inAsyncAPI,
		},
		inParameter: {
			"$ref": whole, "name": whole, "in": whole, "required": whole, "style": whole, "explode": whole, "allowReserved": whole,
			"allowEmptyValue": whole, "schema": inSchema, "content": named + inMedia,
		},
		inBody:     {"$ref": whole, "required": whole, "content": named + inMedia},
		inResponse: {"$ref": whole, "headers": named + inParameter, "content": named + inMedia},
		inMedia: {
			"$ref": whole, "schema": inSchema, "itemSchema": inSchema, "encoding": named + inEncoding, "prefixEncoding": inEncoding, "itemEncoding": inEncoding,
		},
		inEncoding: {
			"contentType": whole, "headers": named + inParameter, "style": whole, "explode": whole, "allowReserved": whole,
			"encoding": named + inEncoding, "prefixEncoding": inEncoding, "itemEncoding": inEncoding,
		},
		inScheme: {
			"$ref": whole, "type": whole, "name": whole, "in": whole, "scheme": whole, "bearerFormat": whole, "flows": whole,
			"openIdConnectUrl": whole, "oauth2MetadataUrl": whole,
		},
		// The proxy refuses traits, and a channel or an address of a reply.
		inAsyncAPI: {
			"$ref": whole, "defaultContentType": whole, "operations": named + inAsyncOperation, "messages": named + inMessage,
			"correlationIds": named + inCorrelationID,
		},
		inAsyncOperation: {"$ref": whole, "action": whole, "messages": whole, "reply": whole, "traits": whole},
		inMessage:        {"$ref": whole, "payload": whole, "correlationId": inCorrelationID, "contentType": whole, "schemaFormat": whole, "traits": whole},
		inCorrelationID:  {"$ref": whole, "location": whole},
	}
}

// Told says what File did.
const Told = "what the proxies do not read, such as comments, descriptions and examples: left out"

// File leaves out of a file what the proxy does not read, and says whether there
// was any.
func File(document yamldoc.Document) bool {
	t := trimmer{kept: kept(), referred: map[*yaml.Node]bool{}}
	t.refer(document.Root(), document.Root())
	t.part(document.Root(), inDocument)
	return document.DropComments() || t.trimmed
}

type trimmer struct {
	kept map[place]map[string]place
	// referred are the parts that references point to, and those they are in.
	referred map[*yaml.Node]bool
	trimmed  bool
}

// refer finds what the references in a part of the file point to.
func (t *trimmer) refer(root, node *yaml.Node) {
	if reference := yamldoc.ValueOf(node, "$ref"); reference != nil {
		for _, one := range yamldoc.Way(root, reference.Value) {
			t.referred[one] = true
		}
	}
	for _, one := range node.Content {
		t.refer(root, one)
	}
}

func (t *trimmer) part(node *yaml.Node, here place) {
	if node.Kind == yaml.SequenceNode && here != whole {
		for _, one := range node.Content {
			t.part(one, here)
		}
	}
	if node.Kind != yaml.MappingNode || here == whole {
		return
	}
	var stays []*yaml.Node
	for i := 0; i < len(node.Content); i += 2 {
		key, value := node.Content[i], node.Content[i+1]
		inside, stay := t.inside(here, key.Value)
		if !stay && !t.referred[value] && !hasMark(value) {
			t.trimmed = true
			continue
		}
		t.part(value, inside)
		stays = append(stays, key, value)
	}
	node.Content = stays
	if here == inSchema {
		for _, one := range yamldoc.SchemasIn(node) {
			t.part(one, inSchema)
		}
	}
}

// inside says whether a key of a place stays, and what is in it. A mark of Hotline
// stays wherever it is, so that the check still tells of one that does nothing.
func (t *trimmer) inside(here place, key string) (inside place, stay bool) {
	switch {
	case here == named+inPathItem && strings.HasPrefix(key, "x-"):
		// Of the maps from names, that of the paths alone has keywords too.
		return whole, isMark(key)
	case here >= named:
		return here - named, true
	case isMark(key):
		return whole, true
	case here == inSchema:
		return whole, !yamldoc.Describes(key)
	}
	inside, stay = t.kept[here][key]
	// The check refuses other keys there, such as a misspelt one.
	return inside, stay || here == inAsyncAPI
}

func isMark(key string) bool { return strings.HasPrefix(key, "x-hotline-") }

// hasMark says whether a part has a mark of Hotline somewhere in it.
func hasMark(node *yaml.Node) bool {
	for key, value := range yamldoc.All(node) {
		if isMark(key) || hasMark(value) {
			return true
		}
	}
	return node.Kind == yaml.SequenceNode && slices.ContainsFunc(node.Content, hasMark)
}
