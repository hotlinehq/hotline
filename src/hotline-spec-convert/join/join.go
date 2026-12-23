// Package join puts a spec that is split over several files into one, the form in
// which Hotline reads a spec (Peter, 2026-12-21, "yes add them"). The files point to
// each other with $ref. What is pointed to moves into the first file, once, so a
// schema that holds itself stays finite. OpenAPI and AsyncAPI files are joined alike.
package join

import (
	"bytes"
	"errors"
	"fmt"
	"slices"
	"strings"

	"go.yaml.in/yaml/v3"

	"hotline-spec-convert/internal/yamldoc"
)

var (
	// ErrReference is returned for a reference to a place that is not there, or that
	// Hotline does not follow.
	ErrReference = errors.New("a reference leads nowhere")
	// ErrTwice is returned when a part and what it refers to say the same thing
	// differently.
	ErrTwice = errors.New("a part says something, and so does what it refers to")
	// ErrTooLarge is returned for a spec with more than maxNodes or maxBytes.
	ErrTooLarge = fmt.Errorf("the spec is too large: with what its files refer to, it has more than %d values, names and texts, or more than %d MiB", maxNodes, maxBytes>>20)
)

// maxNodes is the most values, names and texts that all files may have together, and
// again the most that may be copied from one into another. A few short files can be
// written so that they are endless once joined. GitHub's spec, the largest we know, has
// 520,000.
const maxNodes = 1_500_000

// maxBytes is the most that the joined file may have. A long text that many places refer
// to is few values. All files of a spec that is imported have 10 MiB at most.
const maxBytes = 50 << 20

// Files gives a spec as one file, in YAML, and says what changed. address is that of the
// file, which the references in it start from. get gives the file at another address, and
// the address where it really is when it was sent on to that. It is asked once for each.
// Without a change there is no joined file: the file points to no other, or it is no
// YAML or JSON.
func Files(address string, file []byte, get func(address string) (file []byte, really string, err error)) (joined []byte, changes []string, err error) {
	j := joiner{
		first: address, get: get, files: map[string]*yaml.Node{}, really: map[string]string{address: address}, index: map[*yaml.Node]map[string]*yaml.Node{},
		homes: map[place]string{}, seen: map[*yaml.Node]bool{}, values: map[*yaml.Node]bool{}, taken: map[string]int{}, renamed: map[string]string{}, sections: map[string]*yaml.Node{},
	}
	document, err := j.read(address, file)
	if err != nil {
		return nil, nil, err
	}
	if document.Root() == nil || document.Root().Kind != yaml.MappingNode {
		return nil, nil, nil
	}
	if err := j.join(document.Root()); err != nil {
		return nil, nil, err
	}
	if len(j.files) > 1 {
		changes = append(changes, fmt.Sprintf("the spec was in %d files: it is one now", len(j.files)))
	}
	if j.inPlace > 0 {
		changes = append(changes, yamldoc.Places("a path, a call or a list of shared parts that is a reference: written out", j.inPlace))
	}
	if j.toItself > 0 {
		changes = append(changes, yamldoc.Places("a reference to the file by its own address: it is one within the file now", j.toItself))
	}
	if len(changes) == 0 {
		return nil, nil, nil
	}
	if j.writtenOut > 0 {
		changes = append(changes, yamldoc.Places(yamldoc.ToldWrittenOut, j.writtenOut))
	}
	if j.ids > 0 {
		changes = append(changes, yamldoc.Places("$id of a schema in another file, which says where its references start: left out, as they are written anew", j.ids))
	}
	var written atMost
	if err := document.Write(&written); err != nil {
		return nil, nil, err
	}
	return written.file, changes, nil
}

// atMost takes the joined file as it is written, and stops when it gets too large.
type atMost struct{ file []byte }

func (a *atMost) Write(more []byte) (int, error) {
	if len(a.file)+len(more) > maxBytes {
		return 0, ErrTooLarge
	}
	a.file = append(a.file, more...)
	return len(more), nil
}

type joiner struct {
	first string
	get   func(address string) ([]byte, string, error)
	files map[string]*yaml.Node
	// really is where the file at an address is.
	really map[string]string
	// index has the values of the large maps by their keys. It does not have what moved
	// there since, as no reference that is still to be followed names that.
	index map[*yaml.Node]map[string]*yaml.Node
	// homes say where in the first file a place of another file is now. What is in it
	// is in the home too.
	homes map[place]string
	seen  map[*yaml.Node]bool
	// values are what const and enum hold in other files, which are no parts of the spec.
	values map[*yaml.Node]bool
	// taken are the homes that are used, whoever uses them, with how often that name
	// was wanted.
	taken map[string]int
	// renamed are the homes whose name was taken, with the name wanted.
	renamed map[string]string
	// marks and nodes count what the files hold, and copied what was copied from them.
	marks, nodes, copied int
	// sections are the lists that parts moved to.
	sections map[string]*yaml.Node
	// inPlace are the references written out in their place.
	inPlace, writtenOut, ids int
	// toItself are the references of the first file that name it.
	toItself int
}

