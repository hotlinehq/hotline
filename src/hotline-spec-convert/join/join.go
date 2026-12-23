// Package join puts a spec that is split over several files into one, the form in
// which Hotline reads a spec (Peter, 2026-12-21, "yes add them"). The files point to
// each other with $ref. What is pointed to moves into the first file, once, so a
// schema that holds itself stays finite. OpenAPI and AsyncAPI files are joined alike.
package join

import (
	"errors"
	"fmt"
	"net/url"
	"path"
	"regexp"
	"slices"
	"strings"

	"go.yaml.in/yaml/v3"

	"hotline-spec-convert/internal/yamldoc"
)

var (
	// ErrReference is returned for a reference to a place that is not there, or that
	// Hotline does not follow.
	ErrReference = errors.New("a reference leads nowhere")
	// ErrTooLarge is returned for a spec that is too large once it is joined.
	ErrTooLarge = errors.New("the files are too large once they are joined")
)

// maxNodes is the most values, names and texts that all files may have together, and
// again the most that may be copied from one into another. A few short files can be
// written so that they are endless once joined. GitHub's spec, the largest we know, has
// 520,000.
const maxNodes = 1_500_000

// Files gives a spec as one file, in YAML, and says what changed. name is the address
// of the file, which the references in it start from; get gives the file at another
// address, and is asked once for each. Without a change there is no joined file: the
// file points to no other, or it is no YAML or JSON.
func Files(name string, file []byte, get func(name string) ([]byte, error)) (joined []byte, changes []string, err error) {
	document := yamldoc.Read(file)
	if document.Root() == nil || document.Root().Kind != yaml.MappingNode {
		return nil, nil, nil
	}
	j := joiner{
		first: name, get: get, files: map[string]*yaml.Node{}, homes: map[target]string{},
		from: map[*yaml.Node]string{}, seen: map[*yaml.Node]bool{}, taken: map[string]bool{},
	}
	if err := j.add(name, document); err != nil {
		return nil, nil, err
	}
	if err := j.join(document.Root()); err != nil {
		return nil, nil, err
	}
	if len(j.files) > 1 {
		changes = append(changes, fmt.Sprintf("the spec was in %d files: it is one now", len(j.files)))
	}
	if j.paths > 0 {
		changes = append(changes, yamldoc.Places("a path, a call or a list of shared parts that is a reference: written out", j.paths))
	}
	if len(changes) == 0 {
		return nil, nil, nil
	}
	if j.writtenOut > 0 {
		changes = append(changes, yamldoc.Places(yamldoc.ToldWrittenOut, j.writtenOut))
	}
	joined, err = document.Bytes()
	return joined, changes, err
}

// target is a place that a reference points to: a file, and the way in it as in
// /components/schemas/Order, empty for the whole file.
type target struct{ file, way string }

type joiner struct {
	first string
	get   func(name string) ([]byte, error)
	files map[string]*yaml.Node
	// homes say where in the first file a place of another file is now.
	homes map[target]string
	// from says which file a part came from, when it is another than what it is in.
	from map[*yaml.Node]string
	seen map[*yaml.Node]bool
	// taken are the homes that are used, whoever uses them.
	taken map[string]bool
	// nodes are those of all files, and copied those that were copied.
	nodes, copied int
	// paths are the references written out in their place.
	paths, writtenOut int
}

