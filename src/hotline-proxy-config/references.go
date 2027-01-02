package proxyconfig

import (
	"cmp"
	"errors"
	"maps"
	"slices"
	"strings"

	"go.yaml.in/yaml/v3"
)

// resolve replaces every value written as { env: NAME } or { file: path }
// with what it names, anywhere in the config, before the config is read
// (Peter, 2026-12-20), and collects those a secret store keeps, for
// resolveStored. So any setting may be written out or read from the
// environment or a file, and a config sent over the network needs no
// secret in it. The config file itself keeps only the reference, so the
// fingerprint covers names and paths, never the values they hold. A file
// named this way is watched like a key file. Each reference that cannot be
// read is a problem naming its setting, never its value.
func (l *loader) resolve(node *yaml.Node, setting place) {
	switch node.Kind {
	case yaml.DocumentNode, yaml.SequenceNode:
		for i, child := range node.Content {
			at := setting
			if node.Kind == yaml.SequenceNode {
				at = append(at, i)
			}
			l.resolve(child, at)
		}
	case yaml.MappingNode:
		if namesAreFree(setting.last()) {
			// Its keys are names the operator picks, so a label named
			// env is a label, and only its values may be references.
			for i := 0; i+1 < len(node.Content); i += 2 {
				l.resolve(node.Content[i+1], append(setting, node.Content[i].Value))
			}
			return
		}
		if from, name, isReference := reference(node); isReference {
			l.replace(node, setting, from, name)
			return
		}
		if ref, isReference := storeReference(node); isReference {
			if setting.first() == "secretStores" {
				l.problem("%s: a secret store's own settings are read from { file: path } or { env: NAME }, not from a secret store", setting)
				l.unknown(node, setting, source{text: ref.String(), stored: true})
				return
			}
			ref.node, ref.setting = node, slices.Clone(setting)
			l.stored = append(l.stored, ref)
			return
		}
		if referenceShaped(node) && setting.last() != "issued" {
			l.problem("%s: line %d: a value is written out, or read from { file: path }, { env: NAME } or { secretStore: name, path: path, field: name }", setting, node.Line)
			return
		}
		for i := 0; i+1 < len(node.Content); i += 2 {
			l.resolve(node.Content[i+1], append(setting, node.Content[i].Value))
		}
	}
}

// namesAreFree says whether the keys under this key are names the operator
// picks, each with a value: headers, resource attributes and records
// labels.
func namesAreFree(key any) bool {
	switch key {
	case "headers", "resource", "labels":
		return true
	}
	return false
}

// reference says whether node is { env: NAME } or { file: path }, and
// which, with the name or path.
func reference(node *yaml.Node) (from, name string, isReference bool) {
	if len(node.Content) != 2 || node.Content[1].Kind != yaml.ScalarNode {
		return "", "", false
	}
	key := node.Content[0].Value
	return key, node.Content[1].Value, key == "env" || key == "file"
}

// storedValue is a reference to a field that a secret store keeps.
type storedValue struct {
	store, path, field string
	// node is where the value goes, and setting its place.
	node    *yaml.Node
	setting place
}

// String is the reference as problems show it.
func (s storedValue) String() string {
	return "{ secretStore: " + s.store + ", path: " + s.path + ", field: " + s.field + " }"
}

// storeReference says whether node is { secretStore: name, path: path,
// field: name }, and gives it.
func storeReference(node *yaml.Node) (ref storedValue, isReference bool) {
	parts := map[string]*string{"secretStore": &ref.store, "path": &ref.path, "field": &ref.field}
	if len(node.Content) != 2*len(parts) {
		return ref, false
	}
	for i := 0; i+1 < len(node.Content); i += 2 {
		part, known := parts[node.Content[i].Value]
		if !known || node.Content[i+1].Kind != yaml.ScalarNode {
			return ref, false
		}
		*part = node.Content[i+1].Value
	}
	return ref, ref.store != "" && ref.path != "" && ref.field != ""
}

// referenceShaped says whether node is a reference written wrong, such as
// { env: A, file: b } or a secretStore with no path, rather than a
// section, such as an exporter's file: { path: ./out }.
func referenceShaped(node *yaml.Node) bool {
	source := false
	for i := 0; i+1 < len(node.Content); i += 2 {
		if node.Content[i+1].Kind != yaml.ScalarNode {
			return false
		}
		switch node.Content[i].Value {
		case "env", "file", "secretStore":
			source = true
		case "path", "field":
		default:
			return false
		}
	}
	return source
}

// replace puts the value a reference names in place of the reference.
// Without a machine the value is unknown.
func (l *loader) replace(node *yaml.Node, setting place, from, name string) {
	origin := source{text: "{ " + from + ": " + name + " }"}
	if l.machine == nil {
		l.unknown(node, setting, origin)
		return
	}
	var value string
	origin.known = true
	switch from {
	case "file":
		data, err := l.machine.readSecret(l.path(name))
		switch {
		case errors.Is(err, errTooLarge):
			l.problem("%s: the file %s holds more than %d bytes", setting, name, maxReferenced)
			origin.known = false
		case err != nil:
			l.problem("%s: the file %s cannot be read", setting, name)
			origin.known = false
		}
		// Secret files often end in a line break, which is not part of
		// the value.
		value = strings.TrimRight(string(data), "\r\n")
	default:
		value, origin.known = l.machine.lookupEnv(name)
		if !origin.known {
			l.problem("%s: the environment variable %s is not set", setting, name)
		}
	}
	l.put(node, value, origin)
}