// read reads a file, and has each reference in it say the whole address. So a part of
// it means the same wherever it moves to.
func (j *joiner) read(address string, file []byte) (yamldoc.Document, error) {
	// Each value has one of these before it. A file with too many needs a lot of memory
	// before we could count its values.
	for _, mark := range []string{",", ":", "\n", "[", "{", "- "} {
		j.marks += bytes.Count(file, []byte(mark))
	}
	if j.marks > maxNodes {
		return yamldoc.Document{}, ErrTooLarge
	}
	document := yamldoc.Read(file)
	if document.Root() == nil {
		return document, nil
	}
	places, err := document.WriteOut()
	if err != nil {
		return document, err
	}
	j.writtenOut += places
	j.files[address] = document.Root()
	if err := tooMany(&j.nodes, document.Root()); err != nil {
		return document, err
	}
	if address != j.first {
		j.wholeReferences(address, document.Root(), other)
	}
	return document, nil
}

func tooMany(count *int, node *yaml.Node) error {
	if *count++; *count > maxNodes {
		return ErrTooLarge
	}
	for _, one := range node.Content {
		if err := tooMany(count, one); err != nil {
			return err
		}
	}
	return nil
}

// file gives another file by its address, and where it really is.
func (j *joiner) file(address string) (*yaml.Node, string, error) {
	if really, known := j.really[address]; known {
		return j.files[really], really, nil
	}
	file, really, err := j.get(address)
	if err != nil {
		return nil, "", fmt.Errorf("the spec points to %s: %w", address, err)
	}
	j.really[address], j.really[really] = really, really
	if root, known := j.files[really]; known {
		return root, really, nil
	}
	document, err := j.read(really, file)
	if err != nil {
		return nil, "", fmt.Errorf("%s: %w", address, err)
	}
	if document.Root() == nil {
		return nil, "", fmt.Errorf("%w: %s is not YAML or JSON", ErrReference, address)
	}
	return document.Root(), really, nil
}

// kind says what a part of a spec is, as far as joining has to know.
type kind int

const (
	other kind = iota
	schema
	// named is added for a map from names to such parts.
	named kind = 10
)

// join joins the other files into the first.
func (j *joiner) join(root *yaml.Node) error {
	for name := range yamldoc.All(yamldoc.ValueOf(root, "x-joined")) {
		j.taken[sharedOthers+name] = 1
	}
	if err := j.partsInPlace(root); err != nil {
		return err
	}
	return j.walk(root, other)
}

// partsInPlace writes out the parts of a spec that have to be where they are. Hotline
// finds the calls of a spec without following a reference to a path or a call. OpenAPI
// has no reference for a call, but vendors write it. An operation of AsyncAPI names its
// channel by where that is. And the name of a shared part may say something, as in a
// discriminator, so it moves there before anything else gives it another home.
func (j *joiner) partsInPlace(root *yaml.Node) error {
	if err := j.partInPlace(root, "#", "paths"); err != nil {
		return err
	}
	if err := j.partInPlace(root, "#", "components"); err != nil {
		return err
	}
	for section := range yamldoc.All(yamldoc.ValueOf(root, "components")) {
		if _, leads := insideOf(other, section, nil); leads {
			if err := j.listInPlace(yamldoc.ValueOf(root, "components"), "#/components", section); err != nil {
				return err
			}
		}
	}
	for _, list := range []string{"channels", "operations"} {
		if err := j.listInPlace(root, "#", list); err != nil {
			return err
		}
	}
	for path, item := range yamldoc.All(yamldoc.ValueOf(root, "paths")) {
		if err := j.pathInPlace(item, "#/paths/"+escaped(path)); err != nil {
			return err
		}
	}
	return nil
}

func (j *joiner) partInPlace(around *yaml.Node, way, name string) error {
	return j.writeOut(yamldoc.ValueOf(around, name), way+"/"+escaped(name))
}

