// Package asyncapi writes an AsyncAPI 3 file of WebSockets as OpenAPI 3.2, the one
// form of a spec that Hotline reads (Peter, 2026-12-23). Each address becomes a
// call that answers 101, with its messages under x-async-api (docs/spec-marks.md).
// Each change is told, and what cannot be written without a guess is an error.
package asyncapi

import (
	"bytes"
	"errors"
	"fmt"
	"net/url"
	"strings"

	"go.yaml.in/yaml/v3"

	"hotline-spec-convert/internal/trim"
	"hotline-spec-convert/internal/yamldoc"
)

var (
	// ErrVersion is returned for a version of AsyncAPI other than 3.
	ErrVersion = errors.New("the file is of a version of AsyncAPI that Hotline does not convert: write it as AsyncAPI 3 first, such as with AsyncAPI's own converter")
	// ErrUnclear is returned for what does not say enough, or what no spec of
	// Hotline can say.
	ErrUnclear = yamldoc.ErrUnclear
)

// Convert gives an AsyncAPI 3 file as OpenAPI 3.2, in YAML, and says what changed.
// A file that is no AsyncAPI is left alone: there is no converted file then.
func Convert(file []byte) (converted []byte, changes []string, err error) {
	document := yamldoc.Read(file)
	root := document.Root()
	version := yamldoc.ValueOf(root, "asyncapi")
	if version == nil {
		return nil, nil, nil
	}
	if !strings.HasPrefix(version.Value, "3.") {
		return nil, nil, fmt.Errorf("%w (it is %s)", ErrVersion, version.Value)
	}
	names, err := document.WriteOut()
	if err != nil {
		return nil, nil, err
	}
	plainReferences(root)
	c := converter{
		root:     root,
		mayMark:  bytes.Contains(file, []byte(matchMark)),
		messages: yamldoc.NewMap(), written: map[sent]string{}, sides: map[sent]bool{},
		schemas: yamldoc.NewMap(), moved: map[string]string{}, reached: map[string]bool{},
		schemaNames: map[string]bool{}, messageNames: map[string]bool{}, schemeNames: map[string]bool{},
		schemes: map[*yaml.Node]string{},
		seen:    map[*yaml.Node]bool{}, counts: map[change]int{yamlNames: names}, told: map[string]bool{},
	}
	spec := c.spec()
	if len(c.problems) > 0 {
		return nil, nil, errors.Join(c.problems...)
	}
	changes = append([]string{
		"the file is OpenAPI 3.2.0, and was AsyncAPI " + version.Value + ": each address is a call that answers 101, with its messages under x-async-api",
		"send is what the vendor sends, and receive what the app sends: a file written from the app's side has them the wrong way round",
	}, c.changes()...)
	*root = *spec
	if trim.File(document) {
		changes = append(changes, trim.Told)
	}
	converted, err = document.Bytes()
	return converted, changes, err
}

// plainReferences has the references without the codes a web address may use, such
// as %7B for a bracket.
func plainReferences(node *yaml.Node) {
	if to := yamldoc.ValueOf(node, "$ref"); to != nil && strings.HasPrefix(to.Value, "#") {
		if plain, err := url.PathUnescape(to.Value); err == nil {
			to.Value = plain
		}
	}
	for _, one := range node.Content {
		plainReferences(one)
	}
}

// change is one kind of change that Convert makes.
type change int

const (
	marks change = iota
	mayBeMissing
	noAddress
	samePath
	sameOperation
	ownOperation
	bothSides
	notWebSocket
	notNamed
	notObject
	inHeaders
	olderWords
	besideRef
	yamlNames
)

// changes says what was changed, and in how many places.
func (c *converter) changes() []string {
	var told []string
	for kind, text := range []string{
		marks:         "x-hotline-match added to fields with a fixed value, by which a message gets its name",
		mayBeMissing:  "a message is told from others only by a field that may be missing: without it, it is unknown",
		noAddress:     "a channel without an address: its server's pathname is the address",
		samePath:      "a server's pathname that is the channel's address too: taken once",
		sameOperation: "an operation that says the same as another one of its address: left out",
		ownOperation:  "a message in several operations: in an operation of its own, as nothing tells which one it is for",
		bothSides:     "a message that both sides send: written once for each",
		notWebSocket:  "a channel without a ws or wss server: left out",
		notNamed:      "a channel without operations, so nothing says who sends its messages: they get no names",
		notObject:     "a message that is not a JSON object, such as audio: left out, so the proxies call it unknown",
		inHeaders:     "a correlation id in a header, which a WebSocket message has none of: left out",
		olderWords:    "a schema keyword that OpenAPI 3.2 writes in another way: written so",
		besideRef:     "keywords beside a $ref, which AsyncAPI ignores: left out",
		yamlNames:     "what YAML names with & and uses with * or <<: written out",
	} {
		if count := c.counts[change(kind)]; count > 0 {
			told = append(told, yamldoc.Places(text, count))
		}
	}
	return told
}