// resolveStored replaces the references that a secret store keeps the
// value of, once the stores are known. A store that is down leaves its
// values unknown, and the load is refused for that alone, unless something
// else is wrong too. What is kept at one path is read once, so a
// certificate and its key are from one version of it.
func (l *loader) resolveStored(stores map[string]*SecretStore) {
	type answer struct {
		fields map[string]string
		err    error
	}
	answers := map[[2]string]answer{}
	for _, ref := range l.stored {
		origin := source{text: ref.String(), stored: true}
		store, known := stores[ref.store]
		switch {
		case !l.pathInStore(ref.setting.String()+": path", ref.path):
			// It is refused, and not asked for.
		case !known:
			l.problem("%s names the secret store %s, which is not in secretStores", ref.setting, ref.store)
		case l.machine != nil && store.OpenBao != nil:
			at := [2]string{ref.store, ref.path}
			read, asked := answers[at]
			if !asked {
				read.fields, read.err = l.machine.readSecretStore(store, ref.path)
				answers[at] = read
			}
			value, has := read.fields[ref.field]
			switch {
			case errors.Is(read.err, ErrSecretStoreDown):
				l.down = append(l.down, read.err)
			case read.err != nil:
				l.problem("%s: %v", ref.setting, read.err)
			case !has:
				l.problem("%s: the secret at %s in the secret store %s has no field %s", ref.setting, ref.path, ref.store, ref.field)
			default:
				origin.known = true
				l.put(ref.node, value, origin)
				continue
			}
		}
		l.unknown(ref.node, ref.setting, origin)
	}
}

// put writes value into node, as a value written out, so the setting reads
// it as it would read the same value written in the file.
func (l *loader) put(node *yaml.Node, value string, origin source) {
	l.remember(value, origin.text)
	l.note(node, origin)
	*node = yaml.Node{Kind: yaml.ScalarNode, Value: value, Line: node.Line, Column: node.Column}
	// A value such as "null" or "~" would read as no value at all; it is
	// what the reference holds, so it stays text.
	if node.ShortTag() == "!!null" {
		node.Tag = "!!str"
	}
}

// unknown empties a reference whose value cannot be told here. A place
// that takes only references says itself that it cannot know, so only the
// others make their section unknown.
func (l *loader) unknown(node *yaml.Node, setting place, origin source) {
	l.note(node, origin)
	l.unknowns.add(node, !onlyReferences(setting))
}

// source is where a value came from: the reference as written, whether a
// secret store keeps it, and whether it could be read.
type source struct {
	text   string
	stored bool
	known  bool
}

// position is where in the config file a node is written. Reading the
// config copies nodes, and a copy keeps its position.
type position struct{ line, column int }

// note notes where the value of node came from.
func (l *loader) note(node *yaml.Node, origin source) {
	if l.sources == nil {
		l.sources = map[position]source{}
	}
	l.sources[position{node.Line, node.Column}] = origin
}

// sourceOf says where the value of node came from; not known for one that
// is written out.
func (l *loader) sourceOf(node yaml.Node) (origin source, known bool) {
	at := target(&node)
	origin, known = l.sources[position{at.Line, at.Column}]
	return origin, known
}

// onlyReferences says whether a setting takes only references, as its
// value must not be in the config: the cert and key of certs, and what the
// proxy logs in to a secret store with.
func onlyReferences(setting place) bool {
	switch setting.last() {
	case "cert", "key", "token", "secretId":
		return setting.first() == "certs" && len(setting) == 3 || setting.first() == "secretStores"
	}
	return false
}

// secret reads a setting that takes only references: its value, and the
// reference as problems show it. It is not ok when the value is missing or
// unknown; only a missing one is a new problem.
func (l *loader) secret(label string, node yaml.Node) (value, from string, ok bool) {
	origin, known := l.sourceOf(node)
	if !known {
		certain := l.problem
		if node.Kind != 0 && node.ShortTag() != "!!null" {
			certain = l.certainProblem
		}
		certain("%s is read from { file: path } or { env: NAME }, or outside secretStores from { secretStore: name, path: path, field: name }", label)
		return "", "", false
	}
	return target(&node).Value, origin.text, origin.known
}

// shortestHidden is the length from which a referenced value is hidden in
// problems. A shorter one, such as a 0 or a true, is no secret, and
// hiding it would garble every message that has the same letters.
const shortestHidden = 4

// remember notes a referenced value, to hide it in the problems.
func (l *loader) remember(value, reference string) {
	if len(value) < shortestHidden {
		return
	}
	if l.referenced == nil {
		l.referenced = map[string]string{}
	}
	l.referenced[value] = reference
}

// hide shows each referenced value in err as its reference. The problems
// go to the control plane, and a secret stays on this machine (Peter,
// 2026-12-20, Q13). YAML shortens a value it cannot read to its first 7
// letters, so those are hidden too. Longer values go first, so one that
// holds another is hidden whole.
func (l *loader) hide(err error) error {
	values := slices.SortedFunc(maps.Keys(l.referenced), func(a, b string) int { return cmp.Compare(len(b), len(a)) })
	text := err.Error()
	for _, value := range values {
		text = strings.ReplaceAll(text, value, l.referenced[value])
		if len(value) > yamlShortened {
			text = strings.ReplaceAll(text, "`"+value[:yamlShortened]+"...`", l.referenced[value])
		}
	}
	if text == err.Error() {
		return err
	}
	return hidden{text: text, err: err}
}

// yamlShortened is how many letters of a value the YAML library shows
// when it cannot read the value.
const yamlShortened = 7

// hidden is a problem whose text hides the referenced values; errors.Is
// still finds what it wraps.
type hidden struct {
	text string
	err  error
}

func (h hidden) Error() string { return h.text }
func (h hidden) Unwrap() error { return h.err }
