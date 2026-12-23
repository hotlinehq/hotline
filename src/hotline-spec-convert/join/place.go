package join

import (
	"fmt"
	"net/url"
	"path"
	"regexp"
	"slices"
	"strings"

	"go.yaml.in/yaml/v3"

	"hotline-spec-convert/internal/yamldoc"
)

// place is a place in a file: the way there is as in /components/schemas/Order, empty
// for the whole file.
type place struct{ file, way string }

// referenceOf is the text of a part's $ref, nil without one. A field of a schema may
// have that name too, and is no text then.
func referenceOf(part *yaml.Node) *yaml.Node {
	reference := yamldoc.ValueOf(part, "$ref")
	if reference == nil || reference.Kind != yaml.ScalarNode {
		return nil
	}
	return reference
}

// isReference tells a reference in the mapping of a discriminator from the name of a
// shared schema.
func isReference(to *yaml.Node) bool {
	return to.Kind == yaml.ScalarNode && (strings.ContainsAny(to.Value, "/#") || slices.Contains([]string{".yaml", ".yml", ".json"}, path.Ext(to.Value)))
}

// wholeReferences has each reference in a file say the whole address, also those within
// the file, and the names of its shared schemas in a discriminator. A value that a field
// has to have stays as it is, whatever it looks like.
func (j *joiner) wholeReferences(address string, node *yaml.Node, here kind) {
	whole := func(reference *yaml.Node) {
		name, way, _ := strings.Cut(reference.Value, "#")
		// One that is no address is told of when it is followed, and may be in an
		// example that nobody follows.
		if to, err := resolved(address, name); err == nil {
			reference.Value = to + "#" + way
		}
	}
	if reference := referenceOf(node); reference != nil {
		whole(reference)
	}
	if id := yamldoc.ValueOf(node, "$id"); id != nil && id.Kind == yaml.ScalarNode {
		yamldoc.Take(node, "$id")
		j.ids++
	}
	for _, to := range yamldoc.All(yamldoc.ValueOf(yamldoc.ValueOf(node, "discriminator"), "mapping")) {
		shared := "/components/schemas/" + escaped(to.Value)
		if isReference(to) {
			whole(to)
		} else if schemas := yamldoc.At(j.files[address], "#/components/schemas"); schemas != nil && j.inside(schemas, escaped(to.Value)) != nil {
			to.Value = address + "#" + shared
		}
	}
	if node.Kind == yaml.SequenceNode {
		for _, one := range node.Content {
			j.wholeReferences(address, one, here%named)
		}
	}
	for name, part := range yamldoc.All(node) {
		if here < named && (name == "const" || name == "enum") {
			j.values[part] = true
			continue
		}
		inside, _ := insideOf(here, name, part)
		j.wholeReferences(address, part, inside)
	}
}

// resolved is an address that is written in a file, seen from there.
func resolved(file, name string) (string, error) {
	to, err := url.Parse(name)
	if err != nil {
		return "", err
	}
	if name == "" || file == "" {
		return file + name, nil
	}
	from, err := url.Parse(file)
	if err != nil {
		return "", err
	}
	return from.ResolveReference(to).String(), nil
}

// longestWay is how many names a reference may have after its #.
const longestWay = 100

// find finds what a reference in the first file points to. The way there may lead over
// other references, so the place is where it really is. For a place that the first file
// does not have it gives no part, as the check tells of that.
func (j *joiner) find(reference string) (place, *yaml.Node, error) {
	// after are the names that are still to go.
	var after []string
	for range longestChain {
		name, on, _ := strings.Cut(reference, "#")
		plain, err := url.PathUnescape(on)
		if err != nil || strings.Count(plain, "/") > longestWay {
			return place{}, nil, fmt.Errorf("%w: %s is no reference", ErrReference, reference)
		}
		address, err := resolved(j.first, name)
		if err != nil {
			return place{}, nil, fmt.Errorf("%w: %s is no address", ErrReference, reference)
		}
		at, file, err := j.file(address)
		if err != nil {
			return place{}, nil, err
		}
		if plain != "" && !strings.HasPrefix(plain, "/") {
			if file == j.first {
				return place{file, plain}, nil, nil
			}
			return place{}, nil, fmt.Errorf("%w: %s: Hotline follows #/ and names, not an anchor in another file", ErrReference, reference)
		}
		if plain != "" {
			after = append(strings.Split(plain[1:], "/"), after...)
		}
		gone := 0
		for gone < len(after) {
			next := j.inside(at, after[gone])
			if next == nil {
				break
			}
			if at, gone = next, gone+1; j.values[at] {
				// A reference leads there, so it is a part with the name const or enum.
				delete(j.values, at)
				j.wholeReferences(file, at, other)
			}
		}
		way := strings.Join(append([]string{""}, after...), "/")
		next := referenceOf(at)
		switch {
		case gone == len(after):
			return place{file, way}, at, nil
		case next != nil:
			reference, after = next.Value, after[gone:]
		case file == j.first:
			return place{file, way}, nil, nil
		default:
			return place{}, nil, fmt.Errorf("%w: %s has no %s", ErrReference, file, way)
		}
	}
	return place{}, nil, fmt.Errorf("%w: references go round in a circle", ErrReference)
}