// listInPlace writes out a list of parts, and each part in it that is a reference to
// another file, but one that has another home already.
func (j *joiner) listInPlace(around *yaml.Node, way, name string) error {
	if err := j.partInPlace(around, way, name); err != nil {
		return err
	}
	parts, way := yamldoc.ValueOf(around, name), way+"/"+escaped(name)
	for name := range yamldoc.All(parts) {
		j.taken[way+"/"+name] = 1
	}
	for name, part := range yamldoc.All(parts) {
		reference := referenceOf(part)
		if reference == nil || len(part.Content) != 2 {
			continue
		}
		to, _, err := j.find(reference.Value)
		if err != nil {
			return err
		}
		if _, has := j.homeOf(to); has {
			continue
		}
		if err := j.writeOut(part, way+"/"+escaped(name)); err != nil {
			return err
		}
	}
	return nil
}

func (j *joiner) pathInPlace(item *yaml.Node, way string) error {
	if err := j.writeOut(item, way); err != nil {
		return err
	}
	if err := j.partInPlace(item, way, "additionalOperations"); err != nil {
		return err
	}
	for method, call := range yamldoc.All(item) {
		if err := j.writeOut(call, way+"/"+escaped(method)); err != nil {
			return err
		}
	}
	for method, call := range yamldoc.All(yamldoc.ValueOf(item, "additionalOperations")) {
		if err := j.writeOut(call, way+"/additionalOperations/"+escaped(method)); err != nil {
			return err
		}
	}
	return nil
}

// longestChain is how many references may follow each other, so that a circle of
// them ends.
const longestChain = 16

// writeOut has a map that is a reference hold what is there. here is where the map is.
func (j *joiner) writeOut(node *yaml.Node, here string) error {
	for range longestChain {
		reference := referenceOf(node)
		if reference == nil {
			return nil
		}
		to, there, err := j.find(reference.Value)
		if err != nil {
			return err
		}
		if there == nil {
			return fmt.Errorf("%w: %s", ErrReference, reference.Value)
		}
		if there.Kind != yaml.MappingNode {
			return fmt.Errorf("%w: %s is no map", ErrReference, reference.Value)
		}
		if there, err = j.copyOf(there); err != nil {
			return err
		}
		if _, has := j.homeOf(to); !has {
			j.homes[to] = here
		}
		j.inPlace++
		yamldoc.Take(node, "$ref")
		delete(j.index, node)
		if err := j.merge(node, there, reference.Value); err != nil {
			return err
		}
	}
	return fmt.Errorf("%w: references go round in a circle", ErrReference)
}

// merge adds to a part what it refers to. OpenAPI does not say what counts when both
// say something.
func (j *joiner) merge(node, there *yaml.Node, reference string) error {
	mines := map[string]*yaml.Node{}
	for name, value := range yamldoc.All(node) {
		mines[name] = value
	}
	for name, value := range yamldoc.All(there) {
		mine := mines[name]
		switch {
		case mine == nil:
			yamldoc.Add(node, name, value)
		case name == "parameters" && mine.Kind == yaml.SequenceNode && value.Kind == yaml.SequenceNode:
			names := map[string]bool{}
			for _, one := range mine.Content {
				names[j.parameterName(one)] = true
			}
			for _, one := range value.Content {
				if name := j.parameterName(one); names[name] {
					return fmt.Errorf("%w: the parameter %s, beside the reference to %s", ErrTwice, name, reference)
				}
			}
			mine.Content = append(mine.Content, value.Content...)
		case name != "summary" && name != "description":
			return fmt.Errorf("%w: %s, beside the reference to %s", ErrTwice, name, reference)
		}
	}
	return nil
}

// parameterName says which parameter a part is. A reference that leads nowhere is told
// of when it is followed.
func (j *joiner) parameterName(part *yaml.Node) string {
	if reference := referenceOf(part); reference != nil {
		if _, there, err := j.find(reference.Value); err == nil && there != nil {
			part = there
		}
	}
	name, in := yamldoc.ValueOf(part, "name"), yamldoc.ValueOf(part, "in")
	if name == nil || in == nil {
		return fmt.Sprintf("%p", part)
	}
	return name.Value + " in " + in.Value
}

// walk changes the references in a part of the first file, and moves what they point
// to.
func (j *joiner) walk(node *yaml.Node, here kind) error {
	if j.seen[node] {
		return nil
	}
	j.seen[node] = true
	if node.Kind == yaml.SequenceNode {
		for _, one := range node.Content {
			if err := j.walk(one, here%named); err != nil {
				return err
			}
		}
	}
	if reference := referenceOf(node); reference != nil {
		if err := j.move(reference, here); err != nil {
			return err
		}
	}
	for name, part := range yamldoc.All(node) {
		inside, leads := insideOf(here, name, part)
		if !leads {
			continue
		}
		if err := j.walk(part, inside); err != nil {
			return err
		}
	}
	if here == schema {
		return j.discriminator(node)
	}
	return nil
}