type converter struct {
	root *yaml.Node
	// mayMark says that the file may hold marks of its own that name a message.
	mayMark bool
	// messages are those of the new file, and written has their names. sides are
	// those that send a message, whatever names it.
	messages *yaml.Node
	written  map[sent]string
	sides    map[sent]bool
	// schemas are those of the new file, and moved says where a schema of the
	// AsyncAPI file is in it now, by its place.
	schemas *yaml.Node
	moved   map[string]string
	// reached are the places of the shared schemas that are in the new file.
	reached map[string]bool
	// The names taken so far.
	schemaNames, messageNames, schemeNames map[string]bool
	// schemes are the names of the ways to log in.
	schemes  map[*yaml.Node]string
	seen     map[*yaml.Node]bool
	counts   map[change]int
	problems []error
	told     map[string]bool
}

// problem notes what is wrong, once.
func (c *converter) problem(format string, values ...any) {
	if text := fmt.Sprintf(format, values...); !c.told[text] {
		c.told[text] = true
		c.problems = append(c.problems, fmt.Errorf("%w: %s", ErrUnclear, text))
	}
}

// spec writes the whole file anew.
func (c *converter) spec() *yaml.Node {
	c.readSchemas()
	calls := c.calls()
	for _, one := range calls {
		c.addMessages(one)
	}
	var hosts []*yaml.Node
	for _, one := range calls {
		hosts = append(hosts, one.servers...)
	}
	hosts = onlyOnce(hosts)
	schemes, paths := yamldoc.NewMap(), yamldoc.NewMap()
	for _, one := range calls {
		yamldoc.Add(paths, one.path, c.pathItem(one, hosts, schemes))
	}
	// Last, as the messages are read by the places of the old file.
	c.rewriteSchemas()

	components := yamldoc.NewMap()
	if len(c.messages.Content) > 0 {
		inside := yamldoc.NewMap()
		yamldoc.Add(inside, "messages", c.messages)
		yamldoc.Add(components, "x-async-api", inside)
	}
	yamldoc.Add(components, "schemas", c.schemas)
	if len(schemes.Content) > 0 {
		yamldoc.Add(components, "securitySchemes", schemes)
	}
	spec := yamldoc.NewMap()
	yamldoc.Add(spec, "openapi", yamldoc.Text("3.2.0"))
	yamldoc.Add(spec, "info", yamldoc.ValueOf(c.root, "info"))
	yamldoc.Add(spec, "servers", yamldoc.NewList(hosts...))
	yamldoc.Add(spec, "paths", paths)
	yamldoc.Add(spec, "components", components)
	copyKeys(spec, c.root)
	return spec
}

// part is a part of the AsyncAPI file and its place in it, such as
// #/channels/live.
type part struct {
	node *yaml.Node
	at   string
}

func (p part) in(key string) part {
	return part{yamldoc.ValueOf(p.node, key), p.at + "/" + strings.NewReplacer("~", "~0", "/", "~1").Replace(key)}
}

// name is the last word of the place.
func (p part) name() string {
	last := p.at[strings.LastIndex(p.at, "/")+1:]
	return strings.NewReplacer("~1", "/", "~0", "~").Replace(last)
}

// maxSteps is how many references may follow each other: more go round.
const maxSteps = 100

// follow gives what a part stands for when it is a reference, and the part itself
// when it is none. Its node is nil when there is nothing.
func (c *converter) follow(from part) part {
	for range maxSteps {
		reference := yamldoc.ValueOf(from.node, "$ref")
		if reference == nil {
			return from
		}
		from = part{yamldoc.At(c.root, reference.Value), reference.Value}
		if from.node == nil {
			c.notInFile(reference.Value)
		}
	}
	c.problem("%s refers to itself", from.at)
	return part{}
}

func (c *converter) notInFile(reference string) {
	c.problem("%s is not in the file: bring a spec of several files together in one first", reference)
}

// parts gives each entry of a map of the file, with what a reference stands for.
func (c *converter) parts(from part) []part {
	from = c.follow(from)
	var inside []part
	for name := range yamldoc.All(from.node) {
		if one := c.follow(from.in(name)); one.node != nil {
			inside = append(inside, one)
		}
	}
	return inside
}

// listed gives each entry of a list, with what a reference stands for.
func (c *converter) listed(from part) []part {
	var inside []part
	if from.node != nil && from.node.Kind == yaml.SequenceNode {
		for i, entry := range from.node.Content {
			if one := c.follow(part{entry, fmt.Sprintf("%s/%d", from.at, i)}); one.node != nil {
				inside = append(inside, one)
			}
		}
	}
	return inside
}

// copyKeys has a part of the new file hold keys of the old one, and all its marks
// of Hotline.
func copyKeys(to, from *yaml.Node, keys ...string) {
	for key, value := range yamldoc.All(from) {
		wanted := strings.HasPrefix(key, "x-hotline-")
		for _, one := range keys {
			wanted = wanted || one == key
		}
		if wanted && yamldoc.ValueOf(to, key) == nil {
			yamldoc.Add(to, key, value)
		}
	}
}

// nameIn takes a name that none of the taken ones is, of letters, digits, dots,
// dashes and _ alone, as a component of OpenAPI needs it.
func nameIn(taken map[string]bool, wanted string) string {
	wanted = strings.Map(func(r rune) rune {
		if r < 128 && (r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || strings.ContainsRune("._-", r)) {
			return r
		}
		return '-'
	}, wanted)
	name := wanted
	for i := 2; taken[name]; i++ {
		name = fmt.Sprintf("%s-%d", wanted, i)
	}
	taken[name] = true
	return name
}