// largeMap is how many keys a map has that is worth an index.
const largeMap = 32

// inside is a value in a map or a list, nil for none.
func (j *joiner) inside(node *yaml.Node, name string) *yaml.Node {
	if node.Kind != yaml.MappingNode || len(node.Content) < largeMap {
		return yamldoc.At(node, "#/"+name)
	}
	values, known := j.index[node]
	if !known {
		values = make(map[string]*yaml.Node, len(node.Content)/2)
		for key, value := range yamldoc.All(node) {
			values[key] = value
		}
		j.index[node] = values
	}
	return values[unescaped(name)]
}

const (
	sharedSchemas = "#/components/schemas/"
	// sharedOthers is for what is no schema. The converters follow a reference
	// anywhere, so it need not say what each is.
	sharedOthers = "#/x-joined/"
)

// homeOf is where a place is in the first file now, if it is.
func (j *joiner) homeOf(to place) (string, bool) {
	if to.file == j.first {
		return "#" + to.way, true
	}
	for end := len(to.way); end >= 0; end = strings.LastIndex(to.way[:end], "/") {
		if home, has := j.homes[place{to.file, to.way[:end]}]; has {
			return home + to.way[end:], true
		}
	}
	return "", false
}

var notInName = regexp.MustCompile(`[^A-Za-z0-9._-]+`)

// newHome is a free place for what came from another file, with a name that tells
// what it is.
func (j *joiner) newHome(to place, here kind) string {
	name := unescaped(to.way[strings.LastIndex(to.way, "/")+1:])
	if name == "" {
		file, _, _ := strings.Cut(to.file, "?")
		name = strings.TrimSuffix(path.Base(file), path.Ext(file))
	}
	section := sharedOthers
	if here == schema {
		section = sharedSchemas
	}
	wanted := section + notInName.ReplaceAllString(name, "_")
	home := wanted
	for j.taken[home] > 0 {
		j.taken[wanted]++
		home = fmt.Sprintf("%s-%d", wanted, j.taken[wanted])
	}
	j.taken[home]++
	if home != section+name {
		j.renamed[home] = name
	}
	return home
}

// put puts a part at its new home in the first file.
func (j *joiner) put(home string, part *yaml.Node) {
	name := strings.LastIndex(home, "/") + 1
	section := home[:name]
	at, known := j.sections[section]
	if !known {
		at = j.files[j.first]
		for name := range strings.SplitSeq(strings.Trim(section, "#/"), "/") {
			at = mapIn(at, name)
		}
		j.sections[section] = at
	}
	yamldoc.Add(at, home[name:], part)
}

// mapIn is the map with a name in another, which gets it when it has none.
func mapIn(node *yaml.Node, name string) *yaml.Node {
	inside := yamldoc.ValueOf(node, name)
	if inside == nil {
		inside = yamldoc.NewMap()
		yamldoc.Add(node, name, inside)
	} else if inside.Kind != yaml.MappingNode {
		// It is written with nothing in it.
		*inside = *yamldoc.NewMap()
	}
	return inside
}

func escaped(name string) string { return strings.NewReplacer("~", "~0", "/", "~1").Replace(name) }

func unescaped(name string) string { return strings.NewReplacer("~1", "/", "~0", "~").Replace(name) }