// insideOf says what a key of a part holds, and whether it leads to references that
// matter. What only tells a reader something is not followed: vendors keep thousands
// of examples in files of their own.
func insideOf(here kind, key string, value *yaml.Node) (inside kind, leads bool) {
	if here >= named {
		return here - named, true
	}
	switch key {
	case "example", "examples", "description", "externalDocs", "tags", "default", "const", "enum", "callbacks", "links", "webhooks", "discriminator":
		return other, false
	case "schemas", "properties", "patternProperties", "dependentSchemas", "$defs", "definitions":
		return named + schema, true
	case "schema", "itemSchema", "payload":
		return schema, true
	}
	switch {
	case strings.HasPrefix(key, "x-") && !strings.HasPrefix(key, "x-hotline-") && key != "x-async-api":
		return other, false
	case here == schema:
		return schema, true
	case (key == "headers" || key == "query") && isSchema(value):
		// In AsyncAPI all headers are one schema, and so is the query of a WebSocket.
		return schema, true
	case slices.Contains([]string{
		"paths", "responses", "parameters", "requestBodies", "headers", "securitySchemes", "pathItems", "mediaTypes", "content", "encoding",
		"additionalOperations", "variables", "channels", "messages", "operations", "servers", "correlationIds", "replies", "replyAddresses",
	}, key):
		return named + other, true
	}
	return other, true
}

// isSchema says whether a part is a schema and no map from names to headers: a header
// is a map, also one of the name type.
func isSchema(part *yaml.Node) bool {
	kinds := yamldoc.ValueOf(part, "type")
	return kinds != nil && kinds.Kind != yaml.MappingNode || referenceOf(part) != nil
}

// move gives a reference its place in the first file, and moves what is there if it
// did not move yet.
func (j *joiner) move(reference *yaml.Node, here kind) error {
	to, there, err := j.find(reference.Value)
	if err != nil {
		return err
	}
	home, has := j.homeOf(to)
	if has {
		if to.file == j.first && !strings.HasPrefix(reference.Value, "#") && len(j.files) == 1 {
			j.toItself++
		}
		reference.Value = home
		if there == nil || to.file != j.first {
			return nil
		}
		// It may be where no other part leads.
		return j.walk(there, here)
	}
	if there, err = j.copyOf(there); err != nil {
		return err
	}
	home = j.newHome(to, here)
	j.homes[to] = home
	reference.Value = home
	j.put(home, there)
	return j.walk(there, here)
}

// discriminator changes the references of a schema's discriminator, which names the
// schema for each value of a field. Without such a name, a value is the name of a
// schema, so one that moved to another name gets its old one here.
func (j *joiner) discriminator(node *yaml.Node) error {
	discriminator := yamldoc.ValueOf(node, "discriminator")
	if discriminator == nil || discriminator.Kind != yaml.MappingNode {
		return nil
	}
	mapping := yamldoc.ValueOf(discriminator, "mapping")
	named := map[string]bool{}
	for name, to := range yamldoc.All(mapping) {
		named[name] = true
		if isReference(to) {
			if err := j.move(to, schema); err != nil {
				return err
			}
		}
	}
	for _, choice := range []string{"oneOf", "anyOf"} {
		branches := yamldoc.ValueOf(node, choice)
		if branches == nil {
			continue
		}
		for _, branch := range branches.Content {
			reference := referenceOf(branch)
			if reference == nil {
				continue
			}
			old := j.renamed[reference.Value]
			if old == "" || named[old] {
				continue
			}
			named[old] = true
			if mapping == nil {
				mapping = yamldoc.NewMap()
				yamldoc.Add(discriminator, "mapping", mapping)
			}
			yamldoc.Add(mapping, old, yamldoc.Text(reference.Value))
		}
	}
	return nil
}

func (j *joiner) copyOf(node *yaml.Node) (*yaml.Node, error) {
	if err := tooMany(&j.copied, node); err != nil {
		return nil, err
	}
	return copied(node), nil
}

func copied(node *yaml.Node) *yaml.Node {
	written := *node
	written.Content = make([]*yaml.Node, len(node.Content))
	for i, one := range node.Content {
		written.Content[i] = copied(one)
	}
	return &written
}