// add keeps a file that was read.
func (j *joiner) add(name string, document yamldoc.Document) error {
	places, err := document.WriteOut()
	if err != nil {
		return err
	}
	j.writtenOut += places
	j.files[name] = document.Root()
	return tooMany(&j.nodes, document.Root())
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

// file gives another file by its address.
func (j *joiner) file(name string) (*yaml.Node, error) {
	if root, known := j.files[name]; known {
		return root, nil
	}
	file, err := j.get(name)
	if err != nil {
		return nil, fmt.Errorf("the spec points to %s: %w", name, err)
	}
	document := yamldoc.Read(file)
	if document.Root() == nil {
		return nil, fmt.Errorf("%w: %s is not YAML or JSON", ErrReference, name)
	}
	if err := j.add(name, document); err != nil {
		return nil, fmt.Errorf("%s: %w", name, err)
	}
	return document.Root(), nil
}

// kind says what a part of a spec is, as far as joining has to know.
type kind int

const (
	other kind = iota
	schema
	// named is added for a map from names to such parts.
	named kind = 10
)

const (
	sharedSchemas = "#/components/schemas/"
	// sharedOthers is for what is no schema. The converters follow a reference
	// anywhere, so it need not say what each is.
	sharedOthers = "#/x-joined/"
)

// join joins the other files into the first.
func (j *joiner) join(root *yaml.Node) error {
	if err := j.shared(yamldoc.ValueOf(root, "components")); err != nil {
		return err
	}
	return j.walk(root, j.first, other)
}

// shared has each shared part that is only a reference to another file become that
// part, before anything else gives it another home: its name may say something, as
// in a discriminator.
func (j *joiner) shared(components *yaml.Node) error {
	if components == nil {
		return nil
	}
	if err := j.writeOut(components, j.first); err != nil {
		return err
	}
	for section, parts := range yamldoc.All(components) {
		if _, leads := insideOf(other, section); !leads {
			continue
		}
		file := j.fileOf(parts, j.fileOf(components, j.first))
		if err := j.writeOut(parts, file); err != nil {
			return err
		}
		for name, part := range yamldoc.All(parts) {
			home := "#/components/" + section + "/" + escaped(name)
			j.taken[home] = true
			reference := referenceOf(part)
			if reference == nil || len(part.Content) != 2 {
				continue
			}
			to, err := j.targetOf(reference.Value, j.fileOf(part, file))
			if err != nil {
				return err
			}
			if _, has := j.homes[to]; has || to.file == j.first {
				continue
			}
			moved, err := j.copyOf(to)
			if err != nil {
				return err
			}
			j.homes[to] = home
			*part = *moved
			j.from[part] = to.file
		}
	}
	return nil
}

// fileOf is the file a part came from: that of what it is in, if nothing else is
// known.
func (j *joiner) fileOf(part *yaml.Node, around string) string {
	if file, known := j.from[part]; known {
		return file
	}
	return around
}

// walk changes the references in a part of a file, and moves what they point to.
func (j *joiner) walk(node *yaml.Node, file string, here kind) error {
	if j.seen[node] {
		return nil
	}
	j.seen[node] = true
	file = j.fileOf(node, file)
	if node.Kind == yaml.SequenceNode {
		for _, one := range node.Content {
			if err := j.walk(one, file, here%named); err != nil {
				return err
			}
		}
	}
	if here >= named {
		if err := j.writeOut(node, file); err != nil {
			return err
		}
	} else if reference := referenceOf(node); reference != nil {
		if err := j.move(reference, file, here); err != nil {
			return err
		}
	}
	for name, part := range yamldoc.All(node) {
		inside, leads := insideOf(here, name)
		if !leads {
			continue
		}
		if here == other && name == "paths" {
			if err := j.pathItems(part, file); err != nil {
				return err
			}
		}
		if here == schema && name == "discriminator" {
			if err := j.mapping(part, file); err != nil {
				return err
			}
		}
		if err := j.walk(part, file, inside); err != nil {
			return err
		}
	}
	return nil
}

// insideOf says what a key of a part holds, and whether it leads to references that
// matter. What only tells a reader something is not followed: vendors keep thousands
// of examples in files of their own.
func insideOf(here kind, key string) (inside kind, leads bool) {
	if here >= named {
		return here - named, true
	}
	switch key {
	case "example", "examples", "description", "externalDocs", "tags", "default", "const", "enum", "callbacks", "links", "webhooks":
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
	case slices.Contains([]string{
		"paths", "responses", "parameters", "requestBodies", "headers", "securitySchemes", "pathItems", "mediaTypes", "content", "encoding",
		"additionalOperations", "variables", "channels", "messages", "operations", "servers", "correlationIds", "replies", "replyAddresses",
	}, key):
		return named + other, true
	}
	return other, true
}

// move gives a reference its place in the first file, and moves what is there if it
// did not move yet.
func (j *joiner) move(reference *yaml.Node, file string, here kind) error {
	to, err := j.targetOf(reference.Value, file)
	if err != nil {
		return err
	}
	if to.file == j.first {
		if file != j.first {
			reference.Value = "#" + to.way
		}
		// It may be where no other part leads. The check tells of one to nowhere.
		if at := yamldoc.At(j.files[j.first], reference.Value); at != nil {
			return j.walk(at, j.first, here)
		}
		return nil
	}
	home, has := j.homes[to]
	if !has {
		moved, err := j.copyOf(to)
		if err != nil {
			return err
		}
		home = j.newHome(to, here)
		j.homes[to] = home
		j.put(home, moved)
		if err := j.walk(moved, to.file, here); err != nil {
			return err
		}
	}
	reference.Value = home
	return nil
}

// newHome is a free place for what came from another file, with a name that tells
// what it is.
func (j *joiner) newHome(to target, here kind) string {
	name := to.way[strings.LastIndex(to.way, "/")+1:]
	if name == "" {
		name = path.Base(to.file)
		name = strings.TrimSuffix(name, path.Ext(name))
	}
	section := sharedOthers
	if here == schema {
		section = sharedSchemas
	}
	name = regexp.MustCompile(`[^A-Za-z0-9._-]+`).ReplaceAllString(unescaped(name), "_")
	home := section + name
	for count := 2; j.taken[home]; count++ {
		home = fmt.Sprintf("%s%s-%d", section, name, count)
	}
	j.taken[home] = true
	return home
}

// put puts a part at its new home in the first file.
func (j *joiner) put(home string, part *yaml.Node) {
	at := j.files[j.first]
	way := strings.Split(strings.TrimPrefix(home, "#/"), "/")
	for _, name := range way[:len(way)-1] {
		inside := yamldoc.ValueOf(at, name)
		if inside == nil {
			inside = yamldoc.NewMap()
			yamldoc.Add(at, name, inside)
		}
		at = inside
	}
	yamldoc.Add(at, way[len(way)-1], part)
}

// longestChain is how many references may follow each other, so that a circle of
// them ends.
const longestChain = 16

// pathItems writes out each path that is a reference, and each call of one: Hotline
// finds the calls of a spec without following any. OpenAPI has no reference for a
// call, but vendors write it. What a path says itself stays.
func (j *joiner) pathItems(paths *yaml.Node, file string) error {
	file = j.fileOf(paths, file)
	if err := j.writeOut(paths, file); err != nil {
		return err
	}
	for _, item := range yamldoc.All(paths) {
		if err := j.writeOut(item, file); err != nil {
			return err
		}
		for _, call := range yamldoc.All(item) {
			if err := j.writeOut(call, j.fileOf(item, file)); err != nil {
				return err
			}
		}
	}
	return nil
}

// writeOut has a map that is a reference hold what is there.
func (j *joiner) writeOut(node *yaml.Node, file string) error {
	file = j.fileOf(node, file)
	for range longestChain {
		reference := referenceOf(node)
		if reference == nil {
			return nil
		}
		to, err := j.targetOf(reference.Value, file)
		if err != nil {
			return err
		}
		there, err := j.copyOf(to)
		if err != nil {
			return err
		}
		if there.Kind != yaml.MappingNode {
			return fmt.Errorf("%w: %s is no map", ErrReference, reference.Value)
		}
		j.paths++
		yamldoc.Take(node, "$ref")
		for name, part := range yamldoc.All(node) {
			j.from[part] = j.fileOf(part, file)
			yamldoc.Take(there, name)
		}
		for _, part := range yamldoc.All(there) {
			j.from[part] = to.file
		}
		node.Content = append(node.Content, there.Content...)
		file = to.file
	}
	return fmt.Errorf("%w: references go round in a circle", ErrReference)
}

// mapping changes the references of a discriminator, which names the schema for each
// value of a field. A name without a file or a way is one of the shared schemas.
func (j *joiner) mapping(discriminator *yaml.Node, file string) error {
	for _, to := range yamldoc.All(yamldoc.ValueOf(discriminator, "mapping")) {
		if to.Kind != yaml.ScalarNode || !strings.ContainsAny(to.Value, "/#") && !slices.Contains([]string{".yaml", ".yml", ".json"}, path.Ext(to.Value)) {
			continue
		}
		if err := j.move(to, j.fileOf(discriminator, file), schema); err != nil {
			return err
		}
	}
	return nil
}

// targetOf says what a reference in a file points to.
func (j *joiner) targetOf(reference, file string) (target, error) {
	name, way, _ := strings.Cut(reference, "#")
	plain, err := url.PathUnescape(way)
	if err != nil {
		return target{}, fmt.Errorf("%w: %s in %s is no reference", ErrReference, reference, called(file))
	}
	to := target{file: file, way: plain}
	if name != "" {
		if to.file, err = resolved(file, name); err != nil {
			return target{}, fmt.Errorf("%w: %s in %s is no address", ErrReference, reference, called(file))
		}
	}
	if to.file != j.first && way != "" && !strings.HasPrefix(way, "/") {
		return target{}, fmt.Errorf("%w: %s in %s: Hotline follows #/ and names, not an anchor in another file", ErrReference, reference, called(file))
	}
	return to, nil
}

// resolved is an address that is written in a file, seen from there.
func resolved(file, name string) (string, error) {
	to, err := url.Parse(name)
	if err != nil {
		return "", err
	}
	if file == "" {
		return to.String(), nil
	}
	from, err := url.Parse(file)
	if err != nil {
		return "", err
	}
	return from.ResolveReference(to).String(), nil
}

func called(file string) string {
	if file == "" {
		return "the file"
	}
	return file
}

// copyOf copies what is at a place, as it was.
func (j *joiner) copyOf(to target) (*yaml.Node, error) {
	root, err := j.file(to.file)
	if err != nil {
		return nil, err
	}
	at := root
	if to.way != "" {
		at = yamldoc.At(root, "#"+to.way)
	}
	if at == nil {
		return nil, fmt.Errorf("%w: %s has no %s", ErrReference, called(to.file), to.way)
	}
	if err := tooMany(&j.copied, at); err != nil {
		return nil, err
	}
	return copied(at), nil
}

func copied(node *yaml.Node) *yaml.Node {
	written := *node
	written.Content = make([]*yaml.Node, len(node.Content))
	for i, one := range node.Content {
		written.Content[i] = copied(one)
	}
	return &written
}

// referenceOf is the text of a part's $ref, nil without one. A field of a schema may
// have that name too, and is no text then.
func referenceOf(part *yaml.Node) *yaml.Node {
	reference := yamldoc.ValueOf(part, "$ref")
	if reference == nil || reference.Kind != yaml.ScalarNode {
		return nil
	}
	return reference
}

func escaped(name string) string { return strings.NewReplacer("~", "~0", "/", "~1").Replace(name) }

func unescaped(name string) string { return strings.NewReplacer("~1", "/", "~0", "~").Replace(name) }
